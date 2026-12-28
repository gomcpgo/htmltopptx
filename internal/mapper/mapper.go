// SPDX-License-Identifier: Apache-2.0

// Package mapper turns scene nodes into PresentationML slide XML. It is the
// only place where CSS px become EMU and points.
package mapper

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/gomcpgo/htmltopptx/internal/ooxml"
	"github.com/gomcpgo/htmltopptx/scene"
)

// Options configures a Mapper.
type Options struct {
	// K is the scale in EMU per CSS px (9525 at the default slide size).
	K float64
	// OffX and OffY shift everything, in EMU (used when a template has a
	// different aspect ratio and the content is centred).
	OffX, OffY int64
	// PreserveLines reproduces Chrome's line breaks instead of letting
	// PowerPoint re-wrap.
	PreserveLines bool
	// WrapSlack is the most width, as a fraction of the box, that a text
	// area may gain or lose (see wrapExtra). 0 disables it.
	WrapSlack float64
	// NoBaselineShift turns off the baseline calibration (BaselineShift).
	NoBaselineShift bool
	// NoGroup flattens all groups.
	NoGroup bool
	// FontMap maps "family" or "family:weight" to a PPTX typeface.
	FontMap map[string]string
	// TitleKern is the kern written on title runs (hundredths of a point):
	// the kerning plain text boxes get from the deck's default text style.
	TitleKern int64
}

// Context lets the mapper register the media and hyperlinks a slide uses.
type Context interface {
	// AddMedia returns the relationship ID for a Deck.Media key.
	AddMedia(key string) (rID string, ok bool)
	// AddLink returns the relationship ID for an external URL.
	AddLink(url string) string
}

// Warning is an approximation made while mapping.
type Warning struct {
	Code    string
	Slide   int
	Element string
	Message string
}

// Typeface reports which styles of a typeface the deck uses.
type Typeface struct {
	Name                              string
	Regular, Bold, Italic, BoldItalic bool
}

// Mapper maps the slides of one deck.
type Mapper struct {
	opts     Options
	fontMap  map[string]string // lower-cased keys
	warnings []Warning
	warned   map[string]bool
	used     map[string]*Typeface
}

// New returns a Mapper.
func New(opts Options) *Mapper {
	if opts.K <= 0 {
		opts.K = 9525
	}
	return &Mapper{
		opts:    opts,
		fontMap: lowerKeys(opts.FontMap),
		warned:  map[string]bool{},
		used:    map[string]*Typeface{},
	}
}

// Warnings returns the warnings raised so far.
func (m *Mapper) Warnings() []Warning { return m.warnings }

// Typefaces returns the typefaces used so far, sorted by name.
func (m *Mapper) Typefaces() []Typeface {
	out := make([]Typeface, 0, len(m.used))
	for _, t := range m.used {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func lowerKeys(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return out
}

// LookupFont applies a FontMap. It looks up "family:weight" first, then
// "family" (case-insensitive). weightMapped reports a weight-specific hit, in
// which case the typeface already carries the weight and bold must be off.
func LookupFont(fontMap map[string]string, family string, weight int) (typeface string, weightMapped bool) {
	return lookupFont(lowerKeys(fontMap), family, weight)
}

func lookupFont(lower map[string]string, family string, weight int) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(family))
	if weight > 0 {
		if v, ok := lower[key+":"+strconv.Itoa(weight)]; ok && v != "" {
			return v, true
		}
	}
	if v, ok := lower[key]; ok && v != "" {
		return v, false
	}
	return family, false
}

// slideState is the per-slide mapping state.
type slideState struct {
	m      *Mapper
	ctx    Context
	idx    int
	nextID int
	// runIndex counts text runs across all shapes and table cells on the slide.
	runIndex int
	// titled is set once the slide's title placeholder has been written.
	titled bool
	// explicit is set while the title's text is written: every text
	// property is spelled out, so none comes from the template's title style.
	explicit bool
}

func (st *slideState) id() string {
	st.nextID++
	return strconv.Itoa(st.nextID)
}

func (st *slideState) warn(code, element, msg string) {
	st.m.warnings = append(st.m.warnings, Warning{Code: code, Slide: st.idx, Element: element, Message: msg})
}

// Slide maps one slide (idx is 1-based) to a complete slide part.
func (m *Mapper) Slide(idx int, s *scene.Slide, ctx Context) []byte {
	st := &slideState{m: m, ctx: ctx, idx: idx, nextID: 1}
	var b ooxml.Builder
	b.Raw(ooxml.XMLHeader)
	b.Open("p:sld", "xmlns:a", ooxml.NsA, "xmlns:r", ooxml.NsR, "xmlns:p", ooxml.NsP)
	b.Open("p:cSld")
	if s.Background != nil && fillVisible(s.Background) {
		b.Open("p:bg").Open("p:bgPr")
		st.fill(&b, s.Background, 1)
		b.Raw("<a:effectLst/>").Close("p:bgPr").Close("p:bg")
	}
	b.Open("p:spTree").Raw(ooxml.EmptySpTree)
	for i := range s.Nodes {
		st.node(&b, &s.Nodes[i])
	}
	b.Close("p:spTree").Close("p:cSld")
	b.Raw("<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>").Close("p:sld")
	return b.Bytes()
}

// ---- units ----

func (m *Mapper) emu(px float64) int64 { return int64(math.Round(px * m.opts.K)) }

// centi returns hundredths of a point for a length in px.
func (m *Mapper) centi(px float64) int64 { return int64(math.Round(px * m.opts.K / 127)) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func opacityOf(n *scene.Node) float64 {
	// 0 only arises from an unset field (invisible elements are never
	// extracted), so it means "opaque".
	if n.Opacity <= 0 || n.Opacity > 1 {
		return 1
	}
	return n.Opacity
}

// GradientAngle converts a CSS gradient angle (0 = to top, clockwise) into a
// DrawingML a:lin angle in 60000ths of a degree (0 = left to right).
func GradientAngle(cssDeg float64) int64 {
	d := math.Mod(cssDeg-90, 360)
	if d < 0 {
		d += 360
	}
	v := int64(math.Round(d * 60000))
	if v >= 21600000 {
		v -= 21600000
	}
	return v
}

// RoundRectAdj converts a uniform corner radius to the roundRect adjust value.
func RoundRectAdj(r, w, h float64) int64 {
	side := math.Min(w, h)
	if side <= 0 {
		return 0
	}
	return int64(math.Round(clamp(r/side*100000, 0, 50000)))
}

// Rotation converts clockwise degrees to 60000ths of a degree in [0, 360).
func Rotation(deg float64) int64 {
	d := math.Mod(deg, 360)
	if d < 0 {
		d += 360
	}
	v := int64(math.Round(d * 60000))
	if v >= 21600000 {
		v -= 21600000
	}
	return v
}

// ---- nodes ----

// node writes n and returns the number of top-level elements written.
func (st *slideState) node(b *ooxml.Builder, n *scene.Node) int {
	switch n.Kind {
	case scene.KindGroup:
		return st.group(b, n.Name, func(cb *ooxml.Builder) (int, scene.Rect) {
			count := 0
			for i := range n.Children {
				count += st.node(cb, &n.Children[i])
			}
			return count, bounds(n)
		})
	case scene.KindShape, scene.KindText:
		return st.shape(b, n)
	case scene.KindImage, scene.KindSVG, scene.KindRaster:
		return st.picture(b, n)
	case scene.KindTable:
		return st.table(b, n)
	}
	return 0
}

// group wraps whatever body writes in a p:grpSp, unless grouping is off,
// fewer than two elements were written, or they include the title
// placeholder: PowerPoint does not take a placeholder inside a group as the
// slide's title. Group children use slide coordinates, so writing them
// without the group changes nothing on the slide.
func (st *slideState) group(b *ooxml.Builder, name string, body func(*ooxml.Builder) (int, scene.Rect)) int {
	var cb ooxml.Builder
	titled := st.titled
	count, box := body(&cb)
	if count == 0 {
		return 0
	}
	if count == 1 || st.m.opts.NoGroup || st.titled != titled {
		b.Raw(cb.String())
		return count
	}
	if name == "" {
		name = "group"
	}
	b.Open("p:grpSp").Open("p:nvGrpSpPr")
	b.Empty("p:cNvPr", "id", st.id(), "name", name)
	b.Raw("<p:cNvGrpSpPr/><p:nvPr/>").Close("p:nvGrpSpPr")
	x, y, cx, cy := st.rect(box)
	if cx < 1 {
		cx = 1
	}
	if cy < 1 {
		cy = 1
	}
	b.Open("p:grpSpPr").Open("a:xfrm")
	b.Empty("a:off", "x", itoa(x), "y", itoa(y)).Empty("a:ext", "cx", itoa(cx), "cy", itoa(cy))
	b.Empty("a:chOff", "x", itoa(x), "y", itoa(y)).Empty("a:chExt", "cx", itoa(cx), "cy", itoa(cy))
	b.Close("a:xfrm").Close("p:grpSpPr")
	b.Raw(cb.String())
	b.Close("p:grpSp")
	return 1
}

func bounds(n *scene.Node) scene.Rect {
	if n.Kind != scene.KindGroup || len(n.Children) == 0 {
		return n.Box
	}
	var u scene.Rect
	first := true
	for i := range n.Children {
		c := bounds(&n.Children[i])
		if first {
			u, first = c, false
			continue
		}
		x0, y0 := math.Min(u.X, c.X), math.Min(u.Y, c.Y)
		x1, y1 := math.Max(u.X+u.W, c.X+c.W), math.Max(u.Y+u.H, c.Y+c.H)
		u = scene.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	return u
}

// rect converts a px box to EMU. The extent is derived from the rounded
// edges so that adjacent boxes stay adjacent.
func (st *slideState) rect(r scene.Rect) (x, y, cx, cy int64) {
	m := st.m
	x0, y0 := m.emu(r.X), m.emu(r.Y)
	cx, cy = m.emu(r.X+r.W)-x0, m.emu(r.Y+r.H)-y0
	if cx < 0 {
		cx = 0
	}
	if cy < 0 {
		cy = 0
	}
	return m.opts.OffX + x0, m.opts.OffY + y0, cx, cy
}

func (st *slideState) xfrm(b *ooxml.Builder, tag string, box scene.Rect, rotate float64) {
	x, y, cx, cy := st.rect(box)
	if rot := Rotation(rotate); rot != 0 {
		b.Open(tag, "rot", itoa(rot))
	} else {
		b.Open(tag)
	}
	b.Empty("a:off", "x", itoa(x), "y", itoa(y)).Empty("a:ext", "cx", itoa(cx), "cy", itoa(cy))
	b.Close(tag)
}

func (st *slideState) cNvPr(b *ooxml.Builder, name, descr, link string) {
	attrs := []string{"id", st.id(), "name", name}
	if descr != "" {
		attrs = append(attrs, "descr", descr)
	}
	if link == "" {
		b.Empty("p:cNvPr", attrs...)
		return
	}
	b.Open("p:cNvPr", attrs...)
	b.Empty("a:hlinkClick", "r:id", st.ctx.AddLink(link))
	b.Close("p:cNvPr")
}

func nodeName(n *scene.Node) string {
	if n.Name != "" {
		return n.Name
	}
	return string(n.Kind)
}

// ---- colours, fills, lines, effects ----

func hex(c scene.RGBA) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[c.R>>4], digits[c.R&15], digits[c.G>>4], digits[c.G&15], digits[c.B>>4], digits[c.B&15]})
}

// Alpha converts an alpha in 0..1 to DrawingML 1000ths of a percent.
func Alpha(a float64) int64 { return int64(math.Round(clamp(a, 0, 1) * 100000)) }

func colour(b *ooxml.Builder, c scene.RGBA, opacity float64) {
	a := Alpha(c.A * opacity)
	if a >= 100000 {
		b.Empty("a:srgbClr", "val", hex(c))
		return
	}
	b.Open("a:srgbClr", "val", hex(c)).Empty("a:alpha", "val", itoa(a)).Close("a:srgbClr")
}

func solid(b *ooxml.Builder, c scene.RGBA, opacity float64) {
	b.Open("a:solidFill")
	colour(b, c, opacity)
	b.Close("a:solidFill")
}

func fillVisible(f *scene.Fill) bool {
	if f == nil {
		return false
	}
	switch f.Kind {
	case scene.FillSolid:
		return f.Color.A > 0
	case scene.FillLinear:
		return len(f.Stops) >= 2
	case scene.FillImage:
		return f.Image != nil && f.Image.Media != ""
	}
	return false
}

func frac(v float64) string { return itoa(int64(math.Round(clamp(v, 0, 1) * 100000))) }

func rectAttrs(v [4]float64) []string {
	return []string{"l", frac(v[0]), "t", frac(v[1]), "r", frac(v[2]), "b", frac(v[3])}
}

func anyNonZero(v [4]float64) bool {
	return v[0] > 1e-6 || v[1] > 1e-6 || v[2] > 1e-6 || v[3] > 1e-6
}

// fill writes one of the EG_FillProperties elements.
func (st *slideState) fill(b *ooxml.Builder, f *scene.Fill, opacity float64) {
	if !fillVisible(f) {
		b.Raw("<a:noFill/>")
		return
	}
	switch f.Kind {
	case scene.FillSolid:
		solid(b, f.Color, opacity)
	case scene.FillLinear:
		gradFill(b, GradientStops(sortedStops(f), 0, 1), f.Angle, opacity)
	case scene.FillImage:
		rid, ok := st.ctx.AddMedia(f.Image.Media)
		if !ok {
			b.Raw("<a:noFill/>")
			return
		}
		b.Open("a:blipFill", "dpi", "0", "rotWithShape", "1")
		st.blip(b, rid, "", opacity)
		if anyNonZero(f.Image.Crop) {
			b.Empty("a:srcRect", rectAttrs(f.Image.Crop)...)
		}
		b.Open("a:stretch")
		if anyNonZero(f.Image.Inset) {
			b.Empty("a:fillRect", rectAttrs(f.Image.Inset)...)
		} else {
			b.Raw("<a:fillRect/>")
		}
		b.Close("a:stretch").Close("a:blipFill")
	}
}

const svgExtURI = "{96DAC541-7B7A-43D3-8B79-37D633B846F1}"
const svgNS = "http://schemas.microsoft.com/office/drawing/2016/SVG/main"

func (st *slideState) blip(b *ooxml.Builder, rid, svgRid string, opacity float64) {
	a := Alpha(opacity)
	if a >= 100000 && svgRid == "" {
		b.Empty("a:blip", "r:embed", rid)
		return
	}
	b.Open("a:blip", "r:embed", rid)
	if a < 100000 {
		b.Empty("a:alphaModFix", "amt", itoa(a))
	}
	if svgRid != "" {
		b.Open("a:extLst").Open("a:ext", "uri", svgExtURI)
		b.Empty("asvg:svgBlip", "xmlns:asvg", svgNS, "r:embed", svgRid)
		b.Close("a:ext").Close("a:extLst")
	}
	b.Close("a:blip")
}

// stroke describes an outline or border line.
type stroke struct {
	width  float64
	color  scene.RGBA
	dash   string  // scene.Dash*
	length float64 // path length in px, to fit the dashes to; 0 = don't fit
	closed bool    // the path is closed (a shape outline), not one border side
	miter  bool    // square corners (rectangles), as CSS draws them
}

// dashPattern returns Chrome's dash and gap, in px, for a dashed or dotted
// border of width w. round reports dots drawn as circles. Measured in
// Chrome: dashes are 2w long with w gaps (3w and 2w below 3 px); dots are
// w with w gaps, round from 3 px.
func dashPattern(style string, w float64) (dash, gap float64, round bool) {
	if style == scene.DashDot {
		return w, w, w >= 3
	}
	if w < 3 {
		return 3 * w, 2 * w, false
	}
	return 2 * w, w, false
}

// fitGap stretches or shrinks the gap so whole dashes fill length, as
// Chrome does: an open line (one border side) starts and ends with a dash;
// a closed path holds the same number of dashes and gaps.
func fitGap(length, dash, gap float64, closed bool) float64 {
	if length <= 0 || dash+gap <= 0 {
		return gap
	}
	if closed {
		n := math.Max(1, math.Round(length/(dash+gap)))
		return math.Max(0, length/n-dash)
	}
	n := math.Round((length + gap) / (dash + gap))
	if n < 2 {
		return gap
	}
	return math.Max(0, (length-n*dash)/(n-1))
}

// strokeStyle returns the a:ln cap and compound attributes and the dash
// element for s. DrawingML has no preset for Chrome's 2:1 dashes, so dashes
// and dots are a custDash in percent of the line width. Round dots are a
// near-zero dash with round caps: each cap adds w/2, so the pattern is the
// dot plus the gap.
func strokeStyle(s stroke) (cap, cmpd, dashXML string) {
	cap, cmpd = "flat", "sng"
	switch s.dash {
	case scene.DashDouble:
		cmpd = "dbl"
	case scene.DashDash, scene.DashDot:
		d, g, round := dashPattern(s.dash, s.width)
		g = fitGap(s.length, d, g, s.closed)
		pct := func(v float64) string { return itoa(int64(math.Round(v / s.width * 100000))) }
		ds := pct(d)
		if round {
			cap, ds = "rnd", "1"
		}
		dashXML = `<a:custDash><a:ds d="` + ds + `" sp="` + pct(g) + `"/></a:custDash>`
	}
	return
}

func (st *slideState) line(b *ooxml.Builder, s stroke, opacity float64) {
	if s.width <= 0 || s.color.A <= 0 {
		b.Raw("<a:ln><a:noFill/></a:ln>")
		return
	}
	cap, cmpd, dash := strokeStyle(s)
	attrs := []string{"w", itoa(st.m.emu(s.width))}
	if dash != "" {
		attrs = append(attrs, "cap", cap)
	}
	if cmpd != "sng" {
		attrs = append(attrs, "cmpd", cmpd)
	}
	b.Open("a:ln", attrs...)
	solid(b, s.color, opacity)
	b.Raw(dash)
	if s.miter {
		// PowerPoint rounds the outer corners of a thick outline otherwise.
		b.Empty("a:miter", "lim", "800000")
	}
	b.Close("a:ln")
}

func (st *slideState) outerShadow(b *ooxml.Builder, s *scene.Shadow, opacity float64) {
	dist := math.Hypot(s.OffsetX, s.OffsetY)
	dir := math.Atan2(s.OffsetY, s.OffsetX) * 180 / math.Pi
	b.Open("a:outerShdw",
		"blurRad", itoa(st.m.emu(math.Max(0, s.Blur))),
		"dist", itoa(st.m.emu(dist)),
		"dir", itoa(Rotation(dir)),
		"algn", "ctr", "rotWithShape", "0")
	colour(b, s.Color, opacity)
	b.Close("a:outerShdw")
}

func (st *slideState) effects(b *ooxml.Builder, s *scene.Shadow, opacity float64) {
	if s == nil || s.Color.A <= 0 {
		return
	}
	b.Open("a:effectLst")
	st.outerShadow(b, s, opacity)
	b.Close("a:effectLst")
}

// geom is the geometry chosen for a w x h px box.
type geom struct {
	prst string     // rect, roundRect, round2SameRect, round2DiagRect, ellipse; "" = custom
	r    [4]float64 // corner radii (top-left, top-right, bottom-right, bottom-left), clamped
	w, h float64
}

// resolveGeom picks the geometry for a box with the given corner radii.
func resolveGeom(w, h float64, radius [4]float64, shape string) geom {
	g := geom{w: w, h: h}
	if shape == "ellipse" {
		g.prst = "ellipse"
		return g
	}
	limit := math.Max(0, math.Min(w, h)/2)
	uniform, zero := true, true
	for i, v := range radius {
		g.r[i] = clamp(v, 0, limit)
		if math.Abs(g.r[i]-clamp(radius[0], 0, limit)) > 0.01 {
			uniform = false
		}
		if g.r[i] > 0.01 {
			zero = false
		}
	}
	switch {
	case zero:
		g.prst = "rect"
	case uniform:
		g.prst = "roundRect"
	case near(g.r[0], g.r[1]) && near(g.r[2], g.r[3]):
		// Top pair and bottom pair (card headers and footers): a preset keeps
		// PowerPoint's adjust handles and renders everywhere.
		g.prst = "round2SameRect"
	case near(g.r[0], g.r[2]) && near(g.r[1], g.r[3]):
		g.prst = "round2DiagRect"
	}
	return g
}

// adjPx is the corner size, in px, that PowerPoint derives from the adjust
// value written for radius r (the adjust value is rounded and capped).
func (g geom) adjPx(r float64) float64 {
	return math.Min(g.w, g.h) * float64(RoundRectAdj(r, g.w, g.h)) / 100000
}

// TextInset returns how far, in px, PowerPoint keeps text inside each edge
// of the preset (left, top, right, bottom). bodyPr insets are measured from
// this text rectangle, not from the shape box. The values follow ECMA-376's
// presetShapeDefinitions and were checked in PowerPoint 365.
func (g geom) TextInset() [4]float64 {
	const k = 0.29289 // 1 - cos 45°: where a quarter circle crosses its diagonal
	switch g.prst {
	case "roundRect":
		d := g.adjPx(g.r[0]) * k
		return [4]float64{d, d, d, d}
	case "ellipse":
		return [4]float64{g.w / 2 * k, g.h / 2 * k, g.w / 2 * k, g.h / 2 * k}
	case "round2SameRect":
		top, bottom := g.adjPx(g.r[0]), g.adjPx(g.r[2])
		side := math.Max(top, bottom) * k
		return [4]float64{side, top * k, side, bottom * k}
	case "round2DiagRect":
		d := math.Max(g.adjPx(g.r[0]), g.adjPx(g.r[1])) / 2
		return [4]float64{d, d, d, d}
	}
	return [4]float64{}
}

// perimeter returns the length of the outline in px.
func (g geom) perimeter() float64 {
	if g.prst == "ellipse" {
		a, b := g.w/2, g.h/2 // Ramanujan's approximation
		return math.Pi * (3*(a+b) - math.Sqrt((3*a+b)*(a+3*b)))
	}
	p := 2 * (g.w + g.h)
	r := g.r
	if g.prst == "roundRect" {
		d := g.adjPx(g.r[0])
		r = [4]float64{d, d, d, d}
	}
	for _, v := range r {
		p -= (2 - math.Pi/2) * v // a quarter circle instead of two straight legs
	}
	return p
}

// geometry writes the shape geometry. full forces a custom geometry whose
// text rectangle is the whole box (used when the preset's text rectangle
// would leave no room for the text's own insets).
func (st *slideState) geometry(b *ooxml.Builder, g geom, full bool) {
	if full && g.prst != "rect" {
		if g.prst == "ellipse" {
			st.ellipseGeom(b, g.w, g.h)
		} else {
			st.custGeom(b, g.w, g.h, g.r)
		}
		return
	}
	switch g.prst {
	case "rect", "ellipse":
		b.Raw(`<a:prstGeom prst="` + g.prst + `"><a:avLst/></a:prstGeom>`)
	case "roundRect":
		b.Raw(`<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val ` +
			itoa(RoundRectAdj(g.r[0], g.w, g.h)) + `"/></a:avLst></a:prstGeom>`)
	case "round2SameRect":
		prst2(b, "round2SameRect", g.r[0], g.r[2], g.w, g.h)
	case "round2DiagRect":
		prst2(b, "round2DiagRect", g.r[0], g.r[1], g.w, g.h)
	default:
		st.custGeom(b, g.w, g.h, g.r)
	}
}

// fitTextInsets moves the text insets from the shape box to the preset's
// text rectangle. It reports false when that would need a negative inset
// that changes where the text sits; the caller then uses a custom geometry
// whose text rectangle is the whole box. A negative inset is harmless (and
// is clamped) when it is the same on both sides of centred text that cannot
// wrap.
func fitTextInsets(lay *bodyLayout, g geom) bool {
	ti := g.TextInset()
	ins := lay.insets
	for i := range ins {
		ins[i] -= ti[i]
	}
	const tol = 0.5
	align := "l"
	if len(lay.paras) > 0 && lay.paras[0].Align != "" {
		align = lay.paras[0].Align
	}
	if ins[0] < -tol || ins[2] < -tol {
		if align != "ctr" || lay.wrap != "none" || math.Abs(ins[0]-ins[2]) > tol {
			return false
		}
	}
	if ins[1] < -tol || ins[3] < -tol {
		if lay.anchor != "ctr" || math.Abs(ins[1]-ins[3]) > tol {
			return false
		}
	}
	for i := range ins {
		ins[i] = math.Max(0, ins[i])
	}
	lay.insets = ins
	return true
}

func near(a, b float64) bool { return math.Abs(a-b) <= 0.01 }

// prst2 writes a two-adjust rounded-rectangle preset.
func prst2(b *ooxml.Builder, prst string, r1, r2, w, h float64) {
	b.Raw(`<a:prstGeom prst="` + prst + `"><a:avLst><a:gd name="adj1" fmla="val ` + itoa(RoundRectAdj(r1, w, h)) +
		`"/><a:gd name="adj2" fmla="val ` + itoa(RoundRectAdj(r2, w, h)) + `"/></a:avLst></a:prstGeom>`)
}

// custGeom writes a rectangle whose four corners have different radii
// (top-left, top-right, bottom-right, bottom-left).
func (st *slideState) custGeom(b *ooxml.Builder, w, h float64, r [4]float64) {
	e := st.m.emu
	W, H := e(w), e(h)
	tl, tr, br, bl := e(r[0]), e(r[1]), e(r[2]), e(r[3])
	pt := func(tag string, x, y int64) {
		b.Open(tag).Empty("a:pt", "x", itoa(x), "y", itoa(y)).Close(tag)
	}
	// corner draws a quarter circle from the current point to (x, y) with
	// control points (c1x, c1y) and (c2x, c2y). Cubic Béziers are used rather
	// than a:arcTo because several renderers (Quick Look, Google Slides
	// import) do not draw arcs in custom geometry.
	corner := func(rad, c1x, c1y, c2x, c2y, x, y int64) {
		if rad <= 0 {
			return
		}
		b.Open("a:cubicBezTo").
			Empty("a:pt", "x", itoa(c1x), "y", itoa(c1y)).
			Empty("a:pt", "x", itoa(c2x), "y", itoa(c2y)).
			Empty("a:pt", "x", itoa(x), "y", itoa(y)).
			Close("a:cubicBezTo")
	}
	// k is the distance from a corner to the control points: r * (1 - kappa).
	k := func(rad int64) int64 { return int64(math.Round(float64(rad) * (1 - 0.5522847498))) }
	b.Raw(`<a:custGeom><a:avLst/><a:gdLst/><a:ahLst/><a:cxnLst/><a:rect l="0" t="0" r="r" b="b"/><a:pathLst>`)
	b.Open("a:path", "w", itoa(W), "h", itoa(H))
	pt("a:moveTo", tl, 0)
	pt("a:lnTo", W-tr, 0)
	corner(tr, W-k(tr), 0, W, k(tr), W, tr)
	pt("a:lnTo", W, H-br)
	corner(br, W, H-k(br), W-k(br), H, W-br, H)
	pt("a:lnTo", bl, H)
	corner(bl, k(bl), H, 0, H-k(bl), 0, H-bl)
	pt("a:lnTo", 0, tl)
	corner(tl, 0, k(tl), k(tl), 0, tl, 0)
	b.Raw("<a:close/>").Close("a:path")
	b.Raw("</a:pathLst></a:custGeom>")
}

// ellipseGeom writes an ellipse as a custom geometry whose text rectangle is
// the whole box (four cubic Béziers, like custGeom's corners).
func (st *slideState) ellipseGeom(b *ooxml.Builder, w, h float64) {
	e := st.m.emu
	W, H := e(w), e(h)
	rx, ry := W/2, H/2
	kx := int64(math.Round(float64(rx) * 0.5522847498))
	ky := int64(math.Round(float64(ry) * 0.5522847498))
	cubic := func(c1x, c1y, c2x, c2y, x, y int64) {
		b.Open("a:cubicBezTo").
			Empty("a:pt", "x", itoa(c1x), "y", itoa(c1y)).
			Empty("a:pt", "x", itoa(c2x), "y", itoa(c2y)).
			Empty("a:pt", "x", itoa(x), "y", itoa(y)).
			Close("a:cubicBezTo")
	}
	b.Raw(`<a:custGeom><a:avLst/><a:gdLst/><a:ahLst/><a:cxnLst/><a:rect l="0" t="0" r="r" b="b"/><a:pathLst>`)
	b.Open("a:path", "w", itoa(W), "h", itoa(H))
	b.Open("a:moveTo").Empty("a:pt", "x", itoa(rx), "y", "0").Close("a:moveTo")
	cubic(rx+kx, 0, W, ry-ky, W, ry)
	cubic(W, ry+ky, rx+kx, H, rx, H)
	cubic(rx-kx, H, 0, ry+ky, 0, ry)
	cubic(0, ry-ky, rx-kx, 0, rx, 0)
	b.Raw("<a:close/>").Close("a:path")
	b.Raw("</a:pathLst></a:custGeom>")
}

func inset(r scene.Rect, d float64) scene.Rect {
	if d*2 > r.W {
		d = r.W / 2
	}
	if d*2 > r.H {
		d = r.H / 2
	}
	return scene.Rect{X: r.X + d, Y: r.Y + d, W: r.W - 2*d, H: r.H - 2*d}
}

func shrinkRadius(r [4]float64, d float64) [4]float64 {
	for i := range r {
		r[i] = math.Max(0, r[i]-d)
	}
	return r
}

// ---- shapes ----

func hasText(t *scene.TextBody) bool {
	if t == nil {
		return false
	}
	for _, p := range t.Paras {
		for _, r := range p.Runs {
			if r.Break || r.Text != "" {
				return true
			}
		}
	}
	return false
}

func (st *slideState) shape(b *ooxml.Builder, n *scene.Node) int {
	op := opacityOf(n)
	text := hasText(n.Text)
	filled := fillVisible(n.Fill)
	var uniform *scene.Border
	var sides *[4]scene.BorderSide
	if n.Border != nil {
		if n.Border.Sides != nil {
			for _, s := range n.Border.Sides {
				if s.Width > 0 && s.Color.A > 0 {
					sides = n.Border.Sides
				}
			}
		} else if n.Border.Width > 0 && n.Border.Color.A > 0 {
			uniform = n.Border
		}
	}
	shadow := n.Shadow
	if shadow != nil && (shadow.Color.A <= 0 || (!filled && uniform == nil)) {
		shadow = nil
	}
	if !text && !filled && uniform == nil && sides == nil {
		return 0
	}
	if shadow != nil && !filled && text {
		// PowerPoint casts the shadow of a shape without a fill from its
		// text and outline, so the text would be shadowed and the box would
		// only get a faint halo. Draw the outline with the shadow and the
		// text as two shapes. (The extractor fills such boxes with the
		// colour behind them, or rasterizes the decoration, so this only
		// meets hand-made scenes.)
		deco, txt := *n, *n
		deco.Text, deco.Link, deco.Role = nil, "", ""
		txt.Kind, txt.Fill, txt.Border, txt.Shadow = scene.KindText, nil, nil, nil
		txt.Radius, txt.Shape = [4]float64{}, ""
		return st.group(b, nodeName(n), func(cb *ooxml.Builder) (int, scene.Rect) {
			return st.shape(cb, &deco) + st.shape(cb, &txt), n.Box
		})
	}
	// Chrome dashes each side of a square box on its own, starting and
	// ending with a dash, so every corner gets one. One outline can't do
	// that (its pattern starts at the top-left corner and runs round), so
	// such a box is drawn with one line per side. Rounded boxes are dashed
	// as one path by Chrome too and keep their outline.
	if uniform != nil && (uniform.Dash == scene.DashDash || uniform.Dash == scene.DashDot) &&
		n.Rotate == 0 && (shadow == nil || filled) &&
		resolveGeom(n.Box.W, n.Box.H, n.Radius, n.Shape).prst == "rect" {
		s := scene.BorderSide{Width: uniform.Width, Color: uniform.Color, Dash: uniform.Dash}
		sides = &[4]scene.BorderSide{s, s, s, s}
		uniform = nil
	}

	main := func(cb *ooxml.Builder) {
		// An image fill without text is a native picture.
		if filled && n.Fill.Kind == scene.FillImage && !text {
			if st.fillPicture(cb, n, uniform, shadow, op) {
				return
			}
		}
		box, radius := n.Box, n.Radius
		half := 0.0
		if uniform != nil {
			// DrawingML lines are centred on the outline; CSS borders are
			// inside the border box.
			half = uniform.Width / 2
			box = inset(box, half)
			radius = shrinkRadius(radius, half)
		}
		decorated := filled || uniform != nil
		var lay *bodyLayout
		if text {
			lay = st.layoutText(n.Text, box, decorated, half)
			if !decorated {
				box = lay.box
			}
		}
		g := resolveGeom(box.W, box.H, radius, n.Shape)
		full := false
		if lay != nil {
			full = !fitTextInsets(lay, g)
		}
		link := n.Link
		if lay != nil && link == "" {
			// A link around the whole text (a block link or button) goes on
			// the shape: PowerPoint underlines every hyperlinked run, while
			// the shape-level link leaves the runs as the page styled them.
			if l := wholeLink(lay.paras); l != "" {
				link = l
				lay.paras = withoutLinks(lay.paras)
			}
		}
		// The slide's title is a title placeholder. The layout and master
		// placeholders it inherits from carry the template's title style,
		// so everything they could set is written out (st.explicit).
		title := lay != nil && n.Role == scene.RoleTitle && !st.titled
		cb.Open("p:sp").Open("p:nvSpPr")
		st.cNvPr(cb, nodeName(n), "", link)
		switch {
		case title:
			cb.Raw(`<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="title"/></p:nvPr>`)
			st.titled = true
		case decorated:
			cb.Raw("<p:cNvSpPr/><p:nvPr/>")
		default:
			cb.Raw(`<p:cNvSpPr txBox="1"/><p:nvPr/>`)
		}
		cb.Close("p:nvSpPr")
		cb.Open("p:spPr")
		st.xfrm(cb, "a:xfrm", box, n.Rotate)
		st.geometry(cb, g, full)
		st.fill(cb, n.Fill, op)
		if uniform != nil {
			st.line(cb, stroke{width: uniform.Width, color: uniform.Color, dash: uniform.Dash,
				length: g.perimeter(), closed: true, miter: g.prst == "rect"}, op)
		} else {
			cb.Raw("<a:ln><a:noFill/></a:ln>")
		}
		st.effects(cb, shadow, op)
		if title && (shadow == nil || shadow.Color.A <= 0) {
			cb.Raw("<a:effectLst/>")
		}
		cb.Close("p:spPr")
		if lay != nil {
			st.explicit = title
			st.textBody(cb, "p:txBody", lay, op)
			st.explicit = false
		}
		cb.Close("p:sp")
	}

	if sides == nil {
		main(b)
		return 1
	}
	// Per-side borders: the box itself plus each side as a filled band (solid
	// and double) or a dashed line along the middle of the side.
	return st.group(b, nodeName(n), func(cb *ooxml.Builder) (int, scene.Rect) {
		count := 0
		if text || filled {
			main(cb)
			count++
		}
		for _, sh := range sideShapes(n.Box, sides) {
			cb.Open("p:sp").Open("p:nvSpPr")
			st.cNvPr(cb, nodeName(n)+" "+sh.name, "", "")
			cb.Raw("<p:cNvSpPr/><p:nvPr/>").Close("p:nvSpPr")
			cb.Open("p:spPr")
			st.xfrm(cb, "a:xfrm", sh.r, 0)
			if sh.line {
				cb.Raw(`<a:prstGeom prst="line"><a:avLst/></a:prstGeom>`)
				st.line(cb, stroke{width: sh.side.Width, color: sh.side.Color, dash: sh.side.Dash, length: sh.length}, op)
			} else {
				cb.Raw(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
				solid(cb, sh.side.Color, op)
				cb.Raw("<a:ln><a:noFill/></a:ln>")
			}
			cb.Close("p:spPr").Close("p:sp")
			count++
		}
		return count, n.Box
	})
}

// sideShape is one shape drawn for a border side.
type sideShape struct {
	name   string
	side   scene.BorderSide
	r      scene.Rect // a band, or for a line its start point and extent (W or H is 0)
	line   bool
	length float64 // dash pattern length of a line
}

// sideShapes lays out the shapes for per-side borders of box bx (sides are
// top, right, bottom, left). Solid sides are bands; top and bottom span the
// whole width, left and right fit between them. A double side is two bands,
// each a third of the width, at its outer and inner edges. Dashed and dotted
// sides are lines along the middle of the side over its whole length, as
// Chrome draws them, so the dashes at a corner meet. Round dots come from
// the line's caps, which reach w/2 past its ends, so the line is shortened
// by that much.
func sideShapes(bx scene.Rect, sides *[4]scene.BorderSide) []sideShape {
	top, right, bottom, left := sides[0], sides[1], sides[2], sides[3]
	midH := math.Max(0, bx.H-top.Width-bottom.Width)
	bands := [4]scene.Rect{
		{X: bx.X, Y: bx.Y, W: bx.W, H: top.Width},
		{X: bx.X + bx.W - right.Width, Y: bx.Y + top.Width, W: right.Width, H: midH},
		{X: bx.X, Y: bx.Y + bx.H - bottom.Width, W: bx.W, H: bottom.Width},
		{X: bx.X, Y: bx.Y + top.Width, W: left.Width, H: midH},
	}
	names := [4]string{"border-top", "border-right", "border-bottom", "border-left"}
	var out []sideShape
	for i, s := range sides {
		if s.Width <= 0 || s.Color.A <= 0 {
			continue
		}
		w := s.Width
		horiz := i%2 == 0
		switch s.Dash {
		case scene.DashDash, scene.DashDot:
			var r scene.Rect
			length := bx.W
			switch i {
			case 0:
				r = scene.Rect{X: bx.X, Y: bx.Y + w/2, W: bx.W}
			case 1:
				r = scene.Rect{X: bx.X + bx.W - w/2, Y: bx.Y, H: bx.H}
				length = bx.H
			case 2:
				r = scene.Rect{X: bx.X, Y: bx.Y + bx.H - w/2, W: bx.W}
			case 3:
				r = scene.Rect{X: bx.X + w/2, Y: bx.Y, H: bx.H}
				length = bx.H
			}
			if d, g, round := dashPattern(s.Dash, w); round {
				// PowerPoint drops a dot that falls exactly on the end of
				// the line, so the line runs on by half a gap: too short
				// for another dot.
				l := math.Max(0, length-w+fitGap(length, d, g, false)/2)
				if horiz {
					r.X, r.W = r.X+w/2, l
				} else {
					r.Y, r.H = r.Y+w/2, l
				}
			}
			out = append(out, sideShape{name: names[i], side: s, r: r, line: true, length: length})
		case scene.DashDouble:
			outer, inner := bands[i], bands[i]
			t := w / 3
			switch i {
			case 0:
				outer.H, inner.Y, inner.H = t, inner.Y+w-t, t
			case 1:
				outer.X, outer.W, inner.W = outer.X+w-t, t, t
			case 2:
				outer.Y, outer.H, inner.H = outer.Y+w-t, t, t
			case 3:
				outer.W, inner.X, inner.W = t, inner.X+w-t, t
			}
			out = append(out, sideShape{name: names[i], side: s, r: outer},
				sideShape{name: names[i] + "-inner", side: s, r: inner})
		default:
			out = append(out, sideShape{name: names[i], side: s, r: bands[i]})
		}
	}
	return out
}

// wholeLink returns the link shared by every run with text, or "" if some
// run has no link or a different one.
func wholeLink(paras []scene.Para) string {
	link := ""
	for _, p := range paras {
		for _, r := range p.Runs {
			if r.Text == "" {
				continue
			}
			if r.Link == "" || (link != "" && r.Link != link) {
				return ""
			}
			link = r.Link
		}
	}
	return link
}

// withoutLinks returns a copy of paras with the run links removed.
func withoutLinks(paras []scene.Para) []scene.Para {
	out := make([]scene.Para, len(paras))
	for i, p := range paras {
		runs := make([]scene.Run, len(p.Runs))
		for j, r := range p.Runs {
			r.Link = ""
			runs[j] = r
		}
		p.Runs = runs
		out[i] = p
	}
	return out
}

// ---- pictures ----

type picSpec struct {
	name, descr, link string
	rid, svgRid       string
	crop              [4]float64
	box               scene.Rect
	rotate            float64
	radius            [4]float64
	shape             string
	border            *scene.Border
	shadow            *scene.Shadow
	opacity           float64
}

func (st *slideState) pic(b *ooxml.Builder, p picSpec) {
	b.Open("p:pic").Open("p:nvPicPr")
	st.cNvPr(b, p.name, p.descr, p.link)
	b.Raw(`<p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr/>`).Close("p:nvPicPr")
	b.Open("p:blipFill")
	st.blip(b, p.rid, p.svgRid, p.opacity)
	if anyNonZero(p.crop) {
		b.Empty("a:srcRect", rectAttrs(p.crop)...)
	}
	b.Raw("<a:stretch><a:fillRect/></a:stretch>").Close("p:blipFill")
	b.Open("p:spPr")
	st.xfrm(b, "a:xfrm", p.box, p.rotate)
	g := resolveGeom(p.box.W, p.box.H, p.radius, p.shape)
	st.geometry(b, g, false)
	if p.border != nil && p.border.Sides == nil && p.border.Width > 0 && p.border.Color.A > 0 {
		st.line(b, stroke{width: p.border.Width, color: p.border.Color, dash: p.border.Dash,
			length: g.perimeter(), closed: true, miter: g.prst == "rect"}, p.opacity)
	}
	st.effects(b, p.shadow, p.opacity)
	b.Close("p:spPr").Close("p:pic")
}

func (st *slideState) picture(b *ooxml.Builder, n *scene.Node) int {
	if n.Image == nil {
		return 0
	}
	p := picSpec{
		name: nodeName(n), descr: n.Image.Alt, link: n.Link,
		crop: n.Image.Crop, box: n.Box, rotate: n.Rotate,
		radius: n.Radius, shape: n.Shape, border: n.Border, shadow: n.Shadow,
		opacity: opacityOf(n),
	}
	var ok bool
	switch n.Kind {
	case scene.KindSVG:
		// PNG fallback in the blip, the vector in the svgBlip extension.
		if p.rid, ok = st.ctx.AddMedia(n.Image.Fallback); !ok {
			return 0
		}
		if p.svgRid, ok = st.ctx.AddMedia(n.Image.Media); !ok {
			p.svgRid = ""
		}
	case scene.KindRaster:
		if p.rid, ok = st.ctx.AddMedia(n.Image.Media); !ok {
			return 0
		}
		reason := n.RasterReason
		if reason == "" {
			reason = "unsupported content"
		}
		p.descr = "Rasterized: " + reason
	default:
		if p.rid, ok = st.ctx.AddMedia(n.Image.Media); !ok {
			return 0
		}
	}
	st.pic(b, p)
	return 1
}

// fillPicture writes a shape whose fill is an image as a p:pic.
func (st *slideState) fillPicture(b *ooxml.Builder, n *scene.Node, border *scene.Border, shadow *scene.Shadow, op float64) bool {
	img := n.Fill.Image
	rid, ok := st.ctx.AddMedia(img.Media)
	if !ok {
		return false
	}
	box, radius, shape := n.Box, n.Radius, n.Shape
	if anyNonZero(img.Inset) {
		// e.g. background-size: contain - the picture is smaller than the box.
		in := img.Inset
		box = scene.Rect{
			X: box.X + box.W*in[0], Y: box.Y + box.H*in[1],
			W: box.W * math.Max(0, 1-in[0]-in[2]), H: box.H * math.Max(0, 1-in[1]-in[3]),
		}
		radius, shape, border, shadow = [4]float64{}, "", nil, nil
	}
	st.pic(b, picSpec{
		name: nodeName(n), descr: img.Alt, link: n.Link, rid: rid, crop: img.Crop,
		box: box, rotate: n.Rotate, radius: radius, shape: shape,
		border: border, shadow: shadow, opacity: op,
	})
	return true
}

// ---- tables ----

func (st *slideState) table(b *ooxml.Builder, n *scene.Node) int {
	t := n.Table
	if t == nil || len(t.Cols) == 0 || len(t.Rows) == 0 {
		return 0
	}
	op := opacityOf(n)
	m := st.m
	b.Open("p:graphicFrame").Open("p:nvGraphicFramePr")
	st.cNvPr(b, nodeName(n), "", "")
	b.Raw(`<p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr/>`)
	b.Close("p:nvGraphicFramePr")
	st.xfrm(b, "p:xfrm", n.Box, 0)
	b.Raw(`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table">`)
	b.Raw(`<a:tbl><a:tblPr/><a:tblGrid>`)
	for _, w := range t.Cols {
		b.Empty("a:gridCol", "w", itoa(m.emu(math.Max(0, w))))
	}
	b.Raw("</a:tblGrid>")
	sides := cellBorders(t)
	for r, row := range t.Rows {
		b.Open("a:tr", "h", itoa(m.emu(math.Max(0, row.H))))
		for i := range row.Cells {
			st.cell(b, &row.Cells[i], sides[r][i], op)
		}
		b.Close("a:tr")
	}
	b.Raw("</a:tbl></a:graphicData></a:graphic>").Close("p:graphicFrame")
	return 1
}

// drawn reports whether a cell side shows a line.
func drawn(s *scene.BorderSide) bool { return s != nil && s.Width > 0 && s.Color.A > 0 }

// cellBorders returns each cell's sides (top, right, bottom, left) with every
// edge two cells share drawn on both. PowerPoint draws such an edge from the
// upper cell's lnB or the left cell's lnR only, so a line that only the lower
// or right cell has would be lost. Of two lines the wider wins, and the upper
// or left one on a tie. Spanned and merged cells are left as they are.
func cellBorders(t *scene.Table) [][][4]*scene.BorderSide {
	out := make([][][4]*scene.BorderSide, len(t.Rows))
	for r, row := range t.Rows {
		out[r] = make([][4]*scene.BorderSide, len(row.Cells))
		for c := range row.Cells {
			out[r][c] = row.Cells[c].Borders
		}
	}
	plain := func(r, c int) bool {
		if r >= len(t.Rows) || c >= len(t.Rows[r].Cells) {
			return false
		}
		x := &t.Rows[r].Cells[c]
		return x.ColSpan <= 1 && x.RowSpan <= 1 && !x.HMerge && !x.VMerge
	}
	share := func(a, b **scene.BorderSide) {
		w := *a
		if drawn(*b) && (!drawn(w) || (*b).Width > w.Width) {
			w = *b
		}
		*a, *b = w, w
	}
	for r := range out {
		for c := range out[r] {
			if !plain(r, c) {
				continue
			}
			if plain(r, c+1) {
				share(&out[r][c][1], &out[r][c+1][3])
			}
			if plain(r+1, c) {
				share(&out[r][c][2], &out[r+1][c][0])
			}
		}
	}
	return out
}

func (st *slideState) cell(b *ooxml.Builder, c *scene.Cell, sides [4]*scene.BorderSide, op float64) {
	var attrs []string
	if c.ColSpan > 1 {
		attrs = append(attrs, "gridSpan", strconv.Itoa(c.ColSpan))
	}
	if c.RowSpan > 1 {
		attrs = append(attrs, "rowSpan", strconv.Itoa(c.RowSpan))
	}
	if c.HMerge {
		attrs = append(attrs, "hMerge", "1")
	}
	if c.VMerge {
		attrs = append(attrs, "vMerge", "1")
	}
	b.Open("a:tc", attrs...)
	b.Raw("<a:txBody><a:bodyPr/><a:lstStyle/>")
	wrote := false
	if c.Text != nil && !c.HMerge && !c.VMerge {
		for i := range c.Text.Paras {
			st.para(b, &c.Text.Paras[i], op)
			wrote = true
		}
	}
	if !wrote {
		b.Raw("<a:p/>")
	}
	b.Raw("</a:txBody>")

	var ins [4]float64
	anchor := "t"
	if c.Text != nil {
		ins = c.Text.Insets
		if c.Text.Anchor != "" {
			anchor = c.Text.Anchor
		}
	}
	e := func(v float64) string { return itoa(st.m.emu(math.Max(0, v))) }
	b.Open("a:tcPr", "marL", e(ins[0]), "marR", e(ins[2]), "marT", e(ins[1]), "marB", e(ins[3]), "anchor", anchor)
	// scene order is top, right, bottom, left; DrawingML wants L, R, T, B.
	for _, s := range []struct {
		tag  string
		side *scene.BorderSide
	}{{"a:lnL", sides[3]}, {"a:lnR", sides[1]}, {"a:lnT", sides[0]}, {"a:lnB", sides[2]}} {
		if !drawn(s.side) {
			b.Open(s.tag, "w", "0").Raw("<a:noFill/>").Close(s.tag)
			continue
		}
		// Cell sides are not fitted: the pattern keeps Chrome's ratio only.
		cap, cmpd, dash := strokeStyle(stroke{width: s.side.Width, dash: s.side.Dash})
		b.Open(s.tag, "w", itoa(st.m.emu(s.side.Width)), "cap", cap, "cmpd", cmpd, "algn", "ctr")
		solid(b, s.side.Color, op)
		if dash == "" {
			dash = `<a:prstDash val="solid"/>`
		}
		b.Raw(dash)
		b.Close(s.tag)
	}
	st.fill(b, c.Fill, op)
	b.Close("a:tcPr").Close("a:tc")
}
