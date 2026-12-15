//go:build !windows

package browserlogin

import (
	"bufio"
	"os"
	"os/exec"
)

// usePipe: talk to the browser over --remote-debugging-pipe, which opens no
// network listener.
const usePipe = true

// attachPipes gives cmd the two pipes --remote-debugging-pipe expects as fds
// 3 and 4. Call closeChild once cmd has started.
func attachPipes(cmd *exec.Cmd) (t transport, closeChild func(), err error) {
	toBrowser, browserIn, err := os.Pipe() // browser reads fd 3
	if err != nil {
		return nil, nil, err
	}
	browserOut, fromBrowser, err := os.Pipe() // browser writes fd 4
	if err != nil {
		toBrowser.Close()
		browserIn.Close()
		return nil, nil, err
	}
	cmd.ExtraFiles = []*os.File{toBrowser, fromBrowser}
	closeChild = func() { toBrowser.Close(); fromBrowser.Close() }
	return &pipeTransport{w: browserIn, r: bufio.NewReaderSize(browserOut, 1<<20), rf: browserOut}, closeChild, nil
}
