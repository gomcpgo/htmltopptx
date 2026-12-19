// SPDX-License-Identifier: Apache-2.0

// Package font reads just enough of TrueType/OpenType, WOFF and WOFF2 files
// to embed them in a .pptx as Embedded OpenType (.fntdata).
package font

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"unicode/utf16"
)

// UnsupportedError reports a font container this package cannot read.
type UnsupportedError struct {
	Format string // "TrueType collection", "WOFF2 font collection", ...
}

func (e *UnsupportedError) Error() string {
	return "font: unsupported format: " + e.Format
}

// Font is a parsed font file.
type Font struct {
	Family     string // name ID 1
	Subfamily  string // name ID 2
	FullName   string // name ID 4
	Version    string // name ID 5
	TypoFamily string // name ID 16, if present
	Bold       bool
	Italic     bool
	Weight     int    // OS/2 usWeightClass
	FsType     uint16 // OS/2 embedding permissions
	CFF        bool   // PostScript outlines (OTTO)
	Variable   bool   // has an fvar table: a variable font
	Data       []byte // the font as an sfnt (TTF/OTF) file

	panose        [10]byte
	unicodeRange  [4]uint32
	codePageRange [2]uint32
	checkSumAdj   uint32
}

const (
	magicTrueType = 0x00010000
	magicOTTO     = 0x4F54544F // "OTTO"
	magicTrue     = 0x74727565 // "true"
	magicWOFF     = 0x774F4646 // "wOFF"
	magicWOFF2    = 0x774F4632 // "wOF2"
	magicTTC      = 0x74746366 // "ttcf"
)

var be = binary.BigEndian

// Parse reads a TTF, OTF, WOFF 1.0 or WOFF2 file. Font collections return
// an *UnsupportedError.
func Parse(data []byte) (*Font, error) {
	if len(data) < 12 {
		return nil, errors.New("font: file too short")
	}
	switch be.Uint32(data) {
	case magicWOFF:
		sfnt, err := woffToSfnt(data)
		if err != nil {
			return nil, err
		}
		data = sfnt
	case magicWOFF2:
		sfnt, err := woff2ToSfnt(data)
		if err != nil {
			return nil, err
		}
		data = sfnt
	case magicTTC:
		return nil, &UnsupportedError{Format: "TrueType collection"}
	case magicTrueType, magicOTTO, magicTrue:
	default:
		return nil, &UnsupportedError{Format: "unknown"}
	}
	return parseSfnt(data)
}

func tables(data []byte) (map[string][]byte, error) {
	n := int(be.Uint16(data[4:]))
	if len(data) < 12+16*n {
		return nil, errors.New("font: truncated table directory")
	}
	out := make(map[string][]byte, n)
	for i := 0; i < n; i++ {
		rec := data[12+16*i:]
		off, length := int64(be.Uint32(rec[8:])), int64(be.Uint32(rec[12:]))
		if off+length > int64(len(data)) {
			return nil, fmt.Errorf("font: table %q out of bounds", rec[:4])
		}
		out[string(rec[:4])] = data[off : off+length]
	}
	return out, nil
}

func parseSfnt(data []byte) (*Font, error) {
	tabs, err := tables(data)
	if err != nil {
		return nil, err
	}
	f := &Font{Data: data, Weight: 400}
	_, f.CFF = tabs["CFF "]
	_, f.Variable = tabs["fvar"]
	if _, ok := tabs["CFF2"]; ok {
		f.CFF = true
	}

	head := tabs["head"]
	if len(head) < 54 {
		return nil, errors.New("font: missing head table")
	}
	f.checkSumAdj = be.Uint32(head[8:])
	macStyle := be.Uint16(head[44:])
	f.Bold = macStyle&1 != 0
	f.Italic = macStyle&2 != 0

	if os2 := tabs["OS/2"]; len(os2) >= 64 {
		f.Weight = int(be.Uint16(os2[4:]))
		f.FsType = be.Uint16(os2[8:])
		copy(f.panose[:], os2[32:42])
		for i := range f.unicodeRange {
			f.unicodeRange[i] = be.Uint32(os2[42+4*i:])
		}
		sel := be.Uint16(os2[62:])
		f.Italic = sel&0x01 != 0
		f.Bold = sel&0x20 != 0
		if len(os2) >= 86 {
			f.codePageRange[0] = be.Uint32(os2[78:])
			f.codePageRange[1] = be.Uint32(os2[82:])
		}
	}

	name := tabs["name"]
	if len(name) < 6 {
		return nil, errors.New("font: missing name table")
	}
	names := parseNames(name)
	f.Family, f.Subfamily, f.FullName, f.Version, f.TypoFamily = names[1], names[2], names[4], names[5], names[16]
	if f.Family == "" {
		return nil, errors.New("font: no family name")
	}
	return f, nil
}

// parseNames returns the best string for each name ID.
func parseNames(tab []byte) map[int]string {
	count := int(be.Uint16(tab[2:]))
	strOff := int(be.Uint16(tab[4:]))
	out := map[int]string{}
	rank := map[int]int{}
	for i := 0; i < count; i++ {
		o := 6 + 12*i
		if o+12 > len(tab) {
			break
		}
		platform, encoding, lang := be.Uint16(tab[o:]), be.Uint16(tab[o+2:]), be.Uint16(tab[o+4:])
		id := int(be.Uint16(tab[o+6:]))
		length, off := int(be.Uint16(tab[o+8:])), int(be.Uint16(tab[o+10:]))
		if strOff+off+length > len(tab) {
			continue
		}
		raw := tab[strOff+off : strOff+off+length]
		var s string
		var r int
		switch {
		case platform == 3 && (encoding == 1 || encoding == 10 || encoding == 0):
			s = decodeUTF16BE(raw)
			r = 2
			if lang == 0x409 {
				r = 4
			}
		case platform == 0:
			s = decodeUTF16BE(raw)
			r = 3
		case platform == 1 && encoding == 0:
			b := make([]rune, len(raw))
			for j, c := range raw {
				b[j] = rune(c)
			}
			s = string(b)
			r = 1
		default:
			continue
		}
		if s != "" && r > rank[id] {
			out[id], rank[id] = s, r
		}
	}
	return out
}

func decodeUTF16BE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = be.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// Restricted reports whether the font's license bits forbid embedding
// (Restricted License embedding, or bitmap-only embedding).
func (f *Font) Restricted() bool {
	return f.FsType&0x000F == 0x0002 || f.FsType&0x0200 != 0
}

// woffToSfnt unpacks a WOFF 1.0 file into an sfnt file.
func woffToSfnt(data []byte) ([]byte, error) {
	if len(data) < 44 {
		return nil, errors.New("font: truncated WOFF header")
	}
	flavor := be.Uint32(data[4:])
	n := int(be.Uint16(data[12:]))
	if len(data) < 44+20*n {
		return nil, errors.New("font: truncated WOFF directory")
	}
	tabs := make([]table, 0, n)
	for i := 0; i < n; i++ {
		e := data[44+20*i:]
		off, comp, orig := int64(be.Uint32(e[4:])), int64(be.Uint32(e[8:])), int64(be.Uint32(e[12:]))
		if off+comp > int64(len(data)) || orig > 256<<20 {
			return nil, errors.New("font: WOFF table out of bounds")
		}
		body := data[off : off+comp]
		if comp < orig {
			zr, err := zlib.NewReader(bytes.NewReader(body))
			if err != nil {
				return nil, fmt.Errorf("font: WOFF table: %w", err)
			}
			body, err = io.ReadAll(io.LimitReader(zr, orig+1))
			zr.Close()
			if err != nil {
				return nil, fmt.Errorf("font: WOFF table: %w", err)
			}
			if int64(len(body)) != orig {
				return nil, errors.New("font: WOFF table has wrong length")
			}
		}
		var t table
		copy(t.tag[:], e[:4])
		t.checksum = be.Uint32(e[16:])
		t.data = body
		tabs = append(tabs, t)
	}
	return buildSfnt(flavor, tabs), nil
}

type table struct {
	tag      [4]byte
	checksum uint32
	data     []byte
}

// buildSfnt writes an sfnt file with the tables in tag order.
func buildSfnt(flavor uint32, tabs []table) []byte {
	sort.Slice(tabs, func(i, j int) bool { return bytes.Compare(tabs[i].tag[:], tabs[j].tag[:]) < 0 })
	n := len(tabs)
	entrySel, searchRange := 0, 1
	for searchRange*2 <= n {
		searchRange *= 2
		entrySel++
	}
	searchRange *= 16
	out := make([]byte, 12+16*n)
	be.PutUint32(out, flavor)
	be.PutUint16(out[4:], uint16(n))
	be.PutUint16(out[6:], uint16(searchRange))
	be.PutUint16(out[8:], uint16(entrySel))
	be.PutUint16(out[10:], uint16(n*16-searchRange))
	for i, t := range tabs {
		rec := out[12+16*i:]
		copy(rec, t.tag[:])
		be.PutUint32(rec[4:], t.checksum)
		be.PutUint32(rec[8:], uint32(len(out)))
		be.PutUint32(rec[12:], uint32(len(t.data)))
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// EOT wraps the font in an Embedded OpenType container (version 0x00020001,
// no compression, no XOR obfuscation), the format of PowerPoint's .fntdata.
func (f *Font) EOT() []byte {
	le := binary.LittleEndian
	var names bytes.Buffer
	putName := func(s string) {
		u := utf16.Encode([]rune(s))
		var sz [2]byte
		le.PutUint16(sz[:], uint16(len(u)*2))
		names.Write(sz[:])
		for _, c := range u {
			le.PutUint16(sz[:], c)
			names.Write(sz[:])
		}
	}
	pad := func() { names.Write([]byte{0, 0}) }
	putName(f.Family)
	pad()
	putName(f.Subfamily)
	pad()
	putName(f.Version)
	pad()
	putName(f.FullName)
	pad()
	putName("") // RootString

	const fixed = 82 // bytes before FamilyNameSize
	hdr := make([]byte, fixed)
	total := fixed + names.Len() + len(f.Data)
	le.PutUint32(hdr[0:], uint32(total))
	le.PutUint32(hdr[4:], uint32(len(f.Data)))
	le.PutUint32(hdr[8:], 0x00020001)
	le.PutUint32(hdr[12:], 0) // Flags
	copy(hdr[16:26], f.panose[:])
	hdr[26] = 1 // DEFAULT_CHARSET
	if f.Italic {
		hdr[27] = 1
	}
	le.PutUint32(hdr[28:], uint32(f.Weight))
	le.PutUint16(hdr[32:], f.FsType)
	le.PutUint16(hdr[34:], 0x504C) // magic
	for i, v := range f.unicodeRange {
		le.PutUint32(hdr[36+4*i:], v)
	}
	le.PutUint32(hdr[52:], f.codePageRange[0])
	le.PutUint32(hdr[56:], f.codePageRange[1])
	le.PutUint32(hdr[60:], f.checkSumAdj)
	// hdr[64:80] Reserved1..4 = 0; hdr[80:82] Padding1 = 0

	out := make([]byte, 0, total)
	out = append(out, hdr...)
	out = append(out, names.Bytes()...)
	return append(out, f.Data...)
}
