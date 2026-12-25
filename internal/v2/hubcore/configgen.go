package hubcore

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Every node polls every PollSeconds, and Sync used to render the node's
// whole Xray config each time only to hash it and see whether it changed.
// With ten thousand clients a render costs about a quarter of a second of
// CPU, so nine nodes kept a one-core HUB busy all day for configs that change
// a few times an hour.
//
// SQLite triggers on what a render reads count every change in config_gen,
// and Sync reuses a node's last render while that count stays the same. A
// render is still redone at least every renderMaxAge, so an input the
// triggers miss (a table added later, say) reaches the node a little later,
// never not at all.

const renderMaxAge = time.Minute

// configGenTables are read by a render whole: any change to them can change
// a node's config.
var configGenTables = []string{"inbounds", "inbound_routes", "inbound_hosts", "client_inbounds", "certs", "swaps", "wg_ips", "warp_accounts"}

// configGenColumns are read from tables that also change for other reasons
// (usage, last seen) many times a minute: only these columns count.
var configGenColumns = map[string][]string{
	"clients": {"email", "uuid", "secret", "created_unix"},
	"nodes":   {"agent_version", "public_ip", "agent_assets", "xray_version"}, // xray_version: the block outbound's form (routing.go)
}

// configGenSettings are the settings keys a render reads.
var configGenSettings = []string{routingKey, overlayKey}

type renderCache struct {
	mu      sync.Mutex
	byNode  map[string]renderedConfig
	renders atomic.Int64
	reuses  atomic.Int64
}

type renderedConfig struct {
	gen    int64
	at     time.Time
	cfg    []byte
	digest string
}

// ensureConfigGenSchema runs after every other schema step, as the triggers
// need their tables. The triggers are made again on every start, so a
// changed list above takes effect.
func (s *Store) ensureConfigGenSchema() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS config_gen (id INTEGER PRIMARY KEY CHECK (id=1), n INTEGER NOT NULL);
INSERT OR IGNORE INTO config_gen(id,n) VALUES(1,0);`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'cfggen\_%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	var old []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		old = append(old, n)
	}
	rows.Close()
	for _, n := range old {
		if _, err := tx.Exec(`DROP TRIGGER IF EXISTS "` + n + `"`); err != nil {
			return err
		}
	}
	have := func(table string) bool {
		var x int
		return tx.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&x) == nil
	}
	const bump = ` BEGIN UPDATE config_gen SET n=n+1 WHERE id=1; END`
	var stmts []string
	trigger := func(table, op, when string) {
		if when != "" {
			when = " WHEN " + when
		}
		stmts = append(stmts, fmt.Sprintf(`CREATE TRIGGER cfggen_%s_%s AFTER %s ON %s%s%s`, table, strings.ToLower(op), op, table, when, bump))
	}
	for _, t := range configGenTables {
		if !have(t) {
			continue
		}
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			trigger(t, op, "")
		}
	}
	for t, cols := range configGenColumns {
		if !have(t) {
			continue
		}
		var changed []string
		for _, c := range cols {
			changed = append(changed, "OLD."+c+" IS NOT NEW."+c)
		}
		trigger(t, "INSERT", "")
		trigger(t, "DELETE", "")
		trigger(t, "UPDATE", strings.Join(changed, " OR "))
	}
	keys := "'" + strings.Join(configGenSettings, "','") + "'"
	trigger("settings", "INSERT", "NEW.key IN ("+keys+")")
	trigger("settings", "UPDATE", "NEW.key IN ("+keys+") OR OLD.key IN ("+keys+")")
	trigger("settings", "DELETE", "OLD.key IN ("+keys+")")
	// limits_gen counts what changes a client's limits but not a config
	// (limitscache.go): switched on or off, renewed, a new volume or term.
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS limits_gen (id INTEGER PRIMARY KEY CHECK (id=1), n INTEGER NOT NULL);
INSERT OR IGNORE INTO limits_gen(id,n) VALUES(1,0);
DROP TRIGGER IF EXISTS limgen_clients; DROP TRIGGER IF EXISTS limgen_resets;`); err != nil {
		return err
	}
	const limBump = ` BEGIN UPDATE limits_gen SET n=n+1 WHERE id=1; END`
	stmts = append(stmts, `CREATE TRIGGER limgen_clients AFTER UPDATE ON clients WHEN OLD.enabled IS NOT NEW.enabled OR OLD.volume_bytes IS NOT NEW.volume_bytes
OR OLD.expires_unix IS NOT NEW.expires_unix OR OLD.duration_seconds IS NOT NEW.duration_seconds OR OLD.max_ips IS NOT NEW.max_ips
OR OLD.daily_cap_bytes IS NOT NEW.daily_cap_bytes OR OLD.start_by_unix IS NOT NEW.start_by_unix`+limBump)
	if have("usage_resets") {
		stmts = append(stmts, `CREATE TRIGGER limgen_resets AFTER INSERT ON usage_resets`+limBump)
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return tx.Commit()
}

// nodeConfig is RenderNode for Sync: the last render and its hash while no
// input changed and it is under renderMaxAge old.
func (s *Store) nodeConfig(ctx context.Context, nodeID string) ([]byte, string, error) {
	gen := int64(-1)
	if err := s.ro.QueryRowContext(ctx, `SELECT n FROM config_gen WHERE id=1`).Scan(&gen); err != nil {
		gen = -1 // unknown: render
	}
	now := s.now()
	c := &s.rendered
	c.mu.Lock()
	r, ok := c.byNode[nodeID]
	c.mu.Unlock()
	if ok && gen >= 0 && r.gen == gen && !now.Before(r.at) && now.Sub(r.at) < renderMaxAge {
		c.reuses.Add(1)
		return r.cfg, r.digest, nil
	}
	// The count is read before the render: a change committed during it
	// leaves a newer count, so the next poll renders again.
	cfg, err := s.RenderNode(ctx, nodeID)
	if err != nil {
		return nil, "", err
	}
	d := sha(cfg)
	c.mu.Lock()
	if c.byNode == nil {
		c.byNode = map[string]renderedConfig{}
	}
	c.byNode[nodeID] = renderedConfig{gen: gen, at: now, cfg: cfg, digest: d}
	c.mu.Unlock()
	c.renders.Add(1)
	return cfg, d, nil
}

// TakeRenderStats returns how many node configs were rendered and how many
// polls reused one since the last call.
func (s *Store) TakeRenderStats() (rendered, reused int64) {
	return s.rendered.renders.Swap(0), s.rendered.reuses.Swap(0)
}
