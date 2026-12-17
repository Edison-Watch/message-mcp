// Package loginprefs holds a network's login preferences, shared by
// networks.Def (where they are declared) and tools.Net (where they are used),
// so a new preference is declared once and copied as one value.
package loginprefs

import "maunium.net/go/mautrix/bridgev2"

// Prefs are a network's login preferences. The zero value keeps the
// connector's own flows and steps unchanged.
type Prefs struct {
	// BrowserFlow is the connector's cookie flow. A local browser normally
	// runs it in an isolated window. Without a browser, PasswordFlow takes
	// precedence and cookies can be entered in the one-use form.
	BrowserFlow string
	// With a local browser and visible BrowserFlow, InboxURL makes PasswordFlow
	// the default when available. The local "existing" flow opens this URL
	// in a regular tab and uses BrowserFlow with manual form entry.
	InboxURL string
	// SiteDomains, if set, let a cookies step on one of these sites (each
	// with its subdomains, e.g. facebook.com and its CDNs) run in the
	// server's browser, shown on the sign-in page: the user signs in on the
	// network's real pages, and the server reads the session's cookies from
	// that browser. The browser may load nothing else.
	SiteDomains []string
	// PageNote is shown on every step of the sign-in page, e.g. what the
	// network will ask the user afterwards.
	PageNote string
	// AccountName names the account the user signs in with, where it differs
	// from the network's name (Facebook, for Messenger).
	AccountName string
	// HiddenInstructions are sentences of the network's step instructions the
	// sign-in page leaves out, because the page already says them. What is
	// left of an instruction that had one is the network's error, e.g. "Wrong
	// password. Enter your credentials.", and shows as one.
	HiddenInstructions []string
	// FieldLabels relabel the network's input fields on the sign-in page, by
	// field ID.
	FieldLabels map[string]string
	// FieldHints set the line under a field on the sign-in page, by field
	// ID, whatever else the step says.
	FieldHints map[string]string
	// NoteHiddenFor leaves PageNote off steps that ask for one of these
	// fields (by ID), e.g. those after the network has accepted the sign-in.
	NoteHiddenFor []string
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
