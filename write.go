// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/gomcpgo/htmltopptx/internal/font"
	"github.com/gomcpgo/htmltopptx/internal/mapper"
	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// emuPerPx is the scale at which 1280x720 px is PowerPoint's 16:9 slide.
const emuPerPx = 9525

// defaultWrapSlack is the most width (a fraction) a wrapped text area gains
// or loses so that its lines break where Chrome broke them.
const defaultWrapSlack = 0.02

// Write runs only the PPTX half: it writes deck as a .pptx to w. It needs no
// Chrome. Warnings are delivered through opts.OnWarning.
func Write(deck *scene.Deck, w io.Writer, opts WriteOptions) error {
	warnings, _, err := writeDeck(deck, w, opts)
	if opts.OnWarning != nil {
		for _, wn := range warnings {
			opts.OnWarning(wn)
		}
	}
	return err
}

// writeDeck writes deck to w. It returns the mapping warnings and the
// typefaces for which a font was embedded.
func writeDeck(deck *scene.Deck, w io.Writer, opts WriteOptions) (warnings []Warning, embedded []string, err error) {
	if err := deck.Validate(); err != nil {
		return nil, nil, err
	}

	// Base package: a template, or the built-in one.
	var base *ooxml.Package
	if opts.Template != "" {
		data, err := os.ReadFile(opts.Template)
		if err != nil {
			return nil, nil, fmt.Errorf("htmltopptx: template: %w", err)
		}
		if base, err = ooxml.LoadTemplate(data); err != nil {
			return nil, nil, fmt.Errorf("htmltopptx: template %s: %w", opts.Template, err)
		}
	} else {
		cx, cy := opts.WidthEMU, opts.HeightEMU
		if cx <= 0 {
			cx = int64(math.Round(deck.Width * emuPerPx))
		}
		if cy <= 0 {
			cy = int64(math.Round(float64(cx) * deck.Height / deck.Width))
		}
		base = ooxml.NewBase(cx, cy, themeFont(deck, opts.FontMap))
	}
	pres, err := ooxml.NewDeck(base, opts.TemplateLayout)
	if err != nil {
		return nil, nil, fmt.Errorf("htmltopptx: %w", err)
	}

	// Scale: EMU per CSS px. If the aspect ratios differ, fit and centre.
	cx, cy := pres.SlideSize()
	kx, ky := float64(cx)/deck.Width, float64(cy)/deck.Height
	mopts := mapper.Options{
		K:               kx,
		PreserveLines:   opts.TextWrap == PreserveLines,
		NoGroup:         opts.NoGroup,
		NoBaselineShift: opts.NoBaselineShift,
		FontMap:         opts.FontMap,
		TitleKern:       pres.TextKern(),
	}
	switch {
	case opts.WrapSlack == 0:
		mopts.WrapSlack = defaultWrapSlack
	case opts.WrapSlack > 0:
		mopts.WrapSlack = opts.WrapSlack
	}
	if math.Abs(kx-ky)/math.Max(kx, ky) > 0.01 {
		mopts.K = math.Min(kx, ky)
		mopts.OffX = int64(math.Round((float64(cx) - deck.Width*mopts.K) / 2))
		mopts.OffY = int64(math.Round((float64(cy) - deck.Height*mopts.K) / 2))
		code, what := "W_SLIDE_ASPECT", "the requested physical slide size"
		if opts.Template != "" {
			code, what = "W_TEMPLATE_ASPECT", "the template's slide size"
		}
		warnings = append(warnings, Warning{Code: code, Message: fmt.Sprintf(
			"%s (%.2f:1) has a different aspect ratio than the HTML slides (%.2f:1); content was scaled to fit and centred",
			what, float64(cx)/float64(cy), deck.Width/deck.Height)})
	}

	m := mapper.New(mopts)
	for i := range deck.Slides {
		s := &deck.Slides[i]
		part := pres.AddSlide()
		part.SetXML(m.Slide(i+1, s, &slideContext{deck: deck, part: part}))
		part.SetNotes(s.Notes)
	}
	for _, mw := range m.Warnings() {
		warnings = append(warnings, Warning{Code: mw.Code, Slide: mw.Slide, Element: mw.Element, Message: mw.Message})
	}

	if opts.EmbedFonts {
		fw, names := embedFonts(pres, deck, m.Typefaces(), opts.FontFiles)
		warnings = append(warnings, fw...)
		embedded = names
	}

	// With a template its own document properties are kept unless the caller
	// sets some.
	if opts.Template == "" || opts.Title != "" || opts.Author != "" {
		title := opts.Title
		if title == "" {
			title = firstText(deck)
		}
		pres.SetCoreProps(title, opts.Author)
	}

	var buf bytes.Buffer
	if err := pres.WriteZip(&buf); err != nil {
		return warnings, nil, fmt.Errorf("htmltopptx: %w", err)
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return warnings, nil, err
	}
	return warnings, embedded, nil
}

// slideContext connects the mapper to one slide part.
type slideContext struct {
	deck *scene.Deck
	part *ooxml.Slide
}

func (c *slideContext) AddMedia(key string) (string, bool) {
	md, ok := c.deck.Media[key]
	if !ok || md == nil || len(md.Data) == 0 {
		return "", false
	}
	rid, err := c.part.AddMedia(md.Type, md.Data)
	return rid, err == nil
}

func (c *slideContext) AddLink(url string) string { return c.part.AddLink(url) }

// walkRuns calls fn for every text run of the deck, in order, until fn
// returns false.
func walkRuns(deck *scene.Deck, fn func(*scene.Run) bool) {
	var body func(*scene.TextBody) bool
	body = func(t *scene.TextBody) bool {
		if t == nil {
			return true
		}
		for i := range t.Paras {
			for j := range t.Paras[i].Runs {
				if r := &t.Paras[i].Runs[j]; !r.Break && !fn(r) {
					return false
				}
			}
		}
		return true
	}
	var node func(*scene.Node) bool
	node = func(n *scene.Node) bool {
		if !body(n.Text) {
			return false
		}
		if n.Table != nil {
			for _, row := range n.Table.Rows {
				for i := range row.Cells {
					if !body(row.Cells[i].Text) {
						return false
					}
				}
			}
		}
		for i := range n.Children {
			if !node(&n.Children[i]) {
				return false
			}
		}
		return true
	}
	for i := range deck.Slides {
		for j := range deck.Slides[i].Nodes {
			if !node(&deck.Slides[i].Nodes[j]) {
				return
			}
		}
	}
}

// firstText returns the first non-empty text of the first slide.
func firstText(deck *scene.Deck) string {
	if len(deck.Slides) == 0 {
		return ""
	}
	first := &scene.Deck{Width: deck.Width, Height: deck.Height, Slides: deck.Slides[:1]}
	var paras []string
	var find func(n *scene.Node) string
	text := func(t *scene.TextBody) string {
		if t == nil {
			return ""
		}
		for _, p := range t.Paras {
			var sb strings.Builder
			for _, r := range p.Runs {
				if r.Break {
					sb.WriteByte(' ')
				} else {
					sb.WriteString(r.Text)
				}
			}
			if s := strings.Join(strings.Fields(sb.String()), " "); s != "" {
				return s
			}
		}
		return ""
	}
	find = func(n *scene.Node) string {
		if s := text(n.Text); s != "" {
			return s
		}
		for i := range n.Children {
			if s := find(&n.Children[i]); s != "" {
				return s
			}
		}
		return ""
	}
	for i := range first.Slides[0].Nodes {
		if s := find(&first.Slides[0].Nodes[i]); s != "" {
			paras = append(paras, s)
			break
		}
	}
	if len(paras) == 0 {
		return ""
	}
	if r := []rune(paras[0]); len(r) > 200 {
		return string(r[:200])
	}
	return paras[0]
}

// themeFont picks the theme's Latin typeface: the first font the deck uses.
func themeFont(deck *scene.Deck, fontMap map[string]string) string {
	name := ""
	walkRuns(deck, func(r *scene.Run) bool {
		if r.Family == "" {
			return true
		}
		name, _ = mapper.LookupFont(fontMap, r.Family, 0)
		return name == ""
	})
	return name
}

// defaultInstance matches the end of a family name that comes from the
// default instance of a variable font. Font services cut static files out of
// variable fonts and keep that name: the regular and bold files of
// Montserrat are named "Montserrat Thin", those of DM Sans "DM Sans 9pt".
var defaultInstance = regexp.MustCompile(`(?i)( (thin|extralight|light|\d+pt))+$`)

// embedFonts embeds a font file for every used typeface that has one.
// Explicit files win over fonts captured from the page.
func embedFonts(pres *ooxml.Deck, deck *scene.Deck, used []mapper.Typeface, files []string) (warnings []Warning, embedded []string) {
	warn := func(format string, a ...any) {
		warnings = append(warnings, Warning{Code: "W_FONT_EMBED", Message: fmt.Sprintf(format, a...)})
	}
	want := map[string]string{} // lower-case typeface -> typeface
	for _, t := range used {
		want[strings.ToLower(t.Name)] = t.Name
	}
	type filled struct {
		data     []byte
		explicit bool
	}
	slots := map[string]filled{} // typeface + "|" + slot
	variable := map[string]int{} // typeface -> default weight of an embedded variable font

	type candidate struct {
		source   string
		data     []byte
		explicit bool
	}
	var cands []candidate
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			warn("cannot read font file %s: %v", path, err)
			continue
		}
		cands = append(cands, candidate{path, data, true})
	}
	for _, f := range deck.Fonts {
		cands = append(cands, candidate{f.Source, f.Data, false})
	}

	done := map[string]bool{}
	for _, c := range cands {
		f, err := font.Parse(c.data)
		if err != nil {
			if c.explicit {
				warn("cannot use font file %s: %v", c.source, err)
			}
			continue
		}
		name, ok := want[strings.ToLower(f.Family)]
		if !ok && f.TypoFamily != "" {
			name, ok = want[strings.ToLower(f.TypoFamily)]
		}
		if !ok && !f.Variable && (f.Weight == 400 || f.Weight == 700) {
			name, ok = want[strings.ToLower(defaultInstance.ReplaceAllString(f.Family, ""))]
		}
		if !ok {
			if c.explicit {
				warn("font file %s (family %q) does not match any font used by the deck", c.source, f.Family)
			}
			continue
		}
		if f.CFF {
			warn("font %q (%s) has PostScript (CFF) outlines, which PowerPoint cannot embed; supply a TrueType file", f.Family, c.source)
			continue
		}
		if f.Restricted() {
			warn("font %q (%s) does not permit embedding (OS/2 fsType 0x%04X)", f.Family, c.source, f.FsType)
			continue
		}
		slot := ooxml.SlotRegular
		switch {
		case f.Bold && f.Italic:
			slot = ooxml.SlotBoldItalic
		case f.Bold:
			slot = ooxml.SlotBold
		case f.Italic:
			slot = ooxml.SlotItalic
		}
		key := name + "|" + slot
		if pres.AddFont(name, slot, f.EOT()) {
			done[name] = true
			slots[key] = filled{c.data, c.explicit}
			if f.Variable {
				variable[name] = f.Weight
			}
		} else if prev := slots[key]; !c.explicit && !prev.explicit && !bytes.Equal(prev.data, c.data) {
			// Font services split a family into unicode-range subsets
			// that share its names; only one file fits a slot.
			warn("font %q: %s holds more of the %s face but was not embedded, so its characters fall back to another font", name, c.source, slot)
		}
	}
	for _, t := range used {
		w, ok := variable[t.Name]
		if !ok {
			continue
		}
		has := func(s string) bool { _, ok := slots[t.Name+"|"+s]; return ok }
		bold := has(ooxml.SlotBold) || has(ooxml.SlotBoldItalic)
		regular := has(ooxml.SlotRegular) || has(ooxml.SlotItalic)
		if (t.Bold || t.BoldItalic) && !bold || (t.Regular || t.Italic) && !regular {
			warn("font %q is a variable font: PowerPoint draws only its default instance (weight %d), at every weight", t.Name, w)
		}
	}
	for name := range done {
		embedded = append(embedded, name)
	}
	sort.Strings(embedded)
	for _, t := range used {
		if !done[t.Name] {
			warn("no embeddable font file for %q", t.Name)
		}
	}
	return warnings, embedded
}
