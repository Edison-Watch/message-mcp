package tools

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
)

// noCloudBrowser makes the Google step fall back to the paste page.
func noCloudBrowser(t *testing.T) {
	t.Helper()
	cloudBrowserAvailable = func() bool { return false }
	t.Cleanup(func() { cloudBrowserAvailable = func() bool { return chromePath() != "" } })
}

func TestSandboxFailure(t *testing.T) {
	for msg, want := range map[string]bool{
		"chrome failed to start:\n[1:1:FATAL:zygote_host_impl_linux.cc(127)] No usable sandbox! ...": true,
		"chrome failed to start:\nFailed to move to new namespace: errno = Operation not permitted":  true,
		// Railway, 2026-12-17: the sandbox's user-namespace check refused.
		"chrome failed to start:\n[25:25:1217/104620.691593:FATAL:sandbox/linux/services/credentials.cc:137] Check failed: . : Permission denied (13)": true,
		"chrome failed to start:\n[1:1:ERROR:ozone_platform.cc] Missing X server or $DISPLAY":                                                          false,
		"context deadline exceeded": false,
	} {
		if got := sandboxFailure(errors.New(msg)); got != want {
			t.Errorf("sandboxFailure(%q) = %v", msg, got)
		}
	}
}

func TestProviderPages(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://accounts.google.com/v3/signin":        true,
		"https://accounts.google.co.uk/CheckCookie":    true,
		"https://www.google.de/":                       true,
		"https://accounts.youtube.com/accounts/SetSID": true,
		"https://m.facebook.com/oauth2/redirect/":      true,
		"http://accounts.google.com/":                  false,
		"https://google.evil.com/":                     false,
		"https://169.254.169.254/":                     false,
		"https://localhost/":                           false,
		"https://notgoogle.com/":                       false,
	} {
		u, _ := url.Parse(raw)
		if googleSignInPage(u) != want {
			t.Errorf("googleSignInPage(%s) = %v", raw, !want)
		}
	}
	for raw, want := range map[string]bool{
		"https://static.xx.fbcdn.net/rsrc.php/v4/x.js": true,
		"https://connect.facebook.net/sdk.js":          true,
		"https://ssl.gstatic.com/accounts/ui/logo.png": true,
		"http://static.xx.fbcdn.net/x.js":              false,
		"https://fbcdn.net.evil.com/x.js":              false,
		"http://169.254.169.254/latest/meta-data/":     false,
		"http://localhost:8080/login/x":                false,
	} {
		u, _ := url.Parse(raw)
		if providerResource(u) != want {
			t.Errorf("providerResource(%s) = %v", raw, !want)
		}
	}
	for raw, want := range map[string]bool{
		"https://m.facebook.com/oauth2/redirect/?state=S&code=C":               false,
		"https://www.facebook.com/oauth2/redirect?error=access_denied&state=S": true,
		"https://m.facebook.com/oauth2/redirect/#error=access_denied":          true,
		"https://m.facebook.com/home.php?error=x":                              false,
		"https://evilfacebook.com/oauth2/redirect/?error=x":                    false,
	} {
		u, _ := url.Parse(raw)
		if metaOAuthError(u) != want {
			t.Errorf("metaOAuthError(%s) = %v", raw, !want)
		}
	}
}

// The whole Google step in a real Chrome: open the browser from the sign-in
// page, see its screen, type into it, and finish when the "provider" sends
// the browser to the app link, either from a page script or a redirect.
func TestVerifyWithGoogleInCloudBrowser(t *testing.T) {
	if !cloudBrowserAvailable() {
		t.Skip("no Chrome on this machine")
	}
	for _, how := range []string{"script", "redirect", "built"} {
		t.Run(how, func(t *testing.T) { cloudBrowserRun(t, how) })
	}
}

func cloudBrowserRun(t *testing.T, how string) {
	// A host off the allowlist, as the server's own network would be. The
	// provider's pages try to load from it in every way a page can.
	var internalHits, pixelHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalHits.Add(1)
	}))
	t.Cleanup(internal.Close)
	// The "provider": a form that returns to /oauth2/redirect/, which answers
	// with the app link as Facebook does.
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/oauth2/redirect") {
			link := "fb://auth-platform-continue/?context_data=" + url.QueryEscape(r.URL.Query().Get("code")) + "&state=" + r.URL.Query().Get("state")
			switch how {
			case "redirect":
				http.Redirect(w, r, link, http.StatusFound)
				return
			case "built":
				// Only Chrome's "Failed to launch" console entry shows the link.
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, `<script>window.location.href = ["fb:", "", "auth-platform-continue", "?context_data=" + "`+url.QueryEscape(r.URL.Query().Get("code"))+`" + "&state=S"].join("/");</script>`)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<script>window.location.href = "`+strings.ReplaceAll(strings.ReplaceAll(link, "/", `\/`), "&", `\u0026`)+`";</script>`)
			return
		}
		if r.URL.Path == "/pixel" {
			pixelHits.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		// The form comes first, where the test clicks; the loads follow.
		_, _ = io.WriteString(w, `<!doctype html><form action="/oauth2/redirect/"><input name="code" style="width:100%;height:400px;font-size:40px"><input type="hidden" name="state" value="S"></form>`+
			`<img src="/pixel"><img src="`+internal.URL+`/img"><script src="`+internal.URL+`/js"></script>`+
			`<link rel="stylesheet" href="`+internal.URL+`/css"><iframe src="`+internal.URL+`/frame"></iframe>`+
			`<script>fetch("`+internal.URL+`/fetch", {mode: "no-cors"}).catch(() => {}); navigator.sendBeacon("`+internal.URL+`/beacon", "x");</script>`)
	}))
	t.Cleanup(provider.Close)
	providerURL, _ := url.Parse(provider.URL)
	local := func(u *url.URL) bool { return u.Host == providerURL.Host }
	providerPageAllowed, providerResourceAllowed, providerWatched = local, local, local
	t.Cleanup(func() {
		providerPageAllowed, providerResourceAllowed, providerWatched = googleSignInPage, providerResource, isFacebookPage
	})

	step := googleStep()
	step.CookiesParams.URL = provider.URL + "/start"
	submitted := make(chan string, 1)
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, step: step,
		proc: cookieTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			submitted <- v["oauth_token"]
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}}}
	link := rawStatus(t, ls)["login_url"].(string)
	linkURL, _ := url.Parse(link)
	origin := "http://" + linkURL.Host

	if page := getPage(t, link); !strings.Contains(page, `name="action" value="browser"`) || strings.Contains(page, "<script") {
		t.Fatalf("expected a button that opens the browser, and no script yet:\n%s", page)
	}
	postForm(t, link, origin, url.Values{"action": {"browser"}}, http.StatusOK)
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), `id="screen"`) || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("expected the live view:\n%s", page)
	}

	// A frame of the screen arrives.
	resp, err = http.Get(link + "/frame?after=0")
	if err != nil {
		t.Fatal(err)
	}
	frame, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || len(frame) < 100 {
		t.Fatalf("frame: %d %s (%d bytes)", resp.StatusCode, resp.Header.Get("Content-Type"), len(frame))
	}

	send := func(in browserInput, want int) {
		t.Helper()
		body, _ := json.Marshal(in)
		req, _ := http.NewRequest(http.MethodPost, link+"/input", strings.NewReader(string(body)))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("input %+v: %d", in, resp.StatusCode)
		}
	}
	if internalHits.Load() != 0 {
		t.Fatalf("the browser reached a host off the allowlist %d times", internalHits.Load())
	}
	for deadline := time.Now().Add(10 * time.Second); pixelHits.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an allowed image did not load")
		}
	}
	send(browserInput{Type: "key", Key: "F12"}, http.StatusBadRequest)
	send(browserInput{Type: "click", X: 0.5, Y: 0.2}, http.StatusNoContent)
	send(browserInput{Type: "text", Text: "C0DE"}, http.StatusNoContent)
	send(browserInput{Type: "key", Key: "Enter"}, http.StatusNoContent)

	select {
	case got := <-submitted:
		if got != "fb://auth-platform-continue/?context_data=C0DE&state=S" {
			t.Fatalf("network got %q", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the browser never came back with the app link")
	}
	deadline := time.Now().Add(5 * time.Second)
	for rawStatus(t, ls)["status"] != "complete" {
		if time.Now().After(deadline) {
			t.Fatal("login not complete")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The browser is gone; the viewer is told to reload.
	resp, err = http.Get(link + "/frame?after=0")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("frame after the end: %d", resp.StatusCode)
	}
	if internalHits.Load() != 0 {
		t.Fatalf("the browser reached a host off the allowlist %d times", internalHits.Load())
	}
}
