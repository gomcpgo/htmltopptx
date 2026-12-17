// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomcpgo/htmltopptx/internal/browser"
	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// Integration tests need Chrome and are skipped when it is not installed.

const fixtureDeck = "testdata/fixtures/deck.html"

func needChrome(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test skipped in -short mode")
	}
	if _, err := browser.Find(""); err != nil {
		t.Skip("Chrome not found; skipping integration test")
	}
}

var (
	sharedOnce sync.Once
	sharedConv *Converter
	sharedErr  error
)

// shared returns a Converter with default options, reused across tests.
func shared(t *testing.T) *Converter {
	needChrome(t)
	sharedOnce.Do(func() { sharedConv, sharedErr = New(context.Background(), Options{}) })
	if sharedErr != nil {
		t.Fatalf("New: %v", sharedErr)
	}
	return sharedConv
}

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedConv != nil {
		sharedConv.Close()
	}
	os.Exit(code)
}

func newConv(t *testing.T, opts Options) *Converter {
	needChrome(t)
	c, err := New(context.Background(), opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func allNodes(nodes []scene.Node, fn func(*scene.Node)) {
	for i := range nodes {
		fn(&nodes[i])
		allNodes(nodes[i].Children, fn)
	}
}

func slideText(s *scene.Slide) string {
	var b strings.Builder
	add := func(tb *scene.TextBody) {
		if tb == nil {
			return
		}
		for _, p := range tb.Paras {
			for _, r := range p.Runs {
				b.WriteString(r.Text)
			}
			b.WriteString("\n")
		}
	}
	allNodes(s.Nodes, func(n *scene.Node) {
		add(n.Text)
		if n.Table != nil {
			for _, row := range n.Table.Rows {
				for c := range row.Cells {
					add(row.Cells[c].Text)
				}
			}
		}
	})
	return b.String()
}

func findRun(s *scene.Slide, text string) *scene.Run {
	var found *scene.Run
	allNodes(s.Nodes, func(n *scene.Node) {
		if n.Text == nil {
			return
		}
		for p := range n.Text.Paras {
			for r := range n.Text.Paras[p].Runs {
				if strings.TrimSpace(n.Text.Paras[p].Runs[r].Text) == text && found == nil {
					found = &n.Text.Paras[p].Runs[r]
				}
			}
		}
	})
	return found
}

func kinds(s *scene.Slide) map[scene.Kind]int {
	out := map[scene.Kind]int{}
	allNodes(s.Nodes, func(n *scene.Node) { out[n.Kind]++ })
	return out
}

func hasWarning(res *Result, code string) bool {
	for _, w := range res.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

func TestExtractFixtureDeck(t *testing.T) {
	c := shared(t)
	deck, res, err := c.Extract(context.Background(), []Source{File(fixtureDeck)})
	if err != nil {
		t.Fatal(err)
	}
	if err := deck.Validate(); err != nil {
		t.Fatalf("scene invalid: %v", err)
	}
	if len(deck.Slides) != 5 || res.Slides != 5 {
		t.Fatalf("slides = %d, want 5", len(deck.Slides))
	}
	if res.Rasterized != 2 {
		t.Errorf("Rasterized = %d, want 2 (radial gradient, filter)", res.Rasterized)
	}
	for _, code := range []string{"W_RASTER_DECORATION", "W_RASTER_EFFECT", "W_SHADOW_APPROX"} {
		if !hasWarning(res, code) {
			t.Errorf("missing warning %s", code)
		}
	}

	// Slide 1: gradient background, notes, link, badge merged into one shape.
	s1 := &deck.Slides[0]
	if s1.Background == nil || s1.Background.Kind != scene.FillLinear || len(s1.Background.Stops) != 2 || s1.Background.Angle != 135 {
		t.Errorf("slide 1 background = %+v, want 135deg linear gradient", s1.Background)
	}
	if s1.Notes != "Welcome everyone.\nSecond line of notes." {
		t.Errorf("notes = %q", s1.Notes)
	}
	if strings.Contains(slideText(s1), "Welcome everyone") {
		t.Error("notes leaked onto the slide")
	}
	if r := findRun(s1, "Read the docs"); r == nil || r.Link != "https://example.com/docs" {
		t.Errorf("link run = %+v", r)
	}
	var badge *scene.Node
	allNodes(s1.Nodes, func(n *scene.Node) {
		if n.Name == "badge" {
			badge = n
		}
	})
	if badge == nil || badge.Kind != scene.KindShape || badge.Text == nil || badge.Fill == nil || !badge.Text.SingleLine {
		t.Fatalf("badge should be one shape with text: %+v", badge)
	}
	if r := badge.Text.Paras[0].Runs[0]; r.Text != "New" || r.Caps != "all" || !r.Bold || r.LetterSpacingPx != 1 {
		t.Errorf("badge run = %+v (original text kept, caps=all)", r)
	}
	if badge.Radius[0] != 15 {
		t.Errorf("pill radius = %v, want clamped to 15", badge.Radius)
	}

	// Slide 2: inline formatting, button, rotation, per-side border, shadow.
	s2 := &deck.Slides[1]
	if r := findRun(s2, "DrawingML"); r == nil || !r.Bold {
		t.Errorf("bold run = %+v", r)
	}
	if r := findRun(s2, "runs"); r == nil || !r.Italic {
		t.Errorf("italic run = %+v", r)
	}
	if r := findRun(s2, "underline"); r == nil || !r.Underline {
		t.Errorf("underline run = %+v", r)
	}
	if r := findRun(s2, "2"); r == nil || r.Baseline != -25 {
		t.Errorf("subscript run = %+v", r)
	}
	var sawRot, sawSides, sawShadow, sawBtn, sawUnderbar bool
	allNodes(s2.Nodes, func(n *scene.Node) {
		switch n.Name {
		case "rot":
			sawRot = n.Rotate == 348 && n.Box.W == 160 && n.Box.H == 60 && n.Text != nil && n.Text.Anchor == "ctr"
		case "btn":
			sawBtn = n.Kind == scene.KindShape && n.Text != nil && n.Text.Anchor == "ctr" && n.Text.Paras[0].Align == "ctr"
		case "underbar-pa":
			sawUnderbar = n.Kind == scene.KindShape && n.Box.H == 4 // ::after bar
		}
		if n.Border != nil && n.Border.Sides != nil && n.Border.Sides[3].Width == 6 {
			sawSides = true
		}
		if n.Shadow != nil && n.Name == "card" {
			sawShadow = true
		}
	})
	if !sawRot || !sawSides || !sawShadow || !sawBtn || !sawUnderbar {
		t.Errorf("slide 2: rot=%v sides=%v shadow=%v btn=%v underbar=%v", sawRot, sawSides, sawShadow, sawBtn, sawUnderbar)
	}

	// Slide 3: lists become one text box each, with native bullets.
	s3 := &deck.Slides[2]
	var ul, ol *scene.Node
	allNodes(s3.Nodes, func(n *scene.Node) {
		switch n.Name {
		case "ul":
			ul = n
		case "ol":
			ol = n
		}
	})
	if ul == nil || len(ul.Text.Paras) != 5 {
		t.Fatalf("ul = %+v, want one text box with 5 paragraphs", ul)
	}
	if p := ul.Text.Paras[2]; p.Level != 1 || p.Bullet == nil || p.Bullet.Glyph != "◦" || p.MarginLeftPx != 80 {
		t.Errorf("nested item = %+v", p)
	}
	if ol == nil || ol.Text.Paras[0].Bullet == nil || ol.Text.Paras[0].Bullet.Scheme != "arabicPeriod" || ol.Text.Paras[0].Bullet.StartAt != 3 {
		t.Errorf("ol = %+v", ol)
	}
	// The hanging indent puts the marker where Chrome draws it. A disc is a
	// shape whose centre is ascent/2 + 6.6px before the text; at 22px that
	// gives about -20px with the glyph's half advance. A number ends at the
	// text: "3. " is about 24.5px wide in a 22px sans-serif.
	if in := ul.Text.Paras[0].IndentPx; in > -18.5 || in < -22.5 {
		t.Errorf("disc indent = %.2f, want about -20.4", in)
	}
	if in := ol.Text.Paras[0].IndentPx; in > -22 || in < -27 {
		t.Errorf("number indent = %.2f, want about -24.5", in)
	}
	if !strings.Contains(slideText(s3), "“") {
		t.Error("::before text content missing")
	}
	var wrapped *scene.Para
	allNodes(s3.Nodes, func(n *scene.Node) {
		if n.Text != nil && len(n.Text.Paras) == 1 && len(n.Text.Paras[0].Lines) == 3 {
			wrapped = &n.Text.Paras[0]
		}
	})
	if wrapped == nil {
		t.Error("wrapped paragraph should record Chrome's 3 lines")
	}

	// Slide 4: native table with spans.
	s4 := &deck.Slides[3]
	var tbl *scene.Table
	allNodes(s4.Nodes, func(n *scene.Node) {
		if n.Kind == scene.KindTable {
			tbl = n.Table
		}
	})
	if tbl == nil || len(tbl.Cols) != 4 || len(tbl.Rows) != 5 {
		t.Fatalf("table = %+v", tbl)
	}
	if c := tbl.Rows[2].Cells; c[1].ColSpan != 2 || !c[2].HMerge {
		t.Errorf("colspan cells = %+v", c[1:3])
	}
	if tbl.Rows[3].Cells[0].RowSpan != 2 || !tbl.Rows[4].Cells[0].VMerge {
		t.Error("rowspan not mapped")
	}
	if f := tbl.Rows[0].Cells[0].Fill; f == nil || f.Color != (scene.RGBA{R: 0x1e, G: 0x3a, B: 0x8a, A: 1}) {
		t.Errorf("header fill = %+v", f)
	}

	// Slide 5: pictures, SVG pictures, rasters, image fill.
	s5 := &deck.Slides[4]
	k := kinds(s5)
	if k[scene.KindImage] != 2 || k[scene.KindSVG] != 2 || k[scene.KindRaster] != 2 {
		t.Errorf("slide 5 kinds = %v, want 2 images, 2 svg, 2 rasters", k)
	}
	allNodes(s5.Nodes, func(n *scene.Node) {
		switch n.Name {
		case "avatar":
			if n.Shape != "ellipse" || n.Image.Crop[0] < 0.2 || n.Image.Alt != "Avatar" {
				t.Errorf("avatar = %+v %+v", n, n.Image)
			}
		case "glow":
			if n.Kind != scene.KindRaster || n.RasterReason != "radial-gradient" {
				t.Errorf("glow = %+v", n)
			}
		}
		if n.Fill != nil && n.Fill.Kind == scene.FillImage {
			if n.Text == nil || deck.Media[n.Fill.Image.Media] == nil {
				t.Errorf("image fill node = %+v", n)
			}
		}
	})
}

func TestConvertValidAndDeterministic(t *testing.T) {
	c := shared(t)
	var a, b bytes.Buffer
	res, err := c.Convert(context.Background(), []Source{File(fixtureDeck)}, &a)
	if err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(a.Bytes()); err != nil {
		t.Fatalf("package invalid: %v", err)
	}
	if res.Slides != 5 || len(res.Fonts) == 0 {
		t.Errorf("result = %+v", res)
	}
	if _, err := c.Convert(context.Background(), []Source{File(fixtureDeck)}, &b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("two conversions of the same input differ")
	}
}

func TestMultipleSourcesKeepOrder(t *testing.T) {
	c := shared(t)
	one := HTML([]byte(`<body style="margin:0"><h1>Alpha</h1></body>`), "")
	two := HTML([]byte(`<body style="margin:0"><div class="slide" style="width:1280px;height:720px"><p>Beta</p></div><div class="slide" style="width:1280px;height:720px"><p>Gamma</p></div></body>`), "")
	deck, res, err := c.Extract(context.Background(), []Source{one, two, one})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range deck.Slides {
		got = append(got, strings.TrimSpace(slideText(&deck.Slides[i])))
	}
	if strings.Join(got, ",") != "Alpha,Beta,Gamma,Alpha" || res.Slides != 4 {
		t.Errorf("slides = %v", got)
	}
	ids := map[string]bool{}
	for i := range deck.Slides {
		allNodes(deck.Slides[i].Nodes, func(n *scene.Node) {
			if ids[n.ID] {
				t.Errorf("duplicate node id %s", n.ID)
			}
			ids[n.ID] = true
		})
	}
}

func TestPageModeNoJavaScript(t *testing.T) {
	c := newConv(t, Options{DisableJavaScript: true})
	src := HTML([]byte(`<!doctype html><html><body style="margin:0;background:#0f172a;color:#fff"><h1>Static</h1><script>document.body.innerHTML='SCRIPT RAN'</script></body></html>`), "")
	deck, _, err := c.Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[0]
	if txt := slideText(s); !strings.Contains(txt, "Static") || strings.Contains(txt, "SCRIPT RAN") {
		t.Errorf("text = %q (page script must not run)", txt)
	}
	if s.Background == nil || s.Background.Color != (scene.RGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 1}) {
		t.Errorf("body background should become the slide background: %+v", s.Background)
	}
}

// hiddenDeck is a one-page slide app: every slide sits at the same spot and
// only the active one is displayed. Slides 3 and 4 are hidden the other ways
// such apps use. Slide 2 is transparent, with a multiply blend over the spot
// where slide 1 has a red box.
const hiddenDeck = `<!doctype html><html><head><style>
  html, body { margin: 0; background: #fff; }
  .deck { position: relative; width: 1280px; height: 720px; }
  .slide { position: absolute; inset: 0; display: none; flex-direction: column; justify-content: center; font: 40px Arial; }
  .slide.active, .slide.faded, .slide.invisible { display: flex; }
  .slide.faded { opacity: 0; }
  .slide.invisible { visibility: hidden; }
  .box { position: absolute; left: 100px; top: 100px; width: 200px; height: 200px; }
</style></head><body><div class="deck">
  <section class="slide active" style="background:#fff"><p>One</p><div class="box" style="background:#f00"></div></section>
  <section class="slide"><p>Two</p><div id="blend" class="box" style="background:#00f;mix-blend-mode:multiply"></div></section>
  <section class="slide faded"><p>Three</p></section>
  <section class="slide invisible"><p>Four</p></section>
</div></body></html>`

func TestHiddenSlides(t *testing.T) {
	src := HTML([]byte(hiddenDeck), "")

	t.Run("shown", func(t *testing.T) {
		deck, res, err := shared(t).Extract(context.Background(), []Source{src})
		if err != nil {
			t.Fatal(err)
		}
		if hasWarning(res, "W_SLIDE_HIDDEN") {
			t.Error("unexpected W_SLIDE_HIDDEN")
		}
		want := []string{"One", "Two", "Three", "Four"}
		if len(deck.Slides) != len(want) {
			t.Fatalf("got %d slides, want %d", len(deck.Slides), len(want))
		}
		for i, w := range want {
			if got := slideText(&deck.Slides[i]); !strings.Contains(got, w) {
				t.Errorf("slide %d text = %q, want %q", i+1, got, w)
			}
		}
		// Laid out like the visible slide (display: flex, centred), not as a block.
		allNodes(deck.Slides[1].Nodes, func(n *scene.Node) {
			if n.Text != nil && n.Box.Y < 300 {
				t.Errorf("slide 2 text at y=%g, want it centred like the visible slide", n.Box.Y)
			}
		})
		// The blend picture shows what is behind on its own slide (white),
		// not slide 1's red box stacked under it.
		blend := nodeNamed(&deck.Slides[1], "blend", scene.KindRaster)
		if blend == nil {
			t.Fatal("slide 2: no blend raster")
		}
		if r, g, b := centrePixel(t, deck, blend); r > 8 || g > 8 || b < 240 {
			t.Errorf("blend centre = %d,%d,%d, want blue (slide 1 must not be behind it)", r, g, b)
		}
	})

	t.Run("skipped", func(t *testing.T) {
		deck, res, err := newConv(t, Options{SkipHiddenSlides: true}).Extract(context.Background(), []Source{src})
		if err != nil {
			t.Fatal(err)
		}
		if len(deck.Slides) != 1 || !strings.Contains(slideText(&deck.Slides[0]), "One") {
			t.Fatalf("got %d slides, want only slide One", len(deck.Slides))
		}
		var hidden []string
		for _, w := range res.Warnings {
			if w.Code == "W_SLIDE_HIDDEN" {
				hidden = append(hidden, w.Message)
			}
		}
		want := []string{"display:none", "opacity:0", "visibility:hidden"}
		if len(hidden) != len(want) {
			t.Fatalf("W_SLIDE_HIDDEN = %q, want one for each of %q", hidden, want)
		}
		for i, w := range want {
			if !strings.Contains(hidden[i], w) {
				t.Errorf("warning %d = %q, want %s", i+1, hidden[i], w)
			}
		}
	})
}

// revealDeck imitates reveal.js: on screen it shows the current slide only,
// and with ?print-pdf it lays every slide and fragment step out as a
// .pdf-page, some time after the load event.
const revealDeck = `<!doctype html><html><head><style>
  html, body { margin: 0; font: 40px Arial; }
  .slides > section { position: absolute; top: 0; left: 0; width: 1280px; height: 720px; transform: translateX(100%); }
  .slides > section:first-child { transform: none; }
  .pdf-page { position: relative; width: 1280px; height: 720px; }
  .pdf-page > section { position: absolute; transform: none; }
  .fragment { opacity: 0; }
  .fragment.visible { opacity: 1; }
</style></head><body>
<div class="reveal slide"><div class="slides">
  <section><p>One</p></section>
  <section><p>Two</p><p class="fragment">Step</p></section>
  <section><p>Three</p></section>
</div></div>
<script>
  document.body.classList.add('reveal-viewport');
  window.Reveal = {};
  if (/print-pdf/.test(location.search)) {
    document.body.classList.add('loading-scroll-mode');
    addEventListener('load', () => setTimeout(() => {
      const slides = document.querySelector('.slides');
      for (const s of Array.from(slides.children)) {
        const pages = [s];
        const f = s.querySelector('.fragment');
        if (f) {
          const step = s.cloneNode(true);
          step.querySelector('.fragment').classList.add('visible');
          pages.push(step);
        }
        for (const p of pages) {
          const page = document.createElement('div');
          page.className = 'pdf-page';
          page.appendChild(p);
          slides.appendChild(page);
        }
      }
      document.body.classList.remove('loading-scroll-mode');
    }, 300));
  }
</script></body></html>`

func TestRevealPrintLayout(t *testing.T) {
	src := HTML([]byte(revealDeck), "")

	t.Run("detected", func(t *testing.T) {
		deck, res, err := shared(t).Extract(context.Background(), []Source{src})
		if err != nil {
			t.Fatal(err)
		}
		if !hasWarning(res, "W_REVEAL_PRINT") {
			t.Error("no W_REVEAL_PRINT")
		}
		want := []string{"One", "Two", "Two Step", "Three"}
		if len(deck.Slides) != len(want) {
			t.Fatalf("got %d slides, want %d", len(deck.Slides), len(want))
		}
		for i, w := range want {
			got := strings.Join(strings.Fields(slideText(&deck.Slides[i])), " ")
			if got != w {
				t.Errorf("slide %d text = %q, want %q", i+1, got, w)
			}
		}
	})

	t.Run("explicit selector", func(t *testing.T) {
		_, res, err := newConv(t, Options{SlideSelector: ".reveal .slides > section"}).Extract(context.Background(), []Source{src})
		if err != nil {
			t.Fatal(err)
		}
		if hasWarning(res, "W_REVEAL_PRINT") {
			t.Error("a selector that matches the slides must keep the page as it is")
		}
	})
}

func TestHTMLSourceBaseDir(t *testing.T) {
	c := shared(t)
	src := HTML([]byte(`<body style="margin:0"><img src="photo.png" width="160" height="90" alt="rel"></body>`), "testdata/fixtures")
	deck, _, err := c.Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	if k := kinds(&deck.Slides[0]); k[scene.KindImage] != 1 {
		t.Fatalf("relative image not resolved against baseDir: %v", k)
	}
	n := deck.Slides[0].Nodes[0]
	want, _ := os.ReadFile("testdata/fixtures/photo.png")
	if m := deck.Media[n.Image.Media]; m == nil || m.Type != "png" || !bytes.Equal(m.Data, want) {
		t.Error("image bytes should be embedded unchanged")
	}
}

func TestBlockNetwork(t *testing.T) {
	png, _ := os.ReadFile("testdata/fixtures/photo.png")
	var hits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		w.Write(png)
	}))
	defer srv.Close()
	html := []byte(`<body style="margin:0"><p>Text</p><img src="` + srv.URL + `/a.png" width="160" height="90"></body>`)

	open := shared(t)
	deck, _, err := open.Extract(context.Background(), []Source{HTML(html, "")})
	if err != nil {
		t.Fatal(err)
	}
	if kinds(&deck.Slides[0])[scene.KindImage] != 1 {
		t.Fatal("image should load when the network is allowed")
	}

	mu.Lock()
	hits = 0
	mu.Unlock()
	blocked := newConv(t, Options{BlockNetwork: true})
	deck, res, err := blocked.Extract(context.Background(), []Source{HTML(html, "")})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Errorf("server was contacted %d time(s) with BlockNetwork", hits)
	}
	if kinds(&deck.Slides[0])[scene.KindImage] != 0 || !hasWarning(res, "W_IMAGE_MISSING") {
		t.Errorf("blocked image should be dropped with a warning: %v %+v", kinds(&deck.Slides[0]), res.Warnings)
	}
}

// A web font from another origin, the way Google Fonts serves them, is
// captured and embedded.
func TestEmbedWebFont(t *testing.T) {
	woff2, err := os.ReadFile("internal/font/testdata/glyphs.woff2") // Test Sans Bold Italic
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "font/woff2")
		w.Write(woff2)
	}))
	defer srv.Close()
	html := []byte(`<style>@font-face { font-family: "Test Sans"; font-weight: 700; font-style: italic; src: url(` + srv.URL + `/sans.woff2) format("woff2") }</style>
<body style="margin:0"><p style="font: italic 700 40px 'Test Sans'">ABC</p></body>`)

	c := newConv(t, Options{EmbedFonts: true})
	var buf bytes.Buffer
	res, err := c.Convert(context.Background(), []Source{HTML(html, "")}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	var embedded bool
	for _, f := range res.Fonts {
		embedded = embedded || f.Family == "Test Sans" && f.Embedded
	}
	if !embedded {
		t.Errorf("Test Sans not embedded: fonts %+v, warnings %+v", res.Fonts, res.Warnings)
	}
}

func TestTypedErrors(t *testing.T) {
	c := shared(t)
	ctx := context.Background()

	var ne *NavigationError
	if _, _, err := c.Extract(ctx, []Source{File("testdata/does-not-exist.html")}); !errors.As(err, &ne) || ne.NetError == "" {
		t.Errorf("missing file: want NavigationError with a net error, got %v", err)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, _, err := c.Extract(ctx, []Source{URL(srv.URL + "/gone")}); !errors.As(err, &ne) || ne.Status != 404 {
		t.Errorf("HTTP 404: want NavigationError{Status:404}, got %v", err)
	}

	strict := newConv(t, Options{FailOnRaster: true})
	var re *RasterizeRequiredError
	if _, _, err := strict.Extract(ctx, []Source{File(fixtureDeck)}); !errors.As(err, &re) || len(re.Triggers) != 2 {
		t.Errorf("strict: want RasterizeRequiredError with 2 triggers, got %v", err)
	}

	slow := newConv(t, Options{Timeout: 3 * time.Second, WaitSelector: "#never"})
	var te *TimeoutError
	if _, _, err := slow.Extract(ctx, []Source{File(fixtureDeck)}); !errors.As(err, &te) || !strings.Contains(te.Stage, "#never") {
		t.Errorf("timeout: want TimeoutError naming the wait selector, got %v", err)
	}

	sel := newConv(t, Options{Mode: Selector, SlideSelector: ".nope"})
	if _, _, err := sel.Extract(ctx, []Source{File(fixtureDeck)}); err == nil || !strings.Contains(err.Error(), ".nope") {
		t.Errorf("forced selector mode with no match should fail, got %v", err)
	}

	var nf *ChromeNotFoundError
	if _, err := New(ctx, Options{ChromePath: filepath.Join(t.TempDir(), "no-chrome")}); !errors.As(err, &nf) {
		t.Errorf("want ChromeNotFoundError, got %v", err)
	}
}

func TestSizeMismatchScales(t *testing.T) {
	c := shared(t)
	src := HTML([]byte(`<body style="margin:0"><div class="slide" style="width:640px;height:360px;position:relative"><div id="box" style="position:absolute;left:100px;top:50px;width:200px;height:100px;background:#f00;font-size:20px">Hi</div></div></body>`), "")
	deck, res, err := c.Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(res, "W_SLIDE_SIZE_MISMATCH") {
		t.Error("missing W_SLIDE_SIZE_MISMATCH")
	}
	n := deck.Slides[0].Nodes[0]
	if n.Box != (scene.Rect{X: 200, Y: 100, W: 400, H: 200}) || n.Text.Paras[0].Runs[0].SizePx != 40 {
		t.Errorf("content should be scaled 2x: box=%+v size=%v", n.Box, n.Text.Paras[0].Runs[0].SizePx)
	}
}

func TestWaitExpr(t *testing.T) {
	c := newConv(t, Options{WaitExpr: "window.done === true"})
	src := HTML([]byte(`<body style="margin:0"><div id="out"></div><script>setTimeout(()=>{document.getElementById('out').textContent='Late content';window.done=true},300)</script></body>`), "")
	deck, _, err := c.Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(slideText(&deck.Slides[0]), "Late content") {
		t.Error("WaitExpr should wait for late content")
	}
}

func TestWebSocketTransport(t *testing.T) {
	needChrome(t)
	t.Setenv("HTMLTOPPTX_TRANSPORT", "ws")
	c, err := New(context.Background(), Options{})
	if err != nil {
		t.Fatalf("New over WebSocket: %v", err)
	}
	defer c.Close()
	deck, _, err := c.Extract(context.Background(), []Source{File(fixtureDeck)})
	if err != nil {
		t.Fatal(err)
	}
	if len(deck.Slides) != 5 {
		t.Errorf("slides = %d", len(deck.Slides))
	}
}

func TestConvertFileWithTemplateAndLines(t *testing.T) {
	needChrome(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "first.pptx")
	if _, err := ConvertFile(context.Background(), fixtureDeck, first, Options{}); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(dir, "second.pptx")
	res, err := ConvertFile(context.Background(), fixtureDeck, second, Options{Template: first, TextWrap: PreserveLines, NoGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(data); err != nil {
		t.Fatalf("templated package invalid: %v", err)
	}
	if res.Slides != 5 {
		t.Errorf("slides = %d", res.Slides)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

// TestModernCSSFixture covers modern CSS: oklch colors, grid, gradient text,
// rounded overflow clipping, attr() pseudo-elements and white-space: pre.
func TestModernCSSFixture(t *testing.T) {
	c := shared(t)
	var buf bytes.Buffer
	deck, res, err := c.Extract(context.Background(), []Source{File("testdata/fixtures/modern.html")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.finish(deck, res, &buf); err != nil {
		t.Fatal(err)
	}
	if err := ooxml.Validate(buf.Bytes()); err != nil {
		t.Fatalf("package invalid: %v", err)
	}
	if res.Rasterized != 1 || hasWarning(res, "W_TEXT_GRADIENT") {
		t.Errorf("want only the radial-gradient blob rasterized and no gradient-text warning: %+v", res)
	}
	// Gradient text keeps its gradient (background-clip: text).
	if r := findRun(&deck.Slides[0], "compounds"); r == nil || r.Fill == nil || r.Fill.Kind != scene.FillLinear || r.FillBox == nil || r.LineBox == nil {
		t.Errorf("gradient text run = %+v", r)
	}
	// oklch() background is converted to sRGB.
	if bg := deck.Slides[0].Background; bg == nil || bg.Kind != scene.FillSolid || bg.Color.A != 1 || bg.Color.B < bg.Color.R {
		t.Errorf("oklch background = %+v", bg)
	}
	s2 := &deck.Slides[1]
	var top, step, pre *scene.Node
	allNodes(s2.Nodes, func(n *scene.Node) {
		switch {
		case n.Name == "top" && top == nil:
			top = n
		case n.Name == "step-pb" && step == nil:
			step = n
		case n.Name == "pre":
			pre = n
		}
	})
	// The card header inherits the rounded corners of its overflow:hidden parent.
	if top == nil || top.Radius != [4]float64{20, 20, 0, 0} || top.Fill.Kind != scene.FillLinear || top.Text == nil || top.Text.Anchor != "b" {
		t.Errorf("tile header = %+v", top)
	}
	// ::before { content: attr(data-n) } becomes a circle with centered text.
	if step == nil || step.Shape != "ellipse" || step.Text == nil || step.Text.Paras[0].Runs[0].Text != "1" || step.Text.Anchor != "ctr" {
		t.Errorf("step number pseudo-element = %+v", step)
	}
	if pre == nil || pre.Text.Wrap || len(pre.Text.Paras[0].Runs) != 3 || !pre.Text.Paras[0].Runs[1].Break {
		t.Errorf("pre block should keep its line break: %+v", pre)
	}
	if !strings.Contains(slideText(s2), "computed") || findRun(s2, "HTML") == nil || findRun(s2, "HTML").Highlight == nil {
		t.Error("inline <code> and <mark> text should stay in the text flow")
	}
	// The <code> chip is drawn behind its text: it must come first in paint
	// order, or PowerPoint covers the word with the box.
	chip, text := -1, -1
	i := 0
	allNodes(s2.Nodes, func(n *scene.Node) {
		if n.Name == "code" && n.Kind == scene.KindShape && chip < 0 {
			chip = i
		}
		if n.Text != nil && text < 0 {
			for _, p := range n.Text.Paras {
				for _, r := range p.Runs {
					if r.Text == "computed" {
						text = i
					}
				}
			}
		}
		i++
	})
	if chip < 0 || text < 0 || chip > text {
		t.Errorf("inline code box at %d, its text at %d: the box must paint first", chip, text)
	}
}

func TestTallInlineGlyphLine(t *testing.T) {
	c := shared(t)
	deck, _, err := c.Extract(context.Background(), []Source{File("testdata/fixtures/deck.html")})
	if err != nil {
		t.Fatal(err)
	}
	// .quote::before is a 48px quote mark with line-height 1.5 inside 22px
	// text: Chrome grows the line box to 72px, and the paragraph must carry
	// that height (and the big run's metrics) instead of its own 33px.
	var para *scene.Para
	allNodes(deck.Slides[2].Nodes, func(n *scene.Node) {
		if n.Text == nil {
			return
		}
		for i := range n.Text.Paras {
			for _, r := range n.Text.Paras[i].Runs {
				if strings.Contains(r.Text, "Quoted text") {
					para = &n.Text.Paras[i]
				}
			}
		}
	})
	if para == nil {
		t.Fatal("quote paragraph not found")
	}
	if para.LineHeightPx < 70 || para.LineHeightPx > 74 || para.AscentPx < 35 {
		t.Errorf("quote line: lineHeight %.2f, ascent %.2f; want about 72 and the 48px run's ascent", para.LineHeightPx, para.AscentPx)
	}
}

func TestScriptFontsAndRTL(t *testing.T) {
	c := shared(t)
	src := HTML([]byte(`<!doctype html><html><head><meta charset="utf-8"></head><body style="margin:0;font:24px Arial, sans-serif">`+
		`<div class="slide" style="width:1280px;height:720px;padding:40px">`+
		`<p dir="rtl" style="width:600px">مرحبا بالعالم — עברית שלום</p>`+
		`<p lang="ja">日本語のテキスト and Latin</p>`+
		`<p>Latin only</p></div></body></html>`), "")
	deck, _, err := c.Extract(context.Background(), []Source{src})
	if err != nil {
		t.Fatal(err)
	}
	find := func(sub string) (*scene.Para, *scene.Run) {
		var p *scene.Para
		var r *scene.Run
		allNodes(deck.Slides[0].Nodes, func(n *scene.Node) {
			if n.Text == nil {
				return
			}
			for i := range n.Text.Paras {
				for j := range n.Text.Paras[i].Runs {
					if strings.Contains(n.Text.Paras[i].Runs[j].Text, sub) {
						p, r = &n.Text.Paras[i], &n.Text.Paras[i].Runs[j]
					}
				}
			}
		})
		if p == nil {
			t.Fatalf("%q not found", sub)
		}
		return p, r
	}
	p, r := find("עברית")
	if !p.RTL {
		t.Error("dir=rtl paragraph: RTL not set")
	}
	if r.CSFamily == "" {
		t.Error("Arabic/Hebrew run: no complex-script font")
	}
	_, r = find("日本語")
	// Windows and macOS ship CJK fonts; elsewhere there may be none to find.
	if r.EAFamily == "" && (runtime.GOOS == "windows" || runtime.GOOS == "darwin") {
		t.Error("Japanese run: no East Asian font")
	}
	if r.EAFamily != "" && strings.EqualFold(r.EAFamily, r.Family) {
		t.Errorf("Japanese run: East Asian font %q is the Latin family", r.EAFamily)
	}
	p, r = find("Latin only")
	if p.RTL || r.EAFamily != "" || r.CSFamily != "" {
		t.Errorf("Latin paragraph got script fonts or RTL: %+v %+v", p, r)
	}
}
