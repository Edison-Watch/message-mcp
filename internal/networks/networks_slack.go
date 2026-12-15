//go:build slack

// Slack is not in the default build for now: its browser sign-in has not
// passed a live test (see docs/BUILDING.md). Build with -tags slack to try it.
package networks

import (
	slack "go.mau.fi/mautrix-slack/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

func init() {
	register("slack", func() bridgev2.NetworkConnector { return &slack.SlackConnector{} })
}
