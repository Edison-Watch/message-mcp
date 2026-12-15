//go:build !noline

package networks

import (
	"strings"
	"testing"
)

// The LINE bridge hides its QR flow unless qr_login is true. If upstream
// renames the key, the patch silently stops working, so check it here.
func TestLineQRLoginPatch(t *testing.T) {
	for _, d := range All() {
		if d.ID != "line" {
			continue
		}
		example, _, _ := d.New().GetConfig()
		if got := d.PatchExample(example); !strings.Contains(got, "qr_login: true") {
			t.Fatalf("LINE example config not patched:\n%s", got)
		}
		return
	}
	t.Fatal("LINE network not registered")
}
