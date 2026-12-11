// Package networks lists the mautrix bridgev2 connectors compiled into the binary.
package networks

import (
	"os"
	"regexp"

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
	{ID: "line", Name: "LINE", New: nil, // filled in by networks_line.go unless built with -tags noline
		Note: "login by QR code (default flow): scan it with the LINE app, then enter the PIN shown here on the phone (QR needs Letter Sealing turned on in LINE; if QR fails, use the email flow); or the email flow: email and password, then enter the PIN shown here in the LINE app. Signs out the LINE Chrome extension"},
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
	registerPatched(id, ctor, nil)
}

// registerPatched is register plus a PatchExample hook for build-tagged networks.
func registerPatched(id string, ctor func() bridgev2.NetworkConnector, patch func(string) string) {
	for i := range registry {
		if registry[i].ID == id {
			registry[i].New = ctor
			if patch != nil {
				registry[i].PatchExample = patch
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
