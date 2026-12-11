package browserlogin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
)

func TestResolve(t *testing.T) {
	fields := []bridgev2.LoginCookieField{
		{ID: "d", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "d", CookieDomain: "slack.com"}}, Pattern: `^xoxd-`},
		{ID: "tok", Required: true, Sources: []bridgev2.LoginCookieFieldSource{
			{Type: bridgev2.LoginCookieTypeSpecial, Name: "fi.mau.tok"},
			{Type: bridgev2.LoginCookieTypeRequestBody, Name: "token", RequestURLRegex: `/api/`},
		}},
		{ID: "opt", Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeLocalStorage, Name: "k"}}},
	}
	obs := &observed{
		Cookies: []cookie{{Name: "d", Value: "nope", Domain: "evil.com"}, {Name: "d", Value: "xoxd-1", Domain: ".app.slack.com"}},
		Requests: []request{
			{URL: "https://x.slack.com/api/a", Body: "token=old", ContentType: "application/x-www-form-urlencoded"},
			{URL: "https://x.slack.com/other", Body: `{"token":"wrong"}`},
		},
	}
	values, missing := resolve(fields, obs)
	if len(missing) != 0 || values["d"] != "xoxd-1" || values["tok"] != "old" {
		t.Fatalf("values %v missing %v", values, missing)
	}
	if _, ok := values["opt"]; ok {
		t.Fatal("optional field invented")
	}
	obs.Extracted = map[string]string{"fi.mau.tok": "new"}
	if values, _ = resolve(fields, obs); values["tok"] != "new" {
		t.Fatalf("special source should win: %v", values)
	}
	obs.Cookies = nil
	if _, missing = resolve(fields, obs); len(missing) != 1 || missing[0] != "d" {
		t.Fatalf("missing %v", missing)
	}
}

func TestBodyField(t *testing.T) {
	if v := bodyField(`{"token":"a","n":3}`, "application/json", "n"); v != "3" {
		t.Fatal(v)
	}
	mp := "--B\r\nContent-Disposition: form-data; name=\"token\"\r\n\r\nxoxc-9\r\n--B--\r\n"
	if v := bodyField(mp, "multipart/form-data; boundary=B", "token"); v != "xoxc-9" {
		t.Fatal(v)
	}
}

func testBrowser(t *testing.T) string {
	if p := Find(); p != "" {
		return p
	}
	for _, p := range []string{"/opt/pw-browsers/chromium"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("no Chromium-based browser installed")
	return ""
}

// A fake sign-in site: the "user" signs in (simulated by page script), which
// sets a cookie, stores a key, calls an API and lands on /home.
func fakeSite() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/signin", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sess", Value: "cookie-123", Path: "/"})
		fmt.Fprint(w, `<!doctype html><script>
localStorage.setItem("ls_key", "ls-456");
fetch("/api/boot", {method: "POST", headers: {"Content-Type": "application/json", "X-Auth": "hdr-789"},
  body: JSON.stringify({token: "xoxc-body"})}).then(() => setTimeout(() => location.href = "/home", 300));
</script>`)
	})
	mux.HandleFunc("/api/boot", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "{}") })
	mux.HandleFunc("/home", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>window.secret = "js-000"</script>`)
	})
	return httptest.NewServer(mux)
}

func TestCaptureInRealBrowser(t *testing.T) {
	browser := testBrowser(t)
	srv := fakeSite()
	defer srv.Close()
	params := &bridgev2.LoginCookiesParams{
		URL:       srv.URL + "/signin",
		UserAgent: "message-mcp-test/1.0",
		Hidden:    !hasDisplay(), // a visible window like real logins when a display exists
		Fields: []bridgev2.LoginCookieField{
			{ID: "cookie", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "sess"}}},
			{ID: "local", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeLocalStorage, Name: "ls_key"}}},
			{ID: "header", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeRequestHeader, Name: "X-Auth", RequestURLRegex: `/api/boot$`}}},
			{ID: "ua", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeRequestHeader, Name: "User-Agent", RequestURLRegex: `/api/boot$`}}},
			{ID: "body", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeRequestBody, Name: "token", RequestURLRegex: `/api/boot$`}}, Pattern: `^xoxc-`},
			{ID: "js", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeSpecial, Name: "js"}}},
		},
		ExtractJS:         `new Promise(r => { const i = setInterval(() => { if (window.secret) { clearInterval(i); r({js: window.secret}) } }, 100) })`,
		WaitForURLPattern: `/home$`,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Start(ctx, browser, params)
	if err != nil {
		t.Fatal(err)
	}
	values, err := s.Result()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"cookie": "cookie-123", "local": "ls-456", "header": "hdr-789",
		"ua": "message-mcp-test/1.0", "body": "xoxc-body", "js": "js-000"}
	for k, v := range want {
		if values[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, values[k], v, values)
		}
	}
}

func TestCaptureTimesOut(t *testing.T) {
	browser := testBrowser(t)
	srv := fakeSite()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	s, err := Start(ctx, browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true,
		Fields: []bridgev2.LoginCookieField{{ID: "x", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "never"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Result(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
