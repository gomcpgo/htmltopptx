// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureText = "testdata/fixtures/text.html"

func TestTextFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureText)})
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
	if len(deck.Slides) != 3 {
		t.Fatalf("got %d slides, want 3", len(deck.Slides))
	}

	// Tabs in <pre> stay tabs, and the paragraph carries CSS tab-size.
	tabs := map[string]float64{}
	allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
		if n.Text == nil || !strings.HasPrefix(n.Name, "t-") {
			return
		}
		var text strings.Builder
		for _, p := range n.Text.Paras {
			for _, r := range p.Runs {
				text.WriteString(r.Text)
			}
			if p.TabSizePx > 0 {
				tabs[n.Name] = p.TabSizePx
			}
		}
		if !strings.Contains(text.String(), "\t") {
			t.Errorf("#%s: tabs were not kept: %q", n.Name, text.String())
		}
	})
	for _, id := range []string{"t-eight", "t-four", "t-prop", "t-length"} {
		if tabs[id] <= 0 {
			t.Errorf("#%s: no tab size", id)
		}
	}
	if math.Abs(tabs["t-eight"]-2*tabs["t-four"]) > 0.01 {
		t.Errorf("tab-size 8 = %.3f px, tab-size 4 = %.3f px: want twice as wide", tabs["t-eight"], tabs["t-four"])
	}
	if math.Abs(tabs["t-length"]-120) > 0.01 {
		t.Errorf("tab-size: 120px = %.3f px", tabs["t-length"])
	}
	if math.Abs(tabs["t-prop"]-tabs["t-four"]) < 1 {
		t.Errorf("tab-size 4 in Arial (%.3f px) should differ from Courier New (%.3f px)", tabs["t-prop"], tabs["t-four"])
	}
	xml := string(parts(t, buf.Bytes()).Parts["ppt/slides/slide1.xml"])
	if got := strings.Count(xml, ` defTabSz="`); got < 4 {
		t.Errorf("slide 1 has %d paragraphs with defTabSz, want at least 4", got)
	}
	if !strings.Contains(xml, "a&#9;b&#9;c") {
		t.Error("slide 1 XML does not keep the tab characters")
	}

	// Notes read the same whether they are hidden or shown.
	const want = "First line\nsecond line\nafter a break\nA paragraph\nAnother paragraph\n  kept  spaces"
	for i, s := range deck.Slides[:2] {
		if s.Notes != want {
			t.Errorf("slide %d notes = %q, want %q", i+1, s.Notes, want)
		}
	}

	// Emoji get one W_EMOJI per element; text-presentation symbols do not.
	emoji := map[string]int{}
	for _, w := range res.Warnings {
		if w.Code != "W_EMOJI" {
			continue
		}
		if w.Slide != 3 {
			t.Errorf("W_EMOJI on slide %d: %+v", w.Slide, w)
		}
		emoji[w.Element]++
	}
	for _, id := range []string{"p#e-face", "p#e-vs16", "p#e-keycap", "p#e-flag", "p#e-pseudo", "td#e-cell"} {
		if emoji[id] != 1 {
			t.Errorf("%s: %d W_EMOJI warnings, want 1 (all: %v)", id, emoji[id], emoji)
		}
	}
	if len(emoji) != 6 {
		t.Errorf("W_EMOJI on %d elements, want 6: %v", len(emoji), emoji)
	}
}
