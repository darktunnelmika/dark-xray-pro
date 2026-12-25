package hubcore

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestOutboundFromLink(t *testing.T) {
	vm := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"DE vm","add":"de.example.com","port":"443","id":"11111111-2222-3333-4444-555555555555","net":"ws","path":"/ws","host":"cdn.example.com","tls":"tls"}`))
	cases := []struct{ link, proto, want string }{
		{"vless://11111111-2222-3333-4444-555555555555@1.2.3.4:443?type=tcp&security=reality&pbk=PK&sid=ab&sni=www.google.com&fp=chrome&flow=xtls-rprx-vision#Up%20DE", "vless", `"publicKey":"PK"`},
		{"vless://11111111-2222-3333-4444-555555555555@up.example.com:443?type=xhttp&security=tls&path=%2Fx&mode=packet-up#x", "vless", `"xhttpSettings"`},
		{"trojan://secret@tr.example.com:443?security=tls&type=grpc&serviceName=gs#tr", "trojan", `"serviceName":"gs"`},
		{"vmess://" + vm, "vmess", `"Host":"cdn.example.com"`},
		{"ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw")) + "@5.6.7.8:8388#ss1", "shadowsocks", `"method":"chacha20-ietf-poly1305"`},
		{"ss://2022-blake3-aes-128-gcm:a2V5@5.6.7.8:8388#ss2", "shadowsocks", `"password":"a2V5"`},
		{"socks://u:p@9.9.9.9:1080#s", "socks", `"user":"u"`},
	}
	for _, c := range cases {
		o, err := OutboundFromLink(c.link, "")
		if err != nil {
			t.Fatalf("%s: %v", c.link, err)
		}
		var cfg map[string]any
		_ = json.Unmarshal(o.Config, &cfg)
		if cfg["protocol"] != c.proto || cfg["tag"] != o.Tag || o.Tag == "" || !strings.Contains(string(o.Config), c.want) {
			t.Fatalf("%s → %s %s", c.link, o.Tag, o.Config)
		}
		// Xray v26.12.22 accepts only the flat settings form.
		set, _ := cfg["settings"].(map[string]any)
		if set == nil || set["address"] == nil || set["port"] == nil || set["vnext"] != nil || set["servers"] != nil || set["users"] != nil {
			t.Fatalf("%s: not the flat form: %s", c.link, o.Config)
		}
		if err := validateRouting(Routing{Outbounds: []RouteOutbound{o}}); err != nil {
			t.Fatalf("%s: routing refuses it: %v", c.link, err)
		}
	}
	if o, _ := OutboundFromLink("vless://u@1.2.3.4:443#Up DE", "mine"); o.Tag != "mine" {
		t.Fatal("explicit tag")
	}
	for _, bad := range []string{"hello", "vless://@1.2.3.4:443", "vless://u@host", "ss://zz"} {
		if _, err := OutboundFromLink(bad, ""); err == nil {
			t.Fatal("must refuse", bad)
		}
	}
}

// Outbounds saved before v2.149 in Xray's nested form come out flat.
func TestFlatOutbound(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"protocol":"vless","settings":{"vnext":[{"address":"a","port":443,"users":[{"id":"u","encryption":"none","flow":"xtls-rprx-vision"}]}]}}`,
			`{"protocol":"vless","settings":{"address":"a","encryption":"none","flow":"xtls-rprx-vision","id":"u","port":443}}`},
		{`{"protocol":"socks","settings":{"servers":[{"address":"b","port":1080,"users":[{"user":"x","pass":"y"}]}]}}`,
			`{"protocol":"socks","settings":{"address":"b","pass":"y","port":1080,"user":"x"}}`},
		{`{"protocol":"shadowsocks","settings":{"servers":[{"address":"c","port":8388,"method":"aes-128-gcm","password":"p"}]}}`,
			`{"protocol":"shadowsocks","settings":{"address":"c","method":"aes-128-gcm","password":"p","port":8388}}`},
		// already flat, and WireGuard's peers: untouched
		{`{"protocol":"vmess","settings":{"address":"d","id":"u","port":443}}`, `{"protocol":"vmess","settings":{"address":"d","id":"u","port":443}}`},
		{`{"protocol":"wireguard","settings":{"peers":[{"endpoint":"e:2408"}]}}`, `{"protocol":"wireguard","settings":{"peers":[{"endpoint":"e:2408"}]}}`},
	}
	for _, c := range cases {
		var m map[string]any
		_ = json.Unmarshal([]byte(c.in), &m)
		flatOutbound(m)
		got, _ := json.Marshal(m)
		if string(got) != c.want {
			t.Fatalf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

// The block outbound follows each node's Xray: blackhole up to v26.11.x, a
// blocking freedom firewall from v26.12.22 (blackhole is deprecated there).
func TestBlockOutbound(t *testing.T) {
	for v, want := range map[string]string{"": "blackhole", "26.11.9": "blackhole", "v26.12.1": "blackhole", "junk": "blackhole",
		"26.12.22": "freedom", "v26.12.22": "freedom", "26.12.30": "freedom", "27.1.2": "freedom", "26.13": "freedom"} {
		o := blockOutbound(v)
		if o["protocol"] != want || o["tag"] != "block" {
			t.Fatalf("%q: %v", v, o)
		}
		if want == "freedom" {
			b, _ := json.Marshal(o)
			if string(b) != `{"protocol":"freedom","settings":{"firewall":[{"action":"block","delay":0,"logLevel":"none"}]},"tag":"block"}` {
				t.Fatalf("%q: %s", v, b)
			}
		}
	}
}
