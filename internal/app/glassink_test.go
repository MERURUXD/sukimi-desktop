package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRegularGlassInkUsesLocalBackdrop(t *testing.T) {
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{false, true} {
		t.Run(map[bool]string{false: "light-theme", true: "dark-theme"}[dark], func(t *testing.T) {
			tt := ui.NewTesterWith(func() {
				ui.Row().Style(style.Width(240), style.Height(80)).Children(func() {
					inkBackdrop("ink-on-dark", 24)()
					inkBackdrop("ink-on-light", 232)()
				})
			}, 240, 80, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			tt.Frame()

			for _, tc := range []struct {
				label     string
				bg        uint8
				wantLight bool
			}{
				{label: "ink-on-dark", bg: 24, wantLight: true},
				{label: "ink-on-light", bg: 232, wantLight: false},
			} {
				r, ok := tt.Find(tc.label)
				if !ok {
					t.Fatalf("Could not find %s", tc.label)
				}
				requireInkPolarity(t, cropDIP(tt, 240, r.X, r.Y, r.W, r.H), tc.bg, tc.wantLight)
			}
		})
	}
}

func TestRegularGlassInkDuringIconMotion(t *testing.T) {
	useGlassStyle(t, glassRegular)
	for _, tc := range []struct {
		name string
		dark bool
		bg   uint8
	}{
		{name: "light-theme-dark-page", bg: 24},
		{name: "light-theme-light-page", bg: 232},
		{name: "dark-theme-dark-page", dark: true, bg: 24},
		{name: "dark-theme-light-page", dark: true, bg: 232},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bg := ui.NewSignal(tc.bg)
			hovered := ui.NewSignal(false)
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(
					style.Width(160), style.Height(96), style.Align(style.Center), style.Justify(style.Center),
					style.Background(func() style.Color {
						v := bg.Get()
						return style.RGB(v, v, v)
					}),
				).Children(func() {
					ui.ButtonBase().Key("ink-motion").Label("ink-motion").OnHover(hovered.Set).Style(
						style.Width(36), style.Height(36), style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						barGlyph(iconRefresh, 28, iconAnimOpts{Hovered: hovered.Get})
					})
				})
			}, 160, 96, ui.TesterOptions{Dark: tc.dark})
			defer tt.Close()
			tt.Frame()

			r, ok := tt.Find("ink-motion")
			if !ok {
				t.Fatal("Could not find the animated icon")
			}
			crop := func() *image.RGBA {
				return cropDIP(tt, 160, r.X, r.Y, r.W, r.H)
			}
			wantLight := tc.bg < 128
			requireInkPolarity(t, crop(), tc.bg, wantLight)
			rest := crop()

			tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			tt.Advance(120 * time.Millisecond)
			if diffStrokes(rest, crop()) == 0 {
				t.Fatal("The icon did not start animating")
			}
			requireInkPolarity(t, crop(), tc.bg, wantLight)
			for _, step := range []time.Duration{80, 120, 200, 320} {
				tt.Advance(step * time.Millisecond)
				requireInkPolarity(t, crop(), tc.bg, wantLight)
			}

			other, otherLight := uint8(232), false
			if tc.bg == other {
				other, otherLight = 24, true
			}
			tt.MoveTo(ui.Point{})
			tt.Advance(time.Second)
			bg.Set(other)
			tt.Frame()
			requireInkPolarity(t, crop(), other, otherLight)

			tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			for _, step := range []time.Duration{40, 80, 160} {
				tt.Advance(step * time.Millisecond)
				requireInkPolarity(t, crop(), other, otherLight)
			}
		})
	}
}

func TestGlassBarIconContrastAcrossStyles(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	for _, material := range []struct {
		name  string
		style glassStyle
	}{
		{name: "regular", style: glassRegular},
		{name: "frost", style: glassFrost},
		{name: "solid", style: glassSolid},
	} {
		t.Run(material.name, func(t *testing.T) {
			useGlassStyle(t, material.style)
			for _, dark := range []bool{false, true} {
				for _, bg := range []uint8{24, 232} {
					name := map[bool]string{false: "light-theme", true: "dark-theme"}[dark] + "/" + map[bool]string{false: "light-page", true: "dark-page"}[bg == 24]
					t.Run(name, func(t *testing.T) {
						visible := ui.NewSignal(false)
						tt := ui.NewTesterWith(func() {
							ui.Box().Style(style.Width(160), style.Height(88), style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGB(bg, bg, bg))).Children(func() {
								navGlass(ui.Row().Style(style.Width(120), style.Height(52), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
									ui.Box().Key("glass-icon").Label("glass-icon").Style(
										style.Width(32), style.Height(32), style.Align(style.Center), style.Justify(style.Center),
									).Children(func() {
										ui.Show(visible.Get, func() {
											barGlyph(iconBookmarkOutline, 24, iconAnimOpts{})
										})
									})
								})
							})
						}, 160, 88, ui.TesterOptions{Dark: dark})
						defer tt.Close()
						tt.Frame()

						r, ok := tt.Find("glass-icon")
						if !ok {
							t.Fatal("Could not find the icon in the glass toolbar")
						}
						sampleGlassClips(t, padClip(r, 1))
						base := cropDIP(tt, 160, r.X, r.Y, r.W, r.H)
						visible.Set(true)
						tt.Frame()
						img := cropDIP(tt, 160, r.X, r.Y, r.W, r.H)
						score := inkScore(base, img)
						gap := 0
						for i := 0; i < len(img.Pix); i += 4 {
							if img.Pix[i+3] < 32 {
								continue
							}
							for c := range 3 {
								gap = max(gap, absInt(int(img.Pix[i+c])-int(base.Pix[i+c])))
							}
						}
						if gap < 40 {
							t.Fatalf("The icon is indistinguishable from the glass background; contrast difference is only %d", gap)
						}
						corner := cornerMean(base)
						wantLight := corner[0]+corner[1]+corner[2] < 3*128
						requireInkScore(t, score, wantLight, material.name+" 图标")
					})
				}
			}
		})
	}
}

func TestRegularGlassTextPreservesHierarchy(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{false, true} {
		for _, bg := range []uint8{24, 232} {
			name := map[bool]string{false: "light-theme", true: "dark-theme"}[dark] + "/" + map[bool]string{false: "light-page", true: "dark-page"}[bg == 24]
			t.Run(name, func(t *testing.T) {
				tt := ui.NewTesterWith(func() {
					ui.Box().Style(
						style.Width(220), style.Height(120), style.Align(style.Center), style.Justify(style.Center),
						style.Background(style.RGB(bg, bg, bg)),
					).Children(func() {
						navGlass(ui.Column().Style(style.Width(168), style.Height(88), style.Padding(12), style.Gap(2))).Children(func() {
							glassText("HHH").Label("ink-primary").Style(style.Width(80), style.Height(34), style.FontSize(28), style.TextColor(style.Palette.Text))
							glassText("HHH").Label("ink-muted").Style(style.Width(80), style.Height(34), style.FontSize(28), style.TextColor(style.Palette.TextMuted))
						})
					})
				}, 220, 120, ui.TesterOptions{Dark: dark})
				defer tt.Close()
				tt.Frame()

				primaryRect, ok := tt.Find("ink-primary")
				if !ok {
					t.Fatal("Could not find ink-primary")
				}
				mutedRect, ok := tt.Find("ink-muted")
				if !ok {
					t.Fatal("Could not find ink-muted")
				}
				sampleGlassClips(t, padClip(primaryRect, 1), padClip(mutedRect, 1))
				frameImg := tt.Image()
				deviation := func(r ui.Rect) int {
					t.Helper()
					img := cropImageDIP(frameImg, 220, r.X, r.Y, r.W, r.H)
					base := cornerMean(img)
					dev := 0
					for i := 0; i < len(img.Pix); i += 4 {
						if img.Pix[i+3] < 32 {
							continue
						}
						if bg < 128 {
							dev = max(dev, int(img.Pix[i])-base[0])
						} else {
							dev = max(dev, base[0]-int(img.Pix[i]))
						}
					}
					return dev
				}
				primary, muted := deviation(primaryRect), deviation(mutedRect)
				if primary < 100 {
					t.Errorf("Insufficient primary text contrast: %d", primary)
				}
				if muted < 60 {
					t.Errorf("Insufficient secondary text contrast: %d", muted)
				}
				if primary-muted < 24 {
					t.Errorf("Primary and secondary text lost their contrast hierarchy: primary %d, secondary %d", primary, muted)
				}
			})
		}
	}
}

func TestRegularGlassGlyphStatesOnRealGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	type state struct {
		key      string
		icon     *ui.SVG
		on       bool
		disabled bool
	}
	cases := []state{
		{key: "idle", icon: iconBookmarkOutline},
		{key: "selected", icon: iconBookmark, on: true},
		{key: "saving", icon: iconBookmark, on: true, disabled: true},
	}
	for _, dark := range []bool{false, true} {
		for _, bg := range []uint8{24, 232} {
			name := map[bool]string{false: "light-theme", true: "dark-theme"}[dark] + "/" + map[bool]string{false: "light-page", true: "dark-page"}[bg == 24]
			t.Run(name, func(t *testing.T) {
				visible := ui.NewSignal(false)
				bgSig := ui.NewSignal(bg)
				hover := ui.NewSignal(false)
				tt := ui.NewTesterWith(func() {
					theme := ui.Untrack(ui.Current().Theme)
					ui.Box().Style(
						style.Width(220), style.Height(100), style.Align(style.Center), style.Justify(style.Center),
						style.Background(func() style.Color {
							v := bgSig.Get()
							return style.RGB(v, v, v)
						}),
					).Children(func() {
						navGlass(ui.Row().Style(style.Width(200), style.Height(52), style.Align(style.Center), style.Justify(style.Center), style.Gap(8))).Children(func() {
							for _, st := range cases {
								st := st
								b := ui.ButtonBase().Key("ink-"+st.key).Label("ink-"+st.key).Style(
									style.Width(36), style.Height(36), style.Radius(18), style.Align(style.Center), style.Justify(style.Center),
								)
								if st.on {
									b.Style(style.Background(navSelected(theme)))
								} else {
									b.Style(style.Hover(style.Background(rowHover)))
								}
								if st.key == "idle" {
									b.OnHover(hover.Set)
								}
								b.Children(func() {
									ui.Show(visible.Get, func() {
										barGlyph(st.icon, 24, iconAnimOpts{
											Hovered:     func() bool { return st.key == "idle" && hover.Get() },
											Active:      func() bool { return st.on },
											PlayOnMount: st.key == "idle",
											Disabled:    st.disabled,
										})
									})
								})
							}
						})
					})
				}, 220, 100, ui.TesterOptions{Dark: dark})
				defer tt.Close()
				tt.Frame()

				var caseRects [3]ui.Rect
				var allClips []ui.Rect
				for i, st := range cases {
					r, ok := tt.Find("ink-" + st.key)
					if !ok {
						t.Fatalf("Could not find %s", st.key)
					}
					caseRects[i] = r
					allClips = append(allClips, padClip(r, 1))
				}
				capture := func(img *image.RGBA, i int) *image.RGBA {
					r := caseRects[i]
					return cropImageDIP(img, 220, r.X, r.Y, r.W, r.H)
				}
				check := func(label string, wantLight bool) {
					t.Helper()
					sampleGlassClips(t, allClips...)
					visible.Set(false)
					tt.Frame()
					baseImg := tt.Image()
					var base [3]*image.RGBA
					for i := range cases {
						base[i] = capture(baseImg, i)
					}
					visible.Set(true)
					tt.Frame()
					inkImg := tt.Image()
					for i, st := range cases {
						ink := capture(inkImg, i)
						requireInkScore(t, inkScore(base[i], ink), wantLight, label+"/"+st.key)
					}
				}
				check("states", bg == 24)

				idle := caseRects[0]
				sampleGlassClips(t, padClip(idle, 1))
				tt.MoveTo(ui.Point{X: idle.X + idle.W/2, Y: idle.Y + idle.H/2})
				tt.Advance(24 * time.Millisecond)
				visible.Set(false)
				tt.Frame()
				base := cropDIP(tt, 220, idle.X, idle.Y, idle.W, idle.H)
				visible.Set(true)
				tt.Frame()
				first := cropDIP(tt, 220, idle.X, idle.Y, idle.W, idle.H)
				animated := false
				for _, step := range []time.Duration{40, 80, 160, 320} {
					tt.Advance(step * time.Millisecond)
					next := cropDIP(tt, 220, idle.X, idle.Y, idle.W, idle.H)
					requireInkScore(t, inkScore(base, next), bg == 24, "hover-animation")
					if diffStrokes(first, next) > 0 {
						animated = true
					}
				}
				if !animated {
					t.Fatal("The icon did not start animating after hover")
				}

				other, otherLight := uint8(232), false
				if bg == other {
					other, otherLight = 24, true
				}
				tt.MoveTo(ui.Point{})
				tt.Advance(time.Second)
				bgSig.Set(other)
				check("background-switch", otherLight)
			})
		}
	}
}

func TestRegularGlassGlyphMixedBackdrop(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{false, true} {
		t.Run(map[bool]string{false: "light-theme", true: "dark-theme"}[dark], func(t *testing.T) {
			visible := ui.NewSignal(false)
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(240), style.Height(100)).Children(func() {
					ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(120), style.Height(100), style.Background(style.RGB(24, 24, 24)))
					ui.Box().Style(style.Position(style.Absolute), style.Left(120), style.Top(0), style.Width(120), style.Height(100), style.Background(style.RGB(232, 232, 232)))
					navGlass(ui.Row().Style(style.Width(224), style.Height(52), style.Padding(0, 12), style.Align(style.Center), style.Justify(style.SpaceBetween))).Children(func() {
						for _, item := range []struct {
							key string
							bg  uint8
						}{
							{key: "mixed-dark", bg: 24},
							{key: "mixed-light", bg: 232},
						} {
							ui.ButtonBase().Key(item.key).Label(item.key).Style(style.Width(36), style.Height(36)).Children(func() {
								ui.Show(visible.Get, func() {
									barGlyph(iconBookmarkOutline, 24, iconAnimOpts{})
								})
							})
						}
					})
				})
			}, 240, 100, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			tt.Frame()

			type sample struct {
				rect      ui.Rect
				base, ink *image.RGBA
			}
			var samples []sample
			var clips []ui.Rect
			for _, key := range []string{"mixed-dark", "mixed-light"} {
				r, ok := tt.Find(key)
				if !ok {
					t.Fatalf("Could not find %s", key)
				}
				samples = append(samples, sample{rect: r})
				clips = append(clips, padClip(r, 1))
			}
			sampleGlassClips(t, clips...)
			baseImg := tt.Image()
			for i := range samples {
				r := samples[i].rect
				samples[i].base = cropImageDIP(baseImg, 240, r.X, r.Y, r.W, r.H)
			}
			visible.Set(true)
			tt.Frame()
			inkImg := tt.Image()
			for i := range samples {
				r := samples[i].rect
				samples[i].ink = cropImageDIP(inkImg, 240, r.X, r.Y, r.W, r.H)
			}
			requireInkScore(t, inkScore(samples[0].base, samples[0].ink), true, "深色半边")
			requireInkScore(t, inkScore(samples[1].base, samples[1].ink), false, "浅色半边")
		})
	}
}

func TestRegularGlassGlyphAccessibilityFallback(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, tc := range []struct {
		name  string
		prefs ui.Preferences
	}{
		{name: "high-contrast", prefs: ui.Preferences{HighContrast: true, TextScale: 1}},
		{name: "reduce-transparency", prefs: ui.Preferences{ReduceTransparency: true, TextScale: 1}},
		{name: "reduce-motion", prefs: ui.Preferences{ReduceMotion: true, TextScale: 1}},
	} {
		for _, dark := range []bool{false, true} {
			for _, bg := range []uint8{24, 232} {
				name := tc.name + "/" + map[bool]string{false: "light-theme", true: "dark-theme"}[dark] + "/" + map[bool]string{false: "light-page", true: "dark-page"}[bg == 24]
				t.Run(name, func(t *testing.T) {
					visible := ui.NewSignal(false)
					tt := ui.NewTesterWith(func() {
						ui.Box().Style(style.Width(180), style.Height(88), style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGB(bg, bg, bg))).Children(func() {
							navGlass(ui.Box().Key("fallback-icon").Label("fallback-icon").Style(style.Width(44), style.Height(44), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
								ui.Show(visible.Get, func() {
									barGlyph(iconBookmarkOutline, 24, iconAnimOpts{})
								})
							})
						})
					}, 180, 88, ui.TesterOptions{Dark: dark, Preferences: tc.prefs})
					defer tt.Close()
					tt.Frame()
					r, ok := tt.Find("fallback-icon")
					if !ok {
						t.Fatal("Could not find the accessibility fallback icon")
					}
					base := cropDIP(tt, 180, r.X, r.Y, r.W, r.H)
					visible.Set(true)
					tt.Frame()
					ink := cropDIP(tt, 180, r.X, r.Y, r.W, r.H)
					score := inkScore(base, ink)
					corner := cornerMean(base)
					wantLight := corner[0]+corner[1]+corner[2] < 3*128
					requireInkScore(t, score, wantLight, tc.name)
				})
			}
		}
	}
}

func TestReaderIconsUseSharedMotionAndInk(t *testing.T) {
	files, err := filepath.Glob("reader*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "bookmarks.go")
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var stack []ast.Node
		ast.Inspect(file, func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack)-1]
				return false
			}
			stack = append(stack, node)
			call, ok := node.(*ast.CallExpr)
			if ok && isUIconCall(call) && !insideGlyphSnapshot(stack) {
				t.Errorf("%s still draws ui.Icon directly; reader action icons must use barGlyph, glassGlyph, or animIcon except for morph snapshots", fset.Position(call.Pos()))
			}
			return true
		})
	}
}

func isUIconCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Icon" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "ui"
}

func insideGlyphSnapshot(stack []ast.Node) bool {
	for i, node := range stack[:len(stack)-1] {
		fn, ok := node.(*ast.FuncLit)
		if !ok || i == 0 {
			continue
		}
		kv, ok := stack[i-1].(*ast.KeyValueExpr)
		if !ok || kv.Value != fn {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if ok && key.Name == "glyph" {
			return true
		}
	}
	return false
}

func inkBackdrop(label string, bg uint8) func() {
	return func() {
		ui.Box().Label(label).Style(
			style.Width(120), style.Height(80), style.Align(style.Center), style.Justify(style.Center),
			style.Background(style.RGB(bg, bg, bg)),
		).Children(func() {
			barGlyph(iconBookmarkOutline, 28, iconAnimOpts{})
		})
	}
}

func requireInkPolarity(t *testing.T, img *image.RGBA, bg uint8, wantLight bool) {
	t.Helper()
	lo, hi := inkRange(img, bg)
	if wantLight && hi < 180 {
		t.Fatalf("Ink is not light enough on the dark background: brightest value %d", hi)
	}
	if !wantLight && lo > 90 {
		t.Fatalf("Ink is not dark enough on the light background: darkest value %d", lo)
	}
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] < 32 {
			continue
		}
		v := int(img.Pix[i])
		if wantLight && v < int(bg)-4 || !wantLight && v > int(bg)+4 {
			t.Fatalf("Opposite-polarity ink remained during animation or a background change: background %d, pixel %d", bg, v)
		}
	}
}

func inkScore(base, ink *image.RGBA) int {
	if base.Bounds() != ink.Bounds() {
		return 0
	}
	score := 0
	for i := 0; i < len(base.Pix); i += 4 {
		if base.Pix[i+3] < 32 || ink.Pix[i+3] < 32 {
			continue
		}
		a := 0.2126*float32(base.Pix[i]) + 0.7152*float32(base.Pix[i+1]) + 0.0722*float32(base.Pix[i+2])
		b := 0.2126*float32(ink.Pix[i]) + 0.7152*float32(ink.Pix[i+1]) + 0.0722*float32(ink.Pix[i+2])
		if absInt(int(b-a)) > 8 {
			score += int(b - a)
		}
	}
	return score
}

func requireInkScore(t *testing.T, score int, wantLight bool, label string) {
	t.Helper()
	const threshold = 200
	if wantLight && score < threshold {
		t.Fatalf("%s did not settle on light ink over dark glass: %d", label, score)
	}
	if !wantLight && score > -threshold {
		t.Fatalf("%s did not settle on dark ink over light glass: %d", label, score)
	}
}

func cornerMean(img *image.RGBA) [3]int {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	points := [4]image.Point{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}}
	var out [3]int
	for _, p := range points {
		c := img.RGBAAt(p.X, p.Y)
		out[0] += int(c.R)
		out[1] += int(c.G)
		out[2] += int(c.B)
	}
	for i := range out {
		out[i] /= len(points)
	}
	return out
}

func padClip(r ui.Rect, pad float32) ui.Rect {
	return ui.Rect{X: r.X - pad, Y: r.Y - pad, W: r.W + 2*pad, H: r.H + 2*pad}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
