// SPDX-License-Identifier: Apache-2.0

package htmltopptx

import (
	"path/filepath"

	"github.com/gomcpgo/htmltopptx/internal/extract"
)

// Source is one HTML input. Create one with File, URL or HTML.
type Source interface {
	source() (extract.Source, error)
}

type fileSource string
type urlSource string
type htmlSource struct {
	html    []byte
	baseDir string
}

// File loads a local HTML file. Relative resources resolve against the
// file's own directory.
func File(path string) Source { return fileSource(path) }

// URL loads an http(s):// or file:// URL.
func URL(u string) Source { return urlSource(u) }

// HTML loads an in-memory document. Relative resources resolve against
// baseDir (a <base href> is injected if the document has none).
func HTML(b []byte, baseDir string) Source { return htmlSource{html: b, baseDir: baseDir} }

func (f fileSource) source() (extract.Source, error) {
	abs, err := filepath.Abs(string(f))
	if err != nil {
		return extract.Source{}, err
	}
	return extract.Source{URL: extract.FileURL(abs), Label: string(f)}, nil
}

func (u urlSource) source() (extract.Source, error) {
	return extract.Source{URL: string(u), Label: string(u)}, nil
}

func (h htmlSource) source() (extract.Source, error) {
	b := h.html
	if b == nil {
		b = []byte{}
	}
	return extract.Source{HTML: b, BaseDir: h.baseDir, Label: "inline HTML"}, nil
}
