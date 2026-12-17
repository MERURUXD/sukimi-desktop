package lineicon

import "math"

// Motion engine ported from packages/core/src/line-motion.js in Kubai Icons (MIT license).
// The 14 effects use a mix of spring responses, easing, and other curves. Callers select the resting pose when playback ends.

const (
	tau     = math.Pi * 2
	keySeg  = 150.0 // For keys, extra time per additional keyframe in the default outward phase (ms).
	keyHome = 0.42  // Time budget for the keys return to rest (s).
)

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clamp01(v float64) float64 { return clamp(v, 0, 1) }

// Impulse returns a damped spring pulse normalized to a first peak of 1, followed by decaying oscillations.
func Impulse(t, hz, z float64) float64 {
	if t <= 0 {
		return 0
	}
	w := tau * hz
	wd := w * math.Sqrt(1-z*z)
	tp := math.Atan(wd/(z*w)) / wd
	peak := math.Exp(-z*w*tp) * math.Sin(wd*tp)
	return (math.Exp(-z*w*t) * math.Sin(wd*t)) / peak
}

// Settle returns a damped spring response that starts at 1 and tends to 0 with overshoot.
func Settle(t, hz, z float64) float64 {
	if t <= 0 {
		return 1
	}
	w := tau * hz
	wd := w * math.Sqrt(1-z*z)
	return math.Exp(-z*w*t) * (math.Cos(wd*t) + ((z*w)/wd)*math.Sin(wd*t))
}

func easeOutCubic(u float64) float64 {
	u = clamp01(u)
	return 1 - math.Pow(1-u, 3)
}

func easeInOutCubic(u float64) float64 {
	u = clamp01(u)
	if u < 0.5 {
		return 4 * u * u * u
	}
	return 1 - math.Pow(-2*u+2, 3)/2
}

// Pose holds a layer group's motion state at one instant. A nil field leaves that property unchanged by the effect.
type Pose struct {
	X, Y, R     *float64
	S, SX, SY   *float64
	A, W        *float64
	GX, GY      *float64
	Clip, ClipY *float64
	Origin      *[2]float64
}

func ptr(v float64) *float64 { return &v }
func val(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

// MergePose combines effects on the same layer. Translation and rotation add, scale and opacity multiply, and draw progress and clip limits take the lower value.
func MergePose(a, b Pose) Pose {
	mulOpt := func(p, q *float64) *float64 {
		if p == nil {
			return q
		}
		if q == nil {
			return p
		}
		return ptr(*p * *q)
	}
	minOpt := func(p, q *float64) *float64 {
		if p == nil {
			return q
		}
		if q == nil {
			return p
		}
		if *p < *q {
			return p
		}
		return q
	}
	addOpt := func(p, q *float64) *float64 {
		if p == nil && q == nil {
			return nil
		}
		return ptr(val(p, 0) + val(q, 0))
	}
	mulScale := func(p, q *float64) *float64 {
		if p == nil && q == nil {
			return nil
		}
		return ptr(val(p, 1) * val(q, 1))
	}
	o := a.Origin
	if b.Origin != nil {
		o = b.Origin
	}
	return Pose{
		X:      addOpt(a.X, b.X),
		Y:      addOpt(a.Y, b.Y),
		R:      addOpt(a.R, b.R),
		S:      mulScale(a.S, b.S),
		SX:     mulScale(a.SX, b.SX),
		SY:     mulScale(a.SY, b.SY),
		A:      mulOpt(a.A, b.A),
		W:      minOpt(a.W, b.W),
		GX:     mulOpt(a.GX, b.GX),
		GY:     mulOpt(a.GY, b.GY),
		Clip:   minOpt(a.Clip, b.Clip),
		ClipY:  minOpt(a.ClipY, b.ClipY),
		Origin: o,
	}
}

// HasTransform checks whether translation or rotation differs from zero or SVG scale differs from unity, using a small tolerance.
func (p Pose) HasTransform() bool {
	return math.Abs(val(p.X, 0)) > 1e-5 ||
		math.Abs(val(p.Y, 0)) > 1e-5 ||
		math.Abs(val(p.R, 0)) > 1e-5 ||
		math.Abs(val(p.S, 1)-1) > 1e-5 ||
		math.Abs(val(p.SX, 1)-1) > 1e-5 ||
		math.Abs(val(p.SY, 1)-1) > 1e-5
}

// Motion holds a single icon's compiled motion plan for the given variant.
type Motion struct {
	parts []motionPart
	names map[string]bool
	loops bool
	span  float64 // Longest effect span, in milliseconds.
	fill  bool
}

type motionPart struct {
	spec   EffectSpec
	groups [][]string
	lenMS  float64
	loop   bool
	origin *[2]float64
}

// NewMotion compiles an icon's animation for the given variant and stroke width.
func NewMotion(ic *Icon, s float64, variant Variant) *Motion {
	variant = NormalizeVariant(variant)
	isFill := variant == VariantFill
	snap := ic.SnapshotFor(s)
	layers := snap.O
	if isFill {
		layers = snap.F
	}
	m := &Motion{
		names: make(map[string]bool),
		fill:  isFill,
	}
	for _, given := range ic.FX {
		spec := given
		if isFill && given.Fill != nil {
			if given.Fill.On != nil {
				spec.On = *given.Fill.On
			}
			if given.Fill.Edge != nil {
				spec.Edge = given.Fill.Edge
			}
			if given.Fill.ClearA {
				spec.A = NumList{}
			} else if given.Fill.A != nil {
				spec.A = *given.Fill.A
			}
		}
		gs := effectGroups(spec)
		length, loop := effectLength(spec, len(gs))
		if length <= 0 {
			continue
		}
		o := spec.O
		if spec.OBadge && len(gs) > 0 && len(gs[0]) > 0 {
			if c, ok := findLayerCenter(layers, gs[0][0]); ok {
				o = &c
			} else {
				def := [2]float64{12, 12}
				o = &def
			}
		}
		m.parts = append(m.parts, motionPart{
			spec:   spec,
			groups: gs,
			lenMS:  length,
			loop:   loop,
			origin: o,
		})
		if loop {
			m.loops = true
		}
		if length > m.span {
			m.span = length
		}
		for _, g := range gs {
			for _, name := range g {
				m.names[name] = true
			}
		}
	}
	return m
}

// Duration returns the longest compiled effect span in milliseconds; it need not be a shared loop period.
func (m *Motion) Duration() float64 {
	if m == nil {
		return 0
	}
	return m.span
}

// Loops reports whether the plan contains a repeating effect such as variable or turn; callers control playback on hover.
func (m *Motion) Loops() bool {
	if m == nil {
		return false
	}
	return m.loops
}

// HasEffects reports whether the motion plan has any compiled effects.
func (m *Motion) HasEffects() bool {
	return m != nil && len(m.parts) > 0
}

// Animated reports whether the given key occurs in the plan's target groups.
func (m *Motion) Animated(key string) bool {
	return m != nil && m.names[key]
}

// Evaluate samples layer-group poses at tMs milliseconds. When done is true it returns nil for the resting state; elapsed time does not end playback.
func (m *Motion) Evaluate(tMs float64, done bool) map[string]Pose {
	if m == nil || len(m.parts) == 0 || done {
		return nil
	}
	out := make(map[string]Pose, len(m.names))
	for _, p := range m.parts {
		for i, grp := range p.groups {
			q := evalEffect(p.spec, tMs, i, len(p.groups))
			if q.W != nil && m.fill {
				w := *q.W
				q = Pose{A: ptr(w), S: ptr(0.7 + 0.3*w)}
			}
			q.Origin = p.origin
			for _, name := range grp {
				if prev, ok := out[name]; ok {
					out[name] = MergePose(prev, q)
				} else {
					out[name] = q
				}
			}
		}
	}
	return out
}

func findLayerCenter(layers []Layer, key string) ([2]float64, bool) {
	for _, l := range layers {
		if l.Key == key && l.hasCenter {
			return l.center, true
		}
	}
	return [2]float64{12, 12}, false
}

func effectGroups(spec EffectSpec) [][]string {
	if spec.On.All || len(spec.On.Groups) == 0 {
		return [][]string{{"all"}}
	}
	perGroup := spec.By || spec.T == "draw" || spec.T == "variable" || spec.T == "turn" || spec.T == "leaf" || spec.T == "scan"
	if perGroup {
		return spec.On.Groups
	}
	var flat []string
	for _, g := range spec.On.Groups {
		flat = append(flat, g...)
	}
	return [][]string{flat}
}

func effectLength(p EffectSpec, n int) (float64, bool) {
	switch p.T {
	case "bounce":
		extra := 0.0
		if p.By && n > 1 {
			extra = float64(n-1) * val(p.Stagger, 90)
		}
		return 720 + extra, false
	case "beat":
		return 760, false
	case "wiggle":
		return 1000 + p.Delay, false
	case "shake":
		return val(p.MS, 520), false
	case "rotate":
		if math.Abs(val(p.Deg, 360)) >= 180 {
			return 1050, false
		}
		return 820, false
	case "flip":
		return 820 * val(p.Turns, 1), false
	case "orbit":
		return 700 * val(p.Turns, 1), false
	case "draw":
		return 380 + float64(max(n-1, 0))*val(p.Stagger, 150) + 40, false
	case "variable":
		return 120 + float64(n)*val(p.Step, 160) + 460, true
	case "from":
		extra := 0.0
		if p.By && n > 1 {
			extra = float64(n-1) * val(p.Stagger, 80)
		}
		return 760 + p.Delay + extra, false
	case "keys":
		if p.MS != nil && *p.MS > 0 {
			return *p.MS + keyHome*1000, false
		}
		k := maxKeyCount(p)
		extra := 0.0
		if p.By {
			extra = 70
		}
		return 190 + float64(k-1)*keySeg + keyHome*1000 + extra, false
	case "turn":
		return val(p.MS, 1100), true
	case "leaf":
		return val(p.MS, 560) + float64(max(n-1, 0))*val(p.Stagger, 200), false
	case "scan":
		return 2*val(p.MS, 460) + val(p.Hold, 200) + 120, false
	default:
		return 0, false
	}
}

func maxKeyCount(p EffectSpec) int {
	k := 1
	for _, nl := range []NumList{p.X, p.Y, p.R, p.S, p.SX, p.SY, p.GX, p.GY, p.A} {
		if len(nl.Values) > k {
			k = len(nl.Values)
		}
	}
	return k
}

func evalEffect(p EffectSpec, t float64, i, n int) Pose {
	switch p.T {
	case "bounce":
		stagger := 0.0
		if p.By {
			stagger = float64(i) * val(p.Stagger, 90)
		}
		u := (t - stagger) / 1000
		amp := val(p.Amp, 1.6)
		lift := Impulse(u-0.07, 1.9, 0.45)
		pre := 0.0
		if u > 0 && u < 0.07 {
			pre = math.Sin(math.Pi * u / 0.07)
		}
		land := Impulse(u-0.07, 3.8, 0.5)
		y := -amp * math.Max(lift, -0.35)
		if p.Dir == "down" {
			y = amp * lift
		}
		return Pose{
			Y:  ptr(y),
			SX: ptr(1 + 0.04*pre),
			SY: ptr(1 - 0.07*pre + 0.03*math.Max(land, -0.6)),
		}

	case "beat":
		pulse := func(c float64) float64 {
			u := (t - c) / 200
			if u > 0 && u < 1 {
				s := math.Sin(math.Pi * u)
				return s * s
			}
			return 0
		}
		amp := val(p.Amp, 0.12)
		tail := Impulse((t-420)/1000, 3, 0.5)
		return Pose{S: ptr(1 + amp*pulse(0) + amp*0.7*pulse(240) + 0.015*math.Max(0, tail))}

	case "wiggle":
		u := (t - p.Delay) / 1000
		if u <= 0 {
			return Pose{}
		}
		hz := val(p.Hz, 3)
		env := math.Exp(-u*3.6) * clamp01(u/0.05)
		return Pose{R: ptr(val(p.Deg, 10) * env * math.Sin(tau*hz*u))}

	case "shake":
		L := val(p.MS, 520)
		u := t / L
		amp := 0.7
		if p.X.Set && len(p.X.Values) > 0 {
			amp = p.X.Values[0]
		}
		return Pose{X: ptr(amp * math.Sin(tau*7*u) * math.Sin(math.Pi*clamp01(u)))}

	case "rotate":
		u := t / 1000
		deg := val(p.Deg, 360)
		big := math.Abs(deg) >= 180
		L, hz, z := 820.0, 1.9, 0.5
		if big {
			L, hz, z = 1050.0, 1.25, 0.62
		}
		out := Pose{R: ptr(deg * (1 - Settle(u, hz, z)))}
		if p.Dip != 0 {
			out.S = ptr(1 - p.Dip*clamp01(t/50)*clamp01((L-t)/260))
		}
		return out

	case "flip":
		turns := val(p.Turns, 1)
		L := 820 * turns
		return Pose{SX: ptr(math.Cos(tau * turns * easeInOutCubic(t/L)))}

	case "orbit":
		turns := val(p.Turns, 1)
		L := 700 * turns
		q := tau * turns * easeInOutCubic(t/L)
		R := val(p.RRadius, 0.9)
		return Pose{X: ptr(R * math.Sin(q)), Y: ptr(R * (math.Cos(q) - 1) * 0.9)}

	case "draw":
		u := (t - float64(i)*val(p.Stagger, 150)) / 380
		return Pose{W: ptr(easeOutCubic(u))}

	case "variable":
		step := val(p.Step, 160)
		P := 120 + float64(n)*step + 460
		q := math.Mod(t, P)
		const dim = 0.25
		fade := func(v float64) float64 { return clamp01(v / 120) }
		if q < 120 {
			return Pose{A: ptr(1 - (1-dim)*fade(q))}
		}
		on := q - 120 - float64(i)*step
		if p.Mode != "iterative" {
			if on < 0 {
				return Pose{A: ptr(dim)}
			}
			return Pose{A: ptr(dim + (1-dim)*fade(on))}
		}
		lit := 0.0
		if on >= 0 {
			if on < step*1.5 {
				lit = fade(on)
			} else {
				lit = 1 - fade(on-step*1.5)
			}
		}
		end := P - 140
		tail := 0.0
		if q > end {
			tail = fade(q - end)
		}
		return Pose{A: ptr(dim + (1-dim)*math.Max(lit, tail))}

	case "from":
		stagger := 0.0
		if p.By {
			stagger = float64(i) * val(p.Stagger, 80)
		}
		u := (t - p.Delay - stagger) / 1000
		k := Settle(math.Max(u, 0), val(p.Hz, 2.2), val(p.Z, 0.55))
		var out Pose
		apply := func(nl NumList, rest float64, dst **float64) {
			if nl.Set && len(nl.Values) > 0 {
				*dst = ptr(rest + (nl.Values[0]-rest)*k)
			}
		}
		apply(p.X, 0, &out.X)
		apply(p.Y, 0, &out.Y)
		apply(p.R, 0, &out.R)
		apply(p.S, 1, &out.S)
		apply(p.SX, 1, &out.SX)
		apply(p.SY, 1, &out.SY)
		apply(p.GX, 1, &out.GX)
		apply(p.GY, 1, &out.GY)
		if p.A.Set && len(p.A.Values) > 0 {
			a0 := p.A.Values[0]
			out.A = ptr(a0 + (1-a0)*easeOutCubic(u/0.18))
		}
		return out

	case "keys":
		return evalKeys(p, t, i)

	case "turn":
		L := val(p.MS, 1100)
		if i >= len(p.At) {
			return Pose{}
		}
		at := p.At[i]
		q := at + val(p.Step, 0)*(math.Mod(t, L)/L)
		e0, e1 := 70.0, 90.0
		if p.Edge != nil {
			e0, e1 = p.Edge[0], p.Edge[1]
		}
		off := math.Abs(math.Mod(q+540, 360) - 180)
		rad := math.Pi / 180
		return Pose{
			GX: ptr(math.Sin(q*rad) / math.Sin(at*rad)),
			A:  ptr(1 - clamp01((off-e0)/(e1-e0))),
		}

	case "leaf":
		ms := val(p.MS, 560)
		u := (t - float64(i)*val(p.Stagger, 200)) / ms
		if u <= 0 || u >= 1 {
			return Pose{A: ptr(0)}
		}
		g := math.Cos(math.Pi * easeInOutCubic(u))
		if p.Axis == "y" {
			return Pose{GY: ptr(g), A: ptr(1)}
		}
		return Pose{GX: ptr(g), A: ptr(1)}

	case "scan":
		S := val(p.MS, 460)
		H := val(p.Hold, 200)
		const F = 90.0
		Y := p.Axis == "y"
		p0, p1 := val(p.X0, 3), val(p.X1, 21)
		if Y {
			p0, p1 = val(p.Y0, 3), val(p.Y1, 21)
		}
		back := t >= S+H
		u := t / S
		if back {
			u = (t - S - H) / S
		}
		pos := p0
		if t < S {
			pos = p1 + (p0-p1)*easeInOutCubic(u)
		} else if back {
			pos = p0 + (p1-p0)*easeInOutCubic(u)
		}
		if i > 0 {
			if Y {
				return Pose{ClipY: ptr(pos)}
			}
			return Pose{Clip: ptr(pos)}
		}
		var a float64
		if back {
			a = clamp01((t-S-H)/F) * (1 - clamp01((t-2*S-H)/120))
		} else {
			a = clamp01(t/60) * (1 - clamp01((t-S+F)/F))
		}
		if Y {
			return Pose{Y: ptr(pos - 12), A: ptr(a)}
		}
		return Pose{X: ptr(pos - 12), A: ptr(a)}
	}
	return Pose{}
}

func evalKeys(p EffectSpec, t float64, i int) Pose {
	if p.By {
		t -= float64(i) * val(p.Stagger, 70)
	}
	k := maxKeyCount(p)
	goMS := 190 + float64(k-1)*keySeg
	if p.MS != nil && *p.MS > 0 {
		goMS = *p.MS
	}
	var out Pose
	evalChannel := func(nl NumList, rest float64, isAlpha bool, dst **float64) {
		if !nl.Set || len(nl.Values) == 0 {
			return
		}
		home := rest
		if isAlpha && p.Ghost {
			home = 0
		}
		v := nl.Values
		pts := make([]float64, 0, len(v)+1)
		pts = append(pts, home)
		pts = append(pts, v...)
		last := v[len(v)-1]
		if t <= 0 {
			*dst = ptr(home)
			return
		}
		if t < goMS {
			seg := goMS / float64(len(v))
			way := func(q int) int {
				d := pts[q+1] - pts[q]
				if d > 0 {
					return 1
				}
				if d < 0 {
					return -1
				}
				return 0
			}
			a := min(len(v)-1, int(math.Floor(t/seg)))
			b := a + 1
			d := way(a)
			if d != 0 {
				for a > 0 && way(a-1) == d {
					a--
				}
				for b < len(v) && way(b) == d {
					b++
				}
			}
			u := (t - float64(a)*seg) / (float64(b-a) * seg)
			eased := easeInOutCubic(u)
			if a == 0 {
				eased = easeOutCubic(u)
			}
			*dst = ptr(pts[a] + (pts[b]-pts[a])*eased)
			return
		}
		if isAlpha {
			*dst = ptr(last + (home-last)*easeOutCubic((t-goMS)/(keyHome*600)))
		} else {
			*dst = ptr(rest + (last-rest)*Settle((t-goMS)/1000, 2.2, 0.55))
		}
	}
	evalChannel(p.X, 0, false, &out.X)
	evalChannel(p.Y, 0, false, &out.Y)
	evalChannel(p.R, 0, false, &out.R)
	evalChannel(p.S, 1, false, &out.S)
	evalChannel(p.SX, 1, false, &out.SX)
	evalChannel(p.SY, 1, false, &out.SY)
	evalChannel(p.GX, 1, false, &out.GX)
	evalChannel(p.GY, 1, false, &out.GY)
	evalChannel(p.A, 1, true, &out.A)
	return out
}
