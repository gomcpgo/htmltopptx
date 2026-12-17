// SPDX-License-Identifier: Apache-2.0

// Package extract drives one Chrome tab through the browser half of the
// pipeline: configure, navigate, wait for readiness, normalize, extract the
// scene, capture rasters and fetch resources.
package extract

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomcpgo/htmltopptx/internal/cdp"
	"github.com/gomcpgo/htmltopptx/scene"
)

//go:embed normalize.js
var normalizeJS string

//go:embed extract.js
var extractJS string

// freezeCSS stops motion as early as possible. normalize.js
// injects the same rules again, which also covers pages with scripts disabled.
const freezeCSS = `*,*::before,*::after{animation-play-state:paused!important;animation-delay:-1ms!important;transition:none!important;caret-color:transparent!important}`

// Options configures Run.
type Options struct {
	Mode             string // "auto" | "selector" | "page"
	SlideSelector    string
	NotesSelector    string
	SkipHiddenSlides bool
	Width, Height    int
	SizeMismatch     string // "scale" | "crop"

	WaitSelector string
	WaitExpr     string
	SettleDelay  time.Duration
	Timeout      time.Duration

	DisableJavaScript bool
	BlockNetwork      bool

	RasterScale  float64
	FailOnRaster bool
	CaptureFonts bool
	// Remote reports that Chrome runs elsewhere and cannot read local files.
	Remote bool
	Logger *slog.Logger
}

// Source is one input document.
type Source struct {
	URL     string // navigated to when HTML is nil
	HTML    []byte // in-memory document
	BaseDir string // base directory for HTML
	Label   string // for messages
}

// Warning mirrors the public warning type.
type Warning struct {
	Code    string `json:"code"`
	Slide   int    `json:"slide"` // 1-based within this source; 0 = source level
	Element string `json:"element"`
	Message string `json:"message"`
}

// Output is the scene fragment of one source.
type Output struct {
	Slides     []scene.Slide
	Media      map[string]*scene.Media
	Fonts      []scene.FontFile
	Warnings   []Warning
	Rasterized int
}

// TimeoutError reports which readiness stage was still pending.
type TimeoutError struct {
	Stage string
}

func (e *TimeoutError) Error() string { return "timed out during: " + e.Stage }

// NavigationError reports a failed page load.
type NavigationError struct {
	Status   int    // HTTP status, if any
	NetError string // Chrome net error, if any
}

func (e *NavigationError) Error() string {
	if e.NetError != "" {
		return "navigation failed: " + e.NetError
	}
	return "navigation failed: HTTP " + strconv.Itoa(e.Status)
}

// RasterRequiredError lists the rasterization triggers found in strict mode.
type RasterRequiredError struct {
	Triggers []string
}

func (e *RasterRequiredError) Error() string {
	return fmt.Sprintf("%d element(s) require rasterization: %s", len(e.Triggers), strings.Join(e.Triggers, "; "))
}

type jsRaster struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
	Clip struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"clip"`
	Box scene.Rect `json:"box"`
}

type jsProbe struct {
	ID      int    `json:"id"`
	CSS     string `json:"css"`     // what was probed, for the debug log
	Generic string `json:"generic"` // the generic family in the list, if any
	Named   string `json:"named"`   // the first installed family in the list, if any
	Kind    string `json:"kind"`    // "" family, "face" weight or stretch, "ea" or "cs" script fallback
	Ref     int    `json:"ref"`     // for "face": the probe of the regular or bold face
}

type jsOut struct {
	Mode     string              `json:"mode"`
	Slides   []scene.Slide       `json:"slides"`
	Warnings []Warning           `json:"warnings"`
	Rasters  map[string]jsRaster `json:"rasters"`
	SVGs     map[string]string   `json:"svgs"`
	Probes   []jsProbe           `json:"probes"`
}

type tab struct {
	conn    *cdp.Conn
	session string
	o       Options
	log     *slog.Logger

	mu     sync.Mutex
	stage  string
	events map[string]map[string]bool // loaderId -> lifecycle names seen
	status map[string]int             // loaderId -> document HTTP status
	fonts  map[string]string          // font URL -> network requestId
	notify chan struct{}

	frameID  string
	js       jsOut
	out      *Output
	shots    map[string]string // raster key -> media key ("" = failed)
	fetched  map[string]string // url -> media key ("" = unusable)
	canvas   string            // page background override in effect: "", "clear" or "white"
	triggers []string
}

func (t *tab) setStage(s string) {
	t.mu.Lock()
	t.stage = s
	t.mu.Unlock()
	t.log.Debug("stage", "stage", s)
}

func (t *tab) call(ctx context.Context, method string, params, result any) error {
	return t.conn.Call(ctx, t.session, method, params, result)
}

type m = map[string]any

// Run processes one source in a new tab.
func Run(ctx context.Context, conn *cdp.Conn, src Source, o Options) (out *Output, err error) {
	if o.Timeout <= 0 {
		o.Timeout = 60 * time.Second
	}
	if o.RasterScale <= 0 {
		o.RasterScale = 2
	}
	log := o.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	t := &tab{
		conn: conn, o: o, log: log.With("source", src.Label),
		events: map[string]map[string]bool{}, status: map[string]int{}, fonts: map[string]string{},
		notify:  make(chan struct{}, 1),
		out:     &Output{Media: map[string]*scene.Media{}},
		shots:   map[string]string{},
		fetched: map[string]string{},
	}
	defer func() {
		if err != nil && errors.Is(err, context.DeadlineExceeded) && parent.Err() == nil {
			t.mu.Lock()
			err = &TimeoutError{Stage: t.stage}
			t.mu.Unlock()
		}
	}()

	t.setStage("open tab")
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := conn.Call(ctx, "", "Target.createTarget", m{"url": "about:blank"}, &target); err != nil {
		return nil, err
	}
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn.Call(cctx, "", "Target.closeTarget", m{"targetId": target.TargetID}, nil)
		ccancel()
	}()
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.Call(ctx, "", "Target.attachToTarget", m{"targetId": target.TargetID, "flatten": true}, &att); err != nil {
		return nil, err
	}
	t.session = att.SessionID
	remove := conn.On(t.session, t.onEvent)
	defer remove()

	if err := t.configure(ctx); err != nil {
		return nil, err
	}
	if err := t.navigate(ctx, src); err != nil {
		return nil, err
	}
	if err := t.ready(ctx); err != nil {
		return nil, err
	}
	if err := t.extract(ctx); err != nil {
		return nil, err
	}
	if err := t.resolve(ctx); err != nil {
		return nil, err
	}
	if len(t.triggers) > 0 {
		return nil, &RasterRequiredError{Triggers: t.triggers}
	}
	if o.CaptureFonts {
		t.setStage("fonts")
		t.captureFonts(ctx)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.out.Slides = t.js.Slides
	t.out.Warnings = append(t.js.Warnings, t.out.Warnings...)
	return t.out, nil
}

func (t *tab) onEvent(method string, params json.RawMessage) {
	switch method {
	case "Page.lifecycleEvent":
		var e struct {
			LoaderID string `json:"loaderId"`
			Name     string `json:"name"`
		}
		if json.Unmarshal(params, &e) != nil {
			return
		}
		t.mu.Lock()
		if t.events[e.LoaderID] == nil {
			t.events[e.LoaderID] = map[string]bool{}
		}
		t.events[e.LoaderID][e.Name] = true
		t.mu.Unlock()
	case "Network.responseReceived":
		var e struct {
			RequestID string `json:"requestId"`
			LoaderID  string `json:"loaderId"`
			Type      string `json:"type"`
			Response  struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &e) != nil {
			return
		}
		t.mu.Lock()
		switch e.Type {
		case "Document":
			if _, seen := t.status[e.LoaderID]; !seen {
				t.status[e.LoaderID] = e.Response.Status
			}
		case "Font":
			t.fonts[e.Response.URL] = e.RequestID
		}
		t.mu.Unlock()
	default:
		return
	}
	select {
	case t.notify <- struct{}{}:
	default:
	}
}

func (t *tab) configure(ctx context.Context) error {
	t.setStage("configure tab")
	steps := []struct {
		method string
		params any
		skip   bool
	}{
		{"Page.enable", nil, false},
		{"Page.setLifecycleEventsEnabled", m{"enabled": true}, false},
		{"Network.enable", nil, false},
		{"Emulation.setDeviceMetricsOverride", m{"width": t.o.Width, "height": t.o.Height, "deviceScaleFactor": 1, "mobile": false}, false},
		{"Emulation.setEmulatedMedia", m{"features": []m{{"name": "prefers-reduced-motion", "value": "reduce"}}}, false},
		{"Emulation.setScriptExecutionDisabled", m{"value": true}, !t.o.DisableJavaScript},
		{"Page.addScriptToEvaluateOnNewDocument", m{"source": `(()=>{const add=()=>{const s=document.createElement('style');s.textContent=` + strconv.Quote(freezeCSS) + `;(document.head||document.documentElement).appendChild(s)};if(document.documentElement)add();else document.addEventListener('readystatechange',add,{once:true})})()`}, false},
	}
	for _, s := range steps {
		if s.skip {
			continue
		}
		if err := t.call(ctx, s.method, s.params, nil); err != nil {
			return err
		}
	}
	if t.o.BlockNetwork {
		// Newer Chrome takes urlPatterns; older takes urls.
		err := t.call(ctx, "Network.setBlockedURLs", m{"urlPatterns": []m{
			{"urlPattern": "http://*:*/*", "block": true},
			{"urlPattern": "https://*:*/*", "block": true},
		}}, nil)
		if err != nil {
			err = t.call(ctx, "Network.setBlockedURLs", m{"urls": []string{"http://*", "https://*"}}, nil)
		}
		if err != nil {
			return fmt.Errorf("cannot block network: %w", err)
		}
	}
	return nil
}

var (
	baseRE    = regexp.MustCompile(`(?i)<base[\s>]`)
	headRE    = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
	htmlRE    = regexp.MustCompile(`(?i)<html(\s[^>]*)?>`)
	doctypeRE = regexp.MustCompile(`(?i)<!doctype[^>]*>`)
)

// FileURL converts a local path to a file:// URL.
func FileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive letter
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// injectBase adds <base href> for baseDir when the document has none.
func injectBase(html []byte, baseDir string) []byte {
	if baseDir == "" || baseRE.Match(html) {
		return html
	}
	abs, err := filepath.Abs(baseDir)
	if err != nil {
		return html
	}
	tag := []byte(`<base href="` + FileURL(abs) + `/">`)
	at := 0
	for _, re := range []*regexp.Regexp{headRE, htmlRE, doctypeRE} {
		if loc := re.FindIndex(html); loc != nil {
			at = loc[1]
			break
		}
	}
	out := make([]byte, 0, len(html)+len(tag))
	out = append(out, html[:at]...)
	out = append(out, tag...)
	return append(out, html[at:]...)
}

func (t *tab) navigate(ctx context.Context, src Source) error {
	t.setStage("navigate")
	target := src.URL
	if src.HTML != nil {
		html := injectBase(src.HTML, src.BaseDir)
		if t.o.Remote {
			// A remote Chrome cannot read our temp files.
			var ft struct {
				FrameTree struct {
					Frame struct {
						ID string `json:"id"`
					} `json:"frame"`
				} `json:"frameTree"`
			}
			if err := t.call(ctx, "Page.getFrameTree", nil, &ft); err != nil {
				return err
			}
			return t.call(ctx, "Page.setDocumentContent", m{"frameId": ft.FrameTree.Frame.ID, "html": string(html)}, nil)
		}
		f, err := os.CreateTemp("", "htmltopptx-*.html")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, werr := f.Write(html)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
		target = FileURL(f.Name())
	}
	if err := t.load(ctx, target); err != nil {
		return err
	}
	return t.revealPrint(ctx)
}

// revealJS finds a reveal.js deck that the slide selector misses. It returns
// null for any other page, "" when the deck is already in its print layout,
// or else the URL that loads it in its print layout. %s is the slide selector.
// A match on the .reveal element itself doesn't count: reveal.js adds its
// transition name to it, and the default transition is "slide".
const revealJS = `(() => {
  try { if (Array.from(document.querySelectorAll(%s)).some(e => !e.classList.contains('reveal'))) return null; } catch (e) { return null; }
  if (!document.querySelector('.reveal .slides > section') || !(window.Reveal || document.querySelector('.reveal-viewport'))) return null;
  if (/print-pdf/i.test(location.search)) return '';
  if (location.protocol === 'about:') return null;
  const u = new URL(location.href);
  u.search += (u.search ? '&' : '?') + 'print-pdf';
  return u.href;
})()`

// revealPrint converts a reveal.js deck from its print layout (?print-pdf),
// where every slide and fragment step is a .pdf-page. On screen reveal.js
// shows only the current slide and moves the others away with transforms.
func (t *tab) revealPrint(ctx context.Context) error {
	if t.o.Mode != "auto" || t.o.DisableJavaScript {
		return nil
	}
	var href *string
	if err := t.eval(ctx, fmt.Sprintf(revealJS, strconv.Quote(t.o.SlideSelector)), false, &href); err != nil || href == nil {
		return err
	}
	if *href != "" {
		if err := t.load(ctx, *href); err != nil {
			return err
		}
	}
	if err := t.poll(ctx, "reveal.js print layout", "!!document.querySelector('.reveal .pdf-page') && !document.querySelector('.loading-scroll-mode')"); err != nil {
		return err
	}
	t.o.Mode, t.o.SlideSelector = "selector", ".pdf-page"
	t.warn("W_REVEAL_PRINT", 0, "", "reveal.js deck: converted from its print layout (?print-pdf), one slide per print page")
	return nil
}

// load navigates the tab to url and waits for the load event and the network.
func (t *tab) load(ctx context.Context, url string) error {
	var nav struct {
		FrameID   string `json:"frameId"`
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := t.call(ctx, "Page.navigate", m{"url": url}, &nav); err != nil {
		return err
	}
	if nav.ErrorText != "" {
		return &NavigationError{NetError: nav.ErrorText}
	}
	t.frameID = nav.FrameID

	seen := func(name string) bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.events[nav.LoaderID][name]
	}
	t.setStage("load event")
	if err := t.waitFor(ctx, 0, func() bool { return seen("load") }); err != nil {
		return err
	}
	t.mu.Lock()
	status := t.status[nav.LoaderID]
	t.mu.Unlock()
	if status >= 400 {
		return &NavigationError{Status: status}
	}
	t.setStage("network idle")
	// networkAlmostIdle, or 2 s, whichever comes first.
	if err := t.waitFor(ctx, 2*time.Second, func() bool { return seen("networkAlmostIdle") || seen("networkIdle") }); err != nil {
		return err
	}
	return nil
}

// waitFor blocks until cond is true, max elapses (0 = no limit), or ctx ends.
func (t *tab) waitFor(ctx context.Context, max time.Duration, cond func() bool) error {
	var limit <-chan time.Time
	if max > 0 {
		tm := time.NewTimer(max)
		defer tm.Stop()
		limit = tm.C
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if cond() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.conn.Done():
			return cdp.ErrClosed
		case <-limit:
			return nil
		case <-t.notify:
		case <-tick.C:
		}
	}
}

// eval evaluates a JS expression and decodes its JSON-serializable value.
func (t *tab) eval(ctx context.Context, expr string, await bool, out any) error {
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := t.call(ctx, "Runtime.evaluate", m{"expression": expr, "returnByValue": true, "awaitPromise": await}, &res)
	if err != nil {
		return err
	}
	if d := res.ExceptionDetails; d != nil {
		msg := d.Exception.Description
		if msg == "" {
			msg = d.Text
		}
		return fmt.Errorf("page script error: %s", msg)
	}
	if out != nil && len(res.Result.Value) > 0 {
		return json.Unmarshal(res.Result.Value, out)
	}
	return nil
}

// evalJSON evaluates an expression that returns a JSON string.
func (t *tab) evalJSON(ctx context.Context, expr string, await bool, out any) error {
	var s string
	if err := t.eval(ctx, expr, await, &s); err != nil {
		return err
	}
	return json.Unmarshal([]byte(s), out)
}

// poll waits until the JS expression expr is true.
func (t *tab) poll(ctx context.Context, stage, expr string) error {
	t.setStage(stage)
	var lastErr error
	err := t.waitFor(ctx, 0, func() bool {
		var ok bool
		lastErr = t.eval(ctx, expr, false, &ok)
		return lastErr == nil && ok
	})
	if err != nil && lastErr != nil && !errors.Is(lastErr, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", stage, lastErr)
	}
	return err
}

func (t *tab) ready(ctx context.Context) error {
	t.setStage("inject scripts")
	if err := t.eval(ctx, normalizeJS+"\n"+extractJS+"\ntrue", false, nil); err != nil {
		return err
	}
	t.setStage("fonts and images")
	if err := t.eval(ctx, "__h2p.ready()", true, nil); err != nil {
		return err
	}
	if t.o.WaitSelector != "" {
		if err := t.poll(ctx, "wait selector "+t.o.WaitSelector, "!!document.querySelector("+strconv.Quote(t.o.WaitSelector)+")"); err != nil {
			return err
		}
	}
	if t.o.WaitExpr != "" {
		if err := t.poll(ctx, "wait expression", "!!("+t.o.WaitExpr+")"); err != nil {
			return err
		}
	}
	if t.o.WaitSelector != "" || t.o.WaitExpr != "" {
		// Content added while waiting may have brought fonts and images.
		t.setStage("fonts and images")
		if err := t.eval(ctx, "__h2p.ready()", true, nil); err != nil {
			return err
		}
	}
	if t.o.SettleDelay > 0 {
		t.setStage("settle delay")
		select {
		case <-time.After(t.o.SettleDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type domNode struct {
	NodeID         int       `json:"nodeId"`
	Attributes     []string  `json:"attributes"`
	PseudoType     string    `json:"pseudoType"`
	Children       []domNode `json:"children"`
	PseudoElements []domNode `json:"pseudoElements"`
}

func (n *domNode) attr(name string) string {
	for i := 0; i+1 < len(n.Attributes); i += 2 {
		if n.Attributes[i] == name {
			return n.Attributes[i+1]
		}
	}
	return ""
}

// pseudoQuads measures the border quads of ::before/::after boxes. There is
// no DOM API for this, so it goes through CDP.
func (t *tab) pseudoQuads(ctx context.Context, hosts []string) map[string]map[string][]float64 {
	out := map[string]map[string][]float64{}
	if len(hosts) == 0 {
		return out
	}
	want := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		want[h] = true
	}
	var doc struct {
		Root domNode `json:"root"`
	}
	if err := t.call(ctx, "DOM.getDocument", m{"depth": -1}, &doc); err != nil {
		t.log.Debug("DOM.getDocument failed", "err", err)
		return out
	}
	var visit func(n *domNode)
	visit = func(n *domNode) {
		if id := n.attr("data-h2p-id"); id != "" && want[id] {
			for i := range n.PseudoElements {
				pe := &n.PseudoElements[i]
				if pe.PseudoType != "before" && pe.PseudoType != "after" {
					continue
				}
				var bm struct {
					Model struct {
						Border []float64 `json:"border"`
					} `json:"model"`
				}
				if err := t.call(ctx, "DOM.getBoxModel", m{"nodeId": pe.NodeID}, &bm); err != nil || len(bm.Model.Border) != 8 {
					continue
				}
				if out[id] == nil {
					out[id] = map[string][]float64{}
				}
				out[id][pe.PseudoType] = bm.Model.Border
			}
		}
		for i := range n.Children {
			visit(&n.Children[i])
		}
	}
	visit(&doc.Root)
	return out
}

func (t *tab) extract(ctx context.Context) error {
	t.setStage("normalize")
	mode := t.o.Mode
	if mode == "" {
		mode = "auto"
	}
	nopts, _ := json.Marshal(m{"mode": mode, "selector": t.o.SlideSelector, "notes": t.o.NotesSelector, "skipHidden": t.o.SkipHiddenSlides})
	var norm struct {
		Error     string   `json:"error"`
		Mode      string   `json:"mode"`
		Slides    int      `json:"slides"`
		GeomHosts []string `json:"geomHosts"`
	}
	if err := t.evalJSON(ctx, "__h2p.normalize("+string(nopts)+")", false, &norm); err != nil {
		return err
	}
	if norm.Error != "" {
		return errors.New(norm.Error)
	}
	quads := t.pseudoQuads(ctx, norm.GeomHosts)

	t.setStage("extract")
	eopts, _ := json.Marshal(m{
		"width": t.o.Width, "height": t.o.Height,
		"sizeMismatch": t.o.SizeMismatch, "pseudo": quads,
	})
	if err := t.evalJSON(ctx, "__h2p.extract("+string(eopts)+")", true, &t.js); err != nil {
		return err
	}
	t.log.Debug("extracted", "mode", t.js.Mode, "slides", len(t.js.Slides), "rasters", len(t.js.Rasters))
	return nil
}

// resolve fills in everything the page script could not: platform font
// names, image bytes and screenshots.
func (t *tab) resolve(ctx context.Context) error {
	t.setStage("font detection")
	fonts := t.probeFonts(ctx)

	t.setStage("resources and rasters")
	for i := range t.js.Slides {
		s := &t.js.Slides[i]
		if s.Background != nil && !t.fixFill(ctx, s.Background, i+1, "slide background") {
			s.Background = nil
		}
		s.Nodes = t.fixNodes(ctx, s.Nodes, i+1, fonts)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// probeFonts asks Chrome which platform font drew each probe the page
// script made and returns the names by probe key ("@probe:N").
func (t *tab) probeFonts(ctx context.Context) map[string]string {
	out := map[string]string{}
	if len(t.js.Probes) == 0 {
		return out
	}
	var doc struct {
		Root struct {
			NodeID int `json:"nodeId"`
		} `json:"root"`
	}
	ok := t.call(ctx, "DOM.enable", nil, nil) == nil &&
		t.call(ctx, "CSS.enable", nil, nil) == nil &&
		t.call(ctx, "DOM.getDocument", m{"depth": 0}, &doc) == nil
	seen := map[int]platformFont{}
	for _, p := range t.js.Probes {
		var pf platformFont
		if ok {
			pf = t.platformFont(ctx, doc.Root.NodeID, p.ID)
		}
		seen[p.ID] = pf
		key := "@probe:" + strconv.Itoa(p.ID)
		t.log.Debug("font probe", "css", p.CSS, "kind", p.Kind, "family", pf.Family, "postscript", pf.PostScript)
		switch p.Kind {
		case "":
			name := pf.Family
			if !usableFontName(name) && p.Named != "" {
				name = p.Named
			}
			out[key] = platformFontName(name, p.Generic)
		case "face":
			// The face Chrome drew at the run's weight, against the regular or
			// bold face PowerPoint will pick (the ref probe).
			ref := seen[p.Ref]
			switch {
			case !usableFontName(pf.Family) || !usableFontName(ref.Family):
				// Unknown: the mapper approximates the weight and warns.
			case !strings.EqualFold(pf.Family, ref.Family):
				out[key] = pf.Family // a family of its own: Arial Black, Segoe UI Light
			case pf.PostScript != "" && pf.PostScript == ref.PostScript:
				out[key] = out["@probe:"+strconv.Itoa(p.Ref)] // the face PowerPoint picks too
			}
		default:
			// A script fallback with no usable name is left to the viewer.
			if usableFontName(pf.Family) {
				out[key] = pf.Family
			}
		}
	}
	return out
}

// platformFont is the font Chrome drew most of a probe's glyphs with.
type platformFont struct {
	Family     string // the platform family name: "Arial Black", "Segoe UI Semibold"
	PostScript string // "Arial-Black", "SegoeUI-Semibold"
}

func (t *tab) platformFont(ctx context.Context, root, id int) platformFont {
	var q struct {
		NodeID int `json:"nodeId"`
	}
	sel := `[data-h2p-probe="` + strconv.Itoa(id) + `"]`
	if t.call(ctx, "DOM.querySelector", m{"nodeId": root, "selector": sel}, &q) != nil || q.NodeID == 0 {
		return platformFont{}
	}
	var pf struct {
		Fonts []struct {
			FamilyName     string  `json:"familyName"`
			PostScriptName string  `json:"postScriptName"`
			GlyphCount     float64 `json:"glyphCount"`
		} `json:"fonts"`
	}
	var best platformFont
	if t.call(ctx, "CSS.getPlatformFontsForNode", m{"nodeId": q.NodeID}, &pf) == nil {
		most := -1.0
		for _, f := range pf.Fonts {
			if f.GlyphCount > most {
				most, best = f.GlyphCount, platformFont{f.FamilyName, f.PostScriptName}
			}
		}
	}
	return best
}

// usableFontName reports whether a platform font name can be written as a
// typeface. Hidden system fonts (".SF NS") have no usable name.
func usableFontName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.EqualFold(name, "system-ui")
}

// platformFontName turns the font Chrome reports into a typeface name that
// PowerPoint can use, falling back on a common font for the generic family.
func platformFontName(name, generic string) string {
	if usableFontName(name) {
		return name
	}
	switch generic {
	case "serif", "ui-serif":
		return "Times New Roman"
	case "monospace", "ui-monospace":
		return "Courier New"
	}
	if runtime.GOOS == "darwin" && !strings.HasPrefix(generic, "ui-rounded") {
		return "Helvetica Neue"
	}
	return "Arial"
}

func (t *tab) warn(code string, slide int, element, msg string) {
	t.out.Warnings = append(t.out.Warnings, Warning{Code: code, Slide: slide, Element: element, Message: msg})
}

func (t *tab) addMedia(typ string, data []byte) string {
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:10])
	if _, ok := t.out.Media[key]; !ok {
		t.out.Media[key] = &scene.Media{Type: typ, Data: data}
	}
	return key
}

// sniff returns "png", "jpeg", "gif", "svg" or "".
func sniff(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "gif"
	}
	head := b
	if len(head) > 2048 {
		head = head[:2048]
	}
	if bytes.Contains(bytes.ToLower(head), []byte("<svg")) {
		return "svg"
	}
	return ""
}

// fetch returns the media key and type for a resource the page loaded.
func (t *tab) fetch(ctx context.Context, src string) (key, typ string) {
	if src == "" {
		return "", ""
	}
	if k, ok := t.fetched[src]; ok {
		if k == "" {
			return "", ""
		}
		return k, t.out.Media[k].Type
	}
	var data []byte
	if strings.HasPrefix(src, "data:") {
		data = decodeDataURI(src)
	} else {
		var rc struct {
			Content       string `json:"content"`
			Base64Encoded bool   `json:"base64Encoded"`
		}
		if err := t.call(ctx, "Page.getResourceContent", m{"frameId": t.frameID, "url": src}, &rc); err == nil {
			if rc.Base64Encoded {
				data, _ = base64.StdEncoding.DecodeString(rc.Content)
			} else {
				data = []byte(rc.Content)
			}
		} else {
			t.log.Debug("getResourceContent failed", "url", src, "err", err)
		}
	}
	typ = sniff(data)
	if typ == "" {
		t.fetched[src] = ""
		return "", ""
	}
	key = t.addMedia(typ, data)
	t.fetched[src] = key
	return key, typ
}

func decodeDataURI(s string) []byte {
	i := strings.IndexByte(s, ',')
	if i < 0 {
		return nil
	}
	meta, payload := s[5:i], s[i+1:]
	if strings.HasSuffix(meta, ";base64") {
		b, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, payload))
		if err != nil {
			return nil
		}
		return b
	}
	u, err := url.PathUnescape(payload)
	if err != nil {
		return []byte(payload)
	}
	return []byte(u)
}

// shot captures one registered raster and returns its media key.
// wakeDelay is how long a nested document gets to paint after it was
// scrolled into view for its picture (see wake in normalize.js).
const wakeDelay = 250 * time.Millisecond

func (t *tab) shot(ctx context.Context, key string) string {
	if k, ok := t.shots[key]; ok {
		return k
	}
	t.shots[key] = ""
	r, ok := t.js.Rasters[key]
	if !ok || r.Clip.Width < 0.5 || r.Clip.Height < 0.5 {
		return ""
	}
	// Most rasters are cut out of the page on a transparent canvas. Blend
	// modes and backdrop filters are captured with what is behind them
	// (mode under*), and that includes the canvas, white as in the page.
	canvas, alpha := "clear", 0.0
	if strings.HasPrefix(r.Mode, "under") {
		canvas, alpha = "white", 1
	}
	if t.canvas != canvas {
		c := 255 * int(alpha)
		t.call(ctx, "Emulation.setDefaultBackgroundColorOverride", m{"color": m{"r": c, "g": c, "b": c, "a": alpha}}, nil)
		t.canvas = canvas
	}
	scale := t.o.RasterScale
	if big := max(r.Clip.Width, r.Clip.Height) * scale; big > 8192 {
		scale *= 8192 / big
	}
	var shown bool
	if err := t.eval(ctx, "__h2p.show("+strconv.Quote(r.ID)+","+strconv.Quote(r.Mode)+")", false, &shown); err != nil || !shown {
		return ""
	}
	// Nested documents are painted only when in view (see wake in normalize.js).
	var woke bool
	if err := t.eval(ctx, "__h2p.wake("+strconv.Quote(r.ID)+")", false, &woke); err != nil {
		t.log.Debug("wake failed", "key", key, "err", err)
	} else if woke {
		select {
		case <-time.After(wakeDelay):
		case <-ctx.Done():
		}
	}
	var cap struct {
		Data string `json:"data"`
	}
	err := t.call(ctx, "Page.captureScreenshot", m{
		"format": "png", "captureBeyondViewport": true, "fromSurface": true,
		"clip": m{"x": r.Clip.X, "y": r.Clip.Y, "width": r.Clip.Width, "height": r.Clip.Height, "scale": scale},
	}, &cap)
	t.eval(ctx, "__h2p.unshow()", false, nil)
	if err != nil {
		t.log.Debug("captureScreenshot failed", "key", key, "err", err)
		return ""
	}
	data, err := base64.StdEncoding.DecodeString(cap.Data)
	if err != nil || len(data) == 0 {
		return ""
	}
	k := t.addMedia("png", data)
	t.shots[key] = k
	return k
}

// fixFill resolves an image fill. It returns false when the fill must be dropped.
func (t *tab) fixFill(ctx context.Context, f *scene.Fill, slide int, what string) bool {
	if f.Kind != scene.FillImage || f.Image == nil {
		return true
	}
	img := f.Image
	fallback := strings.TrimPrefix(img.Fallback, "@el:")
	img.Fallback = ""
	key, typ := t.fetch(ctx, img.Src)
	if key != "" && typ != "svg" {
		img.Media = key
		return true
	}
	// SVG or a format PowerPoint cannot read: use a screenshot of the decoration.
	if fallback != "" {
		if t.o.FailOnRaster {
			t.triggers = append(t.triggers, what+": background image format")
			return false
		}
		if k := t.shot(ctx, fallback); k != "" {
			img.Media = k
			img.Crop, img.Inset = [4]float64{}, [4]float64{}
			t.out.Rasterized++
			t.warn("W_IMAGE_REENCODED", slide, what, "background image was re-encoded as PNG: "+shortURL(img.Src))
			return true
		}
	}
	t.warn("W_IMAGE_MISSING", slide, what, "background image could not be read and was dropped: "+shortURL(img.Src))
	return false
}

func shortURL(s string) string {
	if strings.HasPrefix(s, "data:") {
		if i := strings.IndexByte(s, ','); i > 0 && i < 60 {
			return s[:i] + ",…"
		}
		return "data:…"
	}
	if len(s) > 120 {
		return s[:117] + "…"
	}
	return s
}

func (t *tab) fixNodes(ctx context.Context, nodes []scene.Node, slide int, fonts map[string]string) []scene.Node {
	out := nodes[:0]
	for i := range nodes {
		n := nodes[i]
		if t.fixNode(ctx, &n, slide, fonts) {
			out = append(out, n)
		}
	}
	return out
}

func fixText(tb *scene.TextBody, fonts map[string]string) {
	if tb == nil {
		return
	}
	for p := range tb.Paras {
		runs := tb.Paras[p].Runs
		for r := range runs {
			if name, ok := fonts[runs[r].Family]; ok {
				runs[r].Family = name
			}
			runs[r].Face = fonts[runs[r].Face]         // "" when unresolved
			runs[r].EAFamily = fonts[runs[r].EAFamily] // "" when unresolved
			runs[r].CSFamily = fonts[runs[r].CSFamily]
		}
	}
}

// fixNode resolves one node in place. It returns false when the node must be dropped.
func (t *tab) fixNode(ctx context.Context, n *scene.Node, slide int, fonts map[string]string) bool {
	fixText(n.Text, fonts)
	if n.Fill != nil {
		wasImage := n.Fill.Kind == scene.FillImage
		if !t.fixFill(ctx, n.Fill, slide, n.Name) {
			n.Fill = nil
		} else if wasImage && n.Fill.Image.Crop == [4]float64{} && n.Fill.Image.Inset == [4]float64{} && t.out.Media[n.Fill.Image.Media].Type == "png" && t.fetched[n.Fill.Image.Src] == "" {
			// Replaced by a screenshot of the decoration: border and corners are baked in.
			n.Border, n.Shadow, n.Shape, n.Radius = nil, nil, "", [4]float64{}
		}
	}
	switch n.Kind {
	case scene.KindGroup:
		n.Children = t.fixNodes(ctx, n.Children, slide, fonts)
		if len(n.Children) == 0 {
			return false
		}
		if len(n.Children) == 1 {
			*n = n.Children[0]
		}
	case scene.KindShape:
		if n.Fill == nil && n.Border == nil && n.Shadow == nil && n.Text == nil {
			return false
		}
	case scene.KindTable:
		for r := range n.Table.Rows {
			for c := range n.Table.Rows[r].Cells {
				fixText(n.Table.Rows[r].Cells[c].Text, fonts)
			}
		}
	case scene.KindImage:
		key, typ := t.fetch(ctx, n.Image.Src)
		switch {
		case key != "" && typ != "svg":
			n.Image.Media = key
		case key != "" && typ == "svg" && n.Image.Crop == [4]float64{} && n.RasterID != "":
			// SVG picture: vector plus PNG fallback.
			png := t.shot(ctx, n.RasterID)
			if png == "" {
				return false
			}
			n.Kind = scene.KindSVG
			n.Image.Media, n.Image.Fallback = key, png
			n.Border, n.Shadow = nil, nil
			if r, ok := t.js.Rasters[n.RasterID]; ok {
				n.Box = r.Box
			}
			n.Radius, n.Shape = [4]float64{}, ""
		default:
			if t.o.FailOnRaster {
				t.triggers = append(t.triggers, n.Name+": image format cannot be embedded")
				return false
			}
			png := ""
			if n.RasterID != "" {
				png = t.shot(ctx, n.RasterID)
			}
			if png == "" {
				t.warn("W_IMAGE_MISSING", slide, n.Name, "image could not be read and was dropped: "+shortURL(n.Image.Src))
				return false
			}
			n.Image.Media = png
			n.Image.Crop = [4]float64{}
			if r, ok := t.js.Rasters[n.RasterID]; ok {
				n.Box, n.Rotate = r.Box, 0
			}
			n.Border, n.Shadow, n.Shape, n.Radius = nil, nil, "", [4]float64{}
			n.Opacity = 1
			t.out.Rasterized++
			t.warn("W_IMAGE_REENCODED", slide, n.Name, "image was re-encoded as PNG: "+shortURL(n.Image.Src))
		}
	case scene.KindSVG:
		id := strings.TrimPrefix(n.Image.Media, "@svg:")
		markup, ok := t.js.SVGs[id]
		png := t.shot(ctx, n.RasterID)
		if !ok || png == "" {
			return false
		}
		n.Image.Media = t.addMedia("svg", []byte(markup))
		n.Image.Fallback = png
	case scene.KindRaster:
		if t.o.FailOnRaster {
			t.triggers = append(t.triggers, n.Name+": "+n.RasterReason)
			return false
		}
		png := t.shot(ctx, n.RasterID)
		if png == "" {
			return false
		}
		n.Image.Media = png
		t.out.Rasterized++
	}
	return true
}

// captureFonts reads the font files the page loaded. Page.getResourceContent
// does not find fonts from another origin, so they are read by request.
func (t *tab) captureFonts(ctx context.Context) {
	t.mu.Lock()
	fonts := maps.Clone(t.fonts)
	t.mu.Unlock()
	for _, u := range slices.Sorted(maps.Keys(fonts)) {
		if strings.HasPrefix(u, "data:") {
			continue
		}
		var body struct {
			Body          string `json:"body"`
			Base64Encoded bool   `json:"base64Encoded"`
		}
		if err := t.call(ctx, "Network.getResponseBody", m{"requestId": fonts[u]}, &body); err != nil {
			continue
		}
		data := []byte(body.Body)
		if body.Base64Encoded {
			data, _ = base64.StdEncoding.DecodeString(body.Body)
		}
		if len(data) > 0 {
			t.out.Fonts = append(t.out.Fonts, scene.FontFile{Source: u, Data: data})
		}
	}
}
