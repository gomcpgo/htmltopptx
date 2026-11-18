// SPDX-License-Identifier: Apache-2.0

package ooxml

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
)

var (
	reCNvPrID = regexp.MustCompile(`<p:cNvPr\b[^>]*?\bid="(\d+)"`)
	reSldID   = regexp.MustCompile(`<p:sldId\b[^>]*?\bid="(\d+)"`)
	reRIDUse  = regexp.MustCompile(`\br:(?:id|embed|link|pict)="([^"]*)"`)
)

// Validate checks the structural consistency of a .pptx: every part has a
// content type, every XML part is well-formed, every internal relationship
// target exists, every r:id used in a part is declared, relationship IDs are
// unique, shape IDs are unique within each slide, and slide IDs are unique.
// It returns all problems found, joined.
func Validate(zipBytes []byte) error {
	p, err := ReadPackage(zipBytes)
	if err != nil {
		return err
	}
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	names := make([]string, 0, len(p.Parts))
	for n := range p.Parts {
		names = append(names, n)
	}
	sort.Strings(names)

	doc := p.RelsOfType("", RelOfficeDocument)
	if len(doc) != 1 {
		bad("package root has %d main document relationships, want 1", len(doc))
	}

	for _, name := range names {
		body := p.Parts[name]
		ct := p.ContentType(name)
		if ct == "" {
			bad("%s: no content type", name)
		}
		isXML := strings.HasSuffix(ct, "xml")
		if isXML {
			if err := wellFormed(body); err != nil {
				bad("%s: malformed XML: %v", name, err)
			}
		}
		ids := map[string]bool{}
		for _, r := range p.Rels[name] {
			if ids[r.ID] {
				bad("%s: duplicate relationship ID %s", name, r.ID)
			}
			ids[r.ID] = true
			if r.External {
				continue
			}
			if t := ResolveTarget(name, r.Target); p.Parts[t] == nil {
				if _, ok := p.Parts[t]; !ok {
					bad("%s: relationship %s points to missing part %s", name, r.ID, t)
				}
			}
		}
		if isXML && strings.HasPrefix(ct, ctPml) {
			for _, m := range reRIDUse.FindAllSubmatch(body, -1) {
				if id := string(m[1]); id != "" && !ids[id] {
					bad("%s: undeclared relationship ID %s", name, id)
				}
			}
		}
		if ct == CTSlide || ct == CTNotesSlide {
			if dup := firstDup(reCNvPrID.FindAllSubmatch(body, -1)); dup != "" {
				bad("%s: duplicate shape ID %s", name, dup)
			}
		}
		if ct == CTPresentation {
			if dup := firstDup(reSldID.FindAllSubmatch(body, -1)); dup != "" {
				bad("%s: duplicate slide ID %s", name, dup)
			}
		}
	}
	for src := range p.Rels {
		if src == "" {
			continue
		}
		if _, ok := p.Parts[src]; !ok {
			bad("relationships exist for missing part %s", src)
		}
	}
	for _, r := range p.Rels[""] {
		if !r.External {
			if _, ok := p.Parts[ResolveTarget("", r.Target)]; !ok {
				bad("package root: relationship %s points to missing part %s", r.ID, r.Target)
			}
		}
	}
	for name := range p.Overrides {
		if _, ok := p.Parts[name]; !ok {
			bad("content type override for missing part %s", name)
		}
	}
	return errors.Join(errs...)
}

func firstDup(matches [][][]byte) string {
	seen := map[string]bool{}
	for _, m := range matches {
		id := string(m[1])
		if seen[id] {
			return id
		}
		seen[id] = true
	}
	return ""
}

func wellFormed(body []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(body))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
