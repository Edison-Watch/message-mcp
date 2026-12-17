//go:build unix

package browserlogin

import (
	"os/exec"
	"syscall"
)

// Ctrl-C in the MCP client's terminal must not close a regular browser.
func detachBrowser(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
