// SPDX-License-Identifier: Apache-2.0

package ooxml

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Relationship types.
const (
	relBase           = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	RelOfficeDocument = relBase + "officeDocument"
	RelSlide          = relBase + "slide"
	RelSlideMaster    = relBase + "slideMaster"
	RelSlideLayout    = relBase + "slideLayout"
	RelTheme          = relBase + "theme"
	RelPresProps      = relBase + "presProps"
	RelViewProps      = relBase + "viewProps"
	RelTableStyles    = relBase + "tableStyles"
	RelNotesMaster    = relBase + "notesMaster"
	RelNotesSlide     = relBase + "notesSlide"
	RelImage          = relBase + "image"
	RelHyperlink      = relBase + "hyperlink"
	RelFont           = relBase + "font"
	RelExtProps       = relBase + "extended-properties"
	RelCoreProps      = "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"
)

// Content types.
const (
	ctPml            = "application/vnd.openxmlformats-officedocument.presentationml."
	CTPresentation   = ctPml + "presentation.main+xml"
	CTSlide          = ctPml + "slide+xml"
	CTSlideLayout    = ctPml + "slideLayout+xml"
	CTSlideMaster    = ctPml + "slideMaster+xml"
	CTNotesMaster    = ctPml + "notesMaster+xml"
	CTNotesSlide     = ctPml + "notesSlide+xml"
	CTPresProps      = ctPml + "presProps+xml"
	CTViewProps      = ctPml + "viewProps+xml"
	CTTableStyles    = ctPml + "tableStyles+xml"
	CTTheme          = "application/vnd.openxmlformats-officedocument.theme+xml"
	CTCoreProps      = "application/vnd.openxmlformats-package.core-properties+xml"
	CTExtProps       = "application/vnd.openxmlformats-officedocument.extended-properties+xml"
	CTRels           = "application/vnd.openxmlformats-package.relationships+xml"
	CTFontData       = "application/x-fontdata"
	nsContentTypes   = "http://schemas.openxmlformats.org/package/2006/content-types"
	nsRelationships  = "http://schemas.openxmlformats.org/package/2006/relationships"
	contentTypesName = "[Content_Types].xml"
)

// Rel is one relationship.
type Rel struct {
	ID       string
	Type     string
	Target   string // as written in the .rels file
	External bool
}

// Package is an in-memory OPC package.
type Package struct {
	// Parts maps a part name without a leading slash ("ppt/presentation.xml")
	// to its content. Relationship parts and [Content_Types].xml are not
	// stored here; they are generated from Rels, Defaults and Overrides.
	Parts map[string][]byte
	// Rels maps a source part name to its relationships. "" is the package root.
	Rels map[string][]Rel
	// Defaults maps a lower-case extension to a content type.
	Defaults map[string]string
	// Overrides maps a part name to a content type.
	Overrides map[string]string
}

// NewPackage returns an empty package with the rels and xml defaults.
func NewPackage() *Package {
	return &Package{
		Parts:     map[string][]byte{},
		Rels:      map[string][]Rel{},
		Defaults:  map[string]string{"rels": CTRels, "xml": "application/xml"},
		Overrides: map[string]string{},
	}
}

// AddPart adds or replaces a part. An empty contentType relies on the
// extension default.
func (p *Package) AddPart(name, contentType string, data []byte) {
	p.Parts[name] = data
	if contentType != "" {
		p.Overrides[name] = contentType
	}
}

// AddRel adds a relationship from source and returns its new ID.
func (p *Package) AddRel(source, typ, target string, external bool) string {
	max := 0
	for _, r := range p.Rels[source] {
		if strings.HasPrefix(r.ID, "rId") {
			if n, err := strconv.Atoi(r.ID[3:]); err == nil && n > max {
				max = n
			}
		}
	}
	id := "rId" + strconv.Itoa(max+1)
	p.Rels[source] = append(p.Rels[source], Rel{ID: id, Type: typ, Target: target, External: external})
	return id
}

// AddPartRel adds an internal relationship from source to the part dest,
// using a relative target.
func (p *Package) AddPartRel(source, typ, dest string) string {
	return p.AddRel(source, typ, RelTarget(source, dest), false)
}

// ContentType returns the content type of a part, or "".
func (p *Package) ContentType(name string) string {
	if ct, ok := p.Overrides[name]; ok {
		return ct
	}
	return p.Defaults[extOf(name)]
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

// ResolveTarget turns a relationship target into a part name.
func ResolveTarget(source, target string) string {
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target = target[:i]
	}
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return strings.TrimPrefix(path.Join(path.Dir(source), target), "/")
}

// RelTarget returns the relative target that leads from source to dest.
func RelTarget(source, dest string) string {
	if source == "" {
		return dest
	}
	from := strings.Split(path.Dir(source), "/")
	if from[0] == "." {
		from = nil
	}
	to := strings.Split(dest, "/")
	i := 0
	for i < len(from) && i < len(to)-1 && from[i] == to[i] {
		i++
	}
	return strings.Repeat("../", len(from)-i) + strings.Join(to[i:], "/")
}

func relsPath(source string) string {
	if source == "" {
		return "_rels/.rels"
	}
	return path.Join(path.Dir(source), "_rels", path.Base(source)+".rels")
}

func relsSource(relsName string) (string, bool) {
	dir, file := path.Split(relsName)
	if !strings.HasSuffix(file, ".rels") || path.Base(dir) != "_rels" {
		return "", false
	}
	parent := path.Dir(path.Clean(dir))
	if parent == "." {
		parent = ""
	}
	base := strings.TrimSuffix(file, ".rels")
	if base == "" {
		return "", parent == ""
	}
	return path.Join(parent, base), true
}

// RelsOfType returns the relationships of source with the given type.
func (p *Package) RelsOfType(source, typ string) []Rel {
	var out []Rel
	for _, r := range p.Rels[source] {
		if r.Type == typ {
			out = append(out, r)
		}
	}
	return out
}

// GC removes every part that cannot be reached from the package root through
// internal relationships.
func (p *Package) GC() {
	seen := map[string]bool{}
	queue := []string{""}
	for len(queue) > 0 {
		src := queue[0]
		queue = queue[1:]
		for _, r := range p.Rels[src] {
			if r.External {
				continue
			}
			t := ResolveTarget(src, r.Target)
			if _, ok := p.Parts[t]; ok && !seen[t] {
				seen[t] = true
				queue = append(queue, t)
			}
		}
	}
	for name := range p.Parts {
		if !seen[name] {
			delete(p.Parts, name)
			delete(p.Overrides, name)
		}
	}
	for src := range p.Rels {
		if src != "" && !seen[src] {
			delete(p.Rels, src)
		}
	}
}

var zipEpoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// WriteZip writes the package as a zip archive. The output is deterministic:
// entries have a fixed timestamp and a fixed order.
func (p *Package) WriteZip(w io.Writer) error {
	zw := zip.NewWriter(w)
	add := func(name string, data []byte) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.Modified = zipEpoch
		f, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	if err := add(contentTypesName, p.contentTypesXML()); err != nil {
		return err
	}
	if err := add(relsPath(""), relsXML(p.Rels[""])); err != nil {
		return err
	}
	names := make([]string, 0, len(p.Parts)*2)
	files := map[string][]byte{}
	for name, data := range p.Parts {
		names = append(names, name)
		files[name] = data
		if rels := p.Rels[name]; len(rels) > 0 {
			rp := relsPath(name)
			names = append(names, rp)
			files[rp] = relsXML(rels)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := add(name, files[name]); err != nil {
			return err
		}
	}
	return zw.Close()
}

func (p *Package) contentTypesXML() []byte {
	var b Builder
	b.Raw(XMLHeader).Open("Types", "xmlns", nsContentTypes)
	exts := make([]string, 0, len(p.Defaults))
	for e := range p.Defaults {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	for _, e := range exts {
		b.Empty("Default", "Extension", e, "ContentType", p.Defaults[e])
	}
	names := make([]string, 0, len(p.Overrides))
	for n := range p.Overrides {
		if _, ok := p.Parts[n]; ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		b.Empty("Override", "PartName", "/"+n, "ContentType", p.Overrides[n])
	}
	b.Close("Types")
	return b.Bytes()
}

func relsXML(rels []Rel) []byte {
	var b Builder
	b.Raw(XMLHeader).Open("Relationships", "xmlns", nsRelationships)
	for _, r := range rels {
		if r.External {
			b.Empty("Relationship", "Id", r.ID, "Type", r.Type, "Target", r.Target, "TargetMode", "External")
		} else {
			b.Empty("Relationship", "Id", r.ID, "Type", r.Type, "Target", r.Target)
		}
	}
	b.Close("Relationships")
	return b.Bytes()
}

type ctFile struct {
	Defaults []struct {
		Extension   string `xml:"Extension,attr"`
		ContentType string `xml:"ContentType,attr"`
	} `xml:"Default"`
	Overrides []struct {
		PartName    string `xml:"PartName,attr"`
		ContentType string `xml:"ContentType,attr"`
	} `xml:"Override"`
}

type relsFile struct {
	Rels []struct {
		ID         string `xml:"Id,attr"`
		Type       string `xml:"Type,attr"`
		Target     string `xml:"Target,attr"`
		TargetMode string `xml:"TargetMode,attr"`
	} `xml:"Relationship"`
}

// maxPartSize bounds a single decompressed part (guards against zip bombs).
const maxPartSize = 512 << 20

// ReadPackage parses a zip archive into a Package.
func ReadPackage(data []byte) (*Package, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("ooxml: not a zip package: %w", err)
	}
	p := NewPackage()
	sawCT := false
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("ooxml: %s: %w", name, err)
		}
		body, err := io.ReadAll(io.LimitReader(rc, maxPartSize+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("ooxml: %s: %w", name, err)
		}
		if len(body) > maxPartSize {
			return nil, fmt.Errorf("ooxml: %s: part too large", name)
		}
		if name == contentTypesName {
			var ct ctFile
			if err := xml.Unmarshal(body, &ct); err != nil {
				return nil, fmt.Errorf("ooxml: %s: %w", name, err)
			}
			for _, d := range ct.Defaults {
				p.Defaults[strings.ToLower(d.Extension)] = d.ContentType
			}
			for _, o := range ct.Overrides {
				p.Overrides[strings.TrimPrefix(o.PartName, "/")] = o.ContentType
			}
			sawCT = true
			continue
		}
		if src, ok := relsSource(name); ok {
			var rf relsFile
			if err := xml.Unmarshal(body, &rf); err != nil {
				return nil, fmt.Errorf("ooxml: %s: %w", name, err)
			}
			rels := make([]Rel, 0, len(rf.Rels))
			for _, r := range rf.Rels {
				rels = append(rels, Rel{ID: r.ID, Type: r.Type, Target: r.Target, External: r.TargetMode == "External"})
			}
			p.Rels[src] = rels
			continue
		}
		p.Parts[name] = body
	}
	if !sawCT {
		return nil, fmt.Errorf("ooxml: missing %s", contentTypesName)
	}
	return p, nil
}
