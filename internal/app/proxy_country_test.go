package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// With a per-country MESSAGE_MCP_PROXY, a proxied network's login needs the
// user's country. The first one is saved and fills in the user's proxy; a
// different one is refused while accounts are linked, so they never move.
func TestLoginNeedsCountry(t *testing.T) {
	t.Setenv(tools.ProxyEnv, "http://u-country={country}-sticky={session}-time=1d:pw@proxy.example:8080")
	h := setupProxied(t, policy.Config{}, false, true)
	alpha := h.nets["alpha"]
	if got := alpha.Bridge.Config.Proxy.URL; strings.Contains(got, "proxy.example") {
		t.Fatalf("no country saved, yet the proxy is %q", got)
	}

	if text, isErr := h.call("account_login_start", map[string]any{"network": "alpha"}); !isErr || !strings.Contains(text, "country is required") {
		t.Fatalf("login without a country: %v %s", isErr, text)
	}
	if text, isErr := h.call("account_login_start", map[string]any{"network": "alpha", "country": "GBR"}); !isErr || !strings.Contains(text, "two-letter") {
		t.Fatalf("login with a bad country: %v %s", isErr, text)
	}
	// A network that is not proxied needs none.
	h.ok("account_login_start", map[string]any{"network": "beta"})

	h.ok("account_login_start", map[string]any{"network": "alpha", "country": "gb"})
	h.ok("account_login_submit", map[string]any{"values": map[string]any{"username": "ana"}})
	got := alpha.Bridge.Config.Proxy.URL
	if !strings.Contains(got, "-country=GB-sticky=") || strings.Contains(got, "{") {
		t.Fatalf("proxy after the login: %q", got)
	}
	if raw, err := os.ReadFile(filepath.Join(h.dir, "proxy-country")); err != nil || strings.TrimSpace(string(raw)) != "GB" {
		t.Fatalf("saved country: %q %v", raw, err)
	}

	text, isErr := h.call("account_login_start", map[string]any{"network": "alpha", "country": "US"})
	if !isErr || !strings.Contains(text, "sign in from GB") {
		t.Fatalf("moving a linked account to another country: %v %s", isErr, text)
	}
	if alpha.Bridge.Config.Proxy.URL != got {
		t.Fatal("a refused country changed the proxy")
	}
	h.ok("account_login_start", map[string]any{"network": "alpha", "country": "GB"})

	// After a restart the user's proxy is the same: same country, same session.
	again, err := tools.NewProxyRoute(h.dir)
	if err != nil || again.URL() != got {
		t.Fatalf("after a restart: %q %v, want %q", again.URL(), err, got)
	}
}
