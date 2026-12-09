// SPDX-License-Identifier: Apache-2.0

package mapper

import (
	"math"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

var blue = scene.RGBA{B: 255, A: 1}

func TestGradientStopsFollowSRGB(t *testing.T) {
	stops := GradientStops([]scene.Stop{{Pos: 0, Color: red}, {Pos: 1, Color: blue}}, 0, 1)
	if len(stops) < 3 {
		t.Fatalf("got %d stops: %+v", len(stops), stops)
	}
	if stops[0] != (scene.Stop{Pos: 0, Color: red}) || stops[len(stops)-1] != (scene.Stop{Pos: 1, Color: blue}) {
		t.Errorf("ends = %+v, %+v", stops[0], stops[len(stops)-1])
	}
	for i, s := range stops {
		// CSS interpolates in sRGB: red falls as blue rises, linearly.
		if wantB := 255 * s.Pos; math.Abs(float64(s.Color.B)-wantB) > 0.5 || math.Abs(float64(s.Color.R)-(255-wantB)) > 0.5 {
			t.Errorf("stop %d at %.3f = %+v", i, s.Pos, s.Color)
		}
		if i > 0 && colourDelta(stops[i-1].Color, s.Color) > gradientStep {
			t.Errorf("step %d..%d is %.0f levels", i-1, i, colourDelta(stops[i-1].Color, s.Color))
		}
	}
	// Close colours need no extra stops.
	near := GradientStops([]scene.Stop{{Pos: 0, Color: red}, {Pos: 1, Color: scene.RGBA{R: 250, A: 1}}}, 0, 1)
	if len(near) != 2 {
		t.Errorf("near colours: %d stops", len(near))
	}
}

func TestGradientStopsRange(t *testing.T) {
	// A hard step at 50%: the right half of the gradient line is all blue,
	// the middle half has the step in its middle.
	css := []scene.Stop{{Pos: 0, Color: red}, {Pos: 0.5, Color: red}, {Pos: 0.5, Color: blue}, {Pos: 1, Color: blue}}
	right := GradientStops(css, 0.5, 1)
	for _, s := range right {
		if s.Color != blue {
			t.Errorf("right half: %+v", right)
			break
		}
	}
	mid := GradientStops(css, 0.25, 0.75)
	want := []scene.Stop{{Pos: 0, Color: red}, {Pos: 0.5, Color: red}, {Pos: 0.5, Color: blue}, {Pos: 1, Color: blue}}
	if len(mid) != len(want) {
		t.Fatalf("middle: %+v", mid)
	}
	for i := range want {
		if math.Abs(mid[i].Pos-want[i].Pos) > 1e-9 || mid[i].Color != want[i].Color {
			t.Errorf("middle stop %d = %+v, want %+v", i, mid[i], want[i])
		}
	}
	// Beyond the last stop the colour stays.
	if out := GradientStops(css, 1.5, 2); len(out) != 2 || out[0].Color != blue || out[1].Color != blue {
		t.Errorf("past the end: %+v", out)
	}
}

func TestTextGradientRange(t *testing.T) {
	box := scene.Rect{X: 100, Y: 0, W: 200, H: 40}
	for _, tc := range []struct {
		name     string
		angle    float64
		line     scene.Rect
		from, to float64
	}{
		{"same box", 90, box, 0, 1},
		{"right half", 90, scene.Rect{X: 200, Y: 0, W: 100, H: 40}, 0.5, 1},
		{"line wider than the word", 90, scene.Rect{X: 0, Y: 0, W: 400, H: 40}, -0.5, 1.5},
		{"right to left", 270, scene.Rect{X: 200, Y: 0, W: 100, H: 40}, 0, 0.5},
		{"top to bottom, second line", 180, scene.Rect{X: 100, Y: 20, W: 200, H: 20}, 0.5, 1},
	} {
		from, to, ok := TextGradientRange(tc.angle, box, tc.line)
		if !ok || math.Abs(from-tc.from) > 1e-9 || math.Abs(to-tc.to) > 1e-9 {
			t.Errorf("%s: got %g..%g (%v), want %g..%g", tc.name, from, to, ok, tc.from, tc.to)
		}
	}
	// 45°: the gradient line is (w + h) / √2 long for both boxes.
	from, to, _ := TextGradientRange(45, scene.Rect{W: 100, H: 100}, scene.Rect{W: 100, H: 100})
	if math.Abs(from) > 1e-9 || math.Abs(to-1) > 1e-9 {
		t.Errorf("45°: %g..%g", from, to)
	}
}

func TestGradientText(t *testing.T) {
	run := scene.Run{Text: "compounds", SizePx: 20, Color: red,
		Fill:    &scene.Fill{Kind: scene.FillLinear, Angle: 90, Stops: []scene.Stop{{Pos: 0, Color: red}, {Pos: 1, Color: blue}}},
		FillBox: &scene.Rect{X: 200, Y: 0, W: 100, H: 20},
		LineBox: &scene.Rect{X: 100, Y: 0, W: 200, H: 20},
	}
	x, _ := render(t, Options{}, scene.Node{Kind: scene.KindText, Box: scene.Rect{X: 100, W: 300, H: 20}, Text: textBody(true, run)})
	// The run is the right half of its line: PowerPoint stretches the
	// gradient over the whole line, so the left half of it is the first
	// stop's colour.
	want(t, x, `<a:rPr sz="1500" b="0" dirty="0"><a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="50000"><a:srgbClr val="FF0000"/></a:gs>`,
		`<a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="0" scaled="0"/></a:gradFill>`)

	// Without its boxes the run falls back to its colour.
	run.LineBox = nil
	x, _ = render(t, Options{}, scene.Node{Kind: scene.KindText, Box: scene.Rect{W: 300, H: 20}, Text: textBody(true, run)})
	want(t, x, `<a:rPr sz="1500" b="0" dirty="0"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>`)
	wantNot(t, x, "gradFill")
}

func TestShadowWithoutFillSparesText(t *testing.T) {
	x, _ := render(t, Options{K: 9525}, scene.Node{
		Kind: scene.KindShape, Name: "card", Box: scene.Rect{W: 200, H: 100},
		Border: &scene.Border{Width: 1, Color: black},
		Shadow: &scene.Shadow{OffsetY: 8, Blur: 24, Color: scene.RGBA{A: 0.35}},
		Text:   textBody(true, scene.Run{Text: "outer shadow", SizePx: 16, Color: black}),
	})
	// Two shapes in a group: the outline with the shadow, then the text
	// without any effect.
	if !strings.Contains(x, "<p:grpSp>") || strings.Count(x, "<p:sp>") != 2 {
		t.Fatalf("want a group of two shapes:\n%s", x)
	}
	deco := x[strings.Index(x, "<p:sp>"):strings.LastIndex(x, "<p:sp>")]
	text := x[strings.LastIndex(x, "<p:sp>"):]
	want(t, deco, "<a:outerShdw")
	wantNot(t, deco, "txBody")
	want(t, text, `txBox="1"`, "outer shadow")
	wantNot(t, text, "effectLst")
}
