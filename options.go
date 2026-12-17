// SPDX-License-Identifier: Apache-2.0

// Package htmltopptx converts HTML slides into editable PowerPoint (.pptx)
// files. Headless Chrome is the layout engine; every element is rebuilt as a
// native DrawingML object (text box, shape, picture, table).
package htmltopptx

import (
	"log/slog"
	"strconv"
	"time"
)

// Mode selects how slides are found in a source.
type Mode int

const (
	// Auto uses selector mode if the slide selector matches, else page mode.
	// A reveal.js deck the selector misses is loaded in its print layout
	// (?print-pdf) and each .pdf-page becomes a slide (W_REVEAL_PRINT).
	Auto Mode = iota
	// Selector makes each element matching SlideSelector one slide.
	Selector
	// Page makes each source exactly one slide.
	Page
)

// SizeMismatchPolicy says what to do when a slide element is not the
// configured slide size.
type SizeMismatchPolicy int

const (
	// Scale scales the content to fit the slide (default).
	Scale SizeMismatchPolicy = iota
	// Crop keeps the content at its size and lets the slide bounds clip it.
	Crop
)

// TextWrap selects the strategy for multi-line text.
type TextWrap int

const (
	// Natural lets PowerPoint re-wrap the text in a slightly widened box.
	Natural TextWrap = iota
	// PreserveLines reproduces Chrome's line breaks exactly.
	PreserveLines
)

// Options configures a Converter.
type Options struct {
	// Browser
	ChromePath  string        // "" = auto-detect
	ChromeArgs  []string      // extra flags, appended
	NoSandbox   bool          // adds --no-sandbox (needed in some containers)
	BrowserURL  string        // connect to a running Chrome (http://host:port or ws://...) instead of launching one
	Concurrency int           // parallel tabs; default min(4, GOMAXPROCS)
	Timeout     time.Duration // per source; default 60s

	// Input
	Mode          Mode
	SlideSelector string // default ".slide"
	NotesSelector string // default "aside.notes"
	// SkipHiddenSlides leaves out slide elements the page hides (display:
	// none, visibility: hidden or opacity: 0), with a W_SLIDE_HIDDEN warning.
	// By default they are shown while the deck is converted, laid out like a
	// visible slide, as one-page slide apps hide all but the current slide.
	SkipHiddenSlides bool
	Width, Height    int // CSS px; default 1280x720
	// WidthEMU and HeightEMU set the physical slide size. 0 = Width/Height x 9525.
	// Ignored when Template is set (the template's slide size wins).
	WidthEMU, HeightEMU int64
	SizeMismatch        SizeMismatchPolicy

	// Page readiness
	WaitSelector string        // optional: wait until this matches
	WaitExpr     string        // optional: JS expression that must become truthy
	SettleDelay  time.Duration // extra delay after readiness

	// Security
	DisableJavaScript bool // page scripts off (extraction still works)
	BlockNetwork      bool // block http(s) requests; file:// and data: still load

	// Mapping
	TextWrap     TextWrap
	WrapSlack    float64           // most width a text box gains or loses, as a fraction (0 = default 0.02; <0 disables)
	NoGroup      bool              // do not emit containers as groups
	FontMap      map[string]string // CSS family[:weight] -> PPTX typeface
	RasterScale  float64           // device pixel ratio for rasterized elements; default 2
	FailOnRaster bool              // return an error instead of rasterizing
	// NoBaselineShift turns off the baseline calibration. By default each
	// text box is moved so that PowerPoint's first baseline lands where
	// Chrome's does: CSS splits a line's extra leading above and below the
	// glyphs, while PowerPoint's exact line spacing puts the baseline at a
	// fixed share of the line height. Renderers that place lines like CSS
	// (Apple's Keynote/Quick Look) may look better with the calibration off.
	NoBaselineShift bool

	// Output
	Title  string // document title; default: first text of the first slide
	Author string // dc:creator; default empty
	// Template is the path of an existing .pptx or .potx whose theme, masters
	// and layouts are used. Its slides are dropped.
	Template string
	// TemplateLayout names the slide layout to use. "" = the blank layout.
	TemplateLayout string
	// EmbedFonts embeds the fonts used by the deck when a font file is
	// available: a web font loaded by the page (TTF, OTF, WOFF, WOFF2) or a file
	// listed in FontFiles.
	EmbedFonts bool
	// FontFiles lists TTF, OTF, WOFF or WOFF2 files that may be embedded.
	FontFiles []string

	Logger *slog.Logger
}

// WriteOptions configures Write, the PPTX half of the pipeline.
type WriteOptions struct {
	Title  string
	Author string
	// WidthEMU and HeightEMU set the physical slide size. 0 = deck size x 9525.
	WidthEMU, HeightEMU int64

	TextWrap  TextWrap
	WrapSlack float64
	NoGroup   bool
	FontMap   map[string]string
	// NoBaselineShift turns off the baseline calibration (see Options).
	NoBaselineShift bool

	Template       string
	TemplateLayout string
	EmbedFonts     bool
	FontFiles      []string

	// OnWarning, if set, receives every warning raised while mapping.
	OnWarning func(Warning)
}

// Result reports what a conversion did.
type Result struct {
	Slides     int       `json:"slides"`
	Warnings   []Warning `json:"warnings"`
	Fonts      []FontUse `json:"fonts"`
	Rasterized int       `json:"rasterized"`
}

// FontUse reports one font family used by the deck.
type FontUse struct {
	Family    string `json:"family"`
	IsWebFont bool   `json:"isWebFont"`
	Slides    []int  `json:"slides"`             // 1-based
	Embedded  bool   `json:"embedded,omitempty"` // a font file was embedded for this family
}

// Warning describes one approximation or rasterization.
type Warning struct {
	Code    string `json:"code"`              // stable identifier, e.g. "W_RASTER_EFFECT"
	Slide   int    `json:"slide"`             // 1-based; 0 = deck level
	Element string `json:"element,omitempty"` // short CSS path
	Message string `json:"message"`
}

func (w Warning) String() string {
	s := w.Code
	if w.Slide > 0 {
		s += " slide " + strconv.Itoa(w.Slide)
	}
	if w.Element != "" {
		s += " " + w.Element
	}
	return s + ": " + w.Message
}

func (o Options) writeOptions() WriteOptions {
	return WriteOptions{
		Title: o.Title, Author: o.Author,
		WidthEMU: o.WidthEMU, HeightEMU: o.HeightEMU,
		TextWrap: o.TextWrap, WrapSlack: o.WrapSlack, NoGroup: o.NoGroup, FontMap: o.FontMap,
		NoBaselineShift: o.NoBaselineShift,
		Template:        o.Template, TemplateLayout: o.TemplateLayout,
		EmbedFonts: o.EmbedFonts, FontFiles: o.FontFiles,
	}
}
