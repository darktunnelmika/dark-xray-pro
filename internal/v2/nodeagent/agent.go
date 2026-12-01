package nodeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/hostmetrics"
	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// Version is reported to the HUB.
var Version = "v2.13.8"

// Applier is the part of Supervisor the agent uses.
type Applier interface {
	Apply(ctx context.Context, cfg []byte) (bool, error)
	Install(ctx context.Context, cfg []byte) error
	Status() (running bool, restarts uint64, lastErr string)
}

// Config configures one Node agent.
type Config struct {
	NodeID          string
	StateDir        string
	CollectInterval time.Duration // default 10s
	IPLimitCooldown time.Duration // default 2m
	IPLimitGrace    time.Duration // default 45s: how long a breach must last before it blocks
	MaxSpool        int           // default 8640 (one day at 10s)
	Logf            func(string, ...any)
	Now             func() time.Time
	AgentSHA        string // sha256 of the running binary, reported to the HUB
	AssetDir        string // where Xray reads geo files (next to its binary)
	XrayVersion     string // reported to the HUB
}

// Agent ties Xray, the usage spool, local enforcement and the HUB together.
// None of its data-plane duties wait for the HUB.
type Agent struct {
	cfg   Config
	hub   Hub
	xray  Applier
	stats StatsSource
	users UserAPI
	spool *Spool

	mu           sync.Mutex
	collectMu    sync.Mutex           // one usage collection at a time
	hubRTT       time.Duration        // last successful sync round trip
	hubFails     []time.Time          // failed syncs, last hour
	tunnels      func() []wire.Tunnel // tunnel health for the HUB (nil = none)
	state        wire.SyncResponse    // last desired state from the HUB
	delivered    map[uint64]map[string]int64
	blockedUntil map[string]time.Time
	overSince    map[string]time.Time // first moment a user was seen over their IP limit
	stateAt      time.Time            // when state last came from the HUB
	lastDecision Decision
	appliedKey   string
	rejectedKey  string // the desired state Xray last refused; not retried until it changes
	rejectedErr  string // why, reported to the HUB until a config is applied
	rejectedAt   time.Time
	appliedSkel  string
	appliedUsers InboundUsers
	liveChanges  uint64
	restarts     uint64
	pendingDisc  []wire.Disconnect
	lastOnline   time.Time
	lastFrom     int64
	lastHost     *hostSample
	onlineCount  int
	tasks        *taskBox
	assets       *assetBox
	side         *SideServers // AmneziaWG and MTProto next to Xray
}

type hostSample struct {
	raw hostmetrics.Raw
	at  time.Time
}

// hostStats samples machine health; rates need two samples.
func (a *Agent) hostStats() *wire.Host {
	raw, err := hostmetrics.Read()
	if err != nil {
		return nil
	}
	now := time.Now()
	h := &wire.Host{RAMUsed: raw.RAMUsed, RAMTotal: raw.RAMTotal}
	if raw.DiskTotal != nil && raw.DiskUsed != nil {
		h.DiskTotal, h.DiskUsed = *raw.DiskTotal, *raw.DiskUsed
	}
	if raw.Load1 != nil {
		h.Load1 = *raw.Load1
	}
	if raw.UptimeSec != nil {
		h.UptimeSec = *raw.UptimeSec
	}
	if raw.TCPInUse != nil {
		h.TCP = *raw.TCPInUse
	}
	a.mu.Lock()
	prev := a.lastHost
	a.lastHost = &hostSample{raw: raw, at: now}
	h.OnlineUsers = a.onlineCount
	h.HubRTTms = float64(a.hubRTT.Microseconds()) / 1000
	cut := now.Add(-time.Hour)
	kept := a.hubFails[:0]
	for _, f := range a.hubFails {
		if f.After(cut) {
			kept = append(kept, f)
		}
	}
	a.hubFails = kept
	h.HubFails = len(kept)
	if len(kept) > 0 {
		h.HubLastFail = kept[len(kept)-1].Unix()
	}
	tunnels := a.tunnels
	a.mu.Unlock()
	if tunnels != nil {
		h.Tunnels = tunnels()
	}
	if prev != nil {
		if cpu, ok := hostmetrics.CPUPercent(prev.raw, raw); ok {
			h.CPUPercent = cpu
		}
		if dt := now.Sub(prev.at).Seconds(); dt > 0 && raw.Interface == prev.raw.Interface {
			if raw.RXBytes >= prev.raw.RXBytes {
				h.RXRate = float64(raw.RXBytes-prev.raw.RXBytes) / dt
			}
			if raw.TXBytes >= prev.raw.TXBytes {
				h.TXRate = float64(raw.TXBytes-prev.raw.TXBytes) / dt
			}
		}
	}
	return h
}

func New(cfg Config, hub Hub, xray Applier, stats StatsSource) (*Agent, error) {
	if cfg.NodeID == "" || cfg.StateDir == "" {
		return nil, errors.New("node id and state dir are required")
	}
	if cfg.CollectInterval <= 0 {
		cfg.CollectInterval = 5 * time.Second
	}
	if cfg.IPLimitGrace <= 0 {
		cfg.IPLimitGrace = 45 * time.Second
	}
	if cfg.IPLimitCooldown <= 0 {
		cfg.IPLimitCooldown = 2 * time.Minute
	}
	if cfg.MaxSpool <= 0 {
		cfg.MaxSpool = 8640
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, err
	}
	sp, err := OpenSpool(filepath.Join(cfg.StateDir, "spool"), cfg.MaxSpool)
	if err != nil {
		return nil, err
	}
	a := &Agent{cfg: cfg, hub: hub, xray: xray, stats: stats, spool: sp,
		delivered: map[uint64]map[string]int64{}, blockedUntil: map[string]time.Time{}, overSince: map[string]time.Time{}, lastDecision: Decision{}, tasks: newTaskBox(filepath.Join(cfg.StateDir, "tasks.json")),
		assets: newAssetBox(cfg.AssetDir), side: NewSideServers(cfg.Logf)}
	if b, err := os.ReadFile(a.statePath()); err == nil {
		_ = json.Unmarshal(b, &a.state)
	}
	a.lastFrom = cfg.Now().Unix()
	return a, nil
}

func (a *Agent) statePath() string { return filepath.Join(a.cfg.StateDir, "desired.json") }

// Spool exposes the usage spool (for status pages and tests).
func (a *Agent) Spool() *Spool { return a.spool }

// Run loops until ctx ends. A HUB outage only delays delivery and config
// changes; collection and enforcement continue on their own timer.
func (a *Agent) Run(ctx context.Context) {
	// Serve the last known desired state immediately after a reboot.
	a.enforce(ctx)
	collect := time.NewTicker(a.cfg.CollectInterval)
	defer collect.Stop()
	nextSync := time.Now()
	for {
		a.Collect(ctx)
		if !time.Now().Before(nextSync) {
			poll := a.Exchange(ctx)
			nextSync = time.Now().Add(poll)
		}
		a.enforce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-collect.C:
		}
	}
}

// Collect reads Xray counters and spools them durably.
func (a *Agent) Collect(ctx context.Context) {
	a.collectMu.Lock()
	defer a.collectMu.Unlock()
	now := a.cfg.Now()
	traffic, err := a.stats.TakeTraffic(ctx)
	if err != nil {
		a.cfg.Logf("stats unavailable: %v", err)
		return
	}
	online, _ := a.stats.OnlineIPs(ctx)
	var inbounds []wire.UserTraffic
	if src, ok := unwrapStats(a.stats).(interface{ TakeInbound() []wire.UserTraffic }); ok {
		inbounds = src.TakeInbound()
	}
	var outbounds []wire.UserTraffic
	if src, ok := unwrapStats(a.stats).(interface{ TakeOutbound() []wire.UserTraffic }); ok {
		outbounds = src.TakeOutbound()
	}
	if su, si := a.side.Take(); len(su)+len(si) > 0 {
		var extra []wire.UserTraffic
		for e, v := range su {
			extra = append(extra, wire.UserTraffic{Email: e, Up: v[0], Down: v[1]})
		}
		traffic = MergeBatches(wire.UsageBatch{Traffic: traffic}, wire.UsageBatch{Traffic: extra}).Traffic
		for tag, v := range si {
			inbounds = append(inbounds, wire.UserTraffic{Email: tag, Up: v[0], Down: v[1]})
		}
	}
	for e, ips := range a.side.Online(now) {
		if online == nil {
			online = map[string][]string{}
		}
		online[e] = append(online[e], ips...)
	}
	// Whoever moved traffic since the last round is connected, even when no
	// address was seen (a long-lived connection, or a tunnel that ends here).
	for _, t := range traffic {
		if t.Up+t.Down <= 0 {
			continue
		}
		if online == nil {
			online = map[string][]string{}
		}
		if _, ok := online[t.Email]; !ok {
			online[t.Email] = []string{}
		}
	}
	a.mu.Lock()
	a.onlineCount = len(online)
	disc := a.pendingDisc
	a.pendingDisc = nil
	sendOnline := len(online) > 0 && now.Sub(a.lastOnline) >= time.Minute
	a.mu.Unlock()
	if len(traffic) == 0 && len(disc) == 0 && len(inbounds) == 0 && len(outbounds) == 0 && !sendOnline {
		return
	}
	b := wire.UsageBatch{NodeID: a.cfg.NodeID, FromUnix: a.lastFrom, ToUnix: now.Unix(), Traffic: traffic, Disconnects: disc, Inbounds: inbounds, Outbounds: outbounds}
	if sendOnline || len(traffic) > 0 {
		b.Online = onlineList(online)
	}
	if _, err := a.spool.Append(b); err != nil {
		// Counters were already reset in Xray; keep them in memory so the
		// next successful append still carries these bytes.
		a.cfg.Logf("spool append failed: %v", err)
		a.mu.Lock()
		a.pendingDisc = append(disc, a.pendingDisc...)
		a.mu.Unlock()
		a.carry(traffic)
		return
	}
	a.mu.Lock()
	a.lastFrom = now.Unix()
	if sendOnline || len(traffic) > 0 {
		a.lastOnline = now
	}
	a.mu.Unlock()
}

func unwrapStats(s StatsSource) StatsSource {
	for {
		switch c := s.(type) {
		case *carryStats:
			s = c.inner
		case *TrackedStats:
			s = c.StatsSource
		default:
			return s
		}
	}
}

// carry re-queues traffic after a failed spool write by wrapping the source.
func (a *Agent) carry(t []wire.UserTraffic) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, ok := a.stats.(*carryStats); ok {
		c.add(t)
		return
	}
	cs := &carryStats{inner: a.stats}
	cs.add(t)
	a.stats = cs
}

type carryStats struct {
	inner StatsSource
	mu    sync.Mutex
	held  []wire.UserTraffic
}

func (c *carryStats) add(t []wire.UserTraffic) {
	c.mu.Lock()
	c.held = append(c.held, t...)
	c.mu.Unlock()
}

func (c *carryStats) TakeTraffic(ctx context.Context) ([]wire.UserTraffic, error) {
	t, err := c.inner.TakeTraffic(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	held := c.held
	c.held = nil
	c.mu.Unlock()
	if len(held) == 0 {
		return t, nil
	}
	return MergeBatches(wire.UsageBatch{Traffic: held}, wire.UsageBatch{Traffic: t}).Traffic, nil
}

func (c *carryStats) OnlineIPs(ctx context.Context) (map[string][]string, error) {
	return c.inner.OnlineIPs(ctx)
}

func onlineList(m map[string][]string) []wire.UserOnline {
	out := make([]wire.UserOnline, 0, len(m))
	for e, ips := range m {
		out = append(out, wire.UserOnline{Email: e, IPs: ips})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Email < out[j].Email })
	return out
}

// Exchange delivers spooled usage, then syncs desired state. It returns the
// delay before the next exchange.
func (a *Agent) Exchange(ctx context.Context) time.Duration {
	poll := 10 * time.Second
	pending, err := a.spool.Pending()
	if err != nil {
		a.cfg.Logf("spool read failed: %v", err)
	}
	for _, b := range pending {
		ack, err := a.hub.DeliverUsage(ctx, b)
		if err != nil {
			a.cfg.Logf("usage delivery deferred: %v", err)
			break
		}
		if ack.Seq < b.Seq {
			a.cfg.Logf("hub acknowledged %d, expected %d", ack.Seq, b.Seq)
			break
		}
		a.mu.Lock()
		a.delivered[b.Seq] = trafficMap(b.Traffic)
		a.mu.Unlock()
		if err := a.spool.Ack(b.Seq); err != nil {
			a.cfg.Logf("spool ack failed: %v", err)
		}
	}
	running, restarts, lastErr := a.xray.Status()
	a.mu.Lock()
	rev := a.state.ConfigRevision
	if a.rejectedErr != "" {
		lastErr = a.rejectedErr
	}
	a.mu.Unlock()
	results := a.tasks.pending()
	t0 := time.Now()
	resp, err := a.hub.Sync(ctx, wire.SyncRequest{NodeID: a.cfg.NodeID, AgentVersion: Version, ConfigRevision: rev,
		XrayRunning: running, XrayRestarts: restarts, LastError: lastErr, SpooledBatches: a.spool.Len(), UnixTime: a.cfg.Now().Unix(),
		Host: a.hostStats(), Results: results, AgentSHA: a.cfg.AgentSHA,
		Assets: a.assets.held(), XrayVersion: a.cfg.XrayVersion, Arch: runtime.GOARCH})
	a.noteHubLink(t0, err)
	if err != nil {
		a.cfg.Logf("hub sync unavailable, serving last state: %v", err)
		return poll
	}
	a.tasks.delivered(results)
	a.tasks.start(ctx, resp.Tasks, a.cfg.Logf)
	if f, ok := a.hub.(Fetcher); ok {
		a.assets.sync(ctx, f, resp.Assets, a.cfg.Logf)
	}
	if resp.PollSeconds > 0 {
		poll = time.Duration(resp.PollSeconds) * time.Second
	}
	a.mu.Lock()
	if len(resp.Config) == 0 && resp.ConfigRevision == a.state.ConfigRevision {
		resp.Config = a.state.Config
	}
	if len(resp.Config) == 0 {
		a.mu.Unlock()
		a.cfg.Logf("hub sent revision %d without config; keeping %d", resp.ConfigRevision, rev)
		return poll
	}
	a.state = resp
	a.stateAt = a.cfg.Now()
	for seq := range a.delivered {
		if seq <= resp.UsageSeq {
			delete(a.delivered, seq)
		}
	}
	data, _ := json.Marshal(a.state)
	a.mu.Unlock()
	if err := writeFileAtomic(a.statePath(), data); err != nil {
		a.cfg.Logf("desired state not persisted: %v", err)
	}
	return poll
}

func trafficMap(list []wire.UserTraffic) map[string]int64 {
	m := map[string]int64{}
	for _, t := range list {
		m[t.Email] += t.Up + t.Down
	}
	return m
}

// localUsed: bytes counted here that the HUB's RemainingBytes does not yet
// include (spooled batches and delivered batches newer than UsageSeq).
func (a *Agent) localUsed() map[string]int64 {
	used := map[string]int64{}
	pending, _ := a.spool.Pending()
	a.mu.Lock()
	seq := a.state.UsageSeq
	for s, m := range a.delivered {
		if s > seq {
			for e, n := range m {
				used[e] += n
			}
		}
	}
	a.mu.Unlock()
	for _, b := range pending {
		if b.Seq > seq {
			for _, t := range b.Traffic {
				used[t.Email] += t.Up + t.Down
			}
		}
	}
	return used
}

func (a *Agent) enforce(ctx context.Context) {
	a.mu.Lock()
	state := a.state
	a.mu.Unlock()
	if len(state.Config) == 0 {
		return
	}
	now := a.cfg.Now()
	online, _ := a.stats.OnlineIPs(ctx)
	for e, ips := range a.side.Online(now) {
		if online == nil {
			online = map[string][]string{}
		}
		online[e] = append(online[e], ips...)
	}
	online = Collapse(DropTrusted(online, state.TrustedIPs))
	d := Evaluate(now.Unix(), state.Users, a.localUsed(), online)
	a.mu.Lock()
	// The HUB counts addresses on every Node together; trust its list only
	// while it is fresh, so a lost HUB never keeps anyone blocked.
	if now.Sub(a.stateAt) < 30*time.Second {
		for _, e := range state.IPOver {
			if _, ok := d[e]; !ok && hasUser(state.Users, e) {
				d[e] = ReasonIPLimit
			}
		}
	}
	// A breach blocks only once it has lasted IPLimitGrace: switching from
	// Wi-Fi to mobile data shows two addresses for a moment, sharing does
	// not go away.
	over := map[string]bool{}
	for e, r := range d {
		if r == ReasonIPLimit {
			over[e] = true
		}
	}
	for e := range a.overSince {
		if !over[e] {
			delete(a.overSince, e)
		}
	}
	for e := range over {
		if until, ok := a.blockedUntil[e]; ok && now.Before(until) {
			continue
		}
		since, ok := a.overSince[e]
		if !ok {
			a.overSince[e] = now
			since = now
		}
		if now.Sub(since) < a.cfg.IPLimitGrace {
			delete(d, e)
		}
	}
	for e, until := range a.blockedUntil {
		if now.Before(until) {
			if _, ok := d[e]; !ok {
				d[e] = ReasonIPLimit
			}
		} else {
			delete(a.blockedUntil, e)
		}
	}
	for e, r := range d {
		if r == ReasonIPLimit {
			if _, ok := a.blockedUntil[e]; !ok {
				a.blockedUntil[e] = now.Add(a.cfg.IPLimitCooldown)
			}
		}
		if _, was := a.lastDecision[e]; !was {
			a.pendingDisc = append(a.pendingDisc, wire.Disconnect{Email: e, Reason: r, Unix: now.Unix()})
		}
	}
	a.lastDecision = d
	allowed := d.Allowed(state.Users)
	key := strings.Join(allowed, "\n") + "\x00" + string(state.Config)
	// A refused state is tried again only when it changes, or after a while
	// in case the refusal was passing (a slow disk, a timeout).
	same := key == a.appliedKey || key == a.rejectedKey && a.cfg.Now().Sub(a.rejectedAt) < 10*time.Minute
	a.mu.Unlock()
	if same {
		return
	}
	set := make(map[string]bool, len(allowed))
	for _, e := range allowed {
		set[e] = true
	}
	filtered, err := FilterConfig(state.Config, set)
	if err != nil {
		a.cfg.Logf("config %d unusable: %v", state.ConfigRevision, err)
		return
	}
	// AmneziaWG and MTProto run beside Xray; Xray never sees them.
	cfg, side, err := SplitSide(filtered)
	if err != nil {
		a.cfg.Logf("config %d unusable: %v", state.ConfigRevision, err)
		return
	}
	a.side.Apply(side)
	hubXray, _, _ := SplitSide(state.Config)
	if a.applyLive(ctx, hubXray, cfg) {
		a.mu.Lock()
		a.appliedKey = key
		a.rejectedKey, a.rejectedErr = "", ""
		a.mu.Unlock()
		return
	}
	// A restart zeroes Xray's counters: take what they hold first.
	a.Collect(ctx)
	if _, err := a.xray.Apply(ctx, cfg); err != nil {
		a.cfg.Logf("config %d not applied, keeping last good: %v", state.ConfigRevision, err)
		a.mu.Lock()
		a.rejectedKey, a.rejectedAt, a.rejectedErr = key, a.cfg.Now(), fmt.Sprintf("config %d rejected, keeping last good: %v", state.ConfigRevision, err)
		a.mu.Unlock()
		return
	}
	skel, _ := Skeleton(hubXray)
	users, _ := ParseUsers(cfg)
	a.mu.Lock()
	a.appliedKey, a.appliedSkel, a.appliedUsers = key, skel, users
	a.rejectedKey, a.rejectedErr = "", ""
	a.restarts++
	a.mu.Unlock()
}

// applyLive changes only users through the Xray API when the inbound
// structure is unchanged. It returns false when a restart is required.
func (a *Agent) applyLive(ctx context.Context, hubCfg, filtered []byte) bool {
	if a.users == nil {
		return false
	}
	skel, err := Skeleton(hubCfg)
	if err != nil {
		return false
	}
	a.mu.Lock()
	sameSkel := skel == a.appliedSkel && a.appliedUsers != nil
	from := a.appliedUsers
	a.mu.Unlock()
	if !sameSkel {
		return false
	}
	to, err := ParseUsers(filtered)
	if err != nil {
		return false
	}
	ops := DiffUsers(from, to)
	for _, op := range ops {
		if !a.users.Supports(op.User.Protocol) {
			return false
		}
	}
	for _, op := range ops {
		var err error
		if op.Add {
			err = a.users.AddUser(ctx, op.User)
		} else {
			err = a.users.RemoveUser(ctx, op.User)
		}
		if err != nil {
			a.cfg.Logf("live user change failed, restarting Xray instead: %v", err)
			return false
		}
	}
	if err := a.xray.Install(ctx, filtered); err != nil {
		a.cfg.Logf("active config not persisted: %v", err)
	}
	a.mu.Lock()
	a.appliedUsers = to
	a.liveChanges += uint64(len(ops))
	a.mu.Unlock()
	return true
}

// SetUserAPI enables live user changes without Xray restarts.
func (a *Agent) SetUserAPI(u UserAPI) { a.users = u }

// Counters reports live user changes and full config applies.
func (a *Agent) Counters() (live, applies uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.liveChanges, a.restarts
}

// Decision returns the current local block list (copy).
func (a *Agent) Decision() Decision {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := Decision{}
	for k, v := range a.lastDecision {
		out[k] = v
	}
	return out
}

func hasUser(users []wire.UserLimit, email string) bool {
	for _, u := range users {
		if u.Email == email {
			return true
		}
	}
	return false
}

// SetTunnels reports tunnel health with every sync.
func (a *Agent) SetTunnels(f func() []wire.Tunnel) {
	a.mu.Lock()
	a.tunnels = f
	a.mu.Unlock()
}

// noteHubLink records how the last sync with the HUB went.
func (a *Agent) noteHubLink(start time.Time, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.hubFails = append(a.hubFails, time.Now())
		if len(a.hubFails) > 720 {
			a.hubFails = a.hubFails[len(a.hubFails)-720:]
		}
		return
	}
	a.hubRTT = time.Since(start)
}
