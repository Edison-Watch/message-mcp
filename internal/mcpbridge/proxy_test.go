package mcpbridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-meta/pkg/messagix"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"
	"go.mau.fi/util/exhttp"
)

// forwardProxy is a plain-HTTP forward proxy that answers every request
// itself and counts them.
func forwardProxy(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &hits
}

// socketClient builds a messagix client the way mautrix-meta's connector
// does (settings from the bridge, then GetNewProxy and UpdateProxy on
// connect) and returns the websocket HTTP client that the realtime socket
// captured when it was created, which UpdateProxy does not reach.
func socketClient(t *testing.T, settings exhttp.ClientSettings, proxyURL string) *http.Client {
	t.Helper()
	cli := messagix.NewClient(&cookies.Cookies{Platform: types.MessengerLiteIOS}, zerolog.Nop(),
		&messagix.Config{ClientSettings: settings})
	captured := cli.GetHTTP().GetWebsocketDialer().HTTPClient
	cli.GetHTTP().GetNewProxy = func(context.Context, string) (string, error) { return proxyURL, nil }
	if !cli.GetHTTP().UpdateProxy(context.Background(), "connect") {
		t.Fatal("UpdateProxy failed")
	}
	return captured
}

func get(c *http.Client) error {
	// .invalid never resolves, so only a proxied request can succeed.
	resp, err := c.Get("http://gateway.facebook.invalid/ws")
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func TestRealtimeSocketUsesProxy(t *testing.T) {
	proxyURL, hits := forwardProxy(t)
	c := New(nil, "test.local", t.TempDir(), zerolog.Nop())
	if err := c.UseProxy(proxyURL); err != nil {
		t.Fatal(err)
	}
	if err := get(socketClient(t, c.GetHTTPClientSettings(), proxyURL)); err != nil {
		t.Fatalf("realtime socket client went around the proxy: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("proxy saw %d requests, want 1", hits.Load())
	}
}

// Documents the mautrix-meta behaviour UseProxy works around: with plain
// settings, the socket's client stays direct even after UpdateProxy.
func TestRealtimeSocketBypassesProxyWithoutUseProxy(t *testing.T) {
	proxyURL, hits := forwardProxy(t)
	_ = get(socketClient(t, exhttp.SensibleClientSettings, proxyURL))
	if hits.Load() != 0 {
		t.Skip("mautrix-meta now proxies the realtime socket by itself; UseProxy may be unnecessary")
	}
}

func TestUseProxyRejectsBadURL(t *testing.T) {
	c := New(nil, "test.local", t.TempDir(), zerolog.Nop())
	if err := c.UseProxy("ftp://proxy.example:21"); err == nil {
		t.Fatal("want an error for an unsupported scheme")
	}
	if c.GetHTTPClientSettings().ProxyAddress != "" {
		t.Fatal("a rejected proxy was kept")
	}
}
