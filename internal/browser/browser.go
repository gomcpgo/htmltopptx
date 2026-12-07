// SPDX-License-Identifier: Apache-2.0

// Package browser finds, launches and shuts down Chrome, and connects to an
// already running Chrome.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomcpgo/htmltopptx/internal/cdp"
)

// MinMajorVersion is the oldest supported Chrome major version.
const MinMajorVersion = 120

// ErrNotFound is returned by Find when no Chrome binary can be located.
var ErrNotFound = errors.New("chrome not found")

// Config configures Launch.
type Config struct {
	Path      string   // "" = auto-detect
	Args      []string // extra flags, appended
	NoSandbox bool
	// Transport forces "pipe" or "ws". "" picks pipe where supported.
	Transport string
}

// Browser is a running (or remote) Chrome with an open CDP connection.
type Browser struct {
	Conn    *cdp.Conn
	Product string // e.g. "Chrome/131.0.6778.86"
	Remote  bool   // connected through a URL; not our process

	cmd      *exec.Cmd
	dir      string
	waitDone chan struct{}
	stderr   *tailBuffer
	once     sync.Once
}

// Find locates a Chrome binary: explicit path, then HTMLTOPPTX_CHROME and
// CHROME_PATH, then well-known locations.
func Find(explicit string) (string, error) {
	if explicit != "" {
		if p, err := exec.LookPath(explicit); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("%w: %s", ErrNotFound, explicit)
	}
	for _, env := range []string{"HTMLTOPPTX_CHROME", "CHROME_PATH"} {
		if v := os.Getenv(env); v != "" {
			if p, err := exec.LookPath(v); err == nil {
				return p, nil
			}
		}
	}
	for _, c := range candidates() {
		if strings.ContainsAny(c, `/\`) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", ErrNotFound
}

func candidates() []string {
	switch runtime.GOOS {
	case "darwin":
		apps := []string{
			"Google Chrome.app/Contents/MacOS/Google Chrome",
			"Chromium.app/Contents/MacOS/Chromium",
			"Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
			"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
		var out []string
		for _, a := range apps {
			out = append(out, "/Applications/"+a)
		}
		if home, err := os.UserHomeDir(); err == nil {
			for _, a := range apps {
				out = append(out, filepath.Join(home, "Applications", a))
			}
		}
		return append(out, "chrome-headless-shell", "chromium")
	case "windows":
		var out []string
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			out = append(out,
				filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(base, `Chromium\Application\chrome.exe`),
				filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
			)
		}
		return append(out, "chrome.exe", "msedge.exe", "chrome-headless-shell.exe")
	default:
		return []string{
			"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
			"chrome-headless-shell", "microsoft-edge",
		}
	}
}

// Launch starts a headless Chrome with a fresh temporary profile.
func Launch(ctx context.Context, cfg Config) (*Browser, error) {
	path, err := Find(cfg.Path)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "htmltopptx-chrome-")
	if err != nil {
		return nil, err
	}
	usePipe := pipeSupported
	switch cfg.Transport {
	case "ws":
		usePipe = false
	case "pipe":
		if !pipeSupported {
			os.RemoveAll(dir)
			return nil, errors.New("browser: pipe transport is not supported on this platform")
		}
	}

	args := []string{
		"--user-data-dir=" + dir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--disable-sync",
		"--mute-audio",
		"--hide-scrollbars",
		"--force-device-scale-factor=1",
		"--font-render-hinting=none",
		"--force-color-profile=srgb",
		// GPU rasterization makes gradient dithering vary by one level between
		// screenshots, so rasterized elements were not byte-identical.
		"--disable-gpu",
	}
	// chrome-headless-shell is always headless and does not take the flag.
	if !strings.Contains(strings.ToLower(filepath.Base(path)), "headless-shell") {
		args = append([]string{"--headless"}, args...)
	}
	if usePipe {
		args = append(args, "--remote-debugging-pipe")
	} else {
		args = append(args, "--remote-debugging-port=0")
	}
	if cfg.NoSandbox {
		args = append(args, "--no-sandbox")
	}
	args = append(args, cfg.Args...)
	args = append(args, "about:blank")

	cmd := exec.Command(path, args...)
	setProcAttr(cmd)
	b := &Browser{cmd: cmd, dir: dir, waitDone: make(chan struct{}), stderr: &tailBuffer{max: 8 << 10}}
	cmd.Stderr = b.stderr

	var transport cdp.Transport
	var childFiles []*os.File
	if usePipe {
		pt, files, err := attachPipe(cmd)
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		transport, childFiles = pt, files
	}
	if err := cmd.Start(); err != nil {
		for _, f := range childFiles {
			f.Close()
		}
		if transport != nil {
			transport.Close()
		}
		os.RemoveAll(dir)
		return nil, fmt.Errorf("start %s: %w", path, err)
	}
	for _, f := range childFiles {
		f.Close()
	}
	go func() {
		cmd.Wait()
		close(b.waitDone)
	}()

	if !usePipe {
		wsURL, err := b.awaitDevToolsPort(ctx)
		if err == nil {
			transport, err = cdp.DialWS(ctx, wsURL)
		}
		if err != nil {
			b.kill()
			return nil, b.launchErr(err)
		}
	}
	b.Conn = cdp.NewConn(transport)

	if err := b.checkVersion(ctx); err != nil {
		b.Conn.Close()
		b.kill()
		return nil, b.launchErr(err)
	}
	return b, nil
}

func (b *Browser) launchErr(err error) error {
	if tail := strings.TrimSpace(b.stderr.String()); tail != "" {
		return fmt.Errorf("%w; chrome stderr: %s", err, tail)
	}
	return err
}

// awaitDevToolsPort reads the DevToolsActivePort file Chrome writes into the
// profile directory when started with --remote-debugging-port=0.
func (b *Browser) awaitDevToolsPort(ctx context.Context) (string, error) {
	file := filepath.Join(b.dir, "DevToolsActivePort")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if data, err := os.ReadFile(file); err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 {
				if port, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil {
					return fmt.Sprintf("ws://127.0.0.1:%d%s", port, strings.TrimSpace(lines[1])), nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-b.waitDone:
			return "", errors.New("chrome exited before opening its DevTools port")
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return "", errors.New("timed out waiting for chrome's DevTools port")
		}
	}
}

// Connect attaches to a running Chrome. rawURL is either the HTTP DevTools
// endpoint (http://host:port) or a WebSocket URL (ws://host:port/devtools/browser/...).
func Connect(ctx context.Context, rawURL string) (*Browser, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("browser url: %w", err)
	}
	wsURL := rawURL
	if u.Scheme == "http" || u.Scheme == "https" {
		wsURL, err = discoverWS(ctx, u)
		if err != nil {
			return nil, err
		}
	}
	t, err := cdp.DialWS(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	b := &Browser{Conn: cdp.NewConn(t), Remote: true}
	if err := b.checkVersion(ctx); err != nil {
		b.Conn.Close()
		return nil, err
	}
	return b, nil
}

func discoverWS(ctx context.Context, u *url.URL) (string, error) {
	v := *u
	v.Path = "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("browser url: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var info struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := json.Unmarshal(body, &info); err != nil || info.WS == "" {
		return "", fmt.Errorf("browser url: %s did not return a webSocketDebuggerUrl", v.String())
	}
	// Chrome reports the host it thinks it has (often 127.0.0.1 inside a
	// container); keep the host the caller reached it on.
	w, err := url.Parse(info.WS)
	if err != nil {
		return "", err
	}
	w.Host = u.Host
	if u.Scheme == "https" {
		w.Scheme = "wss"
	}
	return w.String(), nil
}

var versionRE = regexp.MustCompile(`/(\d+)\.`)

func (b *Browser) checkVersion(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var v struct {
		Product string `json:"product"`
	}
	if err := b.Conn.Call(cctx, "", "Browser.getVersion", nil, &v); err != nil {
		select {
		case <-b.exited():
			return errors.New("chrome exited during startup")
		default:
		}
		return fmt.Errorf("Browser.getVersion: %w", err)
	}
	b.Product = v.Product
	if m := versionRE.FindStringSubmatch(v.Product); m != nil {
		if major, _ := strconv.Atoi(m[1]); major > 0 && major < MinMajorVersion {
			return fmt.Errorf("%s is too old; Chrome %d or newer is required", v.Product, MinMajorVersion)
		}
	}
	return nil
}

func (b *Browser) exited() <-chan struct{} {
	if b.waitDone == nil {
		return make(chan struct{}) // remote: never
	}
	return b.waitDone
}

func (b *Browser) kill() {
	if b.cmd != nil {
		killTree(b.cmd)
		select {
		case <-b.waitDone:
		case <-time.After(5 * time.Second):
		}
	}
	if b.dir != "" {
		removeAllRetry(b.dir)
	}
}

// Close shuts Chrome down: Browser.close, a 3 s grace period, then a kill of
// the whole process group, and removal of the temporary profile. For a remote
// browser only the connection is closed.
func (b *Browser) Close() error {
	b.once.Do(func() {
		if b.Remote {
			b.Conn.Close()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		b.Conn.Call(ctx, "", "Browser.close", nil, nil)
		select {
		case <-b.waitDone:
		case <-ctx.Done():
		}
		cancel()
		b.Conn.Close()
		b.kill()
	})
	return nil
}

// removeAllRetry tolerates Chrome helpers that are still releasing files.
func removeAllRetry(dir string) {
	for i := 0; i < 10; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
