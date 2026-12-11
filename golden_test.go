// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gomcpgo/htmltopptx/scene"
)

// Golden files (testdata/golden):
//
//   - <fixture>.scene.json is the scene extracted from testdata/fixtures/<fixture>.html,
//     normalized so it holds no machine-specific paths or image bytes, plus
//     the warnings. TestGoldenScenes compares a fresh extraction with it. Layout
//     depends on the installed fonts, so it only runs on the OS that recorded
//     the file.
//   - <fixture>.xml.txt is every XML part the writer produces from that scene,
//     one tag per line. TestGoldenXML needs no browser and runs everywhere.
//
// After an intended change, regenerate both and review the diff:
//
//	go test -run Golden -update
var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

var goldenFixtures = []string{"deck", "modern", "raster", "borders", "text", "fonts", "wrap", "effects", "titles"}

const goldenDir = "testdata/golden"

// goldenScene is the content of a <fixture>.scene.json file.
type goldenScene struct {
	// Platform is the GOOS the scene was recorded on.
	Platform string          `json:"platform"`
	Warnings []Warning       `json:"warnings"`
	Scene    json.RawMessage `json:"scene"`
}

// Tolerance for numbers when comparing scenes, in the scene's own units
// (mostly CSS px): enough for sub-pixel layout noise, not for a real change.
const goldenTolerance = 0.05

func TestGoldenScenes(t *testing.T) {
	c := shared(t)
	for _, name := range goldenFixtures {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(goldenDir, name+".scene.json")
			var old goldenScene
			if !*update {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("%v (run with -update to create it)", err)
				}
				if err := json.Unmarshal(data, &old); err != nil {
					t.Fatal(err)
				}
				if old.Platform != runtime.GOOS {
					t.Skipf("recorded on %s; layout depends on the installed fonts", old.Platform)
				}
			}

			deck, res, err := c.Extract(context.Background(), []Source{File(filepath.Join("testdata", "fixtures", name+".html"))})
			if err != nil {
				t.Fatal(err)
			}
			got, err := normalizeScene(deck, res.Warnings)
			if err != nil {
				t.Fatal(err)
			}
			if *update {
				if err := os.MkdirAll(goldenDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}

			var a, b any
			if err := json.Unmarshal(got, &a); err != nil {
				t.Fatal(err)
			}
			want, _ := os.ReadFile(path)
			if err := json.Unmarshal(want, &b); err != nil {
				t.Fatal(err)
			}
			var diffs []string
			diffJSON("", a, b, &diffs)
			if len(diffs) > 0 {
				if len(diffs) > 25 {
					diffs = append(diffs[:25], fmt.Sprintf("... and %d more", len(diffs)-25))
				}
				t.Errorf("scene differs from %s (got / want):\n%s\nIf the change is intended, run: go test -run Golden -update", path, strings.Join(diffs, "\n"))
			}
		})
	}
}

func TestGoldenXML(t *testing.T) {
	for _, name := range goldenFixtures {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(goldenDir, name+".scene.json"))
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			var g goldenScene
			if err := json.Unmarshal(data, &g); err != nil {
				t.Fatal(err)
			}
			var deck scene.Deck
			if err := json.Unmarshal(g.Scene, &deck); err != nil {
				t.Fatal(err)
			}
			// The golden scene keeps no image bytes; the writer only needs
			// something distinct to store for each image.
			for key, m := range deck.Media {
				m.Data = []byte("placeholder " + key + " " + m.Type)
			}
			var buf bytes.Buffer
			if err := Write(&deck, &buf, WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			got, err := xmlDump(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(goldenDir, name+".xml.txt")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			if !bytes.Equal(got, want) {
				t.Errorf("writer output differs from %s at %s\nIf the change is intended, run: go test -run Golden -update", path, firstDiff(got, want))
			}
		})
	}
}

// normalizeScene turns an extracted deck into golden-file JSON: media keys
// (hashes of image bytes, which change with the browser's encoder) become
// m1, m2, ... in order of first use, image bytes and font files are dropped,
// data: URLs are cut after the media type, and file URLs lose the absolute
// directory.
func normalizeScene(deck *scene.Deck, warnings []Warning) ([]byte, error) {
	raw, err := json.Marshal(deck)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	media, _ := v["media"].(map[string]any)
	delete(v, "media")
	rename := map[string]string{}
	var walk func(x any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if s, ok := x[k].(string); ok && (k == "media" || k == "fallback") {
					if _, isMedia := media[s]; isMedia {
						if rename[s] == "" {
							rename[s] = fmt.Sprintf("m%d", len(rename)+1)
						}
						x[k] = rename[s]
					}
					continue
				}
				if s, ok := x[k].(string); ok && k == "src" && strings.HasPrefix(s, "data:") {
					if i := strings.IndexByte(s, ','); i > 0 {
						x[k] = s[:i] + ",…"
					}
					continue
				}
				walk(x[k])
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	out := map[string]any{}
	for old, nu := range rename {
		m, _ := media[old].(map[string]any)
		out[nu] = map[string]any{"type": m["type"]}
	}
	if len(out) > 0 {
		v["media"] = out
	}
	if fonts, ok := v["fonts"].([]any); ok {
		for _, f := range fonts {
			if f, ok := f.(map[string]any); ok {
				delete(f, "data")
			}
		}
	}
	sceneJSON, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if warnings == nil {
		warnings = []Warning{}
	}
	b, err := json.MarshalIndent(goldenScene{Platform: runtime.GOOS, Warnings: warnings, Scene: sceneJSON}, "", " ")
	if err != nil {
		return nil, err
	}
	b = scrubPaths(b)
	if bytes.Contains(b, []byte("file://")) {
		return nil, fmt.Errorf("golden scene still holds a file URL")
	}
	return append(b, '\n'), nil
}

// scrubPaths makes file URLs relative to testdata/fixtures, so golden files
// hold no machine-specific paths.
func scrubPaths(b []byte) []byte {
	dir, err := filepath.Abs(filepath.Join("testdata", "fixtures"))
	if err != nil {
		return b
	}
	dir = filepath.ToSlash(dir)
	for _, prefix := range []string{"file://" + dir + "/", "file:///" + dir + "/"} {
		b = bytes.ReplaceAll(b, []byte(prefix), nil)
	}
	return b
}

// diffJSON lists the differences between two decoded JSON values. Numbers
// match within goldenTolerance.
func diffJSON(path string, a, b any, out *[]string) {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			*out = append(*out, fmt.Sprintf("%s: %s / %s", path, short(a), short(b)))
			return
		}
		keys := map[string]bool{}
		for k := range av {
			keys[k] = true
		}
		for k := range bv {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			diffJSON(path+"."+k, av[k], bv[k], out)
		}
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			*out = append(*out, fmt.Sprintf("%s: %s / %s", path, short(a), short(b)))
			return
		}
		for i := range av {
			diffJSON(fmt.Sprintf("%s[%d]", path, i), av[i], bv[i], out)
		}
	case float64:
		bv, ok := b.(float64)
		if !ok || math.Abs(av-bv) > goldenTolerance {
			*out = append(*out, fmt.Sprintf("%s: %s / %s", path, short(a), short(b)))
		}
	default:
		if fmt.Sprint(a) != fmt.Sprint(b) || (a == nil) != (b == nil) {
			*out = append(*out, fmt.Sprintf("%s: %s / %s", path, short(a), short(b)))
		}
	}
}

func short(v any) string {
	if v == nil {
		return "(missing)"
	}
	b, _ := json.Marshal(v)
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
}

// xmlDump lists every part of a package: XML parts in full, one tag per line,
// and other parts by name only.
func xmlDump(pptx []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(pptx), int64(len(pptx)))
	if err != nil {
		return nil, err
	}
	files := append([]*zip.File(nil), zr.File...)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	var b bytes.Buffer
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".xml") && !strings.HasSuffix(f.Name, ".rels") {
			fmt.Fprintf(&b, "=== %s (binary)\n", f.Name)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		var part bytes.Buffer
		_, err = part.ReadFrom(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "=== %s\n", f.Name)
		b.Write(bytes.ReplaceAll(part.Bytes(), []byte("><"), []byte(">\n<")))
		b.WriteByte('\n')
	}
	return b.Bytes(), nil
}

// firstDiff describes where two dumps first differ.
func firstDiff(got, want []byte) string {
	g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	part := ""
	for i := 0; i < len(g) && i < len(w); i++ {
		if strings.HasPrefix(w[i], "=== ") {
			part = w[i][4:]
		}
		if g[i] != w[i] {
			return fmt.Sprintf("line %d (%s):\n  got:  %s\n  want: %s", i+1, part, g[i], w[i])
		}
	}
	return fmt.Sprintf("length: got %d lines, want %d", len(g), len(w))
}
