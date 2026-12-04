package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func relLuminance(c ui.Color) float64 {
	ch := func(v uint8) float64 {
		f := float64(v) / 255.0
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func contrastRatio(a, b ui.Color) float64 {
	la, lb := relLuminance(a), relLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestKitTokenContrast(t *testing.T) {
	for _, tc := range []struct {
		name string
		th   *ui.Theme
		hc   bool
	}{
		{"light", lightTheme, false},
		{"light-hc", lightTheme, true},
		{"dark", darkTheme, false},
		{"dark-hc", darkTheme, true},
	} {
		tk := kitTokensFor(tc.th, tc.hc)
		if r := contrastRatio(tk.Ink, tk.Canvas); r < 7.0 {
			t.Errorf("%s: Ink vs Canvas contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.Ink, tk.Surface); r < 7.0 {
			t.Errorf("%s: Ink vs Surface contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.InkSecondary, tk.Surface); r < 4.5 {
			t.Errorf("%s: InkSecondary vs Surface contrast %.2f < 4.5", tc.name, r)
		}
		if r := contrastRatio(tk.InkOnAccent, tk.Accent); r < 7.0 {
			t.Errorf("%s: InkOnAccent vs Accent contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.Danger, tk.Canvas); r < 4.5 {
			t.Errorf("%s: Danger vs Canvas contrast %.2f < 4.5", tc.name, r)
		}
		if r := contrastRatio(tk.Danger, tk.Surface); r < 4.5 {
			t.Errorf("%s: Danger vs Surface contrast %.2f < 4.5", tc.name, r)
		}
	}
}

func TestKitButtonVariantsAndStates(t *testing.T) {
	clicks := 0
	loadingClicks := 0
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(lightTheme)
		ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
			if kitButton(c.Key("p"), "主操作", kitButtonOpts{Variant: btnPrimary, Size: sizeMD, Icon: iconPlay}).Clicked() {
				clicks++
			}
			if kitButton(c.Key("s"), "次操作", kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).Clicked() {
				clicks++
			}
			if kitButton(c.Key("g"), "玻璃操作", kitButtonOpts{Variant: btnGlass, Size: sizeMD, On: true}).Clicked() {
				clicks++
			}
			if kitButton(c.Key("d"), "危险操作", kitButtonOpts{Variant: btnDanger, Size: sizeSM}).Clicked() {
				clicks++
			}
			if kitButton(c.Key("l"), "加载中", kitButtonOpts{Variant: btnPrimary, Loading: true}).Clicked() {
				loadingClicks++
			}
			if kitIconButton(c.Key("i"), "图标按钮", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Clicked() {
				clicks++
			}
		})
	}, 480, 360)

	for _, label := range []string{"主操作", "次操作", "玻璃操作", "危险操作", "图标按钮"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击按钮 %q 失败：%v", label, err)
		}
	}
	if clicks != 5 {
		t.Fatalf("预期 5 次按钮点击，实际 %d", clicks)
	}
	_ = tt.Click("加载中")
	if loadingClicks != 0 {
		t.Fatalf("Loading 按钮不应触发点击，实际触发 %d 次", loadingClicks)
	}
}

func TestKitCheckAndRadioRows(t *testing.T) {
	checked := false
	choice := "a"
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(darkTheme)
		ui.Column(c).Fill().Padding(16).Gap(6).Children(func() {
			if kitCheckRow(c, "chk", "自动检查更新", "启动后静默检查", checked, false, nil).Clicked() {
				checked = !checked
			}
			ui.RadioGroup(c, func() {
				kitRadioRow(c, "rad-a", &choice, "a", "选项 A", "", false)
				kitRadioRow(c, "rad-b", &choice, "b", "选项 B", "附带说明", false)
			}).Gap(2)
		})
	}, 420, 260)

	if err := tt.Click("自动检查更新"); err != nil {
		t.Fatalf("点击 kitCheckRow 失败：%v", err)
	}
	if !checked {
		t.Fatal("点击 kitCheckRow 后应变为选中")
	}
	tt.Advance(250 * time.Millisecond)

	if err := tt.Click("选项 B"); err != nil {
		t.Fatalf("点击 kitRadioRow 选项 B 失败：%v", err)
	}
	if choice != "b" {
		t.Fatalf("预期单选值变为 b，实际 %q", choice)
	}
	tt.Advance(250 * time.Millisecond)
}

func TestKitTextInputAndClear(t *testing.T) {
	for _, tc := range []struct {
		locale string
		clear  string
	}{
		{"zh-Hans", "清除"},
		{"en", "Clear"},
	} {
		val := "初始内容"
		tt := ui.NewTester(func(c *ui.Context) {
			c.SetTheme(lightTheme)
			ui.Box(c).Fill().Padding(16).Children(func() {
				kitTextInput(c.Key("field"), &val, kitInputOpts{
					Label:     "Search",
					Icon:      iconSearch,
					Clearable: true,
					Width:     260,
				})
			})
		}, 360, 100)
		tt.SetLocale(tc.locale)
		tt.Frame()

		if err := tt.Click(tc.clear); err != nil {
			t.Fatalf("locale %s: 带内容的 Clearable 输入框应展示 %q 按钮：%v", tc.locale, tc.clear, err)
		}
		if val != "" {
			t.Fatalf("locale %s: 点击清除后内容应为空，实际 %q", tc.locale, val)
		}
	}
}

func TestKitProgressAndSkeletonShimmer(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(darkTheme)
		ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
			kitProgressBar(c.Key("det"), 0.65, 6)
			kitProgressBar(c.Key("indet"), -1, 6)
			kitSkeleton(c.Key("sk"), 180, 20, 8)
		})
	}, 320, 140)
	tt.Advance(300 * time.Millisecond)

	setKitPrefsOverride(kitPrefsOverride{Active: true, ReduceMotion: true, HighContrast: true})
	tt.Frame()
	if tt.Image().Bounds().Empty() {
		t.Fatal("期望成功渲染帧")
	}
}
