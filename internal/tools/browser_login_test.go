package tools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	if ls.page != nil {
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

// Both regular-tab flows launch once without debugging or profile flags.
// Status polls must reuse the same form, even across verification steps.
func TestExistingBrowserTab(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a mock browser")
	}
	t.Run("linking form", func(t *testing.T) { checkRegularTab(t, "") })
	t.Run("inbox", func(t *testing.T) { checkRegularTab(t, "https://www.linkedin.com/messaging/") })
}

func checkRegularTab(t *testing.T, inbox string) {
	t.Helper()
	dir := t.TempDir()
	browser := filepath.Join(dir, "browser")
	if err := os.WriteFile(browser, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$0.args\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	args := browser + ".args"
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "linkedin", Name: "LinkedIn", Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}},
		tabBrowser: browser, inboxURL: inbox,
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
			URL: "https://linkedin.com/login", Fields: []bridgev2.LoginCookieField{{ID: "session", Required: true}},
		}},
	}
	if inbox == "" {
		ls.step = credentialsStep("")
	}
	first := formStatus(t, ls)
	link, _ := first["login_url"].(string)
	if first["status"] != "waiting_for_user" || !strings.HasPrefix(link, "http://127.0.0.1:") || first["note"] != nil {
		t.Fatalf("expected a regular tab plus local form: %v", first)
	}
	if inbox == "" {
		ls.step = credentialsStep("Try again")
	} else if first["browser_url"] != inbox {
		t.Fatalf("expected inbox URL, got %v", first)
	}
	if next := formStatus(t, ls); next["login_url"] != first["login_url"] || ls.capture != nil {
		t.Fatalf("unexpected status or isolated browser: %v", next)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(args)
		if len(got) > 0 || time.Now().After(deadline) {
			if err != nil || strings.Count(string(got), "\n") != 1 {
				t.Fatalf("browser arguments = %q, err = %v", got, err)
			}
			arg := strings.TrimSuffix(string(got), "\n")
			if inbox != "" {
				if arg != inbox {
					t.Fatalf("wrong inbox URL: %q", arg)
				}
				break
			}
			file, err := url.Parse(arg)
			if err != nil || file.Scheme != "file" || strings.Contains(arg, link) {
				t.Fatal("expected a private redirect file in browser arguments")
			}
			body, err := os.ReadFile(file.Path)
			if err != nil || !strings.Contains(string(body), "url="+link) {
				t.Fatal("missing form redirect")
			}
			if info, err := os.Stat(file.Path); err != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatal("redirect file must be private")
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRegularTabFailureAndApprovalGuidance(t *testing.T) {
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "linkedin", Name: "LinkedIn"},
		tabBrowser: filepath.Join(t.TempDir(), "missing"), step: credentialsStep(""),
	}
	first := formStatus(t, ls)
	link := first["login_url"].(string)
	if !strings.Contains(first["next"].(string), "login_url") {
		t.Fatal("a launched process does not guarantee a visible tab")
	}
	deadline := time.Now().Add(3 * time.Second)
	for formStatus(t, ls)["note"] == nil {
		if time.Now().After(deadline) {
			t.Fatal("launch failure did not surface")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if page := getPage(t, link); !strings.Contains(page, "Connect LinkedIn") {
		t.Fatal("launch failure should leave a working form")
	}
	ls.mu.Lock()
	ls.tabOpenErr = nil
	ls.step = &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeDisplayAndWait,
		DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: bridgev2.LoginDisplayTypeCode, Data: "123"}}
	ls.mu.Unlock()
	status := formStatus(t, ls)
	if status["login_url"] != link || !strings.Contains(status["next"].(string), "code") {
		t.Fatal("lost the connector's approval instructions")
	}
	ls.mu.Lock()
	ls.inboxURL = "https://www.linkedin.com/messaging/"
	ls.step = credentialsStep("")
	ls.mu.Unlock()
	if status := formStatus(t, ls); !strings.Contains(status["next"].(string), "Give the user login_url") {
		t.Fatal("the inbox was opened, so follow-up steps must share the form link")
	}
}
