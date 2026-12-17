// SPDX-License-Identifier: Apache-2.0

package mapper

import (
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

type fakeCtx struct {
	media map[string]string
	links []string
}

func (c *fakeCtx) AddMedia(key string) (string, bool) {
	id, ok := c.media[key]
	return id, ok
}

func (c *fakeCtx) AddLink(url string) string {
	c.links = append(c.links, url)
	return "rIdL" + strconv.Itoa(len(c.links))
}

func newCtx() *fakeCtx {
	return &fakeCtx{media: map[string]string{"png": "rIdPNG", "svg": "rIdSVG", "jpg": "rIdJPG"}}
}

func render(t *testing.T, opts Options, nodes ...scene.Node) (string, *Mapper) {
	t.Helper()
	m := New(opts)
	out := m.Slide(1, &scene.Slide{Nodes: nodes}, newCtx())
	dec := xml.NewDecoder(bytes.NewReader(out))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("malformed slide XML: %v\n%s", err, out)
		}
	}
	return string(out), m
}

func want(t *testing.T, xml string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(xml, s) {
			t.Errorf("missing %s\nin %s", s, xml)
		}
	}
}

func wantNot(t *testing.T, xml string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(xml, s) {
			t.Errorf("unexpected %s\nin %s", s, xml)
		}
	}
}

var (
	red   = scene.RGBA{R: 255, A: 1}
	black = scene.RGBA{A: 1}
)

func solidFill(c scene.RGBA) *scene.Fill { return &scene.Fill{Kind: scene.FillSolid, Color: c} }

func textBody(single bool, runs ...scene.Run) *scene.TextBody {
	return &scene.TextBody{Wrap: true, SingleLine: single, Paras: []scene.Para{{Runs: runs}}}
}

func TestConversions(t *testing.T) {
	for css, want := range map[float64]int64{90: 0, 180: 5400000, 0: 16200000, 270: 10800000, 45: 18900000, 450: 0, -90: 10800000} {
		if got := GradientAngle(css); got != want {
			t.Errorf("GradientAngle(%v) = %d, want %d", css, got, want)
		}
	}
	for _, c := range []struct {
		r, w, h float64
		want    int64
	}{{8, 100, 50, 16000}, {25, 100, 50, 50000}, {999, 100, 50, 50000}, {0, 100, 50, 0}, {10, 0, 0, 0}} {
		if got := RoundRectAdj(c.r, c.w, c.h); got != c.want {
			t.Errorf("RoundRectAdj(%v, %v, %v) = %d, want %d", c.r, c.w, c.h, got, c.want)
		}
	}
	for deg, want := range map[float64]int64{0: 0, 90: 5400000, -90: 16200000, 360: 0, 359.9999999: 0} {
		if got := Rotation(deg); got != want {
			t.Errorf("Rotation(%v) = %d, want %d", deg, got, want)
		}
	}
	if Alpha(0.5) != 50000 || Alpha(2) != 100000 || Alpha(-1) != 0 {
		t.Error("Alpha conversion wrong")
	}
	m := New(Options{K: 9525})
	if m.emu(1280) != 12192000 || m.centi(16) != 1200 || m.fontSize(24) != 1800 {
		t.Errorf("units: emu %d centi %d sz %d", m.emu(1280), m.centi(16), m.fontSize(24))
	}
	// A deck twice as wide in px on the same physical slide halves every length.
	half := New(Options{K: 4762.5})
	if half.emu(2560) != 12192000 || half.fontSize(32) != 1200 {
		t.Errorf("scaled units: emu %d sz %d", half.emu(2560), half.fontSize(32))
	}
}

func TestShapeFillBorderShadow(t *testing.T) {
	x, _ := render(t, Options{K: 9525}, scene.Node{
		Kind: scene.KindShape, Name: "card", Box: scene.Rect{X: 100, Y: 50, W: 200, H: 100}, Opacity: 0.5,
		Fill:   solidFill(scene.RGBA{R: 0x12, G: 0xAB, B: 0xEF, A: 0.5}),
		Border: &scene.Border{Width: 4, Color: black, Dash: scene.DashDash},
		Radius: [4]float64{10, 10, 10, 10},
		Shadow: &scene.Shadow{OffsetX: 0, OffsetY: 10, Blur: 20, Color: scene.RGBA{A: 0.4}},
		Link:   "https://example.com",
	})
	want(t, x,
		`<p:cNvPr id="2" name="card"><a:hlinkClick r:id="rIdL1"/></p:cNvPr><p:cNvSpPr/>`,
		// border box inset by half the 4px line: 102,52 196x96
		`<a:off x="971550" y="495300"/><a:ext cx="1866900" cy="914400"/>`,
		// radius 10-2 = 8 over min side 96
		`<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val 8333"/>`,
		// fill alpha 0.5 * opacity 0.5
		`<a:solidFill><a:srgbClr val="12ABEF"><a:alpha val="25000"/></a:srgbClr></a:solidFill>`,
		// Chrome's 2:1 dashes, the gap fitted to the 570.3 px outline (48 dashes).
		`<a:ln w="38100" cap="flat"><a:solidFill><a:srgbClr val="000000"><a:alpha val="50000"/></a:srgbClr></a:solidFill><a:custDash><a:ds d="200000" sp="97014"/></a:custDash></a:ln>`,
		`<a:outerShdw blurRad="190500" dist="95250" dir="5400000" algn="ctr" rotWithShape="0"><a:srgbClr val="000000"><a:alpha val="20000"/>`,
	)
	wantNot(t, x, "txBody", `txBox="1"`)
}

func TestInvisibleShapeIsDropped(t *testing.T) {
	x, _ := render(t, Options{}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 10, H: 10}, Fill: solidFill(scene.RGBA{})})
	wantNot(t, x, "<p:sp>")
}

func TestGeometry(t *testing.T) {
	box := scene.Rect{W: 100, H: 100}
	x, _ := render(t, Options{K: 9525},
		scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Shape: "ellipse"},
		scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red)},
		scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Radius: [4]float64{20, 20, 0, 0}, Rotate: 30},
		scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Radius: [4]float64{10, 30, 10, 30}},
		scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Radius: [4]float64{20, 0, 0, 0}},
	)
	want(t, x,
		`<a:prstGeom prst="ellipse">`, `<a:prstGeom prst="rect">`,
		`<a:xfrm rot="1800000">`,
		// top pair / bottom pair and diagonal pairs use presets
		`<a:prstGeom prst="round2SameRect"><a:avLst><a:gd name="adj1" fmla="val 20000"/><a:gd name="adj2" fmla="val 0"/></a:avLst></a:prstGeom>`,
		`<a:prstGeom prst="round2DiagRect"><a:avLst><a:gd name="adj1" fmla="val 10000"/><a:gd name="adj2" fmla="val 30000"/></a:avLst></a:prstGeom>`,
		// anything else is a custom path with Bézier corners (no a:arcTo)
		`<a:path w="952500" h="952500"><a:moveTo><a:pt x="190500" y="0"/></a:moveTo><a:lnTo><a:pt x="952500" y="0"/></a:lnTo>`+
			`<a:lnTo><a:pt x="952500" y="952500"/></a:lnTo><a:lnTo><a:pt x="0" y="952500"/></a:lnTo><a:lnTo><a:pt x="0" y="190500"/></a:lnTo>`+
			`<a:cubicBezTo><a:pt x="0" y="85290"/><a:pt x="85290" y="0"/><a:pt x="190500" y="0"/></a:cubicBezTo><a:close/></a:path>`,
	)
	if strings.Contains(x, "arcTo") {
		t.Error("custom geometry must not use a:arcTo")
	}
}

func TestGradient(t *testing.T) {
	x, _ := render(t, Options{}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 10, H: 10}, Opacity: 1, Fill: &scene.Fill{
		Kind: scene.FillLinear, Angle: 135,
		Stops: []scene.Stop{{Pos: 1, Color: scene.RGBA{B: 255, A: 0.5}}, {Pos: 0, Color: red}},
	}})
	// The ends are the CSS stops; stops sampled in between (GradientStops)
	// keep PowerPoint's ramp on Chrome's.
	want(t, x, `<a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs>`,
		`<a:gs pos="100000"><a:srgbClr val="0000FF"><a:alpha val="50000"/></a:srgbClr></a:gs></a:gsLst>`+
			`<a:lin ang="2700000" scaled="0"/></a:gradFill>`)
	if n := strings.Count(x, "<a:gs "); n < 10 {
		t.Errorf("got %d stops, want the ramp sampled", n)
	}
}

func TestPerSideBorders(t *testing.T) {
	n := scene.Node{Kind: scene.KindShape, Name: "note", Box: scene.Rect{X: 0, Y: 0, W: 100, H: 40}, Fill: solidFill(red),
		Border: &scene.Border{Sides: &[4]scene.BorderSide{{}, {}, {Width: 2, Color: black}, {Width: 4, Color: black}}}}
	x, _ := render(t, Options{K: 9525}, n)
	want(t, x, `<p:grpSp>`, `name="note border-bottom"`, `name="note border-left"`,
		`<a:off x="0" y="361950"/><a:ext cx="952500" cy="19050"/>`, // bottom: y=38 h=2
		`<a:off x="0" y="0"/><a:ext cx="38100" cy="361950"/>`)      // left: w=4 h=38
	wantNot(t, x, "border-top", "border-right")
	if strings.Count(x, "<p:sp>") != 3 {
		t.Errorf("want 3 shapes, got %d", strings.Count(x, "<p:sp>"))
	}
	flat, _ := render(t, Options{K: 9525, NoGroup: true}, n)
	wantNot(t, flat, "<p:grpSp>")
	if strings.Count(flat, "<p:sp>") != 3 {
		t.Errorf("NoGroup: want 3 shapes, got %d", strings.Count(flat, "<p:sp>"))
	}
}

func TestGroups(t *testing.T) {
	leaf := func(x float64) scene.Node {
		return scene.Node{Kind: scene.KindShape, Box: scene.Rect{X: x, Y: 10, W: 10, H: 10}, Fill: solidFill(red)}
	}
	hidden := scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 5, H: 5}}
	grp := scene.Node{Kind: scene.KindGroup, Name: "row", Children: []scene.Node{leaf(10), leaf(40), hidden}}
	x, _ := render(t, Options{K: 9525}, grp)
	want(t, x, `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="4" name="row"/>`,
		`<a:off x="0" y="0"/><a:ext cx="476250" cy="190500"/><a:chOff x="0" y="0"/><a:chExt cx="476250" cy="190500"/>`)

	// Shape IDs are unique.
	seen := map[string]bool{}
	for _, part := range strings.Split(x, `<p:cNvPr id="`)[1:] {
		id := part[:strings.IndexByte(part, '"')]
		if seen[id] {
			t.Errorf("duplicate shape id %s", id)
		}
		seen[id] = true
	}

	single := scene.Node{Kind: scene.KindGroup, Children: []scene.Node{leaf(10), hidden}}
	x, _ = render(t, Options{}, single)
	wantNot(t, x, "<p:grpSp>")
	x, _ = render(t, Options{NoGroup: true}, grp)
	wantNot(t, x, "<p:grpSp>")
	if strings.Count(x, "<p:sp>") != 2 {
		t.Errorf("flattened group has %d shapes", strings.Count(x, "<p:sp>"))
	}
}

func TestPictures(t *testing.T) {
	box := scene.Rect{X: 10, Y: 10, W: 100, H: 100}
	x, _ := render(t, Options{K: 9525},
		scene.Node{Kind: scene.KindImage, Name: "avatar", Box: box, Opacity: 0.8, Shape: "ellipse",
			Image:  &scene.Image{Media: "jpg", Alt: `A "photo"`, Crop: [4]float64{0.1, 0, 0.25, 0}},
			Border: &scene.Border{Width: 2, Color: red}},
		scene.Node{Kind: scene.KindSVG, Box: box, Image: &scene.Image{Media: "svg", Fallback: "png"}},
		scene.Node{Kind: scene.KindRaster, Box: box, RasterReason: "filter", Image: &scene.Image{Media: "png"}},
		scene.Node{Kind: scene.KindImage, Box: box, Image: &scene.Image{Media: "missing"}},
	)
	want(t, x,
		`<p:cNvPr id="2" name="avatar" descr="A &quot;photo&quot;"/>`,
		`<a:blip r:embed="rIdJPG"><a:alphaModFix amt="80000"/></a:blip><a:srcRect l="10000" t="0" r="25000" b="0"/><a:stretch><a:fillRect/></a:stretch>`,
		`<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom><a:ln w="19050">`,
		`<a:blip r:embed="rIdPNG"><a:extLst><a:ext uri="{96DAC541-7B7A-43D3-8B79-37D633B846F1}"><asvg:svgBlip xmlns:asvg="http://schemas.microsoft.com/office/drawing/2016/SVG/main" r:embed="rIdSVG"/></a:ext></a:extLst></a:blip>`,
		`descr="Rasterized: filter"`,
	)
	if strings.Count(x, "<p:pic>") != 3 {
		t.Errorf("want 3 pictures (missing media dropped), got %d", strings.Count(x, "<p:pic>"))
	}
}

func TestImageFill(t *testing.T) {
	fill := &scene.Fill{Kind: scene.FillImage, Image: &scene.Image{Media: "jpg", Crop: [4]float64{0, 0.2, 0, 0.2}}}
	box := scene.Rect{W: 200, H: 100}
	// Without text: a native picture.
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Name: "hero", Box: box, Fill: fill, Radius: [4]float64{8, 8, 8, 8}})
	want(t, x, `<p:pic>`, `<a:srcRect l="0" t="20000" r="0" b="20000"/>`, `prst="roundRect"`)
	wantNot(t, x, "<p:sp>")
	// With text: a shape with a picture fill.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: box, Fill: fill, Text: textBody(true, scene.Run{Text: "Hi", SizePx: 16, Color: black})})
	want(t, x, `<p:sp>`, `<a:blipFill dpi="0" rotWithShape="1"><a:blip r:embed="rIdJPG"/><a:srcRect`, `<a:t>Hi</a:t>`)
	// contain: the picture shrinks inside the box.
	contain := &scene.Fill{Kind: scene.FillImage, Image: &scene.Image{Media: "jpg", Inset: [4]float64{0.25, 0, 0.25, 0}}}
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: box, Fill: contain})
	want(t, x, `<a:off x="476250" y="0"/><a:ext cx="952500" cy="952500"/>`)
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: box, Fill: contain, Text: textBody(true, scene.Run{Text: "Hi", Color: black})})
	want(t, x, `<a:stretch><a:fillRect l="25000" t="0" r="25000" b="0"/></a:stretch>`)
}

func TestBackground(t *testing.T) {
	m := New(Options{})
	out := string(m.Slide(1, &scene.Slide{Background: solidFill(scene.RGBA{R: 1, G: 2, B: 3, A: 1})}, newCtx()))
	want(t, out, `<p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="010203"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>`)
	out = string(m.Slide(2, &scene.Slide{}, newCtx()))
	wantNot(t, out, "<p:bg>") // a template master must show through
	want(t, out, `<p:cNvPr id="1" name=""/>`)
}

func TestRunProperties(t *testing.T) {
	hl := scene.RGBA{R: 255, G: 255, A: 1}
	x, m := render(t, Options{K: 9525, FontMap: map[string]string{"Inter Var": "Inter", "inter var:300": "Inter Light"}},
		scene.Node{Kind: scene.KindText, Name: "t", Box: scene.Rect{W: 300, H: 40}, Opacity: 1, Text: textBody(true,
			scene.Run{Text: "Bold <i> & 日本", Family: "Inter Var", EAFamily: "Yu Gothic", SizePx: 24, Weight: 700, Italic: true, Underline: true, Strike: true,
				Color: scene.RGBA{R: 255, A: 0.5}, Highlight: &hl, LetterSpacingPx: 1.6, Caps: "all", Baseline: 30,
				Link: "https://example.com/a?b=1&c=2", Shadow: &scene.Shadow{OffsetX: 2, Blur: 4, Color: black}},
			scene.Run{Break: true},
			scene.Run{Text: "light", Family: "Inter Var", SizePx: 16, Weight: 300, Color: black},
			scene.Run{Text: "שלום", Family: "Arial", SizePx: 16, Weight: 500, Color: black},
			scene.Run{Text: "中文", Family: "Inter Var", SizePx: 16, Weight: 300, Color: black},
			scene.Run{Text: "مرحبا", Family: "Arial", CSFamily: "Segoe UI", SizePx: 16, Color: black},
			scene.Run{Text: "pre\nline", SizePx: 16, Color: black},
		)})
	want(t, x,
		`<p:cNvSpPr txBox="1"/>`, `<a:noFill/><a:ln><a:noFill/></a:ln>`,
		`<a:rPr sz="1800" b="1" i="1" u="sng" strike="sngStrike" cap="all" spc="120" baseline="30000" dirty="0">`,
		`<a:solidFill><a:srgbClr val="FF0000"><a:alpha val="50000"/></a:srgbClr></a:solidFill><a:effectLst><a:outerShdw blurRad="38100" dist="19050" dir="0"`,
		`</a:effectLst><a:highlight><a:srgbClr val="FFFF00"/></a:highlight><a:latin typeface="Inter"/><a:ea typeface="Yu Gothic"/><a:hlinkClick r:id="rIdL1"><a:extLst>`,
		`<ahyp:hlinkClr xmlns:ahyp="http://schemas.microsoft.com/office/drawing/2018/hyperlinkcolor" val="tx"/>`,
		`<a:t>Bold &lt;i&gt; &amp; 日本</a:t>`,
		`<a:br><a:rPr sz="1800"/></a:br>`,
		`<a:rPr sz="1200" b="0" dirty="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:latin typeface="Inter Light"/></a:rPr><a:t>light</a:t>`,
		`<a:latin typeface="Arial"/><a:cs typeface="Arial"/>`,
		`<a:latin typeface="Inter Light"/></a:rPr><a:t>中文</a:t>`, // no measured East Asian font: a:ea left out
		`<a:latin typeface="Arial"/><a:cs typeface="Segoe UI"/></a:rPr><a:t>مرحبا</a:t>`,
		`<a:t>pre</a:t></a:r><a:br><a:rPr sz="1200"/></a:br><a:r>`,
	)
	// Weight 300 is mapped, 500 is not: exactly one warning, for Arial.
	ws := m.Warnings()
	if len(ws) != 1 || ws[0].Code != "W_FONT_WEIGHT" || !strings.Contains(ws[0].Message, `"Arial"`) || ws[0].Slide != 1 {
		t.Errorf("warnings = %+v", ws)
	}
	tfs := m.Typefaces()
	if len(tfs) != 3 || tfs[0].Name != "Arial" || tfs[1].Name != "Inter" || !tfs[1].BoldItalic || tfs[1].Regular || tfs[2].Name != "Inter Light" || !tfs[2].Regular {
		t.Errorf("typefaces = %+v", tfs)
	}
}

func TestParagraphsAndBullets(t *testing.T) {
	blue := scene.RGBA{B: 255, A: 1}
	run := scene.Run{Text: "x", SizePx: 16, Color: black}
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Box: scene.Rect{W: 300, H: 200}, Text: &scene.TextBody{
		Insets: [4]float64{8, 4, 8, 4}, Anchor: "ctr", Wrap: false,
		Paras: []scene.Para{
			{Align: "ctr", LineHeightPx: 24, SpaceBefore: 8, SpaceAfter: 4, Runs: []scene.Run{run}},
			{MarginLeftPx: 40, IndentPx: -20, Level: 1, Bullet: &scene.Bullet{Kind: scene.BulletChar, Glyph: "▪", Font: "Arial", Color: &blue, SizePct: 80}, Runs: []scene.Run{run}},
			{MarginLeftPx: 40, IndentPx: -60, Bullet: &scene.Bullet{Kind: scene.BulletAuto, Scheme: "romanUcPeriod", StartAt: 3}, Runs: []scene.Run{run}},
			{Bullet: &scene.Bullet{Kind: scene.BulletNone}, Align: "just", Runs: []scene.Run{run}},
			{},
		},
	}})
	want(t, x,
		`<a:bodyPr wrap="none" lIns="76200" tIns="38100" rIns="76200" bIns="38100" anchor="ctr" rtlCol="0" vertOverflow="overflow" horzOverflow="overflow"><a:noAutofit/></a:bodyPr><a:lstStyle/>`,
		`<a:pPr algn="ctr"><a:lnSpc><a:spcPts val="1800"/></a:lnSpc><a:spcBef><a:spcPts val="600"/></a:spcBef><a:spcAft><a:spcPts val="300"/></a:spcAft></a:pPr>`,
		`<a:pPr marL="381000" indent="-190500" lvl="1" algn="l"><a:buClr><a:srgbClr val="0000FF"/></a:buClr><a:buSzPct val="80000"/><a:buFont typeface="Arial"/><a:buChar char="▪"/></a:pPr>`,
		`<a:pPr marL="381000" indent="-381000" algn="l"><a:buAutoNum type="romanUcPeriod" startAt="3"/></a:pPr>`, // indent clamped to -marL
		`<a:pPr algn="just"><a:buNone/></a:pPr>`,
		`<a:p><a:pPr algn="l"></a:pPr></a:p>`,
	)
}

func TestWrapModes(t *testing.T) {
	runs := []scene.Run{{Text: "one two ", SizePx: 16, Color: black}, {Text: "three four five", SizePx: 16, Bold: true, Color: black}}
	lines := []string{"one two three", "four five"}
	body := func(align string, wrap, single bool) *scene.TextBody {
		return &scene.TextBody{Insets: [4]float64{10, 0, 10, 0}, Wrap: wrap, SingleLine: single, Paras: []scene.Para{{Align: align, Runs: runs, Lines: lines}}}
	}
	box := scene.Rect{X: 100, Y: 0, W: 200, H: 50}
	text := func(tb *scene.TextBody) scene.Node { return scene.Node{Kind: scene.KindText, Box: box, Text: tb} }
	card := func(tb *scene.TextBody) scene.Node {
		return scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Text: tb}
	}
	o := Options{K: 9525, WrapSlack: 0.02}

	// Natural: 2% of 200px = 4px wider, in the direction alignment allows.
	x, _ := render(t, o, text(body("l", true, false)))
	want(t, x, `wrap="square"`, `<a:off x="952500" y="0"/><a:ext cx="1943100" cy="476250"/>`)
	x, _ = render(t, o, text(body("r", true, false)))
	want(t, x, `<a:off x="914400" y="0"/><a:ext cx="1943100" cy="476250"/>`)
	x, _ = render(t, o, text(body("ctr", true, false)))
	want(t, x, `<a:off x="933450" y="0"/><a:ext cx="1943100" cy="476250"/>`)
	// Decorated shapes keep their box and give up inset instead.
	x, _ = render(t, o, card(body("l", true, false)))
	want(t, x, `<a:off x="952500" y="0"/><a:ext cx="1905000" cy="476250"/>`, `lIns="95250"`, `rIns="57150"`)
	// No slack.
	x, _ = render(t, Options{K: 9525}, text(body("l", true, false)))
	want(t, x, `<a:ext cx="1905000" cy="476250"/>`)

	// Measured room: the text area goes to the middle of the range that keeps
	// Chrome's breaks. Shrink 3, grow 1: 1px narrower, and the box stays put
	// on the aligned side.
	measured := func(align string, room *scene.Room) *scene.TextBody {
		tb := body(align, true, false)
		tb.Paras[0].Room = room
		return tb
	}
	x, _ = render(t, o, text(measured("l", &scene.Room{ShrinkPx: 3, GrowPx: 1})))
	want(t, x, `wrap="square"`, `<a:off x="952500" y="0"/><a:ext cx="1895475" cy="476250"/>`)
	x, _ = render(t, o, text(measured("r", &scene.Room{ShrinkPx: 3, GrowPx: 1})))
	want(t, x, `<a:off x="962025" y="0"/><a:ext cx="1895475" cy="476250"/>`)
	x, _ = render(t, o, card(measured("l", &scene.Room{ShrinkPx: 3, GrowPx: 1})))
	want(t, x, `<a:ext cx="1905000" cy="476250"/>`, `lIns="95250"`, `rIns="104775"`)
	// Plenty of room: capped at WrapSlack. No soft wrap: WrapSlack.
	x, _ = render(t, o, text(measured("l", &scene.Room{ShrinkPx: 20, GrowPx: 30})))
	want(t, x, `<a:ext cx="1943100" cy="476250"/>`)
	x, _ = render(t, o, text(measured("l", &scene.Room{ShrinkPx: 2})))
	want(t, x, `<a:ext cx="1943100" cy="476250"/>`)

	// Single-line text never wraps. A plain text box gets spare width (2% +
	// 2px) for viewers that ignore wrap="none"; a decorated shape keeps its box.
	x, _ = render(t, o, text(body("l", true, true)))
	want(t, x, `wrap="none"`, `<a:off x="952500" y="0"/><a:ext cx="1962150" cy="476250"/>`)
	x, _ = render(t, o, text(body("r", true, true)))
	want(t, x, `wrap="none"`, `<a:off x="895350" y="0"/><a:ext cx="1962150" cy="476250"/>`)
	x, _ = render(t, o, card(body("l", true, true)))
	want(t, x, `wrap="none"`, `<a:ext cx="1905000" cy="476250"/>`)
	// white-space: nowrap text that Chrome still laid out on several lines
	// (hard breaks) is not widened.
	x, _ = render(t, o, text(body("l", false, false)))
	want(t, x, `wrap="none"`, `<a:ext cx="1905000" cy="476250"/>`)

	// PreserveLines: a soft break where Chrome wrapped, splitting the run.
	x, _ = render(t, Options{K: 9525, WrapSlack: 0.02, PreserveLines: true}, text(body("l", true, false)))
	want(t, x, `wrap="none"`, `<a:ext cx="1905000" cy="476250"/>`,
		`<a:t>one two </a:t></a:r><a:r><a:rPr sz="1200" b="1" dirty="0">`,
		`<a:t>three</a:t></a:r><a:br><a:rPr sz="1200"/></a:br><a:r>`, `<a:t>four five</a:t>`)

	// Lines that do not match the text fall back to natural wrapping.
	bad := body("l", true, false)
	bad.Paras[0].Lines = []string{"one two", "something else"}
	x, _ = render(t, Options{K: 9525, WrapSlack: 0.02, PreserveLines: true}, text(bad))
	want(t, x, `wrap="square"`, `<a:ext cx="1943100" cy="476250"/>`)
	wantNot(t, x, "<a:br>")
}

func TestPreserveLines(t *testing.T) {
	join := func(runs []scene.Run) string {
		var sb strings.Builder
		for _, r := range runs {
			if r.Break {
				sb.WriteByte('|')
			} else {
				sb.WriteString(r.Text)
			}
		}
		return sb.String()
	}
	r := func(s string) scene.Run { return scene.Run{Text: s} }
	br := scene.Run{Break: true}
	cases := []struct {
		runs  []scene.Run
		lines []string
		want  string
		ok    bool
	}{
		{[]scene.Run{r("a b c d")}, []string{"a b", "c d"}, "a b|c d", true},
		{[]scene.Run{r("a b"), r(" c"), r(" d")}, []string{"a b c", "d"}, "a b c|d", true},
		{[]scene.Run{r("a b"), br, r("c d e")}, []string{"a b", "c d", "e"}, "a b|c d|e", true},
		{[]scene.Run{r("a"), br, br, r("b c")}, []string{"a", "", "b", "c"}, "a||b|c", true},
		{[]scene.Run{r("a b c")}, []string{"a b c"}, "a b c", true},
		{[]scene.Run{r("abcdef")}, []string{"abc", "def"}, "", false},                               // a broken word
		{[]scene.Run{r("a well-known b")}, []string{"a well-", "known b"}, "a well-|known b", true}, // a break after a hyphen
		{[]scene.Run{r("a b c")}, []string{"a b", "x"}, "", false},
		{[]scene.Run{r("a b"), br, r("c")}, []string{"a", "b c"}, "", false}, // hard break inside a visual line
	}
	for i, c := range cases {
		got, ok := PreserveLines(c.runs, c.lines)
		if ok != c.ok || (ok && join(got) != c.want) {
			t.Errorf("case %d: got %q, %v; want %q, %v", i, join(got), ok, c.want, c.ok)
		}
	}
}

func TestBaselineCalibration(t *testing.T) {
	// 16px text, line-height 32px (2x the size), ascent 15, descent 4: Chrome puts
	// the baseline at (32+15-4)/2 = 21.5px, PowerPoint at 3/4 of 32 = 24px.
	para := scene.Para{LineHeightPx: 32, AscentPx: 15, DescentPx: 4, Runs: []scene.Run{{Text: "x", SizePx: 16, Color: black}}}
	if got := BaselineShift(&para); got != 2.5 {
		t.Fatalf("BaselineShift = %v", got)
	}
	if BaselineShift(&scene.Para{LineHeightPx: 32}) != 0 || BaselineShift(&scene.Para{AscentPx: 15, DescentPx: 4}) != 0 {
		t.Error("calibration applied without metrics or with line-height: normal")
	}
	box := scene.Rect{X: 0, Y: 100, W: 100, H: 32}
	tb := func(top float64) *scene.TextBody {
		return &scene.TextBody{Insets: [4]float64{0, top, 0, 0}, SingleLine: true, Paras: []scene.Para{para}}
	}
	// Enough inset: it absorbs the shift.
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Box: box, Text: tb(10)})
	want(t, x, `<a:off x="0" y="952500"/><a:ext cx="952500" cy="304800"/>`, `tIns="71438"`, `bIns="23813"`)
	// Plain text box, no inset: the box moves up by 2.5px and grows.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Box: box, Text: tb(0)})
	want(t, x, `<a:off x="0" y="928688"/><a:ext cx="952500" cy="328612"/>`, `tIns="0"`)
	// Decorated shape: the box stays, the inset clamps at 0.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: box, Fill: solidFill(red), Text: tb(0)})
	want(t, x, `<a:off x="0" y="952500"/><a:ext cx="952500" cy="304800"/>`, `tIns="0"`)
	// Tight line-height (1x the size): PowerPoint keeps the descent below the
	// baseline (16-4 = 12px), Chrome is at (16+15-4)/2 = 13.5px: 1.5px down.
	tight := scene.Para{LineHeightPx: 16, AscentPx: 15, DescentPx: 4, Runs: para.Runs}
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Box: box, Text: &scene.TextBody{SingleLine: true, Paras: []scene.Para{tight}}})
	want(t, x, `tIns="14288"`, `<a:off x="0" y="952500"/>`)
}

func TestBorderAdjustsTextInsets(t *testing.T) {
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 100, H: 40}, Fill: solidFill(red),
		Border: &scene.Border{Width: 2, Color: black},
		Text:   &scene.TextBody{Insets: [4]float64{12, 6, 12, 6}, SingleLine: true, Paras: []scene.Para{{Runs: []scene.Run{{Text: "x", Color: black}}}}}})
	// insets are measured from the border box; the shape is 1px smaller on every side.
	want(t, x, `lIns="104775" tIns="47625" rIns="104775" bIns="47625"`)
}

func TestTable(t *testing.T) {
	cellText := func(s string) *scene.TextBody {
		return &scene.TextBody{Insets: [4]float64{8, 4, 8, 4}, Anchor: "ctr", Paras: []scene.Para{{Runs: []scene.Run{{Text: s, SizePx: 16, Color: black}}}}}
	}
	side := &scene.BorderSide{Width: 1, Color: black}
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindTable, Name: "tbl", Box: scene.Rect{X: 10, Y: 10, W: 300, H: 80}, Table: &scene.Table{
		Cols: []float64{100, 200},
		Rows: []scene.TableRow{
			{H: 40, Cells: []scene.Cell{
				{ColSpan: 2, Fill: solidFill(red), Borders: [4]*scene.BorderSide{side, nil, {Width: 2, Color: black, Dash: scene.DashDot}, nil}, Text: cellText("Head")},
				{HMerge: true},
			}},
			{H: 40, Cells: []scene.Cell{{RowSpan: 1, Text: cellText("A")}, {Text: cellText("B")}}},
		},
	}})
	want(t, x,
		`<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="2" name="tbl"/>`,
		`<p:xfrm><a:off x="95250" y="95250"/><a:ext cx="2857500" cy="762000"/></p:xfrm>`,
		`<a:tbl><a:tblPr/><a:tblGrid><a:gridCol w="952500"/><a:gridCol w="1905000"/></a:tblGrid><a:tr h="381000"><a:tc gridSpan="2"><a:txBody><a:bodyPr/><a:lstStyle/><a:p>`,
		`<a:tcPr marL="76200" marR="76200" marT="38100" marB="38100" anchor="ctr"><a:lnL w="0"><a:noFill/></a:lnL><a:lnR w="0"><a:noFill/></a:lnR>`+
			`<a:lnT w="9525" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:prstDash val="solid"/></a:lnT>`+
			`<a:lnB w="19050" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:custDash><a:ds d="100000" sp="100000"/></a:custDash></a:lnB>`+
			`<a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:tcPr></a:tc>`,
		`<a:tc hMerge="1"><a:txBody><a:bodyPr/><a:lstStyle/><a:p/></a:txBody>`,
	)
}

// PowerPoint draws the edge two cells share from the upper cell's lnB or the
// left cell's lnR only, so a line only the lower or right cell has must be
// written on both.
func TestTableSharedEdges(t *testing.T) {
	thin := &scene.BorderSide{Width: 1, Color: black}
	wide := &scene.BorderSide{Width: 3, Color: red}
	cell := func(top, right, bottom, left *scene.BorderSide) scene.Cell {
		return scene.Cell{Borders: [4]*scene.BorderSide{top, right, bottom, left}}
	}
	span := cell(thin, nil, nil, nil)
	span.ColSpan = 2
	tbl := &scene.Table{Cols: []float64{100, 100}, Rows: []scene.TableRow{
		{H: 40, Cells: []scene.Cell{cell(nil, nil, nil, nil), cell(nil, nil, thin, wide)}},
		{H: 40, Cells: []scene.Cell{cell(wide, nil, nil, nil), cell(wide, nil, nil, nil)}},
		{H: 40, Cells: []scene.Cell{span, {HMerge: true}}},
	}}
	got := cellBorders(tbl)
	check := func(name string, s, want *scene.BorderSide) {
		if s != want {
			t.Errorf("%s = %+v, want %+v", name, s, want)
		}
	}
	check("A1 right", got[0][0][1], wide)  // only the right cell's left line
	check("A1 bottom", got[0][0][2], wide) // only the lower cell's top line
	check("B1 bottom", got[0][1][2], wide) // the wider line wins
	check("B2 top", got[1][1][0], wide)
	check("A2 bottom", got[1][0][2], nil) // the cell below spans two columns
	check("A3 top", got[2][0][0], thin)
	if tbl.Rows[0].Cells[0].Borders[1] != nil {
		t.Error("cellBorders changed the scene")
	}

	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindTable, Box: scene.Rect{W: 200, H: 120}, Table: tbl})
	want(t, x, `<a:lnR w="28575" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:prstDash val="solid"/></a:lnR>`)
}

func TestOffsetForMismatchedAspect(t *testing.T) {
	x, _ := render(t, Options{K: 7143.75, OffX: 0, OffY: 857250}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{X: 0, Y: 0, W: 1280, H: 720}, Fill: solidFill(red)})
	want(t, x, `<a:off x="0" y="857250"/><a:ext cx="9144000" cy="5143500"/>`)
}

func TestLookupFont(t *testing.T) {
	fm := map[string]string{"Inter Var": "Inter", "Inter:300": "Inter Light"}
	cases := []struct {
		family string
		weight int
		want   string
		mapped bool
	}{{"inter var", 400, "Inter", false}, {"Inter", 300, "Inter Light", true}, {"Inter", 400, "Inter", false}, {"Georgia", 700, "Georgia", false}}
	for _, c := range cases {
		got, mapped := LookupFont(fm, c.family, c.weight)
		if got != c.want || mapped != c.mapped {
			t.Errorf("LookupFont(%q, %d) = %q, %v", c.family, c.weight, got, mapped)
		}
	}
}

func TestPresetTextInset(t *testing.T) {
	// Values measured in PowerPoint 365 (a 300 x 120 box).
	cases := []struct {
		g    geom
		want [4]float64
	}{
		{resolveGeom(300, 120, [4]float64{}, ""), [4]float64{}},
		{resolveGeom(300, 120, [4]float64{60, 60, 60, 60}, ""), [4]float64{17.57, 17.57, 17.57, 17.57}},
		{resolveGeom(300, 120, [4]float64{24, 24, 24, 24}, ""), [4]float64{7.03, 7.03, 7.03, 7.03}},
		{resolveGeom(300, 120, [4]float64{}, "ellipse"), [4]float64{43.93, 17.57, 43.93, 17.57}},
		{resolveGeom(300, 120, [4]float64{36, 36, 12, 12}, ""), [4]float64{10.54, 10.54, 10.54, 3.51}},
		{resolveGeom(300, 120, [4]float64{36, 12, 36, 12}, ""), [4]float64{18, 18, 18, 18}},
	}
	for i, c := range cases {
		got := c.g.TextInset()
		for j := range got {
			if math.Abs(got[j]-c.want[j]) > 0.02 {
				t.Errorf("case %d (%s): inset = %v, want %v", i, c.g.prst, got, c.want)
				break
			}
		}
	}
}

func TestTextInRoundedShapes(t *testing.T) {
	run := []scene.Run{{Text: "x", SizePx: 16, Color: black}}
	body := func(ins [4]float64, align, anchor string) *scene.TextBody {
		return &scene.TextBody{Insets: ins, Anchor: anchor, SingleLine: true, Paras: []scene.Para{{Align: align, Runs: run}}}
	}
	// Pill badge (radius = half the height): the preset's text rectangle is
	// 15 x 0.29289 = 4.39px inside the box, so the 16/6px padding shrinks.
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 80, H: 30}, Fill: solidFill(red),
		Radius: [4]float64{15, 15, 15, 15}, Text: body([4]float64{16, 6, 16, 6}, "l", "t")})
	want(t, x, `prst="roundRect"`, `lIns="110553" tIns="15303" rIns="110553" bIns="15303"`)

	// Circle with centred text and no padding: the negative insets cancel out,
	// the preset stays.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 40, H: 40}, Fill: solidFill(red),
		Shape: "ellipse", Text: body([4]float64{}, "ctr", "ctr")})
	want(t, x, `<a:prstGeom prst="ellipse">`, `lIns="0" tIns="0" rIns="0" bIns="0"`)

	// Left-aligned text with no padding in a rounded box: the preset would
	// move it, so the shape becomes a custom geometry with a full text rect.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 200, H: 60}, Fill: solidFill(red),
		Radius: [4]float64{20, 20, 20, 20}, Text: body([4]float64{}, "l", "t")})
	want(t, x, `<a:custGeom>`, `<a:rect l="0" t="0" r="r" b="b"/>`, `lIns="0" tIns="0"`)
	wantNot(t, x, `prst="roundRect"`)

	// The same for an ellipse with left-aligned text.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 200, H: 60}, Fill: solidFill(red),
		Shape: "ellipse", Text: body([4]float64{}, "l", "t")})
	want(t, x, `<a:custGeom>`, `<a:cubicBezTo>`)
	wantNot(t, x, `prst="ellipse"`)

	// No text: the preset is kept whatever the radii.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Box: scene.Rect{W: 200, H: 60}, Fill: solidFill(red),
		Radius: [4]float64{20, 20, 20, 20}})
	want(t, x, `prst="roundRect"`)
}

func TestBaselineShiftRegimes(t *testing.T) {
	para := func(size, lh, a, d float64) *scene.Para {
		return &scene.Para{LineHeightPx: lh, AscentPx: a, DescentPx: d, Runs: []scene.Run{{Text: "x", SizePx: size}}}
	}
	cases := []struct {
		p    *scene.Para
		want float64
	}{
		// Body text, line-height 1.5 (Arial 22px): PowerPoint at 3/4 of 33 = 24.75,
		// Chrome at (33 + 19.91 - 4.66)/2 = 24.125.
		{para(22, 33, 19.91, 4.66), 0.625},
		// Heading, line-height 1.1 (Arial 56px): PowerPoint keeps the descent
		// (11.87 < 61.6/4) below the baseline.
		{para(56, 61.6, 50.68, 11.87), (61.6 - 11.87) - (61.6+50.68-11.87)/2},
		// Very tight line-height 0.8: a quarter of the line again.
		{para(40, 32, 36.2, 8.48), 24 - (32+36.2-8.48)/2},
		// The largest run decides the regime.
		{&scene.Para{LineHeightPx: 72, AscentPx: 43.44, DescentPx: 10.18, Runs: []scene.Run{{Text: "“", SizePx: 48}, {Text: "q", SizePx: 22}}}, 54 - (72+43.44-10.18)/2},
	}
	for i, c := range cases {
		if got := BaselineShift(c.p); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("case %d: BaselineShift = %v, want %v", i, got, c.want)
		}
	}
}

func TestRTLParagraph(t *testing.T) {
	black := scene.RGBA{A: 1}
	tb := textBody(true, scene.Run{Text: "שלום", Family: "Arial", SizePx: 16, Color: black})
	tb.Paras[0].RTL = true
	tb.Paras[0].Align = "r"
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Name: "t", Box: scene.Rect{W: 300, H: 40}, Opacity: 1, Text: tb})
	want(t, x, `<a:pPr algn="r" rtl="1">`)
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Name: "t", Box: scene.Rect{W: 300, H: 40}, Opacity: 1,
		Text: textBody(true, scene.Run{Text: "ltr", Family: "Arial", SizePx: 16, Color: black})})
	if strings.Contains(x, `rtl="1"`) {
		t.Error("left-to-right paragraph got rtl=1")
	}
}

// Dash counts measured in Chrome for a border side of length L: each side
// starts and ends with a dash, and the gaps stretch to fit.
func TestDashFitMatchesChrome(t *testing.T) {
	for _, c := range []struct {
		style string
		w, l  float64
		n     float64
	}{
		{scene.DashDash, 1, 1000, 200}, {scene.DashDash, 2, 301, 31}, {scene.DashDash, 3, 1000, 111},
		{scene.DashDash, 4, 997, 83}, {scene.DashDash, 10, 1000, 34}, {scene.DashDash, 10, 301, 10},
		{scene.DashDash, 16, 301, 7},
		{scene.DashDot, 2, 1000, 251}, {scene.DashDot, 4, 1000, 126}, {scene.DashDot, 4, 997, 125},
		{scene.DashDot, 10, 301, 16}, {scene.DashDot, 16, 1000, 32},
	} {
		d, g, _ := dashPattern(c.style, c.w)
		g = fitGap(c.l, d, g, false)
		if n := (c.l + g) / (d + g); math.Abs(n-c.n) > 1e-6 {
			t.Errorf("%s w=%v L=%v: %.3f dashes, Chrome draws %v", c.style, c.w, c.l, n, c.n)
		}
	}
	// A closed outline holds as many gaps as dashes.
	if g := fitGap(570, 8, 4, true); math.Abs(48*(8+g)-570) > 1e-9 {
		t.Errorf("closed fit: gap %v", g)
	}
}

func TestDashedAndDottedBorders(t *testing.T) {
	box := scene.Rect{X: 10, Y: 20, W: 300, H: 100}
	node := func(b *scene.Border) scene.Node {
		return scene.Node{Kind: scene.KindShape, Name: "b", Box: box, Fill: solidFill(red), Border: b}
	}
	// A dashed square box: one line per side over the whole side, so each
	// corner gets a dash as in Chrome. Top: 25 dashes of 8 px, gaps 4.1667.
	// Left: 9 dashes, gaps 3.5.
	x, _ := render(t, Options{K: 9525}, node(&scene.Border{Width: 4, Color: black, Dash: scene.DashDash}))
	want(t, x, `<p:grpSp>`,
		`name="b border-top"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="95250" y="209550"/><a:ext cx="2857500" cy="0"/></a:xfrm><a:prstGeom prst="line">`,
		`<a:ln w="38100" cap="flat"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:custDash><a:ds d="200000" sp="104167"/></a:custDash></a:ln>`,
		`<a:off x="114300" y="190500"/><a:ext cx="0" cy="952500"/>`,
		`<a:custDash><a:ds d="200000" sp="87500"/></a:custDash>`)
	if strings.Count(x, `prst="line"`) != 4 {
		t.Errorf("want 4 side lines, got %d", strings.Count(x, `prst="line"`))
	}

	// Dotted from 3 px: round caps on a near-zero dash. The line starts w/2 in,
	// so the first dot sits inside the box, and ends half a gap after the
	// last dot (PowerPoint drops a dot exactly at the end): 300-4+2 px.
	x, _ = render(t, Options{K: 9525}, node(&scene.Border{Width: 4, Color: black, Dash: scene.DashDot}))
	want(t, x, `<a:off x="114300" y="209550"/><a:ext cx="2838450" cy="0"/>`,
		`<a:ln w="38100" cap="rnd"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:custDash><a:ds d="1" sp="100000"/></a:custDash></a:ln>`)

	// Only the top side dashed (2 px: 3w dashes, 2w gaps; 30 dashes).
	x, _ = render(t, Options{K: 9525}, node(&scene.Border{Sides: &[4]scene.BorderSide{{Width: 2, Color: black, Dash: scene.DashDash}, {}, {}, {}}}))
	want(t, x, `name="b border-top"`, `<a:off x="95250" y="200025"/><a:ext cx="2857500" cy="0"/>`,
		`<a:custDash><a:ds d="300000" sp="206897"/></a:custDash>`)
	wantNot(t, x, "border-bottom", "border-left", "border-right")

	// Rounded or rotated boxes keep one outline, fitted to its length.
	rounded := node(&scene.Border{Width: 4, Color: black, Dash: scene.DashDash})
	rounded.Radius = [4]float64{12, 12, 12, 12}
	x, _ = render(t, Options{K: 9525}, rounded)
	want(t, x, `prst="roundRect"`, `<a:ln w="38100" cap="flat">`, `<a:custDash><a:ds d="200000" sp=`)
	wantNot(t, x, `prst="line"`, `<a:miter`)
	rotated := node(&scene.Border{Width: 4, Color: black, Dash: scene.DashDash})
	rotated.Rotate = 30
	x, _ = render(t, Options{K: 9525}, rotated)
	want(t, x, `<a:custDash><a:ds d="200000" sp=`, `<a:miter lim="800000"/>`)
	wantNot(t, x, `prst="line"`)
}

func TestDoubleBorders(t *testing.T) {
	box := scene.Rect{X: 10, Y: 20, W: 300, H: 100}
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Name: "d", Box: box,
		Border: &scene.Border{Width: 6, Color: black, Dash: scene.DashDouble}})
	want(t, x, `<a:ln w="57150" cmpd="dbl"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:miter lim="800000"/></a:ln>`)

	// A double side on its own is two bands, each a third of the width.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindShape, Name: "d", Box: box,
		Border: &scene.Border{Sides: &[4]scene.BorderSide{{Width: 6, Color: black, Dash: scene.DashDouble}, {}, {}, {}}}})
	want(t, x, `name="d border-top"`, `<a:off x="95250" y="190500"/><a:ext cx="2857500" cy="19050"/>`,
		`name="d border-top-inner"`, `<a:off x="95250" y="228600"/><a:ext cx="2857500" cy="19050"/>`)
}

func TestWholeTextLinkGoesOnTheShape(t *testing.T) {
	const url = "https://example.com"
	run := func(s, link string) scene.Run {
		return scene.Run{Text: s, SizePx: 16, Color: black, Link: link}
	}
	block := scene.Node{Kind: scene.KindShape, Name: "btn", Box: scene.Rect{W: 200, H: 40}, Fill: solidFill(red),
		Text: textBody(true, run("Block ", url), run("link", url))}
	x, _ := render(t, Options{K: 9525}, block)
	want(t, x, `<p:cNvPr id="2" name="btn"><a:hlinkClick r:id="rIdL1"/></p:cNvPr>`)
	if strings.Count(x, "hlinkClick") != 1 {
		t.Errorf("run-level links left on a whole-text link:\n%s", x)
	}
	if block.Text.Paras[0].Runs[0].Link != url {
		t.Error("the scene was modified")
	}

	// A link on part of the text stays on its run.
	x, _ = render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Name: "p", Box: scene.Rect{W: 200, H: 40},
		Text: textBody(true, run("Read ", ""), run("more", url))})
	want(t, x, `<p:cNvPr id="2" name="p"/>`, `<a:hlinkClick r:id="rIdL1"><a:extLst>`)
}

func TestWrapExtra(t *testing.T) {
	para := func(room *scene.Room) scene.Para { return scene.Para{Room: room} }
	cases := []struct {
		paras []scene.Para
		limit float64
		want  float64
	}{
		{[]scene.Para{para(&scene.Room{ShrinkPx: 3, GrowPx: 1})}, 4, -1},
		{[]scene.Para{para(&scene.Room{ShrinkPx: 1, GrowPx: 5})}, 4, 2},
		{[]scene.Para{para(&scene.Room{ShrinkPx: 0.5, GrowPx: 20})}, 4, 4},                                           // capped
		{[]scene.Para{para(&scene.Room{ShrinkPx: 20, GrowPx: 0.5})}, 4, -4},                                          // capped the other way
		{[]scene.Para{para(&scene.Room{ShrinkPx: 6, GrowPx: 2}), para(&scene.Room{ShrinkPx: 1, GrowPx: 9})}, 4, 0.5}, // tightest of each
		{[]scene.Para{para(&scene.Room{ShrinkPx: 6})}, 4, 4},                                                         // no soft wrap
		{[]scene.Para{para(&scene.Room{ShrinkPx: 3, GrowPx: 1}), para(nil)}, 4, 4},                                   // not measured
		{[]scene.Para{para(&scene.Room{ShrinkPx: 3, GrowPx: 1})}, 0, 0},                                              // slack off
	}
	for i, c := range cases {
		if got := wrapExtra(c.paras, c.limit); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("case %d: got %v, want %v", i, got, c.want)
		}
	}
}

func TestTabSizeBecomesDefaultTabStops(t *testing.T) {
	black := scene.RGBA{A: 1}
	tb := textBody(false, scene.Run{Text: "a\tb", Family: "Courier New", SizePx: 20, Color: black})
	tb.Paras[0].TabSizePx = 96
	x, _ := render(t, Options{K: 9525}, scene.Node{Kind: scene.KindText, Name: "t", Box: scene.Rect{W: 300, H: 40}, Opacity: 1, Text: tb})
	want(t, x, `<a:pPr algn="l" defTabSz="914400">`, `<a:t>a&#9;b</a:t>`)
}

func TestFontFaces(t *testing.T) {
	run := func(text, family, face string, weight int) scene.Run {
		return scene.Run{Text: text, Family: family, Face: face, SizePx: 16, Weight: weight, Bold: weight >= 600, Color: black}
	}
	x, m := render(t, Options{K: 9525, FontMap: map[string]string{"segoe ui light": "Segoe UI Light Mapped"}},
		scene.Node{Kind: scene.KindText, Name: "t", Box: scene.Rect{W: 300, H: 40}, Opacity: 1, Text: textBody(true,
			run("black", "Arial", "Arial Black", 900),              // a face of its own: bold off
			run("semibold", "Segoe UI", "Segoe UI Semibold", 600),  // likewise
			run("light", "Segoe UI", "Segoe UI Light", 300),        // the FontMap applies to the face
			run("same", "Times New Roman", "Times New Roman", 900), // Chrome drew the bold face
			run("thin", "Arial", "Arial", 300),                     // Chrome drew the regular face
			run("guess", "Bahnschrift", "", 300),                   // unknown: approximated, warned
			run("guess2", "Bahnschrift", "", 600),                  // another weight: warned again
		)})
	want(t, x,
		`<a:rPr sz="1200" b="0" dirty="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:latin typeface="Arial Black"/></a:rPr><a:t>black</a:t>`,
		`b="0" dirty="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:latin typeface="Segoe UI Semibold"/></a:rPr><a:t>semibold</a:t>`,
		`<a:latin typeface="Segoe UI Light Mapped"/></a:rPr><a:t>light</a:t>`,
		`b="1" dirty="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:latin typeface="Times New Roman"/></a:rPr><a:t>same</a:t>`,
		`b="0" dirty="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:latin typeface="Arial"/></a:rPr><a:t>thin</a:t>`,
	)
	var got []string
	for _, w := range m.Warnings() {
		if w.Code == "W_FONT_WEIGHT" {
			got = append(got, w.Message[:strings.Index(w.Message, ";")])
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "Bahnschrift\" is used at weight 300") || !strings.Contains(got[1], "weight 600") {
		t.Errorf("W_FONT_WEIGHT warnings = %q, want one each for Bahnschrift 300 and 600", got)
	}
}

func TestTitlePlaceholder(t *testing.T) {
	run := scene.Run{Text: "Title", Family: "Arial", SizePx: 40, Weight: 700, Color: black}
	title := scene.Node{Name: "h1", Kind: scene.KindText, Opacity: 1, Box: scene.Rect{X: 10, Y: 10, W: 400, H: 60},
		Role: scene.RoleTitle, Text: textBody(true, run)}
	body := scene.Node{Name: "p", Kind: scene.KindText, Opacity: 1, Box: scene.Rect{X: 10, Y: 100, W: 400, H: 30},
		Text: textBody(true, scene.Run{Text: "Body", Family: "Arial", SizePx: 20, Color: black})}
	bar := scene.Node{Name: "bar", Kind: scene.KindShape, Opacity: 1, Box: scene.Rect{W: 600, H: 80}, Fill: solidFill(red)}
	group := scene.Node{Name: "header", Kind: scene.KindGroup, Opacity: 1, Children: []scene.Node{bar, title}}

	x, _ := render(t, Options{K: 9525, TitleKern: 1200}, group, body)
	// One title placeholder, and the group around it is left out:
	// PowerPoint does not take a placeholder in a group as the title.
	if n := strings.Count(x, `<p:ph type="title"/>`); n != 1 {
		t.Fatalf("%d title placeholders\n%s", n, x)
	}
	wantNot(t, x, "<p:grpSp>")
	// Everything a template's title style could set is written out.
	start := strings.Index(x, `name="h1"`)
	end := start + strings.Index(x[start:], "</p:sp>")
	tx := x[start:end]
	want(t, tx, `<a:spLocks noGrp="1"/>`, `<a:effectLst/></p:spPr>`, `vert="horz"`, `rot="0"`, `numCol="1"`,
		`marL="0" indent="0"`, `rtl="0"`, `<a:spcBef><a:spcPts val="0"/></a:spcBef>`, `<a:buNone/>`,
		`i="0"`, `u="none"`, `strike="noStrike"`, `cap="none"`, `spc="0"`, `baseline="0"`, `kern="1200"`,
		`<a:ln><a:noFill/></a:ln><a:solidFill>`, `<a:effectLst/><a:latin`,
		`<a:lnSpc><a:spcPct val="100000"/></a:lnSpc>`) // unset line spacing: 100%, not the title style's
	// Other text is written as before.
	rest := x[end:]
	wantNot(t, rest, `cap="none"`, `u="none"`, `kern=`, `vert="horz"`, `<a:buNone/>`, `<p:ph`)

	// Only one title per slide; a grouped slide without a title keeps its group.
	second := title
	second.Name = "h1b"
	x, _ = render(t, Options{K: 9525}, title, second, scene.Node{Name: "g", Kind: scene.KindGroup, Opacity: 1, Children: []scene.Node{bar, body}})
	if n := strings.Count(x, `<p:ph type="title"/>`); n != 1 {
		t.Errorf("%d title placeholders, want 1", n)
	}
	want(t, x, "<p:grpSp>")
}
