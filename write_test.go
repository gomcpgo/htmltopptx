// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/font/fonttest"
	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

func testPNG(c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < 64; i++ {
		img.Set(i%8, i/8, c)
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// richDeck covers every node kind and most mapping features.
func richDeck() *scene.Deck {
	black := scene.RGBA{R: 0x11, G: 0x18, B: 0x27, A: 1}
	white := scene.RGBA{R: 255, G: 255, B: 255, A: 1}
	blue := scene.RGBA{R: 0x25, G: 0x63, B: 0xEB, A: 1}
	grey := scene.RGBA{R: 0xE5, G: 0xE7, B: 0xEB, A: 1}
	solid := func(c scene.RGBA) *scene.Fill { return &scene.Fill{Kind: scene.FillSolid, Color: c} }
	run := func(s string, px float64, w int, c scene.RGBA) scene.Run {
		return scene.Run{Text: s, Family: "Test Sans", SizePx: px, Weight: w, Bold: w >= 600, Color: c}
	}
	line := func(px float64, runs ...scene.Run) scene.Para {
		return scene.Para{LineHeightPx: px * 1.4, AscentPx: px * 0.93, DescentPx: px * 0.24, Runs: runs}
	}
	cell := func(s string, fill *scene.Fill, c scene.RGBA, w int) scene.Cell {
		side := &scene.BorderSide{Width: 1, Color: grey}
		return scene.Cell{Fill: fill, Borders: [4]*scene.BorderSide{side, side, side, side},
			Text: &scene.TextBody{Insets: [4]float64{12, 8, 12, 8}, Anchor: "ctr", Paras: []scene.Para{line(16, run(s, 16, w, c))}}}
	}
	disc := &scene.Bullet{Kind: scene.BulletChar, Glyph: "•"}
	item := func(s string) scene.Para {
		p := line(20, run(s, 20, 400, black))
		p.MarginLeftPx, p.IndentPx, p.Bullet, p.SpaceBefore = 28, -28, disc, 6
		return p
	}
	num := line(20, run("Numbered and nested", 20, 400, black))
	num.MarginLeftPx, num.IndentPx, num.Level = 56, -28, 1
	num.Bullet = &scene.Bullet{Kind: scene.BulletAuto, Scheme: "arabicPeriod"}

	wrapped := line(18, run("This paragraph is long enough that Chrome wrapped it onto ", 18, 400, black),
		scene.Run{Text: "two lines", Family: "Test Sans", SizePx: 18, Weight: 400, Italic: true, Underline: true, Color: blue, Link: "https://example.com/"},
		run(" of text.", 18, 400, black))
	wrapped.Lines = []string{"This paragraph is long enough that Chrome", "wrapped it onto two lines of text."}

	return &scene.Deck{
		Width: 1280, Height: 720,
		Media: map[string]*scene.Media{
			"png": {Type: "png", Data: testPNG(color.RGBA{0x25, 0x63, 0xEB, 0xFF})},
			"alt": {Type: "png", Data: testPNG(color.RGBA{0xF5, 0x9E, 0x0B, 0xFF})},
			"svg": {Type: "svg", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><circle cx="4" cy="4" r="4" fill="#f59e0b"/></svg>`)},
		},
		Slides: []scene.Slide{
			{
				Background: &scene.Fill{Kind: scene.FillLinear, Angle: 135, Stops: []scene.Stop{{Pos: 0, Color: white}, {Pos: 1, Color: grey}}},
				Notes:      "Welcome everyone.\nMention the roadmap.",
				Source:     "deck.html",
				Nodes: []scene.Node{
					{ID: "s1-title", Name: "title", Kind: scene.KindText, Box: scene.Rect{X: 80, Y: 60, W: 900, H: 67}, Opacity: 1,
						Text: &scene.TextBody{SingleLine: true, Wrap: true, Paras: []scene.Para{line(48, run("Quarterly review", 48, 700, black))}}},
					{ID: "s1-body", Name: "lead", Kind: scene.KindText, Box: scene.Rect{X: 80, Y: 150, W: 420, H: 51}, Opacity: 1,
						Text: &scene.TextBody{Wrap: true, Paras: []scene.Para{wrapped}}},
					{ID: "s1-card", Name: "card", Kind: scene.KindGroup, Opacity: 1, Children: []scene.Node{
						{ID: "s1-card-bg", Name: "card", Kind: scene.KindShape, Box: scene.Rect{X: 80, Y: 240, W: 420, H: 300}, Opacity: 1,
							Fill: solid(white), Border: &scene.Border{Width: 1, Color: grey}, Radius: [4]float64{16, 16, 16, 16},
							Shadow: &scene.Shadow{OffsetY: 10, Blur: 24, Color: scene.RGBA{A: 0.15}}},
						{ID: "s1-card-list", Name: "list", Kind: scene.KindText, Box: scene.Rect{X: 104, Y: 264, W: 372, H: 160}, Opacity: 1,
							Text: &scene.TextBody{Wrap: true, Paras: []scene.Para{item("Revenue up 12%"), item("Churn down"), num}}},
						{ID: "s1-card-btn", Name: "button", Kind: scene.KindShape, Box: scene.Rect{X: 104, Y: 470, W: 140, H: 44}, Opacity: 1,
							Fill: solid(blue), Radius: [4]float64{22, 22, 22, 22}, Link: "https://example.com/report",
							Text: &scene.TextBody{Insets: [4]float64{20, 10, 20, 10}, Anchor: "ctr", SingleLine: true, Wrap: true,
								Paras: []scene.Para{{Align: "ctr", Runs: []scene.Run{run("Read more", 16, 700, white)}}}}},
					}},
					{ID: "s1-accent", Name: "quote", Kind: scene.KindShape, Box: scene.Rect{X: 560, Y: 150, W: 300, H: 60}, Opacity: 1, Fill: solid(grey),
						Border: &scene.Border{Sides: &[4]scene.BorderSide{{}, {}, {}, {Width: 6, Color: blue}}}},
					{ID: "s1-dot", Name: "dot", Kind: scene.KindShape, Box: scene.Rect{X: 900, Y: 150, W: 60, H: 60}, Opacity: 0.6, Fill: solid(blue), Shape: "ellipse"},
					{ID: "s1-tab", Name: "tab", Kind: scene.KindShape, Box: scene.Rect{X: 1000, Y: 150, W: 120, H: 60}, Opacity: 1, Rotate: 8,
						Fill: solid(blue), Radius: [4]float64{20, 8, 0, 0}},
					{ID: "s1-img", Name: "photo", Kind: scene.KindImage, Box: scene.Rect{X: 560, Y: 240, W: 200, H: 200}, Opacity: 1,
						Radius: [4]float64{12, 12, 12, 12}, Image: &scene.Image{Media: "png", Alt: "A blue square", Crop: [4]float64{0.1, 0, 0.1, 0}}},
					{ID: "s1-svg", Name: "icon", Kind: scene.KindSVG, Box: scene.Rect{X: 780, Y: 240, W: 200, H: 200}, Opacity: 1,
						Image: &scene.Image{Media: "svg", Fallback: "alt"}},
					{ID: "s1-raster", Name: "chart", Kind: scene.KindRaster, Box: scene.Rect{X: 1000, Y: 240, W: 200, H: 200}, Opacity: 1,
						RasterReason: "canvas", Image: &scene.Image{Media: "alt"}},
					{ID: "s1-hero", Name: "hero", Kind: scene.KindShape, Box: scene.Rect{X: 560, Y: 470, W: 200, H: 80}, Opacity: 1,
						Fill: &scene.Fill{Kind: scene.FillImage, Image: &scene.Image{Media: "png"}}},
				},
			},
			{
				Background: solid(white),
				Nodes: []scene.Node{
					{ID: "s2-table", Name: "table", Kind: scene.KindTable, Box: scene.Rect{X: 80, Y: 80, W: 600, H: 120}, Opacity: 1, Table: &scene.Table{
						Cols: []float64{200, 200, 200},
						Rows: []scene.TableRow{
							{H: 40, Cells: []scene.Cell{cell("Region", solid(blue), white, 700), cell("Q1", solid(blue), white, 700), cell("Q2", solid(blue), white, 700)}},
							{H: 40, Cells: []scene.Cell{cell("EMEA", nil, black, 400), cell("12", nil, black, 400), cell("15", nil, black, 400)}},
							{H: 40, Cells: []scene.Cell{func() scene.Cell { c := cell("Total: 27", solid(grey), black, 700); c.ColSpan = 3; return c }(), {HMerge: true}, {HMerge: true}}},
						},
					}},
				},
			},
			{Notes: "An empty slide with notes."},
		},
	}
}

func writeBytes(t *testing.T, deck *scene.Deck, opts WriteOptions) ([]byte, []Warning) {
	t.Helper()
	var buf bytes.Buffer
	var warnings []Warning
	opts.OnWarning = func(w Warning) { warnings = append(warnings, w) }
	if err := Write(deck, &buf, opts); err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(buf.Bytes()); err != nil {
		t.Fatalf("invalid package:\n%v", err)
	}
	return buf.Bytes(), warnings
}

func parts(t *testing.T, data []byte) *ooxml.Package {
	t.Helper()
	p, err := ooxml.ReadPackage(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWriteRichDeck(t *testing.T) {
	out, warnings := writeBytes(t, richDeck(), WriteOptions{Author: "Tester"})
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
	p := parts(t, out)
	for _, name := range []string{
		"ppt/presentation.xml", "ppt/slides/slide1.xml", "ppt/slides/slide2.xml", "ppt/slides/slide3.xml",
		"ppt/notesSlides/notesSlide1.xml", "ppt/notesSlides/notesSlide2.xml", "ppt/notesMasters/notesMaster1.xml",
		"ppt/media/image1.png", "ppt/media/image2.png", "ppt/media/image3.svg",
		"ppt/theme/theme1.xml", "ppt/slideMasters/slideMaster1.xml", "ppt/slideLayouts/slideLayout1.xml",
		"docProps/core.xml", "docProps/app.xml",
	} {
		if _, ok := p.Parts[name]; !ok {
			t.Errorf("missing part %s", name)
		}
	}
	if _, ok := p.Parts["ppt/media/image4.png"]; ok {
		t.Error("media was not deduplicated")
	}
	s1 := string(p.Parts["ppt/slides/slide1.xml"])
	for _, want := range []string{"<p:bg>", "<p:grpSp>", "<p:pic>", "asvg:svgBlip", `descr="Rasterized: canvas"`, `prst="ellipse"`,
		"<a:custGeom>", `rot="480000"`, "<a:buChar", "<a:buAutoNum", "<a:hlinkClick", `descr="A blue square"`, `wrap="square"`, `wrap="none"`} {
		if !strings.Contains(s1, want) {
			t.Errorf("slide1 lacks %s", want)
		}
	}
	if !strings.Contains(string(p.Parts["ppt/slides/slide2.xml"]), `<a:tc gridSpan="3">`) {
		t.Error("slide2 lacks the table span")
	}
	core := string(p.Parts["docProps/core.xml"])
	if !strings.Contains(core, "<dc:title>Quarterly review</dc:title>") || !strings.Contains(core, "<dc:creator>Tester</dc:creator>") {
		t.Errorf("core properties: %s", core)
	}
	if !strings.Contains(string(p.Parts["ppt/theme/theme1.xml"]), `<a:latin typeface="Test Sans"/>`) {
		t.Error("theme font is not the first used font")
	}
	if !strings.Contains(string(p.Parts["ppt/presentation.xml"]), `<p:sldSz cx="12192000" cy="6858000"/>`) {
		t.Error("wrong slide size")
	}
}

func TestWriteDeterministic(t *testing.T) {
	a, _ := writeBytes(t, richDeck(), WriteOptions{})
	b, _ := writeBytes(t, richDeck(), WriteOptions{})
	if !bytes.Equal(a, b) {
		t.Fatal("the same scene produced different bytes")
	}
}

func TestWriteOptions(t *testing.T) {
	out, _ := writeBytes(t, richDeck(), WriteOptions{NoGroup: true, TextWrap: PreserveLines, Title: "Custom",
		FontMap: map[string]string{"Test Sans": "Mapped Sans"}, WidthEMU: 9144000})
	p := parts(t, out)
	s1 := string(p.Parts["ppt/slides/slide1.xml"])
	if strings.Contains(s1, "<p:grpSp>") {
		t.Error("NoGroup left a group")
	}
	if strings.Contains(s1, `wrap="square"`) || !strings.Contains(s1, "Chrome</a:t></a:r><a:br>") {
		t.Error("PreserveLines did not reproduce the line break")
	}
	if strings.Contains(s1, `"Test Sans"`) || !strings.Contains(s1, `<a:latin typeface="Mapped Sans"/>`) {
		t.Error("FontMap not applied")
	}
	if !strings.Contains(string(p.Parts["docProps/core.xml"]), "<dc:title>Custom</dc:title>") {
		t.Error("title option ignored")
	}
	// 9144000 EMU wide keeps the 16:9 ratio; 1280px now map to 7143.75 EMU each.
	if !strings.Contains(string(p.Parts["ppt/presentation.xml"]), `<p:sldSz cx="9144000" cy="5143500"/>`) {
		t.Error("WidthEMU not honoured")
	}
	if !strings.Contains(s1, `sz="2700"`) { // 48px * 7143.75 / 127
		t.Error("font size did not follow the slide scale")
	}
}

func TestWriteRejectsInvalidDeck(t *testing.T) {
	d := richDeck()
	delete(d.Media, "png")
	if err := Write(d, &bytes.Buffer{}, WriteOptions{}); err == nil {
		t.Error("deck with missing media accepted")
	}
	if err := Write(&scene.Deck{}, &bytes.Buffer{}, WriteOptions{}); err == nil {
		t.Error("deck without a size accepted")
	}
}

func TestWriteTemplate(t *testing.T) {
	dir := t.TempDir()
	// A 4:3 deck written by ourselves serves as the corporate template.
	tplDeck := &scene.Deck{Width: 1024, Height: 768, Slides: []scene.Slide{{Notes: "old notes", Nodes: []scene.Node{
		{ID: "x", Kind: scene.KindText, Box: scene.Rect{W: 100, H: 20}, Text: &scene.TextBody{SingleLine: true,
			Paras: []scene.Para{{Runs: []scene.Run{{Text: "TEMPLATE SLIDE", Family: "Brand", SizePx: 20, Color: scene.RGBA{A: 1}}}}}}},
	}}}}
	tplBytes, _ := writeBytes(t, tplDeck, WriteOptions{Title: "Template title"})
	tpl := filepath.Join(dir, "brand.pptx")
	if err := os.WriteFile(tpl, tplBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	out, warnings := writeBytes(t, richDeck(), WriteOptions{Template: tpl})
	if len(warnings) != 1 || warnings[0].Code != "W_TEMPLATE_ASPECT" {
		t.Errorf("warnings = %v", warnings)
	}
	p := parts(t, out)
	pres := string(p.Parts["ppt/presentation.xml"])
	if !strings.Contains(pres, `<p:sldSz cx="9753600" cy="7315200"/>`) {
		t.Errorf("template slide size not kept: %s", pres)
	}
	if strings.Count(pres, "<p:sldId ") != 3 {
		t.Errorf("want 3 slides: %s", pres)
	}
	s1 := string(p.Parts["ppt/slides/slide1.xml"])
	if strings.Contains(s1, "TEMPLATE SLIDE") {
		t.Error("template slide content survived")
	}
	// 16:9 content in a 4:3 slide: k = 7620 EMU/px, centred vertically:
	// (7315200 - 720*7620)/2 = 914400. The title is at 80,60 minus calibration.
	if !strings.Contains(s1, `<a:off x="609600" y="`) || !strings.Contains(s1, `sz="2880"`) {
		t.Error("content not scaled to the template")
	}
	if !strings.Contains(string(p.Parts["ppt/theme/theme1.xml"]), `<a:latin typeface="Brand"/>`) {
		t.Error("template theme not kept")
	}
	if !strings.Contains(string(p.Parts["docProps/core.xml"]), "Template title") {
		t.Error("template document properties not kept")
	}
	if strings.Contains(string(p.Parts["ppt/notesSlides/notesSlide1.xml"]), "old notes") {
		t.Error("template notes survived")
	}

	if err := Write(richDeck(), &bytes.Buffer{}, WriteOptions{Template: tpl, TemplateLayout: "Nope"}); err == nil {
		t.Error("unknown layout accepted")
	}
	if err := Write(richDeck(), &bytes.Buffer{}, WriteOptions{Template: filepath.Join(dir, "missing.pptx")}); err == nil {
		t.Error("missing template accepted")
	}
}

func TestWriteEmbedFonts(t *testing.T) {
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	woff2, err := os.ReadFile("internal/font/testdata/glyphs.woff2") // Test Sans Bold Italic
	if err != nil {
		t.Fatal(err)
	}
	deck := richDeck()
	deck.Fonts = []scene.FontFile{
		{Source: "https://cdn.example/sans-bold.woff", Data: fonttest.WOFF(fonttest.Spec{Family: "Test Sans", Subfamily: "Bold", Bold: true, Weight: 700})},
		{Source: "https://cdn.example/sans-bold-italic.woff2", Data: woff2},
		{Source: "https://cdn.example/broken.woff2", Data: append([]byte("wOF2"), make([]byte, 64)...)},
		{Source: "https://cdn.example/unused.woff", Data: fonttest.WOFF(fonttest.Spec{Family: "Unused", Subfamily: "Regular"})},
	}
	opts := WriteOptions{EmbedFonts: true, FontFiles: []string{
		file("sans.ttf", fonttest.TTF(fonttest.Spec{Family: "Test Sans", Subfamily: "Regular"})),
		file("locked.ttf", fonttest.TTF(fonttest.Spec{Family: "Test Sans", Subfamily: "Italic", Italic: true, FsType: 2})),
		file("other.ttf", fonttest.TTF(fonttest.Spec{Family: "Other", Subfamily: "Regular"})),
		filepath.Join(dir, "missing.ttf"),
	}}
	var buf bytes.Buffer
	warnings, embedded, err := writeDeck(deck, &buf, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(buf.Bytes()); err != nil {
		t.Fatalf("invalid package:\n%v", err)
	}
	if len(embedded) != 1 || embedded[0] != "Test Sans" {
		t.Errorf("embedded = %v", embedded)
	}
	p := parts(t, buf.Bytes())
	pres := string(p.Parts["ppt/presentation.xml"])
	if !strings.Contains(pres, `<p:embeddedFontLst><p:embeddedFont><p:font typeface="Test Sans"/><p:regular r:id="`) ||
		!strings.Contains(pres, ` embedTrueTypeFonts="1"`) ||
		!strings.Contains(pres, `<p:bold r:id="`) || !strings.Contains(pres, `<p:boldItalic r:id="`) || strings.Contains(pres, "<p:italic") {
		t.Errorf("embedded font list: %s", pres)
	}
	if len(p.Parts["ppt/fonts/font1.fntdata"]) == 0 || len(p.Parts["ppt/fonts/font2.fntdata"]) == 0 || len(p.Parts["ppt/fonts/font3.fntdata"]) == 0 {
		t.Error("font parts missing")
	}
	var msgs []string
	for _, w := range warnings {
		if w.Code != "W_FONT_EMBED" {
			t.Errorf("unexpected warning %v", w)
		}
		msgs = append(msgs, w.Message)
	}
	all := strings.Join(msgs, "\n")
	for _, want := range []string{"missing.ttf", "does not permit embedding", `family "Other"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning mentioning %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "Unused") {
		t.Errorf("page font for an unused family should be skipped silently:\n%s", all)
	}

	// Without the option nothing is embedded.
	out, _ := writeBytes(t, deck, WriteOptions{})
	if strings.Contains(string(parts(t, out).Parts["ppt/presentation.xml"]), "embed") {
		t.Error("fonts embedded without EmbedFonts")
	}
}

// TestWriteEmbedFontLimits checks the warnings for fonts that embed only
// in part: a variable font used at another weight than its default
// instance, and a second unicode-range subset of a face.
func TestWriteEmbedFontLimits(t *testing.T) {
	run := func(family string, w int) scene.Run {
		return scene.Run{Text: family, Family: family, SizePx: 20, Weight: w, Bold: w >= 600, Color: scene.RGBA{A: 1}}
	}
	text := func(id string, runs ...scene.Run) scene.Node {
		return scene.Node{ID: id, Name: id, Kind: scene.KindText, Box: scene.Rect{X: 80, Y: 80, W: 600, H: 40}, Opacity: 1,
			Text: &scene.TextBody{Wrap: true, Paras: []scene.Para{{LineHeightPx: 28, AscentPx: 19, DescentPx: 5, Runs: runs}}}}
	}
	deck := &scene.Deck{Width: 1280, Height: 720, Slides: []scene.Slide{{Nodes: []scene.Node{
		text("t1", run("Var Sans", 400), run("Var Sans", 700)),
		text("t2", run("Var Text", 400)),
		text("t3", run("Split Sans", 400)),
	}}}}
	latin := fonttest.WOFF(fonttest.Spec{Family: "Split Sans", Subfamily: "Regular"})
	deck.Fonts = []scene.FontFile{
		{Source: "https://cdn.example/var.woff", Data: fonttest.WOFF(fonttest.Spec{Family: "Var Sans", Subfamily: "Regular", Variable: true})},
		{Source: "https://cdn.example/var-text.woff", Data: fonttest.WOFF(fonttest.Spec{Family: "Var Text", Subfamily: "Regular", Variable: true})},
		{Source: "https://cdn.example/split-latin.woff", Data: latin},
		{Source: "https://cdn.example/split-latin-again.woff", Data: latin},
		{Source: "https://cdn.example/split-cyrillic.woff", Data: fonttest.WOFF(fonttest.Spec{Family: "Split Sans", Subfamily: "Regular", Weight: 401})},
	}
	warnings, embedded, err := writeDeck(deck, &bytes.Buffer{}, WriteOptions{EmbedFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(embedded, ",") != "Split Sans,Var Sans,Var Text" {
		t.Errorf("embedded = %v", embedded)
	}
	var msgs []string
	for _, w := range warnings {
		msgs = append(msgs, w.Code+": "+w.Message)
	}
	want := []string{
		`W_FONT_EMBED: font "Split Sans": https://cdn.example/split-cyrillic.woff holds more of the regular face but was not embedded, so its characters fall back to another font`,
		`W_FONT_EMBED: font "Var Sans" is a variable font: PowerPoint draws only its default instance (weight 400), at every weight`,
	}
	if got := strings.Join(msgs, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("warnings:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

// TestWriteEmbedInstanceNames checks that a static regular or bold file named
// after the default instance of the variable font it was cut from is embedded,
// and that real thin and light files and variable fonts are not.
func TestWriteEmbedInstanceNames(t *testing.T) {
	for _, c := range []struct {
		spec fonttest.Spec
		slot string // "" when the file must not be embedded
	}{
		{fonttest.Spec{Family: "Test Sans Thin", Subfamily: "Regular", Weight: 400}, "regular"},
		{fonttest.Spec{Family: "Test Sans Thin", Subfamily: "Bold", Bold: true, Weight: 700}, "bold"},
		{fonttest.Spec{Family: "Test Sans Light", Subfamily: "Bold Italic", Bold: true, Italic: true, Weight: 700}, "boldItalic"},
		{fonttest.Spec{Family: "Test Sans 9pt", Subfamily: "Regular", Weight: 400}, "regular"},
		{fonttest.Spec{Family: "Test Sans Thin", Subfamily: "Regular", Weight: 100}, ""},
		{fonttest.Spec{Family: "Test Sans Thin", Subfamily: "Regular", Weight: 250}, ""},
		{fonttest.Spec{Family: "Test Sans Light", Subfamily: "Regular", Weight: 300}, ""},
		{fonttest.Spec{Family: "Test Sans Thin", Subfamily: "Regular", Weight: 400, Variable: true}, ""},
		{fonttest.Spec{Family: "Test Sans Narrow", Subfamily: "Regular", Weight: 400}, ""},
	} {
		deck := richDeck()
		deck.Fonts = []scene.FontFile{{Source: "https://cdn.example/font.woff", Data: fonttest.WOFF(c.spec)}}
		var buf bytes.Buffer
		if _, _, err := writeDeck(deck, &buf, WriteOptions{EmbedFonts: true}); err != nil {
			t.Fatal(err)
		}
		pres := string(parts(t, buf.Bytes()).Parts["ppt/presentation.xml"])
		want := `<p:font typeface="Test Sans"/><p:` + c.slot + ` r:id="`
		if c.slot == "" && strings.Contains(pres, "<p:embeddedFont>") || c.slot != "" && !strings.Contains(pres, want) {
			t.Errorf("%+v: want slot %q, got %s", c.spec, c.slot, pres)
		}
	}
}

// TestWriteSample writes the rich deck to $HTMLTOPPTX_SAMPLE for manual
// inspection (e.g. with QuickLook or PowerPoint).
func TestWriteSample(t *testing.T) {
	path := os.Getenv("HTMLTOPPTX_SAMPLE")
	if path == "" {
		t.Skip("HTMLTOPPTX_SAMPLE not set")
	}
	out, _ := writeBytes(t, richDeck(), WriteOptions{})
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}
