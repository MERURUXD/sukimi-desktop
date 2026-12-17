package lineicon

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// RenderColors supplies the main ink, the light line-duo ink, and the solid-tint backing color for SVG rendering.
// Dark defaults to currentColor, Light to the resolved Dark color, and Fill to "none".
type RenderColors struct {
	Dark  string
	Light string
	Fill  string
}

// RenderOptions sets the stroke width, variant, and colors for the output SVG.
type RenderOptions struct {
	Stroke  float64
	Variant Variant
	Colors  RenderColors
}

// RenderSVG returns the complete SVG as bytes, at rest (poses == nil) or with the supplied animation state (poses != nil).
// Ported from packages/core/src/line.js in Kubai Icons (MIT license), it writes the animated geometry and attributes directly into the SVG.
// It emits <mask> elements for line-duo clipping and fill knockouts in the SVG consumed by MyGo.
func RenderSVG(ic *Icon, opts RenderOptions, poses map[string]Pose) []byte {
	s := NormalizeStroke(opts.Stroke)
	variant := NormalizeVariant(opts.Variant)
	snap := ic.SnapshotFor(s)

	isFill := variant == VariantFill
	isDuo := variant == VariantSolidTint
	isTwo := variant == VariantLineDuo
	L := snap.O
	if isFill {
		L = snap.F
	}

	dark := opts.Colors.Dark
	if dark == "" {
		dark = "currentColor"
	}
	light := opts.Colors.Light
	if light == "" {
		light = dark
	}
	area := opts.Colors.Fill
	if area == "" {
		area = "none"
	}

	gap := round3(0.5*s + 0.75)

	ink := func(l Layer) string {
		if isTwo && l.Lit {
			return light
		}
		return dark
	}

	byName := make(map[string]int, len(L))
	byKey := make(map[string]int, len(L))
	for i, l := range L {
		byKey[l.Key] = i
		if !allDigits(l.Key) {
			byName[l.Key] = i
		}
	}

	depth := func(j, i int) int {
		if !isFill {
			return 0
		}
		d := 0
		cur := j
		for d < 8 && L[cur].On != "" {
			d++
			next, ok := byName[L[cur].On]
			if !ok {
				return 0
			}
			if next == i {
				return d
			}
			cur = next
		}
		return 0
	}

	solidForm := func(l Layer) bool {
		return l.K == "solid" || (l.K == "shell" && isFill)
	}

	// Look up the whole-icon pose under "all"; individual poses are read when each layer is rendered.
	allPose, hasAll := Pose{}, false
	if poses != nil {
		allPose, hasAll = poses["all"]
	}

	var defs strings.Builder
	clipSeq := 0
	makeClip := func(q Pose) string {
		if q.Clip == nil && q.ClipY == nil {
			return ""
		}
		clipSeq++
		id := "c" + strconv.Itoa(clipSeq)
		w := 36.0
		if q.Clip != nil {
			w = math.Max(0, round3(*q.Clip+6))
		}
		h := 36.0
		if q.ClipY != nil {
			h = math.Max(0, round3(*q.ClipY+6))
		}
		fmt.Fprintf(&defs, `<clipPath id="%s" clipPathUnits="userSpaceOnUse"><rect x="-6" y="-6" width="%s" height="%s"/></clipPath>`,
			id, fmtNum(w), fmtNum(h))
		return id
	}

	// Builds a single layer fragment with its pose applied.
	wrapLayer := func(l Layer, inMask bool, pathSrc string, drawFn func(d, dashAttr string) string) string {
		q, hasQ := Pose{}, false
		if poses != nil {
			q, hasQ = poses[l.Key]
		}
		opacity := 1.0
		if hasQ && (q.A != nil || l.Ghost) {
			opacity = clamp01(val(q.A, 0))
		} else if l.Ghost {
			opacity = 0
		}
		if opacity <= 0.0005 {
			return ""
		}

		gx, gy := 1.0, 1.0
		ox, oy := 12.0, 12.0
		if hasQ && (q.GX != nil || q.GY != nil) {
			gx, gy = val(q.GX, 1), val(q.GY, 1)
			if q.Origin != nil {
				ox, oy = q.Origin[0], q.Origin[1]
			}
		} else if !inMask && hasAll && (allPose.GX != nil || allPose.GY != nil) {
			gx, gy = val(allPose.GX, 1), val(allPose.GY, 1)
			if allPose.Origin != nil {
				ox, oy = allPose.Origin[0], allPose.Origin[1]
			}
		}
		bent := math.Abs(gx-1) > 1e-6 || math.Abs(gy-1) > 1e-6
		d := pathSrc
		if bent {
			d = ScalePath(pathSrc, gx, gy, ox, oy)
		}

		dashAttr := ""
		var wPtr *float64
		if !isFill {
			if hasQ && q.W != nil {
				wPtr = q.W
			} else if !inMask && hasAll && allPose.W != nil {
				wPtr = allPose.W
			}
		}
		if wPtr != nil {
			w := clamp01(*wPtr)
			if w < 0.01 {
				dashAttr = ` stroke-opacity="0"`
			} else if w < 0.999 {
				plen := l.maxSubLen
				if pathSrc != l.D || bent {
					t, ms := MeasurePathLength(d)
					if ms > 0 {
						plen = ms
					} else {
						plen = t
					}
				} else if plen <= 0 {
					plen = l.pathLen
				}
				if plen <= 0 {
					plen = 24
				}
				dashAttr = fmt.Sprintf(` stroke-dasharray="%s %s"`, fmtNum(w*plen), fmtNum(2*plen))
			}
		}

		content := drawFn(d, dashAttr)
		var attrs strings.Builder
		if hasQ && q.HasTransform() {
			attrs.WriteString(` transform="`)
			attrs.WriteString(svgTransform(q))
			attrs.WriteByte('"')
		}
		if opacity < 0.999 {
			fmt.Fprintf(&attrs, ` opacity="%s"`, fmtNum(opacity))
		}
		if hasQ {
			if cid := makeClip(q); cid != "" {
				fmt.Fprintf(&attrs, ` clip-path="url(#%s)"`, cid)
			}
		}
		if attrs.Len() == 0 {
			return content
		}
		return "<g" + attrs.String() + ">" + content + "</g>"
	}

	shapePath := func(l Layer, d, color string, extra float64, filled bool, dashAttr string) string {
		sc := l.SC
		if sc == 0 {
			sc = 1
		}
		sw := round3((s + extra) / sc)
		tf := ""
		if l.TF != "" {
			tf = ` transform="` + l.TF + `"`
		}
		capStr := "round"
		if l.Cap == "butt" && extra == 0 {
			capStr = "butt"
		}
		if !filled {
			return fmt.Sprintf(`<path d="%s" fill="none" stroke="%s" stroke-width="%s" stroke-linecap="%s" stroke-linejoin="round"%s%s/>`,
				d, color, fmtNum(sw), capStr, dashAttr, tf)
		}
		if l.K == "solid" && extra == 0 {
			return fmt.Sprintf(`<path d="%s" fill="%s"%s/>`, d, color, tf)
		}
		w := sw
		if l.K == "solid" {
			w = round3(extra / sc)
		}
		return fmt.Sprintf(`<path d="%s" fill="%s" stroke="%s" stroke-width="%s" stroke-linejoin="round"%s%s/>`,
			d, color, color, fmtNum(w), dashAttr, tf)
	}

	const maskBox = `maskUnits="userSpaceOnUse" x="-6" y="-6" width="36" height="36"><rect x="-6" y="-6" width="36" height="36" fill="#fff"/>`

	bands := func(i int, bandColor string) string {
		l := L[i]
		var b strings.Builder
		for j := i + 1; j < len(L); j++ {
			m := L[j]
			if m.Part == l.Part || depth(j, i) > 0 {
				continue
			}
			if m.CutD != "" {
				tf := ""
				if m.TF != "" {
					tf = ` transform="` + m.TF + `"`
				}
				b.WriteString(wrapLayer(m, true, m.CutD, func(d, _ string) string {
					return fmt.Sprintf(`<path d="%s" fill="%s"%s/>`, d, bandColor, tf)
				}))
			} else if m.Cut != nil {
				b.WriteString(wrapLayer(m, true, m.Cut.D, func(d, dashAttr string) string {
					return fmt.Sprintf(`<path d="%s" fill="none" stroke="%s" stroke-width="%s" stroke-linecap="round"%s/>`,
						d, bandColor, fmtNum(round3(m.Cut.W)), dashAttr)
				}))
			} else if m.Gap || m.Occ {
				filled := solidForm(m)
				if m.Occ {
					filled = true
				}
				b.WriteString(wrapLayer(m, true, m.D, func(d, dashAttr string) string {
					return shapePath(m, d, bandColor, 2*gap, filled, dashAttr)
				}))
			}
		}
		return b.String()
	}

	clipMask := func(cl ClipRule) string {
		mi, ok := byKey[cl.Key]
		if !ok {
			return ""
		}
		m := L[mi]
		tf := ""
		if m.TF != "" {
			tf = ` transform="` + m.TF + `"`
		}
		if cl.Kind == "strip" {
			return wrapLayer(m, true, cl.D, func(d, _ string) string {
				return fmt.Sprintf(`<path d="%s" fill="#000"%s/>`, d, tf)
			}) + bands(mi, "#fff")
		}
		keep := cl.D
		switch cl.Kind {
		case "in":
			keep = m.D
		case "out":
			keep = "M-12 -12H36V36H-12Z" + m.D
		}
		sc := m.SC
		if sc == 0 {
			sc = 1
		}
		sw := round3((2*s + 0.5) / sc)
		part1 := wrapLayer(m, true, m.D, func(d, _ string) string {
			return fmt.Sprintf(`<path d="%s" fill="none" stroke="#000" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round"%s/>`,
				d, fmtNum(sw), tf)
		})
		part2 := wrapLayer(m, true, keep, func(d, _ string) string {
			return fmt.Sprintf(`<path d="%s" fill="#fff" fill-rule="evenodd"%s/>`, d, tf)
		})
		return part1 + part2 + bands(mi, "#fff")
	}

	var under, back, out strings.Builder
	for i, l := range L {
		c := ink(l)
		skip := false
		if isFill && l.On != "" {
			if hi, ok := byName[l.On]; ok && ink(L[hi]) == c {
				skip = true
			}
		}
		var cuts strings.Builder
		for j := i + 1; j < len(L); j++ {
			if d := depth(j, i); d > 0 {
				m := L[j]
				mc := "#fff"
				if d%2 == 1 {
					mc = "#000"
				}
				cuts.WriteString(wrapLayer(m, true, m.D, func(dd, dashAttr string) string {
					return shapePath(m, dd, mc, 0, solidForm(m), dashAttr)
				}))
			}
		}
		cuts.WriteString(bands(i, "#000"))
		if skip {
			continue
		}

		if isDuo && l.Tint {
			var holes strings.Builder
			for j := i + 1; j < len(L); j++ {
				m := L[j]
				if m.On == l.Key && m.K != "line" {
					holes.WriteString(wrapLayer(m, true, m.D, func(dd, dashAttr string) string {
						return shapePath(m, dd, "#000", 0, true, dashAttr)
					}))
				}
			}
			tf := ""
			if l.TF != "" {
				tf = ` transform="` + l.TF + `"`
			}
			tint := wrapLayer(l, false, l.D, func(dd, _ string) string {
				return fmt.Sprintf(`<path d="%s" fill="%s"%s/>`, dd, area, tf)
			})
			if tint != "" {
				if cuts.Len() > 0 || holes.Len() > 0 {
					id := fmt.Sprintf("t%d", i)
					fmt.Fprintf(&defs, `<mask id="%s" %s%s%s</mask>`, id, maskBox, cuts.String(), holes.String())
					tint = fmt.Sprintf(`<g mask="url(#%s)">%s</g>`, id, tint)
				}
				under.WriteString(tint)
			}
		}

		piece := wrapLayer(l, false, l.D, func(dd, dashAttr string) string {
			return shapePath(l, dd, c, 0, solidForm(l), dashAttr)
		})
		if piece == "" {
			continue
		}
		if cuts.Len() > 0 {
			id := fmt.Sprintf("m%d", i)
			fmt.Fprintf(&defs, `<mask id="%s" %s%s</mask>`, id, maskBox, cuts.String())
			piece = fmt.Sprintf(`<g mask="url(#%s)">%s</g>`, id, piece)
		}
		if isTwo && l.Lit {
			for j, cl := range l.Clip {
				if cm := clipMask(cl); cm != "" {
					id := fmt.Sprintf("c%d-%d", i, j)
					fmt.Fprintf(&defs, `<mask id="%s" %s%s</mask>`, id, maskBox, cm)
					piece = fmt.Sprintf(`<g mask="url(#%s)">%s</g>`, id, piece)
				}
			}
			back.WriteString(piece)
		} else {
			out.WriteString(piece)
		}
	}

	if isDuo {
		for _, extra := range append(append([]Layer(nil), snap.X...), snap.A...) {
			tf := ""
			if extra.TF != "" {
				tf = ` transform="` + extra.TF + `"`
			}
			under.WriteString(wrapLayer(extra, false, extra.D, func(dd, _ string) string {
				return fmt.Sprintf(`<path d="%s" fill="%s"%s/>`, dd, area, tf)
			}))
		}
	}

	var allAttrs strings.Builder
	if hasAll {
		if allPose.HasTransform() {
			allAttrs.WriteString(` transform="`)
			allAttrs.WriteString(svgTransform(allPose))
			allAttrs.WriteByte('"')
		}
		if allPose.A != nil && clamp01(*allPose.A) < 0.999 {
			fmt.Fprintf(&allAttrs, ` opacity="%s"`, fmtNum(clamp01(*allPose.A)))
		}
		if cid := makeClip(allPose); cid != "" {
			fmt.Fprintf(&allAttrs, ` clip-path="url(#%s)"`, cid)
		}
	}

	var svg strings.Builder
	svg.Grow(under.Len() + back.Len() + out.Len() + defs.Len() + 160)
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">`)
	if defs.Len() > 0 {
		svg.WriteString("<defs>")
		svg.WriteString(defs.String())
		svg.WriteString("</defs>")
	}
	if allAttrs.Len() > 0 {
		svg.WriteString("<g")
		svg.WriteString(allAttrs.String())
		svg.WriteByte('>')
		svg.WriteString(under.String())
		svg.WriteString(back.String())
		svg.WriteString(out.String())
		svg.WriteString("</g>")
	} else {
		svg.WriteString(under.String())
		svg.WriteString(back.String())
		svg.WriteString(out.String())
	}
	svg.WriteString("</svg>")
	return []byte(svg.String())
}

func svgTransform(p Pose) string {
	ox, oy := 12.0, 12.0
	if p.Origin != nil {
		ox, oy = p.Origin[0], p.Origin[1]
	}
	k := val(p.S, 1)
	sx := k * val(p.SX, 1)
	sy := k * val(p.SY, 1)
	return fmt.Sprintf("translate(%s %s) rotate(%s) scale(%s %s) translate(%s %s)",
		fmtNum(val(p.X, 0)+ox),
		fmtNum(val(p.Y, 0)+oy),
		fmtNum(val(p.R, 0)),
		fmtNum(sx),
		fmtNum(sy),
		fmtNum(-ox),
		fmtNum(-oy),
	)
}

func fmtNum(v float64) string {
	v = round3(v)
	if v == 0 {
		v = 0
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
