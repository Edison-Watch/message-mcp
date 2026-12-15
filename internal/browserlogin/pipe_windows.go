//go:build windows

package browserlogin

import (
	"errors"
	"os/exec"
)

// usePipe is false on Windows: Go cannot give a child process the extra file
// descriptors --remote-debugging-pipe needs, so the browser listens on a
// random localhost port instead (see the DevToolsActivePort handling).
const usePipe = false

func attachPipes(*exec.Cmd) (transport, func(), error) {
	return nil, nil, errors.New("pipes are not supported on Windows")
}
