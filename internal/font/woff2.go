// SPDX-License-Identifier: Apache-2.0

package font

import (
	"errors"
	"fmt"

	"github.com/gomcpgo/htmltopptx/internal/brotli"
)

// WOFF 2.0 (W3C Recommendation): a Brotli-compressed table stream, with the
// glyf, loca and hmtx tables optionally transformed. woff2ToSfnt undoes both.

var errWOFF2 = errors.New("font: invalid WOFF2 file")

// maxWOFF2 caps the decompressed table data, which is allocated up front.
const maxWOFF2 = 64 << 20

// knownTags is the "Known Table Tags" list, indexed by the low six bits of a
// table directory entry's flags (63 means the tag follows).
var knownTags = [63]string{
	"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post",
	"cvt ", "fpgm", "glyf", "loca", "prep", "CFF ", "VORG", "EBDT",
	"EBLC", "gasp", "hdmx", "kern", "LTSH", "PCLT", "VDMX", "vhea",
	"vmtx", "BASE", "GDEF", "GPOS", "GSUB", "EBSC", "JSTF", "MATH",
	"CBDT", "CBLC", "COLR", "CPAL", "SVG ", "sbix", "acnt", "avar",
	"bdat", "bloc", "bsln", "cvar", "fdsc", "feat", "fmtx", "fvar",
	"gvar", "hsty", "just", "lcar", "mort", "morx", "opbd", "prop",
	"trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

// stream reads big-endian values, panicking with errWOFF2 when it runs out.
type stream []byte

func (s *stream) take(n int) []byte {
	if n < 0 || n > len(*s) {
		panic(errWOFF2)
	}
	b := (*s)[:n:n]
	*s = (*s)[n:]
	return b
}

func (s *stream) u8() int  { return int(s.take(1)[0]) }
func (s *stream) u16() int { return int(be.Uint16(s.take(2))) }
func (s *stream) u32() int { return int(be.Uint32(s.take(4))) }

// u255 reads a 255UInt16.
func (s *stream) u255() int {
	switch c := s.u8(); c {
	case 253:
		return s.u16()
	case 254:
		return 506 + s.u8()
	case 255:
		return 253 + s.u8()
	default:
		return c
	}
}

// base128 reads a UIntBase128.
func (s *stream) base128() int {
	var v uint32
	for i := 0; i < 5; i++ {
		c := s.u8()
		if i == 0 && c == 0x80 || v&0xFE000000 != 0 {
			panic(errWOFF2)
		}
		v = v<<7 | uint32(c&0x7F)
		if c&0x80 == 0 {
			if v > maxWOFF2 {
				panic(errWOFF2)
			}
			return int(v)
		}
	}
	panic(errWOFF2)
}

// at returns b[off:off+n], panicking with errWOFF2 when it is out of range.
func at(b []byte, off, n int) []byte {
	s := stream(b)
	s.take(off)
	return s.take(n)
}

// woff2ToSfnt unpacks a WOFF2 file into an sfnt file.
func woff2ToSfnt(data []byte) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r != errWOFF2 {
				panic(r)
			}
			out, err = nil, errWOFF2
		}
	}()
	s := stream(data)
	s.take(4) // signature
	flavor := s.u32()
	if flavor == magicTTC {
		return nil, &UnsupportedError{Format: "WOFF2 font collection"}
	}
	s.take(4) // length
	n := s.u16()
	s.take(6) // reserved, totalSfntSize
	compressed := s.u32()
	s.take(24) // version, metadata and private data blocks

	type entry struct {
		tag         string
		length      int
		transformed bool
	}
	dir := make([]entry, n)
	total := 0
	for i := range dir {
		flags := s.u8()
		e := &dir[i]
		if flags&63 == 63 {
			e.tag = string(s.take(4))
		} else {
			e.tag = knownTags[flags&63]
		}
		e.length = s.base128()
		xf := flags >> 6
		ok := xf == 0
		e.transformed = xf != 0
		switch e.tag {
		case "glyf", "loca": // version 3 is the null transform
			ok, e.transformed = xf == 0 || xf == 3, xf == 0
		case "hmtx":
			ok = xf <= 1
		}
		if !ok {
			panic(errWOFF2)
		}
		if e.transformed {
			e.length = s.base128()
		}
		if total += e.length; total > maxWOFF2 {
			panic(errWOFF2)
		}
	}
	plain, err := brotli.Decode(s.take(compressed), total)
	if err != nil {
		return nil, fmt.Errorf("font: WOFF2: %w", err)
	}

	p := stream(plain)
	raw := map[string][]byte{}
	transformed := map[string]bool{}
	for _, e := range dir {
		if _, dup := raw[e.tag]; dup {
			panic(errWOFF2)
		}
		raw[e.tag] = p.take(e.length)
		transformed[e.tag] = e.transformed
	}
	if transformed["glyf"] != transformed["loca"] {
		panic(errWOFF2)
	}
	if transformed["glyf"] {
		raw["glyf"], raw["loca"] = glyfTable(raw["glyf"])
	}
	if transformed["hmtx"] {
		raw["hmtx"] = hmtxTable(raw)
	}

	// Table checksums, then the font's checkSumAdjustment (WOFF2 section 5).
	head := raw["head"]
	clear(at(head, 8, 4))
	tabs := make([]table, 0, len(raw))
	for tag, b := range raw {
		t := table{checksum: checksum(b), data: b}
		copy(t.tag[:], tag)
		tabs = append(tabs, t)
	}
	out = buildSfnt(uint32(flavor), tabs)
	adj := 0xB1B0AFBA - checksum(out)
	sfntTabs, _ := tables(out) // cannot fail: buildSfnt wrote it
	be.PutUint32(sfntTabs["head"][8:], adj)
	return out, nil
}

func checksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		sum += be.Uint32(w[:])
	}
	return sum
}

// glyfTable reverses the glyf transform (WOFF2 5.1 to 5.3) and returns the
// glyf and loca tables.
func glyfTable(b []byte) (glyf, loca []byte) {
	s := stream(b)
	s.take(2) // reserved
	options := s.u16()
	numGlyphs := s.u16()
	indexFormat := s.u16()
	var sizes [7]int
	for i := range sizes {
		sizes[i] = s.u32()
	}
	var sub [7]stream
	for i := range sub {
		sub[i] = stream(s.take(sizes[i]))
	}
	nContours, nPoints, flagS, glyphS, compS, bboxS, instrS := &sub[0], &sub[1], &sub[2], &sub[3], &sub[4], &sub[5], &sub[6]
	explicitBox := bboxS.take(4 * ((numGlyphs + 31) / 32))
	var overlap []byte
	if options&1 != 0 {
		overlap = s.take((numGlyphs + 7) / 8)
	}
	bit := func(m []byte, g int) bool { return m[g>>3]&(0x80>>(g&7)) != 0 }
	u16 := func(b []byte, v int) []byte { return append(b, byte(v>>8), byte(v)) }
	instructions := func(g []byte) []byte {
		n := glyphS.u255()
		return append(u16(g, n), instrS.take(n)...)
	}

	offsets := make([]int, numGlyphs+1)
	for g := 0; g < numGlyphs; g++ {
		offsets[g] = len(glyf)
		nc := int16(nContours.u16())
		explicit := bit(explicitBox, g)
		var glyph []byte
		switch {
		case nc == 0:
			if explicit {
				panic(errWOFF2)
			}
			continue
		case nc > 0:
			var points []byte
			glyph, points = simpleGlyph(int(nc), nPoints, flagS, glyphS, overlap != nil && bit(overlap, g))
			if explicit {
				copy(glyph[2:10], bboxS.take(8))
			}
			glyph = append(instructions(glyph), points...)
		case nc == -1:
			if !explicit {
				panic(errWOFF2)
			}
			glyph = append(u16(nil, 0xFFFF), bboxS.take(8)...)
			hasInstructions := false
			for more := true; more; {
				flags := compS.u16()
				n := 4 // glyph index, two byte arguments
				if flags&0x0001 != 0 {
					n = 6
				}
				switch {
				case flags&0x0008 != 0:
					n += 2
				case flags&0x0040 != 0:
					n += 4
				case flags&0x0080 != 0:
					n += 8
				}
				glyph = append(u16(glyph, flags), compS.take(n)...)
				hasInstructions = hasInstructions || flags&0x0100 != 0
				more = flags&0x0020 != 0
			}
			if hasInstructions {
				glyph = instructions(glyph)
			}
		default:
			panic(errWOFF2)
		}
		glyf = append(glyf, glyph...)
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
	}
	offsets[numGlyphs] = len(glyf)

	for _, o := range offsets {
		if indexFormat == 0 {
			if o > 0x1FFFE {
				panic(errWOFF2)
			}
			loca = u16(loca, o/2)
		} else {
			loca = append(loca, byte(o>>24), byte(o>>16), byte(o>>8), byte(o))
		}
	}
	return glyf, loca
}

// simpleGlyph rebuilds a simple glyph in two parts that go either side of
// its instructions: the header with endPtsOfContours, and the points (flags,
// then x and y coordinates).
func simpleGlyph(nc int, nPoints, flagS, glyphS *stream, overlap bool) (head, pts []byte) {
	ends := make([]int, nc)
	points := 0
	for i := range ends {
		points += nPoints.u255()
		ends[i] = points - 1
	}
	if points > 0xFFFF {
		panic(errWOFF2)
	}
	var fl, xs, ys []byte
	var x, y, xMin, yMin, xMax, yMax int
	last, repeat := -1, 0
	for i, f := range flagS.take(points) {
		dx, dy := triplet(int(f&0x7F), glyphS)
		x, y = x+dx, y+dy
		if i == 0 || x < xMin {
			xMin = x
		}
		if i == 0 || x > xMax {
			xMax = x
		}
		if i == 0 || y < yMin {
			yMin = y
		}
		if i == 0 || y > yMax {
			yMax = y
		}
		var flag byte
		if f&0x80 == 0 {
			flag |= 0x01 // on curve
		}
		if i == 0 && overlap {
			flag |= 0x40
		}
		flag, xs = coord(flag, xs, dx, 0x02, 0x10)
		flag, ys = coord(flag, ys, dy, 0x04, 0x20)
		if int(flag) == last && repeat < 255 {
			if repeat == 0 {
				fl[len(fl)-1] |= 0x08
				fl = append(fl, 0)
			}
			fl[len(fl)-1]++
			repeat++
		} else {
			fl = append(fl, flag)
			last, repeat = int(flag), 0
		}
	}

	head = make([]byte, 10+2*nc)
	be.PutUint16(head, uint16(nc))
	be.PutUint16(head[2:], uint16(xMin))
	be.PutUint16(head[4:], uint16(yMin))
	be.PutUint16(head[6:], uint16(xMax))
	be.PutUint16(head[8:], uint16(yMax))
	for i, e := range ends {
		be.PutUint16(head[10+2*i:], uint16(e))
	}
	return head, append(append(fl, xs...), ys...)
}

// coord appends one TrueType coordinate delta, setting its short-vector
// (short) and same-or-positive (same) flag bits.
func coord(flag byte, b []byte, d int, short, same byte) (byte, []byte) {
	switch {
	case d == 0:
		return flag | same, b
	case d > 0 && d < 256:
		return flag | short | same, append(b, byte(d))
	case d < 0 && d > -256:
		return flag | short, append(b, byte(-d))
	default:
		return flag, append(b, byte(d>>8), byte(d))
	}
}

// triplet decodes a point's coordinate deltas from the glyph stream (WOFF2
// 5.2). f is the flag byte without its on-curve bit.
func triplet(f int, s *stream) (dx, dy int) {
	sign := func(v int, positive bool) int {
		if positive {
			return v
		}
		return -v
	}
	switch {
	case f < 10:
		return 0, sign(256*(f>>1)+s.u8(), f&1 != 0)
	case f < 20:
		return sign(256*((f-10)>>1)+s.u8(), f&1 != 0), 0
	case f < 84: // a nibble each
		g, b := f-20, s.u8()
		return sign(1+16*(g>>4)+(b>>4), g&1 != 0), sign(1+16*((g&15)>>2)+(b&15), g&2 != 0)
	case f < 120: // a byte each
		g := f - 84
		return sign(1+256*(g/12)+s.u8(), g&1 != 0), sign(1+256*((g%12)>>2)+s.u8(), g&2 != 0)
	case f < 124: // 12 bits each
		g, b := f-120, s.take(3)
		return sign(int(b[0])<<4|int(b[1])>>4, g&1 != 0), sign(int(b[1]&15)<<8|int(b[2]), g&2 != 0)
	default:
		g := f - 124
		return sign(s.u16(), g&1 != 0), sign(s.u16(), g&2 != 0)
	}
}

// hmtxTable reverses the hmtx transform (WOFF2 5.4): side bearings left out
// of the stream are the glyphs' xMin.
func hmtxTable(raw map[string][]byte) []byte {
	numH := int(be.Uint16(at(raw["hhea"], 34, 2)))
	numGlyphs := int(be.Uint16(at(raw["maxp"], 4, 2)))
	long := be.Uint16(at(raw["head"], 50, 2)) != 0
	glyf, loca := raw["glyf"], raw["loca"]
	s := stream(raw["hmtx"])
	flags := s.u8()
	if flags&3 == 0 || flags&^3 != 0 {
		panic(errWOFF2)
	}
	advances := s.take(2 * numH)
	var lsb, mono []byte
	if flags&1 == 0 {
		lsb = s.take(2 * numH)
	}
	if flags&2 == 0 {
		mono = s.take(2 * (numGlyphs - numH))
	}
	xMin := func(g int) []byte {
		var start, end int
		if long {
			start, end = int(be.Uint32(at(loca, 4*g, 4))), int(be.Uint32(at(loca, 4*g+4, 4)))
		} else {
			start, end = 2*int(be.Uint16(at(loca, 2*g, 2))), 2*int(be.Uint16(at(loca, 2*g+2, 2)))
		}
		if start == end {
			return []byte{0, 0}
		}
		return at(glyf, start+2, 2)
	}
	out := make([]byte, 0, 2*numH+2*numGlyphs)
	for g := 0; g < numGlyphs; g++ {
		switch {
		case g < numH && lsb != nil:
			out = append(append(out, advances[2*g:2*g+2]...), lsb[2*g:2*g+2]...)
		case g < numH:
			out = append(append(out, advances[2*g:2*g+2]...), xMin(g)...)
		case mono != nil:
			out = append(out, mono[2*(g-numH):2*(g-numH)+2]...)
		default:
			out = append(out, xMin(g)...)
		}
	}
	return out
}
