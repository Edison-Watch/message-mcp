package tools

import (
	"context"
	"testing"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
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
	return &Net{ID: "linkedin", Name: "LinkedIn", Note: "browser note",
		Prefs:  loginprefs.Prefs{BrowserFlow: "cookies", PasswordFlow: "password", PasswordNote: "password note"},
		Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: ids}}}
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
	// With no password flow (X), the browser flow stays the default without
	// a browser, even when the connector lists another flow first.
	x := netWithFlows("password", "cookies")
	x.PasswordFlow = ""
	if f := noBrowser.defaultFlow(x); f != "cookies" {
		t.Fatalf("no browser, no password flow: %q", f)
	}
	if f := remote.defaultFlow(x); f != "cookies" {
		t.Fatalf("remote, no password flow: %q", f)
	}
	plain := &Net{Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: []string{"qr", "phone"}}}}
	if f := local.defaultFlow(plain); f != "qr" {
		t.Fatalf("networks without preferences keep their first flow: %q", f)
	}
}

// Flows that need developer credentials (such as Slack's bot-token flow) are
// not advertised, but still work when named.
func TestHiddenFlows(t *testing.T) {
	n := netWithFlows("token", "email", "app")
	n.HiddenFlows = []string{"app"}
	got := (&Tools{}).advertisedFlows(n)
	if len(got) != 2 {
		t.Fatalf("got %d flows: %v", len(got), got)
	}
	for _, f := range got {
		if f.ID == "app" {
			t.Fatal("developer-credential flow advertised")
		}
	}
}

// A hidden flow is never the default, even when the connector lists it first.
func TestHiddenFlowNotDefault(t *testing.T) {
	n := &Net{Prefs: loginprefs.Prefs{HiddenFlows: []string{"app"}},
		Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: []string{"app", "qr"}}}}
	if f := (&Tools{}).defaultFlow(n); f != "qr" {
		t.Fatalf("default = %q, want qr", f)
	}
	// Nor when it is also named as the password or browser flow.
	n.PasswordFlow, n.BrowserFlow = "app", "app"
	if f := (&Tools{browser: "/usr/bin/chrome"}).defaultFlow(n); f != "qr" {
		t.Fatalf("hidden preferred flow: default = %q, want qr", f)
	}
}

func TestExistingFlowOnlyWithLocalBrowser(t *testing.T) {
	n := netWithFlows("password", "cookies")
	n.InboxURL = "https://www.linkedin.com/messaging/"
	local := &Tools{browser: "/browser"}
	if local.defaultFlow(n) != "password" {
		t.Fatal("expected the local linking form in the regular browser")
	}
	if flows := local.advertisedFlows(n); len(flows) != 3 || flows[2].ID != "existing" {
		t.Fatal("regular tab should be available as an explicit local option")
	}
	remote := &Tools{browser: "/browser"}
	remote.SetRemote(nil)
	for _, tt := range []*Tools{remote, {}} {
		if tt.defaultFlow(n) != "password" {
			t.Fatal("expected password without a local browser")
		}
		for _, flow := range tt.advertisedFlows(n) {
			if flow.ID == "existing" {
				t.Fatal("regular tab advertised without a local browser")
			}
		}
	}
}
