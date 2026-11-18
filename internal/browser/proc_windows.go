// SPDX-License-Identifier: Apache-2.0

//go:build windows

package browser

import (
	"errors"
	"os"
	"os/exec"
	"strconv"

	"github.com/gomcpgo/htmltopptx/internal/cdp"
)

// pipeSupported is false on Windows: exec.Cmd.ExtraFiles is not supported
// there, so the WebSocket transport is used instead.
const pipeSupported = false

func setProcAttr(cmd *exec.Cmd) {}

func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// taskkill /T also ends Chrome's helper processes.
	if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() != nil {
		cmd.Process.Kill()
	}
}

func attachPipe(cmd *exec.Cmd) (*cdp.PipeTransport, []*os.File, error) {
	return nil, nil, errors.New("browser: pipe transport is not supported on Windows")
}
