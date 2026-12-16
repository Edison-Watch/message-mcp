package app

import (
	"testing"

	meta "go.mau.fi/mautrix-meta/pkg/connector"

	"github.com/Edison-Watch/message-mcp/internal/networks"
)

// Messenger restores encrypted history after the user's PIN: its connector
// must have e2ee_backfill on, and the bridge must run the backfills the
// connector asks for. Other networks keep the queue fully off.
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
			if !cfg.Bridge.Backfill.Queue.Manual || cfg.Bridge.Backfill.Queue.Enabled {
				t.Errorf("messenger: queue = %+v, want manual only", cfg.Bridge.Backfill.Queue)
			}
		} else if cfg.Bridge.Backfill.Queue.AnyEnabled() {
			t.Errorf("%s: backfill queue on", def.ID)
		}
	}
}
