package app

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func approx64(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func approx32(a, b, tol float32) bool {
	return absDiff32(a, b) <= tol
}

func TestMorphSpringAnalyticalAndLargeStep(t *testing.T) {
	cases := []struct {
		name  string
		stiff float64
		damp  float64
	}{
		{"欠阻尼展开", morphOpenStiffness, morphOpenDamping},
		{"欠阻尼收起", morphCloseStiffness, morphCloseDamping},
		{"临界阻尼跟踪", morphTrackStiffness, morphTrackDamping},
		{"收尾加阻尼", morphCloseStiffness, morphCloseTailDamping},
	}

	for _, tc := range cases {
		// Semigroup law: two successive steps must match one combined step.
		v1, vel1 := stepSpring(0.15, -1.8, 1.0, 0.037, tc.stiff, tc.damp)
		v2, vel2 := stepSpring(v1, vel1, 1.0, 0.083, tc.stiff, tc.damp)
		vs, vels := stepSpring(0.15, -1.8, 1.0, 0.120, tc.stiff, tc.damp)
		if !approx64(v2, vs, 1e-12) || !approx64(vel2, vels, 1e-11) {
			t.Fatalf("%s semigroup error is too large: split (%v,%v) vs single step (%v,%v)", tc.name, v2, vel2, vs, vels)
		}

		// A zero time step must not jump.
		v0, vel0 := stepSpring(0.42, 3.5, 1.0, 0, tc.stiff, tc.damp)
		if v0 != 0.42 || vel0 != 3.5 {
			t.Fatalf("%s dt=0 should leave state unchanged: (%v,%v)", tc.name, v0, vel0)
		}

		// A single 1 s step settles within the 1e-3 state threshold: the slow overdamped root of -8.92 leaves about 2.2e-4.
		vBig, velBig := stepSpring(0, 0, 1.0, 1.0, tc.stiff, tc.damp)
		if !approx64(vBig, 1.0, morphNormPosEps) || math.Abs(velBig) > morphNormVelEps {
			t.Fatalf("%s did not converge at dt=1s: val=%v vel=%v", tc.name, vBig, velBig)
		}

		// A very large step of 100 s converges exactly without overflow.
		vHuge, velHuge := stepSpring(0.3, 12.0, 1.0, 100.0, tc.stiff, tc.damp)
		if vHuge != 1.0 || velHuge != 0 {
			t.Fatalf("%s unexpected state at dt=100s: val=%v vel=%v", tc.name, vHuge, velHuge)
		}
	}

	// Third- and fifth-order impulse envelopes start with zero velocity, peak at order/ω as in the closed form, and obey the semigroup law.
	for _, order := range []int{3, 5} {
		omega := float64(order) / 0.09
		var pulse impulseChannel
		pulse.impulseTo(25.0, omega, order)
		peakT := float64(order) / omega
		for _, frac := range []float64{0.3, 0.7, 1.6} {
			var at impulseChannel
			at.impulseTo(25.0, omega, order)
			at.step(peakT * frac)
			want := 25 * math.Pow(frac, float64(order)) * math.Exp(float64(order)*(1-frac))
			if !approx64(at.val, want, 1e-9) {
				t.Fatalf("Order %d envelope at %.1f times the peak time = %v, want %v", order, frac, at.val, want)
			}
		}
		pulse.step(peakT)
		if !approx64(pulse.val, 25.0, 1e-9) || !approx64(pulse.vel, 0, 1e-7) {
			t.Fatalf("Order %d impulse is incorrect at its peak: val=%v vel=%v", order, pulse.val, pulse.vel)
		}
		var split impulseChannel
		split.impulseTo(25.0, omega, order)
		split.step(0.037)
		split.step(peakT - 0.037)
		if !approx64(split.val, pulse.val, 1e-10) || !approx64(split.vel, pulse.vel, 1e-8) {
			t.Fatalf("Order %d impulse violates the semigroup property: split=(%v,%v) single=(%v,%v)", order, split.val, split.vel, pulse.val, pulse.vel)
		}
	}

	// Apply an opposite fifth-order impulse at a different ω before a third-order pulse decays. Position and velocity stay continuous and settle under the new ω.
	var swap impulseChannel
	swap.impulseTo(1.0, morphOpenTugOmega, 3)
	swap.step(0.04)
	val, vel := swap.val, swap.vel
	swap.impulseTo(-1.0, morphRecoilOmega, morphRecoilOrder)
	if swap.val != val || swap.vel != vel {
		t.Fatalf("Changing ω while adding an impulse caused a state jump: (%v,%v) -> (%v,%v)", val, vel, swap.val, swap.vel)
	}
	// The new impulse starts in the top stage; the output feels it only through the fifth-order chain, so the first 4 ms nearly match the unmodified reference.
	ref := swap
	ref.up = [4]float64{0, 0, ref.up[2], ref.up[3]}
	swap.step(0.004)
	ref.step(0.004)
	if math.Abs(swap.val-ref.val) > 1e-3 {
		t.Fatalf("First 4ms after the added impulse deviated too far from the reference: %v vs %v", swap.val, ref.val)
	}
	swap.step(1.5)
	if !swap.within(morphNormPosEps, morphNormVelEps) {
		t.Fatalf("State did not fully decay 1.5s after changing ω: %+v", swap)
	}
}

func TestMorphSDFConsistencyAndContainMargin(t *testing.T) {
	r := ui.Rect{X: 20, Y: 30, W: 140, H: 32}
	pts := []ui.Point{
		{X: 90, Y: 46},   // Center.
		{X: 20, Y: 46},   // Left-edge midpoint.
		{X: 160, Y: 46},  // Right-edge midpoint.
		{X: 90, Y: 30},   // Top-edge midpoint.
		{X: 20, Y: 30},   // Outer corner, beyond the roundover.
		{X: 36, Y: 46},   // Center of the left rounded corner.
		{X: 185, Y: 100}, // Far outside.
	}
	refSDRound := func(p ui.Point, r ui.Rect, radius float32) float32 {
		hx, hy := r.W/2, r.H/2
		rd := min(radius, hx, hy)
		qx, qy := max(p.X-r.X-hx, -(p.X-r.X-hx))-(hx-rd), max(p.Y-r.Y-hy, -(p.Y-r.Y-hy))-(hy-rd)
		mx, my := max(qx, 0), max(qy, 0)
		return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rd
	}
	for _, pt := range pts {
		got := sdRoundRect(pt, r, 16)
		want := refSDRound(pt, r, 16)
		if !approx32(got, want, 1e-5) {
			t.Errorf("At point %v, sdRoundRect=%v differs from reference=%v", pt, got, want)
		}
	}

	// For k <= 0, sminDist returns the minimum and a step-valued h.
	d, h := sminDist(3, 5, 0)
	if d != 3 || h != 1 {
		t.Fatalf("sminDist(3,5,0) = (%v,%v), want (3,1)", d, h)
	}
	d, h = sminDist(5, 3, -2)
	if d != 3 || h != 0 {
		t.Fatalf("sminDist(5,3,-2) = (%v,%v), want (3,0)", d, h)
	}
	d, h = sminDist(10, 10, 28)
	if !approx32(d, 10-28*0.25, 1e-5) || !approx32(h, 0.5, 1e-5) {
		t.Fatalf("sminDist(10,10,28) = (%v,%v), want (3,0.5)", d, h)
	}

	// The initial seed for a wide 140x32 capsule must be strictly contained; the old circular seedInside approximation misclassified it.
	anchor := ui.Rect{X: 100, Y: 40, W: 140, H: 32}
	seedW := float32(morphSeedRatio*32 + (140 - 32)) // 121.12
	seedH := float32(morphSeedRatio * 32)            // 13.12
	seed := ui.Rect{
		X: 100 + (140-seedW)*0.5,
		Y: 40 + (32-seedH)*0.5,
		W: seedW,
		H: seedH,
	}
	margin := morphContainMargin(seed, seedH*0.5, anchor, 16)
	if !approx32(margin, 16-seedH*0.5, 1e-4) || margin <= 0 {
		t.Fatalf("Wide capsule has incorrect containment margin in the first frame: %v, want positive %v", margin, 16-seedH*0.5)
	}

	// A wider outer box can still be cut by the inner box's tighter corners if the outer radius is larger.
	outer := ui.Rect{X: 0, Y: 0, W: 100, H: 100}
	inner := ui.Rect{X: 2, Y: 2, W: 96, H: 96}
	cornerMargin := morphContainMargin(inner, 4, outer, 30)
	if cornerMargin >= 0 {
		t.Fatalf("Inner frame with smaller corners should protrude past the rounded outer frame (negative value), got %v", cornerMargin)
	}

	// morphUnionBounds
	u := morphUnionBounds(ui.Rect{X: 10, Y: 20, W: 40, H: 40}, ui.Rect{X: 30, Y: 50, W: 50, H: 30}, 28, 4)
	// union=(10,20,70,60), extra=28/4+4=11 -> (-1,9,92,82)
	if !approx32(u.X, -1, 1e-4) || !approx32(u.Y, 9, 1e-4) || !approx32(u.W, 92, 1e-4) || !approx32(u.H, 82, 1e-4) {
		t.Fatalf("morphUnionBounds=%v, want (-1,9,92,82)", u)
	}
}

func TestMorphContourPath(t *testing.T) {
	platter := ui.Rect{X: 40, Y: 80, W: 120, H: 160}
	drop := ui.Rect{X: 80, Y: 36, W: 40, H: 40}

	// merge <= 0.01 returns the exact two rounded-rectangle paths.
	sep := morphContourPath(platter, 20, drop, 20, 0)
	if !sep.Contains(100, 160) || !sep.Contains(100, 56) || sep.Contains(100, 78) {
		t.Fatalf("Contains is incorrect for the two disconnected shapes: center=%v drop=%v gap=%v",
			sep.Contains(100, 160), sep.Contains(100, 56), sep.Contains(100, 78))
	}

	// When one shape completely contains the other, return the outer rounded rectangle directly.
	innerDrop := ui.Rect{X: 80, Y: 140, W: 20, H: 20}
	contained := morphContourPath(platter, 20, innerDrop, 10, 28)
	if !contained.Contains(50, 95) || contained.Contains(42, 82) {
		t.Fatalf("Containment shortcut path produced unexpected corners: inside=%v cornerOut=%v",
			contained.Contains(50, 95), contained.Contains(42, 82))
	}

	// In the bridged state, marching squares must cover the neck at (100, 78), where smin is negative.
	bridged := morphContourPath(platter, 20, drop, 20, 28)
	dNeck, _ := sminDist(
		sdRoundRect(ui.Point{X: 100, Y: 78}, platter, 20),
		sdRoundRect(ui.Point{X: 100, Y: 78}, drop, 20),
		28,
	)
	if dNeck >= 0 {
		t.Fatalf("Fixture should produce smin < 0 at the neck, got %v", dNeck)
	}
	if !bridged.Contains(100, 78) {
		t.Fatalf("Bridge contour did not cover the liquid bridge neck at (100,78), smin=%v", dNeck)
	}
	// Sample the field to compare the marching-squares path with the analytical smin SDF.
	bounds := morphUnionBounds(platter, drop, 28, 4)
	for sy := bounds.Y; sy <= bounds.Y+bounds.H; sy += 5 {
		for sx := bounds.X; sx <= bounds.X+bounds.W; sx += 5 {
			pt := ui.Point{X: sx, Y: sy}
			sdf, _ := sminDist(sdRoundRect(pt, platter, 20), sdRoundRect(pt, drop, 20), 28)
			in := bridged.Contains(sx, sy)
			if sdf < -1.0 && !in {
				t.Fatalf("Point (%v,%v) sdf=%v is inside but missing from the contour", sx, sy, sdf)
			}
			if sdf > 1.0 && in {
				t.Fatalf("Point (%v,%v) sdf=%v is outside but enclosed by the contour", sx, sy, sdf)
			}
		}
	}

	// Check concurrent calls for races when reusing sync.Pool.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			p := ui.Rect{X: 40 + float32(id), Y: 80, W: 120, H: 160}
			for range 20 {
				path := morphContourPath(p, 20, drop, 20, 28)
				if !path.Contains(100, 78) {
					t.Errorf("Concurrently extracted bridge path omitted the neck")
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestMorphWideCapsuleFirstFrameNoBulge(t *testing.T) {
	t0 := time.Unix(1000, 0)
	for _, card := range []ui.Rect{
		{X: 60, Y: 40, W: 280, H: 400}, // Tall panel.
		{X: 40, Y: 40, W: 400, H: 120}, // Wide panel.
	} {
		var e popMotion
		if !e.closed() {
			t.Fatal("Zero-value popMotion should be closed()")
		}
		cfg := morphConfig{
			Open:         true,
			AnchorRect:   ui.Rect{X: 200, Y: 40, W: 140, H: 32},
			AnchorRadius: 16,
			CardRect:     card,
			CardRadius:   24,
			HasGlass:     true,
		}

		f0 := e.update(t0, cfg)
		if !f0.Visible || f0.Settled {
			t.Fatalf("Incorrect first-frame state: visible=%v settled=%v", f0.Visible, f0.Settled)
		}
		if f0.ContainMargin <= 0 {
			t.Fatalf("Wide capsule first-frame ContainMargin should be > 0, got %v", f0.ContainMargin)
		}
		if f0.Merge != 0 {
			t.Fatalf("Wide capsule first-frame Merge should be 0 (no outward bulge), got %v", f0.Merge)
		}
		if f0.Platter.W <= f0.Platter.H*3 {
			t.Fatalf("First frame did not preserve the wide capsule's low profile: platter=%v", f0.Platter)
		}

		// Throughout opening, the wide panel must not swell vertically past its target, allowing 3 percent spring overshoot.
		now := t0
		maxMerge := float32(0)
		for range 80 {
			now = now.Add(16 * time.Millisecond)
			f := e.update(now, cfg)
			if f.Merge > maxMerge {
				maxMerge = f.Merge
			}
			if card.W > card.H && f.Platter.H > card.H*1.05 {
				t.Fatalf("Wide panel bulged vertically beyond its target height while opening: platterH=%v > cardH=%v", f.Platter.H, card.H)
			}
			if f.Settled {
				break
			}
		}
		if maxMerge <= 0 {
			t.Fatalf("Shapes should fuse partway through opening (maxMerge > 0), got %v", maxMerge)
		}
		final := e.update(now, cfg)
		if !final.Settled || final.Merge != 0 {
			t.Fatalf("Unexpected state after settling open: settled=%v merge=%v", final.Settled, final.Merge)
		}
	}

	// A round top-right trigger opening a tall panel (such as the 360x440 Library filter) must maintain an smin bridge from 48 through 128 ms, including 80 and 96 ms.
	var eTall popMotion
	tallCfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 324, Y: 0, W: 36, H: 36},
		AnchorRadius: 18,
		CardRect:     ui.Rect{X: 0, Y: 0, W: 360, H: 440},
		CardRadius:   24,
		HasGlass:     true,
	}
	eTall.update(t0, tallCfg)
	for _, ms := range []int{16, 32, 48, 64, 80, 96, 112, 128} {
		f := eTall.update(t0.Add(time.Duration(ms)*time.Millisecond), tallCfg)
		if ms >= 48 && ms <= 128 {
			// Along the line joining the drop and panel centers, a positive SDF segment must not split the negative region into two islands.
			dc := ui.Point{X: f.Drop.X + f.Drop.W*0.5, Y: f.Drop.Y + f.Drop.H*0.5}
			pc := ui.Point{X: f.Platter.X + f.Platter.W*0.5, Y: f.Platter.Y + f.Platter.H*0.5}
			maxSegSDF := float32(-1e9)
			for i := 1; i < 32; i++ {
				tVal := float32(i) / 32.0
				pt := ui.Point{X: dc.X + (pc.X-dc.X)*tVal, Y: dc.Y + (pc.Y-dc.Y)*tVal}
				d, _ := sminDist(sdRoundRect(pt, f.Platter, f.PlatterR), sdRoundRect(pt, f.Drop, f.DropR), f.Merge)
				if d > maxSegSDF {
					maxSegSDF = d
				}
			}
			if maxSegSDF >= 0 {
				t.Fatalf("At %dms the liquid bridge split into islands: maximum smin along the connecting line=%v (merge=%v platter=%v drop=%v)",
					ms, maxSegSDF, f.Merge, f.Platter, f.Drop)
			}
		}
	}
}

func TestMorphClosingNoRebound(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	cfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 300, Y: 40, W: 36, H: 36},
		AnchorRadius: 18,
		CardRect:     ui.Rect{X: 100, Y: 40, W: 236, H: 320},
		CardRadius:   24,
		HasGlass:     true,
	}
	e.update(t0, cfg)
	t1 := t0.Add(time.Second)
	opened := e.update(t1, cfg)
	if !opened.Settled || opened.Phase != popOpen {
		t.Fatalf("Should have settled open after 1s: phase=%v", opened.Phase)
	}

	// After 5 s idle in stable Open, closing must not use that idle interval to skip the closing animation.
	tCloseStart := t1.Add(5 * time.Second)
	cfg.Open = false
	closeStart := e.update(tCloseStart, cfg)
	if closeStart.Phase != popClosing || closeStart.OpenP < 0.99 {
		t.Fatalf("Closing after idling in the open state should animate from fully open: phase=%v openP=%v", closeStart.Phase, closeStart.OpenP)
	}
	now := tCloseStart
	prevP := float32(2.0)
	sawTail := false
	var last morphFrame
	for range 80 {
		now = now.Add(16 * time.Millisecond)
		f := e.update(now, cfg)
		last = f
		if f.OpenP < 0 {
			t.Fatalf("openP should not fall below 0 and rebound while closing: %v", f.OpenP)
		}
		if f.OpenP < 0.3 {
			sawTail = true
			if f.OpenP > prevP+1e-5 {
				t.Fatalf("Rebound at the end of closing: prev=%v -> cur=%v", prevP, f.OpenP)
			}
		}
		prevP = f.OpenP
		if f.Phase == popClosed {
			break
		}
	}
	if !sawTail || !e.closed() || last.Phase != popClosed {
		t.Fatalf("Closing did not settle smoothly within 1.28s: phase=%v sawTail=%v", last.Phase, sawTail)
	}
}

func TestMorphInterruptionsFiveTimesContinuity(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	cfg := morphConfig{
		Open:          true,
		AnchorRect:    ui.Rect{X: 320, Y: 40, W: 36, H: 36},
		AnchorRadius:  18,
		CardRect:      ui.Rect{X: 100, Y: 40, W: 256, H: 360},
		CardRadius:    24,
		HasGlass:      true,
		AnchorHovered: true,
	}
	prev := e.update(t0, cfg)
	now := t0

	checkContinuous := func(cur morphFrame, stepLabel string) {
		t.Helper()
		if !approx32(cur.Platter.X, prev.Platter.X, 3.0) ||
			!approx32(cur.Platter.Y, prev.Platter.Y, 3.0) ||
			!approx32(cur.Platter.W, prev.Platter.W, 3.5) ||
			!approx32(cur.Platter.H, prev.Platter.H, 3.5) {
			t.Fatalf("%s Platter jumped: %v -> %v", stepLabel, prev.Platter, cur.Platter)
		}
		if !approx32(cur.PlatterR, prev.PlatterR, 2.0) {
			t.Fatalf("%s PlatterR jumped: %v -> %v", stepLabel, prev.PlatterR, cur.PlatterR)
		}
		if !approx32(cur.Drop.X, prev.Drop.X, 1.5) ||
			!approx32(cur.Drop.Y, prev.Drop.Y, 1.5) ||
			!approx32(cur.Drop.W, prev.Drop.W, 1.5) ||
			!approx32(cur.Drop.H, prev.Drop.H, 1.5) {
			t.Fatalf("%s Drop jumped: %v -> %v", stepLabel, prev.Drop, cur.Drop)
		}
		if !approx32(cur.ContentZoom, prev.ContentZoom, 0.02) {
			t.Fatalf("%s ContentZoom jumped: %v -> %v", stepLabel, prev.ContentZoom, cur.ContentZoom)
		}
		if !approx32(cur.ContentReveal, prev.ContentReveal, 0.03) {
			t.Fatalf("%s ContentReveal jumped: %v -> %v", stepLabel, prev.ContentReveal, cur.ContentReveal)
		}
		if !approx32(cur.ContentBlur, prev.ContentBlur, 0.5) {
			t.Fatalf("%s ContentBlur jumped: %v -> %v", stepLabel, prev.ContentBlur, cur.ContentBlur)
		}
		if !approx32(cur.GlyphOpacity, prev.GlyphOpacity, 0.06) ||
			!approx32(cur.GlyphBlur, prev.GlyphBlur, 0.4) {
			t.Fatalf("%s Glyph channel jumped: op %v->%v blur %v->%v",
				stepLabel, prev.GlyphOpacity, cur.GlyphOpacity, prev.GlyphBlur, cur.GlyphBlur)
		}
		if !approx32(cur.GlassAlpha, prev.GlassAlpha, 0.05) ||
			!approx32(cur.HoverAlpha, prev.HoverAlpha, 0.05) {
			t.Fatalf("%s Alpha channel jumped: glass %v->%v hover %v->%v",
				stepLabel, prev.GlassAlpha, cur.GlassAlpha, prev.HoverAlpha, cur.HoverAlpha)
		}
	}

	// Interrupt and reverse five times (open, close, open, close, open, close), checking continuity at 1 ms steps.
	flipPatternMs := []int{48, 24, 32, 24, 40}
	for round, ms := range flipPatternMs {
		for range ms {
			now = now.Add(time.Millisecond)
			cur := e.update(now, cfg)
			checkContinuous(cur, "运行步")
			prev = cur
		}
		// At an immediate reversal, position, radii, optics, and velocity must not jump. The new impulse adds to retained channel state.
		dipBefore := e.dipY
		tugBefore := e.dropTug
		openVelBefore := e.openP.vel
		cornerVelBefore := e.cornerP.vel
		cfg.Open = !cfg.Open
		flipped := e.update(now, cfg)
		if e.dipY.val != dipBefore.val || e.dipY.vel != dipBefore.vel ||
			e.dropTug.val != tugBefore.val || e.openP.vel != openVelBefore || e.cornerP.vel != cornerVelBefore {
			t.Fatalf("Interruption %d reset or jumped a continuous channel: dip %+v->%+v tug %+v->%+v openV %v->%v",
				round+1, dipBefore, e.dipY, tugBefore, e.dropTug, openVelBefore, e.openP.vel)
		}
		if flipped.Platter != prev.Platter || flipped.Drop != prev.Drop ||
			flipped.PlatterR != prev.PlatterR || flipped.ContentZoom != prev.ContentZoom ||
			flipped.ContentReveal != prev.ContentReveal || flipped.ContentBlur != prev.ContentBlur ||
			flipped.GlyphOpacity != prev.GlyphOpacity || flipped.HoverAlpha != prev.HoverAlpha {
			t.Fatalf("Reversal %d at the same timestamp caused an instantaneous geometry or optics jump: prev=%+v cur=%+v", round+1, prev, flipped)
		}
		prev = flipped
	}

	// Let the animation settle back to Closed.
	cfg.Open = false
	for range 1400 {
		now = now.Add(time.Millisecond)
		cur := e.update(now, cfg)
		if cur.Phase == popClosed {
			break
		}
		checkContinuous(cur, "收尾步")
		prev = cur
	}
	if e.phase != popClosed {
		t.Fatalf("Did not settle back into Closed after five interruptions: phase=%v", e.phase)
	}
}

func TestMorphDynamicResizeAndReposition(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	cfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 300, Y: 40, W: 36, H: 36},
		AnchorRadius: 18,
		CardRect:     ui.Rect{X: 100, Y: 40, W: 380, H: 160},
		CardRadius:   24,
		HasGlass:     true,
	}
	e.update(t0, cfg)

	// During opening, simulate content loading that makes the panel taller and moves it.
	t1 := t0.Add(64 * time.Millisecond)
	beforeResize := e.update(t1, cfg)
	cfg.CardRect = ui.Rect{X: 80, Y: 50, W: 380, H: 500}
	atResize := e.update(t1, cfg)
	if !approx32(atResize.CardRect.H, beforeResize.CardRect.H, 1e-4) ||
		!approx32(atResize.CardRect.X, beforeResize.CardRect.X, 1e-4) {
		t.Fatalf("Resizing or repositioning in motion should not jump: before=%v at=%v", beforeResize.CardRect, atResize.CardRect)
	}

	// After 16 ms, the size should approach 500 smoothly without reaching it yet.
	t2 := t1.Add(16 * time.Millisecond)
	mid := e.update(t2, cfg)
	if mid.CardRect.H <= beforeResize.CardRect.H+10 || mid.CardRect.H >= 490 {
		t.Fatalf("Unexpected tracking rate in motion: cardH=%v, want between 160 and 500", mid.CardRect.H)
	}

	// Advance until settled.
	tOpen := t2.Add(time.Second)
	settled := e.update(tOpen, cfg)
	if !settled.Settled || !approx32(settled.CardRect.H, 500, 1e-3) {
		t.Fatalf("Settling should lock onto the target size: settled=%v card=%v", settled.Settled, settled.CardRect)
	}

	// In stable Open, size changes and global scroll translations are tracked immediately at 1:1.
	cfg.CardRect.H = 420
	cfg.AnchorRect.Y += 40
	cfg.CardRect.Y += 40
	locked := e.update(tOpen.Add(16*time.Millisecond), cfg)
	if locked.CardRect != cfg.CardRect || locked.Platter != cfg.CardRect {
		t.Fatalf("Geometry did not match 1:1 when settled Open: got=%v want=%v", locked.CardRect, cfg.CardRect)
	}
}

func TestMorphExternalTriggerPinchAndRebound(t *testing.T) {
	t0 := time.Unix(1000, 0)
	anchor := ui.Rect{X: 100, Y: 20, W: 36, H: 36}
	card := ui.Rect{X: 100, Y: 68, W: 220, H: 300}

	// A bare external trigger (such as the reader toolbar, HasGlass=false) detaches the bridge and draws the drop into the panel without leaving a full-size glass ghost.
	var bare popMotion
	bareCfg := morphConfig{
		Open:            true,
		AnchorRect:      anchor,
		AnchorRadius:    18,
		CardRect:        card,
		CardRadius:      20,
		HasGlass:        false,
		ExternalTrigger: true,
	}

	f0 := bare.update(t0, bareCfg)
	if f0.Merge != 0 || f0.Drop != anchor {
		t.Fatalf("First frame for a bare external trigger should have Merge=0 and anchor the droplet at the button: merge=%v drop=%v", f0.Merge, f0.Drop)
	}

	now := t0
	var maxTugDist float32
	var bridgedBeforePinch, shrinkingToNear, pinched bool
	for range 80 {
		now = now.Add(16 * time.Millisecond)
		f := bare.update(now, bareCfg)
		if f.Drop.W > 0 {
			dy := (f.Drop.Y + f.Drop.H*0.5) - (anchor.Y + anchor.H*0.5)
			if dy > maxTugDist {
				maxTugDist = dy
			}
			if f.OpenP > 0.36 && f.OpenP < 0.68 && f.Drop.W < anchor.W*0.95 {
				shrinkingToNear = true
			}
		}
		if f.OpenP > 0.12 && f.OpenP < 0.36 && f.Merge > 1.0 {
			bridgedBeforePinch = true
		}
		if f.OpenP >= 0.70 {
			if f.Merge > 0.01 || f.Drop.W > 0 || f.Drop.H > 0 {
				t.Fatalf("Bare external trigger at openP=%v >= 0.70 should be fully absorbed by the panel without a trace: merge=%v drop=%v", f.OpenP, f.Merge, f.Drop)
			}
			pinched = true
		}
		if f.Settled {
			break
		}
	}
	if maxTugDist <= 1.0 {
		t.Fatalf("externalTrigger droplet did not stretch toward the panel as opening began: maxTugDist=%v", maxTugDist)
	}
	if !bridgedBeforePinch || !shrinkingToNear || !pinched {
		t.Fatalf("Unexpected bridge, shrinkage, or pinch-off for a bare externalTrigger: bridged=%v shrinking=%v pinched=%v",
			bridgedBeforePinch, shrinkingToNear, pinched)
	}

	settledBare := bare.update(now, bareCfg)
	if settledBare.Drop != (ui.Rect{}) || settledBare.Merge != 0 {
		t.Fatalf("No glass droplet should remain after a bare external trigger settles: drop=%v merge=%v", settledBare.Drop, settledBare.Merge)
	}
	if settledBare.GlyphOpacity != 1 {
		t.Fatalf("External trigger icon should stay visible, got GlyphOpacity=%v", settledBare.GlyphOpacity)
	}

	// Closing should restore the bridge and then settle into Closed.
	bareCfg.Open = false
	rebridged := false
	for range 80 {
		now = now.Add(16 * time.Millisecond)
		f := bare.update(now, bareCfg)
		if f.OpenP > 0.1 && f.OpenP < 0.45 && f.Merge > 0.5 {
			rebridged = true
		}
		if f.Phase == popClosed {
			break
		}
	}
	if !rebridged || !bare.closed() {
		t.Fatalf("externalTrigger did not close smoothly: rebridged=%v phase=%v", rebridged, bare.phase)
	}

	// An external glass trigger (HasGlass=true) detaches in [0.38, 0.68] and rebounds to the button's 1.0 scale.
	var glassPop popMotion
	glassCfg := bareCfg
	glassCfg.Open = true
	glassCfg.HasGlass = true
	tG := t0
	glassPop.update(tG, glassCfg)
	for range 80 {
		tG = tG.Add(16 * time.Millisecond)
		f := glassPop.update(tG, glassCfg)
		if f.OpenP >= 0.68 && f.Merge > 0.01 {
			t.Fatalf("Glass external trigger should have pinched off at openP=%v >= 0.68: merge=%v", f.OpenP, f.Merge)
		}
		if f.Settled {
			break
		}
	}
	settledGlass := glassPop.update(tG, glassCfg)
	if !approx32(settledGlass.Drop.W, anchor.W, 1e-2) || !approx32(settledGlass.Drop.H, anchor.H, 1e-2) ||
		!approx32(settledGlass.Drop.X, anchor.X, 1e-2) || !approx32(settledGlass.Drop.Y, anchor.Y, 1e-2) {
		t.Fatalf("Droplet did not rebound to 1.0 times the original button size after the glass external trigger settled: %v vs %v", settledGlass.Drop, anchor)
	}
}

func TestMorphReduceMotion(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	card := ui.Rect{X: 100, Y: 40, W: 300, H: 260}
	cfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 364, Y: 40, W: 36, H: 36},
		AnchorRadius: 18,
		CardRect:     card,
		CardRadius:   24,
		HasGlass:     true,
		ReduceMotion: true,
	}

	f0 := e.update(t0, cfg)
	if !f0.ReduceMotion || f0.Platter != card || f0.ContentZoom != 1 || f0.ContentBlur != 0 || f0.Merge != 0 || f0.GlassAlpha != 0 {
		t.Fatalf("ReduceMotion first frame should have no morph or blur: %+v", f0)
	}

	fMid := e.update(t0.Add(75*time.Millisecond), cfg)
	if !approx32(fMid.GlassAlpha, 0.5, 0.02) || !approx32(fMid.ContentReveal, 0.5, 0.02) ||
		!approx32(fMid.GlyphOpacity, 0.5, 0.02) || fMid.Platter != card || fMid.ContentBlur != 0 {
		t.Fatalf("ReduceMotion mid-frame fade ratio or zero-morph constraint is incorrect: %+v", fMid)
	}

	fEnd := e.update(t0.Add(150*time.Millisecond), cfg)
	if !fEnd.Settled || fEnd.GlassAlpha != 1 || fEnd.ContentReveal != 1 {
		t.Fatalf("ReduceMotion should settle open after 150ms: %+v", fEnd)
	}

	cfg.Open = false
	e.update(t0.Add(150*time.Millisecond), cfg)
	fCloseMid := e.update(t0.Add(225*time.Millisecond), cfg)
	if !approx32(fCloseMid.GlassAlpha, 0.5, 0.02) || fCloseMid.Platter != card {
		t.Fatalf("ReduceMotion midpoint during closing should only crossfade: %+v", fCloseMid)
	}
	fCloseEnd := e.update(t0.Add(300*time.Millisecond), cfg)
	if fCloseEnd.Phase != popClosed || fCloseEnd.Visible {
		t.Fatalf("ReduceMotion should return to Closed 150ms after closing starts: %+v", fCloseEnd)
	}
}

func TestMorphSameFrameIdempotentAndLayoutDefer(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	cfg := morphConfig{
		Open:          true,
		AnchorRect:    ui.Rect{X: 300, Y: 40, W: 36, H: 36},
		AnchorRadius:  18,
		CardRect:      ui.Rect{}, // The first frame has no layout.
		CardRadius:    24,
		HasGlass:      true,
		AnchorHovered: true,
	}

	pre := e.update(t0, cfg)
	if pre.Visible {
		t.Fatalf("No visible frame should be drawn before the panel has layout dimensions")
	}

	// When dimensions first arrive after 100 ms, initialize all channels and begin at zero progress even if occlusion has cleared AnchorHovered.
	tLayout := t0.Add(100 * time.Millisecond)
	cfg.CardRect = ui.Rect{X: 100, Y: 40, W: 236, H: 300}
	cfg.AnchorHovered = false
	first := e.update(tLayout, cfg)
	if first.OpenP != 0 || first.Merge != 0 {
		t.Fatalf("Animation should start at openP=0 on the frame when layout is ready: openP=%v merge=%v", first.OpenP, first.Merge)
	}
	if first.GlyphOpacity != 1 || first.GlassAlpha != 1 || first.HoverAlpha != 1 || first.ContentBlur != 4 {
		t.Fatalf("Channel values were not initialized correctly on the next frame after deferred layout: glyph=%v glass=%v hover=%v blur=%v",
			first.GlyphOpacity, first.GlassAlpha, first.HoverAlpha, first.ContentBlur)
	}

	tNext := tLayout.Add(48 * time.Millisecond)
	a := e.update(tNext, cfg)
	b := e.update(tNext, cfg)
	c := e.update(tNext, cfg)
	if a != b || a != c {
		t.Fatalf("Same-frame idempotency failure: repeated calls returned different results, a=%+v b=%+v", a, b)
	}

	// Enter the stable state by the 1.2 s safety limit even if the target keeps moving slightly.
	var eCap popMotion
	base := time.Unix(2000, 0)
	capCfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 300, Y: 40, W: 36, H: 36},
		AnchorRadius: 18,
		CardRect:     ui.Rect{X: 100, Y: 40, W: 240, H: 300},
		CardRadius:   24,
		HasGlass:     true,
	}
	eCap.update(base, capCfg)
	now := base
	for i := 1; i <= 75; i++ {
		now = now.Add(16 * time.Millisecond)
		capCfg.CardRect.H = 300 + float32(i%2)*20
		_ = eCap.update(now, capCfg)
	}
	if eCap.phase != popOpen {
		t.Fatalf("Did not force settling into Open after the 1.2s safety limit: phase=%v", eCap.phase)
	}
}

func BenchmarkMorphEngineEval(b *testing.B) {
	var e popMotion
	t0 := time.Unix(1000, 0)
	cfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 200, Y: 40, W: 140, H: 32},
		AnchorRadius: 16,
		CardRect:     ui.Rect{X: 60, Y: 40, W: 280, H: 400},
		CardRadius:   24,
		HasGlass:     true,
	}
	e.update(t0, cfg)
	e.update(t0.Add(80*time.Millisecond), cfg)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = e.evalFrame(cfg)
	}
}

func BenchmarkMorphEngineUpdate(b *testing.B) {
	var e popMotion
	now := time.Unix(1000, 0)
	cfg := morphConfig{
		Open:         true,
		AnchorRect:   ui.Rect{X: 200, Y: 40, W: 140, H: 32},
		AnchorRadius: 16,
		CardRect:     ui.Rect{X: 60, Y: 40, W: 280, H: 400},
		CardRadius:   24,
		HasGlass:     true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%40 == 0 {
			cfg.Open = !cfg.Open
		}
		now = now.Add(16 * time.Millisecond)
		_ = e.update(now, cfg)
	}
}

func BenchmarkMorphContourPath(b *testing.B) {
	platter := ui.Rect{X: 40, Y: 80, W: 160, H: 220}
	drop := ui.Rect{X: 100, Y: 44, W: 140, H: 32}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = morphContourPath(platter, 24, drop, 16, 28)
	}
}

// For an external trigger reversed mid-open, a new ω must not amplify residual pulses (previously 1.17). Adding stretch while it is still rising permits slight overshoot.
func TestMorphExternalInterruptTugBounded(t *testing.T) {
	cfg := morphConfig{
		AnchorRect: ui.Rect{X: 284, Y: -48, W: 36, H: 36}, AnchorRadius: 18,
		CardRect: ui.Rect{X: 0, Y: 0, W: 320, H: 420}, CardRadius: 24, ExternalTrigger: true,
	}
	for _, at := range []int{16, 32, 48, 64, 96, 160} {
		t0 := time.Unix(1000, 0)
		var e popMotion
		cfg.Open = true
		e.update(t0, cfg)
		for ms := 16; ms <= at; ms += 16 {
			e.update(t0.Add(time.Duration(ms)*time.Millisecond), cfg)
		}
		cfg.Open = false
		for ms := at + 8; ms <= at+800; ms += 8 {
			e.update(t0.Add(time.Duration(ms)*time.Millisecond), cfg)
			if sum := e.dropTug.val + e.dropCatch.val + e.dropRecoil.val; math.Abs(sum) > 1.1 {
				t.Fatalf("Closing at %dms left the droplet pulse above full amplitude after %dms: %.3f", at, ms, sum)
			}
			if e.closed() {
				break
			}
		}
		if !e.closed() {
			t.Fatalf("Closing at %dms still had not finished 0.8s later", at)
		}
	}
}

// morphOutlineBounds samples the panel/drop smin union at 0.5 px spacing and bounds its d<=0 region, corresponding to the visible outline.
func morphOutlineBounds(f morphFrame) ui.Rect {
	u := morphUnionBounds(f.Platter, f.Drop, f.Merge, 2)
	minX, minY, maxX, maxY := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))
	for y := u.Y; y <= u.Y+u.H; y += 0.5 {
		for x := u.X; x <= u.X+u.W; x += 0.5 {
			p := ui.Point{X: x, Y: y}
			d := sdRoundRect(p, f.Platter, f.PlatterR)
			if f.Drop.W > 0 && f.Drop.H > 0 {
				d, _ = sminDist(d, sdRoundRect(p, f.Drop, f.DropR), f.Merge)
			}
			if d <= 0 {
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}
	return ui.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// As the panel sinks into the drop late in closing, the outline must shrink by successively smaller amounts per frame.
// Turning off a fixed 16 px blend radius made the bulge disappear in a few frames and the outline suddenly contract to button size.
func TestMorphCloseOutlineShrinksSmoothly(t *testing.T) {
	for _, c := range morphCompareCases()[:2] {
		var e popMotion
		cfg := c.cfg
		cfg.Open = true
		t0 := time.Unix(1000, 0)
		e.update(t0, cfg)
		e.update(t0.Add(2*time.Second), cfg)
		cfg.Open = false
		tc := t0.Add(3 * time.Second)
		e.update(tc, cfg)
		prevH, prevStep := float32(-1), float32(math.Inf(1))
		for ms := 16; ms <= 600 && e.phase != popClosed; ms += 16 {
			f := e.update(tc.Add(time.Duration(ms)*time.Millisecond), cfg)
			if e.phase == popClosed || e.openP.val > 0.25 {
				continue
			}
			h := morphOutlineBounds(f).H
			if prevH >= 0 {
				step := prevH - h
				if step > prevStep+1.5 {
					t.Errorf("%s at %dms: outline shrinkage accelerated abruptly, previous step %.1f, current step %.1f (height %.1f to %.1f)", c.name, ms, prevStep, step, prevH, h)
				}
				prevStep = step
			}
			prevH = h
		}
	}
}

func TestMorphExternalBareCloseNoRecoil(t *testing.T) {
	cases := []struct {
		name   string
		anchor ui.Rect
		card   ui.Rect
	}{
		{"vertical", ui.Rect{X: 100, Y: 20, W: 36, H: 36}, ui.Rect{X: 100, Y: 68, W: 220, H: 300}},
		{"diagonal", ui.Rect{X: 284, Y: -48, W: 36, H: 36}, ui.Rect{X: 0, Y: 0, W: 320, H: 420}},
	}
	for _, tc := range cases {
		t0 := time.Unix(1000, 0)
		var e popMotion
		cfg := morphConfig{
			Open:            true,
			AnchorRect:      tc.anchor,
			AnchorRadius:    18,
			CardRect:        tc.card,
			CardRadius:      24,
			HasGlass:        false,
			ExternalTrigger: true,
		}
		e.update(t0, cfg)
		e.update(t0.Add(2*time.Second), cfg)

		acx := tc.anchor.X + tc.anchor.W*0.5
		acy := tc.anchor.Y + tc.anchor.H*0.5
		ccx := tc.card.X + tc.card.W*0.5
		ccy := tc.card.Y + tc.card.H*0.5
		dist := float32(math.Hypot(float64(ccx-acx), float64(ccy-acy)))
		dirX, dirY := (ccx-acx)/dist, (ccy-acy)/dist

		cfg.Open = false
		tClose := t0.Add(3 * time.Second)
		e.update(tClose, cfg)
		for ms := 8; ms <= 800; ms += 8 {
			f := e.update(tClose.Add(time.Duration(ms)*time.Millisecond), cfg)
			if f.Drop.W > 0 && f.Drop.H > 0 {
				dcx := f.Drop.X + f.Drop.W*0.5
				dcy := f.Drop.Y + f.Drop.H*0.5
				proj := (dcx-acx)*dirX + (dcy-acy)*dirY
				if proj < -0.5 {
					t.Fatalf("%s at %dms: droplet shot past the bare external trigger button while closing: proj=%.2f drop=%v anchor=%v", tc.name, ms, proj, f.Drop, tc.anchor)
				}
			}
			if e.closed() {
				break
			}
		}
		if !e.closed() {
			t.Fatalf("%s: bare external trigger was still closing after 800ms", tc.name)
		}
	}
}

func TestMorphSlideOpenCloseAndInterrupt(t *testing.T) {
	t0 := time.Unix(1000, 0)
	anchor := ui.Rect{X: 284, Y: -48, W: 36, H: 36}
	card := ui.Rect{X: 0, Y: 0, W: 320, H: 420}
	cfg := morphConfig{
		Open:            true,
		AnchorRect:      anchor,
		AnchorRadius:    18,
		CardRect:        card,
		CardRadius:      24,
		ExternalTrigger: true,
		Slide:           true,
	}

	var e popMotion
	f0 := e.update(t0, cfg)
	if f0.Drop != (ui.Rect{}) || f0.Merge != 0 || f0.ContentZoom != float32(morphSlideScaleFrom) || f0.ContentDY >= 0 {
		t.Fatalf("Unexpected first slide-in frame: %#v", f0)
	}

	prevZoom := f0.ContentZoom
	settledAt := 0
	for ms := 16; ms <= 400; ms += 16 {
		f := e.update(t0.Add(time.Duration(ms)*time.Millisecond), cfg)
		if f.Drop != (ui.Rect{}) || f.Merge != 0 {
			t.Fatalf("Slide-in at %dms should not produce a droplet or bridge: drop=%v merge=%v", ms, f.Drop, f.Merge)
		}
		if f.ContentZoom < prevZoom-1e-4 || f.ContentZoom > 1.0001 {
			t.Fatalf("Slide-in scale reversed or overshot at %dms: prev=%v cur=%v", ms, prevZoom, f.ContentZoom)
		}
		prevZoom = f.ContentZoom
		if f.Settled {
			settledAt = ms
			break
		}
	}
	if settledAt == 0 || settledAt > 400 {
		t.Fatalf("Unexpected slide-in settling time: settledAt=%dms", settledAt)
	}

	// Start closing.
	cfg.Open = false
	tc := t0.Add(time.Second)
	e.update(tc, cfg)
	closedAt := 0
	for ms := 16; ms <= 400; ms += 16 {
		f := e.update(tc.Add(time.Duration(ms)*time.Millisecond), cfg)
		if f.Phase == popClosed {
			closedAt = ms
			break
		}
	}
	if closedAt == 0 || closedAt > 360 {
		t.Fatalf("Unexpected slide-out closing time: closedAt=%dms", closedAt)
	}

	// Interrupt closing and reopen from the current scale without a jump.
	cfg.Open = true
	e.reset()
	e.update(t0, cfg)
	e.update(t0.Add(time.Second), cfg)
	cfg.Open = false
	e.update(tc, cfg)
	midClose := e.update(tc.Add(48*time.Millisecond), cfg)
	cfg.Open = true
	reopen := e.update(tc.Add(48*time.Millisecond), cfg)
	if !approx32(reopen.ContentZoom, midClose.ContentZoom, 1e-3) || !approx32(reopen.ContentReveal, midClose.ContentReveal, 1e-3) {
		t.Fatalf("Reopening during an interruption produced a jump: close=%+v reopen=%+v", midClose, reopen)
	}
	end := e.update(tc.Add(time.Second), cfg)
	if !end.Settled || end.Phase != popOpen {
		t.Fatalf("Did not settle after reopening during an interruption: phase=%v", end.Phase)
	}

	// ReduceMotion uses only fades, with no scale or position change.
	var rm popMotion
	cfg.ReduceMotion = true
	rm.update(t0, cfg)
	rmMid := rm.update(t0.Add(64*time.Millisecond), cfg)
	if rmMid.ContentZoom != 1 || rmMid.ContentDY != 0 || rmMid.ContentReveal <= 0.1 || rmMid.ContentReveal >= 0.9 {
		t.Fatalf("Unexpected ReduceMotion slide-in state: %#v", rmMid)
	}
}

func TestMorphExternalHoverHandoff(t *testing.T) {
	cfg := morphConfig{
		Open: true, HasGlass: true, AnchorHovered: true, ExternalTrigger: true, KeepExternalHover: true,
		AnchorRect: ui.Rect{W: 36, H: 36}, AnchorRadius: 18,
		CardRect: ui.Rect{Y: 36, W: 220, H: 202}, CardRadius: 20,
	}
	var motion popMotion
	now := time.Unix(1000, 0)
	for i := range 90 {
		f := motion.update(now, cfg)
		if f.HoverAlpha < 0.99 {
			t.Fatalf("Unexpected hover intensity on external button at frame %d: %v", i, f.HoverAlpha)
		}
		now = now.Add(time.Second / 60)
		if f.Settled {
			cfg.Open = false
			if motion.update(now, cfg).HoverAlpha < 0.99 {
				t.Fatal("First closing frame lost the hover state")
			}
			return
		}
	}
	t.Fatal("Panel did not settle while the external button stayed hovered")
}
