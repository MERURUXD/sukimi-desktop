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
		t.Fatalf("Too few built-in icons: %d", len(names))
	}
	colors := RenderColors{Dark: "#111111", Light: "#999999", Fill: "#DDDDDD"}
	for _, name := range names {
		ic := Get(name)
		if ic == nil {
			t.Fatalf("Icon %q not found", name)
		}
		if ic.ZH == "" {
			t.Errorf("%s is missing its Chinese name", name)
		}
		for _, v := range AllVariants {
			for _, s := range StrokePresets {
				raw := RenderSVG(ic, RenderOptions{Stroke: s, Variant: v, Colors: colors}, nil)
				svg, err := ui.ParseSVG(raw)
				if err != nil {
					t.Fatalf("%s (%s, stroke=%g) could not parse the resting SVG: %v\n%s", name, v, s, err, raw)
				}
				if unsup := svg.Unsupported(); len(unsup) > 0 {
					t.Errorf("%s (%s, stroke=%g) uses an SVG feature MyGo does not support: %v", name, v, s, unsup)
				}
			}
			// Verify that intermediate animation frames generate parseable SVG too.
			m := NewMotion(ic, DefaultStroke, v)
			if !m.HasEffects() || m.Duration() <= 0 {
				t.Errorf("%s (%s) is missing valid animation", name, v)
				continue
			}
			poses := m.Evaluate(120, false)
			rawAnim := RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: v, Colors: colors}, poses)
			if _, err := ui.ParseSVG(rawAnim); err != nil {
				t.Fatalf("%s (%s) could not parse the animation frame SVG: %v\n%s", name, v, err, rawAnim)
			}
		}
	}
}

func TestMotionProducesNonTrivialPoseAndSettles(t *testing.T) {
	for _, name := range Names() {
		ic := MustGet(name)
		m := NewMotion(ic, DefaultStroke, VariantOutline)
		if !m.HasEffects() {
			t.Errorf("%s has no animation configured", name)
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
			t.Errorf("%s showed no visible pose changes at any sample time", name)
		}
		doneSVG := string(RenderSVG(ic, RenderOptions{Stroke: DefaultStroke, Variant: VariantOutline}, m.Evaluate(m.Duration(), true)))
		if doneSVG != restSVG {
			t.Errorf("%s did not return exactly to the resting pose after playback", name)
		}
	}
}

func TestScalePathPreservesCommands(t *testing.T) {
	got := ScalePath("M10 14L14 14", 0.5, 1, 10, 14)
	if !strings.Contains(got, "M10 14L12 14") {
		t.Fatalf("Unexpected ScalePath result: %q", got)
	}
}

func TestPathLengthAndCenter(t *testing.T) {
	total, maxSub := MeasurePathLength("M4 12L20 12")
	if math.Abs(total-16) > 0.01 || math.Abs(maxSub-16) > 0.01 {
		t.Fatalf("Line length should be 16, got total=%v maxSub=%v", total, maxSub)
	}
	cx, cy, ok := PathCenter("M4 6L20 18")
	if !ok || math.Abs(cx-12) > 0.01 || math.Abs(cy-12) > 0.01 {
		t.Fatalf("Bounding box center should be (12, 12), got (%v, %v, %v)", cx, cy, ok)
	}
}

func TestSpringsBoundaryValues(t *testing.T) {
	if Impulse(0, 1.8, 0.42) != 0 {
		t.Fatalf("Impulse(0) should be 0")
	}
	if Settle(0, 2.2, 0.55) != 1 {
		t.Fatalf("Settle(0) should be 1")
	}
	if math.Abs(Settle(2.0, 2.2, 0.55)) > 0.01 {
		t.Fatalf("Settle(2s) should be close to 0, got %v", Settle(2.0, 2.2, 0.55))
	}
}

func TestSnapshotForDeterministicAtMidpoint(t *testing.T) {
	for _, name := range []string{"settings", "home", "compass", "book-open"} {
		ic := MustGet(name)
		want := ic.W["2"]
		for range 200 {
			if got := ic.SnapshotFor(2.25); got != want {
				t.Fatalf("%s returned an unstable snapshot at uniform stroke width 2.25", name)
			}
		}
	}
}
