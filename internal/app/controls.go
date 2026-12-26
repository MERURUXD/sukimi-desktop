package app

import (
	"math"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	coverR = 12
	rowR   = 12
	miniR  = 4
	sheetR = 24
	// rowPadX is the list row's horizontal inset. The inner cover radius miniR = rowR - rowPadX keeps its corners concentric.
	// Panel padding of 12 plus rowPadX aligns the text in rows with their headings and descriptions.
	// Use a negative rowPadX margin to align the row with surrounding content while letting its hover fill extend outward.
	rowPadX = 8
)

// TestTypographyRules restricts the application to these five font sizes.
const (
	fontSmall = 12
	fontBody  = 14
	fontTitle = 16
	fontHead  = 20
	fontPage  = 30
)

// Shared page section heading, enforced by TestTypographyRules. Callers choose the spacing.
func sectionHead(title, meta string, right func()) ui.Element {
	c := ui.Current()
	return ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Level(2).Label(locales.In(c.Locale()).CommonSectionGroup(title)).Style(style.FontSize(fontHead), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		}
		if right != nil {
			ui.Spacer()
			right()
		}
	})
}

func countDot(s string) {
	ui.Box().Style(style.Position(style.Absolute), style.Top(-3), style.Right(-3), style.MinWidth(16), style.Height(16), style.Padding(0, 4), style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Text)).
		Children(func() {
			ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.Background))
		})
}

// A translucent gray fill avoids muddying backgrounds tinted from cover art.
func fillColor(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.22, 0.12))
}

func glassButton(b ui.Element, t *ui.Theme, on bool) ui.Element {
	tint := style.Transparent
	if on {
		tint = glassOnTint(t)
	}
	elasticButton(b)
	return glassFace(b, tint)
}

// glassFace is the look of a glass button alone, for a material that changes. Wire elasticButton once beside it.
func glassFace(b ui.Element, tint style.Color) ui.Element {
	g := liquid{interactive: true, role: glassClear, tint: tint, ground: flatGround}
	return b.Material(g).Style(style.Background(style.Transparent), style.BorderWidth(1), style.BorderColor(style.Transparent))
}

// glassToggle is a glassButton whose material follows its on state.
func glassToggle(b ui.Element, t *ui.Theme, on func() bool) ui.Element {
	ground := flatGround
	elasticButton(b)
	ui.Effect(func() {
		tint := style.Transparent
		if on() {
			tint = glassOnTint(t)
		}
		onFlat(ground, func() { glassFace(b, tint) })
	})
	return b
}

func glassOnTint(t *ui.Theme) style.Color { return navSelected(t) }

func trackColor(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.2))
}

// tabsInset keeps the default medium tab thumb's corner radius concentric with the track: ctrlR - tabsInset.
// In clipped or horizontally scrolling layouts, reserve tabsLensRoom for the lifted lens, edge stretching, and its shadow.
const (
	tabsInset    = 4
	tabsLensRoom = float32(20)
	tabsCountGap = float32(5) // Gap between the label and its secondary count.
)

// capsuleTabsOpts configures segmented-control sizing.
type capsuleTabsOpts struct {
	Size kitSize
	// TrailingCount renders a final space followed by a number as a smaller, quieter count.
	// The full label is still used for accessibility and for display when truncation is necessary.
	TrailingCount bool
	// Fill makes segments share the container width, for example a row with no other controls. By default, they fit their labels.
	Fill bool
	// With Fill, FitText allocates label widths first, then shares leftover space so longer translations are not unnecessarily truncated.
	FitText bool
	// FocusRef, when non-nil, receives a resolver returning the active (or first) tab segment element for keyboard focus entry.
	FocusRef *func() ui.Element
}

// capsuleMotion is the moving part of capsule tabs.
type capsuleMotion struct {
	x, w, stretch, lift *ui.Animated
	flow                *ui.Animated // Width factor while travelling; height trades against it at constant area.
	placed              bool         // The thumb has a position to move on from.
}

func newCapsuleMotion() *capsuleMotion {
	return &capsuleMotion{
		x:       ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring}),
		w:       ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring}),
		stretch: ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring}),
		lift:    ui.NewAnimated(0, ui.Animation{Spring: capsulePressSpring}),
		flow:    ui.NewAnimated(1, ui.Animation{Spring: capsuleFlowSpring}),
	}
}

// splitTrailingCount separates a space-delimited trailing number, including grouped digits; count is empty if none is found.
func splitTrailingCount(label string) (name, count string) {
	i := strings.LastIndexByte(label, ' ')
	if i <= 0 || i == len(label)-1 {
		return label, ""
	}
	tail := label[i+1:]
	digit := false
	for _, r := range tail {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r == ',' || r == '.' || r == '\u00a0' || r == '\u202f':
		default:
			return label, ""
		}
	}
	if !digit {
		return label, ""
	}
	return strings.TrimRight(label[:i], " "), tail
}

// tabsTrackColor uses a quieter fill than text inputs so the track supports the thumb without dominating the page.
func tabsTrackColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.055)
	}
	return style.RGBA(0, 0, 0, 0.045)
}

// tabsInk defines the text levels. Unselected text uses InkMuted in dark mode but stays near primary ink in light mode to reach 4.5:1.
// Counts are one level quieter while still meeting 4.5:1. The On pair is for the thumb, both resting and lifted into a clear lens.
type tabsInk struct{ name, count, nameOn, countOn style.Color }

func tabsInkFor(tk uiTokens) tabsInk {
	ink := tabsInk{
		name: tk.InkSecondary.Mix(tk.Ink, 0.25), count: tk.InkSecondary,
		nameOn: tk.Ink, countOn: tk.InkSecondary,
	}
	if tk.Dark {
		ink.name, ink.count = tk.InkMuted, tk.InkMuted.Mix(tk.Canvas, 0.12)
	}
	return ink
}

type tabsMetrics struct {
	height       float32 // Track height in DIP.
	inset        float32 // Thumb inset in DIP so the corners stay concentric.
	gap          float32 // Gap between segments in DIP.
	padX         float32 // Horizontal inset per segment in DIP.
	fontSize     float32 // Typography size constant, fontSmall or fontBody.
	fontWeight   int     // Keep font weight fixed so switching selection does not change width.
	liftX        float32 // How far the lifted lens grows past the resting thumb on each side, in DIP.
	liftY        float32 // The same above and below; beyond inset, so the lens leaves the track.
	stretchLimit float32 // How far a drag past either end carries the lens beyond the end segment, in DIP.
	rimRatio     float32 // Refraction edge width as a fraction of the short side.
	rimMax       float32 // Upper bound on refraction edge width in DIP.
}

func tabsMetricsFor(sz kitSize) tabsMetrics {
	switch sz {
	case sizeSM:
		return tabsMetrics{
			height:       sizeSM.height(),
			inset:        2,
			gap:          2,
			padX:         10,
			fontSize:     fontSmall,
			fontWeight:   500,
			liftX:        11,
			liftY:        6.5,
			stretchLimit: 5,
			rimRatio:     0.38,
			rimMax:       11,
		}
	case sizeLG:
		return tabsMetrics{
			height:       sizeLG.height(),
			inset:        4,
			gap:          3,
			padX:         16,
			fontSize:     fontBody,
			fontWeight:   600,
			liftX:        15,
			liftY:        10,
			stretchLimit: 8,
			rimRatio:     0.36,
			rimMax:       16,
		}
	default:
		return tabsMetrics{
			height:       ctrlH,
			inset:        tabsInset,
			gap:          2,
			padX:         12,
			fontSize:     fontBody,
			fontWeight:   500,
			liftX:        13,
			liftY:        9,
			stretchLimit: 6,
			rimRatio:     0.36,
			rimMax:       14,
		}
	}
}

// capsuleTabsWidth estimates a size variant's ideal width so constrained panels can choose to wrap.
func capsuleTabsWidth(sz kitSize, labels []string) float32 {
	tm := tabsMetricsFor(sz)
	attr := style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))
	need := 2*tm.inset + tm.gap*float32(max(len(labels)-1, 0))
	for _, s := range labels {
		need += shapeText(s, attr, 0).Width + 2*tm.padX
	}
	return need
}

// capsuleTabsCountWidth is capsuleTabsWidth for labels drawn with TrailingCount.
func capsuleTabsCountWidth(sz kitSize, labels []string) float32 {
	names := make([]string, len(labels))
	counts := float32(0)
	for i, s := range labels {
		name, count := splitTrailingCount(s)
		names[i] = name
		if count != "" {
			counts += tabsCountGap + shapeText(count, style.Of(style.FontSize(fontSmall), style.FontWeight(style.Weight(tabsMetricsFor(sz).fontWeight))), 0).Width
		}
	}
	return capsuleTabsWidth(sz, names) + counts
}

const (
	capsuleHoldDelay     = 100 * time.Millisecond // Hold an unselected segment this long to grow a glass lens at the pointer.
	capsuleDragThreshold = float32(4)             // Begin direct manipulation after this much horizontal movement.
	capsuleLandFade      = 360 * time.Millisecond // Fade-out duration of the glow after the thumb settles.
)

var (
	capsuleSpring      = ui.SpringOptions{Duration: 400 * time.Millisecond, Bounce: 0.15}
	capsuleDragSpring  = ui.SpringOptions{Duration: 120 * time.Millisecond, Bounce: 0} // Trails the pointer slightly, so a stopped drag comes to rest.
	capsulePressSpring = ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0}
	capsuleFlowSpring  = ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.40}
	capsuleDimSpring   = ui.SpringOptions{Duration: 480 * time.Millisecond, Bounce: 0}
	toggleSpring       = ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.35}
	toggleLiftSpring   = ui.SpringOptions{Duration: 170 * time.Millisecond, Bounce: 0}
)

const (
	tabsFlowGain  = 1.2e-4       // Extra width per DIP per second of thumb speed.
	tabsLandRange = float32(24)  // The lens starts to land this close to its segment, in DIP.
	tabsPart      = float32(2.4) // Color separation at the lens's ends, in DIP.
	togglePart    = float32(1.8)
)

type capsuleDragKey struct{}

type capsuleDragState struct {
	init        bool
	prevSel     int
	lastTrackW  float32
	dragging    bool
	moved       bool
	grabActive  bool
	budding     bool
	pressIdx    int
	pressTime   time.Time
	startPX     float32
	startPY     float32
	grabRatio   float32
	dragTargetX float32
	dragTargetW float32
	pillX       float32
	pillW       float32
	lastX       float32
	lastW       float32
	traveling   bool
	landedAt    time.Time
	landPos     ui.Point
	lastLightPX float32
	lastLightPY float32
	hasLightPos bool
}

type toggleDragKey struct{}

type toggleDragState struct {
	dragging bool
	moved    bool
	startOn  bool
	startPX  float32
	dragPos  float32
	rawOver  float32 // Pointer travel past either switch endpoint, in DIP.
}

// rubberband maps overshoot smoothly into (-limit, +limit): initially responsive but bounded as the drag continues.
func rubberband(over, limit float32) float32 {
	if over == 0 || limit <= 0 {
		return 0
	}
	sign := float32(1)
	if over < 0 {
		sign = -1
		over = -over
	}
	return sign * (limit * over / (over + limit/0.38))
}

// stretchRect uses signed stretch, bounded by limit, to preserve volume as the track stretches.
// The pulled end extends, the opposite end follows slightly, and the track compresses vertically to mimic Liquid Glass.
func stretchRect(r ui.Rect, stretch, limit, maxSquash float32) ui.Rect {
	if stretch == 0 || limit <= 0 {
		return r
	}
	u := min(float32(math.Abs(float64(stretch)))/limit, 1)
	sq := maxSquash * u
	out := r
	if stretch > 0 {
		out.X += 0.16 * stretch
		out.W += 0.84 * stretch
	} else {
		out.X += stretch
		out.W -= 0.84 * stretch
	}
	out.Y += sq * 0.5
	out.H = max(out.H-sq, 2)
	return out
}

func nearestSegIndex(spans []struct{ x, w float32 }, x float32) int {
	best, bestDist := -1, float32(math.Inf(1))
	for i, sp := range spans {
		if sp.w <= 0 {
			continue
		}
		if x >= sp.x && x <= sp.x+sp.w {
			return i
		}
		d := float32(math.Abs(float64(x - (sp.x + sp.w*0.5))))
		if d < bestDist {
			bestDist, best = d, i
		}
	}
	return best
}

// MyGo's standard Segmented uses theme-fixed radii, so draw capsule tabs with SegmentedBase.
// Support clicks, horizontal drags, hold-to-grow on an unselected segment, and elastic edge stretch.
// Keep shape changes and the resting/refracting material on the same contour.
// Synchronize the label color split and the pointer-following light, directional bevel highlights, and settling glow in the same frame.
func capsuleTabs(selected *int, labels ...string) ui.Element {
	return capsuleTabsWith(selected, capsuleTabsOpts{}, labels...)
}

func capsuleTabsWith(selected *int, opts capsuleTabsOpts, labels ...string) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	reduce := kitPrefs().ReduceMotion
	tm := tabsMetricsFor(opts.Size)
	trackR := tm.height / 2
	segR := max(trackR-tm.inset, 2)

	sig := bridge(selected)
	parts := ui.SegmentedBase(sig)
	track := parts.Group.Style(
		style.Height(tm.height), style.Padding(tm.inset), style.Gap(tm.gap),
		style.Radius(trackR), style.Align(style.Stretch), style.NoShrink(true),
	)
	bridgeOnChange(track, selected, sig)

	segEls := make([]ui.Element, len(labels))
	segHov := make([]*ui.Animated, len(labels))
	segDim := make([]*ui.Animated, len(labels)) // Fades the label of a pressed, unselected segment.
	textAttr := style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))
	countAttr := style.Of(style.FontSize(fontSmall), style.FontWeight(style.Weight(tm.fontWeight)))
	ink := tabsInkFor(tk)
	// The track draws labels that fit, split at the lens edge; those elements use transparent text. Let the elements render their own truncated labels otherwise.
	type tabText struct {
		name, count string
		w           float32 // Combined width of the label, the count, and the gap between them.
	}
	shaped := make([]tabText, len(labels))
	split := make([]*ui.Signal[bool], len(labels))
	for i, lbl := range labels {
		name, count := lbl, ""
		if opts.TrailingCount {
			name, count = splitTrailingCount(lbl)
		}
		ly := shapeText(name, textAttr, 0)
		shaped[i] = tabText{name: name, count: count, w: ly.Width}
		if count != "" {
			shaped[i].w += tabsCountGap + shapeText(count, countAttr, 0).Width
		}
		split[i] = ui.NewSignal(false)
		segHov[i] = ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond})
		segDim[i] = ui.NewAnimated(0, ui.Animation{Spring: capsuleDimSpring})
	}
	dimOnly := func(idx int) {
		for i, d := range segDim {
			target := float32(b2i(i == idx))
			switch {
			case reduce:
				d.Jump(target)
			case d.Target() != target:
				d.Set(target)
			}
		}
	}

	motion := newCapsuleMotion()
	pillX, pillW, stretch, lift, flow := motion.x, motion.w, motion.stretch, motion.lift, motion.flow
	held := ui.NewSignal(false)

	spansOf := func() ([]struct{ x, w float32 }, ui.Rect) {
		tb := track.LayoutBounds()
		out := make([]struct{ x, w float32 }, len(segEls))
		if tb.W <= 0 {
			return out, tb
		}
		for i, el := range segEls {
			sb := el.LayoutBounds()
			if sb.W > 0 {
				out[i] = struct{ x, w float32 }{x: sb.X - tb.X, w: sb.W}
			}
		}
		return out, tb
	}

	syncPill := func(jump bool) {
		spans, tb := spansOf()
		idx := sig.Peek()
		if tb.W <= 0 || idx < 0 || idx >= len(spans) || spans[idx].w <= 0 {
			return
		}
		sp := spans[idx]
		if jump || reduce || !motion.placed {
			motion.placed = true
			pillX.Jump(sp.x)
			pillW.Jump(sp.w)
			stretch.Jump(0)
			return
		}
		pillX.Set(sp.x)
		pillW.Set(sp.w)
		stretch.Set(0)
	}

	var dragging, moved bool
	var startPX, grabRatio float32
	var dragTargetX, dragTargetW float32

	handlePointer := func(e ui.PointerEvent) {
		spans, tb := spansOf()
		if tb.W <= 0 || len(spans) == 0 {
			return
		}
		minEdge, maxEdge := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, sp := range spans {
			if sp.w > 0 {
				minEdge = min(minEdge, sp.x)
				maxEdge = max(maxEdge, sp.x+sp.w)
			}
		}
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 {
				return
			}
			dragging, moved = true, false
			startPX = e.X
			idx := sig.Peek()
			curX, curW := pillX.Peek(), pillW.Peek()
			if curW <= 0 && idx >= 0 && idx < len(spans) {
				curX, curW = spans[idx].x, spans[idx].w
			}
			if curW > 0 {
				grabRatio = min(max((e.X-curX)/curW, 0.15), 0.85)
			} else {
				grabRatio = 0.5
			}
			dragTargetX, dragTargetW = curX, curW
			// Only a grabbed thumb lifts at once. Elsewhere the pressed label dims until the press turns into a drag.
			if e.X >= curX && e.X <= curX+curW {
				held.Set(true)
			} else {
				dimOnly(nearestSegIndex(spans, e.X))
			}
		case ui.PointerMove:
			if !dragging {
				return
			}
			if math.Abs(float64(e.X-startPX)) >= float64(capsuleDragThreshold) {
				moved = true
			}
			if !moved {
				return
			}
			held.Set(true)
			dimOnly(-1)
			hoverIdx := nearestSegIndex(spans, e.X)
			if hoverIdx < 0 {
				hoverIdx = sig.Peek()
			}
			wantW := spans[hoverIdx].w
			if reduce {
				pillW.Jump(wantW)
			} else {
				pillW.Set(wantW)
			}
			curW := pillW.Peek()
			if curW <= 0 {
				curW = wantW
			}
			rawX := e.X - grabRatio*curW
			minX, maxX := minEdge, max(maxEdge-curW, minEdge)
			var over, clampedX float32
			switch {
			case rawX < minX:
				over, clampedX = rawX-minX, minX
			case rawX > maxX:
				over, clampedX = rawX-maxX, maxX
			default:
				clampedX = rawX
			}
			dragTargetX, dragTargetW = clampedX, curW
			if reduce {
				pillX.Jump(clampedX)
			} else {
				pillX.Animate(clampedX, ui.Animation{Spring: capsuleDragSpring})
				stretch.Jump(rubberband(over, tm.stretchLimit))
			}
		case ui.PointerRelease, ui.PointerCancel:
			wasDrag, wasMoved := dragging, moved
			dragging, moved = false, false
			held.Set(false)
			dimOnly(-1)
			if !wasDrag {
				return
			}
			if wasMoved && e.Kind != ui.PointerCancel {
				if idx := nearestSegIndex(spans, dragTargetX+dragTargetW*0.5); idx >= 0 && idx != sig.Peek() {
					*selected = idx
					sig.Set(idx)
					track.SetChanged()
					touch()
				}
			}
			syncPill(false)
		}
	}

	track.OnPointer(handlePointer)

	track.Children(func() {
		for i, lbl := range labels {
			i, lbl := i, lbl
			// When the track can shrink, shrink the segments with it and truncate the labels.
			seg := parts.Segment().Style(style.Padding(0, tm.padX), style.Radius(segR), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.Shrink(1))
			switch {
			case opts.Fill && opts.FitText:
				seg.Style(style.Grow(1), style.Basis(style.Auto))
			case opts.Fill:
				seg.Style(style.Grow(1), style.Basis(0))
			}
			segEls[i] = seg
			seg.OnHover(func(in bool) {
				target := float32(b2i(in))
				if reduce {
					segHov[i].Jump(target)
				} else {
					segHov[i].Set(target)
				}
			})
			seg.OnPointer(func(e ui.PointerEvent) {
				tb := track.LayoutBounds()
				sb := seg.LayoutBounds()
				e.X += sb.X - tb.X
				e.Y += sb.Y - tb.Y
				handlePointer(e)
			})
			seg.Children(func() {
				fs := float32(fontBody)
				if opts.Size == sizeSM {
					fs = fontSmall
				}
				ui.Text(lbl).Style(
					style.FontSize(fs), style.FontWeight(style.Weight(tm.fontWeight)), style.SingleLine(true), style.MinWidth(0),
					style.TextColor(func() style.Color {
						if split[i].Get() {
							return style.Transparent
						}
						off := ink.name.Mix(tk.Ink, 0.55*segHov[i].Get())
						off = off.Alpha(1 - 0.8*segDim[i].Get())
						// The truncated label changes with the share of its segment under the thumb, not with the selection the thumb is still travelling to.
						cover := float32(b2i(sig.Get() == i))
						x, w := pillX.Get(), pillW.Get()
						if spans, _ := spansOf(); motion.placed && spans[i].w > 0 && w > 0 {
							sp := spans[i]
							cover = min(max((min(x+w, sp.x+sp.w)-max(x, sp.x))/sp.w, 0), 1)
						}
						return off.Mix(ink.nameOn, cover)
					}),
				)
			})
		}
	})
	if opts.FocusRef != nil {
		*opts.FocusRef = func() ui.Element {
			idx := sig.Peek()
			if idx >= 0 && idx < len(segEls) && segEls[idx].Valid() {
				return segEls[idx]
			}
			if len(segEls) > 0 && segEls[0].Valid() {
				return segEls[0]
			}
			return ui.Element{}
		}
	}

	trackSize := track.Size()
	ui.Watch(trackSize.Get, func(sz, _ ui.Size) {
		if sz.Width > 0 {
			spans, _ := spansOf()
			for i, sp := range spans {
				split[i].Set(sp.w > 0 && shaped[i].w <= sp.w-2*tm.padX+1.5)
			}
		}
		if sz.Width > 0 && !dragging {
			syncPill(true)
		}
	})
	// Arrow, Home, and End keys place the thumb immediately; clicks keep the spring. OnKey runs before SegmentedBase's own key handling.
	keyJump := false
	track.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
			keyJump = true
		}
		return false
	})
	ui.Watch(sig.Get, func(_, _ int) {
		jump := keyJump
		keyJump = false
		if !dragging {
			syncPill(jump)
		}
	})
	ui.Watch(func() float32 {
		away := math.Abs(float64(pillX.Get() - pillX.Target()))
		moving := !reduce && (away > float64(tabsLandRange) || math.Abs(float64(stretch.Get())) > 0.35)
		return float32(b2i(held.Get() || moving))
	}, func(target, _ float32) {
		if reduce {
			lift.Jump(target)
		} else {
			lift.Set(target)
		}
	})
	ui.Watch(func() float32 {
		pillX.Get()
		if reduce || pillX.Settled() {
			return 0
		}
		return float32(math.Abs(float64(pillX.Velocity())))
	}, func(speed, _ float32) {
		flow.Set(1 + min(tabsFlowGain*speed, 0.30))
	})
	ui.Effect(func() {
		sig.Get()
		trackSize.Get()
		pillX.Get()
		pillW.Get()
		stretch.Get()
		lift.Get()
		flow.Get()
		for i, h := range segHov {
			h.Get()
			segDim[i].Get()
			split[i].Get()
		}
		track.Repaint()
	})

	paintRestPill := func(p *ui.Painter, box ui.Rect, a float32) {
		if box.W <= 0 || box.H <= 0 {
			return
		}
		rad := min(box.W, box.H) * 0.5
		if t.Dark {
			// Use a fill alone to lift the thumb; a border or top highlight looks like an extra line on the capsule.
			p.Fill(box, style.RGBA(255, 255, 255, 0.13*a), rad)
			return
		}
		p.Shadow(box, rad, 0, 1, 2, 0, style.RGBA(0, 0, 0, 0.07*a))
		p.Fill(box, style.RGBA(255, 255, 255, a), rad)
		p.Border(box, style.RGBA(0, 0, 0, 0.05*a), 1, rad)
	}

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		spans, tb := spansOf()
		idx := sig.Peek()
		p.Fill(r, tabsTrackColor(t), trackR)
		if kitPainterPrefs(p).HighContrast {
			p.Border(r, kitTokensFor(t, true).Border, 1, trackR)
		}
		if len(labels) == 0 || idx < 0 || idx >= len(spans) || tb.W <= 0 || spans[idx].w <= 0 {
			return
		}
		curX, curW := pillX.Peek(), pillW.Peek()
		if !motion.placed || curW <= 0 {
			curX, curW = spans[idx].x, spans[idx].w
		}
		up01 := min(max(lift.Peek(), 0), 1)
		hoverFade := 1 - up01
		for i, sp := range spans {
			hv := segHov[i].Peek()
			if i == idx || hv <= 0.01 || sp.w <= 0 || hoverFade <= 0.01 {
				continue
			}
			hr := ui.Rect{X: r.X + sp.x, Y: r.Y + tm.inset, W: sp.w, H: max(r.H-2*tm.inset, 0)}
			p.Fill(hr, style.RGBA(128, 128, 128, 0.12*hv*hoverFade), min(hr.W, hr.H)*0.5)
		}

		minPillX := r.X + tm.inset
		x := min(max(r.X+curX, minPillX), max(r.X+r.W-tm.inset-curW, minPillX))
		kind := sliderLensMode(p)
		lensClears := kind != sliderLensSolid
		// An opaque thumb stays within the track; the lens covers more than the track and may be carried past its ends.
		dx, dy := 1.5*up01, 0.8*up01
		if lensClears {
			x += stretch.Peek()
			dx, dy = tm.liftX*up01, tm.liftY*up01
		}
		lensBox := ui.Rect{X: x - dx, Y: r.Y + tm.inset - dy, W: curW + 2*dx, H: max(r.H-2*tm.inset, 0) + 2*dy}
		if f := min(max(flow.Peek(), 0.80), 1.30); f != 1 {
			// Travel draws the thumb long and thin, and stopping squashes it back. Cap the gain so a wide segment does not balloon.
			grow := min(max(lensBox.W*(f-1), -10), 10)
			h := lensBox.H * lensBox.W / max(lensBox.W+grow, 1)
			if !lensClears {
				h = min(h, r.H)
			}
			lensBox = ui.Rect{X: lensBox.X - grow/2, Y: lensBox.Y + (lensBox.H-h)/2, W: lensBox.W + grow, H: h}
		}

		splitL, splitR := lensBox.X, lensBox.X+lensBox.W
		// paintLabels draws the labels in col where they fall inside or outside the thumb's left and right edges.
		paintLabels := func(inside bool, col func(i int, count bool) style.Color) {
			for i, sp := range spans {
				if !split[i].Peek() {
					continue
				}
				paint := func(ly *ui.TextLayout, x, y, w float32, c style.Color) {
					part := func(from, to float32) {
						if to > from {
							p.Clip(ui.Rect{X: from, Y: r.Y, W: to - from, H: r.H}, 0, func() { p.Text(ly, x, y, c) })
						}
					}
					left, right := x-2, x+w+2
					if inside {
						part(max(left, splitL), min(right, splitR))
						return
					}
					part(left, min(right, splitL))
					part(max(left, splitR), right)
				}
				tx := r.X + sp.x + (sp.w-shaped[i].w)*0.5
				nameLy := p.ShapeText(shaped[i].name, textAttr, 0)
				ty := r.Y + (r.H-nameLy.Height)*0.5
				paint(nameLy, tx, ty, nameLy.Width, col(i, false))
				if shaped[i].count != "" {
					countLy := p.ShapeText(shaped[i].count, countAttr, 0)
					cy := ty
					if len(nameLy.Lines) > 0 && len(countLy.Lines) > 0 {
						cy += nameLy.Lines[0].Baseline - countLy.Lines[0].Baseline
					}
					paint(countLy, tx+nameLy.Width+tabsCountGap, cy, countLy.Width, col(i, true))
				}
			}
		}
		paintLabels(false, func(i int, count bool) style.Color {
			hv := 0.50 * segHov[i].Peek() * hoverFade
			dim := 1 - 0.8*min(max(segDim[i].Peek(), 0), 1)
			if count {
				return ink.count.Mix(ink.countOn, hv).Alpha(dim)
			}
			return ink.name.Mix(tk.Ink, hv).Alpha(dim)
		})
		inkOn := func(_ int, count bool) style.Color {
			if count {
				return ink.countOn
			}
			return ink.nameOn
		}
		fillA := float32(1)
		if lensClears && up01 > 0.004 {
			// The glass bends the ink beneath it. The solid thumb then fades out on top of the glass, so its outline always fills the lens.
			fillA = 1 - up01
			paintLabels(true, inkOn)
			if kind == sliderLensRegular {
				paintRegularTabsLens(p, lensBox, up01, tabsPart)
			} else {
				paintSliderLens(p, sliderLensParams{
					box:        lensBox,
					lift:       up01,
					zoom:       0.10,
					rimRatio:   tm.rimRatio,
					rimMax:     tm.rimMax,
					shiftRatio: 0.88,
					dispersion: 0.16,
					blur:       0.75 * (1 - up01) * up01,
				})
			}
		}
		if fillA > 0.004 {
			paintRestPill(p, lensBox, fillA)
			// Repeat the ink over the fading fill, dropping it before the bent ink beneath moves far enough to show double.
			inkA := min(2*fillA, 1)
			paintLabels(true, func(i int, count bool) style.Color { return inkOn(i, count).Alpha(inkA) })
		}
	})
	return track
}

// Forms and dialogs share kitCheckRow's 6-DIP rounded checkboxes and spring check animation.
func checkRow(key, label, hint string, on, off func() bool, onToggle func(), extra func()) ui.Element {
	return kitCheckRow(key, label, hint, on, off, onToggle, extra)
}

func pill(label string, icon *ui.SVG) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: icon})
}

func softButton(label string) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeSM})
}

func softButtonLive(label func() string) ui.Element {
	return kitButton("", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Text: label})
}

func iconPill(label string, icon *ui.SVG) ui.Element {
	return kitIconButton(label, icon, kitButtonOpts{Variant: btnGlass, Size: sizeMD})
}

func pickBarNeedsCompact(width, widest float32, status, selectAll string, actions []string) bool {
	if width < widest-60 {
		return true
	}
	statusW := shapeText(status, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width
	bodyAttr := style.Of(style.FontSize(fontBody))
	selectW := shapeText(selectAll, bodyAttr, 0).Width
	required := statusW + selectW + float32(2*(barPad-1)+18+32+barBtn+4+3*6)
	for _, label := range actions {
		required += shapeText(label, bodyAttr, 0).Width + 2*14 + 6 + 15 + 6
	}
	return width < required
}

// toggle uses AccentText for the resting on thumb so it remains distinct from a near-white accent in dark mode.
// Clicks and horizontal drags lift the thumb past the track as a clear lens, lengthening it mid-travel.
// on reads the current value; call set only for user changes.
func toggle(on func() bool, set func(bool)) ui.Element {
	const (
		trackW, trackH = float32(44), float32(26)
		inset          = float32(3)
		lensD          = float32(34) // Lifted lens diameter: 4 DIP past the track above and below.
	)
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	rtl := ui.Untrack(c.Direction) == ui.RightToLeft
	reduce := kitPrefs().ReduceMotion

	sw := ui.ButtonBase().Role(ui.RoleSwitch).Checked(on).Style(style.Width(trackW), style.Height(trackH),
		style.Radius(trackH/2), style.Background(style.Transparent), style.NoShrink(true))
	knob := ui.NewAnimated(float32(b2i(ui.Untrack(on))), ui.Animation{Spring: toggleSpring})
	lift := ui.NewAnimated(0, ui.Animation{Spring: toggleLiftSpring})
	held := ui.NewSignal(false)
	st := &toggleDragState{}
	// dropped holds the value to commit after releasing inside the switch. The engine also emits a click after the release callback.
	var dropped *bool

	rest := func() {
		target := float32(b2i(ui.Untrack(on)))
		if reduce {
			knob.Jump(target)
			return
		}
		knob.Set(target)
	}
	commit := func(v bool) {
		if v != ui.Untrack(on) {
			set(v)
			touch()
		}
		rest()
	}
	sw.OnPress(held.Set)
	sw.OnClick(func() {
		if dropped != nil {
			v := *dropped
			dropped = nil
			commit(v)
			return
		}
		commit(!ui.Untrack(on))
	})
	sw.OnPointer(func(e ui.PointerEvent) {
		b := sw.LayoutBounds()
		switch e.Kind {
		case ui.PointerPress:
			dropped = nil
			if e.Button != 0 {
				return
			}
			v := ui.Untrack(on)
			*st = toggleDragState{dragging: true, startOn: v, startPX: e.X, dragPos: float32(b2i(v))}
		case ui.PointerMove:
			if !st.dragging {
				return
			}
			if math.Abs(float64(e.X-st.startPX)) >= 3 {
				st.moved = true
			}
			if !st.moved {
				return
			}
			span := b.W - b.H
			if span <= 0 {
				span = trackW - trackH
			}
			delta := (e.X - st.startPX) / span
			if rtl {
				delta = -delta
			}
			st.dragPos = min(max(float32(b2i(st.startOn))+delta, 0), 1)
			knob.Jump(st.dragPos)
		case ui.PointerRelease, ui.PointerCancel:
			moved, want := st.dragging && st.moved, st.dragPos >= 0.5
			*st = toggleDragState{}
			if !moved {
				return
			}
			switch {
			case e.Kind == ui.PointerCancel:
				rest()
			case e.X >= 0 && e.X < b.W && e.Y >= 0 && e.Y < b.H:
				dropped = &want
			default:
				commit(want)
			}
		}
	})
	// Follow external value changes, including failed-save rollback or sync from another client.
	ui.Watch(on, func(bool, bool) {
		if !st.dragging {
			rest()
		}
	})
	ui.Watch(func() float32 {
		// Compare with the target, so a tap keeps the thumb lifted from the press into the first frame of its travel;
		// the speed keeps it up through the overshoot.
		away := math.Abs(float64(knob.Get() - knob.Target()))
		moving := !reduce && !knob.Settled() && (away > 0.05 || math.Abs(float64(knob.Velocity())) > 1.5)
		return float32(b2i(held.Get() || moving))
	}, func(target, _ float32) {
		if reduce {
			lift.Jump(target)
		} else {
			lift.Set(target)
		}
	})
	ui.Effect(func() {
		on()
		knob.Get()
		lift.Get()
		sw.Repaint()
	})

	off := t.Border.Mix(t.Text, 0.15)
	return sw.Draw(func(p *ui.Painter, r ui.Rect) {
		pos := knob.Peek()
		clamped := min(max(pos, 0), 1)
		up := min(max(lift.Peek(), 0), 1)
		trackCol := off.Mix(t.Accent, clamped)
		knobCol := style.RGB(255, 255, 255).Mix(t.AccentText, clamped)
		tr := r
		p.Fill(tr, trackCol, tr.H*0.5)
		if kitPainterPrefs(p).HighContrast {
			p.Border(tr, kitTokensFor(t, true).Border, 1, tr.H*0.5)
		}

		d := max(tr.H-2*inset, 4)
		// Let the spring overshoot show, but keep the resting thumb inside the track.
		travel := max(tr.W-tr.H, 1)
		at := min(max(pos, -(inset-1)/travel), 1+(inset-1)/travel)
		if rtl {
			at = 1 - at
		}
		cx := tr.X + inset + d/2 + at*travel
		cy := tr.Y + tr.H/2
		kind := sliderLensMode(p)
		// Lengthen the thumb halfway across, both resting and lifted.
		mid := float32(math.Sin(math.Pi * float64(clamped)))
		kw, kh := d+8*mid, d-2*mid
		if kind == sliderLensSolid {
			kw, kh = kw+3*up, kh+up
		} else {
			kw += (lensD - kw + 8*mid) * up
			kh += (lensD - kh - 2*mid) * up
		}
		k := ui.Rect{X: cx - kw/2, Y: cy - kh/2, W: kw, H: kh}
		rad := kh / 2
		solidA := float32(1)
		if kind != sliderLensSolid && up > 0.004 {
			solidA = 1 - up
			if kind == sliderLensRegular {
				paintRegularTabsLens(p, k, up, togglePart)
			} else {
				paintSliderLens(p, sliderLensParams{
					box:        k,
					lift:       up,
					zoom:       0.10,
					rimRatio:   0.42,
					rimMax:     10,
					shiftRatio: 0.90,
					dispersion: 0.18,
				})
			}
		}
		// The solid thumb fades on top of the glass, so its outline always fills the lens.
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.25*solidA))
			p.Fill(k, knobCol.Alpha(solidA), rad)
		}
	})
}

func sliderFraction(v, lo, hi float64) float32 {
	if hi <= lo {
		return 0
	}
	return float32(max(0, min(1, (v-lo)/(hi-lo))))
}

// slider lifts and magnifies its thumb into a lens that refracts the track during a drag.
// At either endpoint, the track and thumb stretch within bounds and spring back on release.
func slider(value *float64, lo, hi float64, opts ...ui.SliderOptions) ui.Element {
	const stretchLimit = float32(7)
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	rtl := ui.Untrack(c.Direction) == ui.RightToLeft
	reduce := kitPrefs().ReduceMotion
	kw, kh := t.Space(5), t.Space(4)

	sig := bridge(value)
	sl := ui.SliderBase(sig, lo, hi, opts...).FocusRing(false).Style(
		style.Height(t.Space(5)), style.MinWidth(t.Space(20)), style.Padding(0, kw/2, 0, kw/2),
	)
	bridgeOnChange(sl, value, sig)
	heldAnim := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond})
	stretch := ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring})
	pressed := ui.NewSignal(false)

	sl.OnPress(func(down bool) {
		pressed.Set(down)
		target := float32(b2i(down))
		if reduce {
			heldAnim.Jump(target)
		} else {
			heldAnim.Set(target)
		}
		if !down {
			if reduce {
				stretch.Jump(0)
			} else {
				stretch.Set(0)
			}
		}
	})
	sl.OnPointer(func(e ui.PointerEvent) {
		if reduce {
			return
		}
		switch e.Kind {
		case ui.PointerPress, ui.PointerMove:
			if !pressed.Peek() {
				return
			}
			b := sl.LayoutBounds()
			var over float32
			if b.W > kw {
				switch {
				case e.X < kw/2:
					over = e.X - kw/2
				case e.X > b.W-kw/2:
					over = e.X - (b.W - kw/2)
				}
			}
			stretch.Jump(rubberband(over, stretchLimit))
		case ui.PointerRelease, ui.PointerCancel:
			stretch.Set(0)
		}
	})
	ui.Effect(func() {
		sig.Get()
		heldAnim.Get()
		stretch.Get()
		sl.FocusVisible()
		sl.Repaint()
	})

	fill := t.Accent
	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		frac := sliderFraction(sig.Peek(), lo, hi)
		if rtl {
			frac = 1 - frac
		}
		held := heldAnim.Peek()
		stVal := stretch.Peek()
		stretchU := min(float32(math.Abs(float64(stVal)))/stretchLimit, 1)

		h := t.Space(1.5)
		cy := r.Y + r.H/2
		rawTrack := ui.Rect{X: r.X, Y: cy - h/2, W: r.W, H: h}
		track := stretchRect(rawTrack, stVal, stretchLimit, 1.2)
		th := track.H
		x := track.X + kw/2 + max(track.W-kw, 0)*frac
		kind := sliderLensMode(p)

		p.Fill(track, t.Border, th/2)
		if kitPainterPrefs(p).HighContrast {
			p.Border(track, kitTokensFor(t, true).BorderStrong, 1, th/2)
		}
		if rtl {
			p.Fill(ui.Rect{X: x, Y: track.Y, W: max(track.X+track.W-x, 0), H: th}, fill, th/2)
		} else {
			p.Fill(ui.Rect{X: track.X, Y: track.Y, W: max(x-track.X, 0), H: th}, fill, th/2)
		}

		grow := 1 + 0.35*held
		if kind == sliderLensSolid {
			grow = 1 + 0.12*held
		}
		knobW := kw*grow + 3.0*stretchU
		knobH := max(kh*grow-1.4*stretchU, 6)
		k := ui.Rect{X: x - knobW/2, Y: cy - knobH/2, W: knobW, H: knobH}
		rad := k.H / 2
		face := style.RGB(255, 255, 255)
		if t.Dark {
			face = style.RGB(224, 225, 225)
		}
		solidA := float32(1)
		if kind != sliderLensSolid {
			solidA = 1 - held
		}
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 0.5, 1, 0, style.RGBA(0, 0, 0, 0.08*solidA))
			p.Shadow(k, rad, 0, 1.5, 7, 0, style.RGBA(0, 0, 0, 0.10*solidA))
			p.Fill(k, face.Alpha(solidA), rad)
		}
		if held > 0.004 && kind != sliderLensSolid {
			paintSliderLens(p, sliderLensParams{
				box:        k,
				lift:       held,
				zoom:       0.12,
				rimRatio:   0.42,
				rimMax:     12,
				shiftRatio: 0.90,
				dispersion: 0.18,
			})
		}
		if sl.FocusVisible() {
			p.FocusRing(k, rad)
		}
	})
	return sl
}
