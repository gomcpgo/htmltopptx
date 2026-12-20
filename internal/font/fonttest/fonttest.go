// SPDX-License-Identifier: Apache-2.0

// Package fonttest builds tiny synthetic font files for tests.
package fonttest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"sort"
	"unicode/utf16"
)

var be = binary.BigEndian

// Spec describes a synthetic font.
type Spec struct {
	Family, Subfamily string
	Bold, Italic      bool
	Weight            uint16
	FsType            uint16
	CFF               bool
	Variable          bool // adds an (empty) fvar table
}

func tables(s Spec) map[string][]byte {
	head := make([]byte, 54)
	be.PutUint32(head[8:], 0xCAFEBABE) // checkSumAdjustment
	be.PutUint32(head[12:], 0x5F0F3CF5)
	var mac uint16
	if s.Bold {
		mac |= 1
	}
	if s.Italic {
		mac |= 2
	}
	be.PutUint16(head[44:], mac)

	os2 := make([]byte, 96)
	be.PutUint16(os2, 4)
	w := s.Weight
	if w == 0 {
		w = 400
	}
	be.PutUint16(os2[4:], w)
	be.PutUint16(os2[8:], s.FsType)
	for i := 0; i < 10; i++ {
		os2[32+i] = byte(i + 1) // panose
	}
	be.PutUint32(os2[42:], 0x000000FF) // ulUnicodeRange1
	var sel uint16
	if s.Italic {
		sel |= 0x01
	}
	if s.Bold {
		sel |= 0x20
	}
	if sel == 0 {
		sel = 0x40
	}
	be.PutUint16(os2[62:], sel)
	be.PutUint32(os2[78:], 0x00000001) // ulCodePageRange1

	type rec struct {
		id int
		s  string
	}
	recs := []rec{{1, s.Family}, {2, s.Subfamily}, {4, s.Family + " " + s.Subfamily}, {5, "Version 1.0"}}
	var strs bytes.Buffer
	name := make([]byte, 6+12*len(recs))
	be.PutUint16(name[2:], uint16(len(recs)))
	be.PutUint16(name[4:], uint16(len(name)))
	for i, r := range recs {
		u := utf16.Encode([]rune(r.s))
		o := 6 + 12*i
		be.PutUint16(name[o:], 3)
		be.PutUint16(name[o+2:], 1)
		be.PutUint16(name[o+4:], 0x409)
		be.PutUint16(name[o+6:], uint16(r.id))
		be.PutUint16(name[o+8:], uint16(len(u)*2))
		be.PutUint16(name[o+10:], uint16(strs.Len()))
		for _, c := range u {
			strs.Write([]byte{byte(c >> 8), byte(c)})
		}
	}
	name = append(name, strs.Bytes()...)

	t := map[string][]byte{"head": head, "OS/2": os2, "name": name, "glyf": bytes.Repeat([]byte("glyph data "), 40)}
	if s.Variable {
		t["fvar"] = make([]byte, 16)
	}
	if s.CFF {
		delete(t, "glyf")
		t["CFF "] = bytes.Repeat([]byte{1, 2, 3, 4}, 30)
	}
	return t
}

func sortedTags(t map[string][]byte) []string {
	tags := make([]string, 0, len(t))
	for k := range t {
		tags = append(tags, k)
	}
	sort.Strings(tags)
	return tags
}

// TTF builds an sfnt file.
func TTF(s Spec) []byte {
	return sfnt(tables(s), s.CFF)
}

func sfnt(t map[string][]byte, cff bool) []byte {
	tags := sortedTags(t)
	n := len(tags)
	out := make([]byte, 12+16*n)
	if cff {
		copy(out, "OTTO")
	} else {
		be.PutUint32(out, 0x00010000)
	}
	be.PutUint16(out[4:], uint16(n))
	for i, tag := range tags {
		rec := out[12+16*i:]
		copy(rec, tag)
		be.PutUint32(rec[8:], uint32(len(out)))
		be.PutUint32(rec[12:], uint32(len(t[tag])))
		out = append(out, t[tag]...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// WOFF builds a WOFF 1.0 file with zlib-compressed tables.
func WOFF(s Spec) []byte {
	t := tables(s)
	tags := sortedTags(t)
	n := len(tags)
	out := make([]byte, 44+20*n)
	copy(out, "wOFF")
	be.PutUint32(out[4:], 0x00010000)
	be.PutUint16(out[12:], uint16(n))
	for i, tag := range tags {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(t[tag])
		zw.Close()
		body := z.Bytes()
		if len(body) >= len(t[tag]) {
			body = t[tag]
		}
		e := out[44+20*i:]
		copy(e, tag)
		be.PutUint32(e[4:], uint32(len(out)))
		be.PutUint32(e[8:], uint32(len(body)))
		be.PutUint32(e[12:], uint32(len(t[tag])))
		out = append(out, body...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	be.PutUint32(out[8:], uint32(len(out)))
	return out
}
