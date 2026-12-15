package tools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

// testBrowser: see the browserlogin package's tests.
func testBrowser(t *testing.T) string {
	switch os.Getenv(browserlogin.EnvBrowser) {
	case "off", "none", "0":
		t.Skip(browserlogin.EnvBrowser + " disables browser sign-in")
	}
	if p := os.Getenv("MESSAGE_MCP_TEST_BROWSER"); p != "" {
		return p
	}
	if p := browserlogin.FindInstalled(); p != "" {
		return p
	}
	t.Skip("no Chromium-based browser installed; set MESSAGE_MCP_TEST_BROWSER")
	return ""
}

// A cookies step is completed in the browser and submitted without the user
// ever seeing the token, and without a manual form being opened.
func TestCookieStepUsesBrowser(t *testing.T) {
	browser := testBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "signed-in", Path: "/"})
		fmt.Fprint(w, "<!doctype html>Welcome back")
	}))
	defer srv.Close()
	got := make(chan map[string]string, 1)
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "linkedin", Name: "LinkedIn", Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}}, browser: browser,
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
			URL: srv.URL, Hidden: true, // no display in CI
			Fields: []bridgev2.LoginCookieField{{ID: "session", Required: true,
				Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "session"}}}},
		}},
		proc: cookieTestLogin{submit: func(values map[string]string) (*bridgev2.LoginStep, error) {
			got <- values
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}},
	}
	if d := formStatus(t, ls); d["status"] != "processing" || d["login_url"] != nil {
		t.Fatalf("first status: %v", d)
	}
	select {
	case v := <-got:
		if v["session"] != "signed-in" {
			t.Fatalf("connector got %v", v)
		}
	case <-time.After(45 * time.Second):
		t.Fatal("browser capture did not submit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for formStatus(t, ls)["status"] != "complete" {
		if time.Now().After(deadline) {
			t.Fatalf("status never completed: %v", formStatus(t, ls))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ls.form != nil {
		t.Fatal("a manual form was opened")
	}
}

// When the browser cannot start, the manual form is the fallback and says why.
func TestBrowserFailureFallsBackToForm(t *testing.T) {
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "linkedin", Name: "LinkedIn", Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}}, browser: "/nonexistent/browser",
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
			URL: "https://www.linkedin.com", Fields: []bridgev2.LoginCookieField{{ID: "li_at", Required: true}},
		}},
		proc: cookieTestLogin{submit: func(map[string]string) (*bridgev2.LoginStep, error) { return nil, nil }},
	}
	if d := formStatus(t, ls); d["status"] != "waiting_for_user" || d["login_url"] != nil {
		t.Fatalf("first poll should report the window opening: %v", d)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		d := formStatus(t, ls)
		if d["login_url"] != nil && d["note"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected form fallback with a note: %v", d)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A CAPTCHA-only step cannot be typed into a form.
func TestFormCanSatisfy(t *testing.T) {
	special := &bridgev2.LoginStep{CookiesParams: &bridgev2.LoginCookiesParams{Fields: []bridgev2.LoginCookieField{{ID: "captcha_token", Required: true,
		Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeSpecial, Name: "captcha_token"}}}}}}
	if formCanSatisfy(special) {
		t.Fatal("special-only field should need a browser")
	}
	special.CookiesParams.Fields[0].Sources = append(special.CookiesParams.Fields[0].Sources,
		bridgev2.LoginCookieFieldSource{Type: bridgev2.LoginCookieTypeCookie, Name: "d"})
	if !formCanSatisfy(special) {
		t.Fatal("a cookie source can be typed")
	}
}

// Only networks with a BrowserFlow use the browser: others keep the
// pasted-cookie form even when a browser is available.
func TestNetworkWithoutBrowserFlowKeepsForm(t *testing.T) {
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "instagram", Name: "Instagram"}, browser: "/nonexistent/browser",
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
			URL: "https://www.instagram.com", Fields: []bridgev2.LoginCookieField{{ID: "sessionid", Required: true}},
		}},
		proc: cookieTestLogin{submit: func(map[string]string) (*bridgev2.LoginStep, error) { return nil, nil }},
	}
	if d := formStatus(t, ls); d["login_url"] == nil || d["note"] != nil || ls.capture != nil {
		t.Fatalf("expected the plain form and no browser: %v", d)
	}
}

// A cookies step without parameters must not reach the browser path, which
// reads them, and must not crash the login.
func TestCookiesStepWithoutParamsSkipsBrowser(t *testing.T) {
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "linkedin", Name: "LinkedIn", Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}}, browser: "/nonexistent/browser",
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies},
		proc: cookieTestLogin{submit: func(map[string]string) (*bridgev2.LoginStep, error) { return nil, nil }},
	}
	_, _ = ls.result("")
	if ls.capture != nil {
		t.Fatal("browser capture started without parameters")
	}
}
