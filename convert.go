// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gomcpgo/htmltopptx/internal/browser"
	"github.com/gomcpgo/htmltopptx/internal/extract"
	"github.com/gomcpgo/htmltopptx/scene"
)

// Converter owns one Chrome process (or one connection to a remote Chrome).
// It is safe for concurrent use; reuse it across conversions.
type Converter struct {
	opts Options
	br   *browser.Browser
	sem  chan struct{}
	log  *slog.Logger
}

// New starts Chrome (or connects to Options.BrowserURL) and returns a Converter.
func New(ctx context.Context, opts Options) (*Converter, error) {
	if opts.Width <= 0 || opts.Height <= 0 {
		opts.Width, opts.Height = 1280, 720
	}
	if opts.SlideSelector == "" {
		opts.SlideSelector = ".slide"
	}
	if opts.NotesSelector == "" {
		opts.NotesSelector = "aside.notes"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 60 * time.Second
	}
	if opts.RasterScale <= 0 {
		opts.RasterScale = 2
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = min(4, runtime.GOMAXPROCS(0))
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	var br *browser.Browser
	var err error
	if opts.BrowserURL != "" {
		br, err = browser.Connect(ctx, opts.BrowserURL)
	} else {
		br, err = browser.Launch(ctx, browser.Config{
			Path: opts.ChromePath, Args: opts.ChromeArgs, NoSandbox: opts.NoSandbox,
			Transport: os.Getenv("HTMLTOPPTX_TRANSPORT"),
		})
	}
	if err != nil {
		if errors.Is(err, browser.ErrNotFound) {
			return nil, &ChromeNotFoundError{Path: opts.ChromePath}
		}
		return nil, &ChromeLaunchError{Err: err}
	}
	log.Debug("chrome ready", "product", br.Product, "remote", br.Remote)
	return &Converter{opts: opts, br: br, sem: make(chan struct{}, opts.Concurrency), log: log}, nil
}

// Close shuts Chrome down and removes its temporary profile.
func (c *Converter) Close() error { return c.br.Close() }

func (c *Converter) extractOptions() extract.Options {
	o := c.opts
	mode := "auto"
	switch o.Mode {
	case Selector:
		mode = "selector"
	case Page:
		mode = "page"
	}
	mismatch := "scale"
	if o.SizeMismatch == Crop {
		mismatch = "crop"
	}
	return extract.Options{
		Mode: mode, SlideSelector: o.SlideSelector, NotesSelector: o.NotesSelector, SkipHiddenSlides: o.SkipHiddenSlides,
		Width: o.Width, Height: o.Height, SizeMismatch: mismatch,
		WaitSelector: o.WaitSelector, WaitExpr: o.WaitExpr, SettleDelay: o.SettleDelay, Timeout: o.Timeout,
		DisableJavaScript: o.DisableJavaScript, BlockNetwork: o.BlockNetwork,
		RasterScale: o.RasterScale, FailOnRaster: o.FailOnRaster,
		CaptureFonts: o.EmbedFonts, Remote: c.br.Remote, Logger: c.log,
	}
}

func wrapErr(label string, err error) error {
	var te *extract.TimeoutError
	var ne *extract.NavigationError
	var re *extract.RasterRequiredError
	switch {
	case errors.As(err, &te):
		return &TimeoutError{Source: label, Stage: te.Stage}
	case errors.As(err, &ne):
		return &NavigationError{Source: label, Status: ne.Status, NetError: ne.NetError}
	case errors.As(err, &re):
		return &RasterizeRequiredError{Source: label, Triggers: re.Triggers}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("htmltopptx: %s: %w", label, err)
}

// Extract runs only the browser half and returns the scene, for debugging,
// testing, or custom pipelines.
func (c *Converter) Extract(ctx context.Context, srcs []Source) (*scene.Deck, *Result, error) {
	if len(srcs) == 0 {
		return nil, nil, errors.New("htmltopptx: no sources")
	}
	eo := c.extractOptions()
	outs := make([]*extract.Output, len(srcs))
	errs := make([]error, len(srcs))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for i, s := range srcs {
		es, err := s.source()
		if err != nil {
			return nil, nil, fmt.Errorf("htmltopptx: %w", err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case c.sem <- struct{}{}:
				defer func() { <-c.sem }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			out, err := extract.Run(ctx, c.br.Conn, es, eo)
			if err != nil {
				errs[i] = wrapErr(es.Label, err)
				cancel() // fail fast
				return
			}
			for k := range out.Slides {
				out.Slides[k].Source = es.Label
			}
			outs[i] = out
		}()
	}
	wg.Wait()
	// Report the first real failure, not the cancellations it caused.
	var first error
	for _, err := range errs {
		if err == nil {
			continue
		}
		if first == nil || (errors.Is(first, context.Canceled) && !errors.Is(err, context.Canceled)) {
			first = err
		}
	}
	if first != nil {
		return nil, nil, first
	}

	deck := &scene.Deck{Width: float64(c.opts.Width), Height: float64(c.opts.Height), Media: map[string]*scene.Media{}}
	res := &Result{Warnings: []Warning{}, Fonts: []FontUse{}}
	seenFont := map[string]bool{}
	for _, out := range outs {
		offset := len(deck.Slides)
		for k := range out.Slides {
			renumber(out.Slides[k].Nodes, offset+k+1)
		}
		deck.Slides = append(deck.Slides, out.Slides...)
		for key, md := range out.Media {
			deck.Media[key] = md
		}
		for _, f := range out.Fonts {
			if !seenFont[f.Source] {
				seenFont[f.Source] = true
				deck.Fonts = append(deck.Fonts, f)
			}
		}
		for _, w := range out.Warnings {
			slide := 0
			if w.Slide > 0 {
				slide = offset + w.Slide
			}
			res.Warnings = append(res.Warnings, Warning{Code: w.Code, Slide: slide, Element: w.Element, Message: w.Message})
		}
		res.Rasterized += out.Rasterized
	}
	res.Slides = len(deck.Slides)
	res.Fonts = fontUses(deck)
	for _, f := range res.Fonts {
		if f.IsWebFont {
			res.Warnings = append(res.Warnings, Warning{Code: "W_WEBFONT", Message: fmt.Sprintf("web font %q must be installed on the viewer's machine (or embedded) to render as designed", f.Family)})
		}
	}
	return deck, res, nil
}

// renumber rewrites node IDs so the slide prefix is the deck-wide index.
func renumber(nodes []scene.Node, slide int) {
	for i := range nodes {
		n := &nodes[i]
		if j := strings.IndexByte(n.ID, '-'); j >= 0 {
			n.ID = fmt.Sprintf("s%d%s", slide, n.ID[j:])
		}
		renumber(n.Children, slide)
	}
}

func fontUses(deck *scene.Deck) []FontUse {
	type use struct {
		web    bool
		slides map[int]bool
	}
	uses := map[string]*use{}
	var visitText func(tb *scene.TextBody, slide int)
	visitText = func(tb *scene.TextBody, slide int) {
		if tb == nil {
			return
		}
		for _, p := range tb.Paras {
			for _, r := range p.Runs {
				if r.Break || r.Family == "" {
					continue
				}
				u := uses[r.Family]
				if u == nil {
					u = &use{slides: map[int]bool{}}
					uses[r.Family] = u
				}
				u.web = u.web || r.WebFont
				u.slides[slide] = true
			}
		}
	}
	var visit func(nodes []scene.Node, slide int)
	visit = func(nodes []scene.Node, slide int) {
		for i := range nodes {
			n := &nodes[i]
			visitText(n.Text, slide)
			if n.Table != nil {
				for _, row := range n.Table.Rows {
					for c := range row.Cells {
						visitText(row.Cells[c].Text, slide)
					}
				}
			}
			visit(n.Children, slide)
		}
	}
	for i := range deck.Slides {
		visit(deck.Slides[i].Nodes, i+1)
	}
	out := make([]FontUse, 0, len(uses))
	for fam, u := range uses {
		fu := FontUse{Family: fam, IsWebFont: u.web}
		for s := range u.slides {
			fu.Slides = append(fu.Slides, s)
		}
		sort.Ints(fu.Slides)
		out = append(out, fu)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Family < out[j].Family })
	return out
}

// Convert renders all sources and writes a single .pptx to w.
func (c *Converter) Convert(ctx context.Context, srcs []Source, w io.Writer) (*Result, error) {
	deck, res, err := c.Extract(ctx, srcs)
	if err != nil {
		return nil, err
	}
	return c.finish(deck, res, w)
}

// finish runs the PPTX half and merges its warnings into res.
func (c *Converter) finish(deck *scene.Deck, res *Result, w io.Writer) (*Result, error) {
	warnings, embedded, err := writeDeck(deck, w, c.opts.writeOptions())
	if err != nil {
		return nil, err
	}
	res.Warnings = append(res.Warnings, warnings...)
	markEmbedded(res, embedded, c.opts.FontMap)
	return res, nil
}

// markEmbedded flags the font uses whose typeface was embedded and drops
// their W_WEBFONT warning.
func markEmbedded(res *Result, embedded []string, fontMap map[string]string) {
	if len(embedded) == 0 {
		return
	}
	got := map[string]bool{}
	for _, e := range embedded {
		got[strings.ToLower(e)] = true
	}
	done := map[string]bool{}
	for i := range res.Fonts {
		f := &res.Fonts[i]
		name := f.Family
		if mapped, ok := fontMap[name]; ok {
			name = mapped
		}
		if got[strings.ToLower(name)] {
			f.Embedded = true
			done[f.Family] = true
		}
	}
	kept := res.Warnings[:0]
	for _, w := range res.Warnings {
		if w.Code == "W_WEBFONT" {
			skip := false
			for fam := range done {
				if strings.Contains(w.Message, fmt.Sprintf("%q", fam)) {
					skip = true
				}
			}
			if skip {
				continue
			}
		}
		kept = append(kept, w)
	}
	res.Warnings = kept
}

// ConvertFile is a one-shot convenience: New + Convert + Close. in is a file
// path or an http(s):// or file:// URL.
func ConvertFile(ctx context.Context, in, out string, opts Options) (*Result, error) {
	c, err := New(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return c.ConvertToFile(ctx, []Source{SourceFor(in)}, out)
}

// SourceFor returns URL(in) for http(s):// and file:// inputs and File(in) otherwise.
func SourceFor(in string) Source {
	lower := strings.ToLower(in)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "file://") {
		return URL(in)
	}
	return File(in)
}

// ConvertToFile converts srcs and writes the result to path atomically: the
// file appears only if the conversion succeeds.
func (c *Converter) ConvertToFile(ctx context.Context, srcs []Source, path string) (*Result, error) {
	deck, res, err := c.Extract(ctx, srcs)
	if err != nil {
		return nil, err
	}
	return c.WriteFile(deck, res, path)
}

// WriteFile writes an extracted deck to path atomically, merging the mapping
// warnings into res (as Convert does).
func (c *Converter) WriteFile(deck *scene.Deck, res *Result, path string) (*Result, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".htmltopptx-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	res, err = c.finish(deck, res, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	return res, nil
}
