//go:build unix

package browserlogin

import (
	"os/exec"
	"testing"
)

func TestRegularBrowserDetached(t *testing.T) {
	cmd := exec.Command("browser")
	detachBrowser(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Fatal("browser would share the terminal's foreground process group")
	}
}
