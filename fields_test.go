// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

func TestSlideNumberField(t *testing.T) {
	const html = `<p class="footer">Slide <span data-pptx-field="slidenum">3</span></p>`
	var buf bytes.Buffer
	res, err := shared(t).Convert(context.Background(), []Source{HTML([]byte(html), "")}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(res, "W_FIELD") {
		t.Fatalf("unexpected warning for plain text: %+v", res.Warnings)
	}
	x := slideXML(t, buf.Bytes())[0]
	if strings.Count(x, "<a:fld ") != 1 || !strings.Contains(x, `type="slidenum"`) ||
		!strings.Contains(x, "<a:t>3</a:t></a:fld>") || !strings.Contains(x, "<a:t>Slide </a:t></a:r>") {
		t.Error("want a slide number field with cached text 3 after the ordinary text")
	}
}

func TestIgnoredSlideNumberFields(t *testing.T) {
	const html = `<p id="mixed" data-pptx-field="slidenum">Slide <b>3</b></p>
		<p id="picture" data-pptx-field="slidenum" style="filter:blur(1px)">4</p>
		<p id="other" data-pptx-field="other">7</p>
		<pre id="split" data-pptx-field="slidenum">5
6</pre>`
	var buf bytes.Buffer
	res, err := shared(t).Convert(context.Background(), []Source{HTML([]byte(html), "")}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"mixed", "picture", "split", "other"} {
		if w := warningFor(res, "W_FIELD", id); w == nil || w.Slide != 1 {
			t.Errorf("want W_FIELD for %s on slide 1, got %+v", id, res.Warnings)
		}
	}
	x := slideXML(t, buf.Bytes())[0]
	if strings.Contains(x, "<a:fld ") || !strings.Contains(x, "<a:t>3</a:t>") || !strings.Contains(x, "<p:pic>") {
		t.Error("expected ordinary text and a picture, with no fields")
	}
}

func TestWriteSlideNumberFields(t *testing.T) {
	// A line break inside the cached value must not turn one field into two.
	var field scene.Run
	if err := json.Unmarshal([]byte(`{"text":"1 234","field":"slidenum","bold":true,"sizePx":16}`), &field); err != nil {
		t.Fatal(err)
	}
	body := &scene.TextBody{Wrap: true, Paras: []scene.Para{{
		Runs:  []scene.Run{field, {Text: " / "}, field},
		Lines: []string{"1", "234 / 1", "234"},
	}}}
	slide := scene.Slide{Nodes: []scene.Node{{Kind: scene.KindText, Box: scene.Rect{W: 60, H: 90}, Text: body}}}
	deck := &scene.Deck{Width: 1280, Height: 720, Slides: []scene.Slide{slide, slide}}
	opts := WriteOptions{TextWrap: PreserveLines}
	a, _ := writeBytes(t, deck, opts)
	b, _ := writeBytes(t, deck, opts)
	if !bytes.Equal(a, b) {
		t.Fatal("writing the same fields twice produced different files")
	}
	ids := make(map[string]bool)
	re := regexp.MustCompile(`<a:fld id="(\{[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}\})" type="slidenum">`)
	for i, x := range slideXML(t, a) {
		if strings.Count(x, "<a:t>1 234</a:t></a:fld>") != 2 || strings.Count(x, `<a:rPr sz="1200" b="1"`) != 2 {
			t.Errorf("slide %d: expected two intact bold slide number fields", i+1)
		}
		for _, match := range re.FindAllStringSubmatch(x, -1) {
			ids[match[1]] = true
		}
	}
	if len(ids) != 4 {
		t.Errorf("got %d distinct field IDs, want 4", len(ids))
	}
}

func TestWriteInvalidFields(t *testing.T) {
	// A scene can also come from JSON without going through the extractor.
	var p scene.Para
	if err := json.Unmarshal([]byte(`{"runs":[{"text":"5\n6","field":"slidenum"},{"text":"7","field":"other"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	body := &scene.TextBody{Paras: []scene.Para{p}}
	slide := scene.Slide{Nodes: []scene.Node{{Kind: scene.KindText, Box: scene.Rect{W: 80, H: 90}, Text: body}}}
	out, warnings := writeBytes(t, &scene.Deck{Width: 1280, Height: 720, Slides: []scene.Slide{slide}}, WriteOptions{})
	if len(warnings) != 2 || warnings[0].Code != "W_FIELD" || warnings[1].Code != "W_FIELD" {
		t.Errorf("want W_FIELD for each invalid field, got %v", warnings)
	}
	x := slideXML(t, out)[0]
	if strings.Contains(x, "<a:fld ") || strings.Count(x, "<a:r>") != 3 || !strings.Contains(x, "<a:br") {
		t.Error("want the original three text runs and line break")
	}
}
