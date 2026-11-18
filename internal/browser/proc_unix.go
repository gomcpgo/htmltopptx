// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package browser

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/gomcpgo/htmltopptx/internal/cdp"
)

// pipeSupported reports whether --remote-debugging-pipe can be used.
const pipeSupported = true

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// Negative pid = the whole process group (Chrome's helpers included).
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		cmd.Process.Kill()
	}
}

// attachPipe wires fd 3 (Chrome reads commands) and fd 4 (Chrome writes
// responses) and returns the parent-side transport plus the child-side files
// to close after the process has started.
func attachPipe(cmd *exec.Cmd) (*cdp.PipeTransport, []*os.File, error) {
	childRead, parentWrite, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	parentRead, childWrite, err := os.Pipe()
	if err != nil {
		childRead.Close()
		parentWrite.Close()
		return nil, nil, err
	}
	cmd.ExtraFiles = []*os.File{childRead, childWrite}
	return cdp.NewPipeTransport(parentWrite, parentRead), []*os.File{childRead, childWrite}, nil
}
