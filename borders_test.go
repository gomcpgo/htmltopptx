// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureBorders = "testdata/fixtures/borders.html"

func TestBordersFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureBorders)})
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

	nodes := map[string]*scene.Node{}
	allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
		if n.Border != nil || n.Text != nil {
			nodes[n.Name] = n
		}
	})
	uniform := func(id, dash string) {
		t.Helper()
		n := nodes[id]
		if n == nil || n.Border == nil || n.Border.Sides != nil || n.Border.Dash != dash {
			t.Errorf("#%s: want a uniform %s border, got %+v", id, dash, n)
		}
	}
	uniform("b-double", scene.DashDouble)
	uniform("b-thin-double", scene.DashSolid) // too thin for two lines
	uniform("b-dashed", scene.DashDash)
	uniform("b-dotted", scene.DashDot)
	uniform("b-dashed-round", scene.DashDash)
	if n := nodes["b-dotted-top"]; n == nil || n.Border == nil || n.Border.Sides == nil || n.Border.Sides[0].Dash != scene.DashDot {
		t.Errorf("#b-dotted-top: want a dotted top side, got %+v", n)
	}

	// Only groove has no native equivalent.
	for _, w := range res.Warnings {
		if w.Code == "W_BORDER_STYLE" && !strings.HasSuffix(w.Element, "#b-groove") {
			t.Errorf("unexpected %s %s: %s", w.Code, w.Element, w.Message)
		}
	}
	var groove bool
	for _, w := range res.Warnings {
		groove = groove || (w.Code == "W_BORDER_STYLE" && strings.HasSuffix(w.Element, "#b-groove"))
	}
	if !groove {
		t.Error("no W_BORDER_STYLE warning for groove")
	}

	x := string(parts(t, buf.Bytes()).Parts["ppt/slides/slide1.xml"])
	for _, s := range []string{
		`cmpd="dbl"`,
		`name="b-dashed border-top"`, `name="b-dotted border-left"`, `cap="rnd"`,
		`name="b-dotted-top border-top"`, `name="b-dashed-bottom border-bottom"`,
		`name="b-link"><a:hlinkClick r:id=`, // the whole block is the link
	} {
		if !strings.Contains(x, s) {
			t.Errorf("slide XML lacks %s", s)
		}
	}
	// Only the inline link is a run-level link (PowerPoint underlines those).
	if n := strings.Count(x, `<a:hlinkClick r:id="rId`); n != 2 {
		t.Errorf("want 2 hyperlinks (block shape, inline run), got %d", n)
	}
	if n := strings.Count(x, `<a:hlinkClick r:id="rId`) - strings.Count(x, `"/></p:cNvPr>`); n != 1 {
		t.Errorf("want 1 run-level hyperlink, got %d", n)
	}
}
