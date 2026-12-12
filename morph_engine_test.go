package main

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
		// 半群律：分两步推进应与单步推进完全一致
		v1, vel1 := stepSpring(0.15, -1.8, 1.0, 0.037, tc.stiff, tc.damp)
		v2, vel2 := stepSpring(v1, vel1, 1.0, 0.083, tc.stiff, tc.damp)
		vs, vels := stepSpring(0.15, -1.8, 1.0, 0.120, tc.stiff, tc.damp)
		if !approx64(v2, vs, 1e-12) || !approx64(vel2, vels, 1e-11) {
			t.Fatalf("%s 半群律误差过大：分步 (%v,%v) vs 单步 (%v,%v)", tc.name, v2, vel2, vs, vels)
		}

		// dt=0 无跳变
		v0, vel0 := stepSpring(0.42, 3.5, 1.0, 0, tc.stiff, tc.damp)
		if v0 != 0.42 || vel0 != 3.5 {
			t.Fatalf("%s dt=0 应保持状态不变：(%v,%v)", tc.name, v0, vel0)
		}

		// 大跨度 dt=1s 一步收敛（过阻尼慢特征根 -8.92 在 1s 时残差约 2.2e-4，低于状态机阈值 1e-3）
		vBig, velBig := stepSpring(0, 0, 1.0, 1.0, tc.stiff, tc.damp)
		if !approx64(vBig, 1.0, morphNormPosEps) || math.Abs(velBig) > morphNormVelEps {
			t.Fatalf("%s dt=1s 未收敛：val=%v vel=%v", tc.name, vBig, velBig)
		}

		// 极大 dt=100s 不溢出且精确收敛
		vHuge, velHuge := stepSpring(0.3, 12.0, 1.0, 100.0, tc.stiff, tc.damp)
		if vHuge != 1.0 || velHuge != 0 {
			t.Fatalf("%s dt=100s 异常：val=%v vel=%v", tc.name, vHuge, velHuge)
		}
	}

	// 脉冲通道：三阶、五阶包络都初速为 0、在 order/ω 精确达峰（与闭式包络逐点一致）且满足半群律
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
				t.Fatalf("%d 阶包络在 %.1f 倍峰值时刻处 %v，应为 %v", order, frac, at.val, want)
			}
		}
		pulse.step(peakT)
		if !approx64(pulse.val, 25.0, 1e-9) || !approx64(pulse.vel, 0, 1e-7) {
			t.Fatalf("%d 阶脉冲达峰误差：val=%v vel=%v", order, pulse.val, pulse.vel)
		}
		var split impulseChannel
		split.impulseTo(25.0, omega, order)
		split.step(0.037)
		split.step(peakT - 0.037)
		if !approx64(split.val, pulse.val, 1e-10) || !approx64(split.vel, pulse.vel, 1e-8) {
			t.Fatalf("%d 阶脉冲半群律不一致：split=(%v,%v) single=(%v,%v)", order, split.val, split.vel, pulse.val, pulse.vel)
		}
	}

	// 三阶脉冲未散时以另一个 ω 补一记反向五阶冲量：位置与速度不跳，之后按新 ω 衰减干净
	var swap impulseChannel
	swap.impulseTo(1.0, morphOpenTugOmega, 3)
	swap.step(0.04)
	val, vel := swap.val, swap.vel
	swap.impulseTo(-1.0, morphRecoilOmega, morphRecoilOrder)
	if swap.val != val || swap.vel != vel {
		t.Fatalf("换 ω 加冲量时状态跳变：(%v,%v) -> (%v,%v)", val, vel, swap.val, swap.vel)
	}
	// 新冲量打在最上一级，输出级要过五阶才感到它：头 4ms 与不补冲量的参照几乎重合
	ref := swap
	ref.up = [4]float64{0, 0, ref.up[2], ref.up[3]}
	swap.step(0.004)
	ref.step(0.004)
	if math.Abs(swap.val-ref.val) > 1e-3 {
		t.Fatalf("补冲量后首个 4ms 偏离参照过多：%v vs %v", swap.val, ref.val)
	}
	swap.step(1.5)
	if !swap.within(morphNormPosEps, morphNormVelEps) {
		t.Fatalf("换 ω 后 1.5s 仍未衰减干净：%+v", swap)
	}
}

func TestMorphSDFConsistencyAndContainMargin(t *testing.T) {
	r := ui.Rect{X: 20, Y: 30, W: 140, H: 32}
	pts := []ui.Point{
		{X: 90, Y: 46},   // 中心
		{X: 20, Y: 46},   // 左边界中点
		{X: 160, Y: 46},  // 右边界中点
		{X: 90, Y: 30},   // 上边界中点
		{X: 20, Y: 30},   // 外角（圆角外）
		{X: 36, Y: 46},   // 左圆角圆心
		{X: 185, Y: 100}, // 远外部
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
			t.Errorf("点 %v sdRoundRect=%v 与参考值=%v 不一致", pt, got, want)
		}
	}

	// sminDist k<=0 返回 min 与阶跃 h
	d, h := sminDist(3, 5, 0)
	if d != 3 || h != 1 {
		t.Fatalf("sminDist(3,5,0) = (%v,%v)，期望 (3,1)", d, h)
	}
	d, h = sminDist(5, 3, -2)
	if d != 3 || h != 0 {
		t.Fatalf("sminDist(5,3,-2) = (%v,%v)，期望 (3,0)", d, h)
	}
	d, h = sminDist(10, 10, 28)
	if !approx32(d, 10-28*0.25, 1e-5) || !approx32(h, 0.5, 1e-5) {
		t.Fatalf("sminDist(10,10,28) = (%v,%v)，期望 (3,0.5)", d, h)
	}

	// 宽胶囊 140x32 首帧种子必须精确判为严格包含（解决旧 seedInside 圆形近似误报）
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
		t.Fatalf("宽胶囊首帧包含边距错误：%v（应为正 %v）", margin, 16-seedH*0.5)
	}

	// 圆角矩形角落凸出检测：外框虽更宽大但圆角更大，内框小圆角尖角实际会凸出
	outer := ui.Rect{X: 0, Y: 0, W: 100, H: 100}
	inner := ui.Rect{X: 2, Y: 2, W: 96, H: 96}
	cornerMargin := morphContainMargin(inner, 4, outer, 30)
	if cornerMargin >= 0 {
		t.Fatalf("小圆角内框应凸出大圆角外框（应为负值），实际 %v", cornerMargin)
	}

	// morphUnionBounds
	u := morphUnionBounds(ui.Rect{X: 10, Y: 20, W: 40, H: 40}, ui.Rect{X: 30, Y: 50, W: 50, H: 30}, 28, 4)
	// union=(10,20,70,60), extra=28/4+4=11 -> (-1,9,92,82)
	if !approx32(u.X, -1, 1e-4) || !approx32(u.Y, 9, 1e-4) || !approx32(u.W, 92, 1e-4) || !approx32(u.H, 82, 1e-4) {
		t.Fatalf("morphUnionBounds=%v，期望 (-1,9,92,82)", u)
	}
}

func TestMorphContourPath(t *testing.T) {
	platter := ui.Rect{X: 40, Y: 80, W: 120, H: 160}
	drop := ui.Rect{X: 80, Y: 36, W: 40, H: 40}

	// merge <= 0.01 返回精确双矩形路径
	sep := morphContourPath(platter, 20, drop, 20, 0)
	if !sep.Contains(100, 160) || !sep.Contains(100, 56) || sep.Contains(100, 78) {
		t.Fatalf("独立双块路径 Contains 不正确：center=%v drop=%v gap=%v",
			sep.Contains(100, 160), sep.Contains(100, 56), sep.Contains(100, 78))
	}

	// 一方完全包含另一方时直接返回外包圆角矩形路径
	innerDrop := ui.Rect{X: 80, Y: 140, W: 20, H: 20}
	contained := morphContourPath(platter, 20, innerDrop, 10, 28)
	if !contained.Contains(50, 95) || contained.Contains(42, 82) {
		t.Fatalf("内含短路路径圆角表现异常：inside=%v cornerOut=%v",
			contained.Contains(50, 95), contained.Contains(42, 82))
	}

	// 桥接态 Marching Squares：液桥颈部 (100, 78) 处 smin < 0 且路径必须覆盖
	bridged := morphContourPath(platter, 20, drop, 20, 28)
	dNeck, _ := sminDist(
		sdRoundRect(ui.Point{X: 100, Y: 78}, platter, 20),
		sdRoundRect(ui.Point{X: 100, Y: 78}, drop, 20),
		28,
	)
	if dNeck >= 0 {
		t.Fatalf("测试夹具设定预期颈部 smin < 0，实际 %v", dNeck)
	}
	if !bridged.Contains(100, 78) {
		t.Fatalf("桥接轮廓未覆盖液桥颈部 (100,78)，smin=%v", dNeck)
	}
	// 全场采样核对 Marching Squares 路径与解析 smin SDF 一致性
	bounds := morphUnionBounds(platter, drop, 28, 4)
	for sy := bounds.Y; sy <= bounds.Y+bounds.H; sy += 5 {
		for sx := bounds.X; sx <= bounds.X+bounds.W; sx += 5 {
			pt := ui.Point{X: sx, Y: sy}
			sdf, _ := sminDist(sdRoundRect(pt, platter, 20), sdRoundRect(pt, drop, 20), 28)
			in := bridged.Contains(sx, sy)
			if sdf < -1.0 && !in {
				t.Fatalf("点 (%v,%v) sdf=%v 位于内部却不在轮廓内", sx, sy, sdf)
			}
			if sdf > 1.0 && in {
				t.Fatalf("点 (%v,%v) sdf=%v 位于外部却被轮廓包含", sx, sy, sdf)
			}
		}
	}

	// 并发安全验证（sync.Pool 无竞争）
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			p := ui.Rect{X: 40 + float32(id), Y: 80, W: 120, H: 160}
			for range 20 {
				path := morphContourPath(p, 20, drop, 20, 28)
				if !path.Contains(100, 78) {
					t.Errorf("并发提取桥接路径缺失颈部")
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
		{X: 60, Y: 40, W: 280, H: 400}, // 竖长面板
		{X: 40, Y: 40, W: 400, H: 120}, // 横宽面板
	} {
		var e popMotion
		if !e.closed() {
			t.Fatal("零值 popMotion 应处于 closed()")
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
			t.Fatalf("首帧状态错误：visible=%v settled=%v", f0.Visible, f0.Settled)
		}
		if f0.ContainMargin <= 0 {
			t.Fatalf("宽胶囊首帧 ContainMargin 应 > 0，实际 %v", f0.ContainMargin)
		}
		if f0.Merge != 0 {
			t.Fatalf("宽胶囊首帧 Merge 应为 0（无外鼓），实际 %v", f0.Merge)
		}
		if f0.Platter.W <= f0.Platter.H*3 {
			t.Fatalf("宽胶囊首帧未保持胶囊扁宽形态：platter=%v", f0.Platter)
		}

		// 推进整段展开，检查宽面板不会在中间帧竖向暴涨超过目标高度（含 3% 弹簧超调容差）
		now := t0
		maxMerge := float32(0)
		for range 80 {
			now = now.Add(16 * time.Millisecond)
			f := e.update(now, cfg)
			if f.Merge > maxMerge {
				maxMerge = f.Merge
			}
			if card.W > card.H && f.Platter.H > card.H*1.05 {
				t.Fatalf("横宽面板展开中竖向鼓包超出目标高度：platterH=%v > cardH=%v", f.Platter.H, card.H)
			}
			if f.Settled {
				break
			}
		}
		if maxMerge <= 0 {
			t.Fatalf("展开中途应形成融合粘连（maxMerge > 0），实际 %v", maxMerge)
		}
		final := e.update(now, cfg)
		if !final.Settled || final.Merge != 0 {
			t.Fatalf("展开收敛后状态异常：settled=%v merge=%v", final.Settled, final.Merge)
		}
	}

	// 右上角圆按钮触发高面板（如书库「筛选」360x440）：验证 48ms..128ms（含 80ms/96ms）全程保持连续 smin 液桥不断裂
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
			// 在水滴中心与面板中心连线上采样，不能出现两条负区间被正值（smin > 0）截断为两块孤岛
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
				t.Fatalf("%dms 液桥在中途断裂成孤岛：连线最大 smin=%v (merge=%v platter=%v drop=%v)",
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
		t.Fatalf("1s 后应已展开停稳：phase=%v", opened.Phase)
	}

	// 在 Open 稳态闲置 5s 后触发关闭，不得因空闲 dt 跳过整段收起动画
	tCloseStart := t1.Add(5 * time.Second)
	cfg.Open = false
	closeStart := e.update(tCloseStart, cfg)
	if closeStart.Phase != popClosing || closeStart.OpenP < 0.99 {
		t.Fatalf("稳态闲置后触发关闭应从满开状态起播：phase=%v openP=%v", closeStart.Phase, closeStart.OpenP)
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
			t.Fatalf("关闭过程中 openP 不应跌破 0 回弹：%v", f.OpenP)
		}
		if f.OpenP < 0.3 {
			sawTail = true
			if f.OpenP > prevP+1e-5 {
				t.Fatalf("关闭末尾出现回弹：prev=%v -> cur=%v", prevP, f.OpenP)
			}
		}
		prevP = f.OpenP
		if f.Phase == popClosed {
			break
		}
	}
	if !sawTail || !e.closed() || last.Phase != popClosed {
		t.Fatalf("关闭未在 1.28s 内平稳收敛：phase=%v sawTail=%v", last.Phase, sawTail)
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
			t.Fatalf("%s Platter 发生跳变：%v -> %v", stepLabel, prev.Platter, cur.Platter)
		}
		if !approx32(cur.PlatterR, prev.PlatterR, 2.0) {
			t.Fatalf("%s PlatterR 发生跳变：%v -> %v", stepLabel, prev.PlatterR, cur.PlatterR)
		}
		if !approx32(cur.Drop.X, prev.Drop.X, 1.5) ||
			!approx32(cur.Drop.Y, prev.Drop.Y, 1.5) ||
			!approx32(cur.Drop.W, prev.Drop.W, 1.5) ||
			!approx32(cur.Drop.H, prev.Drop.H, 1.5) {
			t.Fatalf("%s Drop 发生跳变：%v -> %v", stepLabel, prev.Drop, cur.Drop)
		}
		if !approx32(cur.ContentZoom, prev.ContentZoom, 0.02) {
			t.Fatalf("%s ContentZoom 发生跳变：%v -> %v", stepLabel, prev.ContentZoom, cur.ContentZoom)
		}
		if !approx32(cur.ContentReveal, prev.ContentReveal, 0.03) {
			t.Fatalf("%s ContentReveal 发生跳变：%v -> %v", stepLabel, prev.ContentReveal, cur.ContentReveal)
		}
		if !approx32(cur.ContentBlur, prev.ContentBlur, 0.5) {
			t.Fatalf("%s ContentBlur 发生跳变：%v -> %v", stepLabel, prev.ContentBlur, cur.ContentBlur)
		}
		if !approx32(cur.GlyphOpacity, prev.GlyphOpacity, 0.06) ||
			!approx32(cur.GlyphBlur, prev.GlyphBlur, 0.4) {
			t.Fatalf("%s Glyph 通道跳变：op %v->%v blur %v->%v",
				stepLabel, prev.GlyphOpacity, cur.GlyphOpacity, prev.GlyphBlur, cur.GlyphBlur)
		}
		if !approx32(cur.GlassAlpha, prev.GlassAlpha, 0.05) ||
			!approx32(cur.HoverAlpha, prev.HoverAlpha, 0.05) {
			t.Fatalf("%s Alpha 通道跳变：glass %v->%v hover %v->%v",
				stepLabel, prev.GlassAlpha, cur.GlassAlpha, prev.HoverAlpha, cur.HoverAlpha)
		}
	}

	// 连续 5 次中途反向打断（开->关->开->关->开->关），以 1ms 步长核验全程严格连续
	flipPatternMs := []int{48, 24, 32, 24, 40}
	for round, ms := range flipPatternMs {
		for range ms {
			now = now.Add(time.Millisecond)
			cur := e.update(now, cfg)
			checkContinuous(cur, "运行步")
			prev = cur
		}
		// 同帧打断翻转：严格验证反转瞬间零位置/圆角/光学/速度跳变，且脉冲通道保留状态直接叠加
		dipBefore := e.dipY
		tugBefore := e.dropTug
		openVelBefore := e.openP.vel
		cornerVelBefore := e.cornerP.vel
		cfg.Open = !cfg.Open
		flipped := e.update(now, cfg)
		if e.dipY.val != dipBefore.val || e.dipY.vel != dipBefore.vel ||
			e.dropTug.val != tugBefore.val || e.openP.vel != openVelBefore || e.cornerP.vel != cornerVelBefore {
			t.Fatalf("第 %d 次打断清零或跳变了连续通道状态：dip %+v->%+v tug %+v->%+v openV %v->%v",
				round+1, dipBefore, e.dipY, tugBefore, e.dropTug, openVelBefore, e.openP.vel)
		}
		if flipped.Platter != prev.Platter || flipped.Drop != prev.Drop ||
			flipped.PlatterR != prev.PlatterR || flipped.ContentZoom != prev.ContentZoom ||
			flipped.ContentReveal != prev.ContentReveal || flipped.ContentBlur != prev.ContentBlur ||
			flipped.GlyphOpacity != prev.GlyphOpacity || flipped.HoverAlpha != prev.HoverAlpha {
			t.Fatalf("第 %d 次同刻反向瞬间几何或光学跳变：prev=%+v cur=%+v", round+1, prev, flipped)
		}
		prev = flipped
	}

	// 最后让其自然跑完回到 Closed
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
		t.Fatalf("5 次打断后未能正常收敛回 Closed，当前 phase=%v", e.phase)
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

	// 展开途中面板突然加载完变高并重定位
	t1 := t0.Add(64 * time.Millisecond)
	beforeResize := e.update(t1, cfg)
	cfg.CardRect = ui.Rect{X: 80, Y: 50, W: 380, H: 500}
	atResize := e.update(t1, cfg)
	if !approx32(atResize.CardRect.H, beforeResize.CardRect.H, 1e-4) ||
		!approx32(atResize.CardRect.X, beforeResize.CardRect.X, 1e-4) {
		t.Fatalf("运动期间改尺寸/重定位不应瞬移：before=%v at=%v", beforeResize.CardRect, atResize.CardRect)
	}

	// 16ms 后应已平滑向 500 靠近且未直接到达 500
	t2 := t1.Add(16 * time.Millisecond)
	mid := e.update(t2, cfg)
	if mid.CardRect.H <= beforeResize.CardRect.H+10 || mid.CardRect.H >= 490 {
		t.Fatalf("运动期跟踪速率异常：cardH=%v（应介于 160 与 500 之间）", mid.CardRect.H)
	}

	// 推进至停稳
	tOpen := t2.Add(time.Second)
	settled := e.update(tOpen, cfg)
	if !settled.Settled || !approx32(settled.CardRect.H, 500, 1e-3) {
		t.Fatalf("停稳后应锁定目标尺寸：settled=%v card=%v", settled.Settled, settled.CardRect)
	}

	// Open 稳态下改尺寸与整体滚动平移：立即 1:1 锁定
	cfg.CardRect.H = 420
	cfg.AnchorRect.Y += 40
	cfg.CardRect.Y += 40
	locked := e.update(tOpen.Add(16*time.Millisecond), cfg)
	if locked.CardRect != cfg.CardRect || locked.Platter != cfg.CardRect {
		t.Fatalf("Open 稳态下未 1:1 锁定：got=%v want=%v", locked.CardRect, cfg.CardRect)
	}
}

func TestMorphExternalTriggerPinchAndRebound(t *testing.T) {
	t0 := time.Unix(1000, 0)
	anchor := ui.Rect{X: 100, Y: 20, W: 36, H: 36}
	card := ui.Rect{X: 100, Y: 68, W: 220, H: 300}

	// 1. 外部裸触发器（如阅读器顶栏，HasGlass=false）：液桥掐断并吸入面板，不留 1.0x 玻璃水滴残影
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
		t.Fatalf("外部裸触发首帧应 Merge=0 且水滴锚在按钮处：merge=%v drop=%v", f0.Merge, f0.Drop)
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
				t.Fatalf("外部裸触发 openP=%v >= 0.70 时应彻底吸入面板不留残影：merge=%v drop=%v", f.OpenP, f.Merge, f.Drop)
			}
			pinched = true
		}
		if f.Settled {
			break
		}
	}
	if maxTugDist <= 1.0 {
		t.Fatalf("externalTrigger 展开初水滴未向面板方向弹性拉长：maxTugDist=%v", maxTugDist)
	}
	if !bridgedBeforePinch || !shrinkingToNear || !pinched {
		t.Fatalf("externalTrigger 裸触发桥接/缩收/掐断异常：bridged=%v shrinking=%v pinched=%v",
			bridgedBeforePinch, shrinkingToNear, pinched)
	}

	settledBare := bare.update(now, bareCfg)
	if settledBare.Drop != (ui.Rect{}) || settledBare.Merge != 0 {
		t.Fatalf("外部裸触发停稳后不应留玻璃水滴：drop=%v merge=%v", settledBare.Drop, settledBare.Merge)
	}
	if settledBare.GlyphOpacity != 1 {
		t.Fatalf("外部触发图标应保持可见，实际 GlyphOpacity=%v", settledBare.GlyphOpacity)
	}

	// 关闭时应重新经由液桥再平稳收拢至 Closed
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
		t.Fatalf("externalTrigger 关闭未平滑收拢：rebridged=%v phase=%v", rebridged, bare.phase)
	}

	// 2. 外部玻璃触发器（HasGlass=true）：在 [0.38, 0.68] 掐断并回弹回原按钮 1.0 尺寸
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
			t.Fatalf("外部玻璃触发 openP=%v >= 0.68 时应已掐断：merge=%v", f.OpenP, f.Merge)
		}
		if f.Settled {
			break
		}
	}
	settledGlass := glassPop.update(tG, glassCfg)
	if !approx32(settledGlass.Drop.W, anchor.W, 1e-2) || !approx32(settledGlass.Drop.H, anchor.H, 1e-2) ||
		!approx32(settledGlass.Drop.X, anchor.X, 1e-2) || !approx32(settledGlass.Drop.Y, anchor.Y, 1e-2) {
		t.Fatalf("外部玻璃触发停稳后水滴未回弹回原按钮 1.0 尺寸：%v vs %v", settledGlass.Drop, anchor)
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
		t.Fatalf("ReduceMotion 首帧不应有形变或模糊：%+v", f0)
	}

	fMid := e.update(t0.Add(75*time.Millisecond), cfg)
	if !approx32(fMid.GlassAlpha, 0.5, 0.02) || !approx32(fMid.ContentReveal, 0.5, 0.02) ||
		!approx32(fMid.GlyphOpacity, 0.5, 0.02) || fMid.Platter != card || fMid.ContentBlur != 0 {
		t.Fatalf("ReduceMotion 中间帧淡入比例或零形变约束错误：%+v", fMid)
	}

	fEnd := e.update(t0.Add(150*time.Millisecond), cfg)
	if !fEnd.Settled || fEnd.GlassAlpha != 1 || fEnd.ContentReveal != 1 {
		t.Fatalf("ReduceMotion 150ms 后应停稳开启：%+v", fEnd)
	}

	cfg.Open = false
	e.update(t0.Add(150*time.Millisecond), cfg)
	fCloseMid := e.update(t0.Add(225*time.Millisecond), cfg)
	if !approx32(fCloseMid.GlassAlpha, 0.5, 0.02) || fCloseMid.Platter != card {
		t.Fatalf("ReduceMotion 关闭中点应仅交叉淡出：%+v", fCloseMid)
	}
	fCloseEnd := e.update(t0.Add(300*time.Millisecond), cfg)
	if fCloseEnd.Phase != popClosed || fCloseEnd.Visible {
		t.Fatalf("ReduceMotion 关闭 150ms 后应回到 Closed：%+v", fCloseEnd)
	}
}

func TestMorphSameFrameIdempotentAndLayoutDefer(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var e popMotion
	cfg := morphConfig{
		Open:          true,
		AnchorRect:    ui.Rect{X: 300, Y: 40, W: 36, H: 36},
		AnchorRadius:  18,
		CardRect:      ui.Rect{}, // 首帧尚未排版
		CardRadius:    24,
		HasGlass:      true,
		AnchorHovered: true,
	}

	pre := e.update(t0, cfg)
	if pre.Visible {
		t.Fatalf("面板尚未排版出尺寸前不应绘制可见帧")
	}

	// 100ms 后才排版出尺寸，此时应初始化全部通道并从 0 进度起播（即使此时 AnchorHovered 因遮挡变为 false）
	tLayout := t0.Add(100 * time.Millisecond)
	cfg.CardRect = ui.Rect{X: 100, Y: 40, W: 236, H: 300}
	cfg.AnchorHovered = false
	first := e.update(tLayout, cfg)
	if first.OpenP != 0 || first.Merge != 0 {
		t.Fatalf("排版就绪当帧应从 openP=0 起播：openP=%v merge=%v", first.OpenP, first.Merge)
	}
	if first.GlyphOpacity != 1 || first.GlassAlpha != 1 || first.HoverAlpha != 1 || first.ContentBlur != 4 {
		t.Fatalf("延迟布局次帧通道初值未正确初始化：glyph=%v glass=%v hover=%v blur=%v",
			first.GlyphOpacity, first.GlassAlpha, first.HoverAlpha, first.ContentBlur)
	}

	tNext := tLayout.Add(48 * time.Millisecond)
	a := e.update(tNext, cfg)
	b := e.update(tNext, cfg)
	c := e.update(tNext, cfg)
	if a != b || a != c {
		t.Fatalf("同帧幂等失败：多次调用产生不同结果 a=%+v b=%+v", a, b)
	}

	// 1.2s 安全上限：即使中途目标持续微调未收敛，到 1.2s 后也应安全进入停稳态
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
		t.Fatalf("超过 1.2s 安全上限后未强制收敛至 Open，当前 phase=%v", eCap.phase)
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

// 外部触发展开途中任意时刻收起：残余脉冲不因换 ω 放大（曾到 1.17）。拉伸还在上升时叠上伸展，允许略超满幅。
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
				t.Fatalf("%dms 收起后 %dms 水滴脉冲叠加到 %.3f，超过满幅", at, ms, sum)
			}
			if e.closed() {
				break
			}
		}
		if !e.closed() {
			t.Fatalf("%dms 收起后 0.8s 仍未收完", at)
		}
	}
}

// morphOutlineBounds 按 0.5px 网格求面板与水滴 smin 并集等值线（d<=0）的外接矩形，即画面上看到的玻璃轮廓。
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

// 收起后半段面板沉进水滴时，轮廓每帧缩小的量只能越来越小；融合半径按固定 16px 熄灭时，
// 外鼓会在两三帧内消失，轮廓先慢后突然缩回按钮大小。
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
					t.Errorf("%s %dms 轮廓收缩突然加快：上一帧缩 %.1f，这一帧缩 %.1f（高 %.1f → %.1f）", c.name, ms, prevStep, step, prevH, h)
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
					t.Fatalf("%s %dms 外部裸触发收起水滴越过原按钮飞出：proj=%.2f drop=%v anchor=%v", tc.name, ms, proj, f.Drop, tc.anchor)
				}
			}
			if e.closed() {
				break
			}
		}
		if !e.closed() {
			t.Fatalf("%s 外部裸触发收起 800ms 后仍未结束", tc.name)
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
		t.Fatalf("滑入首帧状态异常：%#v", f0)
	}

	prevZoom := f0.ContentZoom
	settledAt := 0
	for ms := 16; ms <= 400; ms += 16 {
		f := e.update(t0.Add(time.Duration(ms)*time.Millisecond), cfg)
		if f.Drop != (ui.Rect{}) || f.Merge != 0 {
			t.Fatalf("%dms 滑入不应产生水滴或液桥：drop=%v merge=%v", ms, f.Drop, f.Merge)
		}
		if f.ContentZoom < prevZoom-1e-4 || f.ContentZoom > 1.0001 {
			t.Fatalf("%dms 滑入缩放出现回退或过冲：prev=%v cur=%v", ms, prevZoom, f.ContentZoom)
		}
		prevZoom = f.ContentZoom
		if f.Settled {
			settledAt = ms
			break
		}
	}
	if settledAt == 0 || settledAt > 400 {
		t.Fatalf("滑入停稳耗时异常：settledAt=%dms", settledAt)
	}

	// 收起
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
		t.Fatalf("滑出收起耗时异常：closedAt=%dms", closedAt)
	}

	// 收起途中打断重开，应从当前缩放平滑接回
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
		t.Fatalf("打断重开连续性跳变：close=%+v reopen=%+v", midClose, reopen)
	}
	end := e.update(tc.Add(time.Second), cfg)
	if !end.Settled || end.Phase != popOpen {
		t.Fatalf("打断重开后未停稳：phase=%v", end.Phase)
	}

	// ReduceMotion 下仅纯淡入淡出，无缩放与位移
	var rm popMotion
	cfg.ReduceMotion = true
	rm.update(t0, cfg)
	rmMid := rm.update(t0.Add(64*time.Millisecond), cfg)
	if rmMid.ContentZoom != 1 || rmMid.ContentDY != 0 || rmMid.ContentReveal <= 0.1 || rmMid.ContentReveal >= 0.9 {
		t.Fatalf("ReduceMotion 滑入态异常：%#v", rmMid)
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
			t.Fatalf("外置按钮第 %d 帧悬停强度 %v", i, f.HoverAlpha)
		}
		now = now.Add(time.Second / 60)
		if f.Settled {
			cfg.Open = false
			if motion.update(now, cfg).HoverAlpha < 0.99 {
				t.Fatal("关闭首帧丢失悬停")
			}
			return
		}
	}
	t.Fatal("外置按钮持续悬停时面板没有收敛")
}
