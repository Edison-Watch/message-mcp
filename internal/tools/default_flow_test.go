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
	return &Net{ID: "slack", Name: "Slack", Note: "browser note", BrowserFlow: "token", PasswordFlow: "email",
		PasswordNote: "email note", Advanced: []string{"app"},
		Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: ids}}}
}

func TestDefaultFlow(t *testing.T) {
	n := netWithFlows("email", "token", "app")
	local := &Tools{browser: "/usr/bin/chrome"}
	if f := local.defaultFlow(n); f != "token" || local.loginNote(n) != "browser note" {
		t.Fatalf("local with browser: %q %q", f, local.loginNote(n))
	}
	noBrowser := &Tools{}
	if f := noBrowser.defaultFlow(n); f != "email" || noBrowser.loginNote(n) != "email note" {
		t.Fatalf("no browser: %q %q", f, noBrowser.loginNote(n))
	}
	remote := &Tools{browser: "/usr/bin/chrome"}
	remote.SetRemote(nil)
	if f := remote.defaultFlow(n); f != "email" {
		t.Fatalf("remote mode must not use the browser flow: %q", f)
	}
	plain := &Net{Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: []string{"qr", "phone"}}}}
	if f := local.defaultFlow(plain); f != "qr" {
		t.Fatalf("networks without preferences keep their first flow: %q", f)
	}
}

func TestAdvancedFlowsHidden(t *testing.T) {
	for _, f := range advertisedFlows(netWithFlows("email", "token", "app")) {
		if f.ID == "app" {
			t.Fatal("developer-token flow advertised")
		}
	}
	if got := len(advertisedFlows(netWithFlows("email", "token", "app"))); got != 2 {
		t.Fatalf("got %d flows", got)
	}
}
