package tools

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

func TestProxyFromEnv(t *testing.T) {
	for raw, want := range map[string]browserProxy{
		"":                                 {},
		"http://proxy.example:8080":        {server: "http://proxy.example:8080"},
		"http://u:p%40ss@proxy.example:80": {server: "http://proxy.example:80", user: "u", pass: "p@ss"},
		"https://u:p@proxy.example:443":    {server: "https://proxy.example:443", user: "u", pass: "p"},
		"socks5://proxy.example:1080":      {server: "socks5://proxy.example:1080"},
		"socks5h://proxy.example:1080":     {server: "socks5://proxy.example:1080"},
	} {
		t.Setenv(ProxyEnv, raw)
		got, err := proxyFromEnv()
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if raw == "" {
			if got != nil {
				t.Fatalf("no proxy set, got %+v", got)
			}
			continue
		}
		if *got != want {
			t.Errorf("%q: got %+v, want %+v", raw, *got, want)
		}
	}
	// Chrome has no way to give a SOCKS proxy a password: refuse rather than
	// go around it. No error repeats the password.
	for _, raw := range []string{"socks5://u:hunter22@proxy.example:1080", "ftp://u:hunter22@proxy.example", "http://u:hunter22@:8080"} {
		t.Setenv(ProxyEnv, raw)
		if _, err := proxyFromEnv(); err == nil || strings.Contains(err.Error(), "hunter22") {
			t.Errorf("%q: %v", raw, err)
		}
	}
	t.Setenv(ProxyEnv, "socks5://u:hunter22@proxy.example:1080")
	if _, err := startCloudBrowser(t.Context(), browserOptions{start: "https://www.facebook.com/", allow: func(*url.URL) bool { return true }}); err == nil {
		t.Fatal("the browser started without the proxy the operator set")
	}
}

// With MESSAGE_MCP_PROXY set, the server's browser loads pages through the
// proxy, and gives the proxy its password when asked.
func TestCloudBrowserUsesProxy(t *testing.T) {
	if !cloudBrowserAvailable() {
		t.Skip("no Chrome on this machine")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html>Hello")
	}))
	t.Cleanup(site.Close)
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:s3cret"))
	var asked, through atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != want {
			asked.Add(1)
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if !strings.HasPrefix(r.RequestURI, site.URL) {
			http.Error(w, "not the site", http.StatusForbidden)
			return
		}
		through.Add(1)
		r.RequestURI = ""
		r.Header.Del("Proxy-Authorization")
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	proxyURL, _ := url.Parse(proxy.URL)
	t.Setenv(ProxyEnv, "http://user:s3cret@"+proxyURL.Host)

	siteURL, _ := url.Parse(site.URL)
	b, err := startCloudBrowser(t.Context(), browserOptions{start: site.URL + "/",
		allow: func(u *url.URL) bool { return u.Host == siteURL.Host }})
	if err != nil {
		t.Fatal(err)
	}
	defer b.stop()
	for deadline := time.Now().Add(10 * time.Second); b.pageAddress() != site.URL; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the page did not load through the proxy (asked %d, through %d)", asked.Load(), through.Load())
		}
	}
	if through.Load() == 0 || asked.Load() == 0 {
		t.Fatalf("expected the proxy to ask for its password, then carry the page: asked %d, through %d", asked.Load(), through.Load())
	}
}

// Every step of a network's sign-in page carries its note (Meta's "Was
// this you?" warning), and the page says whose it is.
func TestPageNote(t *testing.T) {
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger", Prefs: loginprefs.Prefs{PageNote: "Tap Yes, it was me."}},
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{{ID: "password", Type: bridgev2.LoginInputFieldTypePassword}}}},
		proc: cookieTestLogin{}}
	link := rawStatus(t, ls)["login_url"].(string)
	page := getPage(t, link)
	for _, want := range []string{`<p class="note">Tap Yes, it was me.</p>`, `<p class="brand">SealGate Messages</p>`, "Connect Facebook Messenger · SealGate Messages", "Connect your Facebook Messenger account"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "#1877f2") {
		t.Error("the page uses Facebook's blue")
	}
}

// Pages built outside view(), like "This sign-in was canceled.", still say
// whose they are.
func TestCanceledPageHasBrand(t *testing.T) {
	rec := httptest.NewRecorder()
	renderPage(rec, http.StatusBadRequest, pageView{Network: "Facebook Messenger", Failed: true, Error: "This sign-in was canceled."})
	page := rec.Body.String()
	for _, want := range []string{"Connect Facebook Messenger · SealGate Messages", `<p class="brand">SealGate Messages</p>`, "Your agent never sees your Facebook Messenger credentials."} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
}

// A wrong proxy password is given once per request, not again and again.
func TestCloudBrowserWrongProxyPassword(t *testing.T) {
	if !cloudBrowserAvailable() {
		t.Skip("no Chrome on this machine")
	}
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	t.Cleanup(proxy.Close)
	proxyURL, _ := url.Parse(proxy.URL)
	t.Setenv(ProxyEnv, "http://user:wrong@"+proxyURL.Host)
	b, err := startCloudBrowser(t.Context(), browserOptions{start: "http://site.invalid/",
		allow: func(u *url.URL) bool { return u.Host == "site.invalid" }})
	if err != nil {
		t.Fatal(err)
	}
	defer b.stop()
	for deadline := time.Now().Add(10 * time.Second); asked.Load() == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the browser never reached the proxy")
		}
	}
	time.Sleep(3 * time.Second) // long enough for a loop to show
	// About a dozen: Chrome's own retries of the page, each answered once.
	// Answering every challenge instead runs to some 75 before Chrome stops.
	if n := asked.Load(); n == 0 || n > 30 {
		t.Fatalf("the proxy was asked %d times; want each request answered once, not a loop", n)
	}
}

// When the server's browser can't start, the page says so, and the server
// log has the cause.
func TestBrowserStartFailureLogged(t *testing.T) {
	if !cloudBrowserAvailable() {
		t.Skip("no Chrome on this machine")
	}
	// A proxy setting Chrome can't use stops the browser before it starts.
	t.Setenv(ProxyEnv, "socks5://u:hunter22@proxy.example:1080")
	var logged syncBuffer
	ls := &loginSession{ctx: t.Context(), step: googleStep(), proc: cookieTestLogin{},
		net: &Net{ID: "messenger", Name: "Facebook Messenger", Bridge: &bridgev2.Bridge{Log: zerolog.New(&logged)}}}
	link := rawStatus(t, ls)["login_url"].(string)
	linkURL, _ := url.Parse(link)
	postForm(t, link, "http://"+linkURL.Host, url.Values{"action": {"browser"}}, http.StatusOK)
	if page := getPage(t, link); !strings.Contains(page, "Could not start the browser on the server. Try again in a moment.") {
		t.Fatalf("expected the error on the page:\n%s", page)
	}
	if got := logged.String(); !strings.Contains(got, "Could not start the browser on the server") || !strings.Contains(got, "SOCKS proxy with a password") {
		t.Fatalf("expected the cause in the log, got %q", got)
	}
	if strings.Contains(logged.String(), "hunter22") {
		t.Fatalf("the proxy password reached the log: %q", logged.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type inputTestLogin struct {
	bridgev2.LoginProcess
	submit func(map[string]string) (*bridgev2.LoginStep, error)
}

func (p inputTestLogin) SubmitUserInput(_ context.Context, values map[string]string) (*bridgev2.LoginStep, error) {
	return p.submit(values)
}

// A failed step is logged without what the agent submitted, which the
// network's error may quote; a sign-in shut down on purpose is no failure.
func TestSignInFailureLog(t *testing.T) {
	var logged syncBuffer
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	step := &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
		Fields: []bridgev2.LoginInputDataField{{ID: "answer", Type: bridgev2.LoginInputFieldTypeUsername}}}}
	ls := &loginSession{ctx: ctx, step: step,
		net: &Net{ID: "messenger", Name: "Facebook Messenger", Bridge: &bridgev2.Bridge{Log: zerolog.New(&logged)}},
		proc: inputTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			return nil, errors.New("no account for " + v["answer"])
		}}}
	for _, answer := range []string{"Vasiliki", "Ana"} {
		ls.step, ls.err = step, nil
		if err := ls.submit(map[string]string{"answer": answer}); err == nil {
			t.Fatal("expected the submit to fail")
		}
		got := logged.String()
		if !strings.Contains(got, "The sign-in failed") || strings.Contains(got, answer) {
			t.Fatalf("expected the failure logged without %q, got %q", answer, got)
		}
	}

	// Shut down mid-step: nothing more is logged.
	before := len(logged.String())
	cancel()
	ls.logFailure("The sign-in failed while waiting", context.Canceled, nil)
	if got := logged.String(); len(got) != before {
		t.Fatalf("a shut-down sign-in was logged as a failure: %q", got[before:])
	}
}

// A sign-in on the page that fails is logged with the network's own error,
// not the short text the page shows, and without what the user typed.
func TestPageSignInFailureLogsCause(t *testing.T) {
	var logged syncBuffer
	step := &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
		Fields: []bridgev2.LoginInputDataField{{ID: "username", Type: bridgev2.LoginInputFieldTypeEmail}, {ID: "password", Type: bridgev2.LoginInputFieldTypePassword}}}}
	ls := &loginSession{ctx: t.Context(), step: step,
		net: &Net{ID: "messenger", Name: "Facebook Messenger", Bridge: &bridgev2.Bridge{Log: zerolog.New(&logged)}},
		proc: inputTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			return nil, errors.New("bloks request failed for " + v["username"] + ": status 503")
		}}}
	link := rawStatus(t, ls)["login_url"].(string)
	linkURL, _ := url.Parse(link)
	postForm(t, link, "http://"+linkURL.Host, url.Values{"username": {"dina@example.com"}, "password": {"s3cret-pass"}}, http.StatusBadRequest)
	got := logged.String()
	if !strings.Contains(got, "status 503") {
		t.Fatalf("expected the network's error in the log, got %q", got)
	}
	if strings.Contains(got, "dina@example.com") || strings.Contains(got, "s3cret-pass") {
		t.Fatalf("what the user typed reached the log: %q", got)
	}
}
