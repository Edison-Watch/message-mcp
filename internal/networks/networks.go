// Package networks lists the mautrix bridgev2 connectors compiled into the binary.
package networks

import (
	"os"
	"regexp"
	"strings"

	line "github.com/beeper/line/pkg/connector"
	gmessages "go.mau.fi/mautrix-gmessages/pkg/connector"
	linkedin "go.mau.fi/mautrix-linkedin/pkg/connector"
	meta "go.mau.fi/mautrix-meta/pkg/connector"
	instagram "go.mau.fi/mautrix-meta/pkg/igconnector"
	twitter "go.mau.fi/mautrix-twitter/pkg/connector"
	whatsapp "go.mau.fi/mautrix-whatsapp/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

// Def describes one network.
type Def struct {
	ID   string // stable, used in data file names and tool arguments
	Name string // shown to users
	New  func() bridgev2.NetworkConnector
	// PatchExample adjusts the connector's example config before it is
	// parsed, e.g. to inject API credentials from the environment.
	PatchExample func(example string) string
	// Server is the fake server name used in this network's IDs.
	Server string
	// Note is shown in tool descriptions, e.g. how login works.
	Note string
	// BrowserFlow is the default flow when message-mcp can open a browser on
	// the user's machine: a cookies step whose values are read from a window
	// on the network's own sign-in page. Networks without it keep the pasted
	// cookie form for cookie steps.
	BrowserFlow string
	// BrowserExtractJS, if set, replaces the connector's ExtractJS in the
	// sign-in window.
	BrowserExtractJS string
	// PasswordFlow is the default flow otherwise (remote mode, no browser).
	PasswordFlow string
	// PasswordNote replaces Note when PasswordFlow is the default.
	PasswordNote string
	// Advanced flows need developer credentials. They still work when named
	// explicitly, but are not advertised to agents.
	Advanced []string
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
		BrowserFlow: "instagram", Note: "a browser window opens on instagram.com; the user signs in there as usual",
		PasswordFlow: "instagram-password", PasswordNote: "login with Instagram username and password (entered in a one-use login form), then any code Instagram sends"},
	{ID: "messenger", Name: "Facebook Messenger", New: func() bridgev2.NetworkConnector { return &meta.MetaConnector{} },
		BrowserFlow: "facebook", Note: "a browser window opens on facebook.com; the user signs in there as usual",
		PasswordFlow: "messenger-lite", PasswordNote: "login with Facebook email or phone and password (entered in a one-use login form), then approve on another device or enter the code Facebook sends",
		Advanced: []string{"messenger"}},
	{ID: "linkedin", Name: "LinkedIn", New: func() bridgev2.NetworkConnector { return &linkedin.LinkedInConnector{} },
		BrowserFlow: "cookies", Note: "a browser window opens on linkedin.com; the user signs in there as usual",
		PasswordFlow: "password", PasswordNote: "login with LinkedIn email and password (entered in a one-use login form), then any code LinkedIn sends"},
	{ID: "slack", Name: "Slack", New: nil, // filled in by networks_slack.go when built with -tags slack
		BrowserFlow: "token", Note: "a browser window opens on slack.com; the user signs in to their workspace as usual",
		PasswordFlow: "email", PasswordNote: "login with the Slack email address, then the 6-character code Slack emails, then pick the workspace",
		BrowserExtractJS: slackExtractJS, Advanced: []string{"app"}},
	{ID: "twitter", Name: "X (Twitter) DMs", New: func() bridgev2.NetworkConnector { return &twitter.TwitterConnector{} },
		BrowserFlow: "cookies", Note: "a browser window opens on x.com; the user signs in there as usual",
		PasswordFlow: "password", PasswordNote: "login with X username, email or phone and password (entered in a one-use login form), then any code X sends"},
	{ID: "line", Name: "LINE", New: func() bridgev2.NetworkConnector { return &line.LineConnector{} },
		PatchExample: lineQRLogin,
		Note:         "login by scanning a QR code in LINE on your phone (default), or by email and password then a PIN; signs out LINE for Chrome"},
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

func register(id string, ctor func() bridgev2.NetworkConnector) {
	for i := range registry {
		if registry[i].ID == id {
			registry[i].New = ctor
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

// slackExtractJS replaces mautrix-slack's ExtractSlackTokenJS, which returns
// the first workspace's token in localConfig_v2. Someone in several
// workspaces under one Google account gets all of them signed in, so the
// first may not be the one they opened. This picks the workspace in the
// app.slack.com/client/<team> URL, then Slack's last active one, then the
// only one, and only after 20 seconds without a match falls back to the
// first, as the upstream script does. Like it, it clicks "use Slack in your
// browser" on the "open the desktop app" page.
const slackExtractJS = `
new Promise(resolve => {
	let clicked = false
	let tries = 0
	const timer = setInterval(() => {
		if (/\.slack\.com$/.test(location.host) && !clicked) {
			const link = document.querySelector(".p-ssb_redirect__body .c-link")
			if (link) {
				clicked = true
				location.href = link.getAttribute("href")
				return
			}
		}
		let cfg
		try { cfg = JSON.parse(localStorage.localConfig_v2 || "null") } catch (e) { return }
		const teams = cfg && cfg.teams
		if (!teams) return
		const ok = t => t && typeof t.token === "string" && t.token.startsWith("xoxc-")
		const m = location.pathname.match(/^\/client\/([A-Z0-9]+)/)
		let team = (m && teams[m[1]]) || (cfg.lastActiveTeamId && teams[cfg.lastActiveTeamId])
		if (!ok(team)) {
			const all = Object.values(teams).filter(ok)
			if (all.length === 1 || (all.length > 0 && ++tries >= 20)) team = all[0]
		}
		if (!ok(team)) return
		clearInterval(timer)
		resolve({ auth_token: team.token })
	}, 1000)
})
`
