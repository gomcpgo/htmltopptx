// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureWrap = "testdata/fixtures/wrap.html"

func TestWrapFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureWrap)})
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

	paras := map[string]scene.Para{}
	boxes := map[string]scene.Rect{}
	allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
		if n.Text != nil && strings.HasPrefix(n.Name, "w-") {
			paras[n.Name] = n.Text.Paras[0]
			boxes[n.Name] = n.Box
		}
	})
	left := paras["w-left"]
	if left.Room == nil {
		t.Fatalf("#w-left: no room measured: %+v", left)
	}
	ch := left.Room.ShrinkPx / 2 // 2ch free on the first line
	if ch < 0.5*20 || ch > 0.7*20 {
		t.Fatalf("#w-left: shrink %.3f px is not 2ch of 20px monospace", left.Room.ShrinkPx)
	}
	check := func(id string, shrink, grow float64, lines ...string) {
		t.Helper()
		p, ok := paras[id]
		switch {
		case !ok:
			t.Errorf("#%s: no text", id)
		case p.Room == nil:
			t.Errorf("#%s: no room measured", id)
		case math.Abs(p.Room.ShrinkPx-shrink*ch) > 0.3 || math.Abs(p.Room.GrowPx-grow*ch) > 0.3:
			t.Errorf("#%s: room %+v, want shrink %gch, grow %gch (ch = %.3f px)", id, *p.Room, shrink, grow, ch)
		}
		if lines != nil && strings.Join(p.Lines, "|") != strings.Join(lines, "|") {
			t.Errorf("#%s: lines %q, want %q", id, p.Lines, lines)
		}
	}
	check("w-left", 2, 3, "aaaa bbbb", "cccc")
	check("w-just", 2, 3) // the stretched spaces of the first line are not free space
	check("w-center", 2, 3)
	check("w-right", 2, 3)
	check("w-deco", 2, 3) // padding and border are not part of the line
	check("w-hyphen", 1, 1, "aaaa bb-", "cc dd")
	check("w-break", 2, 0)
	check("w-tight", 1, 1)

	// w-tight: halfway between -1ch and +1ch is Chrome's own width, so the
	// text box is not widened by WrapSlack.
	xml := string(parts(t, buf.Bytes()).Parts["ppt/slides/slide1.xml"])
	m := regexp.MustCompile(`name="w-tight"[^>]*>.*?<a:ext cx="(\d+)"`).FindStringSubmatch(xml)
	if m == nil {
		t.Fatal("no text box named w-tight in slide 1")
	}
	cx, _ := strconv.ParseFloat(m[1], 64)
	if w := boxes["w-tight"].W * 9525; math.Abs(cx-w) > 0.1*9525 { // WrapSlack would add 2.4 px
		t.Errorf("#w-tight: text box is %.0f EMU wide, want Chrome's %.0f", cx, w)
	}
}

// An inline box whose content hangs down into the next line (as MathJax
// equations do) must not merge the two lines into one.
func TestWrapInlineBoxSpill(t *testing.T) {
	src := HTML([]byte(`<body style="margin:0"><div class="slide" style="width:1280px;height:720px;padding:40px">
<p id="spill" style="font:20px/30px Arial;width:300px;margin:0">One <span style="display:inline-block;vertical-align:top;width:20px;height:20px;background:#ccc"><i style="display:block;padding-top:30px;font-size:80px;line-height:20px">x</i></span> two three four five six seven eight</p>
</div></body>`), "")
	deck, _, err := shared(t).Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	var body *scene.TextBody
	allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
		if n.Name == "spill" && n.Text != nil {
			body = n.Text
		}
	})
	if body == nil {
		t.Fatal("no text named spill")
	}
	if body.SingleLine || len(body.Paras[0].Lines) != 2 {
		t.Errorf("singleLine = %v, lines %q, want two lines", body.SingleLine, body.Paras[0].Lines)
	}
}
