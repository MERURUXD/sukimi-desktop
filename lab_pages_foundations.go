package main

import (
	"fmt"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) foundationsPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())

	// 1. 语义色彩与表面层次
	l.labSpecimen(m.LabFoundColors(), "Semantic Tokens · ≥ 4.5:1", func() {
		swatches := []struct {
			name, role string
			col        style.Color
			border     bool
		}{
			{"Canvas", "画布底色", tk.Canvas, true},
			{"Surface", "卡片实底", tk.Surface, true},
			{"Elevated", "抬升面板", tk.SurfaceElevated, true},
			{"Subtle", "中性柔底", tk.SurfaceSubtle, true},
			{"Selected", "选中高亮", tk.SurfaceSelected, true},
			{"Accent", "主强调色", tk.Accent, false},
			{"Ink", "主文字色", tk.Ink, false},
			{"InkMuted", "辅助弱字", tk.InkMuted, false},
			{"Success", "在线 / 成功", tk.Success, false},
			{"Warning", "提醒 / 警告", tk.Warning, false},
			{"Danger", "错误 / 危险", tk.Danger, false},
		}
		ui.Row().Style(style.Wrap(true), style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, s := range swatches {
				ui.Column().Style(style.Width(124), style.Gap(6)).Children(func() {
					// TODO(mygo 1.0): .Background(s.col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					box := ui.Box().Style(style.Height(44), style.Radius(radiusMD), style.Background(s.col))
					if s.border {
						// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
						box.Border(1, tk.Border)
					}
					ui.Text(s.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					valStr := fmt.Sprintf("#%02x%02x%02x", s.col.R, s.col.G, s.col.B)
					if s.col.A < 255 {
						valStr = fmt.Sprintf("%s · %d%%", valStr, int(float32(s.col.A)*100/255+0.5))
					}
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%s · %s", s.role, valStr).
						Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			}
		})

		// 明暗双主题并置对比条（演示 ui.Themed 局部切换）
		ui.Row().Style(style.Wrap(true), style.Gap(12), style.Margin(6, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, pair := range []struct {
				label string
				th    *ui.Theme
			}{
				{m.LabFoundLightBase(), lightTheme},
				{m.LabFoundDarkBase(), darkTheme},
			} {
				ptk := kitTokensFor(pair.th, kitPrefs().HighContrast)
				// TODO(mygo 1.0): .Background(ptk.Canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(ptk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Themed(pair.th).Key("dual-"+pair.label).Style(style.Grow(1), style.Basis(260), style.Padding(14), style.Radius(radiusMD), style.Background(ptk.Canvas), style.BorderWidth(1), style.BorderColor(ptk.Border)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
							// TODO(mygo 1.0): .TextColor(ptk.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(pair.label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(ptk.Ink))
							// TODO(mygo 1.0): .TextColor(ptk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(m.LabFoundMonoHint()).Style(style.FontSize(fontSmall), style.TextColor(ptk.InkMuted))
						})
						// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
						kitButton(m.LabFoundPrimaryAction(), kitButtonOpts{
							Variant: btnPrimary,
							Size:    sizeSM,
						}).OnClick(func() { l.logEvent(pair.label) })
					})
				})
			}
		})
	})

	// 2. 五档排版标尺
	l.labSpecimen(m.LabFoundTypography(), "Space Grotesk + Noto Sans SC", func() {
		sample := l.copy(
			"阅读进度同步与离线书架 · Chapter 128",
			"跨设备阅读进度同步、液态玻璃折射材质与高清封面缓存管理 · Vol.14 Ch.128",
			"超长标题截断检验：这是一个用来测试单行省略、中英混排字偶距以及等宽数字对齐的极端长度作品标题 2026-12-04 128/240",
			"Reading Progress Sync & Offline Library · Chapter 128 / 240",
		)
		tiers := []struct {
			token, spec string
			size        float32
			weight      int
		}{
			{"fontPage", "30 DIP · Bold", fontPage, 700},
			{"fontHead", "20 DIP · SemiBold", fontHead, 600},
			{"fontTitle", "16 DIP · SemiBold", fontTitle, 600},
			{"fontBody", "14 DIP · Regular", fontBody, 400},
			{"fontSmall", "12 DIP · Muted · tnum", fontSmall, 400},
		}
		ui.Column().Style(style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, tr := range tiers {
				ui.Row().Style(style.Gap(14), style.Align(style.Baseline)).Children(func() {
					ui.Column().Style(style.Width(156), style.NoShrink(true), style.Gap(1)).Children(func() {
						ui.Text(tr.token).Style(style.FontSize(fontBody), style.FontWeight(600))
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr.spec).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"))
					})
					var tx ui.Element
					switch tr.token {
					case "fontPage":
						tx = ui.Text(sample).Style(style.FontSize(fontPage), style.FontWeight(700))
					case "fontHead":
						tx = ui.Text(sample).Style(style.FontSize(fontHead), style.FontWeight(600))
					case "fontTitle":
						tx = ui.Text(sample).Style(style.FontSize(fontTitle), style.FontWeight(600))
					case "fontBody":
						tx = ui.Text(sample).Style(style.FontSize(fontBody))
					default:
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						tx = ui.Text(sample).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"))
					}
					tx.SingleLine().Grow(1).MinWidth(0)
				})
			}
		})
	})

	// 3. 间距标尺与同心圆角几何
	l.labSpecimen(m.LabFoundSpacing(), "innerR = outerR − inset", func() {
		ui.Row().Style(style.Wrap(true), style.Gap(24), style.Align(style.Start)).Children(func() {
			// 间距柱状标尺
			ui.Column().Style(style.Grow(1), style.Basis(280), style.Gap(8)).Children(func() {
				ui.Text(m.LabFoundSpaceScale()).Style(style.FontSize(fontBody), style.FontWeight(600))
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, sp := range []struct {
					name string
					px   float32
				}{
					{"space1 · 4", space1},
					{"space2 · 8", space2},
					{"space3 · 12", space3},
					{"space4 · 16", space4},
					{"space5 · 20", space5},
					{"space6 · 24", space6},
					{"space8 · 32", space8},
				} {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(sp.name).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(88))
						// TODO(mygo 1.0): .Width(sp.px * 4) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Background(tk.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(sp.px*4), style.Height(10), style.Radius(5), style.Background(tk.Accent))
					})
				}
			})

			// 同心圆角嵌套示意（24 -> pad 12 -> 12 与 44 -> pad 4 -> 36）
			ui.Column().Style(style.Grow(1), style.Basis(300), style.Gap(10)).Children(func() {
				ui.Text(m.LabFoundConcentric()).Style(style.FontSize(fontBody), style.FontWeight(600))
				ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Wrap(true)).Children(func() {
					// 面板外 24 + 内边距 12 -> 子项圆角 12
					// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Size(136, 92).Style(style.Padding(menuPad), style.Radius(menuR), style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Border)).
						Children(func() {
							// TODO(mygo 1.0): .Background(tk.SurfaceElevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .Border(tk.BorderStrong) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(menuItemR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceElevated), style.BorderWidth(1), style.BorderColor(tk.BorderStrong)).
								Children(func() {
									ui.Text("R24 → R12").Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
								})
						})
					// 顶条高 44 (R22) + 内边距 4 -> 按钮高 36 (R18)
					// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(style.Height(barH), style.Padding(barPad), style.Gap(6), style.Radius(capsR), style.Align(style.Center), style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Border)).Children(func() {
						// TODO(mygo 1.0): .Background(tk.SurfaceElevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Border(tk.BorderStrong) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Height(barBtn), style.Padding(0, 14), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceElevated), style.BorderWidth(1), style.BorderColor(tk.BorderStrong)).Children(func() {
							ui.Text("H44 → H36").Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
						})
						// TODO(mygo 1.0): .Background(tk.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Size(barBtn, barBtn).Style(style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.Accent)).Children(func() {
							// TODO(mygo 1.0): .TextColor(tk.InkOnAccent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Icon(iconLabSparkles).Size(14, 14).Style(style.TextColor(tk.InkOnAccent))
						})
					})
				})
			})
		})
	})

	// 4. 液态玻璃材质舞台 + 实时调参面板
	l.labSpecimen(m.LabFoundGlass(), "Snell Refraction · 4.5:1 Adaptive Ink", func() {
		glassPreview()
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			label := m.LabFoundTunerOpen()
			if l.showGlassTuner {
				label = m.LabFoundTunerClose()
			}
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(label, kitButtonOpts{
				Variant: btnSecondary,
				Size:    sizeSM,
				Icon:    iconLabTune,
			}).OnClick(func() {
				l.showGlassTuner = !l.showGlassTuner
				l.logEvent(label)
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabFoundTunerReset(), kitButtonOpts{
				Variant: btnGhost,
				Size:    sizeSM,
			}).OnClick(func() {
				dark := c.Theme().Dark
				setGlassTuning(dark, glassDefaults(dark))
				l.logEvent(m.LabFoundTunerReset())
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if l.showGlassTuner {
			dark := c.Theme().Dark
			cur := glassTuned[b2i(dark)]
			ui.Column().Style(style.Gap(4), style.Margin(4, 0, 0, 0)).Children(func() {
				for _, gp := range glassParams {
					f := gp.field(&cur)
					v := float64(*f)
					shown := v
					if gp.format == "%.0f%%" {
						shown = v * 100
					}
					ui.Row().Style(style.Height(34), style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Text(gp.id).Style(style.FontSize(fontSmall), style.FontWeight(500), style.Width(120))
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf(gp.format, shown).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(44), style.TextAlign(style.End))
						// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if slider(&v, gp.min, gp.max).Step(gp.step).Style(style.Width(240)).Label(gp.id).Changed() {
							*f = float32(v)
							setGlassTuning(dark, cur)
						}
					})
				}
			})
		}
	})
}
