package tools

import (
	"context"
	"testing"

	"maunium.net/go/mautrix/bridgev2"
)

// flowsConnector is a NetworkConnector that only lists login flows.
type flowsConnector struct {
	bridgev2.NetworkConnector
	ids []string
}

func (f flowsConnector) GetLoginFlows() []bridgev2.LoginFlow {
	var out []bridgev2.LoginFlow
	for _, id := range f.ids {
		out = append(out, bridgev2.LoginFlow{ID: id})
	}
	return out
}

func (f flowsConnector) CreateLogin(context.Context, *bridgev2.User, string) (bridgev2.LoginProcess, error) {
	return nil, nil
}

func netWithFlows(ids ...string) *Net {
	return &Net{ID: "linkedin", Name: "LinkedIn", Note: "browser note", BrowserFlow: "cookies", PasswordFlow: "password",
		PasswordNote: "password note",
		Bridge:       &bridgev2.Bridge{Network: flowsConnector{ids: ids}}}
}

func TestDefaultFlow(t *testing.T) {
	n := netWithFlows("password", "cookies")
	local := &Tools{browser: "/usr/bin/chrome"}
	if f := local.defaultFlow(n); f != "cookies" || local.loginNote(n) != "browser note" {
		t.Fatalf("local with browser: %q %q", f, local.loginNote(n))
	}
	noBrowser := &Tools{}
	if f := noBrowser.defaultFlow(n); f != "password" || noBrowser.loginNote(n) != "password note" {
		t.Fatalf("no browser: %q %q", f, noBrowser.loginNote(n))
	}
	remote := &Tools{browser: "/usr/bin/chrome"}
	remote.SetRemote(nil)
	if f := remote.defaultFlow(n); f != "password" {
		t.Fatalf("remote mode must not use the browser flow: %q", f)
	}
	plain := &Net{Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: []string{"qr", "phone"}}}}
	if f := local.defaultFlow(plain); f != "qr" {
		t.Fatalf("networks without preferences keep their first flow: %q", f)
	}
}

// Flows that need developer credentials (Messenger's raw-cookie flow, Slack's
// bot token) are not advertised, but still work when named.
func TestAdvancedFlowsHidden(t *testing.T) {
	n := netWithFlows("facebook", "messenger-lite", "messenger")
	n.Advanced = []string{"messenger"}
	got := advertisedFlows(n)
	if len(got) != 2 {
		t.Fatalf("got %d flows: %v", len(got), got)
	}
	for _, f := range got {
		if f.ID == "messenger" {
			t.Fatal("developer-credential flow advertised")
		}
	}
}
