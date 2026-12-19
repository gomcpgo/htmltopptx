// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureFonts = "testdata/fixtures/fonts.html"

func TestFontsFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureFonts)})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := c.finish(deck, res, &buf); err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(buf.Bytes()); err != nil {
		t.Fatalf("package invalid: %v", err)
	}

	runs := map[string]scene.Run{}
	allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
		if n.Text != nil && strings.HasPrefix(n.Name, "f-") {
			runs[n.Name] = n.Text.Paras[0].Runs[0]
		}
	})
	for id, r := range runs {
		if r.Family == "" || strings.HasPrefix(r.Family, "@") || strings.HasPrefix(r.Face, "@") {
			t.Errorf("#%s: unresolved font %q / %q", id, r.Family, r.Face)
		}
	}
	if runtime.GOOS != "windows" {
		return // the names below are the fonts that ship with Windows
	}
	check := func(id, family, face string) {
		t.Helper()
		if r, ok := runs[id]; !ok || r.Family != family || r.Face != face {
			t.Errorf("#%s: family %q, face %q; want %q, %q", id, r.Family, r.Face, family, face)
		}
	}
	check("f-helvetica", "Arial", "")
	check("f-courier", "Courier New", "")
	check("f-arial-900", "Arial", "Arial Black")
	check("f-arial-300", "Arial", "Arial") // Arial has no light face; Chrome drew the regular one
	check("f-segoe-300", "Segoe UI", "Segoe UI Light")
	check("f-segoe-600", "Segoe UI", "Segoe UI Semibold")
	check("f-segoe-700", "Segoe UI", "")
	check("f-serif", "Times New Roman", "")

	x := string(parts(t, buf.Bytes()).Parts["ppt/slides/slide1.xml"])
	for _, s := range []string{
		`b="0" dirty="0"><a:solidFill><a:srgbClr val="111111"/></a:solidFill><a:latin typeface="Arial Black"/>`,
		`b="0" dirty="0"><a:solidFill><a:srgbClr val="111111"/></a:solidFill><a:latin typeface="Segoe UI Semibold"/>`,
		`b="1" dirty="0"><a:solidFill><a:srgbClr val="111111"/></a:solidFill><a:latin typeface="Segoe UI"/>`,
	} {
		if !strings.Contains(x, s) {
			t.Errorf("slide XML lacks %s", s)
		}
	}
	if strings.Contains(x, `typeface="Helvetica"`) {
		t.Error("the Helvetica alias was written as the typeface")
	}
	for _, w := range res.Warnings {
		if w.Code == "W_FONT_WEIGHT" {
			t.Errorf("unexpected warning: %s", w.Message)
		}
	}
}

// TestWebFontDrawnWeight checks that a web font run carries the weight of
// the face Chrome drew, when the page loaded only some weights.
func TestWebFontDrawnWeight(t *testing.T) {
	woff2, err := os.ReadFile("internal/font/testdata/glyphs.woff2")
	if err != nil {
		t.Fatal(err)
	}
	src := "url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(woff2) + ") format(\"woff2\")"
	html := `<style>
@font-face { font-family: "Brand"; font-weight: 700; src: ` + src + ` }
@font-face { font-family: "Plain"; font-weight: 400; src: ` + src + ` }
@font-face { font-family: "Range"; font-weight: 100 900; src: ` + src + ` }
</style><body style="margin:0">
<h3 id="only-bold" style="font: normal 32px Brand">ABC</h3>
<p id="light" style="font: 300 32px Brand">ABC</p>
<p id="synthetic" style="font: 700 32px Plain">ABC</p>
<p id="range" style="font: 300 32px Range">ABC</p>
</body>`
	deck, _, err := shared(t).Extract(context.Background(), []Source{HTML([]byte(html), "")})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		weight int
	}{
		{"only-bold", 700}, // the only face, drawn for normal text
		{"light", 700},     // no lighter face: the nearest above
		{"synthetic", 700}, // Chrome makes the regular face bold
		{"range", 300},     // a variable face covers the weight
	} {
		n := nodeNamed(&deck.Slides[0], c.name, scene.KindText)
		if n == nil {
			t.Errorf("%s: no text node", c.name)
			continue
		}
		r := n.Text.Paras[0].Runs[0]
		if !r.WebFont || r.Weight != c.weight || r.Bold != (c.weight >= 600) {
			t.Errorf("%s: run family %q web %v weight %d bold %v, want weight %d", c.name, r.Family, r.WebFont, r.Weight, r.Bold, c.weight)
		}
	}
}
