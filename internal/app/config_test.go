package app

import (
	"testing"

	meta "go.mau.fi/mautrix-meta/pkg/connector"

	"github.com/Edison-Watch/message-mcp/internal/networks"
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
