// SPDX-License-Identifier: Apache-2.0

// Command htmltopptx converts HTML slides into an editable .pptx file.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gomcpgo/htmltopptx"
)

const (
	exitOK     = 0
	exitError  = 1
	exitUsage  = 2
	exitChrome = 3
	exitStrict = 4
)

type multiFlag []string

func (f *multiFlag) String() string     { return strings.Join(*f, ",") }
func (f *multiFlag) Set(v string) error { *f = append(*f, v); return nil }

const usage = `Usage: htmltopptx [flags] <input>...

Converts HTML slides into an editable PowerPoint file. Inputs are file paths
or http(s):// URLs; their slides are concatenated in order.

  -o, --out FILE            output .pptx (required)
  --mode auto|selector|page (default auto)
  --selector CSS            slide selector (default ".slide")
  --notes CSS               notes selector (default "aside.notes")
  --skip-hidden-slides      leave out slides the page hides (default: show them)
  --size 16:9|4:3|A4|WxH    slide size in CSS px (default 16:9 = 1280x720)
  --chrome PATH             Chrome binary (default: auto-detect)
  --browser-url URL         use a running Chrome (http://host:port or ws://...)
  --no-sandbox              pass --no-sandbox to Chrome (containers)
  --timeout DURATION        per input (default 60s)
  --wait-selector CSS       extra readiness condition
  --wait-expr JS            extra readiness condition
  --settle DURATION         extra delay after ready
  --no-js                   disable page JavaScript
  --offline                 block http(s) requests
  --wrap natural|lines      multi-line text strategy (default natural)
  --no-group                do not emit shape groups
  --no-baseline-shift       do not correct for PowerPoint's line-spacing model
  --font-map FILE           JSON object {"css family[:weight]": "pptx typeface"}
  --raster-scale N          DPR for rasterized elements (default 2)
  --strict                  fail instead of rasterizing
  --template FILE           .pptx/.potx supplying theme, master and layouts
  --template-layout NAME    layout to use from the template (default: blank)
  --embed-fonts             embed fonts (web fonts in TTF/OTF/WOFF/WOFF2, --font-file)
  --font-file FILE          font file that may be embedded (repeatable)
  --title TEXT              document title
  --author TEXT             document author
  --dump-scene FILE         write the scene IR as JSON
  --report FILE             write the result (warnings, fonts) as JSON
  -j, --jobs N              parallel tabs
  -v, --verbose

Exit codes: 0 success, 1 conversion error, 2 usage error,
3 Chrome not found or failed to launch, 4 strict-mode violation.
`

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

func parseSize(s string) (w, h int, err error) {
	switch strings.ToLower(s) {
	case "16:9":
		return 1280, 720, nil
	case "4:3":
		return 1024, 768, nil
	case "a4":
		return 1123, 794, nil
	}
	a, b, ok := strings.Cut(strings.ToLower(s), "x")
	if ok {
		w, _ = strconv.Atoi(a)
		h, _ = strconv.Atoi(b)
	}
	if w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("invalid --size %q (want 16:9, 4:3, A4 or WxH)", s)
	}
	return w, h, nil
}

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("htmltopptx", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		out, mode, selector, notes, size, chrome, browserURL string
		waitSel, waitExpr, wrap, fontMapFile, template       string
		templateLayout, title, author, dumpScene, report     string
		noSandbox, noJS, offline, noGroup, strict, verbose   bool
		embedFonts, noBaseline, skipHidden                   bool
		timeout, settle                                      time.Duration
		rasterScale                                          float64
		jobs                                                 int
		fontFiles                                            multiFlag
	)
	fs.StringVar(&out, "o", "", "")
	fs.StringVar(&out, "out", "", "")
	fs.StringVar(&mode, "mode", "auto", "")
	fs.StringVar(&selector, "selector", ".slide", "")
	fs.StringVar(&notes, "notes", "aside.notes", "")
	fs.StringVar(&size, "size", "16:9", "")
	fs.StringVar(&chrome, "chrome", "", "")
	fs.StringVar(&browserURL, "browser-url", "", "")
	fs.BoolVar(&noSandbox, "no-sandbox", false, "")
	fs.BoolVar(&skipHidden, "skip-hidden-slides", false, "")
	fs.DurationVar(&timeout, "timeout", 60*time.Second, "")
	fs.StringVar(&waitSel, "wait-selector", "", "")
	fs.StringVar(&waitExpr, "wait-expr", "", "")
	fs.DurationVar(&settle, "settle", 0, "")
	fs.BoolVar(&noJS, "no-js", false, "")
	fs.BoolVar(&offline, "offline", false, "")
	fs.StringVar(&wrap, "wrap", "natural", "")
	fs.BoolVar(&noGroup, "no-group", false, "")
	fs.BoolVar(&noBaseline, "no-baseline-shift", false, "")
	fs.StringVar(&fontMapFile, "font-map", "", "")
	fs.Float64Var(&rasterScale, "raster-scale", 2, "")
	fs.BoolVar(&strict, "strict", false, "")
	fs.StringVar(&template, "template", "", "")
	fs.StringVar(&templateLayout, "template-layout", "", "")
	fs.BoolVar(&embedFonts, "embed-fonts", false, "")
	fs.Var(&fontFiles, "font-file", "")
	fs.StringVar(&title, "title", "", "")
	fs.StringVar(&author, "author", "", "")
	fs.StringVar(&dumpScene, "dump-scene", "", "")
	fs.StringVar(&report, "report", "", "")
	fs.IntVar(&jobs, "j", 0, "")
	fs.IntVar(&jobs, "jobs", 0, "")
	fs.BoolVar(&verbose, "v", false, "")
	fs.BoolVar(&verbose, "verbose", false, "")

	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "htmltopptx: "+format+"\n\n", a...)
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	// Allow flags after inputs: parse, collect one positional, repeat.
	var inputs []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(stderr, usage)
				return exitOK
			}
			return usageErr("%v", err)
		}
		if fs.NArg() == 0 {
			break
		}
		inputs = append(inputs, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(inputs) == 0 {
		return usageErr("no input given")
	}
	if out == "" {
		return usageErr("-o/--out is required")
	}

	opts := htmltopptx.Options{
		ChromePath: chrome, BrowserURL: browserURL, NoSandbox: noSandbox, Concurrency: jobs, Timeout: timeout,
		SlideSelector: selector, NotesSelector: notes, SkipHiddenSlides: skipHidden,
		WaitSelector: waitSel, WaitExpr: waitExpr, SettleDelay: settle,
		DisableJavaScript: noJS, BlockNetwork: offline,
		NoGroup: noGroup, NoBaselineShift: noBaseline, RasterScale: rasterScale, FailOnRaster: strict,
		Template: template, TemplateLayout: templateLayout,
		EmbedFonts: embedFonts || len(fontFiles) > 0, FontFiles: fontFiles,
		Title: title, Author: author,
	}
	switch mode {
	case "auto":
		opts.Mode = htmltopptx.Auto
	case "selector":
		opts.Mode = htmltopptx.Selector
	case "page":
		opts.Mode = htmltopptx.Page
	default:
		return usageErr("invalid --mode %q (want auto, selector or page)", mode)
	}
	switch wrap {
	case "natural":
		opts.TextWrap = htmltopptx.Natural
	case "lines":
		opts.TextWrap = htmltopptx.PreserveLines
	default:
		return usageErr("invalid --wrap %q (want natural or lines)", wrap)
	}
	var err error
	if opts.Width, opts.Height, err = parseSize(size); err != nil {
		return usageErr("%v", err)
	}
	if fontMapFile != "" {
		data, err := os.ReadFile(fontMapFile)
		if err != nil {
			return usageErr("--font-map: %v", err)
		}
		if err := json.Unmarshal(data, &opts.FontMap); err != nil {
			return usageErr("--font-map %s: %v", fontMapFile, err)
		}
	}
	for _, in := range inputs {
		if strings.Contains(in, "://") {
			continue
		}
		if st, err := os.Stat(in); err != nil {
			return usageErr("input %s: %v", in, errors.Unwrap(err))
		} else if st.IsDir() {
			return usageErr("input %s is a directory", in)
		}
	}
	if st, err := os.Stat(filepath.Dir(out)); err != nil || !st.IsDir() {
		return usageErr("output directory %s does not exist", filepath.Dir(out))
	}
	if verbose {
		opts.Logger = slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fail := func(err error) int {
		fmt.Fprintln(stderr, err)
		var nf *htmltopptx.ChromeNotFoundError
		var le *htmltopptx.ChromeLaunchError
		var re *htmltopptx.RasterizeRequiredError
		switch {
		case errors.As(err, &nf), errors.As(err, &le):
			return exitChrome
		case errors.As(err, &re):
			return exitStrict
		}
		return exitError
	}

	conv, err := htmltopptx.New(ctx, opts)
	if err != nil {
		return fail(err)
	}
	defer conv.Close()

	srcs := make([]htmltopptx.Source, len(inputs))
	for i, in := range inputs {
		srcs[i] = htmltopptx.SourceFor(in)
	}
	deck, res, err := conv.Extract(ctx, srcs)
	if err != nil {
		return fail(err)
	}
	if dumpScene != "" {
		data, err := json.MarshalIndent(deck, "", "  ")
		if err == nil {
			err = os.WriteFile(dumpScene, data, 0o644)
		}
		if err != nil {
			return fail(fmt.Errorf("htmltopptx: --dump-scene: %w", err))
		}
	}
	res, err = conv.WriteFile(deck, res, out)
	if err != nil {
		return fail(err)
	}
	if report != "" {
		data, err := json.MarshalIndent(res, "", "  ")
		if err == nil {
			err = os.WriteFile(report, data, 0o644)
		}
		if err != nil {
			return fail(fmt.Errorf("htmltopptx: --report: %w", err))
		}
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	fmt.Fprintf(stderr, "%s: %d slide(s), %d warning(s), %d rasterized element(s)\n", out, res.Slides, len(res.Warnings), res.Rasterized)
	return exitOK
}
