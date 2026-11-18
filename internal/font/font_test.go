// SPDX-License-Identifier: Apache-2.0

package font

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"

	"github.com/gomcpgo/htmltopptx/internal/font/fonttest"
)

func TestParseTTF(t *testing.T) {
	f, err := Parse(fonttest.TTF(fonttest.Spec{Family: "Test Sans", Subfamily: "Bold Italic", Bold: true, Italic: true, Weight: 700}))
	if err != nil {
		t.Fatal(err)
	}
	if f.Family != "Test Sans" || f.Subfamily != "Bold Italic" || f.FullName != "Test Sans Bold Italic" {
		t.Errorf("names = %q %q %q", f.Family, f.Subfamily, f.FullName)
	}
	if !f.Bold || !f.Italic || f.Weight != 700 || f.CFF {
		t.Errorf("flags = bold %v italic %v weight %d cff %v", f.Bold, f.Italic, f.Weight, f.CFF)
	}
	if f.Restricted() {
		t.Error("installable font reported as restricted")
	}
}

func TestWOFFRoundTrip(t *testing.T) {
	spec := fonttest.Spec{Family: "Test Serif", Subfamily: "Regular"}
	ttf := fonttest.TTF(spec)
	f, err := Parse(fonttest.WOFF(spec))
	if err != nil {
		t.Fatal(err)
	}
	if f.Family != "Test Serif" || f.Bold || f.Italic {
		t.Errorf("parsed %+v", f)
	}
	// The rebuilt sfnt must carry the same tables as the direct TTF.
	want, _ := tables(ttf)
	got, err := tables(f.Data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("tables = %d, want %d", len(got), len(want))
	}
	for tag, data := range want {
		if !bytes.Equal(got[tag], data) {
			t.Errorf("table %q differs", tag)
		}
	}
	if _, err := Parse(f.Data); err != nil {
		t.Errorf("rebuilt sfnt does not parse: %v", err)
	}
}

func TestUnsupported(t *testing.T) {
	for magic, format := range map[string]string{"wOF2": "WOFF2", "ttcf": "TrueType collection", "abcd": "unknown"} {
		_, err := Parse(append([]byte(magic), make([]byte, 64)...))
		var u *UnsupportedError
		if !errors.As(err, &u) || u.Format != format {
			t.Errorf("%s: err = %v, want unsupported %s", magic, err, format)
		}
	}
	if _, err := Parse([]byte("x")); err == nil {
		t.Error("short file accepted")
	}
}

func TestRestrictedAndCFF(t *testing.T) {
	f, err := Parse(fonttest.TTF(fonttest.Spec{Family: "Locked", Subfamily: "Regular", FsType: 0x0002}))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Restricted() {
		t.Error("fsType 2 not reported as restricted")
	}
	f, err = Parse(fonttest.TTF(fonttest.Spec{Family: "Editable", Subfamily: "Regular", FsType: 0x0008}))
	if err != nil || f.Restricted() {
		t.Errorf("editable embedding reported as restricted (err %v)", err)
	}
	f, err = Parse(fonttest.TTF(fonttest.Spec{Family: "Post", Subfamily: "Regular", CFF: true}))
	if err != nil || !f.CFF {
		t.Errorf("CFF = %v, err %v", f != nil && f.CFF, err)
	}
}

func TestEOT(t *testing.T) {
	f, err := Parse(fonttest.TTF(fonttest.Spec{Family: "Test Sans", Subfamily: "Italic", Italic: true, Weight: 300, FsType: 0x0008}))
	if err != nil {
		t.Fatal(err)
	}
	e := f.EOT()
	le := binary.LittleEndian
	if int(le.Uint32(e)) != len(e) {
		t.Errorf("EOTSize = %d, want %d", le.Uint32(e), len(e))
	}
	if int(le.Uint32(e[4:])) != len(f.Data) {
		t.Errorf("FontDataSize = %d, want %d", le.Uint32(e[4:]), len(f.Data))
	}
	if v := le.Uint32(e[8:]); v != 0x00020001 {
		t.Errorf("Version = %#x", v)
	}
	if le.Uint32(e[12:]) != 0 {
		t.Error("Flags must be 0 (no compression, no XOR)")
	}
	if !bytes.Equal(e[16:26], []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Errorf("PANOSE = %v", e[16:26])
	}
	if e[26] != 1 || e[27] != 1 {
		t.Errorf("Charset, Italic = %d, %d", e[26], e[27])
	}
	if le.Uint32(e[28:]) != 300 || le.Uint16(e[32:]) != 0x0008 || le.Uint16(e[34:]) != 0x504C {
		t.Errorf("Weight %d fsType %#x magic %#x", le.Uint32(e[28:]), le.Uint16(e[32:]), le.Uint16(e[34:]))
	}
	if le.Uint32(e[36:]) != 0xFF || le.Uint32(e[52:]) != 1 || le.Uint32(e[60:]) != 0xCAFEBABE {
		t.Error("UnicodeRange1, CodePageRange1 or CheckSumAdjustment wrong")
	}
	// FamilyName follows the fixed header.
	size := int(le.Uint16(e[82:]))
	u := make([]uint16, size/2)
	for i := range u {
		u[i] = le.Uint16(e[84+2*i:])
	}
	if got := string(utf16.Decode(u)); got != "Test Sans" {
		t.Errorf("FamilyName = %q", got)
	}
	if !bytes.Equal(e[len(e)-len(f.Data):], f.Data) {
		t.Error("font data is not the tail of the EOT")
	}
}
