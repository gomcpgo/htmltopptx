// SPDX-License-Identifier: Apache-2.0

package fonttest

// IconTTF builds a small TrueType icon font that Chrome accepts as a web
// font. U+E000 draws a 1000-unit square icon. The letters a, r, s and t
// draw 600-unit boxes, and a "liga" ligature turns "star" into the icon,
// the way Material Symbols turns a name into its icon.
func IconTTF(family string) []byte {
	t := tables(Spec{Family: family, Subfamily: "Regular"})

	type glyph struct{ adv, x0, y0, x1, y1 int }
	glyphs := []glyph{
		{500, 0, 0, 0, 0},       // .notdef, empty
		{1000, 0, 0, 1000, 800}, // the icon
		{600, 50, 0, 550, 500},  // a
		{600, 50, 0, 550, 500},  // r
		{600, 50, 0, 550, 500},  // s
		{600, 50, 0, 550, 500},  // t
	}
	const icon, a, r, s, tt = 1, 2, 3, 4, 5
	n := len(glyphs)

	var glyf []byte
	loca := make([]byte, 2*(n+1))
	hmtx := make([]byte, 4*n)
	for i, g := range glyphs {
		be.PutUint16(loca[2*i:], uint16(len(glyf)/2))
		be.PutUint16(hmtx[4*i:], uint16(g.adv))
		be.PutUint16(hmtx[4*i+2:], uint16(g.x0))
		if g.x1 == 0 {
			continue
		}
		// One clockwise contour of four on-curve points, coordinates as
		// deltas from the previous point.
		d := make([]byte, 34)
		be.PutUint16(d[0:], 1)
		be.PutUint16(d[2:], uint16(g.x0))
		be.PutUint16(d[4:], uint16(g.y0))
		be.PutUint16(d[6:], uint16(g.x1))
		be.PutUint16(d[8:], uint16(g.y1))
		be.PutUint16(d[10:], 3) // last point of the contour
		copy(d[14:], []byte{1, 1, 1, 1})
		w, h := g.x1-g.x0, g.y1-g.y0
		for j, v := range []int{g.x0, 0, w, 0, g.y0, h, 0, -h} {
			be.PutUint16(d[18+2*j:], uint16(int16(v)))
		}
		glyf = append(glyf, d...)
	}
	be.PutUint16(loca[2*n:], uint16(len(glyf)/2))
	t["glyf"], t["loca"], t["hmtx"] = glyf, loca, hmtx

	head := make([]byte, 54)
	be.PutUint32(head[0:], 0x00010000)
	be.PutUint32(head[4:], 0x00010000)
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[16:], 3)    // baseline and left sidebearing at 0
	be.PutUint16(head[18:], 1000) // unitsPerEm
	be.PutUint16(head[40:], 1000) // xMax
	be.PutUint16(head[42:], 800)  // yMax
	be.PutUint16(head[46:], 8)    // lowestRecPPEM
	be.PutUint16(head[48:], 2)    // fontDirectionHint
	t["head"] = head

	hhea := make([]byte, 36)
	be.PutUint32(hhea[0:], 0x00010000)
	be.PutUint16(hhea[4:], 800)
	be.PutUint16(hhea[6:], uint16(0xFFFF-200+1)) // descender -200
	be.PutUint16(hhea[10:], 1000)                // advanceWidthMax
	be.PutUint16(hhea[16:], 1000)                // xMaxExtent
	be.PutUint16(hhea[18:], 1)                   // caretSlopeRise
	be.PutUint16(hhea[34:], uint16(n))
	t["hhea"] = hhea

	maxp := make([]byte, 32)
	be.PutUint32(maxp[0:], 0x00010000)
	be.PutUint16(maxp[4:], uint16(n))
	be.PutUint16(maxp[6:], 4) // maxPoints
	be.PutUint16(maxp[8:], 1) // maxContours
	be.PutUint16(maxp[14:], 2)
	t["maxp"] = maxp

	os2 := t["OS/2"]
	be.PutUint16(os2[2:], 700)  // xAvgCharWidth
	be.PutUint16(os2[6:], 5)    // usWidthClass
	be.PutUint16(os2[64:], 'a') // usFirstCharIndex
	be.PutUint16(os2[66:], 0xE000)
	be.PutUint16(os2[68:], 800)
	be.PutUint16(os2[70:], uint16(0xFFFF-200+1))
	be.PutUint16(os2[74:], 800)
	be.PutUint16(os2[76:], 200)
	be.PutUint16(os2[94:], 4) // usMaxContext

	post := make([]byte, 32)
	be.PutUint32(post[0:], 0x00030000)
	t["post"] = post

	// cmap: one format 4 subtable, one segment per character.
	chars := []struct{ c, g int }{{'a', a}, {'r', r}, {'s', s}, {'t', tt}, {0xE000, icon}, {0xFFFF, 0}}
	seg := len(chars)
	sub := make([]byte, 16+8*seg)
	be.PutUint16(sub[0:], 4)
	be.PutUint16(sub[2:], uint16(len(sub)))
	be.PutUint16(sub[6:], uint16(2*seg))
	be.PutUint16(sub[8:], 8) // searchRange for 6 segments
	be.PutUint16(sub[10:], 2)
	be.PutUint16(sub[12:], uint16(2*seg-8))
	for i, ch := range chars {
		be.PutUint16(sub[14+2*i:], uint16(ch.c))
		be.PutUint16(sub[16+2*seg+2*i:], uint16(ch.c))
		delta := uint16(ch.g - ch.c)
		if ch.c == 0xFFFF {
			delta = 1
		}
		be.PutUint16(sub[16+4*seg+2*i:], delta)
	}
	cmap := []byte{0, 0, 0, 1, 0, 3, 0, 1, 0, 0, 0, 12}
	t["cmap"] = append(cmap, sub...)

	// GSUB: script DFLT, feature liga, one ligature lookup s t a r -> icon.
	t["GSUB"] = []byte{
		0, 1, 0, 0, 0, 10, 0, 30, 0, 44, // header: ScriptList 10, FeatureList 30, LookupList 44
		// ScriptList (10)
		0, 1, 'D', 'F', 'L', 'T', 0, 8,
		0, 4, 0, 0, // Script: default LangSys at 4
		0, 0, 0xFF, 0xFF, 0, 1, 0, 0, // LangSys: feature 0
		// FeatureList (30)
		0, 1, 'l', 'i', 'g', 'a', 0, 8,
		0, 0, 0, 1, 0, 0, // Feature: lookup 0
		// LookupList (44)
		0, 1, 0, 4,
		0, 4, 0, 0, 0, 1, 0, 8, // Lookup: type 4, one subtable at 8
		0, 1, 0, 8, 0, 1, 0, 14, // LigatureSubst: coverage 8, one LigatureSet at 14
		0, 1, 0, 1, 0, s, // Coverage: glyph s
		0, 1, 0, 4, // LigatureSet: one Ligature at 4
		0, icon, 0, 4, 0, tt, 0, a, 0, r, // Ligature: s t a r -> icon
	}
	return sfnt(t, false)
}
