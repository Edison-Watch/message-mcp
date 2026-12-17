// Package networks lists the mautrix bridgev2 connectors compiled into the binary.
package networks

import (
	"os"
	"regexp"
	"strings"

	gmessages "go.mau.fi/mautrix-gmessages/pkg/connector"
	linkedin "go.mau.fi/mautrix-linkedin/pkg/connector"
	meta "go.mau.fi/mautrix-meta/pkg/connector"
	instagram "go.mau.fi/mautrix-meta/pkg/igconnector"
	twitter "go.mau.fi/mautrix-twitter/pkg/connector"
	whatsapp "go.mau.fi/mautrix-whatsapp/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

// Def describes one network.
type Def struct {
	ID   string // stable, used in data file names and tool arguments
	Name string // shown to users
	New  func() bridgev2.NetworkConnector
	// PatchExample adjusts the connector's example config before it is
	// parsed, e.g. to inject API credentials from the environment.
	PatchExample func(example string) string
	// BackfillQueue runs the bridge's backfill queue, which pages older
	// history into each chat in the background, e.g. Messenger's encrypted
	// history once the user gives their PIN, then the chat's history from
	// before it was encrypted.
	BackfillQueue bool
	// Proxied sends the network's connections through MESSAGE_MCP_PROXY,
	// when it is set, so the network sees them from the proxy's address.
	Proxied bool
	// LocalOnly networks run on a hosted (--http) server only with
	// --local-networks. They are likely to treat sign-ins and sessions from a
	// data center's address as a stolen account (Meta asked "Was this you?",
	// then locked the account; a proxy did not get around that), so by
	// default they run only on the user's own machine.
	LocalOnly bool
	// Server is the fake server name used in this network's IDs.
	Server string
	// Note is shown in tool descriptions, e.g. how login works.
	Note string
	// Prefs are the login preferences (default flows, hidden flows).
	loginprefs.Prefs
}

var registry = []Def{
	{ID: "whatsapp", Name: "WhatsApp", New: func() bridgev2.NetworkConnector { return &whatsapp.WhatsAppConnector{} },
		Server: "mcp.local", // kept from M0/M1 so existing installs keep their chat IDs
		Note:   "login by pairing code (flow \"phone\") or QR"},
	{ID: "telegram", Name: "Telegram", New: nil, // filled in by networks_telegram.go unless built with -tags notelegram
		PatchExample: telegramCredentials,
		Note:         "login by phone number, then the code Telegram sends, then 2FA password if set"},
	{ID: "signal", Name: "Signal", New: nil, // filled in by networks_signal.go when built with -tags signal
		Note: "login by scanning a QR code in Signal > Settings > Linked devices"},
	{ID: "gmessages", Name: "Google Messages", New: func() bridgev2.NetworkConnector { return &gmessages.GMConnector{} },
		Note: "login by scanning a QR code in Google Messages > Device pairing"},
	{ID: "instagram", Name: "Instagram", New: func() bridgev2.NetworkConnector { return &instagram.IGConnector{} },
		Proxied: true, LocalOnly: true,
		Note: "login with browser cookies from instagram.com"},
	{ID: "messenger", Name: "Facebook Messenger", New: func() bridgev2.NetworkConnector { return &meta.MetaConnector{} },
		// Email and password on a sign-in page we host, as the Messenger app
		// signs in (Beeper does the same). Flow "facebook" instead opens
		// facebook.com itself in the server's browser (SiteDomains).
		Prefs: loginprefs.Prefs{PasswordFlow: "messenger-lite", SiteDomains: facebookSites, PageNote: metaSignInNote,
			AccountName: "Facebook", HiddenInstructions: []string{facebookCredentialsInstruction, messengerPINInstruction},
			// Facebook takes a phone number too.
			FieldLabels: map[string]string{"username": "Phone number or email address"},
			// The PIN step says what the PIN is for, and that it can be left
			// empty, every time; a wrong PIN shows as an error above it.
			FieldHints:    map[string]string{"pin": "Your Messenger secure storage PIN restores your encrypted chat history. You can leave it empty to continue without it."},
			NoteHiddenFor: []string{"pin"}},
		// Encrypted chats keep their history in Messenger's secure storage:
		// sign-in asks for its PIN, and then loads that history.
		PatchExample: messengerConfig, BackfillQueue: true, Proxied: true, LocalOnly: true,
		Note: "login with Facebook email and password on a sign-in page (default flow \"messenger-lite\"), then the Messenger secure storage PIN to restore encrypted chat history (or skip it); flow \"facebook\" opens facebook.com itself on the sign-in page instead"},
	{ID: "linkedin", Name: "LinkedIn", New: func() bridgev2.NetworkConnector { return &linkedin.LinkedInConnector{} },
		Note: "finish linking in the local form in your usual browser. Flow \"existing\" opens your regular inbox for manual linking. Only \"cookies\" opens a separate profile",
		Prefs: loginprefs.Prefs{InboxURL: "https://www.linkedin.com/messaging/", BrowserFlow: "cookies", PasswordFlow: "password",
			PasswordNote: "login with LinkedIn email and password (entered in a one-use login form), then any code LinkedIn sends"}},
	{ID: "slack", Name: "Slack", New: nil}, // filled in, with its login preferences, by networks_slack.go when built with -tags slack
	{ID: "twitter", Name: "X (Twitter) DMs", New: func() bridgev2.NetworkConnector { return &twitter.TwitterConnector{} },
		// No PasswordFlow: after the password, X runs hidden steps that need a
		// real browser, so without one the cookies flow (pasted) is the only
		// one that can finish.
		Note:  "a browser window opens on x.com and the user signs in there as usual; without a browser (or in remote mode), the user pastes the ct0 and auth_token cookies from x.com into a one-use login form",
		Prefs: loginprefs.Prefs{BrowserFlow: "cookies"}},
	{ID: "line", Name: "LINE", New: nil, // filled in by networks_line.go unless built with -tags noline
		PatchExample: lineQRLogin, LocalOnly: true,
		Note: "login by scanning a QR code in LINE on your phone (default), or by email and password then a PIN; signs out LINE for Chrome"},
}

// All returns the networks available in this build, in display order.
func All() []Def {
	var out []Def
	for _, d := range registry {
		if d.New == nil {
			continue
		}
		if d.Server == "" {
			d.Server = d.ID + ".mcp.local"
		}
		out = append(out, d)
	}
	return out
}

// register fills in a network's constructor from a build-tagged file; opts
// may set what only that build needs, such as its login preferences.
func register(id string, ctor func() bridgev2.NetworkConnector, opts ...func(*Def)) {
	for i := range registry {
		if registry[i].ID == id {
			registry[i].New = ctor
			for _, o := range opts {
				o(&registry[i])
			}
		}
	}
}

var (
	reAPIID   = regexp.MustCompile(`(?m)^api_id: .*$`)
	reAPIHash = regexp.MustCompile(`(?m)^api_hash: .*$`)
)

// telegramCredentials injects the Telegram API app credentials. Telegram
// requires every client to identify with an app registered at
// my.telegram.org; set MESSAGE_MCP_TELEGRAM_API_ID and _API_HASH.
func telegramCredentials(example string) string {
	if v := os.Getenv("MESSAGE_MCP_TELEGRAM_API_ID"); v != "" {
		example = reAPIID.ReplaceAllString(example, "api_id: "+v)
	}
	if v := os.Getenv("MESSAGE_MCP_TELEGRAM_API_HASH"); v != "" {
		example = reAPIHash.ReplaceAllString(example, "api_hash: "+v)
	}
	return example
}

// lineQRLogin turns on the LINE QR flow. The bridge hides it by default
// because Beeper's clients prefer email login; for an agent, scanning a QR
// code avoids typing the LINE password at all.
func lineQRLogin(example string) string {
	return strings.Replace(example, "qr_login: false", "qr_login: true", 1)
}

// facebookSites are what Facebook's sign-in pages load: its own pages, its
// CDNs, and its sandbox domain (captchas run in an fbsbx.com frame).
var facebookSites = []string{"facebook.com", "messenger.com", "fbcdn.net", "facebook.net", "fbsbx.com"}

// metaSignInNote prepares the user for the alert Meta sends about a new
// sign-in. A user who answers "This wasn't me" gets the account locked.
const metaSignInNote = "The sign-in will appear to come from an iOS device. Select \"Yes, it was me\" if Facebook asks."

// messengerPINInstruction is what Messenger's PIN step says each time, after
// what went wrong if anything did; the PIN field's hint says it instead.
const messengerPINInstruction = "Enter your Messenger secure storage PIN to restore encrypted chat history. Leave it empty to continue without restoring history."

// facebookCredentialsInstruction is what Messenger's sign-in says on its
// email and password step; the page's heading already says it.
const facebookCredentialsInstruction = "Enter your Facebook credentials. The Messenger network will only work with Facebook accounts."

// messengerConfig turns on encrypted-history restore (without it, encrypted
// chats, most recent ones, only get messages sent after sign-in), and sends
// the encrypted chat connection through the proxy too, when one is set, so
// Meta sees every connection from one place.
func messengerConfig(example string) string {
	example = strings.Replace(example, "e2ee_backfill: false", "e2ee_backfill: true", 1)
	return strings.Replace(example, "proxy_e2ee: false", "proxy_e2ee: true", 1)
}
