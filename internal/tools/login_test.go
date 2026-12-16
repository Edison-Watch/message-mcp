package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

func TestQRStepReturnsImage(t *testing.T) {
	dir := t.TempDir()
	step := &bridgev2.LoginStep{
		Type:                 bridgev2.LoginStepTypeDisplayAndWait,
		DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: bridgev2.LoginDisplayTypeQR, Data: "sgnl://linkdevice?uuid=test"},
	}
	res, err := stepResult("signal", step, nil, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 2 {
		t.Fatalf("want text + image, got %d parts", len(res.Content))
	}
	img, ok := res.Content[1].(mcp.ImageContent)
	if !ok || img.MIMEType != "image/png" {
		t.Fatalf("second part is not a PNG: %#v", res.Content[1])
	}
	png, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil || !strings.HasPrefix(string(png), "\x89PNG") {
		t.Fatalf("not a PNG: %v", err)
	}
	if _, err := os.Stat(dir + "/signal-login-qr.png"); err != nil {
		t.Fatalf("QR not saved for clients without image support: %v", err)
	}
	text := res.Content[0].(mcp.TextContent).Text
	if !strings.Contains(text, `"status": "waiting_for_user"`) || !strings.Contains(text, "qr_image_path") {
		t.Fatalf("unexpected text: %s", text)
	}
}

type cookieTestLogin struct {
	bridgev2.LoginProcess
	submit func(map[string]string) (*bridgev2.LoginStep, error)
}

func (p cookieTestLogin) SubmitCookies(_ context.Context, values map[string]string) (*bridgev2.LoginStep, error) {
	return p.submit(values)
}

func TestCookieLoginUsesLocalForm(t *testing.T) {
	for _, reject := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		const value = "test-cookie-value"
		ls := &loginSession{
			ctx: ctx, net: &Net{ID: "twitter", Name: "X"},
			step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
				URL: "https://x.com", Fields: []bridgev2.LoginCookieField{{ID: "ct0", Required: true}},
			}},
			proc: cookieTestLogin{submit: func(values map[string]string) (*bridgev2.LoginStep, error) {
				if values["ct0"] != value {
					t.Error("connector did not receive the submitted cookie")
				}
				if reject {
					return nil, errors.New("upstream error containing " + value)
				}
				return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
			}},
		}
		if err := ls.submit(map[string]string{"ct0": value}); err == nil {
			t.Fatal("MCP submission accepted on cookie step")
		}
		d := formStatus(t, ls)
		link, ok := d["login_url"].(string)
		if !ok || d["status"] != "waiting_for_user" || d["fields"] != nil || formStatus(t, ls)["login_url"] != link {
			t.Fatal("expected stable local form link without cookie fields")
		}
		u, err := url.Parse(link)
		if err != nil || u.Hostname() != "127.0.0.1" {
			t.Fatal("expected loopback URL")
		}
		resp, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), `name="ct0"`) {
			t.Fatal("expected cookie entry field")
		}
		postForm(t, link, "https://unrelated.example", url.Values{"ct0": {value}}, http.StatusForbidden)
		wantStatus, wantCode := "complete", http.StatusOK
		if reject {
			wantStatus, wantCode = "failed", http.StatusBadRequest
		}
		postForm(t, link, "http://"+u.Host, url.Values{"ct0": {value}}, wantCode)
		if got := formStatus(t, ls)["status"]; got != wantStatus {
			t.Fatalf("got %v, want %s", got, wantStatus)
		}
		cancel()
	}
}

func formStatus(t *testing.T, ls *loginSession) map[string]any {
	t.Helper()
	res, err := ls.result("")
	if err != nil {
		t.Fatal(err)
	}
	raw := res.Content[0].(mcp.TextContent).Text
	if strings.Contains(raw, "test-cookie-value") {
		t.Fatal("cookie leaked through login status")
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

var stepNonce = regexp.MustCompile(`name="step" value="([^"]*)"`)

// postForm submits the sign-in page as a browser would: it loads the page
// first and posts back the step nonce it was rendered with.
func postForm(t *testing.T, link, origin string, values url.Values, want int) {
	t.Helper()
	if values == nil {
		values = url.Values{}
	}
	// A page with no form (a step without fields, or one being checked) has
	// no step to submit; the post then goes without one, and says so below.
	noStep := ""
	if !values.Has("step") {
		resp, err := http.Get(link)
		if err != nil {
			t.Fatalf("loading the page for its step: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if m := stepNonce.FindSubmatch(body); m != nil {
			values.Set("step", string(m[1]))
		} else {
			noStep = fmt.Sprintf(" (posted without a step: the page, %d, had none)", resp.StatusCode)
		}
	}
	req, err := http.NewRequest("POST", link, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want || strings.Contains(string(body), "test-cookie-value") {
		t.Fatalf("unexpected form response %d, want %d%s", resp.StatusCode, want, noStep)
	}
}

func TestWebviewRequired(t *testing.T) {
	// X signs in through a browser window; with none available (here: no
	// browser), a step only a browser can finish must say so, not open a form.
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "twitter", Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}},
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{JSRequired: true}}}
	d := formStatus(t, ls)
	if d["status"] != "unsupported_step" || d["login_url"] != nil || ls.page != nil || !strings.Contains(d["next"].(string), "browser") {
		t.Fatalf("expected supported fallback without opening a listener: %v", d)
	}
}

// Networks without browser sign-in (here Instagram) refuse a JSRequired step
// too, with their own message, and open no form.
func TestWebviewRequiredWithoutBrowserFlow(t *testing.T) {
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "instagram"},
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{JSRequired: true}}}
	d := formStatus(t, ls)
	if d["status"] != "unsupported_step" || d["login_url"] != nil || ls.page != nil || !strings.Contains(d["next"].(string), "webview") {
		t.Fatalf("expected unsupported_step without a form: %v", d)
	}
}

type blockingCookieLogin struct {
	bridgev2.LoginProcess
	entered   chan context.Context
	release   chan struct{}
	cancelled chan struct{}
}

func (p *blockingCookieLogin) SubmitCookies(ctx context.Context, _ map[string]string) (*bridgev2.LoginStep, error) {
	p.entered <- ctx
	<-p.release
	return nil, ctx.Err()
}
func (p *blockingCookieLogin) Cancel() { close(p.cancelled) }

func TestStopDuringCookieVerification(t *testing.T) {
	p := &blockingCookieLogin{entered: make(chan context.Context, 1), release: make(chan struct{}), cancelled: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ls := &loginSession{ctx: ctx, cancel: cancel, net: &Net{ID: "test"}, proc: p, step: &bridgev2.LoginStep{
		Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{},
	}}
	link := formStatus(t, ls)["login_url"].(string)
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); postForm(t, link, "http://"+u.Host, nil, http.StatusBadRequest) }()
	var verifyCtx context.Context
	select {
	case verifyCtx = <-p.entered:
	case <-time.After(5 * time.Second):
		close(p.release)
		t.Fatal("verification did not start")
	}
	deadline, ok := verifyCtx.Deadline()
	if !ok || time.Until(deadline) > loginVerificationTimeout || time.Until(deadline) < loginVerificationTimeout-5*time.Second || verifyCtx.Err() != nil {
		t.Error("verification did not get its own deadline")
	}
	// A second submission while the first is being checked is dropped, and
	// the browser sees the page as it is now.
	postForm(t, link, "http://"+u.Host, nil, http.StatusOK)
	if got := formStatus(t, ls)["status"]; got != "processing" {
		t.Errorf("poll returned %v during verification", got)
	}
	go ls.stop()
	<-verifyCtx.Done()
	select {
	case <-p.cancelled:
		t.Error("connector cancelled while SubmitCookies was active")
	default:
	}
	close(p.release)
	select {
	case <-p.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("connector cleanup did not finish")
	}
	<-done
	if err := ls.transition(ls.currentStep(), func() (*bridgev2.LoginStep, error) { t.Fatal("called cancelled connector"); return nil, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale call: %v", err)
	}
}

type pinLogin struct{ cookieTestLogin }

func (p pinLogin) SubmitUserInput(ctx context.Context, values map[string]string) (*bridgev2.LoginStep, error) {
	if values["pin"] != "fictional-pin" {
		return nil, errors.New("unexpected input")
	}
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
}

func TestCookieLoginContinuesWithPrivatePIN(t *testing.T) {
	next := &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
		Fields: []bridgev2.LoginInputDataField{{ID: "pin", Type: bridgev2.LoginInputFieldType2FACode}}}}
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "test"}, proc: pinLogin{cookieTestLogin{submit: func(map[string]string) (*bridgev2.LoginStep, error) { return next, nil }}},
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{}}}
	send := func(d map[string]any, values url.Values) {
		t.Helper()
		link := d["login_url"].(string)
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		postForm(t, link, "http://"+u.Host, values, http.StatusOK)
	}
	send(formStatus(t, ls), nil)
	d := formStatus(t, ls)
	if d["fields"] != nil || d["status"] != "waiting_for_user" || ls.submit(map[string]string{"pin": "fictional-pin"}) == nil {
		t.Fatal("PIN was requested or accepted through MCP")
	}
	send(d, url.Values{"pin": {"fictional-pin"}})
	if formStatus(t, ls)["status"] != "complete" {
		t.Fatal("PIN did not complete login")
	}
}

// testHost is a FormHost backed by an httptest server, standing in for the
// remote server's public router.
type testHost struct {
	srv    *httptest.Server
	mu     sync.Mutex
	routes map[string]http.Handler
}

func newTestHost(t *testing.T) *testHost {
	h := &testHost{routes: map[string]http.Handler{}}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		route := h.routes[r.URL.Path]
		h.mu.Unlock()
		if route == nil {
			http.NotFound(w, r)
			return
		}
		route.ServeHTTP(w, r)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *testHost) Origin() string { return h.srv.URL }
func (h *testHost) Mount(path string, handler http.Handler) func() {
	h.mu.Lock()
	h.routes[path] = handler
	h.mu.Unlock()
	return func() { h.mu.Lock(); delete(h.routes, path); h.mu.Unlock() }
}

func TestCookieFormOnPublicHost(t *testing.T) {
	host := newTestHost(t)
	const value = "remote-cookie-value"
	ls := &loginSession{
		ctx: t.Context(), net: &Net{ID: "twitter", Name: "X"}, formHost: host,
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
			URL: "https://x.com", Fields: []bridgev2.LoginCookieField{{ID: "ct0", Required: true}},
		}},
		proc: cookieTestLogin{submit: func(values map[string]string) (*bridgev2.LoginStep, error) {
			if values["ct0"] != value {
				t.Error("connector did not receive the cookie")
			}
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}},
	}
	link := formStatus(t, ls)["login_url"].(string)
	if !strings.HasPrefix(link, host.srv.URL+"/login/") {
		t.Fatalf("form not on the public host: %s", link)
	}
	resp, err := http.Get(link)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET form: %v %v", err, resp)
	}
	resp.Body.Close()
	postForm(t, link, "https://evil.example", url.Values{"ct0": {"remote-cookie-value"}}, http.StatusForbidden)
	postForm(t, link, host.srv.URL, url.Values{"ct0": {"remote-cookie-value"}}, http.StatusOK)
	if got := formStatus(t, ls)["status"]; got != "complete" {
		t.Fatalf("status %v", got)
	}
	// The login has ended, so a replay is refused.
	postForm(t, link, host.srv.URL, url.Values{"ct0": {"remote-cookie-value"}}, http.StatusGone)
}
