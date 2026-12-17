// SPDX-License-Identifier: Apache-2.0

package font

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The testdata fonts were made with fontTools: glyphs.ttf (short loca) and
// long.ttf (long loca, one side bearing that is not the glyph's xMin) hold
// empty, simple and composite glyphs, with instructions, an overlap flag, a
// stored bounding box that differs from the points, and point deltas for
// every WOFF2 coordinate encoding. glyphs.woff2 and long.woff2 transform
// glyf, loca and hmtx; glyphs-null.woff2 transforms nothing.
var woff2Files = []struct{ woff2, ttf string }{
	{"glyphs.woff2", "glyphs.ttf"},
	{"glyphs-null.woff2", "glyphs.ttf"},
	{"long.woff2", "long.ttf"},
}

func TestWOFF2(t *testing.T) {
	for _, c := range woff2Files {
		t.Run(c.woff2, func(t *testing.T) {
			src, err := os.ReadFile("testdata/" + c.woff2)
			if err != nil {
				t.Fatal(err)
			}
			ttf, err := os.ReadFile("testdata/" + c.ttf)
			if err != nil {
				t.Fatal(err)
			}
			f, err := Parse(src)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := Parse(ttf)
			if f.Family != "Test Sans" || f.Subfamily != want.Subfamily || f.Bold != want.Bold || f.Italic != want.Italic {
				t.Errorf("parsed %q %q bold %v italic %v", f.Family, f.Subfamily, f.Bold, f.Italic)
			}

			got, err := tables(f.Data)
			if err != nil {
				t.Fatal(err)
			}
			orig, _ := tables(ttf)
			if len(got) != len(orig) {
				t.Errorf("tables = %d, want %d", len(got), len(orig))
			}
			for tag, data := range orig {
				switch tag {
				case "glyf", "loca": // compared glyph by glyph below
				case "head": // checkSumAdjustment and flags bit 11 may differ
					g, w := bytes.Clone(got[tag]), bytes.Clone(data)
					for _, h := range [][]byte{g, w} {
						clear(h[8:12])
						h[16] &^= 0x08
					}
					if !bytes.Equal(g, w) {
						t.Errorf("head = %x, want %x", g, w)
					}
				default:
					if !bytes.Equal(got[tag], data) {
						t.Errorf("table %q differs", tag)
					}
				}
			}
			gotGlyphs, wantGlyphs := outlines(t, got), outlines(t, orig)
			if len(gotGlyphs) != len(wantGlyphs) {
				t.Fatalf("glyphs = %d, want %d", len(gotGlyphs), len(wantGlyphs))
			}
			for i := range wantGlyphs {
				if gotGlyphs[i] != wantGlyphs[i] {
					t.Errorf("glyph %d:\n got %.300s\nwant %.300s", i, gotGlyphs[i], wantGlyphs[i])
				}
			}

			// Table checksums and the whole-font checkSumAdjustment.
			n := int(be.Uint16(f.Data[4:]))
			for i := 0; i < n; i++ {
				rec := f.Data[12+16*i:]
				data := bytes.Clone(got[string(rec[:4])])
				if string(rec[:4]) == "head" {
					clear(data[8:12])
				}
				if sum := checksum(data); sum != be.Uint32(rec[4:]) {
					t.Errorf("table %q checksum %08x, recorded %08x", rec[:4], sum, be.Uint32(rec[4:]))
				}
			}
			if sum := checksum(f.Data); sum != 0xB1B0AFBA {
				t.Errorf("font checksum = %08x", sum)
			}
		})
	}
}

// outlines describes each glyph by what it draws, not by how it is encoded:
// bounding box, contour ends, instructions, and every point's on-curve and
// overlap bits with its absolute coordinates. Composite glyphs are kept as
// they are, without padding.
func outlines(t *testing.T, tabs map[string][]byte) []string {
	head, loca, glyf := tabs["head"], tabs["loca"], tabs["glyf"]
	long := be.Uint16(head[50:]) != 0
	var out []string
	for i := 0; i < int(be.Uint16(tabs["maxp"][4:])); i++ {
		var g []byte
		if long {
			g = glyf[be.Uint32(loca[4*i:]):be.Uint32(loca[4*i+4:])]
		} else {
			g = glyf[2*int(be.Uint16(loca[2*i:])) : 2*int(be.Uint16(loca[2*i+2:]))]
		}
		if len(g) == 0 {
			out = append(out, "empty")
			continue
		}
		nc := int(int16(be.Uint16(g)))
		if nc < 0 {
			out = append(out, fmt.Sprintf("composite %x", bytes.TrimRight(g, "\x00")))
			continue
		}
		p := 10 + 2*nc
		points := int(be.Uint16(g[p-2:])) + 1
		ni := int(be.Uint16(g[p:]))
		var b strings.Builder
		fmt.Fprintf(&b, "bbox %x ends %x instructions %x points", g[2:10], g[10:p], g[p+2:p+2+ni])
		p += 2 + ni
		var flags []byte
		for len(flags) < points {
			f := g[p]
			p++
			flags = append(flags, f)
			if f&0x08 != 0 {
				for r := g[p]; r > 0; r-- {
					flags = append(flags, f)
				}
				p++
			}
		}
		coords := func(short, same byte) []int {
			v, c := 0, make([]int, points)
			for i, f := range flags {
				switch {
				case f&short != 0 && f&same != 0:
					v += int(g[p])
					p++
				case f&short != 0:
					v -= int(g[p])
					p++
				case f&same == 0:
					v += int(int16(be.Uint16(g[p:])))
					p += 2
				}
				c[i] = v
			}
			return c
		}
		xs := coords(0x02, 0x10)
		ys := coords(0x04, 0x20)
		for i, f := range flags {
			fmt.Fprintf(&b, " %x:%d,%d", f&0x41, xs[i], ys[i])
		}
		out = append(out, b.String())
	}
	if len(out) < 13 {
		t.Fatalf("only %d glyphs", len(out))
	}
	return out
}

func TestWOFF2Invalid(t *testing.T) {
	for _, c := range woff2Files {
		src, err := os.ReadFile("testdata/" + c.woff2)
		if err != nil {
			t.Fatal(err)
		}
		for n := 12; n < len(src)-3; n++ { // the last bytes may be padding
			if _, err := Parse(src[:n]); err == nil {
				t.Errorf("%s cut to %d bytes: no error", c.woff2, n)
			}
		}
	}
	collection := append([]byte("wOF2ttcf"), make([]byte, 64)...)
	var u *UnsupportedError
	if _, err := Parse(collection); !errors.As(err, &u) || u.Format != "WOFF2 font collection" {
		t.Errorf("collection: err = %v", err)
	}
}

func FuzzWOFF2(f *testing.F) {
	for _, c := range woff2Files {
		src, err := os.ReadFile("testdata/" + c.woff2)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		Parse(data) // must not panic
	})
}
