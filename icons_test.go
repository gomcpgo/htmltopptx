// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"context"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/font/fonttest"
	"github.com/gomcpgo/htmltopptx/scene"
)

// iconDeck uses a web icon font the ways icon libraries do: a code point in
// an inline-block's ::before (Font Awesome), an inline element with an
// inline-block ::before (Bootstrap Icons), a ligature word (Material
// Symbols), an icon in a decorated tile, a positioned ::before on a list
// item, and an inline ::before next to text. Then look-alikes that must
// stay text: a word in the icon font that is no ligature, and a Private Use
// Area character in a system font.
const iconDeck = `<!doctype html><html><head><style>
  @font-face { font-family: "H2P Icons"; src: url(data:font/ttf;base64,%s); }
  body { margin: 0; font: 32px Arial; }
  .ico { display: inline-block; font-family: "H2P Icons"; font-style: normal; line-height: 1; }
  .pua::before { content: "\e000"; }
  .bi::before { display: inline-block; font-family: "H2P Icons"; content: "\e000"; vertical-align: -.125em; }
  .ms { display: inline-block; font-family: "H2P Icons"; font-size: 40px; line-height: 1; }
  #tile { width: 80px; height: 80px; background: #ef4444; display: flex; align-items: center; justify-content: center; }
  #i4 { color: #2563eb; }
  .check { list-style: none; margin: 0; padding: 0; }
  .check li { position: relative; padding-left: 48px; }
  .check li::before { content: "\e000"; font-family: "H2P Icons"; position: absolute; left: 0; }
  #mixed::before { content: "\e000"; font-family: "H2P Icons"; }
</style></head><body>
<section class="slide" style="width:1280px;height:720px">
  <p id="fa"><i id="i1" class="ico pua"></i> Launch</p>
  <p id="bs"><i id="i2" class="bi"></i> Alarm</p>
  <p id="lig"><span id="i3" class="ms">star</span> Questions?</p>
  <div id="tile"><i id="i4" class="ico pua"></i></div>
  <ul class="check"><li id="li1">Exports</li></ul>
  <p id="mixed">Mixed</p>
  <p id="word" style="font-family:'H2P Icons'">rats</p>
  <p><span id="sys" style="display:inline-block">&#xE000;</span> system font</p>
</section></body></html>`

func TestIconFonts(t *testing.T) {
	html := strings.Replace(iconDeck, "%s", base64.StdEncoding.EncodeToString(fonttest.IconTTF("H2P Icons")), 1)
	deck, res, err := shared(t).Extract(context.Background(), []Source{HTML([]byte(html), "")})
	if err != nil {
		t.Fatal(err)
	}
	s := &deck.Slides[0]

	// Icons become pictures.
	for _, name := range []string{"i1", "i2", "i3", "i4", "li1-pb"} {
		if nodeNamed(s, name, scene.KindRaster) == nil {
			t.Errorf("%s: no picture", name)
		}
	}
	// Bootstrap's ::before sticks out of the inline <i>: the picture covers it.
	if n := nodeNamed(s, "i2", scene.KindRaster); n != nil && (n.Box.W < 30 || n.Box.H < 30) {
		t.Errorf("i2 picture is %gx%g, want the 32px icon", n.Box.W, n.Box.H)
	}
	// The picture holds the glyph; the tile stays a native shape.
	if n := nodeNamed(s, "i4", scene.KindRaster); n != nil {
		if r, g, b := centrePixel(t, deck, n); r > 60 || g > 120 || b < 200 {
			t.Errorf("i4 centre = %d,%d,%d, want the blue icon", r, g, b)
		}
	}
	if n := nodeNamed(s, "tile", scene.KindShape); n == nil || n.Fill == nil {
		t.Error("tile: want a native filled shape")
	}

	// The text stays text, and keeps room for the icons before it.
	text := slideText(s)
	for _, re := range []string{`\x{a0}+ ?Launch`, `\x{a0}+ ?Alarm`, `\x{a0}+ ?Questions\?`, `Exports`, "\uE000Mixed", `rats`} {
		if !regexp.MustCompile(re).MatchString(text) {
			t.Errorf("slide text lacks %q:\n%s", re, text)
		}
	}
	if n := nodeNamed(s, "sys", scene.KindText); n == nil || !strings.Contains(slideText(&scene.Slide{Nodes: []scene.Node{*n}}), "\uE000") {
		t.Error("sys: want the system-font character kept as text")
	}
	if strings.Contains(text, "star") {
		t.Errorf("ligature word kept as text:\n%s", text)
	}

	got := map[string]bool{}
	for _, w := range res.Warnings {
		if w.Code == "W_ICON_FONT" {
			got[w.Element] = true
		}
	}
	for _, want := range []string{"i#i1", "i#i2", "span#i3", "i#i4", "li#li1", "p#mixed"} {
		if !got[want] {
			t.Errorf("no W_ICON_FONT for %s; got %v", want, got)
		}
	}
	for _, not := range []string{"p#word", "span#sys"} {
		if got[not] {
			t.Errorf("unexpected W_ICON_FONT for %s", not)
		}
	}
}
