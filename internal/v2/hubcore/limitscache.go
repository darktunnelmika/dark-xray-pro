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
// it too, so one read serves every poll for limitsMaxAge.
//
// What a client's limits are reaches the nodes at once, whatever the list's
// age: a new or removed client changes config_gen, and one switched on or
// off, renewed, reset or given a new volume or term changes limits_gen
// (configgen.go); either makes the next poll read afresh. The age only
// bounds how old the usage in a shared list may be, and of that only what
// other nodes carried, since a node counts its own batches itself. With
// twenty thousand clients a read costs over a second of CPU, and at fifteen
// seconds of age the reads were still a third of the HUB's CPU; a minute
// means a client on two nodes at once can pass their volume by what they
// use on the other node in that minute.
//
// One read at a time. When the list had aged, every poll that arrived while
// the first was still reading started a read of its own (about half of all
// reads, measured): now they wait for that read and share it.

const limitsMaxAge = time.Minute

// limitsWaits is how many reads in a row a poll waits for before it reads
// for itself (a read whose list did not fit it, or that failed).
const limitsWaits = 2

type limitsCache struct {
	mu      sync.Mutex
	gen     int64 // config_gen and limits_gen before the read
	at      time.Time
	by      string // the node whose poll read it
	users   []wire.UserLimit
	applied map[string]int64 // node -> applied usage sequence before the read
	sent    map[string]int64 // node -> UsageSeq last sent to it
	flight  chan struct{}    // closed when the read in progress ends (nil: none)
	reads   atomic.Int64
	reuses  atomic.Int64
	waiting atomic.Int64 // polls waiting for another's read
	hook    func()       // tests: runs at the start of a read
}

// limitsGen is what a shared list must match to be used: it changes when a
// client joins or leaves (config_gen) or a client's limits change
// (limits_gen). -1: unknown, read afresh.
func (s *Store) limitsGen(ctx context.Context) int64 {
	gen := s.configGen(ctx)
	var lgen int64
	if gen >= 0 && s.ro.QueryRowContext(ctx, `SELECT n FROM limits_gen WHERE id=1`).Scan(&lgen) == nil {
		return gen<<32 | lgen&0xffffffff // a change to either reads afresh
	}
	return -1
}

// nodeLimits returns the limits for a node's poll and the usage sequence
// they include, a list another node's poll just read when it fits.
func (s *Store) nodeLimits(ctx context.Context, nodeID string) ([]wire.UserLimit, int64, error) {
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
	c := &s.limitsC
	for waited := 0; ; waited++ {
		gen := s.limitsGen(ctx)
		now := s.now()
		c.mu.Lock()
		sent, known := c.sent[nodeID]
		if known && gen >= 0 && c.users != nil && c.gen == gen &&
			!now.Before(c.at) && now.Sub(c.at) < limitsMaxAge {
			if seq, ok := c.applied[nodeID]; ok && seq >= sent {
				all := c.users
				c.sent[nodeID] = seq
				c.mu.Unlock()
				c.reuses.Add(1)
				return pick(all), seq, nil
			}
		}
		// Another poll is reading the list: wait for it and look again. (A
		// node this process has sent nothing to reads for itself anyway.)
		if f := c.flight; f != nil && known && gen >= 0 && waited < limitsWaits {
			c.mu.Unlock()
			c.waiting.Add(1)
			select {
			case <-f:
				c.waiting.Add(-1)
			case <-ctx.Done():
				c.waiting.Add(-1)
				return nil, 0, ctx.Err()
			}
			continue
		}
		var f chan struct{}
		if c.flight == nil {
			f = make(chan struct{})
			c.flight = f
		}
		c.mu.Unlock()
		users, seq, err := func() ([]wire.UserLimit, int64, error) {
			if f != nil {
				defer func() {
					c.mu.Lock()
					c.flight = nil
					c.mu.Unlock()
					close(f)
				}()
			}
			return s.readLimits(ctx, nodeID, gen, now)
		}()
		if err != nil {
			return nil, 0, err
		}
		return pick(users), seq, nil
	}
}

// readLimits reads the limits of every routed client and keeps them for the
// polls that follow: every node's applied sequence first, then the list, so
// the list holds at least those batches.
func (s *Store) readLimits(ctx context.Context, nodeID string, gen int64, now time.Time) ([]wire.UserLimit, int64, error) {
	c := &s.limitsC
	if c.hook != nil {
		c.hook()
	}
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
	return users, seq, nil
}

// TakeLimitsStats returns how many limit lists polls read and how many they
// shared since the last call.
func (s *Store) TakeLimitsStats() (read, shared int64) {
	return s.limitsC.reads.Swap(0), s.limitsC.reuses.Swap(0)
}
