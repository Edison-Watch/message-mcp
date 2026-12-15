//go:build !noline

// LINE is in the full build and left out of lite (-tags noline). The
// connector is github.com/beeper/line: a pure-Go port of LINE's Letter
// Sealing module, which is most of its size.
package networks

import (
	line "github.com/beeper/line/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

func init() {
	register("line", func() bridgev2.NetworkConnector { return &line.LineConnector{} })
}
