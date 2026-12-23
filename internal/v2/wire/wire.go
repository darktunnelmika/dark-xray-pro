// Package wire defines the v2 HUB <-> Node protocol.
//
// Design rule: the data plane never depends on the HUB being reachable.
// A Node keeps running Xray with its last good config and keeps enforcing
// the last limits it received; usage is spooled locally and delivered later.
// Every message is idempotent so a lost response can be retried verbatim.
package wire

import "encoding/json"

const (
	// PathSync is polled by the Node: it reports its state and receives the
	// desired config revision and current per-user limits.
	PathSync = "/api/v2/node/sync"
	// PathUsage delivers one spooled usage batch. The HUB acknowledges the
	// batch sequence; re-delivery of an acknowledged sequence is a no-op.
	PathUsage = "/api/v2/node/usage"
	// PathDist + file name serves the Node binaries for self-update.
	PathDist = "/api/v2/node/dist/"

	// HeaderNodeID and HeaderAuthorization authenticate every Node request.
	HeaderNodeID = "X-Dark-Node"
	// HeaderGzip ("1") on a HUB reply means the HUB reads gzip request
	// bodies (Content-Encoding: gzip); a Node only compresses what it sends
	// once it has seen it, so a Node never sends gzip to an older HUB.
	// Replies are gzipped whenever the Node's Accept-Encoding allows it.
	HeaderGzip = "X-Dark-Gzip"
)

// SyncRequest is sent by the Node on every poll.
type SyncRequest struct {
	NodeID         string `json:"node_id"`
	AgentVersion   string `json:"agent_version"`
	ConfigRevision uint64 `json:"config_revision"`
	XrayRunning    bool   `json:"xray_running"`
	XrayRestarts   uint64 `json:"xray_restarts"`
	LastError      string `json:"last_error,omitempty"`
	SpooledBatches int    `json:"spooled_batches"`
	UnixTime       int64  `json:"unix_time"`
	Host           *Host  `json:"host,omitempty"`
	// Results reports finished one-off tasks; the Node resends a result
	// until a sync succeeds, and the HUB ignores results it already has.
	Results []TaskResult `json:"results,omitempty"`
	// AgentSHA is the sha256 of the running dark-node binary.
	AgentSHA string `json:"agent_sha,omitempty"`
	// Assets maps asset file names (geoip.dat, ...) to the sha256 held.
	Assets map[string]string `json:"assets,omitempty"`
	// XrayVersion ("26.11.9") and Arch (Go GOARCH) of this node.
	XrayVersion string `json:"xray_version,omitempty"`
	Arch        string `json:"arch,omitempty"`
}

// Asset is a file a Node should hold next to Xray, fetched from PathDist.
type Asset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// Task is a one-off job the HUB asks a Node to run, for example scanning
// for REALITY camouflage domains as seen from the Node's own network.
// A Node runs each ID at most once; older Nodes ignore unknown kinds.
type Task struct {
	ID   string          `json:"id"`
	Kind string          `json:"kind"`
	Args json.RawMessage `json:"args,omitempty"`
}

// TaskResult is the outcome of one Task.
type TaskResult struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// TaskSNIScan probes TLS camouflage candidates (see package sniscan).
const TaskSNIScan = "sni_scan"

// TaskSelfUpdate replaces the dark-node binary with the HUB's copy
// (args: {"sha256": "..."}) and restarts the agent.
const TaskSelfUpdate = "self_update"

// TaskACMEHTTP serves one ACME HTTP-01 answer on port 80 for a few minutes
// (args: {"path","body","seconds"}); the task finishes once listening.
const TaskACMEHTTP = "acme_http"

// TaskXrayUpdate replaces the Xray binary (args: {"name","sha256","version"})
// with a build from PathDist, keeps the old one, and restarts.
const TaskXrayUpdate = "xray_update"

// TaskXrayLog returns recent Xray output; TaskXrayRestart restarts Xray.
const (
	TaskXrayLog     = "xray_log"
	TaskXrayRestart = "xray_restart"
)

// TaskOutboundTest checks one outbound from the node: Args carry the
// node's outbounds and the tag to test; the result has the latency and
// the exit address (agent v2.5.0+).
const TaskOutboundTest = "outbound_test"

// TaskSetHub moves the agent to a new HUB address (args: {"url","name"}):
// the agent checks the address serves the pinned HUB certificate, saves
// it and restarts onto it (agent v2.11.0+).
const TaskSetHub = "set_hub"

// Host is the node machine's health at the time of the sync.
type Host struct {
	CPUPercent  float64 `json:"cpu_percent"`
	RAMUsed     uint64  `json:"ram_used"`
	RAMTotal    uint64  `json:"ram_total"`
	DiskUsed    uint64  `json:"disk_used"`
	DiskTotal   uint64  `json:"disk_total"`
	Load1       float64 `json:"load1"`
	UptimeSec   uint64  `json:"uptime_sec"`
	RXRate      float64 `json:"rx_rate"` // bytes per second on the default interface
	TXRate      float64 `json:"tx_rate"`
	TCP         uint64  `json:"tcp"`
	OnlineUsers int     `json:"online_users"`
	// Tunnels: the tunnels ending on this node (GRE and other point-to-point
	// links from relay servers), probed every 30 seconds.
	Tunnels []Tunnel `json:"tunnels,omitempty"`
	// The node's link to the HUB: last sync round trip, and failed syncs in
	// the last hour (a network hiccup between node and HUB).
	HubRTTms    float64 `json:"hub_rtt_ms,omitempty"`
	HubFails    int     `json:"hub_fails_1h,omitempty"`
	HubLastFail int64   `json:"hub_last_fail,omitempty"`
}

// Tunnel is one tunnel ending on a node and how its far end answers.
type Tunnel struct {
	Name   string  `json:"name"`             // the tunnel's own name, or its interface
	Iface  string  `json:"iface"`            // local interface
	Peer   string  `json:"peer"`             // far end inside the tunnel (pinged)
	Remote string  `json:"remote,omitempty"` // far end's public address, when known
	Up     bool    `json:"up"`
	RTTms  float64 `json:"rtt_ms"`
	Loss   float64 `json:"loss"`  // percent lost in the last probe
	Since  int64   `json:"since"` // unix time of the last up/down change
	// BackPack tunnels also say (agent v2.16+): their transport, the far
	// end's address and port, how many of their pooled connections are up,
	// how long they have been connected and how often reconnecting failed.
	// RTTms is then the time to open a TCP connection to the far end.
	Transport  string `json:"transport,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	PoolLive   int    `json:"pool_live,omitempty"`
	PoolTarget int    `json:"pool_target,omitempty"`
	UpSec      int64  `json:"up_sec,omitempty"`
	Fails      int    `json:"fails,omitempty"`
}

// SyncResponse carries the desired state. Config is only present when
// ConfigRevision differs from the revision the Node reported.
type SyncResponse struct {
	ConfigRevision uint64          `json:"config_revision"`
	Config         json.RawMessage `json:"config,omitempty"`
	Users          []UserLimit     `json:"users"`
	// UsageSeq: RemainingBytes already accounts for every usage batch from
	// this Node with sequence <= UsageSeq. The Node subtracts only newer
	// traffic, so local enforcement neither double counts nor misses bytes.
	UsageSeq    uint64  `json:"usage_seq"`
	PollSeconds int     `json:"poll_seconds"`
	UnixTime    int64   `json:"unix_time"`
	Tasks       []Task  `json:"tasks,omitempty"`
	Assets      []Asset `json:"assets,omitempty"`
	// TrustedIPs are addresses or CIDRs never counted toward IP limits
	// (an office NAT, a CDN or relay egress, a monitoring probe).
	TrustedIPs []string `json:"trusted_ips,omitempty"`
	// IPOver lists users of this Node over their IP limit counting the
	// addresses seen on every Node together (a limit of 2 means 2 in total,
	// not 2 per Node). The Node treats them like a local IP-limit breach.
	IPOver []string `json:"ip_over,omitempty"`
}

// UserLimit is the HUB's view of one client at the time of the sync.
// RemainingBytes < 0 means unlimited volume. ExpiresUnix == 0 means no
// expiry yet (for example: starts on first connection). MaxIPs == 0 means
// no IP limit.
type UserLimit struct {
	Email          string `json:"email"`
	Enabled        bool   `json:"enabled"`
	ExpiresUnix    int64  `json:"expires_unix"`
	RemainingBytes int64  `json:"remaining_bytes"`
	MaxIPs         int    `json:"max_ips"`
}

// UsageBatch is one durable, idempotent delivery from a Node.
type UsageBatch struct {
	NodeID      string        `json:"node_id"`
	Seq         uint64        `json:"seq"`
	FromUnix    int64         `json:"from_unix"`
	ToUnix      int64         `json:"to_unix"`
	Traffic     []UserTraffic `json:"traffic"`
	Online      []UserOnline  `json:"online,omitempty"`
	Disconnects []Disconnect  `json:"disconnects,omitempty"`
	// Inbounds carries per-inbound byte deltas; Email holds the inbound tag.
	// Older HUBs ignore it.
	Inbounds []UserTraffic `json:"inbounds,omitempty"`
	// Outbounds carries per-outbound byte deltas (Email holds the outbound tag).
	Outbounds []UserTraffic `json:"outbounds,omitempty"`
}

// UserTraffic is a byte delta since the previous batch.
type UserTraffic struct {
	Email string `json:"email"`
	Up    int64  `json:"up"`
	Down  int64  `json:"down"`
}

// UserOnline lists the source IPs Xray currently sees for a user.
type UserOnline struct {
	Email string   `json:"email"`
	IPs   []string `json:"ips"`
}

// Disconnect records a local enforcement decision taken by the Node.
type Disconnect struct {
	Email  string `json:"email"`
	Reason string `json:"reason"`
	Unix   int64  `json:"unix"`
}

// UsageAck acknowledges every batch with sequence <= Seq.
type UsageAck struct {
	Seq uint64 `json:"seq"`
}
