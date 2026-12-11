//go:build !noline

// LINE is in the default build. The connector is github.com/beeper/line
// (MIT, bridgev2, mautrix-go). It acts as the LINE Chrome extension and
// carries a pure-Go port of LINE's secure module (Letter Sealing E2EE), so
// it needs no native libraries. Leave it out with -tags noline.
package networks

import (
	"strings"

	line "github.com/beeper/line/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

func init() {
	registerPatched("line", func() bridgev2.NetworkConnector { return &line.LineConnector{} }, lineEnableQR)
}

// lineEnableQR turns on QR login. Upstream ships it off by default only
// because Beeper rolls it out behind a feature flag; for a local user it is
// the easiest flow (scan, then type the PIN shown in the step on the phone).
// Email and password login stays available as the second flow.
func lineEnableQR(example string) string {
	return strings.Replace(example, "qr_login: false", "qr_login: true", 1)
}
