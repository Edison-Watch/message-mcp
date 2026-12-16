// Package loginprefs holds a network's login preferences, shared by
// networks.Def (where they are declared) and tools.Net (where they are used),
// so a new preference is declared once and copied as one value.
package loginprefs

import "maunium.net/go/mautrix/bridgev2"

// Prefs are a network's login preferences. The zero value keeps the
// connector's own flows and steps unchanged.
type Prefs struct {
	// BrowserFlow is the default flow when message-mcp can open a browser on
	// the user's machine: a cookies step whose values are read from a window
	// on the network's own sign-in page. Without a browser it is still the
	// default if there is no PasswordFlow; its cookies are then pasted into a
	// one-use form. Networks without it keep the pasted-cookie form.
	BrowserFlow string
	// SiteDomains, if set, let a cookies step on one of these sites (each
	// with its subdomains, e.g. facebook.com and its CDNs) run in the
	// server's browser, shown on the sign-in page: the user signs in on the
	// network's real pages, and the server reads the session's cookies from
	// that browser. The browser may load nothing else.
	SiteDomains []string
	// PageNote is shown on every step of the sign-in page, e.g. what the
	// network will ask the user afterwards.
	PageNote string
	// PasswordFlow is the default flow otherwise (remote mode, no browser).
	PasswordFlow string
	// PasswordNote replaces the network's note when PasswordFlow is the default.
	PasswordNote string
	// HiddenFlows need developer credentials. They still work when named
	// explicitly, but are not advertised to agents or picked as the default.
	HiddenFlows []string
	// PatchCookies, if set, may adjust a cookies step before the sign-in
	// window opens. It must change only the steps it recognizes.
	PatchCookies func(*bridgev2.LoginCookiesParams)
}
