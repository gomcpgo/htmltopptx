// SPDX-License-Identifier: Apache-2.0

package ooxml

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// LoadTemplate reads a .pptx or .potx to use as the base package.
func LoadTemplate(data []byte) (*Package, error) {
	return ReadPackage(data)
}

// Deck injects slides into a base package (built-in or template). Both kinds
// of base go through exactly the same path.
type Deck struct {
	pkg        *Package
	presPath   string
	presDir    string
	presXML    string // cleaned presentation.xml without sldIdLst
	layoutPath string
	cx, cy     int64

	slides      []*Slide
	media       map[[sha256.Size]byte]string
	mediaN      int
	notesMaster string
	newNotesRID string // set when we created the notes master
	notesN      int
	fonts       []*embFont
	fontN       int
}

type embFont struct {
	typeface string
	slots    map[string]string // slot -> rId
}

// Slide is one slide being added to a Deck.
type Slide struct {
	deck  *Deck
	name  string
	rid   string // in presentation.xml.rels
	media map[string]string
	links map[string]string
}

var (
	reSldIDLst     = regexp.MustCompile(`(?s)<p:sldIdLst\s*/>|<p:sldIdLst\b[^>]*>.*?</p:sldIdLst>`)
	reCustShowLst  = regexp.MustCompile(`(?s)<p:custShowLst\s*/>|<p:custShowLst\b[^>]*>.*?</p:custShowLst>`)
	reSectionExt   = regexp.MustCompile(`(?s)<p:ext\s+uri="\{521415D9-36F7-43E2-AB2F-B90AF26B5E84\}"\s*>.*?</p:ext>`)
	reEmptyExtLst  = regexp.MustCompile(`<p:extLst\s*>\s*</p:extLst>`)
	reSldSz        = regexp.MustCompile(`<p:sldSz\b[^>]*>`)
	reNotesSz      = regexp.MustCompile(`<p:notesSz\b[^>]*/>`)
	reAttrCx       = regexp.MustCompile(`\bcx="(\d+)"`)
	reAttrCy       = regexp.MustCompile(`\bcy="(\d+)"`)
	reLayoutType   = regexp.MustCompile(`<p:sldLayout\b[^>]*\btype="([^"]*)"`)
	reCSldName     = regexp.MustCompile(`<p:cSld\b[^>]*\bname="([^"]*)"`)
	rePresRoot     = regexp.MustCompile(`<p:presentation\b[^>]*>`)
	reEmbedTTAttr  = regexp.MustCompile(`\sembedTrueTypeFonts\s*=\s*("[^"]*"|'[^']*')`)
	reDefTextStyle = regexp.MustCompile(`(?s)<p:defaultTextStyle\b.*?</p:defaultTextStyle>`)
	reLvl1pPr      = regexp.MustCompile(`(?s)<a:lvl1pPr\b[^>]*>.*?</a:lvl1pPr>`)
	reDefPPr       = regexp.MustCompile(`(?s)<a:defPPr\b[^>]*>.*?</a:defPPr>`)
	reDefRPrKern   = regexp.MustCompile(`<a:defRPr\b[^>]*\bkern="(\d+)"`)
)

// NewDeck prepares base for slide injection. Existing slides are dropped.
// layoutName selects the slide layout by name; "" picks the blank layout.
func NewDeck(base *Package, layoutName string) (*Deck, error) {
	d := &Deck{pkg: base, media: map[[sha256.Size]byte]string{}}
	doc := base.RelsOfType("", RelOfficeDocument)
	if len(doc) == 0 {
		return nil, errors.New("ooxml: package has no main document relationship")
	}
	d.presPath = ResolveTarget("", doc[0].Target)
	d.presDir = path.Dir(d.presPath)
	raw, ok := base.Parts[d.presPath]
	if !ok {
		return nil, fmt.Errorf("ooxml: missing %s", d.presPath)
	}
	// A .potx has the template content type; the output is a presentation.
	base.Overrides[d.presPath] = CTPresentation

	// Drop the existing slides and everything only they refer to.
	var kept []Rel
	for _, r := range base.Rels[d.presPath] {
		if r.Type != RelSlide {
			kept = append(kept, r)
		}
	}
	base.Rels[d.presPath] = kept
	base.GC()

	x := string(raw)
	x = reSldIDLst.ReplaceAllString(x, "")
	x = reCustShowLst.ReplaceAllString(x, "")
	x = reSectionExt.ReplaceAllString(x, "")
	x = reEmptyExtLst.ReplaceAllString(x, "")
	sz := reSldSz.FindString(x)
	if sz == "" {
		return nil, errors.New("ooxml: presentation.xml has no <p:sldSz> (unsupported namespace prefix?)")
	}
	mx, my := reAttrCx.FindStringSubmatch(sz), reAttrCy.FindStringSubmatch(sz)
	if mx == nil || my == nil {
		return nil, errors.New("ooxml: <p:sldSz> has no size")
	}
	d.cx, _ = strconv.ParseInt(mx[1], 10, 64)
	d.cy, _ = strconv.ParseInt(my[1], 10, 64)
	if d.cx <= 0 || d.cy <= 0 {
		return nil, errors.New("ooxml: invalid slide size")
	}
	d.presXML = x

	if nm := base.RelsOfType(d.presPath, RelNotesMaster); len(nm) > 0 {
		d.notesMaster = ResolveTarget(d.presPath, nm[0].Target)
	}
	if err := d.chooseLayout(layoutName); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Deck) chooseLayout(want string) error {
	type layout struct{ path, typ, name string }
	var all []layout
	for _, m := range d.pkg.RelsOfType(d.presPath, RelSlideMaster) {
		mp := ResolveTarget(d.presPath, m.Target)
		for _, l := range d.pkg.RelsOfType(mp, RelSlideLayout) {
			lp := ResolveTarget(mp, l.Target)
			body, ok := d.pkg.Parts[lp]
			if !ok {
				continue
			}
			lay := layout{path: lp}
			if m := reLayoutType.FindSubmatch(body); m != nil {
				lay.typ = string(m[1])
			}
			if m := reCSldName.FindSubmatch(body); m != nil {
				lay.name = html.UnescapeString(string(m[1]))
			}
			all = append(all, lay)
		}
	}
	if len(all) == 0 {
		return errors.New("ooxml: package has no slide layout")
	}
	if want != "" {
		var names []string
		for _, l := range all {
			if strings.EqualFold(l.name, want) {
				d.layoutPath = l.path
				return nil
			}
			names = append(names, strconv.Quote(l.name))
		}
		return fmt.Errorf("ooxml: no slide layout named %q (available: %s)", want, strings.Join(names, ", "))
	}
	for _, l := range all {
		if l.typ == "blank" {
			d.layoutPath = l.path
			return nil
		}
	}
	for _, l := range all {
		if strings.EqualFold(l.name, "Blank") {
			d.layoutPath = l.path
			return nil
		}
	}
	d.layoutPath = all[0].path
	return nil
}

// TextKern returns the smallest font size, in hundredths of a point, that
// plain text boxes are kerned at: the kern of the first level of the
// presentation's default text style (0 = not kerned). A title placeholder
// takes its kerning from the title style instead, so the mapper writes this
// value on title runs to make them kern like the rest of the slide.
func (d *Deck) TextKern() int64 {
	style := reDefTextStyle.FindString(d.presXML)
	for _, re := range []*regexp.Regexp{reLvl1pPr, reDefPPr} {
		if m := reDefRPrKern.FindStringSubmatch(re.FindString(style)); m != nil {
			v, _ := strconv.ParseInt(m[1], 10, 64)
			return v
		}
	}
	return 0
}

// SlideSize returns the slide size in EMU.
func (d *Deck) SlideSize() (cx, cy int64) { return d.cx, d.cy }

// Package returns the underlying package.
func (d *Deck) Package() *Package { return d.pkg }

// SetCoreProps replaces docProps/core.xml.
func (d *Deck) SetCoreProps(title, author string) {
	const name = "docProps/core.xml"
	if rels := d.pkg.RelsOfType("", RelCoreProps); len(rels) > 0 {
		d.pkg.AddPart(ResolveTarget("", rels[0].Target), CTCoreProps, coreXML(title, author))
		return
	}
	d.pkg.AddPart(name, CTCoreProps, coreXML(title, author))
	d.pkg.AddRel("", RelCoreProps, name, false)
}

func (d *Deck) freePart(dir, prefix, ext string, n *int) string {
	for {
		*n++
		name := path.Join(d.presDir, dir, prefix+strconv.Itoa(*n)+"."+ext)
		if _, taken := d.pkg.Parts[name]; !taken {
			return name
		}
	}
}

var mediaTypes = map[string]string{
	"png":  "image/png",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"svg":  "image/svg+xml",
}

// addMedia stores data once (deduplicated by SHA-256) and returns its part name.
func (d *Deck) addMedia(typ string, data []byte) (string, error) {
	ct, ok := mediaTypes[typ]
	if !ok {
		return "", fmt.Errorf("ooxml: unsupported media type %q", typ)
	}
	sum := sha256.Sum256(data)
	if name, ok := d.media[sum]; ok {
		return name, nil
	}
	name := d.freePart("media", "image", typ, &d.mediaN)
	d.pkg.Parts[name] = data
	if d.pkg.Defaults[typ] != ct {
		if _, has := d.pkg.Defaults[typ]; has {
			d.pkg.Overrides[name] = ct
		} else {
			d.pkg.Defaults[typ] = ct
		}
	}
	d.media[sum] = name
	return name, nil
}

// AddSlide appends a slide. Its XML must be set with SetXML.
func (d *Deck) AddSlide() *Slide {
	n := len(d.slides) + 1
	s := &Slide{
		deck:  d,
		name:  path.Join(d.presDir, "slides", "slide"+strconv.Itoa(n)+".xml"),
		media: map[string]string{},
		links: map[string]string{},
	}
	d.pkg.AddPart(s.name, CTSlide, nil)
	d.pkg.AddPartRel(s.name, RelSlideLayout, d.layoutPath)
	s.rid = d.pkg.AddPartRel(d.presPath, RelSlide, s.name)
	d.slides = append(d.slides, s)
	return s
}

// SetXML sets the slide part content.
func (s *Slide) SetXML(xml []byte) { s.deck.pkg.Parts[s.name] = xml }

// AddMedia embeds a binary ("png", "jpeg", "gif" or "svg") and returns the
// relationship ID that refers to it from this slide.
func (s *Slide) AddMedia(typ string, data []byte) (string, error) {
	name, err := s.deck.addMedia(typ, data)
	if err != nil {
		return "", err
	}
	if id, ok := s.media[name]; ok {
		return id, nil
	}
	id := s.deck.pkg.AddPartRel(s.name, RelImage, name)
	s.media[name] = id
	return id, nil
}

// AddLink adds an external hyperlink and returns its relationship ID.
func (s *Slide) AddLink(url string) string {
	if id, ok := s.links[url]; ok {
		return id
	}
	id := s.deck.pkg.AddRel(s.name, RelHyperlink, url, true)
	s.links[url] = id
	return id
}

// SetNotes attaches speaker notes. Paragraphs are separated by newlines.
func (s *Slide) SetNotes(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	d := s.deck
	d.ensureNotesMaster()
	name := d.freePart("notesSlides", "notesSlide", "xml", &d.notesN)
	d.pkg.AddPart(name, CTNotesSlide, notesSlideXML(text))
	d.pkg.AddPartRel(name, RelNotesMaster, d.notesMaster)
	d.pkg.AddPartRel(name, RelSlide, s.name)
	d.pkg.AddPartRel(s.name, RelNotesSlide, name)
}

func (d *Deck) ensureNotesMaster() {
	if d.notesMaster != "" {
		return
	}
	n := 0
	nm := d.freePart("notesMasters", "notesMaster", "xml", &n)
	// The notes master gets its own copy of the presentation theme.
	themeData := []byte(themeXML("Arial"))
	if th := d.pkg.RelsOfType(d.presPath, RelTheme); len(th) > 0 {
		if b, ok := d.pkg.Parts[ResolveTarget(d.presPath, th[0].Target)]; ok {
			themeData = b
		}
	}
	tn := 0
	theme := d.freePart("theme", "theme", "xml", &tn)
	d.pkg.AddPart(theme, CTTheme, themeData)
	d.pkg.AddPart(nm, CTNotesMaster, []byte(notesMasterXML()))
	d.pkg.AddPartRel(nm, RelTheme, theme)
	d.newNotesRID = d.pkg.AddPartRel(d.presPath, RelNotesMaster, nm)
	d.notesMaster = nm
}

// Font slots of an embedded font.
const (
	SlotRegular    = "regular"
	SlotBold       = "bold"
	SlotItalic     = "italic"
	SlotBoldItalic = "boldItalic"
)

var slotOrder = []string{SlotRegular, SlotBold, SlotItalic, SlotBoldItalic}

// AddFont embeds font data (an EOT-wrapped font, as PowerPoint's .fntdata)
// for one style of a typeface. It reports false if that slot is already taken.
func (d *Deck) AddFont(typeface, slot string, data []byte) bool {
	var f *embFont
	for _, e := range d.fonts {
		if strings.EqualFold(e.typeface, typeface) {
			f = e
		}
	}
	if f == nil {
		f = &embFont{typeface: typeface, slots: map[string]string{}}
		d.fonts = append(d.fonts, f)
	}
	if _, taken := f.slots[slot]; taken {
		return false
	}
	name := d.freePart("fonts", "font", "fntdata", &d.fontN)
	d.pkg.Parts[name] = data
	d.pkg.Defaults["fntdata"] = CTFontData
	f.slots[slot] = d.pkg.AddPartRel(d.presPath, RelFont, name)
	return true
}

// WriteZip finalizes presentation.xml and writes the package.
func (d *Deck) WriteZip(w io.Writer) error {
	x := d.presXML

	if d.newNotesRID != "" {
		const end = "</p:sldMasterIdLst>"
		i := strings.Index(x, end)
		if i < 0 {
			return errors.New("ooxml: presentation.xml has no <p:sldMasterIdLst>")
		}
		i += len(end)
		x = x[:i] + `<p:notesMasterIdLst><p:notesMasterId r:id="` + d.newNotesRID + `"/></p:notesMasterIdLst>` + x[i:]
	}

	if len(d.slides) > 0 {
		var b Builder
		b.Open("p:sldIdLst")
		for i, s := range d.slides {
			b.Empty("p:sldId", "id", strconv.Itoa(256+i), "r:id", s.rid)
		}
		b.Close("p:sldIdLst")
		loc := reSldSz.FindStringIndex(x)
		x = x[:loc[0]] + b.String() + x[loc[0]:]
	}

	if len(d.fonts) > 0 {
		var b Builder
		for _, f := range d.fonts {
			b.Open("p:embeddedFont").Empty("p:font", "typeface", f.typeface)
			for _, slot := range slotOrder {
				if rid, ok := f.slots[slot]; ok {
					b.Empty("p:"+slot, "r:id", rid)
				}
			}
			b.Close("p:embeddedFont")
		}
		const end = "</p:embeddedFontLst>"
		if i := strings.Index(x, end); i >= 0 {
			x = x[:i] + b.String() + x[i:]
		} else {
			loc := reNotesSz.FindStringIndex(x)
			if loc == nil {
				loc = reSldSz.FindStringIndex(x)
				if !strings.HasSuffix(x[loc[0]:loc[1]], "/>") {
					return errors.New("ooxml: cannot place <p:embeddedFontLst> in presentation.xml")
				}
			}
			x = x[:loc[1]] + "<p:embeddedFontLst>" + b.String() + end + x[loc[1]:]
		}
		// PowerPoint ignores <p:embeddedFontLst> unless the presentation
		// says it embeds TrueType fonts.
		loc := rePresRoot.FindStringIndex(x)
		if loc == nil {
			return errors.New("ooxml: presentation.xml has no <p:presentation> element")
		}
		root := x[loc[0]:loc[1]]
		if reEmbedTTAttr.MatchString(root) {
			root = reEmbedTTAttr.ReplaceAllLiteralString(root, ` embedTrueTypeFonts="1"`)
		} else {
			root = strings.TrimSuffix(root, ">") + ` embedTrueTypeFonts="1">`
		}
		x = x[:loc[0]] + root + x[loc[1]:]
	}

	d.pkg.Parts[d.presPath] = []byte(x)
	return d.pkg.WriteZip(w)
}
