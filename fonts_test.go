// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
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
