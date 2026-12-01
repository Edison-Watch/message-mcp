//go:build !notelegram

// Telegram is in the default build. It is about 30 MB of the binary (its
// whole API schema is generated Go code), so the "lite" build leaves it out
// with -tags notelegram.
package networks

import (
	telegram "go.mau.fi/mautrix-telegram/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

func init() {
	register("telegram", func() bridgev2.NetworkConnector { return &telegram.TelegramConnector{} })
}
