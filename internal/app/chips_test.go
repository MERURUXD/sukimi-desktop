package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// One chip covers filters, tri-state controls, and sorts. Report selected states as selected to screen readers, but not exclusion, and allow a separate accessible label.
func TestFilterChipStatesAndSpokenLabel(t *testing.T) {
	states := []chipState{chipOff, chipOn, chipExcluded, chipAscending, chipDescending}
	names := []string{"甲", "乙", "丙", "丁", "戊"}
	tt := newTester(func() {
		ui.Row().Style(s.Padding(16), s.Gap(6), s.Wrap(true)).Children(func() {
			for i, st := range states {
				st := st
				filterChip(names[i], func() chipState { return st }, chipOpts{Label: func() string { return names[i] + "（读屏）" }})
			}
			filterChip("日本語", chipIs(true), chipOpts{Count: "128"})
		})
	})
	tt.Frame()
	tt.Frame()
	for i, st := range states {
		if got := tt.Checked(names[i] + "（读屏）"); got != st.selected() {
			t.Errorf("%s: Checked=%v, want %v", names[i], got, st.selected())
		}
	}
	if !tt.HasText("128") {
		t.Fatal("The count should render after the name")
	}
}

// Selection has a solid ink fill. In light mode, it is much darker than an unselected chip; exclusion does not use a solid fill.
func TestFilterChipSelectedIsSolidInk(t *testing.T) {
	useGlassStyle(t, glassSolid)
	tt := ui.NewTesterWith(func() {
		ui.Current().SetTheme(lightTheme)
		ui.Row().Style(s.Width(400), s.Height(80), s.Padding(20), s.Gap(8), s.Align(s.Start), s.Background(lightTheme.Background)).Children(func() {
			filterChip("未选中", chipIs(false), chipOpts{})
			filterChip("已选中", chipIs(true), chipOpts{})
			filterChip("已排除", func() chipState { return chipExcluded }, chipOpts{})
		})
	}, 400, 80, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 400
	luma := func(label string) float64 {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %s", label)
		}
		// Sample inside the chip's left padding, away from text and icons.
		c := img.RGBAAt(int((r.X+4)*sx), int((r.Y+r.H/2)*sx))
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}
	off, on, exc := luma("未选中"), luma("已选中"), luma("已排除")
	if on > 80 || off-on < 120 {
		t.Fatalf("The selected chip should have a solid ink fill: unselected=%.0f selected=%.0f", off, on)
	}
	if exc-on < 120 {
		t.Fatalf("The excluded chip should not have a solid fill: excluded=%.0f selected=%.0f", exc, on)
	}
}

func TestChoiceChipsPickOne(t *testing.T) {
	sel := 0
	tt := newTester(func() {
		choiceChips("pick", &sel, "在读", "想读", "读完")
	})
	tt.Frame()
	tt.Click("读完")
	tt.Frame()
	if sel != 2 || !tt.Checked("读完") || tt.Checked("在读") {
		t.Fatalf("Clicking Finished should select only that chip: sel=%d", sel)
	}
}

func TestFilterChipConstrainedTruncatesWithoutShrinkingIconOrCount(t *testing.T) {
	const boxW float32 = 180
	longLabel := "这是一个非常长的筛选标签名称用于验证受限宽度下的省略截断"
	tt := newTester(func() {
		ui.Row().Style(s.Width(boxW), s.Padding(8), s.Wrap(true)).Children(func() {
			filterChip(longLabel, chipIs(true), chipOpts{Count: "128"}).Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0))
		})
	})
	tt.Frame()
	tt.Frame()
	chip, ok := tt.AccessByRole(ui.RoleToggleButton, longLabel)
	if !ok {
		t.Fatalf("constrained chip %q not found", longLabel)
	}
	if chip.Bounds.X+chip.Bounds.W > boxW-8+0.5 {
		t.Fatalf("constrained chip overflows container: bounds=%+v maxRight=%.1f", chip.Bounds, boxW-8)
	}
	countRect, ok := tt.Find("128")
	if !ok || countRect.W < 10 {
		t.Fatalf("count text should not collapse: found=%v rect=%+v", ok, countRect)
	}
	if countRect.X+countRect.W > chip.Bounds.X+chip.Bounds.W+0.5 {
		t.Fatalf("count text overflows chip: count=%+v chip=%+v", countRect, chip.Bounds)
	}
}
