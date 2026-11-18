// SPDX-License-Identifier: Apache-2.0

package ooxml

import "strconv"

// EmptySpTree is the mandatory root group of a shape tree.
const EmptySpTree = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr>` +
	`<p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>`

const clrMap = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" ` +
	`accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`

// NewBase builds the built-in base package: a neutral theme, one master, and
// a single Blank layout, with no slides. cx and cy are the slide size in EMU.
// font is the theme's major and minor Latin typeface ("" = Arial).
func NewBase(cx, cy int64, font string) *Package {
	if font == "" {
		font = "Arial"
	}
	p := NewPackage()
	const pres = "ppt/presentation.xml"

	p.AddPart(pres, CTPresentation, []byte(presentationXML(cx, cy)))
	p.AddRel("", RelOfficeDocument, pres, false)
	p.AddPart("docProps/core.xml", CTCoreProps, coreXML("", ""))
	p.AddRel("", RelCoreProps, "docProps/core.xml", false)
	p.AddPart("docProps/app.xml", CTExtProps, []byte(XMLHeader+
		`<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties">`+
		`<Application>htmltopptx</Application></Properties>`))
	p.AddRel("", RelExtProps, "docProps/app.xml", false)

	const master = "ppt/slideMasters/slideMaster1.xml"
	const layout = "ppt/slideLayouts/slideLayout1.xml"
	const theme = "ppt/theme/theme1.xml"

	p.AddPart(master, CTSlideMaster, []byte(masterXML()))
	p.AddPart(layout, CTSlideLayout, []byte(XMLHeader+`<p:sldLayout`+nsDecl+` type="blank" preserve="1">`+
		`<p:cSld name="Blank"><p:spTree>`+EmptySpTree+`</p:spTree></p:cSld>`+
		`<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`))
	p.AddPart(theme, CTTheme, []byte(themeXML(font)))
	p.AddPart("ppt/presProps.xml", CTPresProps, []byte(XMLHeader+`<p:presentationPr`+nsDecl+`/>`))
	p.AddPart("ppt/viewProps.xml", CTViewProps, []byte(XMLHeader+`<p:viewPr`+nsDecl+`/>`))
	p.AddPart("ppt/tableStyles.xml", CTTableStyles, []byte(XMLHeader+
		`<a:tblStyleLst xmlns:a="`+NsA+`" def="{5C22544A-7EE6-4342-B048-85BB5E4F8D38}"/>`))

	p.AddPartRel(pres, RelSlideMaster, master) // rId1
	p.AddPartRel(pres, RelPresProps, "ppt/presProps.xml")
	p.AddPartRel(pres, RelViewProps, "ppt/viewProps.xml")
	p.AddPartRel(pres, RelTheme, theme)
	p.AddPartRel(pres, RelTableStyles, "ppt/tableStyles.xml")
	p.AddPartRel(master, RelSlideLayout, layout) // rId1
	p.AddPartRel(master, RelTheme, theme)
	p.AddPartRel(layout, RelSlideMaster, master)
	return p
}

func presentationXML(cx, cy int64) string {
	var b Builder
	b.Raw(XMLHeader).Raw(`<p:presentation` + nsDecl + ` saveSubsetFonts="1">`)
	b.Raw(`<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>`)
	b.Empty("p:sldSz", "cx", Itoa(cx), "cy", Itoa(cy))
	// Notes pages are portrait, with the long side matching the slide width.
	b.Raw(`<p:notesSz cx="6858000" cy="9144000"/>`)
	b.Raw(`<p:defaultTextStyle><a:defPPr><a:defRPr lang="en-US"/></a:defPPr>`)
	for lvl := 1; lvl <= 9; lvl++ {
		tag := "a:lvl" + strconv.Itoa(lvl) + "pPr"
		b.Open(tag, "marL", strconv.Itoa((lvl-1)*457200), "algn", "l", "defTabSz", "914400",
			"rtl", "0", "eaLnBrk", "1", "latinLnBrk", "0", "hangingPunct", "1")
		b.Raw(`<a:defRPr sz="1800" kern="1200"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill>` +
			`<a:latin typeface="+mn-lt"/><a:ea typeface="+mn-ea"/><a:cs typeface="+mn-cs"/></a:defRPr>`)
		b.Close(tag)
	}
	b.Raw(`</p:defaultTextStyle></p:presentation>`)
	return b.String()
}

func masterXML() string {
	style := func(sz, font string) string {
		return `<a:lvl1pPr marL="0" indent="0" algn="l" defTabSz="914400" rtl="0" eaLnBrk="1" latinLnBrk="0" hangingPunct="1">` +
			`<a:buNone/><a:defRPr sz="` + sz + `" kern="1200"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill>` +
			`<a:latin typeface="+` + font + `-lt"/><a:ea typeface="+` + font + `-ea"/><a:cs typeface="+` + font + `-cs"/></a:defRPr></a:lvl1pPr>`
	}
	return XMLHeader + `<p:sldMaster` + nsDecl + `>` +
		`<p:cSld><p:bg><p:bgRef idx="1001"><a:schemeClr val="bg1"/></p:bgRef></p:bg>` +
		`<p:spTree>` + EmptySpTree + `</p:spTree></p:cSld>` + clrMap +
		`<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst>` +
		`<p:txStyles><p:titleStyle>` + style("4400", "mj") + `</p:titleStyle>` +
		`<p:bodyStyle>` + style("1800", "mn") + `</p:bodyStyle>` +
		`<p:otherStyle>` + style("1800", "mn") + `</p:otherStyle></p:txStyles></p:sldMaster>`
}

func themeXML(font string) string {
	f := Escape(font)
	fonts := func(tag string) string {
		return `<a:` + tag + `><a:latin typeface="` + f + `"/><a:ea typeface=""/><a:cs typeface=""/></a:` + tag + `>`
	}
	const ph = `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	ln := func(w string) string {
		return `<a:ln w="` + w + `" cap="flat" cmpd="sng" algn="ctr">` + ph + `<a:prstDash val="solid"/></a:ln>`
	}
	const effect = `<a:effectStyle><a:effectLst/></a:effectStyle>`
	return XMLHeader + `<a:theme xmlns:a="` + NsA + `" name="htmltopptx"><a:themeElements>` +
		`<a:clrScheme name="Office">` +
		`<a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1>` +
		`<a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1>` +
		`<a:dk2><a:srgbClr val="44546A"/></a:dk2><a:lt2><a:srgbClr val="E7E6E6"/></a:lt2>` +
		`<a:accent1><a:srgbClr val="4472C4"/></a:accent1><a:accent2><a:srgbClr val="ED7D31"/></a:accent2>` +
		`<a:accent3><a:srgbClr val="A5A5A5"/></a:accent3><a:accent4><a:srgbClr val="FFC000"/></a:accent4>` +
		`<a:accent5><a:srgbClr val="5B9BD5"/></a:accent5><a:accent6><a:srgbClr val="70AD47"/></a:accent6>` +
		`<a:hlink><a:srgbClr val="0563C1"/></a:hlink><a:folHlink><a:srgbClr val="954F72"/></a:folHlink>` +
		`</a:clrScheme>` +
		`<a:fontScheme name="htmltopptx">` + fonts("majorFont") + fonts("minorFont") + `</a:fontScheme>` +
		`<a:fmtScheme name="Office">` +
		`<a:fillStyleLst>` + ph + ph + ph + `</a:fillStyleLst>` +
		`<a:lnStyleLst>` + ln("6350") + ln("12700") + ln("19050") + `</a:lnStyleLst>` +
		`<a:effectStyleLst>` + effect + effect + effect + `</a:effectStyleLst>` +
		`<a:bgFillStyleLst>` + ph + ph + ph + `</a:bgFillStyleLst>` +
		`</a:fmtScheme></a:themeElements><a:objectDefaults/><a:extraClrSchemeLst/></a:theme>`
}

func coreXML(title, author string) []byte {
	var b Builder
	b.Raw(XMLHeader).Raw(`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" ` +
		`xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">`)
	b.Elem("dc:title", title)
	b.Elem("dc:creator", author)
	b.Raw(`</cp:coreProperties>`)
	return b.Bytes()
}

func notesMasterXML() string {
	return XMLHeader + `<p:notesMaster` + nsDecl + `>` +
		`<p:cSld><p:bg><p:bgRef idx="1001"><a:schemeClr val="bg1"/></p:bgRef></p:bg><p:spTree>` + EmptySpTree +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image Placeholder 1"/>` +
		`<p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph type="sldImg" idx="2"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr><a:xfrm><a:off x="685800" y="1143000"/><a:ext cx="5486400" cy="3086100"/></a:xfrm>` +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/>` +
		`<a:ln w="12700"><a:solidFill><a:prstClr val="black"/></a:solidFill></a:ln></p:spPr></p:sp>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes Placeholder 2"/>` +
		`<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph type="body" sz="quarter" idx="3"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr><a:xfrm><a:off x="685800" y="4400550"/><a:ext cx="5486400" cy="3600450"/></a:xfrm>` +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:txBody><a:bodyPr vert="horz" lIns="91440" tIns="45720" rIns="91440" bIns="45720" rtlCol="0"/><a:lstStyle/>` +
		`<a:p><a:pPr lvl="0"/><a:r><a:rPr lang="en-US"/><a:t>Notes</a:t></a:r></a:p></p:txBody></p:sp>` +
		`</p:spTree></p:cSld>` + clrMap +
		`<p:notesStyle><a:lvl1pPr marL="0" algn="l" defTabSz="914400" rtl="0" eaLnBrk="1" latinLnBrk="0" hangingPunct="1">` +
		`<a:defRPr sz="1200" kern="1200"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill>` +
		`<a:latin typeface="+mn-lt"/><a:ea typeface="+mn-ea"/><a:cs typeface="+mn-cs"/></a:defRPr></a:lvl1pPr></p:notesStyle>` +
		`</p:notesMaster>`
}

func notesSlideXML(text string) []byte {
	var b Builder
	b.Raw(XMLHeader).Raw(`<p:notes` + nsDecl + `><p:cSld><p:spTree>` + EmptySpTree +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image Placeholder 1"/>` +
		`<p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes Placeholder 2"/>` +
		`<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/>`)
	for _, line := range splitLines(text) {
		if line == "" {
			b.Raw(`<a:p/>`)
			continue
		}
		b.Raw(`<a:p><a:r><a:rPr lang="en-US"/><a:t>`).Text(line).Raw(`</a:t></a:r></a:p>`)
	}
	b.Raw(`</p:txBody></p:sp></p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:notes>`)
	return b.Bytes()
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, trimCR(s[start:i]))
			start = i + 1
		}
	}
	return append(out, trimCR(s[start:]))
}

func trimCR(s string) string {
	for len(s) > 0 && s[len(s)-1] == '\r' {
		s = s[:len(s)-1]
	}
	return s
}
