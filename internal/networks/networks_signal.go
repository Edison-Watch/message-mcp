//go:build signal

// Signal needs the native libsignal_ffi library (Rust), so it is only
// compiled in with -tags signal. See docs/BUILDING.md.
package networks

import (
	signal "go.mau.fi/mautrix-signal/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
)

func init() {
	register("signal", func() bridgev2.NetworkConnector { return &signal.SignalConnector{} })
}
