// SPDX-License-Identifier: Apache-2.0

// Package brotli decodes the Brotli compressed data format (RFC 7932), which
// WOFF2 fonts use. It is a straightforward implementation of the RFC's
// decoding algorithm (section 10), written for small inputs: it reads the
// stream bit by bit.
package brotli

import "errors"

var errCorrupt = errors.New("brotli: invalid or truncated data")

func fail() { panic(errCorrupt) }

// Decode decompresses src, which must decode to exactly size bytes. It
// allocates size bytes up front, so the caller should check that size is
// reasonable.
func Decode(src []byte, size int) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r != errCorrupt {
				panic(r)
			}
			out, err = nil, errCorrupt
		}
	}()
	d := &decoder{r: reader{src: src}, out: make([]byte, 0, size), size: size, dist: [4]int{4, 11, 15, 16}}
	d.stream()
	if len(d.out) != size {
		return nil, errCorrupt
	}
	return d.out, nil
}

// reader reads bits least significant first.
type reader struct {
	src []byte
	pos int // in bits
}

func (r *reader) bit() int {
	if r.pos >= len(r.src)*8 {
		fail()
	}
	b := int(r.src[r.pos>>3]>>(r.pos&7)) & 1
	r.pos++
	return b
}

// bits reads an n-bit integer, n <= 24.
func (r *reader) bits(n int) int {
	if n == 0 {
		return 0
	}
	if r.pos+n > len(r.src)*8 {
		fail()
	}
	var w uint64
	for i, k := r.pos>>3, 0; k < 5 && i+k < len(r.src); k++ {
		w |= uint64(r.src[i+k]) << (8 * k)
	}
	v := int(w>>(r.pos&7)) & (1<<n - 1)
	r.pos += n
	return v
}

// align skips to the next byte boundary; the skipped bits must be zero.
func (r *reader) align() {
	if n := -r.pos & 7; n > 0 && r.bits(n) != 0 {
		fail()
	}
}

// huffman is a canonical prefix code (RFC 7932, section 3.2), decoded one
// bit at a time.
type huffman struct {
	count  [16]int // number of codes of each length
	symbol []int   // symbols in code order
}

func newHuffman(lens []int) *huffman {
	h := &huffman{}
	for _, l := range lens {
		h.count[l]++
	}
	h.count[0] = 0
	var offs [16]int
	for l := 1; l < 15; l++ {
		offs[l+1] = offs[l] + h.count[l]
	}
	h.symbol = make([]int, offs[15]+h.count[15])
	for s, l := range lens {
		if l > 0 {
			h.symbol[offs[l]] = s
			offs[l]++
		}
	}
	return h
}

func (h *huffman) decode(r *reader) int {
	if len(h.symbol) == 1 {
		return h.symbol[0] // a single symbol takes no bits
	}
	code, first, index := 0, 0, 0
	for l := 1; l < 16; l++ {
		code |= r.bit()
		c := h.count[l]
		if code-first < c {
			return h.symbol[index+code-first]
		}
		index += c
		first = (first + c) << 1
		code <<= 1
	}
	fail()
	return 0
}

// codeLengthCode reads the code lengths of the code length alphabet
// (RFC 7932, section 3.5): symbols 0..5 with code lengths 2, 4, 3, 2, 2, 4.
var codeLengthCode = newHuffman([]int{2, 4, 3, 2, 2, 4})

var codeLengthOrder = [18]int{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// prefixCode reads a prefix code over an alphabet of n symbols (section 3).
func (r *reader) prefixCode(n int) *huffman {
	lens := make([]int, n)
	hskip := r.bits(2)
	if hskip == 1 {
		// Simple prefix code (section 3.4).
		nsym := r.bits(2) + 1
		abits := 0
		for 1<<abits < n {
			abits++
		}
		syms := make([]int, nsym)
		for i := range syms {
			syms[i] = r.bits(abits)
			if syms[i] >= n {
				fail()
			}
			for _, s := range syms[:i] {
				if s == syms[i] {
					fail()
				}
			}
		}
		set := [][]int{{0}, {1, 1}, {1, 2, 2}, {2, 2, 2, 2}}[nsym-1]
		if nsym == 4 && r.bit() == 1 {
			set = []int{1, 2, 3, 3}
		}
		for i, s := range syms {
			lens[s] = set[i]
		}
		if nsym == 1 {
			return &huffman{symbol: syms}
		}
		return newHuffman(lens)
	}

	// Complex prefix code (section 3.5).
	var clens [18]int
	space, num := 32, 0
	for i := hskip; i < 18 && space > 0; i++ {
		v := codeLengthCode.decode(r)
		clens[codeLengthOrder[i]] = v
		if v != 0 {
			space -= 32 >> v
			num++
		}
	}
	if num != 1 && space != 0 {
		fail()
	}
	cl := newHuffman(clens[:])
	prev, repeat, repeatLen := 8, 0, 0
	space = 32768
	for s := 0; s < n && space > 0; {
		c := cl.decode(r)
		if c < 16 {
			repeat = 0
			lens[s] = c
			s++
			if c != 0 {
				prev = c
				space -= 32768 >> c
			}
			continue
		}
		extra, l := 2, prev
		if c == 17 {
			extra, l = 3, 0
		}
		if repeatLen != l {
			repeat, repeatLen = 0, l
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += r.bits(extra) + 3
		delta := repeat - old
		if s+delta > n {
			fail()
		}
		for range delta {
			lens[s] = l
			s++
		}
		if l != 0 {
			space -= delta * (32768 >> l)
		}
	}
	if space != 0 {
		fail()
	}
	return newHuffman(lens)
}

// varLen reads the 1..11-bit code used for NBLTYPES and NTREES (1..256).
func (r *reader) varLen() int {
	if r.bit() == 0 {
		return 1
	}
	n := r.bits(3)
	if n == 0 {
		return 2
	}
	return 1<<n + r.bits(n) + 1
}

// Extra bits and first values of the insert length, copy length and block
// count codes (sections 5 and 6).
var (
	insExtra   = [24]int{0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
	copyExtra  = [24]int{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}
	countExtra = [26]int{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}
	insBase    = bases(insExtra[:], 0)
	copyBase   = bases(copyExtra[:], 2)
	countBase  = bases(countExtra[:], 1)
)

// bases returns the first value of each code: the ranges are consecutive.
func bases(extra []int, first int) []int {
	b := make([]int, len(extra))
	b[0] = first
	for i := 1; i < len(b); i++ {
		b[i] = b[i-1] + 1<<extra[i-1]
	}
	return b
}

// The insert and copy length code ranges of each 64-symbol cell of the
// insert-and-copy alphabet (section 5); cells 0 and 1 imply distance code 0.
var (
	cellIns  = [11]int{0, 0, 0, 0, 8, 8, 0, 16, 8, 16, 16}
	cellCopy = [11]int{0, 8, 0, 8, 0, 8, 16, 0, 16, 8, 16}
)

// blockState tracks one block category (section 6).
type blockState struct {
	n            int // number of block types
	types, count *huffman
	typ, prev    int
	left         int // block count left
}

func (r *reader) blockState() *blockState {
	b := &blockState{n: r.varLen(), typ: 0, prev: 1, left: 1 << 24}
	if b.n >= 2 {
		b.types = r.prefixCode(b.n + 2)
		b.count = r.prefixCode(26)
		b.left = r.blockCount(b.count)
	}
	return b
}

func (r *reader) blockCount(h *huffman) int {
	c := h.decode(r)
	return countBase[c] + r.bits(countExtra[c])
}

// next is called before each symbol of the category is read.
func (b *blockState) next(r *reader) {
	if b.left == 0 {
		if b.n < 2 {
			fail()
		}
		t := b.types.decode(r)
		switch t {
		case 0:
			t = b.prev
		case 1:
			t = (b.typ + 1) % b.n
		default:
			t -= 2
		}
		if t >= b.n {
			fail()
		}
		b.prev, b.typ = b.typ, t
		b.left = r.blockCount(b.count)
	}
	b.left--
}

// contextMap reads a context map of size entries over ntrees trees (7.3).
func (r *reader) contextMap(size, ntrees int) []int {
	m := make([]int, size)
	if ntrees < 2 {
		return m
	}
	rlemax := 0
	if r.bit() == 1 {
		rlemax = r.bits(4) + 1
	}
	h := r.prefixCode(ntrees + rlemax)
	for i := 0; i < size; {
		c := h.decode(r)
		switch {
		case c == 0:
			i++
		case c <= rlemax:
			n := 1<<c + r.bits(c)
			if i+n > size {
				fail()
			}
			i += n
		default:
			m[i] = c - rlemax
			i++
		}
	}
	if r.bit() == 1 {
		var mtf [256]int
		for i := range mtf {
			mtf[i] = i
		}
		for i, idx := range m {
			v := mtf[idx]
			m[i] = v
			copy(mtf[1:idx+1], mtf[:idx])
			mtf[0] = v
		}
	}
	for _, v := range m {
		if v >= ntrees {
			fail()
		}
	}
	return m
}

type decoder struct {
	r      reader
	out    []byte
	size   int
	window int
	dist   [4]int // last distances, most recent first
}

// stream decodes the stream header and every meta-block (section 10).
func (d *decoder) stream() {
	r := &d.r
	wbits := 16
	if r.bit() == 1 {
		if n := r.bits(3); n != 0 {
			wbits = 17 + n
		} else if n = r.bits(3); n == 1 {
			fail()
		} else if n == 0 {
			wbits = 17
		} else {
			wbits = 8 + n
		}
	}
	d.window = 1<<wbits - 16
	for last := false; !last; {
		last = r.bit() == 1
		if last && r.bit() == 1 {
			break
		}
		nibbles := r.bits(2) + 4
		if nibbles == 7 {
			// Metadata: skipped.
			if r.bit() != 0 {
				fail()
			}
			nbytes := r.bits(2)
			skip := 0
			for i := range nbytes {
				b := r.bits(8)
				if i == nbytes-1 && nbytes > 1 && b == 0 {
					fail()
				}
				skip |= b << (8 * i)
			}
			if nbytes > 0 {
				skip++
			}
			r.align()
			if r.pos/8+skip > len(r.src) {
				fail()
			}
			r.pos += 8 * skip
			continue
		}
		mlen := 0
		for i := range nibbles {
			v := r.bits(4)
			if i == nibbles-1 && nibbles > 4 && v == 0 {
				fail()
			}
			mlen |= v << (4 * i)
		}
		mlen++
		if mlen > d.size-len(d.out) {
			fail()
		}
		if !last && r.bit() == 1 {
			r.align()
			p := r.pos / 8
			if p+mlen > len(r.src) {
				fail()
			}
			d.out = append(d.out, r.src[p:p+mlen]...)
			r.pos += 8 * mlen
			continue
		}
		d.metaBlock(mlen)
	}
	r.align()
}

// metaBlock decodes the header and commands of a compressed meta-block.
func (d *decoder) metaBlock(mlen int) {
	r := &d.r
	bl, bi, bd := r.blockState(), r.blockState(), r.blockState()
	npostfix := r.bits(2)
	ndirect := r.bits(4) << npostfix
	modes := make([]int, bl.n)
	for i := range modes {
		modes[i] = r.bits(2)
	}
	ntreesl := r.varLen()
	cmapl := r.contextMap(64*bl.n, ntreesl)
	ntreesd := r.varLen()
	cmapd := r.contextMap(4*bd.n, ntreesd)
	lit := make([]*huffman, ntreesl)
	for i := range lit {
		lit[i] = r.prefixCode(256)
	}
	cmd := make([]*huffman, bi.n)
	for i := range cmd {
		cmd[i] = r.prefixCode(704)
	}
	dst := make([]*huffman, ntreesd)
	for i := range dst {
		dst[i] = r.prefixCode(16 + ndirect + 48<<npostfix)
	}

	end := len(d.out) + mlen
	for len(d.out) < end {
		bi.next(r)
		c := cmd[bi.typ].decode(r)
		cell := c >> 6
		ic, cc := cellIns[cell]+(c>>3)&7, cellCopy[cell]+c&7
		ilen := insBase[ic] + r.bits(insExtra[ic])
		clen := copyBase[cc] + r.bits(copyExtra[cc])
		if ilen > end-len(d.out) {
			fail()
		}
		for range ilen {
			bl.next(r)
			var p1, p2 byte
			if n := len(d.out); n > 1 {
				p1, p2 = d.out[n-1], d.out[n-2]
			} else if n == 1 {
				p1 = d.out[0]
			}
			var cid int
			switch modes[bl.typ] {
			case 0:
				cid = int(p1 & 0x3f)
			case 1:
				cid = int(p1 >> 2)
			case 2:
				cid = int(lut0[p1] | lut1[p2])
			case 3:
				cid = int(lut2[p1])<<3 | int(lut2[p2])
			}
			d.out = append(d.out, byte(lit[cmapl[64*bl.typ+cid]].decode(r)))
		}
		if len(d.out) == end {
			break
		}

		dist, code := d.dist[0], 0
		if cell >= 2 {
			bd.next(r)
			code = dst[cmapd[4*bd.typ+min(clen-2, 3)]].decode(r)
			dist = d.distance(code, npostfix, ndirect)
		}
		if limit := min(d.window, len(d.out)); dist > limit {
			// A static dictionary word (section 8).
			if clen < 4 || clen > 24 {
				fail()
			}
			id := dist - limit - 1
			t := id >> ndbits[clen]
			if t > 120 {
				fail()
			}
			w := word(clen, id&(1<<ndbits[clen]-1), t)
			if len(w) > end-len(d.out) {
				fail()
			}
			d.out = append(d.out, w...)
			continue
		}
		if code != 0 {
			d.dist = [4]int{dist, d.dist[0], d.dist[1], d.dist[2]}
		}
		if clen > end-len(d.out) {
			fail()
		}
		for range clen {
			d.out = append(d.out, d.out[len(d.out)-dist])
		}
	}
}

// distance converts a distance code to a backward distance (section 4).
func (d *decoder) distance(code, npostfix, ndirect int) int {
	var dist int
	switch {
	case code < 4:
		dist = d.dist[code]
	case code < 16:
		// Codes 4..9 adjust the last distance, 10..15 the second-to-last,
		// by -1, +1, -2, +2, -3, +3.
		k := (code - 4) % 6
		delta := k/2 + 1
		if k%2 == 0 {
			delta = -delta
		}
		dist = d.dist[(code-4)/6] + delta
	case code < 16+ndirect:
		dist = code - 15
	default:
		c := code - ndirect - 16
		nbits := 1 + c>>(npostfix+1)
		offset := (2+(c>>npostfix)&1)<<nbits - 4
		dist = (offset+d.r.bits(nbits))<<npostfix + c&(1<<npostfix-1) + ndirect + 1
	}
	if dist <= 0 {
		fail()
	}
	return dist
}
