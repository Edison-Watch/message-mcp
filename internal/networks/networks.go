// Package networks lists the mautrix bridgev2 connectors compiled into the binary.
package networks

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	line "github.com/beeper/line/pkg/connector"
	gmessages "go.mau.fi/mautrix-gmessages/pkg/connector"
	linkedin "go.mau.fi/mautrix-linkedin/pkg/connector"
	meta "go.mau.fi/mautrix-meta/pkg/connector"
	instagram "go.mau.fi/mautrix-meta/pkg/igconnector"
	slack "go.mau.fi/mautrix-slack/pkg/connector"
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
	// ConfigProblem, when set, reports a setup problem that makes every
	// login fail (e.g. missing API credentials); "" means none.
	ConfigProblem func() string
}

var registry = []Def{
	{ID: "whatsapp", Name: "WhatsApp", New: func() bridgev2.NetworkConnector { return &whatsapp.WhatsAppConnector{} },
		Server: "mcp.local", // kept from M0/M1 so existing installs keep their chat IDs
		Note:   "login by pairing code (flow \"phone\") or QR"},
	{ID: "telegram", Name: "Telegram", New: nil, // filled in by networks_telegram.go unless built with -tags notelegram
		PatchExample:  telegramCredentials,
		ConfigProblem: telegramCredentialsProblem,
		Note:          "login by phone number, then the code Telegram sends, then 2FA password if set"},
	{ID: "signal", Name: "Signal", New: nil, // filled in by networks_signal.go when built with -tags signal
		Note: "login by scanning a QR code in Signal > Settings > Linked devices"},
	{ID: "gmessages", Name: "Google Messages", New: func() bridgev2.NetworkConnector { return &gmessages.GMConnector{} },
		Note: "login by scanning a QR code in Google Messages > Device pairing"},
	{ID: "instagram", Name: "Instagram", New: func() bridgev2.NetworkConnector { return &instagram.IGConnector{} },
		Note: "login with browser cookies from instagram.com"},
	{ID: "messenger", Name: "Facebook Messenger", New: func() bridgev2.NetworkConnector { return &meta.MetaConnector{} },
		Note: "login with browser cookies from facebook.com or messenger.com"},
	{ID: "linkedin", Name: "LinkedIn", New: func() bridgev2.NetworkConnector { return &linkedin.LinkedInConnector{} },
		Note: "login with browser cookies from linkedin.com"},
	{ID: "slack", Name: "Slack", New: func() bridgev2.NetworkConnector { return &slack.SlackConnector{} },
		Note: "login with browser cookies and token from your Slack workspace"},
	{ID: "twitter", Name: "X (Twitter) DMs", New: func() bridgev2.NetworkConnector { return &twitter.TwitterConnector{} },
		Note: "login with browser cookies from x.com"},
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
	reDigits  = regexp.MustCompile(`^[1-9][0-9]*$`)
	reHash    = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// envValue reads a variable and drops what a dashboard paste often adds:
// surrounding whitespace, newlines and one layer of quotes.
func envValue(name string) string {
	v := strings.TrimSpace(os.Getenv(name))
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = strings.TrimSpace(v[1 : len(v)-1])
	}
	return v
}

// telegramCredentials injects the Telegram API app credentials. Telegram
// requires every client to identify with an app registered at
// my.telegram.org; set MESSAGE_MCP_TELEGRAM_API_ID and _API_HASH.
func telegramCredentials(example string) string {
	if v := envValue("MESSAGE_MCP_TELEGRAM_API_ID"); reDigits.MatchString(v) {
		example = reAPIID.ReplaceAllString(example, "api_id: "+v)
	}
	if v := strings.ToLower(envValue("MESSAGE_MCP_TELEGRAM_API_HASH")); reHash.MatchString(v) {
		example = reAPIHash.ReplaceAllString(example, "api_hash: "+v)
	}
	return example
}

// telegramCredentialsProblem explains why Telegram logins cannot work. Without
// valid credentials the bridge falls back to its placeholder app, which
// Telegram rejects with API_ID_INVALID (or a QR login that never appears).
// It never echoes the values themselves.
func telegramCredentialsProblem() string {
	const where = "; get both from https://my.telegram.org (API development tools) and restart the server"
	id, hash := envValue("MESSAGE_MCP_TELEGRAM_API_ID"), envValue("MESSAGE_MCP_TELEGRAM_API_HASH")
	var bad []string
	switch {
	case id == "":
		bad = append(bad, "MESSAGE_MCP_TELEGRAM_API_ID is not set")
	case !reDigits.MatchString(id):
		bad = append(bad, fmt.Sprintf("MESSAGE_MCP_TELEGRAM_API_ID must be the numeric api_id (got %d characters that are not all digits)", len(id)))
	}
	switch {
	case hash == "":
		bad = append(bad, "MESSAGE_MCP_TELEGRAM_API_HASH is not set")
	case !reHash.MatchString(strings.ToLower(hash)):
		bad = append(bad, fmt.Sprintf("MESSAGE_MCP_TELEGRAM_API_HASH must be the 32-character hex api_hash (got %d characters)", len(hash)))
	}
	if len(bad) == 0 {
		return ""
	}
	return "Telegram is not configured: " + strings.Join(bad, ", ") + where
}

// lineQRLogin turns on the LINE QR flow. The bridge hides it by default
// because Beeper's clients prefer email login; for an agent, scanning a QR
// code avoids typing the LINE password at all.
func lineQRLogin(example string) string {
	return strings.Replace(example, "qr_login: false", "qr_login: true", 1)
}
