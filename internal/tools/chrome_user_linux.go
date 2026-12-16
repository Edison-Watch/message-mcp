package tools

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"

	"github.com/chromedp/chromedp"
)

// chromeUsers are the accounts Chrome may run as when this server is root:
// MESSAGE_MCP_CHROME_USER, else "chrome" (the Docker image makes it), else
// "nobody".
func chromeUsers() []string {
	if name := os.Getenv("MESSAGE_MCP_CHROME_USER"); name != "" {
		return []string{name}
	}
	return []string{"chrome", "nobody"}
}

// chromeUser is the unprivileged account Chrome runs as, or nil if there is none.
func chromeUser() *user.User {
	for _, name := range chromeUsers() {
		if found, err := user.Lookup(name); err == nil && found.Uid != "0" {
			return found
		}
	}
	return nil
}

// chromeUserOK says whether Chrome can run here: as this user when not root,
// else as an unprivileged account.
func chromeUserOK() bool { return os.Geteuid() != 0 || chromeUser() != nil }

// chromeRunAs returns how to run Chrome. As root, Chrome runs as an
// unprivileged user, with a profile directory of its own and only the
// environment it needs, not the server's (which holds its secrets).
func chromeRunAs() (chromeRun, error) {
	if os.Geteuid() != 0 {
		return chromeRun{}, nil
	}
	u := chromeUser()
	if u == nil {
		return chromeRun{}, fmt.Errorf("this server runs as root and will not run Chrome as root: create an unprivileged user %q, or name one in MESSAGE_MCP_CHROME_USER", chromeUsers()[0])
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err := errors.Join(err1, err2); err != nil {
		return chromeRun{}, err
	}
	// Under /tmp, which every user can traverse; the server's own TMPDIR may
	// sit in a directory only root can enter.
	dir, err := os.MkdirTemp("/tmp", "message-mcp-chrome-")
	if err != nil {
		return chromeRun{}, err
	}
	if err := os.Chown(dir, int(uid), int(gid)); err != nil {
		_ = os.RemoveAll(dir)
		return chromeRun{}, err
	}
	return chromeRun{dir: dir, opts: []chromedp.ExecAllocatorOption{
		chromedp.UserDataDir(dir),
		chromedp.NoInheritEnv,
		chromedp.Env("HOME="+dir, "TMPDIR="+dir, "XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir,
			"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=en_US.UTF-8"),
		chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
			cmd.SysProcAttr = &syscall.SysProcAttr{
				Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}},
				// Go sets this after the user change, so it holds.
				Pdeathsig: syscall.SIGKILL,
			}
		}),
	}}, nil
}
