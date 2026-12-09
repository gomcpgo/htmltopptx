// SPDX-License-Identifier: Apache-2.0

package mapper

import (
	"math"
	"sort"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// gradientStep is the largest change, in 8-bit levels of any channel, between
// two neighbouring stops written by GradientStops.
const gradientStep = 12

// GradientStops returns the stops to write for the part [from, to] of a CSS
// linear gradient (stops sorted by Pos), mapped onto 0..1.
//
// CSS interpolates between stops in sRGB, with alpha premultiplied.
// PowerPoint does not: measured in PowerPoint 365, a red-to-blue ramp is
// (185, 0, 187) half way instead of (128, 0, 128), and lighter or darker
// elsewhere along an S-shaped curve. Extra stops sampled the CSS way keep
// every step within gradientStep levels; PowerPoint then follows Chrome's
// colours to within a level or two, whatever its own curve between them.
func GradientStops(stops []scene.Stop, from, to float64) []scene.Stop {
	if len(stops) == 0 || !(to > from) {
		return nil
	}
	// Pieces of the CSS gradient line: before the first stop and after the
	// last the colour is constant; a zero-length piece is a hard step.
	type piece struct {
		a, b   float64
		c0, c1 scene.RGBA
	}
	inf := math.Inf(1)
	pieces := []piece{{-inf, stops[0].Pos, stops[0].Color, stops[0].Color}}
	for i := 0; i+1 < len(stops); i++ {
		pieces = append(pieces, piece{stops[i].Pos, stops[i+1].Pos, stops[i].Color, stops[i+1].Color})
	}
	last := stops[len(stops)-1]
	pieces = append(pieces, piece{last.Pos, inf, last.Color, last.Color})

	var out []scene.Stop
	add := func(u float64, c scene.RGBA) {
		pos := clamp((u-from)/(to-from), 0, 1)
		if n := len(out); n > 0 && math.Abs(out[n-1].Pos-pos) < 1e-9 && out[n-1].Color == c {
			return
		}
		out = append(out, scene.Stop{Pos: pos, Color: c})
	}
	for _, p := range pieces {
		a, b := math.Max(p.a, from), math.Min(p.b, to)
		if b < a || (b == a && p.a != p.b) {
			continue
		}
		if p.a == p.b && (p.a <= from || p.a >= to) {
			continue // a step on the edge: the neighbouring piece has the colour that shows
		}
		at := func(u float64) scene.RGBA {
			if math.IsInf(p.a, 0) || math.IsInf(p.b, 0) || p.b <= p.a {
				return p.c0
			}
			return mixPremul(p.c0, p.c1, (u-p.a)/(p.b-p.a))
		}
		ca, cb := at(a), at(b)
		if p.b == p.a { // hard step: the colour changes at one point
			ca, cb = p.c0, p.c1
		}
		n := int(math.Ceil(colourDelta(ca, cb) / gradientStep))
		n = max(1, min(n, 32))
		add(a, ca)
		for k := 1; k < n; k++ {
			u := a + (b-a)*float64(k)/float64(n)
			add(u, at(u))
		}
		add(b, cb)
	}
	return out
}

// mixPremul interpolates two colours as CSS does: in sRGB, with alpha
// premultiplied.
func mixPremul(c0, c1 scene.RGBA, t float64) scene.RGBA {
	t = clamp(t, 0, 1)
	a := c0.A + (c1.A-c0.A)*t
	ch := func(x, y uint8) uint8 {
		if a <= 0 {
			return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t))
		}
		v := (float64(x)*c0.A + (float64(y)*c1.A-float64(x)*c0.A)*t) / a
		return uint8(math.Round(clamp(v, 0, 255)))
	}
	return scene.RGBA{R: ch(c0.R, c1.R), G: ch(c0.G, c1.G), B: ch(c0.B, c1.B), A: math.Round(a*1000) / 1000}
}

func colourDelta(a, b scene.RGBA) float64 {
	d := func(x, y uint8) float64 { return math.Abs(float64(x) - float64(y)) }
	return math.Max(math.Max(d(a.R, b.R), d(a.G, b.G)), math.Max(d(a.B, b.B), math.Abs(a.A-b.A)*255))
}

// gradFill writes a:gradFill for stops already mapped onto 0..1.
func gradFill(b *ooxml.Builder, stops []scene.Stop, cssAngle, opacity float64) {
	b.Open("a:gradFill", "rotWithShape", "1").Open("a:gsLst")
	for _, s := range stops {
		b.Open("a:gs", "pos", frac(s.Pos))
		colour(b, s.Color, opacity)
		b.Close("a:gs")
	}
	b.Close("a:gsLst")
	b.Empty("a:lin", "ang", itoa(GradientAngle(cssAngle)), "scaled", "0")
	b.Close("a:gradFill")
}

func sortedStops(f *scene.Fill) []scene.Stop {
	stops := append([]scene.Stop(nil), f.Stops...)
	sort.SliceStable(stops, func(i, j int) bool { return stops[i].Pos < stops[j].Pos })
	return stops
}

// TextGradientRange returns the part [from, to] of a CSS gradient line that
// PowerPoint must draw across one line of text. The page lays the gradient
// out on fillBox; PowerPoint lays a run's gradient out on the line the run
// sits on (measured in PowerPoint 365: from the start of the line's first
// character to the end of its last, trailing spaces excluded, and one line
// height tall; each line of a paragraph on its own), with the same angle and
// a CSS-like gradient length. ok is false when either box has no length
// along the gradient.
func TextGradientRange(cssAngle float64, fillBox, lineBox scene.Rect) (from, to float64, ok bool) {
	rad := cssAngle * math.Pi / 180
	dx, dy := math.Sin(rad), -math.Cos(rad)
	length := func(r scene.Rect) float64 { return math.Abs(r.W*dx) + math.Abs(r.H*dy) }
	lb, lp := length(fillBox), length(lineBox)
	if lb < 1e-6 || lp < 1e-6 {
		return 0, 0, false
	}
	off := (lineBox.X+lineBox.W/2-fillBox.X-fillBox.W/2)*dx + (lineBox.Y+lineBox.H/2-fillBox.Y-fillBox.H/2)*dy
	u := func(v float64) float64 { return ((v-0.5)*lp+off)/lb + 0.5 }
	return u(0), u(1), true
}

// textFill writes the fill of a run: its gradient when it has one that can
// be placed, else its colour.
func textFill(b *ooxml.Builder, r *scene.Run, opacity float64) {
	if f := r.Fill; f != nil && f.Kind == scene.FillLinear && len(f.Stops) >= 2 && r.FillBox != nil && r.LineBox != nil {
		if from, to, ok := TextGradientRange(f.Angle, *r.FillBox, *r.LineBox); ok {
			if stops := GradientStops(sortedStops(f), from, to); len(stops) >= 2 {
				gradFill(b, stops, f.Angle, opacity)
				return
			}
		}
	}
	solid(b, r.Color, opacity)
}
