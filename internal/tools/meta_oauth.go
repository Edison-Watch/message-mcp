package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Meta's "Verify with Google" step expects an app webview: Google returns to
// m.facebook.com/oauth2/redirect/, which answers a phone with a redirect to
// fb://auth-platform-continue/?context_data=..., and the app catches that.
// A desktop browser is bounced to www.facebook.com instead and never sees the
// fb:// link. So the user pastes the Facebook address they landed on, and the
// server asks m.facebook.com for it the way a phone would.

// isMetaOAuthReturn reports whether u is the Facebook page Google returns to.
func isMetaOAuthReturn(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || strings.TrimSuffix(u.Path, "/") != "/oauth2/redirect" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "m.facebook.com", "www.facebook.com", "web.facebook.com", "facebook.com", "mbasic.facebook.com":
		return u.Query().Get("code") != "" && u.Query().Get("state") != ""
	}
	return false
}

// resolveOAuthReturn turns that address into the fb:// link. A variable so tests can stub it.
var resolveOAuthReturn = fetchMetaOAuthReturn

var (
	fbContinueLink = regexp.MustCompile(`fb:(?:\\?/){2}auth-platform-continue[^"'\s<>]*`)
	jsEscapes      = strings.NewReplacer(`\/`, `/`, `\u0026`, `&`, `\u003d`, `=`, `\u003D`, `=`, `&amp;`, `&`)
)

// metaOAuthBase is where the return address is replayed; tests point it elsewhere.
var metaOAuthBase = "https://m.facebook.com"

// mobileUserAgent makes m.facebook.com answer as it does to the phone app's browser.
const mobileUserAgent = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"

func fetchMetaOAuthReturn(ctx context.Context, landed *url.URL) (string, error) {
	q := landed.Query()
	q.Del("_rdr")
	base, err := url.Parse(metaOAuthBase)
	if err != nil {
		return "", err
	}
	next := base.ResolveReference(&url.URL{Path: "/oauth2/redirect/", RawQuery: q.Encode()})
	client := &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var trail []string
	for hop := 0; hop < 5; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next.String(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", mobileUserAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		resp, err := client.Do(req)
		if err != nil {
			// A *url.Error quotes the address, whose query holds Google's code.
			var uerr *url.Error
			if errors.As(err, &uerr) {
				err = uerr.Err
			}
			return "", fmt.Errorf("could not reach Facebook: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		// Only the scheme, host and path go into messages: queries carry codes.
		hop := fmt.Sprintf("%d %s%s", resp.StatusCode, next.Host, next.Path)
		if readErr != nil {
			hop += " (body cut off: " + readErr.Error() + ")"
		}
		trail = append(trail, hop)

		loc := resp.Header.Get("Location")
		if link := fbContinueLink.FindString(loc); link != "" {
			return jsEscapes.Replace(link), nil
		}
		if link := fbContinueLink.FindString(string(body)); link != "" {
			return jsEscapes.Replace(link), nil
		}
		if loc == "" {
			break
		}
		u, err := next.Parse(loc)
		// Only to Facebook, and never down to plain http: the next request
		// carries the code.
		sameHost := u != nil && u.Host == base.Host && u.Scheme == base.Scheme
		otherFacebook := u != nil && u.Scheme == "https" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".facebook.com")
		if err != nil || !(sameHost || otherFacebook) {
			trail = append(trail, "→ "+redactURL(u))
			break
		}
		next = u
	}
	return "", errors.New("Facebook did not hand back the confirmation (" + strings.Join(trail, ", ") + "). " +
		"The Google code may already have been used by your browser; click Continue with Google again and paste the new address right away")
}

func redactURL(u *url.URL) string {
	if u == nil {
		return "?"
	}
	return u.Scheme + "://" + u.Host + u.Path
}
