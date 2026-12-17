// SPDX-License-Identifier: Apache-2.0

package brotli

import _ "embed"

// dictionary is the static dictionary of RFC 7932, Appendix A (122,784
// bytes). It, and the transform and context tables below, were derived from
// IETF RFC 7932. Please reproduce this note if possible.
//
// Copyright (c) 2016 IETF Trust and the persons identified as authors of the
// code. All rights reserved.
//
// Redistribution and use in source and binary forms, with or without
// modification, is permitted pursuant to, and subject to the license terms
// contained in, the Revised BSD License set forth in Section 4.c of the IETF
// Trust's Legal Provisions Relating to IETF Documents
// (https://trustee.ietf.org/license-info). The license text is in NOTICE.
//
//go:embed dictionary.bin
var dictionary []byte

// ndbits is the number of index bits of the dictionary words of each length
// (RFC 7932, Appendix A): there are 1<<ndbits[n] words of length n >= 4.
var ndbits = [25]uint{0, 0, 0, 0, 10, 10, 11, 11, 10, 10, 10, 10, 10, 9, 9, 8, 7, 7, 8, 7, 7, 6, 6, 5, 5}

// doffset is the offset of the first word of each length in dictionary.
var doffset = func() (o [25]int) {
	for n := 4; n < 24; n++ {
		o[n+1] = o[n] + n<<ndbits[n]
	}
	return o
}()

// Elementary word transforms (RFC 7932, section 8): 0 identity, 1 and 2
// ferment, 3..11 omit the first 1..9 bytes, 12..20 omit the last 1..9.
const (
	identity = iota
	fermentFirst
	fermentAll
	omitFirst1
	omitFirst2
	omitFirst3
	omitFirst4
	omitFirst5
	omitFirst6
	omitFirst7
	omitFirst8
	omitFirst9
	omitLast1
	omitLast2
	omitLast3
	omitLast4
	omitLast5
	omitLast6
	omitLast7
	omitLast8
	omitLast9
)

type transform struct {
	prefix string
	kind   uint8
	suffix string
}

// word returns dictionary word index of length n with transform t applied.
func word(n, index, t int) []byte {
	w := dictionary[doffset[n]+index*n : doffset[n]+(index+1)*n]
	tr := transforms[t]
	out := make([]byte, 0, len(tr.prefix)+n+len(tr.suffix))
	out = append(out, tr.prefix...)
	k := int(tr.kind)
	switch {
	case k >= omitLast1:
		w = w[:max(len(w)-(k-omitLast1+1), 0)]
	case k >= omitFirst1:
		w = w[min(k-omitFirst1+1, len(w)):]
	}
	start := len(out)
	out = append(out, w...)
	switch k {
	case fermentFirst:
		if len(w) > 0 {
			ferment(out[start:], 0)
		}
	case fermentAll:
		for i := 0; i < len(w); {
			i += ferment(out[start:], i)
		}
	}
	return append(out, tr.suffix...)
}

// ferment upper-cases the character at w[pos] the way RFC 7932 defines it
// and returns the number of bytes the character takes.
func ferment(w []byte, pos int) int {
	switch c := w[pos]; {
	case c < 192:
		if c >= 'a' && c <= 'z' {
			w[pos] ^= 32
		}
		return 1
	case c < 224:
		if pos+1 < len(w) {
			w[pos+1] ^= 32
		}
		return 2
	default:
		if pos+2 < len(w) {
			w[pos+2] ^= 5
		}
		return 3
	}
}

// Context ID lookup tables for the UTF8 and signed context modes (RFC 7932,
// section 7.1).
var lut0 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 0, 0, 4, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	8, 12, 16, 12, 12, 20, 12, 16, 24, 28, 12, 12, 32, 12, 36, 12,
	44, 44, 44, 44, 44, 44, 44, 44, 44, 44, 32, 32, 24, 40, 28, 12,
	12, 48, 52, 52, 52, 48, 52, 52, 52, 48, 52, 52, 52, 52, 52, 48,
	52, 52, 52, 52, 52, 48, 52, 52, 52, 52, 52, 24, 12, 28, 12, 12,
	12, 56, 60, 60, 60, 56, 60, 60, 60, 56, 60, 60, 60, 60, 60, 56,
	60, 60, 60, 60, 60, 56, 60, 60, 60, 60, 60, 24, 12, 28, 12, 0,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
}

var lut1 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1,
	1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1,
	1, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 1, 1, 1, 1, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
}

var lut2 = [256]uint8{
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 7,
}

var transforms = [121]transform{
	{"", identity, ""},              // 0
	{"", identity, " "},             // 1
	{" ", identity, " "},            // 2
	{"", omitFirst1, ""},            // 3
	{"", fermentFirst, " "},         // 4
	{"", identity, " the "},         // 5
	{" ", identity, ""},             // 6
	{"s ", identity, " "},           // 7
	{"", identity, " of "},          // 8
	{"", fermentFirst, ""},          // 9
	{"", identity, " and "},         // 10
	{"", omitFirst2, ""},            // 11
	{"", omitLast1, ""},             // 12
	{", ", identity, " "},           // 13
	{"", identity, ", "},            // 14
	{" ", fermentFirst, " "},        // 15
	{"", identity, " in "},          // 16
	{"", identity, " to "},          // 17
	{"e ", identity, " "},           // 18
	{"", identity, "\""},            // 19
	{"", identity, "."},             // 20
	{"", identity, "\">"},           // 21
	{"", identity, "\n"},            // 22
	{"", omitLast3, ""},             // 23
	{"", identity, "]"},             // 24
	{"", identity, " for "},         // 25
	{"", omitFirst3, ""},            // 26
	{"", omitLast2, ""},             // 27
	{"", identity, " a "},           // 28
	{"", identity, " that "},        // 29
	{" ", fermentFirst, ""},         // 30
	{"", identity, ". "},            // 31
	{".", identity, ""},             // 32
	{" ", identity, ", "},           // 33
	{"", omitFirst4, ""},            // 34
	{"", identity, " with "},        // 35
	{"", identity, "'"},             // 36
	{"", identity, " from "},        // 37
	{"", identity, " by "},          // 38
	{"", omitFirst5, ""},            // 39
	{"", omitFirst6, ""},            // 40
	{" the ", identity, ""},         // 41
	{"", omitLast4, ""},             // 42
	{"", identity, ". The "},        // 43
	{"", fermentAll, ""},            // 44
	{"", identity, " on "},          // 45
	{"", identity, " as "},          // 46
	{"", identity, " is "},          // 47
	{"", omitLast7, ""},             // 48
	{"", omitLast1, "ing "},         // 49
	{"", identity, "\n\t"},          // 50
	{"", identity, ":"},             // 51
	{" ", identity, ". "},           // 52
	{"", identity, "ed "},           // 53
	{"", omitFirst9, ""},            // 54
	{"", omitFirst7, ""},            // 55
	{"", omitLast6, ""},             // 56
	{"", identity, "("},             // 57
	{"", fermentFirst, ", "},        // 58
	{"", omitLast8, ""},             // 59
	{"", identity, " at "},          // 60
	{"", identity, "ly "},           // 61
	{" the ", identity, " of "},     // 62
	{"", omitLast5, ""},             // 63
	{"", omitLast9, ""},             // 64
	{" ", fermentFirst, ", "},       // 65
	{"", fermentFirst, "\""},        // 66
	{".", identity, "("},            // 67
	{"", fermentAll, " "},           // 68
	{"", fermentFirst, "\">"},       // 69
	{"", identity, "=\""},           // 70
	{" ", identity, "."},            // 71
	{".com/", identity, ""},         // 72
	{" the ", identity, " of the "}, // 73
	{"", fermentFirst, "'"},         // 74
	{"", identity, ". This "},       // 75
	{"", identity, ","},             // 76
	{".", identity, " "},            // 77
	{"", fermentFirst, "("},         // 78
	{"", fermentFirst, "."},         // 79
	{"", identity, " not "},         // 80
	{" ", identity, "=\""},          // 81
	{"", identity, "er "},           // 82
	{" ", fermentAll, " "},          // 83
	{"", identity, "al "},           // 84
	{" ", fermentAll, ""},           // 85
	{"", identity, "='"},            // 86
	{"", fermentAll, "\""},          // 87
	{"", fermentFirst, ". "},        // 88
	{" ", identity, "("},            // 89
	{"", identity, "ful "},          // 90
	{" ", fermentFirst, ". "},       // 91
	{"", identity, "ive "},          // 92
	{"", identity, "less "},         // 93
	{"", fermentAll, "'"},           // 94
	{"", identity, "est "},          // 95
	{" ", fermentFirst, "."},        // 96
	{"", fermentAll, "\">"},         // 97
	{" ", identity, "='"},           // 98
	{"", fermentFirst, ","},         // 99
	{"", identity, "ize "},          // 100
	{"", fermentAll, "."},           // 101
	{"\xc2\xa0", identity, ""},      // 102
	{" ", identity, ","},            // 103
	{"", fermentFirst, "=\""},       // 104
	{"", fermentAll, "=\""},         // 105
	{"", identity, "ous "},          // 106
	{"", fermentAll, ", "},          // 107
	{"", fermentFirst, "='"},        // 108
	{" ", fermentFirst, ","},        // 109
	{" ", fermentAll, "=\""},        // 110
	{" ", fermentAll, ", "},         // 111
	{"", fermentAll, ","},           // 112
	{"", fermentAll, "("},           // 113
	{"", fermentAll, ". "},          // 114
	{" ", fermentAll, "."},          // 115
	{"", fermentAll, "='"},          // 116
	{" ", fermentAll, ". "},         // 117
	{" ", fermentFirst, "=\""},      // 118
	{" ", fermentAll, "='"},         // 119
	{" ", fermentFirst, "='"},       // 120
}
