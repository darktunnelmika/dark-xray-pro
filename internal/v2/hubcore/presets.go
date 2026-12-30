package hubcore

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/sub"
)

// RealityKeys returns an X25519 key pair encoded the way Xray expects
// (unpadded URL-safe base64).
func RealityKeys() (private, public string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(k.Bytes()), enc.EncodeToString(k.PublicKey().Bytes()), nil
}

// PresetRequest describes an inbound in owner terms; the HUB fills in keys
// and every Xray detail.
type PresetRequest struct {
	Tag       string         `json:"tag"`
	NodeID    string         `json:"node_id"`
	Preset    string         `json:"preset"` // vless-reality-tcp | vless-reality-grpc | vless-reality-xhttp | vless-ws | trojan-ws
	Port      int            `json:"port"`
	SNI       string         `json:"sni"`  // REALITY target name, e.g. www.speedtest.net
	Path      string         `json:"path"` // ws/xhttp path or gRPC service name
	Remark    string         `json:"remark"`
	Endpoints []sub.Endpoint `json:"endpoints"`        // Direct and/or Tunnel addresses shown in subscriptions
	Cert      string         `json:"cert"`             // TLS presets: stored certificate id; SNI is the domain
	Stream    *StreamSpec    `json:"stream,omitempty"` // preset "custom": protocol, transport and security chosen separately
	// preset "template": the full inbound as written in the panel's form
	// (keys already made by POST /keys); Xray checks it on every node.
	Template json.RawMessage `json:"template,omitempty"`
	Meta     json.RawMessage `json:"meta,omitempty"`

	selfSigned bool   // set by CreatePreset when it issued the certificate itself
	selfPin    string // its SHA-256 fingerprint
}

// Presets lists what the panel offers.
var Presets = []string{"vless-reality-tcp", "vless-reality-grpc", "vless-reality-xhttp", "vless-ws", "vmess-ws", "vmess-tcp", "trojan-ws", "ss2022",
	"vless-tls-ws", "vless-tls-grpc", "vless-tls-xhttp", "vmess-tls-ws", "trojan-tls-tcp", "vless-tls-fallback", "vless-httpupgrade", "vless-tls-httpupgrade", "hysteria2", "wireguard", "socks", "http", "dokodemo", "amneziawg", "mtproto", "tuic"}

// BuildPreset renders the template and client metadata for a preset.
func BuildPreset(p PresetRequest) (template, meta []byte, err error) {
	if p.Port < 1 || p.Port > 65535 || len(p.Endpoints) == 0 {
		return nil, nil, fmt.Errorf("%w: port and at least one endpoint are required", ErrInvalid)
	}
	m := sub.Meta{Endpoints: p.Endpoints, Remark: p.Remark, Fingerprint: "chrome"}
	t := map[string]any{"listen": "0.0.0.0", "port": p.Port, "protocol": "vless", "settings": map[string]any{},
		"sniffing": map[string]any{"enabled": true, "destOverride": []string{"http", "tls", "quic"}}}
	reality := func(network string, extra map[string]any) error {
		if p.SNI == "" {
			return fmt.Errorf("%w: REALITY needs a target name (sni)", ErrInvalid)
		}
		priv, pub, err := RealityKeys()
		if err != nil {
			return err
		}
		sidb := make([]byte, 4)
		if _, err := rand.Read(sidb); err != nil {
			return err
		}
		sid := hex.EncodeToString(sidb)
		m.PublicKey, m.ShortID = pub, sid
		st := map[string]any{"network": network, "security": "reality", "realitySettings": map[string]any{
			"dest": p.SNI + ":443", "serverNames": []string{p.SNI}, "privateKey": priv, "shortIds": []string{sid}}}
		for k, v := range extra {
			st[k] = v
		}
		t["streamSettings"] = st
		return nil
	}
	tlsStream := func(network string, extra map[string]any) error {
		if p.Cert == "" || p.SNI == "" {
			return fmt.Errorf("%w: TLS presets need a certificate and its domain (sni)", ErrInvalid)
		}
		st := map[string]any{"network": network, "security": "tls", "tlsSettings": map[string]any{
			"serverName": p.SNI, "alpn": []string{"h2", "http/1.1"}, "certificates": []any{map[string]any{"dark_cert": p.Cert}}}}
		for k, v := range extra {
			st[k] = v
		}
		t["streamSettings"] = st
		return nil
	}
	path := p.Path
	switch p.Preset {
	case "custom":
		if p.Stream == nil {
			return nil, nil, fmt.Errorf("%w: a custom inbound needs its protocol, transport and security", ErrInvalid)
		}
		err = buildStream(p, t, &m)
	case "vless-tls-ws", "vmess-tls-ws":
		if path == "" {
			path = "/" + randomHex(6)
		}
		if p.Preset == "vmess-tls-ws" {
			t["protocol"] = "vmess"
		}
		err = tlsStream("ws", map[string]any{"wsSettings": map[string]any{"path": path}})
	case "vless-tls-httpupgrade":
		if path == "" {
			path = "/" + randomHex(6)
		}
		err = tlsStream("httpupgrade", map[string]any{"httpupgradeSettings": map[string]any{"path": path}})
		if err == nil {
			t["streamSettings"].(map[string]any)["tlsSettings"].(map[string]any)["alpn"] = []string{"http/1.1"}
		}
	case "vless-httpupgrade":
		// Plain HTTPUpgrade: a lighter WebSocket handshake for CDN fronts.
		if path == "" {
			path = "/" + randomHex(6)
		}
		t["streamSettings"] = map[string]any{"network": "httpupgrade", "security": "none", "httpupgradeSettings": map[string]any{"path": path}}
	case "vless-tls-grpc":
		if path == "" {
			path = randomHex(6)
		}
		err = tlsStream("grpc", map[string]any{"grpcSettings": map[string]any{"serviceName": path}})
	case "vless-tls-xhttp":
		if path == "" {
			path = "/" + randomHex(6)
		}
		err = tlsStream("xhttp", map[string]any{"xhttpSettings": map[string]any{"path": path, "mode": "auto"}})
	case "wireguard":
		// WireGuard (UDP). Path may name the tunnel subnet (default 10.66.0.0/16).
		subnet := "10.66.0.0/16"
		if p.Path != "" {
			if _, n, perr := net.ParseCIDR(p.Path); perr != nil || n.IP.To4() == nil {
				return nil, nil, fmt.Errorf("%w: the WireGuard subnet must be an IPv4 network such as 10.66.0.0/16", ErrInvalid)
			}
			subnet = p.Path
		}
		priv, pub, kerr := WGServerKeys()
		if kerr != nil {
			return nil, nil, kerr
		}
		t["protocol"] = "wireguard"
		t["settings"] = map[string]any{"secretKey": priv, "mtu": 1420}
		t[wgKey] = map[string]any{"subnet": subnet}
		m.PublicKey, m.MTU, m.Fingerprint = pub, 1420, ""
	case "hysteria2":
		// Hysteria2 over QUIC (UDP port). Without an uploaded certificate the
		// HUB issues a self-signed one and links ask clients to skip
		// verification (still encrypted, but not pinned to a CA).
		if p.Cert == "" {
			return nil, nil, fmt.Errorf("%w: hysteria2 needs a certificate", ErrInvalid)
		}
		if p.SNI == "" {
			return nil, nil, fmt.Errorf("%w: hysteria2 needs a server name (sni)", ErrInvalid)
		}
		t["protocol"] = "hysteria"
		t["settings"] = map[string]any{"version": 2}
		delete(t, "sniffing")
		t["sniffing"] = map[string]any{"enabled": true, "destOverride": []string{"http", "tls", "quic"}}
		t["streamSettings"] = map[string]any{"network": "hysteria", "security": "tls",
			"tlsSettings":      map[string]any{"serverName": p.SNI, "alpn": []string{"h3"}, "certificates": []any{map[string]any{"dark_cert": p.Cert}}},
			"hysteriaSettings": map[string]any{"version": 2}}
		m.Insecure, m.PinSHA256 = p.selfSigned, p.selfPin
	case "tuic":
		// TUIC v5 over QUIC (UDP port), run by the node agent beside Xray.
		// Certificates work as for Hysteria2.
		if p.Cert == "" {
			return nil, nil, fmt.Errorf("%w: tuic needs a certificate", ErrInvalid)
		}
		if p.SNI == "" {
			return nil, nil, fmt.Errorf("%w: tuic needs a server name (sni)", ErrInvalid)
		}
		t["protocol"] = "tuic"
		t["settings"] = map[string]any{"congestion_control": "bbr"}
		delete(t, "sniffing")
		t["streamSettings"] = map[string]any{"network": "tuic", "security": "tls",
			"tlsSettings": map[string]any{"serverName": p.SNI, "alpn": []string{"h3"}, "certificates": []any{map[string]any{"dark_cert": p.Cert}}}}
		m.Insecure, m.PinSHA256 = p.selfSigned, p.selfPin
	case "trojan-tls-tcp":
		t["protocol"] = "trojan"
		err = tlsStream("tcp", nil)
	case "vless-tls-fallback":
		// One TLS port for several protocols: VLESS TCP (vision) answers
		// directly; WebSocket requests are passed by path to internal
		// VLESS, VMess and Trojan inbounds (see render.go).
		t["settings"] = map[string]any{"flow": "xtls-rprx-vision"}
		if err = tlsStream("tcp", nil); err == nil {
			st := t["streamSettings"].(map[string]any)
			st["tlsSettings"].(map[string]any)["alpn"] = []string{"http/1.1"}
			t[fallbackKey] = []any{
				map[string]any{"name": "VLESS-WS", "protocol": "vless", "path": "/" + randomHex(6)},
				map[string]any{"name": "VMess-WS", "protocol": "vmess", "path": "/" + randomHex(6)},
				map[string]any{"name": "Trojan-WS", "protocol": "trojan", "path": "/" + randomHex(6)},
			}
		}
	case "vless-reality-tcp":
		t["settings"] = map[string]any{"flow": "xtls-rprx-vision"}
		err = reality("tcp", nil)
	case "vless-reality-grpc":
		if path == "" {
			path = randomHex(6)
		}
		err = reality("grpc", map[string]any{"grpcSettings": map[string]any{"serviceName": path}})
	case "vless-reality-xhttp":
		if path == "" {
			path = "/" + randomHex(6)
		}
		err = reality("xhttp", map[string]any{"xhttpSettings": map[string]any{"path": path, "mode": "auto"}})
	case "ss2022":
		// Shadowsocks 2022 with AES-128-GCM: no TLS layer, fits tunnels and
		// clients that cannot do REALITY.
		key := make([]byte, 16)
		if _, err := rand.Read(key); err != nil {
			return nil, nil, err
		}
		t["protocol"] = "shadowsocks"
		t["settings"] = map[string]any{"method": "2022-blake3-aes-128-gcm", "password": base64.StdEncoding.EncodeToString(key), "network": "tcp,udp"}
	case "vmess-tcp":
		t["protocol"] = "vmess"
		t["streamSettings"] = map[string]any{"network": "tcp", "security": "none"}
	case "vless-ws", "trojan-ws", "vmess-ws":
		if path == "" {
			path = "/" + randomHex(6)
		}
		switch p.Preset {
		case "trojan-ws":
			t["protocol"] = "trojan"
		case "vmess-ws":
			t["protocol"] = "vmess"
		}
		// Plain WebSocket is meant to sit behind a CDN or TLS front.
		t["streamSettings"] = map[string]any{"network": "ws", "security": "none", "wsSettings": map[string]any{"path": path}}
	case "amneziawg":
		// AmneziaWG: WireGuard with junk packets and changed headers that
		// DPI does not recognise. Runs beside Xray in the node agent (v2.6+).
		subnet := "10.67.0.0/16"
		if p.Path != "" {
			if _, n, perr := net.ParseCIDR(p.Path); perr != nil || n.IP.To4() == nil {
				return nil, nil, fmt.Errorf("%w: the tunnel subnet must be an IPv4 network such as 10.67.0.0/16", ErrInvalid)
			}
			subnet = p.Path
		}
		priv, pub, kerr := WGServerKeys()
		if kerr != nil {
			return nil, nil, kerr
		}
		ob := awgObfuscation()
		ob["secretKey"], ob["mtu"] = priv, 1280
		t["protocol"], t["settings"] = "amneziawg", ob
		delete(t, "sniffing")
		t[wgKey] = map[string]any{"subnet": subnet}
		m.PublicKey, m.MTU, m.Fingerprint = pub, 1280, ""
	case "mtproto":
		// Telegram proxy with fake TLS: one shared secret, like a SOCKS
		// proxy. SNI is the domain the proxy pretends to be.
		dom := p.SNI
		if dom == "" {
			dom = "www.google.com"
		}
		key := make([]byte, 16)
		if _, err := rand.Read(key); err != nil {
			return nil, nil, err
		}
		secret := "ee" + hex.EncodeToString(key) + hex.EncodeToString([]byte(dom))
		t["protocol"], t["settings"] = "mtproto", map[string]any{"secret": secret}
		delete(t, "sniffing")
		m.MTProtoSecret, m.Fingerprint = secret, ""
	case "socks", "http":
		// A plain proxy with one fixed account (never an open proxy).
		user, pass := "dark"+randomHex(3), randomHex(10)
		t["protocol"] = p.Preset
		if p.Preset == "socks" {
			t["settings"] = map[string]any{"auth": "password", "accounts": []any{map[string]any{"user": user, "pass": pass}}, "udp": true}
		} else {
			t["settings"] = map[string]any{"accounts": []any{map[string]any{"user": user, "pass": pass}}}
		}
		m.ProxyUser, m.ProxyPass, m.Fingerprint = user, pass, ""
	case "dokodemo":
		// Port forwarding: everything arriving on the port goes to Path
		// (host:port), e.g. a relay in front of another server.
		host, port, perr := net.SplitHostPort(strings.TrimSpace(p.Path))
		pn, _ := strconv.Atoi(port)
		if perr != nil || host == "" || pn < 1 || pn > 65535 {
			return nil, nil, fmt.Errorf("%w: port forwarding needs a target such as 1.2.3.4:443", ErrInvalid)
		}
		t["protocol"] = "dokodemo-door"
		t["settings"] = map[string]any{"address": host, "port": pn, "network": "tcp,udp"}
		delete(t, "sniffing")
		m.Target, m.Fingerprint = net.JoinHostPort(host, port), ""
	default:
		return nil, nil, fmt.Errorf("%w: unknown preset %q", ErrInvalid, p.Preset)
	}
	if err != nil {
		return nil, nil, err
	}
	if template, err = json.Marshal(t); err != nil {
		return nil, nil, err
	}
	meta, err = json.Marshal(m)
	return template, meta, err
}

// CreatePreset builds and stores a preset inbound.
func (s *Store) CreatePreset(ctx context.Context, p PresetRequest) error {
	customTLS := p.Preset == "custom" && p.Stream != nil && p.Stream.Security == "tls"
	if (p.Preset == "hysteria2" || p.Preset == "tuic" || customTLS) && p.Cert == "" {
		if p.SNI == "" {
			p.SNI = "www.bing.com"
		}
		id := p.Tag + "-self"
		pin, err := s.SelfSignedCert(ctx, id, p.SNI)
		if err != nil {
			return err
		}
		p.Cert, p.selfSigned, p.selfPin = id, true, pin
	}
	if p.Cert != "" {
		var x int
		if err := s.ro.QueryRowContext(ctx, `SELECT 1 FROM certs WHERE id=?`, p.Cert).Scan(&x); err != nil {
			return fmt.Errorf("%w: unknown certificate %q", ErrInvalid, p.Cert)
		}
	}
	if p.Preset == "template" {
		var t map[string]any
		if json.Unmarshal(p.Template, &t) != nil || t["protocol"] == nil {
			return fmt.Errorf("%w: the inbound form is incomplete", ErrInvalid)
		}
		t["port"] = p.Port
		meta := p.Meta
		if len(meta) == 0 {
			meta = []byte("{}")
		}
		// TLS without a stored certificate: issue a self-signed one, as for
		// Hysteria2; links then tell clients to skip CA checks.
		if st, _ := t["streamSettings"].(map[string]any); st != nil && st["security"] == "tls" {
			ts, _ := st["tlsSettings"].(map[string]any)
			if ts == nil {
				ts = map[string]any{}
				st["tlsSettings"] = ts
			}
			certs, _ := ts["certificates"].([]any)
			cur := ""
			if len(certs) > 0 {
				if c, ok := certs[0].(map[string]any); ok {
					cur, _ = c["dark_cert"].(string)
				}
			}
			if cur == "" || cur == "pending" {
				name, _ := ts["serverName"].(string)
				if name == "" {
					name = "www.bing.com"
					ts["serverName"] = name
				}
				id := p.Tag + "-self"
				pin, err := s.SelfSignedCert(ctx, id, name)
				if err != nil {
					return err
				}
				ts["certificates"] = []any{map[string]any{"dark_cert": id}}
				var m map[string]any
				if json.Unmarshal(meta, &m) != nil || m == nil {
					m = map[string]any{}
				}
				m["insecure"], m["pin_sha256"] = true, pin
				meta, _ = json.Marshal(m)
			}
		}
		tpl, _ := json.Marshal(t)
		return s.PutInboundMeta(ctx, p.Tag, p.NodeID, tpl, meta, true)
	}
	tpl, meta, err := BuildPreset(p)
	if err != nil {
		return err
	}
	return s.PutInboundMeta(ctx, p.Tag, p.NodeID, tpl, meta, true)
}

// Overview is the dashboard summary.
type Overview struct {
	Nodes, NodesOnline         int
	Clients, ClientsActive     int
	OnlineUsers                int          // the panel's own clients (owner's and resellers')
	OnlineShops                []ShopOnline // connected shops' clients, counted per shop
	TrafficToday, TrafficTotal int64
}

func (s *Store) Overview(ctx context.Context) (Overview, error) {
	var o Overview
	now := s.now()
	nodes, err := s.Nodes(ctx)
	if err != nil {
		return o, err
	}
	o.Nodes = len(nodes)
	for _, n := range nodes {
		if n.Online(now) {
			o.NodesOnline++
		}
	}
	clients, err := s.Clients(ctx)
	if err != nil {
		return o, err
	}
	o.Clients = len(clients)
	for _, c := range clients {
		if c.Enabled && c.Remaining != 0 && (c.EffectiveUntil == 0 || c.EffectiveUntil > now.Unix()) {
			o.ClientsActive++
		}
		if c.Online {
			o.OnlineUsers++
		}
		o.TrafficTotal += c.Usage.Up + c.Usage.Down
	}
	if o.OnlineShops, err = s.ShopsOnline(ctx); err != nil {
		return o, err
	}
	day := panelDay(now)
	err = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(up+down),0) FROM usage_daily WHERE day=?`, day).Scan(&o.TrafficToday)
	return o, err
}

// OnlineTotal is everyone online now: the panel's own clients and every
// connected shop's.
func (o Overview) OnlineTotal() int {
	n := o.OnlineUsers
	for _, x := range o.OnlineShops {
		n += x.Online
	}
	return n
}

// InboundView is an inbound without its private key.
type InboundView struct {
	Tag      string          `json:"tag"`
	NodeID   string          `json:"node_id"`
	Protocol string          `json:"protocol"`
	Network  string          `json:"network"`
	Security string          `json:"security"`
	Port     int             `json:"port"`
	Enabled  bool            `json:"enabled"`
	Meta     json.RawMessage `json:"meta"`
	Clients  int             `json:"clients"`
	Today    int64           `json:"traffic_today"`
	Total    int64           `json:"traffic_total"`
	Nodes    []string        `json:"nodes"`
	// Limits of the whole inbound (inblimits.go): 0 = none.
	CapBytes int64 `json:"cap_bytes"`
	CapUsed  int64 `json:"cap_used"`
	EndsUnix int64 `json:"ends_unix"`
	// Shared speed cap of the whole inbound per node, kbit/s; 0 = none.
	SpeedKbps int `json:"speed_kbps"`
}

func (s *Store) Inbounds(ctx context.Context) ([]InboundView, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT i.tag,i.node_id,i.template,i.meta,i.enabled,(SELECT COUNT(*) FROM client_inbounds ci WHERE ci.tag=i.tag),
(SELECT COALESCE(SUM(up+down),0) FROM inbound_traffic t WHERE t.tag IN (i.tag, i.tag||'__t') AND t.day=?),
(SELECT COALESCE(SUM(up+down),0) FROM inbound_traffic t WHERE t.tag IN (i.tag, i.tag||'__t')),
(SELECT COALESCE(group_concat(node_id),'') FROM (SELECT node_id FROM inbound_routes r WHERE r.tag=i.tag ORDER BY node_id)),
i.cap_bytes,i.cap_base,i.ends_unix,i.speed_kbps
FROM inbounds i ORDER BY i.tag`, panelDay(s.now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InboundView
	for rows.Next() {
		var v InboundView
		var tpl, meta string
		var nodes string
		var base int64
		if err := rows.Scan(&v.Tag, &v.NodeID, &tpl, &meta, &v.Enabled, &v.Clients, &v.Today, &v.Total, &nodes, &v.CapBytes, &base, &v.EndsUnix, &v.SpeedKbps); err != nil {
			return nil, err
		}
		var t struct {
			Protocol string `json:"protocol"`
			Port     int    `json:"port"`
			Stream   struct {
				Network  string `json:"network"`
				Security string `json:"security"`
			} `json:"streamSettings"`
		}
		_ = json.Unmarshal([]byte(tpl), &t)
		v.Protocol, v.Port, v.Network, v.Security, v.Meta = t.Protocol, t.Port, t.Stream.Network, t.Stream.Security, json.RawMessage(meta)
		v.Nodes = splitTags(nodes)
		v.CapUsed = max(v.Total-base, 0)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) DeleteInbound(ctx context.Context, tag string) error {
	r, err := s.db.ExecContext(ctx, `DELETE FROM inbounds WHERE tag=?`, tag)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.forgetGoneInbounds(ctx)
	return err
}

// awgObfuscation picks random AmneziaWG junk settings (the client gets the
// same values in its config): 3–8 junk packets of 40–70 bytes, padded
// handshakes and four distinct header values.
func awgObfuscation() map[string]any {
	rnd := func(lo, hi int) int {
		b := make([]byte, 2)
		_, _ = rand.Read(b)
		return lo + int(uint16(b[0])<<8|uint16(b[1]))%(hi-lo+1)
	}
	s1 := rnd(15, 150)
	s2 := rnd(15, 150)
	for s1+56 == s2 {
		s2 = rnd(15, 150)
	}
	hs := map[uint32]bool{}
	var h []uint32
	for len(h) < 4 {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		if v > 4 && !hs[v] {
			hs[v] = true
			h = append(h, v)
		}
	}
	return map[string]any{"jc": rnd(3, 8), "jmin": 40, "jmax": 70, "s1": s1, "s2": s2, "h1": h[0], "h2": h[1], "h3": h[2], "h4": h[3]}
}
