// SPDX-License-Identifier: Apache-2.0

// Package scene defines the intermediate representation (IR) that sits between
// the browser half (extraction) and the PPTX half (mapping and writing).
//
// The scene is a plain-data tree. All geometry is in CSS px relative to the
// slide origin. Unit conversion happens only in the mapper. The IR is
// JSON-serializable and is unstable until v1.0.
package scene

import (
	"errors"
	"fmt"
)

// Kind identifies what a Node is.
type Kind string

const (
	KindGroup  Kind = "group"  // container; only Children are meaningful
	KindShape  Kind = "shape"  // box decoration, optionally with Text
	KindText   Kind = "text"   // text box without decoration
	KindImage  Kind = "image"  // bitmap picture (Image.Media)
	KindTable  Kind = "table"  // native table
	KindSVG    Kind = "svg"    // SVG picture (Image.Media = svg, Image.Fallback = png)
	KindRaster Kind = "raster" // element screenshot (Image.Media = png)
)

// Deck is a whole presentation.
type Deck struct {
	Width  float64 `json:"width"`  // slide width in CSS px
	Height float64 `json:"height"` // slide height in CSS px
	Slides []Slide `json:"slides"`
	// Media holds every embedded binary, keyed by an opaque ID (the SHA-256 of
	// the content in extracted decks). Nodes refer to entries by key.
	Media map[string]*Media `json:"media,omitempty"`
	// Fonts holds font files captured from the page (web fonts). They are
	// only used when font embedding is requested.
	Fonts []FontFile `json:"fonts,omitempty"`
}

// Media is one embedded binary.
type Media struct {
	Type string `json:"type"` // "png" | "jpeg" | "gif" | "svg"
	Data []byte `json:"data"`
}

// FontFile is a raw font file (TTF, OTF, WOFF or WOFF2) captured from a page.
type FontFile struct {
	Source string `json:"source"` // URL or path it came from
	Data   []byte `json:"data"`
}

// Slide is one slide.
type Slide struct {
	Background *Fill  `json:"background,omitempty"`
	Nodes      []Node `json:"nodes"` // paint order, back to front
	Notes      string `json:"notes,omitempty"`
	Source     string `json:"source,omitempty"`
}

// Rect is a box in CSS px relative to the slide origin.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// RGBA is an 8-bit sRGB color with alpha in 0..1.
type RGBA struct {
	R uint8   `json:"r"`
	G uint8   `json:"g"`
	B uint8   `json:"b"`
	A float64 `json:"a"`
}

// Node is one drawable object.
type Node struct {
	ID   string `json:"id"`             // stable: slide index + DOM path hash
	Name string `json:"name,omitempty"` // PPTX shape name
	Kind Kind   `json:"kind"`
	// Box is the untransformed border box. When Rotate is non-zero the box is
	// positioned so that its center is the center of the rotated element.
	Box     Rect    `json:"box"`
	Rotate  float64 `json:"rotate,omitempty"` // degrees, clockwise
	Opacity float64 `json:"opacity"`          // 0..1, already multiplied down from ancestors
	Fill    *Fill   `json:"fill,omitempty"`
	Border  *Border `json:"border,omitempty"`
	// Radius is the corner radius in px: top-left, top-right, bottom-right,
	// bottom-left, already clamped to the box.
	Radius [4]float64 `json:"radius"`
	// Shape overrides the geometry derived from Radius. "" or "ellipse".
	Shape  string    `json:"shape,omitempty"`
	Shadow *Shadow   `json:"shadow,omitempty"`
	Text   *TextBody `json:"text,omitempty"`
	Image  *Image    `json:"image,omitempty"`
	Table  *Table    `json:"table,omitempty"`
	// RasterID is the capture key of the source element. It is used during
	// extraction (screenshots) and kept for debugging.
	RasterID string `json:"rasterId,omitempty"`
	// RasterReason says why a KindRaster node was rasterized.
	RasterReason string `json:"rasterReason,omitempty"`
	Link         string `json:"link,omitempty"`
	// Role is RoleTitle for the slide's title (at most one node per slide,
	// with text). It is written as the slide's title placeholder.
	Role     string `json:"role,omitempty"`
	Children []Node `json:"children,omitempty"` // only for KindGroup
}

// RoleTitle marks the node that becomes the slide's title placeholder.
const RoleTitle = "title"

// Fill kinds.
const (
	FillSolid  = "solid"
	FillLinear = "linear"
	FillImage  = "image"
)

// Fill is a solid color, a linear gradient, or an image.
type Fill struct {
	Kind  string  `json:"kind"`
	Color RGBA    `json:"color"`           // FillSolid
	Angle float64 `json:"angle,omitempty"` // FillLinear: CSS degrees (0 = to top, 90 = to right)
	Stops []Stop  `json:"stops,omitempty"` // FillLinear
	Image *Image  `json:"image,omitempty"` // FillImage
}

// Stop is one gradient stop. Pos is in 0..1.
type Stop struct {
	Pos   float64 `json:"pos"`
	Color RGBA    `json:"color"`
}

// Image refers to embedded media.
type Image struct {
	Src      string `json:"src,omitempty"`      // original URL (informational)
	Media    string `json:"media,omitempty"`    // key into Deck.Media
	Fallback string `json:"fallback,omitempty"` // PNG key, for SVG pictures
	// Crop is the fraction of the source cut off at left, top, right, bottom.
	Crop [4]float64 `json:"crop"`
	// Inset is the fraction of the box left empty at left, top, right, bottom
	// (only for image fills, e.g. background-size: contain).
	Inset [4]float64 `json:"inset"`
	Alt   string     `json:"alt,omitempty"`
}

// Dash styles. Dashes and dots follow Chrome's pattern for the border width;
// a double line is two lines, each a third of the width.
const (
	DashSolid  = "solid"
	DashDash   = "dash"
	DashDot    = "dot"
	DashDouble = "double"
)

// BorderSide is one edge of a border.
type BorderSide struct {
	Width float64 `json:"width"`
	Color RGBA    `json:"color"`
	Dash  string  `json:"dash,omitempty"`
}

// Border is either uniform (Width, Color, Dash) or per side (Sides set).
type Border struct {
	Width float64 `json:"width,omitempty"`
	Color RGBA    `json:"color"`
	Dash  string  `json:"dash,omitempty"`
	// Sides is top, right, bottom, left. When set, the uniform fields are ignored.
	Sides *[4]BorderSide `json:"sides,omitempty"`
}

// Shadow is a single outer shadow.
type Shadow struct {
	OffsetX float64 `json:"offsetX"`
	OffsetY float64 `json:"offsetY"`
	Blur    float64 `json:"blur"`
	Color   RGBA    `json:"color"`
}

// TextBody is the text content of a shape, text box, or table cell.
type TextBody struct {
	// Insets are left, top, right, bottom in px (padding + border widths).
	Insets [4]float64 `json:"insets"`
	Anchor string     `json:"anchor,omitempty"` // "t" | "ctr" | "b"
	// Wrap reports whether CSS allows the text to wrap.
	Wrap bool `json:"wrap"`
	// SingleLine reports that Chrome laid the text out on exactly one line.
	SingleLine bool   `json:"singleLine"`
	Paras      []Para `json:"paras"`
}

// Para is one paragraph.
type Para struct {
	Align string `json:"align,omitempty"` // "l" | "ctr" | "r" | "just"
	// LineHeightPx is the height of a line in Chrome, written as exact line
	// spacing. The extractor resolves line-height: normal too. 0 = let the
	// viewer use its own single spacing.
	LineHeightPx float64 `json:"lineHeightPx,omitempty"`
	// AscentPx and DescentPx are the font's ascent and descent (of the
	// paragraph's font, or of the run that sets the height of a single tall
	// line), used for baseline calibration. 0 = unknown.
	AscentPx     float64 `json:"ascentPx,omitempty"`
	DescentPx    float64 `json:"descentPx,omitempty"`
	RTL          bool    `json:"rtl,omitempty"` // CSS direction: rtl
	SpaceBefore  float64 `json:"spaceBefore,omitempty"`
	SpaceAfter   float64 `json:"spaceAfter,omitempty"`
	IndentPx     float64 `json:"indentPx,omitempty"`     // first-line indent relative to MarginLeftPx (negative = hanging)
	MarginLeftPx float64 `json:"marginLeftPx,omitempty"` // left margin of the text
	// TabSizePx is the distance between tab stops (CSS tab-size) for
	// paragraphs whose runs keep tab characters (white-space: pre*).
	TabSizePx float64 `json:"tabSizePx,omitempty"`
	Level     int     `json:"level,omitempty"`
	Bullet    *Bullet `json:"bullet,omitempty"`
	Runs      []Run   `json:"runs"`
	// Lines is the text of each visual line as Chrome wrapped it. It is
	// recorded only for wrapped multi-line paragraphs and is used only with
	// TextWrap=PreserveLines.
	Lines []string `json:"lines,omitempty"`
	// Room says how much the text width can change before Chrome's line
	// breaks would change. nil when the lines could not be measured.
	Room *Room `json:"room,omitempty"`
}

// Room is the margin a wrapped paragraph has around Chrome's line breaks,
// in px of text width.
type Room struct {
	// ShrinkPx is the smallest free space at the end of a line: a narrower
	// text area makes that line overflow onto the next.
	ShrinkPx float64 `json:"shrinkPx"`
	// GrowPx is the smallest extra width that would let a line take the
	// first word of the line after it. 0 when no line ends in a soft wrap.
	GrowPx float64 `json:"growPx,omitempty"`
}

// Bullet kinds.
const (
	BulletNone = "none"
	BulletChar = "char"
	BulletAuto = "auto"
)

// Bullet describes a list marker.
type Bullet struct {
	Kind    string  `json:"kind"`
	Glyph   string  `json:"glyph,omitempty"`   // BulletChar
	Font    string  `json:"font,omitempty"`    // BulletChar, optional
	Color   *RGBA   `json:"color,omitempty"`   // nil = follow text
	SizePct float64 `json:"sizePct,omitempty"` // 0 = follow text; 100 = same size
	Scheme  string  `json:"scheme,omitempty"`  // BulletAuto: DrawingML scheme, e.g. "arabicPeriod"
	StartAt int     `json:"startAt,omitempty"` // BulletAuto
}

// FieldSlideNumber makes PowerPoint display the number of the current slide.
const FieldSlideNumber = "slidenum"

// Run is a span of uniformly formatted text, a field, or a line break.
type Run struct {
	Text    string `json:"text,omitempty"`
	Field   string `json:"field,omitempty"` // FieldSlideNumber or "". Text holds the cached value.
	Family  string `json:"family,omitempty"`
	WebFont bool   `json:"webFont,omitempty"`
	// Face is the font Chrome drew the run with when Weight is not 400 or 700
	// (or the run sets font-stretch) and that font is known. It is either a
	// family of its own for that weight, such as "Arial Black" or "Segoe UI
	// Semibold", written as the typeface with bold off, or Family itself
	// when Chrome drew Family's regular or bold face, as PowerPoint will.
	// Empty when the weight can only be approximated.
	Face string `json:"face,omitempty"`
	// EAFamily and CSFamily are the fonts Chrome used for East Asian and
	// complex-script (Arabic, Hebrew, Indic, Thai) characters in the run.
	// Empty when the run has none or the font is unknown.
	EAFamily        string  `json:"eaFamily,omitempty"`
	CSFamily        string  `json:"csFamily,omitempty"`
	SizePx          float64 `json:"sizePx,omitempty"`
	Weight          int     `json:"weight,omitempty"` // CSS font-weight, 1..1000
	Bold            bool    `json:"bold,omitempty"`   // Weight >= 600
	Italic          bool    `json:"italic,omitempty"`
	Underline       bool    `json:"underline,omitempty"`
	Strike          bool    `json:"strike,omitempty"`
	Color           RGBA    `json:"color"`
	Highlight       *RGBA   `json:"highlight,omitempty"`
	LetterSpacingPx float64 `json:"letterSpacingPx,omitempty"`
	Caps            string  `json:"caps,omitempty"`     // "" | "all" | "small"
	Baseline        int     `json:"baseline,omitempty"` // 0 | +30 super | -25 sub
	Link            string  `json:"link,omitempty"`
	Shadow          *Shadow `json:"shadow,omitempty"` // text-shadow
	Break           bool    `json:"break,omitempty"`  // <br>; becomes a:br
	// Fill is a linear gradient drawn inside the glyphs (CSS
	// background-clip: text). Color stays a solid stand-in for it. The
	// gradient is laid out on FillBox, the box the page sizes it to. LineBox
	// is the line the run sits on: from the start of its first character to
	// the end of its last (trailing spaces excluded), one line height tall.
	// All three are set together or not at all.
	Fill    *Fill `json:"fill,omitempty"`
	FillBox *Rect `json:"fillBox,omitempty"`
	LineBox *Rect `json:"lineBox,omitempty"`
}

// Table is a native table. The grid is rectangular: every row has len(Cols)
// cells, and cells covered by a span carry HMerge or VMerge.
type Table struct {
	Cols []float64  `json:"cols"` // column widths in px
	Rows []TableRow `json:"rows"`
}

// TableRow is one table row.
type TableRow struct {
	H     float64 `json:"h"`
	Cells []Cell  `json:"cells"`
}

// Cell is one grid cell.
type Cell struct {
	ColSpan int   `json:"colSpan,omitempty"` // >1 on the origin cell of a horizontal span
	RowSpan int   `json:"rowSpan,omitempty"` // >1 on the origin cell of a vertical span
	HMerge  bool  `json:"hMerge,omitempty"`  // covered by a cell to the left
	VMerge  bool  `json:"vMerge,omitempty"`  // covered by a cell above
	Fill    *Fill `json:"fill,omitempty"`
	// Borders is top, right, bottom, left; nil = no border.
	Borders [4]*BorderSide `json:"borders"`
	Text    *TextBody      `json:"text,omitempty"`
}

// Validate checks structural invariants of the deck.
func (d *Deck) Validate() error {
	if d == nil {
		return errors.New("scene: nil deck")
	}
	if d.Width <= 0 || d.Height <= 0 {
		return fmt.Errorf("scene: invalid slide size %gx%g", d.Width, d.Height)
	}
	for i := range d.Slides {
		s := &d.Slides[i]
		if s.Background != nil {
			if err := d.validateFill(s.Background); err != nil {
				return fmt.Errorf("scene: slide %d background: %w", i+1, err)
			}
		}
		for j := range s.Nodes {
			if err := d.validateNode(&s.Nodes[j]); err != nil {
				return fmt.Errorf("scene: slide %d: %w", i+1, err)
			}
		}
	}
	return nil
}

func (d *Deck) hasMedia(key string) bool {
	m, ok := d.Media[key]
	return ok && m != nil && len(m.Data) > 0
}

func (d *Deck) validateFill(f *Fill) error {
	switch f.Kind {
	case FillSolid:
	case FillLinear:
		if len(f.Stops) < 2 {
			return errors.New("linear fill needs at least 2 stops")
		}
	case FillImage:
		if f.Image == nil || !d.hasMedia(f.Image.Media) {
			return errors.New("image fill refers to missing media")
		}
	default:
		return fmt.Errorf("unknown fill kind %q", f.Kind)
	}
	return nil
}

func (d *Deck) validateNode(n *Node) error {
	fail := func(format string, a ...any) error {
		return fmt.Errorf("node %q (%s): %s", n.ID, n.Kind, fmt.Sprintf(format, a...))
	}
	if n.Box.W < 0 || n.Box.H < 0 {
		return fail("negative size")
	}
	if n.Fill != nil {
		if err := d.validateFill(n.Fill); err != nil {
			return fail("%v", err)
		}
	}
	switch n.Kind {
	case KindGroup:
		if len(n.Children) == 0 {
			return fail("empty group")
		}
		for i := range n.Children {
			if err := d.validateNode(&n.Children[i]); err != nil {
				return err
			}
		}
	case KindShape:
	case KindText:
		if n.Text == nil {
			return fail("missing text")
		}
	case KindImage, KindRaster:
		if n.Image == nil || !d.hasMedia(n.Image.Media) {
			return fail("missing media")
		}
	case KindSVG:
		if n.Image == nil || !d.hasMedia(n.Image.Media) || !d.hasMedia(n.Image.Fallback) {
			return fail("SVG picture needs svg media and a PNG fallback")
		}
	case KindTable:
		if n.Table == nil || len(n.Table.Cols) == 0 {
			return fail("missing table grid")
		}
		for r, row := range n.Table.Rows {
			if len(row.Cells) != len(n.Table.Cols) {
				return fail("row %d has %d cells, want %d", r, len(row.Cells), len(n.Table.Cols))
			}
		}
	default:
		return fail("unknown kind")
	}
	if n.Kind != KindGroup && len(n.Children) > 0 {
		return fail("only groups may have children")
	}
	return nil
}
