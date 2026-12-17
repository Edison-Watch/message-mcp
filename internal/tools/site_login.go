package tools

import (
	"context"
	"net/url"
	"strings"
	"time"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// A sign-in on the network's own site, in the server's browser (the cloud
// browser), as an app's webview does it. The network's cookies step names the
// site (its URL), the cookies that make up a session, and the address that
// means the user is in (WaitForURLPattern). The sign-in page shows the site;
// the user signs in on the network's real pages, with its own two-factor
// checks. Once the browser is on that address and holds every cookie, the
// server takes them and submits the step. Nobody copies a cookie.

// sitePollInterval is how often the server checks whether the user is in.
const sitePollInterval = time.Second

// siteStep says whether the server's browser can run step: a cookies step on
// one of the network's sites (Net.SiteDomains) whose fields are all cookies.
func (ls *loginSession) siteStep(step *bridgev2.LoginStep) bool {
	if step == nil || step.Type != bridgev2.LoginStepTypeCookies || step.CookiesParams == nil ||
		step.CookiesParams.JSRequired || len(step.CookiesParams.Fields) == 0 || len(ls.net.SiteDomains) == 0 {
		return false
	}
	if _, isProvider := redirectField(step); isProvider {
		return false
	}
	u, err := url.Parse(step.CookiesParams.URL)
	if err != nil || !siteAllowed(ls.net.SiteDomains, u) {
		return false
	}
	for _, f := range step.CookiesParams.Fields {
		if len(f.Sources) == 0 {
			return false
		}
		for _, src := range f.Sources {
			if src.Type != bridgev2.LoginCookieTypeCookie {
				return false
			}
		}
	}
	return cloudBrowserAvailable()
}

// siteAllowed says whether u is on one of domains. A variable so tests can
// use a local server.
var siteAllowed = httpsSiteAllowed

// httpsSiteAllowed says whether u is on one of domains (or a subdomain), over HTTPS.
func httpsSiteAllowed(domains []string, u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// captchaResource says whether u is part of Google's reCAPTCHA, which sites
// show in their captcha frames.
func captchaResource(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.google.com", "www.recaptcha.net", "www.gstatic.com":
		return strings.HasPrefix(u.Path, "/recaptcha/")
	}
	return false
}

// siteName is how the page names the site: its host, without "www.".
func siteName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the sign-in page"
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// siteView renders a site step: a button that opens the site, then the site.
func (ls *loginSession) siteView(v pageView, step *bridgev2.LoginStep) pageView {
	site := siteName(step.CookiesParams.URL)
	if ls.cloud != nil && ls.cloud.alive() {
		v.Message = "This is " + site + " itself, open in a browser on your " + Brand + " server. Sign in the way you normally do. " +
			"This page moves on by itself once you're in. Click the page to type; pasting works too."
		v.Screen, v.AddressBar, v.ScreenAlt = true, true, site+" sign-in"
		return v
	}
	v.Message = "Sign in on " + site + "'s own page. It opens here, in a browser that runs on your " + Brand + " server, " +
		"so you sign in exactly as you would on " + site + ". What you type goes to " + site + " through that browser and isn't kept."
	v.StartBrowser = "Continue to " + site
	return v
}

// startSiteBrowser opens a site step in a cloud browser, which may load only
// the network's sites (and captchas). Caller holds ls.mu.
func (ls *loginSession) startSiteBrowser(ctx context.Context, step *bridgev2.LoginStep) error {
	ls.stopBrowser()
	ls.notice = ""
	domains := ls.net.SiteDomains
	allow := func(u *url.URL) bool { return siteAllowed(domains, u) || captchaResource(u) }
	b, err := startCloudBrowser(ctx, browserOptions{start: step.CookiesParams.URL, proxy: ls.proxy, allow: allow, allowResource: allow})
	if err != nil {
		return err
	}
	ls.cloud = b
	go ls.watchSite(b, step)
	return nil
}

// watchSite waits for the user to be in: the browser on the step's address,
// with every cookie the step needs. Then it submits them.
func (ls *loginSession) watchSite(b *cloudBrowser, step *bridgev2.LoginStep) {
	tick := time.NewTicker(sitePollInterval)
	defer tick.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-tick.C:
		}
		address, cookies, err := b.session()
		if err != nil || !browserlogin.URLMatches(step.CookiesParams.WaitForURLPattern, address) {
			continue
		}
		values, missing := browserlogin.ResolveCookies(step.CookiesParams.Fields, cookies)
		if len(missing) > 0 {
			continue
		}
		ls.siteSignedIn(b, step, values)
		return
	}
}

// siteSignedIn ends the browser and submits the session's cookies.
func (ls *loginSession) siteSignedIn(b *cloudBrowser, step *bridgev2.LoginStep, values map[string]string) {
	ls.mu.Lock()
	if ls.cloud != b || ls.step != step || ls.err != nil || ls.verifying {
		ls.mu.Unlock()
		return
	}
	submit, _, err := ls.submitter(step)
	if err != nil {
		ls.stopBrowser()
		ls.mu.Unlock()
		return
	}
	ls.verifying, ls.notice = true, ""
	// The viewer sees the browser end and reloads into "Checking with ...".
	// Closing the browser does not sign the session out.
	ls.stopBrowser()
	ls.mu.Unlock()
	_ = ls.runSubmit(step, submit, values, nil)
}
