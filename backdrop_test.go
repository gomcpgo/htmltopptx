// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"image/png"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

// glassDeck is a "glass card": a translucent box with backdrop-filter over
// a gradient, holding a heading, a paragraph, a black box and a table.
const glassDeck = `<!doctype html><html><head><style>
  body { margin: 0; }
  #glass { background: rgba(255,255,255,.1); backdrop-filter: blur(16px); border: 1px solid rgba(255,255,255,.2);
    border-radius: 24px; padding: 32px; color: #fff; font: 24px Arial; }
</style></head><body>
<section class="slide" style="width:1280px;height:720px;box-sizing:border-box;padding:80px;background:linear-gradient(90deg,#0ea5e9,#a21caf)">
  <div id="glass">
    <h3>Reliability</h3>
    <p>99.99% availability SLO for core APIs.</p>
    <div id="dark" style="width:200px;height:60px;background:#000"></div>
    <table><tr><td>Region</td><td>Uptime</td></tr><tr><td>EU</td><td>99.99</td></tr></table>
  </div>
</section></body></html>`

func TestBackdropFilterKeepsContent(t *testing.T) {
	deck, res, err := shared(t).Extract(context.Background(), []Source{HTML([]byte(glassDeck), "")})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[0]

	// Only the card's decoration is a picture, captured with the backdrop.
	g := nodeNamed(s, "glass", scene.KindRaster)
	if g == nil || !strings.HasSuffix(g.RasterID, ":under-deco") {
		t.Fatalf("glass = %+v, want an under-deco picture", g)
	}
	if hasWarning(res, "W_RASTER_EFFECT") {
		t.Error("unexpected W_RASTER_EFFECT")
	}
	if w := warningFor(res, "W_RASTER_DECORATION", "glass"); w == nil || w.Message != "rasterized with what is behind it: backdrop-filter" {
		t.Errorf("W_RASTER_DECORATION = %+v", w)
	}

	// The content stays native.
	text := slideText(s)
	for _, want := range []string{"Reliability", "99.99% availability SLO for core APIs.", "Region"} {
		if !strings.Contains(text, want) {
			t.Errorf("slide text lacks %q:\n%s", want, text)
		}
	}
	var table bool
	allNodes(s.Nodes, func(n *scene.Node) { table = table || n.Kind == scene.KindTable })
	if !table {
		t.Error("the table is not a native table")
	}
	dark := nodeNamed(s, "dark", scene.KindShape)
	if dark == nil {
		t.Fatal("dark: no native shape")
	}

	// The picture holds the backdrop, and not the black box in front of it.
	img, err := png.Decode(bytes.NewReader(deck.Media[g.Image.Media].Data))
	if err != nil {
		t.Fatal(err)
	}
	k := float64(img.Bounds().Dx()) / g.Box.W
	at := func(x, y float64) (r, gr, b uint8) { // slide px
		cr, cg, cb, _ := img.At(int((x-g.Box.X)*k), int((y-g.Box.Y)*k)).RGBA()
		return uint8(cr >> 8), uint8(cg >> 8), uint8(cb >> 8)
	}
	if r, gr, b := at(g.Box.X+12, g.Box.Y+g.Box.H/2); r > 120 || b < 180 {
		t.Errorf("backdrop at the left edge = %d,%d,%d, want the blurred blue", r, gr, b)
	}
	if r, gr, b := at(dark.Box.X+dark.Box.W/2, dark.Box.Y+dark.Box.H/2); int(r)+int(gr)+int(b) < 150 {
		t.Errorf("under the black box = %d,%d,%d: the card's content is in the picture", r, gr, b)
	}
}
