//go:build !linux

package tools

import (
	"errors"
	"os"
)

// chromeUserOK says whether Chrome can run here: never as root.
func chromeUserOK() bool { return os.Geteuid() != 0 }

// chromeRunAs returns how to run Chrome: as this process's user. Root is
// refused; only the Linux build can hand Chrome to an unprivileged user.
func chromeRunAs() (chromeRun, error) {
	if os.Geteuid() == 0 {
		return chromeRun{}, errors.New("this server runs as root and will not run Chrome as root")
	}
	return chromeRun{}, nil
}
