// SPDX-License-Identifier: Apache-2.0

package mapper

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// bodyLayout is a text body after wrapping and calibration decisions.
type bodyLayout struct {
	box    scene.Rect // frame; may differ from the input for plain text boxes
	insets [4]float64 // left, top, right, bottom in px
	wrap   string     // "none" | "square"
	anchor string
	paras  []scene.Para
}

// BaselineShift returns how far (in px, positive = up) the text must move so
// that PowerPoint's first baseline lands where Chrome's does. This is the one
// place that encodes how the two place a line.
//
// CSS splits the extra leading of a line half above and half below the
// glyphs, so Chrome's baseline is (lineHeight + ascent - descent)/2 below the
// top of the line.
//
// PowerPoint, with exact line spacing (spcPts), ignores the font's ascent:
// measured in PowerPoint 365 on Windows across Arial, Georgia, Segoe UI,
// Consolas and Bahnschrift at 10-60pt, the baseline sits at 3/4 of the line
// height, except when the line height is at most 1.2 x the font size, where
// it sits min(lineHeight/4, descent) above the bottom of the line.
func BaselineShift(p *scene.Para) float64 {
	if p == nil || p.LineHeightPx <= 0 || p.AscentPx <= 0 || p.AscentPx+p.DescentPx <= 0 {
		return 0
	}
	lh := p.LineHeightPx
	size := 0.0
	for _, r := range p.Runs {
		if !r.Break && r.SizePx > size {
			size = r.SizePx
		}
	}
	below := lh / 4
	if size > 0 && lh <= 1.2*size {
		below = math.Min(below, p.DescentPx)
	}
	chrome := (lh + p.AscentPx - p.DescentPx) / 2
	return (lh - below) - chrome
}

// layoutText decides the frame, insets and wrapping of a text body. box is
// the shape box (already inset for a centred outline), decorated says whether
// the shape has a visible fill or outline (its box must then stay put), and
// borderHalf is the amount the box was inset.
func (st *slideState) layoutText(tb *scene.TextBody, box scene.Rect, decorated bool, borderHalf float64) *bodyLayout {
	lay := &bodyLayout{box: box, insets: tb.Insets, anchor: tb.Anchor, paras: tb.Paras}
	for i := range lay.insets {
		lay.insets[i] = math.Max(0, lay.insets[i]-borderHalf)
	}
	if lay.anchor != "ctr" && lay.anchor != "b" {
		lay.anchor = "t"
	}
	align := "l"
	if len(tb.Paras) > 0 && tb.Paras[0].Align != "" {
		align = tb.Paras[0].Align
	}

	switch {
	case tb.SingleLine || !tb.Wrap:
		lay.wrap = "none"
		// Some viewers (Quick Look, Google Slides) ignore wrap="none" and
		// wrap at the box edge, and their font metrics differ slightly from
		// Chrome's. Give a plain single-line text box some spare width so
		// the line still fits; PowerPoint is unaffected.
		if slack := st.m.opts.WrapSlack*box.W + 2; tb.SingleLine && st.m.opts.WrapSlack > 0 && !decorated {
			switch align {
			case "r":
				lay.box.X -= slack
			case "ctr", "just":
				lay.box.X -= slack / 2
			}
			lay.box.W += slack
		}
	case st.m.opts.PreserveLines && st.preserveBody(lay):
		lay.wrap = "none"
	default:
		lay.wrap = "square"
		if slack := wrapExtra(tb.Paras, st.m.opts.WrapSlack*box.W); slack != 0 {
			if decorated {
				// The box must not move: give the text room inside it.
				switch align {
				case "r":
					lay.insets[0] = math.Max(0, lay.insets[0]-slack)
				case "ctr", "just":
					lay.insets[0] = math.Max(0, lay.insets[0]-slack/2)
					lay.insets[2] = math.Max(0, lay.insets[2]-slack/2)
				default:
					lay.insets[2] = math.Max(0, lay.insets[2]-slack)
				}
			} else {
				switch align {
				case "r":
					lay.box.X -= slack
				case "ctr", "just":
					lay.box.X -= slack / 2
				}
				lay.box.W += slack
			}
		}
	}

	// Baseline calibration: move the text block up by the half-leading.
	if len(lay.paras) > 0 && !st.m.opts.NoBaselineShift {
		if dy := BaselineShift(&lay.paras[0]); dy != 0 {
			lay.insets[1] -= dy
			lay.insets[3] += dy
			if lay.insets[1] < 0 {
				if !decorated {
					lay.box.Y += lay.insets[1]
					lay.box.H -= lay.insets[1]
				}
				lay.insets[1] = 0
			}
			if lay.insets[3] < 0 {
				if !decorated {
					lay.box.H -= lay.insets[3]
				}
				lay.insets[3] = 0
			}
		}
	}
	return lay
}

// wrapExtra returns the width to add to a wrapped text area (negative:
// to take away), at most limit either way. PowerPoint and other viewers lay
// text out a little narrower or wider than Chrome, so the area is sized to
// the middle of the range in which every paragraph keeps Chrome's line
// breaks: wider than that and a line takes the next line's first word,
// narrower and a line overflows. Without measurements (a paragraph has no
// Room) or without a soft wrap to protect, the text gets limit, so a wider
// rendering still fits.
func wrapExtra(paras []scene.Para, limit float64) float64 {
	if limit <= 0 {
		return 0
	}
	lo, hi := math.Inf(-1), math.Inf(1)
	for i := range paras {
		r := paras[i].Room
		if r == nil {
			return limit
		}
		lo = math.Max(lo, -r.ShrinkPx)
		if r.GrowPx > 0 {
			hi = math.Min(hi, r.GrowPx)
		}
	}
	if math.IsInf(hi, 1) {
		return limit
	}
	return math.Max(-limit, math.Min(limit, (lo+hi)/2))
}

// preserveBody rewrites every wrapped paragraph with Chrome's line breaks.
// It reports false (leaving lay untouched) if any paragraph cannot be matched.
func (st *slideState) preserveBody(lay *bodyLayout) bool {
	out := make([]scene.Para, len(lay.paras))
	for i, p := range lay.paras {
		out[i] = p
		if len(p.Lines) <= 1 {
			continue
		}
		runs, ok := PreserveLines(p.Runs, p.Lines)
		if !ok {
			return false
		}
		out[i].Runs = runs
	}
	lay.paras = out
	return true
}

// PreserveLines inserts a soft break run at the end of every visual line.
// lines is the text of each line as Chrome laid it out. It reports false if
// the lines do not account for the run text.
func PreserveLines(runs []scene.Run, lines []string) ([]scene.Run, bool) {
	count := func(s string) int {
		n := 0
		for _, r := range s {
			if !unicode.IsSpace(r) {
				n++
			}
		}
		return n
	}
	// The lines must spell the same words as the runs. A line may end inside
	// a word only after a hyphen, where Chrome may break.
	var all, joined strings.Builder
	for _, r := range runs {
		if r.Break {
			all.WriteByte(' ')
		} else {
			all.WriteString(r.Text)
		}
	}
	for i, l := range lines {
		if i > 0 && !strings.HasSuffix(strings.TrimRightFunc(lines[i-1], unicode.IsSpace), "-") {
			joined.WriteByte(' ')
		}
		joined.WriteString(l)
	}
	if strings.Join(strings.Fields(all.String()), " ") != strings.Join(strings.Fields(joined.String()), " ") {
		return nil, false
	}
	targets := make([]int, 0, len(lines))
	for _, l := range lines {
		if n := count(l); n > 0 {
			targets = append(targets, n)
		}
	}
	if len(targets) == 0 {
		return runs, true
	}

	var out []scene.Run
	line, seen := 0, 0
	pending := false // the current line is complete; break before the next glyph
	for _, r := range runs {
		if r.Break {
			if !pending && seen != 0 {
				return nil, false // a hard break in the middle of a visual line
			}
			pending = false
			out = append(out, r)
			continue
		}
		var cur strings.Builder
		flush := func() {
			if cur.Len() > 0 {
				seg := r
				seg.Text = cur.String()
				out = append(out, seg)
				cur.Reset()
			}
		}
		for _, ch := range r.Text {
			if unicode.IsSpace(ch) {
				if !pending {
					cur.WriteRune(ch)
				}
				continue
			}
			if pending {
				if r.Field == scene.FieldSlideNumber && cur.Len() > 0 {
					return nil, false // keep the field intact and let the viewer wrap
				}
				flush()
				br := scene.Run{Break: true, SizePx: r.SizePx, Family: r.Family}
				out = append(out, br)
				pending = false
			}
			cur.WriteRune(ch)
			seen++
			if line < len(targets) && seen == targets[line] {
				line++
				seen = 0
				pending = line < len(targets)
			}
		}
		flush()
	}
	return out, true
}

func (st *slideState) textBody(b *ooxml.Builder, tag string, lay *bodyLayout, op float64) {
	e := func(v float64) string { return itoa(st.m.emu(math.Max(0, v))) }
	b.Open(tag)
	attrs := []string{"wrap", lay.wrap,
		"lIns", e(lay.insets[0]), "tIns", e(lay.insets[1]), "rIns", e(lay.insets[2]), "bIns", e(lay.insets[3]),
		"anchor", lay.anchor, "rtlCol", "0", "vertOverflow", "overflow", "horzOverflow", "overflow"}
	if st.explicit {
		// A template's title may be vertical, rotated or in columns.
		attrs = append(attrs, "rot", "0", "vert", "horz", "numCol", "1", "anchorCtr", "0", "upright", "0")
	}
	b.Open("a:bodyPr", attrs...)
	b.Raw("<a:noAutofit/>").Close("a:bodyPr").Raw("<a:lstStyle/>")
	if len(lay.paras) == 0 {
		b.Raw("<a:p/>")
	}
	for i := range lay.paras {
		st.para(b, &lay.paras[i], op)
	}
	b.Close(tag)
}

func (st *slideState) para(b *ooxml.Builder, p *scene.Para, op float64) {
	m := st.m
	b.Open("a:p")

	var attrs []string
	marL := math.Max(0, p.MarginLeftPx)
	if marL > 0 || p.IndentPx != 0 || st.explicit {
		attrs = append(attrs, "marL", itoa(m.emu(marL)))
		indent := math.Max(p.IndentPx, -marL)
		attrs = append(attrs, "indent", itoa(m.emu(indent)))
	}
	if p.Level > 0 {
		attrs = append(attrs, "lvl", strconv.Itoa(min(p.Level, 8)))
	}
	switch p.Align {
	case "ctr", "r", "just":
		attrs = append(attrs, "algn", p.Align)
	default:
		attrs = append(attrs, "algn", "l")
	}
	if p.RTL {
		attrs = append(attrs, "rtl", "1")
	} else if st.explicit {
		attrs = append(attrs, "rtl", "0")
	}
	if p.TabSizePx > 0 {
		attrs = append(attrs, "defTabSz", itoa(m.emu(p.TabSizePx)))
	}
	b.Open("a:pPr", attrs...)
	spc := func(tag string, px float64) {
		switch {
		case px > 0:
			v := min(m.centi(px), 158400)
			b.Open(tag).Empty("a:spcPts", "val", itoa(v)).Close(tag)
		case !st.explicit:
		case tag == "a:lnSpc":
			// Title styles often tighten the lines (90%).
			b.Raw(`<a:lnSpc><a:spcPct val="100000"/></a:lnSpc>`)
		default:
			b.Open(tag).Empty("a:spcPts", "val", "0").Close(tag)
		}
	}
	spc("a:lnSpc", p.LineHeightPx)
	spc("a:spcBef", p.SpaceBefore)
	spc("a:spcAft", p.SpaceAfter)
	if p.Bullet == nil && st.explicit {
		b.Raw("<a:buNone/>")
	}
	st.bullet(b, p.Bullet, op)
	b.Close("a:pPr")

	lastSize := 0.0
	for _, r := range p.Runs {
		if !r.Break && r.SizePx > 0 {
			lastSize = r.SizePx
			break
		}
	}
	lineBreak := func(size float64) {
		if size > 0 {
			b.Open("a:br").Empty("a:rPr", "sz", itoa(m.fontSize(size))).Close("a:br")
		} else {
			b.Raw("<a:br/>")
		}
	}
	for i := range p.Runs {
		r := &p.Runs[i]
		if r.Break {
			lineBreak(lastSize)
			continue
		}
		if r.Text == "" {
			continue
		}
		if r.SizePx > 0 {
			lastSize = r.SizePx
		}
		// A newline inside run text (pre-formatted text) is a line break.
		parts := strings.Split(strings.ReplaceAll(r.Text, "\r\n", "\n"), "\n")
		field := r.Field == scene.FieldSlideNumber && len(parts) == 1
		if r.Field != "" && !field {
			st.warn("W_FIELD", "", `only "slidenum" with a single line of text is supported, writing plain text`)
		}
		for j, part := range parts {
			if j > 0 {
				lineBreak(lastSize)
			}
			if part == "" {
				continue
			}
			st.runIndex++
			tag := "a:r"
			if field {
				tag = "a:fld"
				// Field IDs must be unique in the deck and stable across writes.
				id := fmt.Sprintf("{%08X-0000-8000-8000-%012X}", st.idx, st.runIndex)
				b.Open(tag, "id", id, "type", r.Field)
			} else {
				b.Open(tag)
			}
			st.runProps(b, r, part, op)
			b.Elem("a:t", part).Close(tag)
		}
	}
	b.Close("a:p")
}

func (st *slideState) bullet(b *ooxml.Builder, bu *scene.Bullet, op float64) {
	if bu == nil {
		return
	}
	if bu.Kind == scene.BulletNone {
		b.Raw("<a:buNone/>")
		return
	}
	if bu.Color != nil {
		b.Open("a:buClr")
		colour(b, *bu.Color, op)
		b.Close("a:buClr")
	}
	if bu.SizePct > 0 {
		b.Empty("a:buSzPct", "val", itoa(int64(math.Round(clamp(bu.SizePct, 25, 400)*1000))))
	}
	switch bu.Kind {
	case scene.BulletChar:
		if bu.Font != "" {
			b.Empty("a:buFont", "typeface", bu.Font)
		}
		glyph := bu.Glyph
		if glyph == "" {
			glyph = "•"
		}
		b.Empty("a:buChar", "char", glyph)
	case scene.BulletAuto:
		scheme := bu.Scheme
		if scheme == "" {
			scheme = "arabicPeriod"
		}
		if bu.StartAt > 1 {
			b.Empty("a:buAutoNum", "type", scheme, "startAt", strconv.Itoa(min(bu.StartAt, 32767)))
		} else {
			b.Empty("a:buAutoNum", "type", scheme)
		}
	}
}

// fontSize returns the DrawingML sz (hundredths of a point) for a px size.
func (m *Mapper) fontSize(px float64) int64 {
	return max(100, min(m.centi(px), 400000))
}

// typeface resolves a CSS family and weight to a PPTX typeface and bold flag,
// and records the usage.
func (st *slideState) typeface(r *scene.Run) (string, bool) {
	m := st.m
	weight := r.Weight
	bold := r.Bold
	if weight > 0 {
		bold = weight >= 600
	}
	name, weightMapped := lookupFont(m.fontMap, r.Family, weight)
	switch {
	case weightMapped:
		bold = false
	case r.Face != "" && !strings.EqualFold(r.Face, r.Family):
		// A face that is a family of its own (Arial Black, Segoe UI Light).
		name, _ = lookupFont(m.fontMap, r.Face, 0)
		bold = false
	case r.Face != "":
		// Chrome drew Family's regular or bold face, as PowerPoint will.
	case weight > 0 && weight != 400 && weight != 700:
		key := strings.ToLower(r.Family) + ":" + strconv.Itoa(weight)
		if !m.warned[key] {
			m.warned[key] = true
			st.warn("W_FONT_WEIGHT", "", "font \""+r.Family+"\" is used at weight "+strconv.Itoa(weight)+
				"; PowerPoint only has regular and bold, so it was mapped to "+map[bool]string{true: "bold", false: "regular"}[bold]+
				". Map the weight with FontMap (\""+r.Family+":"+strconv.Itoa(weight)+"\") to pick a specific face.")
		}
	}
	if name != "" {
		t := m.used[name]
		if t == nil {
			t = &Typeface{Name: name}
			m.used[name] = t
		}
		switch {
		case bold && r.Italic:
			t.BoldItalic = true
		case bold:
			t.Bold = true
		case r.Italic:
			t.Italic = true
		default:
			t.Regular = true
		}
	}
	return name, bold
}

const hlinkClrExt = `<a:extLst><a:ext uri="{A12FA001-AC4F-418D-AE19-62706E023703}">` +
	`<ahyp:hlinkClr xmlns:ahyp="http://schemas.microsoft.com/office/drawing/2018/hyperlinkcolor" val="tx"/>` +
	`</a:ext></a:extLst>`

func (st *slideState) runProps(b *ooxml.Builder, r *scene.Run, text string, op float64) {
	m := st.m
	name, bold := st.typeface(r)
	var attrs []string
	if r.SizePx > 0 {
		attrs = append(attrs, "sz", itoa(m.fontSize(r.SizePx)))
	}
	if bold {
		attrs = append(attrs, "b", "1")
	} else {
		attrs = append(attrs, "b", "0")
	}
	// In a title (st.explicit) the defaults are written too: title styles
	// set capitals, letter spacing, outlines and shadows.
	x := st.explicit
	if r.Italic {
		attrs = append(attrs, "i", "1")
	} else if x {
		attrs = append(attrs, "i", "0")
	}
	if r.Underline {
		attrs = append(attrs, "u", "sng")
	} else if x {
		attrs = append(attrs, "u", "none")
	}
	if r.Strike {
		attrs = append(attrs, "strike", "sngStrike")
	} else if x {
		attrs = append(attrs, "strike", "noStrike")
	}
	switch {
	case r.Caps == "all" || r.Caps == "small":
		attrs = append(attrs, "cap", r.Caps)
	case x:
		attrs = append(attrs, "cap", "none")
	}
	if r.LetterSpacingPx != 0 {
		attrs = append(attrs, "spc", itoa(max(-400000, min(m.centi(r.LetterSpacingPx), 400000))))
	} else if x {
		attrs = append(attrs, "spc", "0")
	}
	if r.Baseline != 0 {
		attrs = append(attrs, "baseline", strconv.Itoa(r.Baseline*1000))
	} else if x {
		attrs = append(attrs, "baseline", "0")
	}
	if x {
		attrs = append(attrs, "kern", itoa(m.opts.TitleKern))
	}
	attrs = append(attrs, "dirty", "0")
	b.Open("a:rPr", attrs...)
	if x {
		b.Raw("<a:ln><a:noFill/></a:ln>")
	}
	textFill(b, r, op)
	if r.Shadow != nil && r.Shadow.Color.A > 0 {
		b.Open("a:effectLst")
		st.outerShadow(b, r.Shadow, op)
		b.Close("a:effectLst")
	} else if x {
		b.Raw("<a:effectLst/>")
	}
	if r.Highlight != nil && r.Highlight.A > 0 {
		b.Open("a:highlight").Empty("a:srgbClr", "val", hex(*r.Highlight)).Close("a:highlight")
	}
	ea, cs := scripts(text)
	if name != "" {
		b.Empty("a:latin", "typeface", name)
	}
	// East Asian text uses the font Chrome fell back to. The Latin family
	// rarely has those glyphs, so without a measured name a:ea is left out
	// and PowerPoint picks one by language.
	if ea && r.EAFamily != "" {
		b.Empty("a:ea", "typeface", r.EAFamily)
	}
	if cs {
		if r.CSFamily != "" {
			b.Empty("a:cs", "typeface", r.CSFamily)
		} else if name != "" {
			b.Empty("a:cs", "typeface", name)
		}
	}
	if r.Link != "" {
		// The extension keeps the run's own colour instead of the theme's
		// hyperlink colour.
		b.Open("a:hlinkClick", "r:id", st.ctx.AddLink(r.Link)).Raw(hlinkClrExt).Close("a:hlinkClick")
	}
	b.Close("a:rPr")
}

// scripts reports whether s contains East Asian or complex-script characters.
func scripts(s string) (eastAsian, complex bool) {
	for _, r := range s {
		switch {
		case r < 0x0590:
		case r <= 0x08FF, // Hebrew, Arabic, Syriac, Thaana, ...
			r >= 0x0900 && r <= 0x0E7F, // Indic scripts, Thai
			r >= 0xFB1D && r <= 0xFDFF, // Hebrew and Arabic presentation forms
			r >= 0xFE70 && r <= 0xFEFF:
			complex = true
		case r >= 0x1100 && r <= 0x11FF, // Hangul Jamo
			r >= 0x2E80 && r <= 0x9FFF, // CJK radicals, kana, ideographs
			r >= 0xAC00 && r <= 0xD7AF, // Hangul syllables
			r >= 0xF900 && r <= 0xFAFF, // CJK compatibility ideographs
			r >= 0xFF00 && r <= 0xFFEF, // full-width forms
			r >= 0x20000 && r <= 0x3FFFF:
			eastAsian = true
		}
	}
	return
}
