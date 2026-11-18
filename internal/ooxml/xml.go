// SPDX-License-Identifier: Apache-2.0

// Package ooxml is a minimal PresentationML package writer: an escaped XML
// builder, an OPC package model with deterministic zip output, the built-in
// base presentation, template loading, and slide injection.
package ooxml

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// XML namespaces.
const (
	NsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	NsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	NsP = "http://schemas.openxmlformats.org/presentationml/2006/main"

	// XMLHeader starts every XML part.
	XMLHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

	nsDecl = ` xmlns:a="` + NsA + `" xmlns:r="` + NsR + `" xmlns:p="` + NsP + `"`
)

// Builder builds XML with deterministic attribute order and escaping.
type Builder struct {
	buf bytes.Buffer
}

// Raw appends s verbatim. s must already be well-formed XML.
func (b *Builder) Raw(s string) *Builder {
	b.buf.WriteString(s)
	return b
}

// Open writes a start tag. attrs are name/value pairs; values are escaped.
func (b *Builder) Open(name string, attrs ...string) *Builder {
	b.tag(name, attrs)
	b.buf.WriteByte('>')
	return b
}

// Empty writes a self-closing tag.
func (b *Builder) Empty(name string, attrs ...string) *Builder {
	b.tag(name, attrs)
	b.buf.WriteString("/>")
	return b
}

// Close writes an end tag.
func (b *Builder) Close(name string) *Builder {
	b.buf.WriteString("</")
	b.buf.WriteString(name)
	b.buf.WriteByte('>')
	return b
}

// Text writes escaped character data.
func (b *Builder) Text(s string) *Builder {
	b.buf.WriteString(Escape(s))
	return b
}

// Elem writes <name attrs>text</name>.
func (b *Builder) Elem(name, text string, attrs ...string) *Builder {
	return b.Open(name, attrs...).Text(text).Close(name)
}

// Len returns the number of bytes written so far.
func (b *Builder) Len() int { return b.buf.Len() }

// Bytes returns the built XML.
func (b *Builder) Bytes() []byte { return b.buf.Bytes() }

// String returns the built XML.
func (b *Builder) String() string { return b.buf.String() }

func (b *Builder) tag(name string, attrs []string) {
	b.buf.WriteByte('<')
	b.buf.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		b.buf.WriteByte(' ')
		b.buf.WriteString(attrs[i])
		b.buf.WriteString(`="`)
		b.buf.WriteString(Escape(attrs[i+1]))
		b.buf.WriteByte('"')
	}
}

// Escape escapes s for use as XML character data or as a double-quoted
// attribute value. Characters that are not allowed in XML 1.0 are dropped.
func Escape(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '&' || c == '<' || c == '>' || c == '"' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s) + 16)
	for _, r := range s {
		switch {
		case r == '&':
			sb.WriteString("&amp;")
		case r == '<':
			sb.WriteString("&lt;")
		case r == '>':
			sb.WriteString("&gt;")
		case r == '"':
			sb.WriteString("&quot;")
		case r == '\t':
			sb.WriteString("&#9;")
		case r == '\n':
			sb.WriteString("&#10;")
		case r == '\r':
			sb.WriteString("&#13;")
		case r < 0x20, r == 0xFFFE, r == 0xFFFF, r == utf8.RuneError:
			// not representable in XML 1.0 (or invalid UTF-8): drop
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// Itoa formats an integer.
func Itoa(n int64) string { return strconv.FormatInt(n, 10) }
