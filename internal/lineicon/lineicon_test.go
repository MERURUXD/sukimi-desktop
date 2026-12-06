package lineicon

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAllIconsParseAndRenderAllVariants(t *testing.T) {
	names := Names()
	if len(names) < 60 {
		t.Fatalf("内置图标数量过少：%d", len(names))
	}
	colors := RenderColors{Dark: "#111111", Light: "#999999", Fill: "#DDDDDD"}
	for _, name := range names {
		ic := Get(name)
		if ic == nil {
			t.Fatalf("找不到图标 %q", name)
		}
		if ic.ZH == "" {
			t.Errorf("%s 缺少中文名", name)
		}
		for _, v := range AllVariants {
			for _, s := range StrokePresets {
				raw := RenderSVG(ic, RenderOptions{Stroke: s, Variant: v, Colors: colors}, nil)
				svg, err := ui.ParseSVG(raw)
				if err != nil {
					t.Fatalf("%s (%s, stroke=%g) 静止 SVG 解析失败：%v\n%s", name, v, s, err, raw)
				}
				if unsup := svg.Unsupported(); len(unsup) > 0 {
					t.Errorf("%s (%s, stroke=%g) 包含 MyGo 不支持的 SVG 特性：%v", name, v, s, unsup)
				}
			}
			// 检查动效中间帧也能正常生成并解析 SVG。
			m := NewMotion(ic, DefaultStroke, v)
			if !m.HasEffects() || m.Duration() <= 0 {
				t.Errorf("%s (%s) 缺少有效动效", name, v)
				continue
			}
			poses := m.Evaluate(120, false)
			rawAnim := RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: v, Colors: colors}, poses)
			if _, err := ui.ParseSVG(rawAnim); err != nil {
				t.Fatalf("%s (%s) 动效帧 SVG 解析失败：%v\n%s", name, v, err, rawAnim)
			}
		}
	}
}

func TestMotionProducesNonTrivialPoseAndSettles(t *testing.T) {
	for _, name := range Names() {
		ic := MustGet(name)
		m := NewMotion(ic, DefaultStroke, VariantOutline)
		if !m.HasEffects() {
			t.Errorf("%s 未配置动效", name)
			continue
		}
		restSVG := string(RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: VariantOutline}, nil))
		moved := false
		for _, sample := range []float64{60, 120, 200, m.Duration() * 0.45} {
			poses := m.Evaluate(sample, false)
			animSVG := string(RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: VariantOutline}, poses))
			if animSVG != restSVG {
				moved = true
				break
			}
		}
		if !moved {
			t.Errorf("%s 在采样时刻均未产生可见姿态变化", name)
		}
		doneSVG := string(RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: VariantOutline}, m.Evaluate(m.Duration(), true)))
		if doneSVG != restSVG {
			t.Errorf("%s 结束后未精确回归静止态", name)
		}
	}
}

func TestScalePathPreservesCommands(t *testing.T) {
	got := ScalePath("M10 14L14 14", 0.5, 1, 10, 14)
	if !strings.Contains(got, "M10 14L12 14") {
		t.Fatalf("ScalePath 结果不符预期：%q", got)
	}
}

func TestPathLengthAndCenter(t *testing.T) {
	total, maxSub := MeasurePathLength("M4 12L20 12")
	if math.Abs(total-16) > 0.01 || math.Abs(maxSub-16) > 0.01 {
		t.Fatalf("直线长度应为 16，实得 total=%v maxSub=%v", total, maxSub)
	}
	cx, cy, ok := PathCenter("M4 6L20 18")
	if !ok || math.Abs(cx-12) > 0.01 || math.Abs(cy-12) > 0.01 {
		t.Fatalf("包围盒中心应为 (12, 12)，实得 (%v, %v, %v)", cx, cy, ok)
	}
}

func TestSpringsBoundaryValues(t *testing.T) {
	if Impulse(0, 1.8, 0.42) != 0 {
		t.Fatalf("Impulse(0) 应为 0")
	}
	if Settle(0, 2.2, 0.55) != 1 {
		t.Fatalf("Settle(0) 应为 1")
	}
	if math.Abs(Settle(2.0, 2.2, 0.55)) > 0.01 {
		t.Fatalf("Settle(2s) 应接近 0，实得 %v", Settle(2.0, 2.2, 0.55))
	}
}

func TestSnapshotForDeterministicAtMidpoint(t *testing.T) {
	for _, name := range []string{"settings", "home", "compass", "book-open"} {
		ic := MustGet(name)
		want := ic.W["2"]
		for range 200 {
			if got := ic.SnapshotFor(2.25); got != want {
				t.Fatalf("%s 在等距线宽 2.25 下返回了不稳定的快照", name)
			}
		}
	}
}
