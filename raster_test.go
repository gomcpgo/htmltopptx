// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

const fixtureRaster = "testdata/fixtures/raster.html"

// rasterCases lists every trigger in the raster fixture: the element id, the
// name of the raster node it must produce, the warning code and the reason.
// deco cases rasterize only the decoration; the element's text stays native.
var rasterCases = []struct {
	id, node, code, reason string
	deco                   bool // only the decoration is a picture
	under                  bool // captured with what is behind it
}{
	{"fx-filter", "fx-filter", "W_RASTER_EFFECT", "filter", false, false},
	{"fx-backdrop", "fx-backdrop", "W_RASTER_DECORATION", "backdrop-filter", true, true},
	{"fx-blend", "fx-blend", "W_RASTER_EFFECT", "mix-blend-mode", false, true},
	{"fx-mask", "fx-mask", "W_RASTER_EFFECT", "mask", false, false},
	{"fx-clip", "fx-clip", "W_RASTER_EFFECT", "clip-path", false, false},
	{"fx-skew", "fx-skew", "W_RASTER_EFFECT", "transform", false, false},
	{"fx-3d", "fx-3d", "W_RASTER_EFFECT", "transform", false, false},
	{"fx-scale", "fx-scale", "W_RASTER_EFFECT", "transform", false, false},
	{"el-canvas", "el-canvas", "W_RASTER_ELEMENT", "<canvas>", false, false},
	{"el-iframe", "el-iframe", "W_RASTER_ELEMENT", "<iframe>", false, false},
	{"el-input", "el-input", "W_RASTER_ELEMENT", "<input>", false, false},
	{"el-textarea", "el-textarea", "W_RASTER_ELEMENT", "<textarea>", false, false},
	{"el-select", "el-select", "W_RASTER_ELEMENT", "<select>", false, false},
	{"el-progress", "el-progress", "W_RASTER_ELEMENT", "<progress>", false, false},
	{"el-meter", "el-meter", "W_RASTER_ELEMENT", "<meter>", false, false},
	{"el-video", "el-video", "W_RASTER_ELEMENT", "<video>", false, false},
	{"el-object", "el-object", "W_RASTER_ELEMENT", "<object>", false, false},
	{"el-embed", "el-embed", "W_RASTER_ELEMENT", "<embed>", false, false},
	{"bg-radial", "background", "W_RASTER_DECORATION", "radial-gradient", false, false},
	{"dc-radial", "dc-radial", "W_RASTER_DECORATION", "radial-gradient", true, false},
	{"dc-conic", "dc-conic", "W_RASTER_DECORATION", "conic-gradient", true, false},
	{"dc-repeating", "dc-repeating", "W_RASTER_DECORATION", "repeating-linear-gradient", true, false},
	{"dc-layers", "dc-layers", "W_RASTER_DECORATION", "multiple background layers", true, false},
	{"dc-border-image", "dc-border-image", "W_RASTER_DECORATION", "border-image", true, false},
	{"dc-inset", "dc-inset", "W_RASTER_DECORATION", "inset shadow", true, false},
	{"cl-overflow", "cl-overflow", "W_RASTER_CLIP", "overflow clipping", false, false},
	{"ps-filter", "ps-filter-pb", "W_RASTER_EFFECT", "filter", false, false},
}

func TestRasterFixture(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureRaster)})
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

	rasters := map[string][]*scene.Node{}
	groups := map[string]*scene.Node{}
	for i := range deck.Slides {
		allNodes(deck.Slides[i].Nodes, func(n *scene.Node) {
			switch n.Kind {
			case scene.KindRaster:
				rasters[n.Name] = append(rasters[n.Name], n)
			case scene.KindGroup:
				groups[n.Name] = n
			}
		})
	}

	for _, tc := range rasterCases {
		t.Run(tc.id, func(t *testing.T) {
			ns := rasters[tc.node]
			if len(ns) != 1 {
				t.Fatalf("want one raster node %q, got %d", tc.node, len(ns))
			}
			n := ns[0]
			if n.RasterReason != tc.reason {
				t.Errorf("reason = %q, want %q", n.RasterReason, tc.reason)
			}
			if n.Image == nil || n.Image.Alt != "Rasterized: "+tc.reason {
				t.Errorf("alt text = %+v", n.Image)
			}
			checkRasterPNG(t, deck, n)

			msg := "rasterized: "
			if tc.under {
				msg = "rasterized with what is behind it: "
			}
			var found bool
			for _, w := range res.Warnings {
				if w.Code == tc.code && w.Message == msg+tc.reason && strings.HasSuffix(w.Element, "#"+tc.id) {
					found = true
				}
			}
			if !found {
				t.Errorf("no %s warning for #%s", tc.code, tc.id)
			}

			if tc.deco {
				// Only the decoration is a picture: the text is still a text node.
				g := groups[tc.id]
				if g == nil {
					t.Fatalf("no group for #%s", tc.id)
				}
				var text bool
				allNodes(g.Children, func(k *scene.Node) { text = text || (k.Text != nil && k.Kind == scene.KindText) })
				if !text {
					t.Errorf("#%s: text did not stay native", tc.id)
				}
			}
		})
	}

	// The <video> picture is the clip's current frame (solid magenta), not
	// an empty player box.
	if ns := rasters["el-video"]; len(ns) == 1 {
		if r, g, b := centrePixel(t, deck, ns[0]); r < 200 || g > 60 || b < 200 {
			t.Errorf("el-video: centre pixel is (%d,%d,%d), want the clip's magenta", r, g, b)
		}
	}

	// Two elements with the same short selector each get a warning, with
	// names that tell them apart.
	twins := map[string]bool{}
	for _, w := range res.Warnings {
		if w.Code == "W_RASTER_EFFECT" && strings.HasSuffix(w.Element, "div.twin") {
			twins[w.Element] = true
		}
	}
	if len(twins) != 2 || len(rasters["twin"]) != 2 {
		t.Errorf("twins: want 2 distinct warnings and 2 rasters, got %v and %d", twins, len(rasters["twin"]))
	}

	// A WebP picture and a WebP background are re-encoded, not rasterized.
	for _, id := range []string{"im-webp", "im-webp-bg"} {
		var ok bool
		for _, w := range res.Warnings {
			ok = ok || (w.Code == "W_IMAGE_REENCODED" && w.Element == id)
		}
		if !ok {
			t.Errorf("no W_IMAGE_REENCODED for %s", id)
		}
	}
	var webp, webpBg *scene.Node
	allNodes(deck.Slides[1].Nodes, func(n *scene.Node) {
		switch n.Name {
		case "im-webp":
			webp = n
		case "im-webp-bg":
			webpBg = n
		}
	})
	if webp == nil || webp.Kind != scene.KindImage || deck.Media[webp.Image.Media].Type != "png" {
		t.Errorf("WebP picture should be a PNG image node: %+v", webp)
	}
	if webpBg == nil || webpBg.Fill == nil || webpBg.Fill.Kind != scene.FillImage || deck.Media[webpBg.Fill.Image.Media].Type != "png" {
		t.Errorf("WebP background should be a PNG image fill: %+v", webpBg)
	}

	// Slide 3 holds look-alikes PowerPoint can draw: nothing there may be
	// rasterized.
	allNodes(deck.Slides[2].Nodes, func(n *scene.Node) {
		if n.Kind == scene.KindRaster {
			t.Errorf("slide 3: %s rasterized (%s)", n.Name, n.RasterReason)
		}
	})
	for _, w := range res.Warnings {
		if w.Slide == 3 && strings.HasPrefix(w.Code, "W_RASTER") {
			t.Errorf("slide 3: unexpected %s %s: %s", w.Code, w.Element, w.Message)
		}
	}
	var cover *scene.Node
	allNodes(deck.Slides[2].Nodes, func(n *scene.Node) {
		if n.Kind == scene.KindImage && n.Image != nil && strings.HasSuffix(n.Image.Src, "photo.png") && cover == nil {
			cover = n
		}
	})
	if cover == nil || cover.Image.Crop == [4]float64{} {
		t.Errorf("object-fit: cover in a clipping box should be a cropped picture: %+v", cover)
	}

	// Strict mode lists every trigger (re-encoded images included) instead
	// of rasterizing.
	var want int
	for _, w := range res.Warnings {
		if strings.HasPrefix(w.Code, "W_RASTER") || w.Code == "W_IMAGE_REENCODED" {
			want++
		}
	}
	strict := newConv(t, Options{FailOnRaster: true})
	_, _, err = strict.Extract(context.Background(), []Source{File(fixtureRaster)})
	var re *RasterizeRequiredError
	if !errors.As(err, &re) || len(re.Triggers) != want {
		t.Fatalf("strict: want RasterizeRequiredError with %d triggers, got %v", want, err)
	}
	if !strings.Contains(strings.Join(re.Triggers, "; "), "fx-3d: transform") {
		t.Errorf("strict: triggers %q lack fx-3d", re.Triggers)
	}
}

// centrePixel returns the 8-bit colour at the centre of a raster node's PNG.
func centrePixel(t *testing.T, deck *scene.Deck, n *scene.Node) (r, g, b uint8) {
	t.Helper()
	m := deck.Media[n.Image.Media]
	if m == nil {
		t.Fatalf("%s: missing media", n.Name)
	}
	img, err := png.Decode(bytes.NewReader(m.Data))
	if err != nil {
		t.Fatalf("%s: %v", n.Name, err)
	}
	bd := img.Bounds()
	cr, cg, cb, _ := img.At((bd.Min.X+bd.Max.X)/2, (bd.Min.Y+bd.Max.Y)/2).RGBA()
	return uint8(cr >> 8), uint8(cg >> 8), uint8(cb >> 8)
}

// checkRasterPNG checks that a raster node's picture is a PNG at the raster
// scale (2 by default) with something drawn in it.
func checkRasterPNG(t *testing.T, deck *scene.Deck, n *scene.Node) {
	t.Helper()
	m := deck.Media[n.Image.Media]
	if m == nil || m.Type != "png" {
		t.Fatalf("%s: missing PNG media", n.Name)
	}
	img, err := png.Decode(bytes.NewReader(m.Data))
	if err != nil {
		t.Fatalf("%s: %v", n.Name, err)
	}
	b := img.Bounds()
	if d := float64(b.Dx()) - 2*n.Box.W; d < -2 || d > 2 {
		t.Errorf("%s: PNG is %d px wide for a %.1f px box", n.Name, b.Dx(), n.Box.W)
	}
	if d := float64(b.Dy()) - 2*n.Box.H; d < -2 || d > 2 {
		t.Errorf("%s: PNG is %d px high for a %.1f px box", n.Name, b.Dy(), n.Box.H)
	}
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
				return
			}
		}
	}
	t.Errorf("%s: PNG is fully transparent", n.Name)
}

// mathDeck has equations in the shapes MathJax (CHTML, glyphs clipped one
// by one), KaTeX (positioned spans) and MathML produce, inline in a line of
// text and as display equations.
const mathDeck = `<!doctype html><html><head><style>
  body { margin: 0; font: 28px Arial; }
  mjx-c { display: inline-block; clip-path: inset(0 0 0 0); }
  mjx-container[display="true"] { display: block; text-align: center; margin: 20px 0; }
  .katex-display { display: block; text-align: center; }
  .katex .base { position: relative; display: inline-block; }
</style></head><body>
<section class="slide" style="width:1280px;height:720px;padding:40px;box-sizing:border-box">
  <p id="inline">Euler: <mjx-container id="mj-inline" class="MathJax" jax="CHTML"><mjx-math><mjx-c>e</mjx-c><mjx-c>i</mjx-c><mjx-c>&#x3C0;</mjx-c></mjx-math></mjx-container> = -1 holds.</p>
  <mjx-container id="mj-block" class="MathJax" jax="CHTML" display="true"><mjx-math><mjx-c>a</mjx-c><mjx-c>+</mjx-c><mjx-c>b</mjx-c></mjx-math></mjx-container>
  <span class="katex-display"><span id="kx" class="katex"><span class="base"><span style="position:relative;top:-4px">x</span><sup>2</sup></span></span></span>
  <math id="ml" display="block"><mfrac><mi>a</mi><mi>b</mi></mfrac></math>
</section></body></html>`

// TestMathOnePicturePerEquation checks that each equation becomes one
// picture with one warning, and that text around an inline equation stays
// editable, with the picture inside its line.
func TestMathOnePicturePerEquation(t *testing.T) {
	deck, res, err := shared(t).Extract(context.Background(), []Source{HTML([]byte(mathDeck), "")})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[0]
	if k := kinds(s); k[scene.KindRaster] != 4 {
		t.Errorf("rasters = %d, want 4 (one per equation)", k[scene.KindRaster])
	}
	for _, id := range []string{"mj-inline", "mj-block", "kx", "ml"} {
		n := nodeNamed(s, id, scene.KindRaster)
		if n == nil {
			t.Errorf("%s: no picture", id)
			continue
		}
		checkRasterPNG(t, deck, n)
		if w := warningFor(res, "W_RASTER_ELEMENT", id); w == nil {
			t.Errorf("%s: no W_RASTER_ELEMENT", id)
		}
	}
	if hasWarning(res, "W_RASTER_EFFECT") {
		t.Error("glyphs were rasterized one by one (W_RASTER_EFFECT)")
	}

	p := nodeNamed(s, "inline", scene.KindText)
	eq := nodeNamed(s, "mj-inline", scene.KindRaster)
	if p == nil || eq == nil {
		t.Fatalf("inline paragraph %v, equation %v", p, eq)
	}
	if txt := slideText(&scene.Slide{Nodes: []scene.Node{*p}}); !strings.Contains(txt, "Euler:") || !strings.Contains(txt, "holds.") {
		t.Errorf("inline paragraph text = %q", txt)
	}
	if eq.Box.Y < p.Box.Y-2 || eq.Box.Y+eq.Box.H > p.Box.Y+p.Box.H+2 || eq.Box.X < p.Box.X+50 {
		t.Errorf("inline equation %+v is not inside its line %+v", eq.Box, p.Box)
	}
}
