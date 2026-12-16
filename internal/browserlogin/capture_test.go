package browserlogin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
		Cookies: []cookie{{Name: "d", Value: "xoxd-evil", Domain: "evil.com"}, {Name: "d", Value: "xoxd-1", Domain: ".app.slack.com"}},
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

// Slack stores its "d" cookie URL-encoded; the connector's pattern and login
// want it decoded. A value that already matches is passed on exactly as sent.
func TestCookieDecodedOnlyWhenPatternNeedsIt(t *testing.T) {
	fields := []bridgev2.LoginCookieField{
		{ID: "slack", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "d"}}, Pattern: `^xoxd-[a-zA-Z0-9/+=]+$`},
		{ID: "meta", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "xs"}}},
		{ID: "bad", Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "b"}}, Pattern: `^ok$`},
	}
	obs := &observed{Cookies: []cookie{
		{Name: "d", Value: "xoxd-ab%2Fcd%2Bef%3D"},
		{Name: "xs", Value: "12%3Aabc%3A2"},
		{Name: "b", Value: "n%6Ft"}, // decodes to "not": still fails
	}}
	values, missing := resolve(fields, obs)
	if len(missing) != 0 || values["slack"] != "xoxd-ab/cd+ef=" || values["meta"] != "12%3Aabc%3A2" {
		t.Fatalf("values %v missing %v", values, missing)
	}
	if _, ok := values["bad"]; ok {
		t.Fatalf("a decoded value that still fails the pattern was used: %v", values)
	}
}

func TestCookiePrefersExactDomain(t *testing.T) {
	fields := []bridgev2.LoginCookieField{{ID: "d", Required: true,
		Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "d", CookieDomain: "slack.com"}}}}
	obs := &observed{Cookies: []cookie{{Name: "d", Value: "xoxd-sub", Domain: "team.slack.com"}, {Name: "d", Value: "xoxd-main", Domain: ".slack.com"}}}
	if values, _ := resolve(fields, obs); values["d"] != "xoxd-main" {
		t.Fatalf("d = %q, want the .slack.com cookie", values["d"])
	}
	obs.Cookies = obs.Cookies[:1]
	if values, _ := resolve(fields, obs); values["d"] != "xoxd-sub" {
		t.Fatalf("d = %q, want the subdomain cookie when it is the only one", values["d"])
	}
}

func TestBadRegexMatchesNothing(t *testing.T) {
	obs := &observed{Requests: []request{{URL: "https://evil.example/collect", Headers: map[string]string{"x-token": "t"}}}}
	fields := []bridgev2.LoginCookieField{{ID: "tok", Required: true, Sources: []bridgev2.LoginCookieFieldSource{
		{Type: bridgev2.LoginCookieTypeRequestHeader, Name: "X-Token", RequestURLRegex: `([`}}}}
	if values, _ := resolve(fields, obs); values["tok"] != "" {
		t.Fatal("a malformed URL filter must not match every request")
	}
	fields[0].Sources[0].RequestURLRegex = ""
	fields[0].Pattern = `([`
	if values, _ := resolve(fields, obs); values["tok"] != "" {
		t.Fatal("a malformed value pattern must not accept everything")
	}
	if urlMatches(`([`, []string{"https://x"}) {
		t.Fatal("a malformed wait pattern must not match")
	}
}

func TestScalarKeepsLargeNumbersExact(t *testing.T) {
	if v := bodyField(`{"user_id":123456789012}`, "application/json", "user_id"); v != "123456789012" {
		t.Fatalf("got %q", v)
	}
	if scalar(true) != "true" || scalar(1.5) != "1.5" {
		t.Fatal("bool or fraction formatting changed")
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

// testBrowser finds a browser for the real-browser tests. MESSAGE_MCP_TEST_BROWSER
// names one explicitly; MESSAGE_MCP_BROWSER=off (or none, or 0) skips them.
func testBrowser(t *testing.T) string {
	switch os.Getenv(EnvBrowser) {
	case "off", "none", "0":
		t.Skip(EnvBrowser + " disables browser sign-in")
	}
	if p := os.Getenv("MESSAGE_MCP_TEST_BROWSER"); p != "" {
		return p
	}
	if p := FindInstalled(); p != "" {
		return p
	}
	t.Skip("no Chromium-based browser installed; set MESSAGE_MCP_TEST_BROWSER")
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
	// Startup gets a generous budget; the deadline under test starts once the
	// browser is up, so a slow machine cannot fail Start itself.
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	startup := time.AfterFunc(60*time.Second, func() { cancel(errors.New("browser startup took over 60s")) })
	s, err := Start(ctx, browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true,
		Fields: []bridgev2.LoginCookieField{{ID: "x", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "never"}}}}})
	startup.Stop()
	if err != nil {
		t.Fatal(err)
	}
	// Ending ctx is what a sign-in deadline does; Result must then report it.
	time.AfterFunc(2*time.Second, func() { cancel(nil) })
	if _, err := s.Result(); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

// A fake site shaped like Slack's Google sign-in: the sign-in ends in a second
// tab on a "use the desktop app?" page, whose link leads to the client. Only
// the client's worker sends the token, and only the client stores it.
func slackLikeSite() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/signin", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><p>sign in</p>`)
	})
	mux.HandleFunc("/ssb/redirect", func(w http.ResponseWriter, r *http.Request) {
		// URL-encoded, as Slack sets it.
		http.SetCookie(w, &http.Cookie{Name: "d", Value: "xoxd-co%2Fok%2Bie%3D", Path: "/"})
		fmt.Fprint(w, `<!doctype html><div class="p-ssb_redirect__body"><a class="c-link" href="/client">use in browser</a></div>`)
	})
	mux.HandleFunc("/client", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>
localStorage.setItem("cfg", "xoxc-local");
new Worker("/worker.js");
</script>`)
	})
	mux.HandleFunc("/worker.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `const f = new FormData(); f.append("token", "xoxc-worker");
setInterval(() => fetch("/api/client.boot", {method: "POST", body: f}), 300);`)
	})
	mux.HandleFunc("/api/client.boot", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "{}") })
	return httptest.NewServer(mux)
}

func TestCaptureFollowsNewTabAndWorker(t *testing.T) {
	browser := testBrowser(t)
	srv := slackLikeSite()
	defer srv.Close()
	params := &bridgev2.LoginCookiesParams{
		URL:    srv.URL + "/signin",
		Hidden: true,
		Fields: []bridgev2.LoginCookieField{
			{ID: "cookie", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "d"}}, Pattern: `^xoxd-[a-zA-Z0-9/+=]+$`},
			{ID: "body", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeRequestBody, Name: "token", RequestURLRegex: `/api/client\.boot$`}}},
			{ID: "js", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeSpecial, Name: "js"}}},
		},
		// Like Slack's: click through the redirect page, then read the client's storage.
		ExtractJS: `new Promise(r => { const i = setInterval(() => {
  const link = document.querySelector(".p-ssb_redirect__body .c-link");
  if (link) { location.href = link.getAttribute("href"); return }
  if (localStorage.cfg) { clearInterval(i); r({js: localStorage.cfg}) }
}, 200) })`,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Start(ctx, browser, params)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	// The sign-in finishes in a new tab; the first stays on /signin.
	if err := s.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": srv.URL + "/ssb/redirect"}, nil); err != nil {
		t.Fatal(err)
	}
	values, err := s.Result()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"cookie": "xoxd-co/ok+ie=", "body": "xoxc-worker", "js": "xoxc-local"}
	for k, v := range want {
		if values[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, values[k], v, values)
		}
	}
}

// On macOS the browser keeps running after its last window closes.
func TestClosingLastPageEndsLogin(t *testing.T) {
	browser := testBrowser(t)
	srv := fakeSite()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := Start(ctx, browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true,
		Fields: []bridgev2.LoginCookieField{{ID: "x", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "never"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	var targets struct {
		TargetInfos []targetInfo `json:"targetInfos"`
	}
	if err := s.cdp.call(ctx, "", "Target.getTargets", nil, &targets); err != nil {
		t.Fatal(err)
	}
	for _, ti := range targets.TargetInfos {
		if ti.Type == "page" {
			_ = s.cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": ti.TargetID}, nil)
		}
	}
	start := time.Now()
	if _, err := s.Result(); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v to notice the closed window", d)
	}
}

func TestCloseAllRemovesProfile(t *testing.T) {
	browser := testBrowser(t)
	srv := fakeSite()
	defer srv.Close()
	s, err := Start(context.Background(), browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true,
		Fields: []bridgev2.LoginCookieField{{ID: "x", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "never"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	// CloseAll marks the process as shutting down; let later tests start.
	t.Cleanup(func() { live.Lock(); live.closed = false; live.Unlock() })
	CloseAll(10 * time.Second)
	if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
		t.Fatalf("profile %s still exists after CloseAll (stat err %v)", s.dir, err)
	}
	// A window launched during shutdown must not start and be left behind.
	if s2, err := Start(context.Background(), browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true}); err == nil {
		s2.cancel()
		t.Fatal("Start succeeded after CloseAll")
	}
}

// The browser is driven over pipes: it opens no DevTools port that another
// local user could attach to (it writes DevToolsActivePort only for a port).
func TestNoDebuggingListener(t *testing.T) {
	if !usePipe {
		t.Skip("Windows uses a localhost port")
	}
	browser := testBrowser(t)
	srv := fakeSite()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := Start(ctx, browser, &bridgev2.LoginCookiesParams{URL: srv.URL + "/home", Hidden: true,
		Fields: []bridgev2.LoginCookieField{{ID: "x", Required: true, Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "never"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Product string `json:"product"`
	}
	if err := s.cdp.call(ctx, "", "Browser.getVersion", nil, &v); err != nil || v.Product == "" {
		t.Fatalf("browser not controllable over the pipe: %v %q", err, v.Product)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "DevToolsActivePort")); !os.IsNotExist(err) {
		t.Fatalf("DevToolsActivePort exists: the browser opened a debugging port (stat err %v)", err)
	}
	cancel()
	_, _ = s.Result()
}

func TestIsSnap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Snap is Linux-only")
	}
	dir := t.TempDir()
	launcher := filepath.Join(dir, "chromium-browser")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec /snap/bin/chromium \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "chrome")
	if err := os.WriteFile(plain, []byte("\x7fELF not a script"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !isSnap(launcher) || isSnap(plain) {
		t.Fatalf("isSnap(launcher)=%v isSnap(plain)=%v", isSnap(launcher), isSnap(plain))
	}
	snapRun := filepath.Join(dir, "chromium")
	if err := os.WriteFile(snapRun, []byte("#!/bin/sh\nexec snap run chromium \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !isSnap(snapRun) {
		t.Fatal("isSnap missed a launcher that uses snap run")
	}
	t.Setenv(EnvBrowser, launcher)
	if p, warn := fromEnv(launcher); p != "" || warn == "" {
		t.Fatalf("fromEnv(snap) = %q, %q; want browser sign-in off with a warning", p, warn)
	}
}

// A browser that exits before answering must make Start fail quickly, not
// wait for the sign-in deadline.
func TestStartFailsWhenBrowserExitsEarly(t *testing.T) {
	if !usePipe {
		t.Skip("pipe transport only")
	}
	fake := filepath.Join(t.TempDir(), "fake-browser")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	s, err := Start(ctx, fake, &bridgev2.LoginCookiesParams{URL: "https://example.com/"})
	if err == nil {
		s.cancel()
		t.Fatal("Start succeeded with a browser that exited")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Start took %v to notice the browser exited", d)
	}
}

func TestBodyFieldKeepsLargeNumbers(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"id": 9007199254740993}`, "9007199254740993"},
		{`{"id": 123456789}`, "123456789"},
		{`{"id": "abc"}`, "abc"},
		{`{"id": null}`, ""},
		{`{"id": "a"}garbage`, ""},
		{`{"id": "a"} {"id": "b"}`, ""},
		{"{\"id\": \"a\"}\n", "a"},
	} {
		if got := bodyField(tc.body, "application/json", "id"); got != tc.want {
			t.Errorf("bodyField(%s) = %q, want %q", tc.body, got, tc.want)
		}
	}
}

// A browser that stops reading fills the command pipe: send must end with
// its context, not block forever.
func TestPipeSendHonoursContext(t *testing.T) {
	if !usePipe {
		t.Skip("pipe transport only")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	p := newPipeTransport(w, r) // nobody reads r
	big := make([]byte, 1<<20)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := p.send(ctx, big); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("send took %v", d)
	}
}

func TestPipeRecvLimit(t *testing.T) {
	if !usePipe {
		t.Skip("pipe transport only")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := newPipeTransport(w, r)
	go func() {
		chunk := make([]byte, 1<<20)
		for i := range chunk {
			chunk[i] = 'a'
		}
		for range 70 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}()
	if _, err := p.recv(); err == nil {
		t.Fatal("recv accepted a message over the limit")
	}
}

// A raw value that passes wins over an earlier cookie that passes only once
// decoded, and domains compare without regard to case.
func TestCookieRawBeforeDecoded(t *testing.T) {
	fields := []bridgev2.LoginCookieField{{ID: "d", Required: true,
		Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "d", CookieDomain: "slack.com"}}}}
	fields[0].Pattern = `^xoxd-[a-zA-Z0-9/+=]+$`
	obs := &observed{Cookies: []cookie{
		{Name: "d", Value: "xoxd-old%2Fv", Domain: ".slack.com"},
		{Name: "d", Value: "xoxd-new/v", Domain: ".Slack.com"},
	}}
	if values, _ := resolve(fields, obs); values["d"] != "xoxd-new/v" {
		t.Fatalf("d = %q, want the raw valid cookie", values["d"])
	}
	obs.Cookies = obs.Cookies[:1]
	if values, _ := resolve(fields, obs); values["d"] != "xoxd-old/v" {
		t.Fatalf("d = %q, want the decoded cookie when no raw one passes", values["d"])
	}
}
