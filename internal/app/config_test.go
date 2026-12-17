package app

import (
	"testing"

	meta "go.mau.fi/mautrix-meta/pkg/connector"
	instagram "go.mau.fi/mautrix-meta/pkg/igconnector"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// Messenger restores encrypted history after the user's PIN: its connector
// must have e2ee_backfill on, and the bridge's backfill queue must run, since
// a chat's encrypted history and its older unencrypted history come in
// separate batches. Other networks keep the queue fully off.
func TestMessengerRestoresEncryptedHistory(t *testing.T) {
	for _, def := range networks.All() {
		conn := def.New()
		cfg, err := LoadConfig(def, conn)
		if err != nil {
			t.Fatalf("%s: %v", def.ID, err)
		}
		if def.ID == "messenger" {
			if !conn.(*meta.MetaConnector).Config.E2EEBackfill {
				t.Error("messenger: e2ee_backfill is off")
			}
			q := cfg.Bridge.Backfill.Queue
			if !q.Enabled || q.MaxBatches <= 0 || q.BatchDelay <= 0 || q.BatchSize <= 0 {
				t.Errorf("messenger: queue = %+v, want on, with a positive batch size and delay and a batch cap", q)
			}
		} else if cfg.Bridge.Backfill.Queue.AnyEnabled() {
			t.Errorf("%s: backfill queue on", def.ID)
		}
	}
}

// MESSAGE_MCP_PROXY reaches Meta's networks only: Messenger (with its
// encrypted chat connection) and Instagram. Other networks would refuse to
// start with a proxy their connector does not support.
func TestProxyForMetaOnly(t *testing.T) {
	const proxy = "http://user:secret@proxy.example:8080"
	t.Setenv(tools.ProxyEnv, proxy)
	for _, def := range networks.All() {
		conn := def.New()
		cfg, err := LoadConfig(def, conn)
		if err != nil {
			t.Fatalf("%s: %v", def.ID, err)
		}
		_, canProxy := conn.(bridgev2.ProxyingNetwork)
		switch def.ID {
		case "messenger", "instagram":
			// The bridge, which the connectors ask, reads cfg.Bridge.Proxy.
			if cfg.Bridge.Proxy.URL != proxy || !canProxy {
				t.Errorf("%s: proxy %q, connector supports one: %v", def.ID, cfg.Bridge.Proxy.URL, canProxy)
			}
		default:
			if cfg.Proxy.IsConfigured() || cfg.Bridge.Proxy.IsConfigured() {
				t.Errorf("%s: proxy set", def.ID)
			}
		}
		if def.ID == "messenger" && !conn.(*meta.MetaConnector).Config.ProxyE2EE {
			t.Error("messenger: the encrypted chat connection goes around the proxy")
		}
		if def.ID == "messenger" && !conn.(*meta.MetaConnector).Config.ProxyMedia {
			t.Error("messenger: media downloads go around the proxy")
		}
		if def.ID == "instagram" && !conn.(*instagram.IGConnector).Config.ProxyMedia {
			t.Error("instagram: media downloads go around the proxy")
		}
	}
	t.Setenv(tools.ProxyEnv, "")
	for _, def := range networks.All() {
		cfg, err := LoadConfig(def, def.New())
		if err != nil {
			t.Errorf("%s without a proxy: %v", def.ID, err)
		} else if cfg.Bridge.Proxy.IsConfigured() {
			t.Errorf("%s without a proxy: proxy set %+v", def.ID, cfg.Proxy)
		}
	}
}
