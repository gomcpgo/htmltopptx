// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureTitles = "testdata/fixtures/titles.html"

// titleWant is the element expected as each slide's title ("" = none).
var titleWant = []string{"t-plain", "t-bar", "t-h2", "t-styled", "t-marked", "t-skip-h2", "", "", ""}

// titleNodes returns the nodes of a slide marked as its title.
func titleNodes(s *scene.Slide) []*scene.Node {
	var out []*scene.Node
	allNodes(s.Nodes, func(n *scene.Node) {
		if n.Role == scene.RoleTitle {
			out = append(out, n)
		}
	})
	return out
}

// slideXML returns the XML of every slide part of a .pptx, in order.
func slideXML(t *testing.T, data []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := 1; ; i++ {
		f, err := zr.Open(fmt.Sprintf("ppt/slides/slide%d.xml", i))
		if err != nil {
			return out
		}
		b, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
}

func TestTitlesFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureTitles)})
	if err != nil {
		t.Fatal(err)
	}
	if len(deck.Slides) != len(titleWant) {
		t.Fatalf("got %d slides, want %d", len(deck.Slides), len(titleWant))
	}
	for i, want := range titleWant {
		got := titleNodes(&deck.Slides[i])
		switch {
		case want == "" && len(got) != 0:
			t.Errorf("slide %d: want no title, got %q", i+1, got[0].Name)
		case want != "" && len(got) != 1:
			t.Errorf("slide %d: want title %q, got %d title nodes", i+1, want, len(got))
		case want != "" && !strings.HasPrefix(got[0].Name, want):
			t.Errorf("slide %d: want title %q, got %q", i+1, want, got[0].Name)
		case want != "" && got[0].Text == nil:
			t.Errorf("slide %d: title %q has no text", i+1, got[0].Name)
		}
	}
	if w := warningFor(res, "W_TITLE", "t-skewed"); w == nil || w.Slide != 9 {
		t.Errorf("want W_TITLE for the rasterized marked element on slide 9, got %+v", res.Warnings)
	}
	for _, w := range res.Warnings {
		if w.Code == "W_TITLE" && w.Slide != 9 {
			t.Errorf("unexpected %+v", w)
		}
	}

	var buf bytes.Buffer
	if err := Write(deck, &buf, WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	const ph = `<p:ph type="title"/>`
	for i, x := range slideXML(t, buf.Bytes()) {
		n := strings.Count(x, ph)
		if want := titleWant[i] != ""; n != map[bool]int{true: 1, false: 0}[want] {
			t.Errorf("slide %d: %d title placeholders", i+1, n)
			continue
		}
		if n == 0 {
			continue
		}
		// PowerPoint ignores a title placeholder inside a group.
		at := strings.Index(x, ph)
		if depth := strings.Count(x[:at], "<p:grpSp>") - strings.Count(x[:at], "</p:grpSp>"); depth != 0 {
			t.Errorf("slide %d: the title placeholder is inside a group", i+1)
		}
	}
}
