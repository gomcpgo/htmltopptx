// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// The smoke corpus (testdata/corpus) holds decks written the way generated
// slides usually are: one-page apps, viewport units, 1920x1080 slides,
// CSS counters, inline SVG charts, emoji. Each must convert and give a
// valid package. Its summary (slides, node kinds, titles, rasters and
// warnings) is kept in testdata/golden/corpus/<deck>.txt, so changes show
// up in review. The summary depends on the installed fonts and is only
// compared on the OS that recorded it; regenerate with
//
//	go test -run Corpus -update
const corpusDir = "testdata/corpus"

func TestCorpusSmoke(t *testing.T) {
	c := shared(t)
	decks, err := filepath.Glob(filepath.Join(corpusDir, "*.html"))
	if err != nil || len(decks) == 0 {
		t.Fatalf("no corpus decks: %v", err)
	}
	for _, path := range decks {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		t.Run(name, func(t *testing.T) {
			deck, res, err := c.Extract(context.Background(), []Source{File(path)})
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
			if len(deck.Slides) == 0 {
				t.Fatal("no slides")
			}

			got := corpusSummary(deck, res)
			golden := filepath.Join(goldenDir, "corpus", name+".txt")
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			data, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			want := strings.ReplaceAll(string(data), "\r\n", "\n")
			if p, _, _ := strings.Cut(want, "\n"); p != "platform "+runtime.GOOS {
				t.Skipf("summary recorded on %s; layout depends on the installed fonts", strings.TrimPrefix(p, "platform "))
			}
			if got != want {
				t.Errorf("summary changed (run with -update if intended):\n--- want\n%s--- got\n%s", want, got)
			}
		})
	}
}

// corpusSummary is a short, stable description of a converted deck.
func corpusSummary(deck *scene.Deck, res *Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "platform %s\n", runtime.GOOS)
	fmt.Fprintf(&b, "slides %d\n", len(deck.Slides))
	for i := range deck.Slides {
		kinds := map[string]int{}
		titles := 0
		allNodes(deck.Slides[i].Nodes, func(n *scene.Node) {
			kinds[string(n.Kind)]++
			if n.Role == scene.RoleTitle {
				titles++
			}
		})
		keys := make([]string, 0, len(kinds))
		for k := range kinds {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for j, k := range keys {
			parts[j] = fmt.Sprintf("%s=%d", k, kinds[k])
		}
		fmt.Fprintf(&b, "slide %d: %s titles=%d notes=%t\n", i+1, strings.Join(parts, " "), titles, deck.Slides[i].Notes != "")
	}
	fmt.Fprintf(&b, "rasterized %d\n", res.Rasterized)
	ws := make([]string, len(res.Warnings))
	for i, w := range res.Warnings {
		ws[i] = fmt.Sprintf("%s slide %d %s", w.Code, w.Slide, w.Element)
	}
	sort.Strings(ws)
	for _, w := range ws {
		fmt.Fprintf(&b, "warning %s\n", w)
	}
	return b.String()
}
