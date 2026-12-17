// SPDX-License-Identifier: Apache-2.0

package brotli

import (
	"bytes"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The testdata/*.br files were made with the brotli command-line tool
// (version 1.2.1); the name says the input, the quality (-q) and the window
// bits (-w). The inputs are testdata/text.txt (English text and JavaScript),
// testdata/icon.ttf (a small TrueType font), mixed(), blocks() and random().

// random returns n bytes from a fixed xorshift sequence.
func random(n int) []byte {
	b := make([]byte, n)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return b
}

// mixed is random bytes, text, then the same random bytes again, so that
// the second copy is a match more than 64 KB back.
func mixed(text []byte) []byte {
	r := random(40000)
	return slices.Concat(r, text, r)
}

// blocks takes turns between text, random bytes and upper-case text, which
// makes the encoder switch between several block types.
func blocks(text []byte) []byte {
	r, up := random(2000), bytes.ToUpper(text)
	return slices.Concat(text, r, up, r, text, r, up)
}

type vector struct {
	name      string
	br, plain []byte
}

func vectors(t testing.TB) []vector {
	text, err := os.ReadFile("testdata/text.txt")
	if err != nil {
		t.Fatal(err)
	}
	icon, err := os.ReadFile("testdata/icon.ttf")
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string][]byte{"text": text, "icon": icon, "mixed": mixed(text), "blocks": blocks(text), "random": random(10000), "empty": {}}
	files, _ := filepath.Glob("testdata/*.br")
	if len(files) == 0 {
		t.Fatal("no test vectors")
	}
	var vs []vector
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".br")
		plain, ok := inputs[strings.Split(name, "-")[0]]
		if !ok {
			t.Fatalf("%s: unknown input", f)
		}
		br, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		vs = append(vs, vector{name, br, plain})
	}
	return vs
}

func TestDecode(t *testing.T) {
	for _, v := range vectors(t) {
		got, err := Decode(v.br, len(v.plain))
		if err != nil {
			t.Errorf("%s: %v", v.name, err)
			continue
		}
		if !bytes.Equal(got, v.plain) {
			i := 0
			for i < len(got) && i < len(v.plain) && got[i] == v.plain[i] {
				i++
			}
			t.Errorf("%s: output differs from byte %d (got %d bytes, want %d)", v.name, i, len(got), len(v.plain))
		}
	}
}

func TestDecodeInvalid(t *testing.T) {
	for _, v := range vectors(t) {
		if len(v.plain) > 0 {
			if _, err := Decode(v.br, len(v.plain)-1); err == nil {
				t.Errorf("%s: no error with a size one byte short", v.name)
			}
		}
		if _, err := Decode(v.br, len(v.plain)+1); err == nil {
			t.Errorf("%s: no error with a size one byte long", v.name)
		}
		for _, n := range []int{0, len(v.br) / 2, len(v.br) - 1} {
			if _, err := Decode(v.br[:n], len(v.plain)); err == nil {
				t.Errorf("%s: no error when cut to %d of %d bytes", v.name, n, len(v.br))
			}
		}
	}
}

// TestTables checks the tables taken from RFC 7932 against the lengths and
// CRC-32 values the RFC gives for them.
func TestTables(t *testing.T) {
	if n, c := len(dictionary), crc32.ChecksumIEEE(dictionary); n != 122784 || c != 0x5136cb04 {
		t.Errorf("dictionary: %d bytes, CRC %#x; want 122784, 0x5136cb04", n, c)
	}
	if n := doffset[24] + 24<<ndbits[24]; n != len(dictionary) {
		t.Errorf("dictionary size from ndbits = %d, want %d", n, len(dictionary))
	}
	for _, l := range []struct {
		name string
		t    [256]uint8
		crc  uint32
	}{{"lut0", lut0, 0x8e91efb7}, {"lut1", lut1, 0xd01a32f4}, {"lut2", lut2, 0x0dd7a0d6}} {
		if c := crc32.ChecksumIEEE(l.t[:]); c != l.crc {
			t.Errorf("%s: CRC %#x, want %#x", l.name, c, l.crc)
		}
	}
	var b []byte
	for _, tr := range transforms {
		b = append(append(b, tr.prefix...), 0, tr.kind)
		b = append(append(b, tr.suffix...), 0)
	}
	if n, c := len(b), crc32.ChecksumIEEE(b); n != 648 || c != 0x3d965f81 {
		t.Errorf("transforms: %d bytes, CRC %#x; want 648, 0x3d965f81", n, c)
	}
}

func FuzzDecode(f *testing.F) {
	for _, v := range vectors(f) {
		if len(v.br) < 1024 {
			f.Add(v.br, uint16(len(v.plain)))
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, size uint16) {
		Decode(b, int(size)) // must not panic
	})
}

// bitWriter writes bits least significant first, for hand-built streams.
type bitWriter struct {
	b []byte
	n int // bits written
}

func (w *bitWriter) put(v, n int) {
	for i := range n {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

func (w *bitWriter) bytes(p string) {
	w.n = (w.n + 7) &^ 7
	w.b = append(w.b, p...)
	w.n += 8 * len(p)
}

// TestHandBuilt covers what the brotli tool doesn't write: metadata
// meta-blocks and a 17-bit window.
func TestHandBuilt(t *testing.T) {
	build := func(wbits, reserved int) []byte {
		w := &bitWriter{}
		switch wbits {
		case 17:
			w.put(1, 1)
			w.put(0, 3)
			w.put(0, 3)
		case 0: // the one invalid pattern, 0010001
			w.put(1, 1)
			w.put(0, 3)
			w.put(1, 3)
		}
		// Metadata: ISLAST 0, MNIBBLES 0, reserved, MSKIPBYTES 1, MSKIPLEN 3.
		w.put(0, 1)
		w.put(3, 2)
		w.put(reserved, 1)
		w.put(1, 2)
		w.put(2, 8)
		w.bytes("xyz")
		// Uncompressed: ISLAST 0, MNIBBLES 4, MLEN 5, ISUNCOMPRESSED 1.
		w.put(0, 1)
		w.put(0, 2)
		w.put(4, 16)
		w.put(1, 1)
		w.bytes("hello")
		// ISLAST 1, ISLASTEMPTY 1.
		w.put(1, 1)
		w.put(1, 1)
		return w.b
	}
	if got, err := Decode(build(17, 0), 5); err != nil || string(got) != "hello" {
		t.Errorf("got %q, %v; want hello", got, err)
	}
	if _, err := Decode(build(17, 1), 5); err == nil {
		t.Error("no error with the reserved bit set")
	}
	if _, err := Decode(build(0, 0), 5); err == nil {
		t.Error("no error with the invalid window pattern")
	}
}

func TestTransforms(t *testing.T) {
	// The first word of length 4 is "time".
	for _, c := range []struct {
		t    int
		want string
	}{{0, "time"}, {9, "Time"}, {44, "TIME"}, {3, "ime"}, {12, "tim"}, {49, "timing "}, {73, " the time of the "}} {
		if got := string(word(4, 0, c.t)); got != c.want {
			t.Errorf("transform %d: %q, want %q", c.t, got, c.want)
		}
	}
	// Ferment on multi-byte characters changes the following byte.
	for _, c := range []struct{ in, want []byte }{
		{[]byte{0xd0, 0xb0}, []byte{0xd0, 0x90}},
		{[]byte{0xe0, 0xa4, 0x95}, []byte{0xe0, 0xa4, 0x90}},
		{[]byte{0xd0}, []byte{0xd0}},
	} {
		w := slices.Clone(c.in)
		for i := 0; i < len(w); {
			i += ferment(w, i)
		}
		if !bytes.Equal(w, c.want) {
			t.Errorf("ferment % x = % x, want % x", c.in, w, c.want)
		}
	}
}
