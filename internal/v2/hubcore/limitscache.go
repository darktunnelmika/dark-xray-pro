package hubcore

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// Every node's poll carries the limits of all the clients it serves, and
// each poll read them afresh: with ten thousand clients that read was a third
// of a one-core HUB's CPU (nine nodes, every PollSeconds). One poll reads the
// limits of every routed client, and the nodes polling within limitsMaxAge
// each take their own clients from that list (nodeClientNames).
//
// Usage stays exact. A shared list goes out with the usage sequence each node
// had fully applied before the list was read, and a node keeps counting
// every batch after that number itself (wire.SyncResponse.UsageSeq), so its
// limits are never looser than a fresh read; at worst it counts a batch twice
// for a few seconds, as a fresh read already could. A node forgets the
// batches up to the number it was given, so it never gets a smaller number
// than before: such a poll reads afresh. The node that read the list shares
// it too, so one read serves every poll for limitsMaxAge: a client switched
// off or renewed reaches the nodes within that, a new one at once
// (config_gen).

const limitsMaxAge = 3 * PollSeconds * time.Second

type limitsCache struct {
	mu      sync.Mutex
	gen     int64 // config_gen before the read: clients joining or leaving
	at      time.Time
	by      string // the node whose poll read it
	users   []wire.UserLimit
	applied map[string]int64 // node -> applied usage sequence before the read
	sent    map[string]int64 // node -> UsageSeq last sent to it
	reads   atomic.Int64
	reuses  atomic.Int64
}

// nodeLimits returns the limits for a node's poll and the usage sequence
// they include, a list another node's poll just read when it fits.
func (s *Store) nodeLimits(ctx context.Context, nodeID string) ([]wire.UserLimit, int64, error) {
	gen := s.configGen(ctx)
	var lgen int64
	if gen >= 0 && s.ro.QueryRowContext(ctx, `SELECT n FROM limits_gen WHERE id=1`).Scan(&lgen) == nil {
		gen = gen<<32 | lgen&0xffffffff // a change to either reads afresh
	} else {
		gen = -1
	}
	mine, err := s.nodeClientNames(ctx, nodeID)
	if err != nil {
		return nil, 0, err
	}
	pick := func(all []wire.UserLimit) []wire.UserLimit {
		out := make([]wire.UserLimit, 0, len(mine))
		for _, u := range all {
			if mine[u.Email] {
				out = append(out, u)
			}
		}
		return out
	}
	now := s.now()
	c := &s.limitsC
	c.mu.Lock()
	if sent, known := c.sent[nodeID]; known && gen >= 0 && c.users != nil && c.gen == gen &&
		!now.Before(c.at) && now.Sub(c.at) < limitsMaxAge {
		if seq, ok := c.applied[nodeID]; ok && seq >= sent {
			all := c.users
			c.sent[nodeID] = seq
			c.mu.Unlock()
			c.reuses.Add(1)
			return pick(all), seq, nil
		}
	}
	c.mu.Unlock()

	// A fresh read: every node's applied sequence first, then the list, so the
	// list holds at least those batches.
	applied := map[string]int64{}
	rows, err := s.ro.QueryContext(ctx, `SELECT id, applied_seq FROM nodes`)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var id string
		var seq int64
		if err := rows.Scan(&id, &seq); err != nil {
			rows.Close()
			return nil, 0, err
		}
		applied[id] = seq
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	users, err := s.limits(ctx, "")
	if err != nil {
		return nil, 0, err
	}
	seq := applied[nodeID]
	c.mu.Lock()
	if c.sent == nil {
		c.sent = map[string]int64{}
	}
	// Reads finish out of order; keep the newest.
	if c.users == nil || !now.Before(c.at) {
		c.gen, c.at, c.by, c.users, c.applied = gen, now, nodeID, users, applied
	}
	c.sent[nodeID] = seq
	c.mu.Unlock()
	c.reads.Add(1)
	return pick(users), seq, nil
}

// TakeLimitsStats returns how many limit lists polls read and how many they
// shared since the last call.
func (s *Store) TakeLimitsStats() (read, shared int64) {
	return s.limitsC.reads.Swap(0), s.limitsC.reuses.Swap(0)
}
