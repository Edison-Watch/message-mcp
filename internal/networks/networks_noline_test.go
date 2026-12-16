//go:build noline

package networks

import "testing"

// The lite build leaves LINE out.
func TestLineLeftOut(t *testing.T) {
	for _, d := range All() {
		if d.ID == "line" {
			t.Fatal("LINE registered in a noline build")
		}
	}
}
