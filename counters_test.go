// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"context"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

// countersDeck uses counter(), counters() and quotes in ::before/::after:
// numbered circles, roman section numbers with a hidden element that must
// not count, nested outline numbers, nested quotes, author quotes, and one
// counter style that is not supported.
const countersDeck = `<!doctype html><html><head><style>
  body { margin: 0; font: 20px Arial; }
  .steps { list-style: none; counter-reset: step; margin: 0; }
  .steps li { counter-increment: step; display: flex; gap: 20px; margin-bottom: 10px; }
  .steps li::before { content: counter(step); flex: 0 0 44px; height: 44px; border-radius: 50%;
    background: #7c3aed; color: #fff; display: flex; align-items: center; justify-content: center; }
  .toc { counter-reset: sec; }
  .toc div { counter-increment: sec; }
  .toc div::before { content: counter(sec, upper-roman) ". "; }
  .gone { display: none; counter-increment: sec; }
  .nest { list-style: none; counter-reset: item; }
  .nest li { counter-increment: item; }
  .nest li::before { content: counters(item, ".") " "; }
  .custom { quotes: "<<" ">>" "<" ">"; }
  #odd::before { content: counter(sec, hebrew); }
</style></head><body>
<section class="slide" style="width:1280px;height:720px">
  <ol class="steps"><li id="st1">Validate input</li><li id="st2">Parameterise queries</li></ol>
  <div class="toc"><div id="s1">Intro</div><span class="gone"></span><div id="s2">Body</div></div>
  <ol class="nest"><li>One<ol class="nest"><li>Sub</li><li>Sub two</li></ol></li><li>Two</li></ol>
  <p>He said <q>hello <q>there</q></q>.</p>
  <p class="custom"><q>salut</q></p>
  <p id="odd">Odd</p>
</section></body></html>`

func TestPseudoCountersAndQuotes(t *testing.T) {
	deck, res, err := shared(t).Extract(context.Background(), []Source{HTML([]byte(countersDeck), "")})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[0]

	// The circles stay native shapes with their number.
	purple := scene.RGBA{R: 0x7c, G: 0x3a, B: 0xed, A: 1}
	for i, id := range []string{"st1-pb", "st2-pb"} {
		n := nodeNamed(s, id, scene.KindShape)
		if n == nil || n.Fill == nil || n.Fill.Color != purple {
			t.Errorf("%s: want a purple circle, got %+v", id, n)
			continue
		}
		want := string(rune('1' + i))
		if got := slideText(&scene.Slide{Nodes: []scene.Node{*n}}); strings.TrimSpace(got) != want {
			t.Errorf("%s text = %q, want %q", id, got, want)
		}
	}

	text := slideText(s)
	for _, want := range []string{
		"I. Intro", "II. Body", // the display:none span is not counted
		"1 One", "1.1 Sub", "1.2 Sub two", "2 Two",
		"He said \u201chello \u2018there\u2019\u201d.",
		"<<salut>>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("slide text lacks %q:\n%s", want, text)
		}
	}

	var dropped []string
	for _, w := range res.Warnings {
		if w.Code == "W_PSEUDO_CONTENT" {
			dropped = append(dropped, w.Element)
		}
	}
	if len(dropped) != 1 || !strings.Contains(dropped[0], "odd") {
		t.Errorf("W_PSEUDO_CONTENT on %q, want only #odd (unsupported counter style)", dropped)
	}
}
