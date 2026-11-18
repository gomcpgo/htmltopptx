// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"fmt"
	"strconv"
	"strings"
)

// ChromeNotFoundError is returned when no Chrome binary can be located.
type ChromeNotFoundError struct {
	Path string // the explicit path that was tried, if any
}

func (e *ChromeNotFoundError) Error() string {
	if e.Path != "" {
		return "htmltopptx: chrome not found at " + e.Path
	}
	return "htmltopptx: chrome not found; install Chrome or Chromium, or set Options.ChromePath or HTMLTOPPTX_CHROME"
}

// ChromeLaunchError is returned when Chrome cannot be started or reached.
type ChromeLaunchError struct {
	Err error
}

func (e *ChromeLaunchError) Error() string {
	return "htmltopptx: cannot start chrome: " + e.Err.Error()
}
func (e *ChromeLaunchError) Unwrap() error { return e.Err }

// TimeoutError is returned when a source is not ready within Options.Timeout.
type TimeoutError struct {
	Source string
	Stage  string // the stage that was still pending
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("htmltopptx: %s: timed out during %s", e.Source, e.Stage)
}

// NavigationError is returned when a source cannot be loaded.
type NavigationError struct {
	Source   string
	Status   int    // HTTP status, if any
	NetError string // Chrome net error, e.g. "net::ERR_FILE_NOT_FOUND"
}

func (e *NavigationError) Error() string {
	if e.NetError != "" {
		return fmt.Sprintf("htmltopptx: %s: navigation failed: %s", e.Source, e.NetError)
	}
	return fmt.Sprintf("htmltopptx: %s: navigation failed: HTTP %s", e.Source, strconv.Itoa(e.Status))
}

// RasterizeRequiredError is returned in strict mode (Options.FailOnRaster)
// when elements would have to be rasterized.
type RasterizeRequiredError struct {
	Source   string
	Triggers []string
}

func (e *RasterizeRequiredError) Error() string {
	return fmt.Sprintf("htmltopptx: %s: %d element(s) require rasterization: %s", e.Source, len(e.Triggers), strings.Join(e.Triggers, "; "))
}
