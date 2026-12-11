//go:build !noline

package networks_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/app"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/secure"
)

func lineDef(t *testing.T) networks.Def {
	t.Helper()
	for _, def := range networks.All() {
		if def.ID == "line" {
			return def
		}
	}
	t.Fatal("LINE not registered in the default build")
	return networks.Def{}
}

// The LINE connector must load with our config and offer QR login first, so
// account_login_start without a flow gives the scan-and-PIN login.
func TestLineOffersQRLoginFirst(t *testing.T) {
	def := lineDef(t)
	conn := def.New()
	if _, err := app.LoadConfig(def, conn); err != nil {
		t.Fatal(err)
	}
	flows := conn.GetLoginFlows()
	if len(flows) != 2 || flows[0].ID != "dev.highest.matrix.line.qr_login" || flows[1].ID != "dev.highest.matrix.line.email_login" {
		t.Fatalf("want QR flow first, then email: %+v", flows)
	}
	if def.Server != "line.mcp.local" || conn.GetName().NetworkID != "line" {
		t.Fatalf("unexpected IDs: %s %s", def.Server, conn.GetName().NetworkID)
	}
}

// The LINE connector refuses to start unless the Matrix side implements
// MatrixConnectorWithServer; the in-process bridge must satisfy it. Starting
// needs no network access (login does).
func TestLineBridgeStarts(t *testing.T) {
	box, err := secure.New(bytes.Repeat([]byte{7}, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	n, err := app.StartNetwork(t.Context(), lineDef(t), t.TempDir(), box, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	n.Bridge.StopWithTimeout(5 * time.Second)
}
