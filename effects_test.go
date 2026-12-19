// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureEffects = "testdata/fixtures/effects.html"

// nodeNamed returns the first node of the given name and kind ("" = any).
func nodeNamed(s *scene.Slide, name string, kind scene.Kind) *scene.Node {
	var found *scene.Node
	allNodes(s.Nodes, func(n *scene.Node) {
		if found == nil && n.Name == name && (kind == "" || n.Kind == kind) {
			found = n
		}
	})
	return found
}

// gradientRuns returns the runs of a node that carry a gradient fill.
func gradientRuns(n *scene.Node) []scene.Run {
	var out []scene.Run
	if n == nil || n.Text == nil {
		return nil
	}
	for _, p := range n.Text.Paras {
		for _, r := range p.Runs {
			if r.Fill != nil {
				out = append(out, r)
			}
		}
	}
	return out
}

func near(c, want scene.RGBA, tol float64) bool {
	d := func(a, b uint8) float64 { return math.Abs(float64(a) - float64(b)) }
	return d(c.R, want.R) <= tol && d(c.G, want.G) <= tol && d(c.B, want.B) <= tol && math.Abs(c.A-want.A) < 0.01
}

func warningFor(res *Result, code, id string) *Warning {
	for i, w := range res.Warnings {
		if w.Code == code && strings.HasSuffix(w.Element, "#"+id) {
			return &res.Warnings[i]
		}
	}
	return nil
}

func TestEffectsFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureEffects)})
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
	if len(deck.Slides) != 4 {
		t.Fatalf("got %d slides, want 4", len(deck.Slides))
	}
	s1, s2, s3, s4 := &deck.Slides[0], &deck.Slides[1], &deck.Slides[2], &deck.Slides[3]

	t.Run("gradient text", func(t *testing.T) {
		// A word in the middle of a line: the gradient is sized to the word,
		// and the run knows its whole line (PowerPoint spreads a run's
		// gradient over the line).
		w := gradientRuns(nodeNamed(s1, "g-word", scene.KindText))
		if len(w) != 1 || w[0].Text != "compounds" || w[0].Fill.Angle != 90 {
			t.Fatalf("g-word gradient runs = %+v", w)
		}
		if fb, lb := w[0].FillBox, w[0].LineBox; fb.X <= lb.X || fb.X+fb.W >= lb.X+lb.W || fb.W < 200 {
			t.Errorf("g-word: fill box %+v should sit inside its line %+v", fb, lb)
		}
		// A block heading over two lines: one run per line, both sized to
		// the heading's box.
		b := gradientRuns(nodeNamed(s1, "g-block", scene.KindText))
		if len(b) != 2 || b[0].LineBox.Y >= b[1].LineBox.Y || *b[0].FillBox != *b[1].FillBox || b[0].Fill.Angle != 135 || len(b[0].Fill.Stops) != 3 {
			t.Fatalf("g-block gradient runs = %+v", b)
		}
		// An inline element broken over two lines: its pieces share one
		// strip as wide as both, the second piece's strip starting further left.
		in := gradientRuns(nodeNamed(s1, "g-inline", scene.KindText))
		if len(in) != 2 || math.Abs(in[0].FillBox.W-in[1].FillBox.W) > 0.01 || in[1].FillBox.X >= in[0].FillBox.X {
			t.Fatalf("g-inline gradient runs = %+v", in)
		}
		// The first piece runs from the strip's start to the end of line 1;
		// the second piece's strip starts that far left of line 2.
		first := in[0].LineBox.X + in[0].LineBox.W - in[0].FillBox.X
		if d := in[1].LineBox.X - in[1].FillBox.X; first < 50 || math.Abs(d-first) > 2 {
			t.Errorf("g-inline: second strip starts %.1f px before line 2, want %.1f", d, first)
		}
		// A tiled gradient cannot be drawn natively.
		if tl := gradientRuns(nodeNamed(s1, "g-tiled", scene.KindText)); len(tl) != 0 {
			t.Errorf("g-tiled should fall back to a colour: %+v", tl)
		}
		if warningFor(res, "W_TEXT_GRADIENT", "g-tiled-span") == nil {
			t.Error("no W_TEXT_GRADIENT for the tiled gradient")
		}
		for _, w := range res.Warnings {
			if w.Code == "W_TEXT_GRADIENT" && !strings.HasSuffix(w.Element, "#g-tiled-span") {
				t.Errorf("unexpected %v", w)
			}
		}
	})

	t.Run("opacity", func(t *testing.T) {
		// White text on #111 at 50%, on #e0f2fe: Chrome shows the text white
		// faded over the card, not faded over the faded fill.
		sh, tx := nodeNamed(s2, "op-own", scene.KindShape), nodeNamed(s2, "op-own", scene.KindText)
		if sh == nil || sh.Opacity != 0.5 || sh.Text != nil {
			t.Fatalf("op-own shape = %+v", sh)
		}
		if tx == nil || tx.Opacity != 1 || !near(tx.Text.Paras[0].Runs[0].Color, scene.RGBA{R: 240, G: 249, B: 255, A: 1}, 1) {
			t.Fatalf("op-own text = %+v", tx)
		}
		// The parent's fill under black text, both at 60%: #666.
		if tx := nodeNamed(s2, "op-parent", scene.KindText); tx == nil || tx.Opacity != 1 || !near(tx.Text.Paras[0].Runs[0].Color, scene.RGBA{R: 102, G: 102, B: 102, A: 1}, 1) {
			t.Errorf("op-parent text = %+v", tx)
		}
		// No fill under the text: PowerPoint's own opacity is right.
		if tx := nodeNamed(s2, "op-nofill", scene.KindText); tx == nil || tx.Opacity != 0.5 || tx.Text.Paras[0].Runs[0].Color != (scene.RGBA{A: 1}) {
			t.Errorf("op-nofill text = %+v", tx)
		}
		// A gradient behind: the colour cannot be worked out, so warn.
		if warningFor(res, "W_GROUP_OPACITY", "op-grad") == nil {
			t.Error("no W_GROUP_OPACITY for op-grad")
		}
		if w := warningFor(res, "W_GROUP_OPACITY", "op-own"); w != nil {
			t.Errorf("op-own was fixed but warned: %v", w)
		}
	})

	t.Run("shadow without a background", func(t *testing.T) {
		// On a plain card the box is filled with the card's colour, so
		// PowerPoint casts the shadow from the box.
		sh := nodeNamed(s2, "sh-solid", scene.KindShape)
		if sh == nil || sh.Shadow == nil || sh.Fill == nil || sh.Fill.Kind != scene.FillSolid || sh.Fill.Color != (scene.RGBA{R: 254, G: 243, B: 199, A: 1}) {
			t.Fatalf("sh-solid = %+v", sh)
		}
		// On a gradient the decoration becomes a picture; the text stays.
		r := nodeNamed(s2, "sh-grad", scene.KindRaster)
		if r == nil || r.RasterReason != "box-shadow on a box without a background" || nodeNamed(s2, "sh-grad", scene.KindText) == nil {
			t.Fatalf("sh-grad raster = %+v", r)
		}
		checkRasterPNG(t, deck, r)
	})

	t.Run("buttons", func(t *testing.T) {
		grey := func(v uint8) scene.RGBA { return scene.RGBA{R: v, G: v, B: v, A: 1} }
		for _, tc := range []struct {
			id           string
			fill, border scene.RGBA
			width        float64
			radius       float64
		}{
			// Chrome's own look for buttons the page did not style.
			{"btn-native", grey(239), grey(118), 1, 2.5},
			{"btn-padded", grey(239), grey(118), 1, 2.5},
			{"btn-disabled", grey(238), grey(208), 1, 2.5},
			// Any author background, radius or appearance: none turns it off.
			// The fill is then the ButtonFace system colour, which Chrome takes
			// from the OS (240 on Windows, 239 on macOS): fills may differ by 1.
			{"btn-author-bg", scene.RGBA{R: 59, G: 130, B: 246, A: 1}, grey(0), 2, 0},
			{"btn-radius", grey(240), grey(0), 2, 10.5},
			{"btn-none", grey(240), grey(0), 2, 0},
		} {
			n := nodeNamed(s3, tc.id, scene.KindShape)
			if n == nil || n.Fill == nil || n.Border == nil {
				t.Errorf("%s = %+v", tc.id, n)
				continue
			}
			if !near(n.Fill.Color, tc.fill, 1) || n.Border.Color != tc.border || n.Border.Width != tc.width || n.Radius[0] != tc.radius {
				t.Errorf("%s: fill %v border %v/%g radius %g; want %v %v/%g %g", tc.id, n.Fill.Color, n.Border.Color, n.Border.Width, n.Radius[0], tc.fill, tc.border, tc.width, tc.radius)
			}
			native := tc.width == 1
			if w := warningFor(res, "W_BORDER_STYLE", tc.id); (w != nil) == native {
				t.Errorf("%s: W_BORDER_STYLE = %v", tc.id, w)
			}
		}
	})

	t.Run("blend mode", func(t *testing.T) {
		// Captured with the orange card behind it: Chrome multiplies blue
		// (#3b82f6) with orange (#f59e0b). The red box that comes later in
		// the page and overlaps it is not in the picture.
		r := nodeNamed(s3, "fx-blend", scene.KindRaster)
		if r == nil || !strings.HasSuffix(r.RasterID, ":under") {
			t.Fatalf("fx-blend = %+v", r)
		}
		checkRasterPNG(t, deck, r)
		img, err := png.Decode(bytes.NewReader(deck.Media[r.Image.Media].Data))
		if err != nil {
			t.Fatal(err)
		}
		at := func(x, y float64) scene.RGBA { // slide px
			cr, cg, cb, _ := img.At(int((x-r.Box.X)*2), int((y-r.Box.Y)*2)).RGBA()
			return scene.RGBA{R: uint8(cr >> 8), G: uint8(cg >> 8), B: uint8(cb >> 8), A: 1}
		}
		olive := scene.RGBA{R: 57, G: 81, B: 11, A: 1}
		if c := at(150, 300); !near(c, olive, 4) {
			t.Errorf("blend colour %v, want %v", c, olive)
		}
		if c := at(270, 280); !near(c, olive, 4) {
			t.Errorf("under the later red box: %v, want %v", c, olive)
		}
	})

	// Slide 4 lies below the first viewport: what is behind is found by
	// hit-testing there too.
	pale := scene.RGBA{R: 240, G: 249, B: 255, A: 1} // white at 50% on #e0f2fe
	t.Run("opacity over a sibling", func(t *testing.T) {
		// The dark layer under the text is a positioned sibling, not an
		// ancestor.
		if tx := nodeNamed(s4, "op-sibling", scene.KindText); tx == nil || tx.Opacity != 1 || !near(tx.Text.Paras[0].Runs[0].Color, pale, 1) {
			t.Errorf("op-sibling text = %+v", tx)
		}
	})

	t.Run("opacity on a table", func(t *testing.T) {
		// The table is drawn at opacity 1: the cell fill carries the
		// opacity, the text the colour Chrome shows.
		tb := nodeNamed(s4, "op-table", scene.KindTable)
		if tb == nil || tb.Opacity != 1 {
			t.Fatalf("op-table = %+v", tb)
		}
		c := tb.Table.Rows[0].Cells[0]
		if c.Fill == nil || c.Fill.Color != (scene.RGBA{R: 17, G: 17, B: 17, A: 0.5}) {
			t.Errorf("cell fill = %+v", c.Fill)
		}
		if r := c.Text.Paras[0].Runs[0]; !near(r.Color, pale, 1) {
			t.Errorf("cell text colour = %v, want %v", r.Color, pale)
		}
	})

	t.Run("opacity on pseudo-element text", func(t *testing.T) {
		// The host's faded fill stays faded; the ::before text becomes its
		// own opaque node.
		if sh := nodeNamed(s4, "op-pseudo", scene.KindShape); sh == nil || sh.Opacity != 0.5 {
			t.Errorf("op-pseudo shape = %+v", sh)
		}
		tx := nodeNamed(s4, "op-pseudo-pbt", scene.KindText)
		if tx == nil || tx.Opacity != 1 || tx.Text.Paras[0].Runs[0].Text != "pseudo text" || !near(tx.Text.Paras[0].Runs[0].Color, pale, 1) {
			t.Errorf("op-pseudo-pbt = %+v", tx)
		}
	})

	t.Run("pseudo-element shadow without a background", func(t *testing.T) {
		// Nothing of the host under the ::after box: it is filled with the
		// card colour, so PowerPoint casts the shadow from the box.
		sh := nodeNamed(s4, "sh-pseudo-pa", scene.KindShape)
		if sh == nil || sh.Shadow == nil || sh.Fill == nil || sh.Fill.Color != (scene.RGBA{R: 254, G: 243, B: 199, A: 1}) {
			t.Errorf("sh-pseudo-pa = %+v", sh)
		}
		// Over the host's text a fill would hide it: the decoration is a
		// picture and the text stays native.
		r := nodeNamed(s4, "sh-pseudo-over-pa", scene.KindRaster)
		if r == nil || r.RasterReason != "box-shadow on a box without a background" {
			t.Fatalf("sh-pseudo-over-pa = %+v", r)
		}
		if !strings.Contains(slideText(s4), "over text") {
			t.Error("the host text is not native")
		}
		checkRasterPNG(t, deck, r)
	})

	t.Run("blend mode under an earlier element", func(t *testing.T) {
		// The red box comes first in the page but is stacked above the
		// blended box (z-index): it is not in the picture.
		r := nodeNamed(s4, "z-blend", scene.KindRaster)
		if r == nil || !strings.HasSuffix(r.RasterID, ":under") {
			t.Fatalf("z-blend = %+v", r)
		}
		img, err := png.Decode(bytes.NewReader(deck.Media[r.Image.Media].Data))
		if err != nil {
			t.Fatal(err)
		}
		k := float64(img.Bounds().Dx()) / r.Box.W
		cr, cg, cb, _ := img.At(int((120-r.Box.X)*k), int((380-r.Box.Y)*k)).RGBA()
		if c, olive := (scene.RGBA{R: uint8(cr >> 8), G: uint8(cg >> 8), B: uint8(cb >> 8), A: 1}), (scene.RGBA{R: 57, G: 81, B: 11, A: 1}); !near(c, olive, 4) {
			t.Errorf("under the red box: %v, want %v", c, olive)
		}
	})
}

// TestCompositingRepros checks the look-alikes on slide 3 of the raster
// fixture that PowerPoint used to draw differently from Chrome.
func TestCompositingRepros(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureRaster)})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[2]
	white := scene.RGBA{R: 255, G: 255, B: 255, A: 1}
	if n := nodeNamed(s, "nt-shadow", scene.KindShape); n == nil || n.Shadow == nil || n.Fill == nil || n.Fill.Color != white {
		t.Errorf("nt-shadow should be filled with the white behind it: %+v", n)
	}
	if n := nodeNamed(s, "nt-button", scene.KindShape); n == nil || n.Border == nil || n.Border.Width != 1 || hasWarning(res, "W_BORDER_STYLE") {
		t.Errorf("nt-button should have the native look: %+v", n)
	}
	if n := nodeNamed(s, "nt-opacity", scene.KindText); n == nil || n.Opacity != 1 || n.Text.Paras[0].Runs[0].Color != white {
		t.Errorf("nt-opacity text should be opaque white: %+v", n)
	}
}
