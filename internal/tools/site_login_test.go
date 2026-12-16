package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

// siteStepFor is a Messenger-like cookies step on site: three session
// cookies, ready once the browser is on /home.
func siteStepFor(site string) *bridgev2.LoginStep {
	var fields []bridgev2.LoginCookieField
	for _, name := range []string{"xs", "c_user", "datr"} {
		fields = append(fields, bridgev2.LoginCookieField{ID: name, Required: true,
			Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: name, CookieDomain: "127.0.0.1"}}})
	}
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, StepID: "fi.mau.meta.cookies",
		CookiesParams: &bridgev2.LoginCookiesParams{URL: site + "/", Fields: fields,
			WaitForURLPattern: "^" + regexp.QuoteMeta(site) + "/home$"}}
}

func TestSiteStep(t *testing.T) {
	ls := &loginSession{net: &Net{ID: "messenger", Prefs: loginprefs.Prefs{SiteDomains: []string{"facebook.com", "fbcdn.net"}}}}
	fb := siteStepFor("https://www.facebook.com")
	if cloudBrowserAvailable() && !ls.siteStep(fb) {
		t.Fatal("a cookies step on facebook.com should run in the server's browser")
	}
	other := siteStepFor("https://evil.example")
	if ls.siteStep(other) {
		t.Fatal("a step on another site must not run in the server's browser")
	}
	plain := siteStepFor("http://www.facebook.com")
	if ls.siteStep(plain) {
		t.Fatal("a step on plain HTTP must not run in the server's browser")
	}
	header := siteStepFor("https://www.facebook.com")
	header.CookiesParams.Fields[0].Sources[0].Type = bridgev2.LoginCookieTypeRequestHeader
	if ls.siteStep(header) {
		t.Fatal("only cookie fields can be read from the server's browser")
	}
	if ls.siteStep(googleStep()) {
		t.Fatal("a provider step is not a site step")
	}
	if (&loginSession{net: &Net{ID: "x"}}).siteStep(fb) {
		t.Fatal("a network without sites has no site steps")
	}
	noCloudBrowser(t)
	if ls.siteStep(fb) {
		t.Fatal("without a browser on the server there is no site step")
	}
}

func TestSiteAllowed(t *testing.T) {
	domains := []string{"facebook.com", "fbcdn.net"}
	for raw, want := range map[string]bool{
		"https://www.facebook.com/":                     true,
		"https://facebook.com/login":                    true,
		"https://static.xx.fbcdn.net/rsrc.php":          true,
		"https://notfacebook.com/":                      false,
		"https://facebook.com.evil.example/":            false,
		"http://www.facebook.com/":                      false,
		"https://10.0.0.1/":                             false,
		"https://www.google.com/recaptcha/api2/anchor":  false, // only as a captcha
		"https://www.google.com/search":                 false,
		"https://www.gstatic.com/recaptcha/releases/x/": false,
	} {
		u, _ := url.Parse(raw)
		if got := siteAllowed(domains, u); got != want {
			t.Errorf("siteAllowed(%s) = %v", raw, got)
		}
	}
	for raw, want := range map[string]bool{
		"https://www.google.com/recaptcha/api2/anchor":  true,
		"https://www.gstatic.com/recaptcha/releases/x/": true,
		"https://www.recaptcha.net/recaptcha/api.js":    true,
		"https://www.google.com/search":                 false,
		"http://www.google.com/recaptcha/api.js":        false,
		"https://evil.example/recaptcha/":               false,
	} {
		u, _ := url.Parse(raw)
		if got := captchaResource(u); got != want {
			t.Errorf("captchaResource(%s) = %v", raw, got)
		}
	}
}

// The user signs in on the site itself, in the server's browser; the server
// sees the session's cookies and submits them. Nothing off the site loads.
func TestSiteSignInInCloudBrowser(t *testing.T) {
	if !cloudBrowserAvailable() {
		t.Skip("no Chrome on this machine")
	}
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalHits.Add(1)
	}))
	t.Cleanup(internal.Close)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			// A visitor cookie, as Facebook sets datr before sign-in.
			http.SetCookie(w, &http.Cookie{Name: "datr", Value: "D4TR", Path: "/"})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><form method="post" action="/login"><input name="email" style="width:100%;height:400px;font-size:40px"></form>`+
				`<img src="`+internal.URL+`/img"><script src="`+internal.URL+`/js"></script>`)
		case "/login":
			if r.FormValue("email") == "" {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			// Signed in, then a step before home (Facebook's "save your login").
			http.SetCookie(w, &http.Cookie{Name: "c_user", Value: "1234", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "xs", Value: "X%3AS", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/save-device", http.StatusSeeOther)
		case "/save-device":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><script>setTimeout(() => location.href = "/home", 1500)</script>Saving…`)
		case "/home":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html>Home`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	siteURL, _ := url.Parse(site.URL)
	siteAllowed = func(_ []string, u *url.URL) bool { return u.Host == siteURL.Host }
	t.Cleanup(func() { siteAllowed = httpsSiteAllowed })

	step := siteStepFor(site.URL)
	submitted := make(chan map[string]string, 1)
	ls := &loginSession{ctx: t.Context(), step: step,
		net: &Net{ID: "messenger", Name: "Facebook Messenger", Prefs: loginprefs.Prefs{SiteDomains: []string{"127.0.0.1"}}},
		proc: cookieTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			submitted <- v
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}}}
	link := rawStatus(t, ls)["login_url"].(string)
	linkURL, _ := url.Parse(link)
	origin := "http://" + linkURL.Host

	page := getPage(t, link)
	if !strings.Contains(page, `name="action" value="browser"`) || strings.Contains(page, "developer tools") {
		t.Fatalf("expected a button that opens the site, and no cookie form:\n%s", page)
	}
	postForm(t, link, origin, url.Values{"action": {"browser"}}, http.StatusOK)
	if page := getPage(t, link); !strings.Contains(page, `id="screen"`) || !strings.Contains(page, `id="address"`) {
		t.Fatalf("expected the live view with an address bar:\n%s", page)
	}
	// The first frame can come before the page's address is known: the bar
	// is blank for a moment, then shows the site.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		resp, err := http.Get(link + "/frame?after=0")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && resp.Header.Get("X-Address") == site.URL {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("frame: %d, address %q", resp.StatusCode, resp.Header.Get("X-Address"))
		}
	}

	send := func(in browserInput) {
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
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("input %+v: %d", in, resp.StatusCode)
		}
	}
	send(browserInput{Type: "click", X: 0.5, Y: 0.2})
	send(browserInput{Type: "text", Text: "me@example.com"})
	send(browserInput{Type: "key", Key: "Enter"})

	// Once home: the save-device page in between is not the end.
	select {
	case got := <-submitted:
		if got["xs"] != "X%3AS" || got["c_user"] != "1234" || got["datr"] != "D4TR" {
			t.Fatalf("network got %v", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the session's cookies were never submitted")
	}
	deadline := time.Now().Add(5 * time.Second)
	for rawStatus(t, ls)["status"] != "complete" {
		if time.Now().After(deadline) {
			t.Fatal("login not complete")
		}
		time.Sleep(50 * time.Millisecond)
	}
	resp, err := http.Get(link + "/frame?after=0")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("frame after the end: %d", resp.StatusCode)
	}
	if internalHits.Load() != 0 {
		t.Fatalf("the browser reached a host off the site %d times", internalHits.Load())
	}
}
