// SPDX-License-Identifier: Apache-2.0

package ooxml

import (
	"bytes"
	"strings"
	"testing"
)

func TestBuilderEscaping(t *testing.T) {
	var b Builder
	b.Open("a", "k", `x<&">y`).Text("1 < 2 & \"q\"\x01\n").Close("a").Empty("e", "v", "tab\there")
	want := `<a k="x&lt;&amp;&quot;&gt;y">1 &lt; 2 &amp; &quot;q&quot;&#10;</a><e v="tab&#9;here"/>`
	if got := b.String(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := Escape("plain"); got != "plain" {
		t.Errorf("Escape(plain) = %q", got)
	}
	if got := Escape("a\xffb￾c"); got != "abc" {
		t.Errorf("invalid characters not dropped: %q", got)
	}
	if got := Escape("日本語 é"); got != "日本語 é" {
		t.Errorf("unicode mangled: %q", got)
	}
}

func TestRelTarget(t *testing.T) {
	cases := []struct{ src, dst, want string }{
		{"", "ppt/presentation.xml", "ppt/presentation.xml"},
		{"ppt/presentation.xml", "ppt/slides/slide1.xml", "slides/slide1.xml"},
		{"ppt/slides/slide1.xml", "ppt/media/image1.png", "../media/image1.png"},
		{"ppt/slides/slide1.xml", "ppt/slides/slide2.xml", "slide2.xml"},
		{"ppt/slides/slide1.xml", "docProps/core.xml", "../../docProps/core.xml"},
	}
	for _, c := range cases {
		got := RelTarget(c.src, c.dst)
		if got != c.want {
			t.Errorf("RelTarget(%q, %q) = %q, want %q", c.src, c.dst, got, c.want)
		}
		if back := ResolveTarget(c.src, got); back != c.dst {
			t.Errorf("ResolveTarget(%q, %q) = %q, want %q", c.src, got, back, c.dst)
		}
	}
	if got := ResolveTarget("ppt/slides/slide1.xml", "/ppt/media/a.png"); got != "ppt/media/a.png" {
		t.Errorf("absolute target = %q", got)
	}
	for name, src := range map[string]string{"_rels/.rels": "", "ppt/_rels/presentation.xml.rels": "ppt/presentation.xml"} {
		if got, ok := relsSource(name); !ok || got != src {
			t.Errorf("relsSource(%q) = %q, %v", name, got, ok)
		}
		if got := relsPath(src); got != name {
			t.Errorf("relsPath(%q) = %q", src, got)
		}
	}
}

const slideXML = XMLHeader + `<p:sld` + nsDecl + `><p:cSld><p:spTree>` + EmptySpTree + `</p:spTree></p:cSld></p:sld>`

func build(t *testing.T, base *Package, layout string, notes bool) []byte {
	t.Helper()
	d, err := NewDeck(base, layout)
	if err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG fake")
	for i := 0; i < 3; i++ {
		s := d.AddSlide()
		r1, err := s.AddMedia("png", png)
		if err != nil {
			t.Fatal(err)
		}
		r2, _ := s.AddMedia("png", png)
		if r1 != r2 {
			t.Errorf("same media got two relationships: %s %s", r1, r2)
		}
		l1, l2 := s.AddLink("https://example.com/?a=1&b=2"), s.AddLink("https://example.com/?a=1&b=2")
		if l1 != l2 || l1 == r1 {
			t.Errorf("link ids %s %s (media %s)", l1, l2, r1)
		}
		s.SetXML([]byte(slideXML))
		if notes && i != 1 {
			s.SetNotes("First paragraph\nSecond <paragraph>")
		}
	}
	d.AddFont("Test Sans", SlotRegular, []byte("eot-regular"))
	d.AddFont("Test Sans", SlotBold, []byte("eot-bold"))
	if d.AddFont("test sans", SlotBold, []byte("again")) {
		t.Error("duplicate font slot accepted")
	}
	d.SetCoreProps("Title & more", "Author")
	var buf bytes.Buffer
	if err := d.WriteZip(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuiltinDeck(t *testing.T) {
	out := build(t, NewBase(12192000, 6858000, "Inter"), "", true)
	if err := Validate(out); err != nil {
		t.Fatalf("invalid package:\n%v", err)
	}
	p, err := ReadPackage(out)
	if err != nil {
		t.Fatal(err)
	}
	pres := string(p.Parts["ppt/presentation.xml"])
	for _, want := range []string{
		`<p:sldIdLst><p:sldId id="256" r:id="rId6"/><p:sldId id="257"`,
		`</p:sldMasterIdLst><p:notesMasterIdLst><p:notesMasterId r:id="`,
		`<p:sldSz cx="12192000" cy="6858000"/>`,
		`<p:embeddedFontLst><p:embeddedFont><p:font typeface="Test Sans"/><p:regular r:id="`,
		` embedTrueTypeFonts="1">`, // PowerPoint ignores the font list without it
	} {
		if !strings.Contains(pres, want) {
			t.Errorf("presentation.xml lacks %s\n%s", want, pres)
		}
	}
	// Element order required by the schema.
	order := []string{"<p:sldMasterIdLst>", "<p:notesMasterIdLst>", "<p:sldIdLst>", "<p:sldSz", "<p:notesSz", "<p:embeddedFontLst>", "<p:defaultTextStyle>"}
	last := -1
	for _, tag := range order {
		i := strings.Index(pres, tag)
		if i <= last {
			t.Errorf("%s is out of order", tag)
		}
		last = i
	}
	media := 0
	for name := range p.Parts {
		if strings.HasPrefix(name, "ppt/media/") {
			media++
		}
	}
	if media != 1 {
		t.Errorf("media parts = %d, want 1 (deduplicated)", media)
	}
	if n := len(p.Parts["ppt/notesSlides/notesSlide2.xml"]); n == 0 {
		t.Error("second notes slide missing")
	}
	if _, ok := p.Parts["ppt/notesSlides/notesSlide3.xml"]; ok {
		t.Error("slide without notes got a notes slide")
	}
	if !strings.Contains(string(p.Parts["ppt/notesSlides/notesSlide1.xml"]), "Second &lt;paragraph&gt;") {
		t.Error("notes text missing or unescaped")
	}
	if p.Defaults["fntdata"] != CTFontData || p.Defaults["png"] != "image/png" {
		t.Errorf("defaults = %v", p.Defaults)
	}
	if !strings.Contains(string(p.Parts["docProps/core.xml"]), "<dc:title>Title &amp; more</dc:title>") {
		t.Error("core properties not set")
	}
	if !strings.Contains(string(p.Parts["ppt/theme/theme1.xml"]), `<a:latin typeface="Inter"/>`) {
		t.Error("theme font not set")
	}
}

func TestNoNotesNoNotesMaster(t *testing.T) {
	out := build(t, NewBase(12192000, 6858000, ""), "", false)
	if err := Validate(out); err != nil {
		t.Fatal(err)
	}
	p, _ := ReadPackage(out)
	for name := range p.Parts {
		if strings.Contains(name, "notes") {
			t.Errorf("unexpected part %s", name)
		}
	}
}

func TestDeterministic(t *testing.T) {
	a := build(t, NewBase(12192000, 6858000, "Inter"), "", true)
	b := build(t, NewBase(12192000, 6858000, "Inter"), "", true)
	if !bytes.Equal(a, b) {
		t.Fatal("two identical builds differ")
	}
}

func TestTemplateRoundTrip(t *testing.T) {
	first := build(t, NewBase(9144000, 6858000, "Inter"), "", true)
	tpl, err := LoadTemplate(first)
	if err != nil {
		t.Fatal(err)
	}
	// Pretend it is a .potx with a section list and a custom show.
	tpl.Overrides["ppt/presentation.xml"] = ctPml + "template.main+xml"
	x := string(tpl.Parts["ppt/presentation.xml"])
	// A template that turned embedding off must have it turned back on.
	x = strings.Replace(x, `embedTrueTypeFonts="1"`, `embedTrueTypeFonts='0'`, 1)
	x = strings.Replace(x, "<p:defaultTextStyle>",
		`<p:custShowLst><p:custShow name="s" id="0"><p:sldLst><p:sld r:id="rId6"/></p:sldLst></p:custShow></p:custShowLst><p:defaultTextStyle>`, 1)
	x = strings.Replace(x, "</p:presentation>",
		`<p:extLst><p:ext uri="{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"><p14:sectionLst xmlns:p14="http://schemas.microsoft.com/office/powerpoint/2010/main"><p14:section name="S" id="{0}"><p14:sldIdLst><p14:sldId id="256"/></p14:sldIdLst></p14:section></p14:sectionLst></p:ext></p:extLst></p:presentation>`, 1)
	tpl.Parts["ppt/presentation.xml"] = []byte(x)

	d, err := NewDeck(tpl, "")
	if err != nil {
		t.Fatal(err)
	}
	if cx, cy := d.SlideSize(); cx != 9144000 || cy != 6858000 {
		t.Errorf("slide size = %d x %d", cx, cy)
	}
	for name := range tpl.Parts {
		if strings.HasPrefix(name, "ppt/slides/") || strings.HasPrefix(name, "ppt/notesSlides/") || strings.HasPrefix(name, "ppt/media/") {
			t.Errorf("template part %s survived", name)
		}
	}
	s := d.AddSlide()
	s.SetXML([]byte(slideXML))
	s.SetNotes("note")
	d.AddFont("Other", SlotItalic, []byte("eot"))
	var buf bytes.Buffer
	if err := d.WriteZip(&buf); err != nil {
		t.Fatal(err)
	}
	if err := Validate(buf.Bytes()); err != nil {
		t.Fatalf("invalid package:\n%v", err)
	}
	p, _ := ReadPackage(buf.Bytes())
	pres := string(p.Parts["ppt/presentation.xml"])
	for _, gone := range []string{"custShowLst", "sectionLst", "<p:extLst>"} {
		if strings.Contains(pres, gone) {
			t.Errorf("%s was not removed", gone)
		}
	}
	if strings.Count(pres, "<p:sldId ") != 1 || strings.Count(pres, "<p:notesMasterId ") != 1 {
		t.Errorf("wrong id lists: %s", pres)
	}
	if strings.Count(pres, "<p:embeddedFont>") != 2 || strings.Count(pres, "<p:embeddedFontLst>") != 1 {
		t.Errorf("embedded fonts not merged: %s", pres)
	}
	if strings.Count(pres, "embedTrueTypeFonts") != 1 || !strings.Contains(pres, ` embedTrueTypeFonts="1"`) {
		t.Errorf("embedTrueTypeFonts not turned on: %s", pres[:200])
	}
	if p.Overrides["ppt/presentation.xml"] != CTPresentation {
		t.Error("main content type not forced to presentation")
	}
	// The template's notes master is reused, not duplicated.
	masters := 0
	for name := range p.Parts {
		if strings.HasPrefix(name, "ppt/notesMasters/") {
			masters++
		}
	}
	if masters != 1 {
		t.Errorf("notes masters = %d", masters)
	}
}

func TestLayoutChoice(t *testing.T) {
	mk := func() *Package {
		p := NewBase(12192000, 6858000, "")
		const master = "ppt/slideMasters/slideMaster1.xml"
		const title = "ppt/slideLayouts/slideLayout2.xml"
		p.AddPart(title, CTSlideLayout, []byte(XMLHeader+`<p:sldLayout`+nsDecl+` type="title"><p:cSld name="Title &amp; Content"><p:spTree>`+EmptySpTree+`</p:spTree></p:cSld></p:sldLayout>`))
		p.AddPartRel(title, RelSlideMaster, master)
		// List it first so that "first layout" is not the blank one.
		p.Rels[master] = append([]Rel{{ID: "rId9", Type: RelSlideLayout, Target: "../slideLayouts/slideLayout2.xml"}}, p.Rels[master]...)
		return p
	}
	d, err := NewDeck(mk(), "")
	if err != nil || d.layoutPath != "ppt/slideLayouts/slideLayout1.xml" {
		t.Errorf("default layout = %q, err %v", d.layoutPath, err)
	}
	d, err = NewDeck(mk(), "title & content")
	if err != nil || d.layoutPath != "ppt/slideLayouts/slideLayout2.xml" {
		t.Errorf("named layout = %q, err %v", d.layoutPath, err)
	}
	if _, err = NewDeck(mk(), "Nope"); err == nil || !strings.Contains(err.Error(), `"Blank"`) {
		t.Errorf("missing layout error = %v", err)
	}
}

func TestValidateCatchesProblems(t *testing.T) {
	mk := func(mutate func(*Package)) error {
		d, err := NewDeck(NewBase(12192000, 6858000, ""), "")
		if err != nil {
			t.Fatal(err)
		}
		d.AddSlide().SetXML([]byte(slideXML))
		var buf bytes.Buffer
		if err := d.WriteZip(&buf); err != nil {
			t.Fatal(err)
		}
		p, _ := ReadPackage(buf.Bytes())
		mutate(p)
		buf.Reset()
		p.WriteZip(&buf)
		return Validate(buf.Bytes())
	}
	const slide = "ppt/slides/slide1.xml"
	cases := map[string]func(*Package){
		"no content type": func(p *Package) { p.Parts["ppt/media/blob.bin"] = []byte("x") },
		"missing part":    func(p *Package) { p.AddRel(slide, RelImage, "../media/none.png", false) },
		"duplicate shape": func(p *Package) {
			p.Parts[slide] = []byte(strings.Replace(slideXML, "</p:spTree>", `<p:sp><p:nvSpPr><p:cNvPr id="1" name="x"/></p:nvSpPr></p:sp></p:spTree>`, 1))
		},
		"malformed XML": func(p *Package) { p.Parts[slide] = []byte("<p:sld>") },
		"undeclared": func(p *Package) {
			p.Parts[slide] = []byte(strings.Replace(slideXML, "<p:cSld>", `<p:cSld><a:blip r:embed="rId77"/>`, 1))
		},
		"duplicate rel ID": func(p *Package) { p.Rels[slide] = append(p.Rels[slide], p.Rels[slide][0]) },
		"duplicate slide": func(p *Package) {
			x := string(p.Parts["ppt/presentation.xml"])
			p.Parts["ppt/presentation.xml"] = []byte(strings.Replace(x, "</p:sldIdLst>", `<p:sldId id="256" r:id="rId6"/></p:sldIdLst>`, 1))
		},
	}
	for name, mutate := range cases {
		if err := mk(mutate); err == nil {
			t.Errorf("%s: not detected", name)
		}
	}
	if err := mk(func(*Package) {}); err != nil {
		t.Errorf("clean package rejected: %v", err)
	}
}

func TestTextKern(t *testing.T) {
	d, err := NewDeck(NewBase(12192000, 6858000, "Arial"), "")
	if err != nil {
		t.Fatal(err)
	}
	if k := d.TextKern(); k != 1200 {
		t.Errorf("base deck: kern %d, want 1200", k)
	}
	for _, c := range []struct {
		style string
		want  int64
	}{
		{`<a:defPPr><a:defRPr lang="en-US" kern="1000"/></a:defPPr><a:lvl1pPr marL="0"><a:defRPr sz="1800" kern="1400"/></a:lvl1pPr>`, 1400},
		{`<a:defPPr><a:defRPr kern="1000"/></a:defPPr><a:lvl1pPr marL="0"><a:defRPr sz="1800"/></a:lvl1pPr><a:lvl2pPr><a:defRPr kern="900"/></a:lvl2pPr>`, 1000},
		{`<a:lvl1pPr marL="0"><a:defRPr sz="1800"/></a:lvl1pPr><a:lvl2pPr><a:defRPr kern="900"/></a:lvl2pPr>`, 0},
	} {
		d.presXML = `<p:presentation><p:defaultTextStyle>` + c.style + `</p:defaultTextStyle></p:presentation>`
		if k := d.TextKern(); k != c.want {
			t.Errorf("%s: kern %d, want %d", c.style, k, c.want)
		}
	}
}
