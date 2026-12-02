package nodeagent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// Hub is what the agent needs from the HUB. It is an interface so tests and
// a HUB outage can be simulated without a network.
type Hub interface {
	Sync(ctx context.Context, req wire.SyncRequest) (wire.SyncResponse, error)
	DeliverUsage(ctx context.Context, b wire.UsageBatch) (wire.UsageAck, error)
}

// HTTPHub is the HTTPS client. The HUB certificate is pinned with a private
// CA file; the per-Node token is sent as a bearer credential.
type HTTPHub struct {
	BaseURL string
	NodeID  string
	Token   string
	Client  *http.Client
	// gzipOK: the HUB said it reads gzip bodies (wire.HeaderGzip).
	gzipOK atomic.Bool
}

// gzipMin: smaller bodies go as they are; compressing them saves nothing.
const gzipMin = 1024

// NewHTTPHub builds a client that trusts only caFile (if given).
func NewHTTPHub(baseURL, nodeID, token, caFile, serverName string) (*HTTPHub, error) {
	if !strings.HasPrefix(baseURL, "https://") {
		return nil, errors.New("hub URL must use https")
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: serverName}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("hub CA file has no certificate")
		}
		tc.RootCAs = pool
	}
	tr := &http.Transport{TLSClientConfig: tc, ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	// A long path can drop an established connection without a word; the
	// agent then kept sending into it for minutes while new connections
	// worked fine. Ping a quiet connection and give it up when the ping is
	// not answered.
	tr.HTTP2 = &http.HTTP2Config{SendPingTimeout: 10 * time.Second, PingTimeout: 8 * time.Second}
	return &HTTPHub{BaseURL: strings.TrimRight(baseURL, "/"), NodeID: nodeID, Token: token, Client: &http.Client{Transport: tr, Timeout: 20 * time.Second}}, nil
}

func (h *HTTPHub) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	// Replies come gzipped by themselves (Go's client asks for gzip and
	// unpacks it); the body is compressed only once the HUB has said it
	// reads gzip, so an older HUB never gets one.
	zipped := false
	if h.gzipOK.Load() && len(body) >= gzipMin {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if _, err := zw.Write(body); err == nil && zw.Close() == nil {
			body, zipped = buf.Bytes(), true
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if zipped {
		req.Header.Set("Content-Encoding", "gzip")
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	req.Header.Set(wire.HeaderNodeID, h.NodeID)
	resp, err := h.Client.Do(req)
	if err != nil {
		h.dropConnections() // never reuse the connection a request just failed on
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.Header.Get(wire.HeaderGzip) == "1":
		h.gzipOK.Store(true)
	case zipped && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnsupportedMediaType):
		// The HUB behind this address no longer reads gzip (a downgrade or
		// another HUB): send plain JSON from the next request on.
		h.gzipOK.Store(false)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		h.dropConnections()
		return err
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(data)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("hub %s: %s: %s", path, resp.Status, msg)
	}
	return json.Unmarshal(data, out)
}

// dropConnections closes the kept connections to the hub, so the next
// request dials a new one.
func (h *HTTPHub) dropConnections() {
	if t, ok := h.Client.Transport.(interface{ CloseIdleConnections() }); ok {
		t.CloseIdleConnections()
	}
}

func (h *HTTPHub) Sync(ctx context.Context, req wire.SyncRequest) (wire.SyncResponse, error) {
	var out wire.SyncResponse
	err := h.post(ctx, wire.PathSync, req, &out)
	return out, err
}

func (h *HTTPHub) DeliverUsage(ctx context.Context, b wire.UsageBatch) (wire.UsageAck, error) {
	var out wire.UsageAck
	err := h.post(ctx, wire.PathUsage, b, &out)
	return out, err
}
