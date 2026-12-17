package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mark3labs/mcp-go/mcp"
)

// MESSAGE_MCP_PROXY can hold these placeholders. Each user's instance fills
// them in, so every user gets a proxy in their own country, and keeps the
// same exit address (a "sticky session" at providers that offer one), e.g.
//
//	http://USER-country={country}-sticky={session}-time=1d:PASS@connect.proxybase.org:6500
const (
	countryPlaceholder = "{country}"
	sessionPlaceholder = "{session}"
)

// countryFile, in each user's data directory, holds the user's country: a
// two-letter code such as GB.
const countryFile = "proxy-country"

// noCountryProxy is the proxy a user's Meta connections get while the proxy
// needs a country and the user has none saved. The .invalid domain never
// resolves, so the connections fail instead of leaving from the server's own
// address, which Meta would take for someone else's sign-in.
const noCountryProxy = "http://country-not-set.invalid:9"

// ProxyRoute is one user's proxy: MESSAGE_MCP_PROXY with the user's country
// and session filled in.
type ProxyRoute struct {
	tmpl    string
	session string
	file    string

	mu      sync.Mutex
	country string
}

// NewProxyRoute reads MESSAGE_MCP_PROXY and the country saved in the user's
// data directory dir. Errors never repeat the URL, which may hold a password.
func NewProxyRoute(dir string) (*ProxyRoute, error) {
	tmpl := strings.TrimSpace(os.Getenv(ProxyEnv))
	// The directory name is already a hash of the user's subject. Hash it
	// again so the provider never sees anything that names the directory.
	sum := sha256.Sum256([]byte("message-mcp proxy session " + filepath.Base(dir)))
	r := &ProxyRoute{tmpl: tmpl, session: hex.EncodeToString(sum[:5]), file: filepath.Join(dir, countryFile)}
	if tmpl != "" {
		test := strings.NewReplacer(countryPlaceholder, "GB", sessionPlaceholder, r.session).Replace(tmpl)
		if u, err := url.Parse(test); err != nil || u.Hostname() == "" {
			return nil, errors.New(ProxyEnv + " is not a proxy URL")
		}
	}
	raw, err := os.ReadFile(r.file)
	switch {
	case err == nil:
		c, ok := NormalizeCountry(string(raw))
		if !ok {
			return nil, fmt.Errorf("%s holds no two-letter country code", r.file)
		}
		r.country = c
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	return r, nil
}

// NeedsCountry says whether the proxy differs by country, so a user must
// give theirs before signing in to a proxied network.
func (r *ProxyRoute) NeedsCountry() bool {
	return r != nil && strings.Contains(r.tmpl, countryPlaceholder)
}

// Country is the user's saved country, or "".
func (r *ProxyRoute) Country() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.country
}

// Session is the user's sticky-session ID: 10 lowercase hex characters,
// the same on every start.
func (r *ProxyRoute) Session() string { return r.session }

// URL is the user's proxy: "" without MESSAGE_MCP_PROXY, and noCountryProxy
// while it needs a country that the user has not given.
func (r *ProxyRoute) URL() string {
	if r == nil || r.tmpl == "" {
		return ""
	}
	r.mu.Lock()
	c := r.country
	r.mu.Unlock()
	if r.NeedsCountry() && c == "" {
		return noCountryProxy
	}
	return strings.NewReplacer(countryPlaceholder, c, sessionPlaceholder, r.session).Replace(r.tmpl)
}

// save stores the user's country, so it holds after a restart.
func (r *ProxyRoute) save(country string) error {
	if err := os.WriteFile(r.file, []byte(country+"\n"), 0o600); err != nil {
		return err
	}
	r.mu.Lock()
	r.country = country
	r.mu.Unlock()
	return nil
}

// NormalizeCountry turns a two-letter country code into upper case, and
// says whether it is one.
func NormalizeCountry(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != 2 || s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' {
		return "", false
	}
	return s, true
}

// countryParam is account_login_start's country argument. It is listed only
// when the proxy differs by country.
func (t *Tools) countryParam() mcp.ToolOption {
	if !t.proxy.NeedsCountry() {
		return func(*mcp.Tool) {}
	}
	var proxied []string
	for _, n := range t.nets {
		if n.Proxied {
			proxied = append(proxied, n.ID)
		}
	}
	return mcp.WithString("country", mcp.Description(
		"Two-letter code of the country the user is in, e.g. GB or US. Ask the user; do not guess. Required for "+
			strings.Join(proxied, " and ")+": the server signs in from an address in this country, and a sign-in "+
			"from somewhere else makes the network lock the account. All of the user's accounts on these networks "+
			"use one country."))
}

// browserProxy is the proxy URL for this user's sign-in browser.
func (t *Tools) browserProxy() string {
	if t.proxy == nil {
		return ""
	}
	return t.proxy.URL()
}

// useCountry checks the country given to account_login_start for network n
// and, the first time, saves it and points the user's proxied networks at
// it. It returns a result to send back instead of starting the login, or
// nil to go on. Caller holds t.mu, and no login is running.
func (t *Tools) useCountry(ctx context.Context, n *Net, arg string) (*mcp.CallToolResult, error) {
	r := t.proxy
	if !r.NeedsCountry() {
		return nil, nil
	}
	saved := r.Country()
	if strings.TrimSpace(arg) == "" {
		if !n.Proxied {
			return nil, nil
		}
		if saved != "" {
			return errResult("country is required for %s: ask the user which country they are in. Their accounts sign in from %s; pass country %q if they are still there", n.ID, saved, saved)
		}
		return errResult("country is required for %s: ask the user which country they are in, then pass its two-letter code (e.g. GB)", n.ID)
	}
	c, ok := NormalizeCountry(arg)
	if !ok {
		return errResult("country must be a two-letter country code such as GB or US, not %q", arg)
	}
	if c == saved {
		return nil, nil
	}
	// A proxied account already linked keeps its address: moving it to
	// another country is the sudden change that gets accounts locked. The
	// proxy URL is also read while those accounts reconnect, so it is only
	// changed while none are linked.
	linked, err := t.proxiedLogins(ctx)
	if err != nil {
		return nil, err
	}
	if saved != "" && len(linked) > 0 {
		return errResult("this user's accounts on %s sign in from %s. Signing in from %s would move them to an address in another country, which can get them locked. If the user really moved, log out of those accounts first (account_logout), then start again with country %q", strings.Join(linked, ", "), saved, c, c)
	}
	if saved == "" && len(linked) > 0 {
		return errResult("this user's accounts on %s were linked before a country was saved, so they are offline until they are linked again from the user's country. Log out of them (account_logout), then start again with country %q", strings.Join(linked, ", "), c)
	}
	if err := r.save(c); err != nil {
		return nil, fmt.Errorf("save country: %w", err)
	}
	proxyURL := r.URL()
	for _, pn := range t.nets {
		if pn.Proxied {
			pn.Bridge.Config.Proxy.URL = proxyURL
		}
	}
	n.Bridge.Log.Info().Str("country", c).Str("proxy_session", r.Session()).Msg("Saved the user's proxy country")
	return nil, nil
}

// proxiedLogins lists the proxied networks where the user has a linked account.
func (t *Tools) proxiedLogins(ctx context.Context) ([]string, error) {
	var ids []string
	for _, n := range t.nets {
		if !n.Proxied {
			continue
		}
		user, err := n.user(ctx)
		if err != nil {
			return nil, err
		}
		if len(user.GetUserLogins()) > 0 {
			ids = append(ids, n.ID)
		}
	}
	return ids, nil
}
