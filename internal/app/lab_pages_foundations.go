package app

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

	// 1. Semantic colors and surface hierarchy.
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
			for _, s := range swatches {
				ui.Column().Style(style.Width(124), style.Gap(6)).Children(func() {
					attrs := []style.Attr{style.Height(44), style.Radius(radiusMD), style.Background(s.col)}
					if s.border {
						attrs = append(attrs, style.BorderWidth(1), style.BorderColor(tk.Border))
					}
					ui.Box().Style(attrs...)
					ui.Text(s.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					valStr := fmt.Sprintf("#%02x%02x%02x", s.col.R, s.col.G, s.col.B)
					if s.col.A < 255 {
						valStr = fmt.Sprintf("%s · %d%%", valStr, int(float32(s.col.A)*100/255+0.5))
					}
					ui.Textf("%s · %s", s.role, valStr).
						Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			}
		})

		// Side-by-side light and dark treatments via local ui.Themed scope.
		ui.Row().Style(style.Wrap(true), style.Gap(12), style.Margin(6, 0, 0, 0)).Children(func() {
			for _, pair := range []struct {
				label string
				th    *ui.Theme
			}{
				{m.LabFoundLightBase(), lightTheme},
				{m.LabFoundDarkBase(), darkTheme},
			} {
				ptk := kitTokensFor(pair.th, kitPrefs().HighContrast)
				ui.Themed(pair.th).Key("dual-"+pair.label).Style(style.Grow(1), style.Basis(260), style.Padding(14), style.Radius(radiusMD), style.Background(ptk.Canvas), style.BorderWidth(1), style.BorderColor(ptk.Border)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
							ui.Text(pair.label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(ptk.Ink))
							ui.Text(m.LabFoundMonoHint()).Style(style.FontSize(fontSmall), style.TextColor(ptk.InkMuted))
						})
						kitButton(m.LabFoundPrimaryAction(), kitButtonOpts{
							Variant: btnPrimary,
							Size:    sizeSM,
						}).OnClick(act(func() { l.logEvent(pair.label) }))
					})
				})
			}
		})
	})

	// 2. Five-step type scale.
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
			for _, tr := range tiers {
				ui.Row().Style(style.Gap(14), style.Align(style.Baseline)).Children(func() {
					ui.Column().Style(style.Width(156), style.NoShrink(true), style.Gap(1)).Children(func() {
						ui.Text(tr.token).Style(style.FontSize(fontBody), style.FontWeight(600))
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
						tx = ui.Text(sample).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"))
					}
					tx.Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				})
			}
		})
	})

	// 3. Spacing scale and concentric corners.
	l.labSpecimen(m.LabFoundSpacing(), "innerR = outerR − inset", func() {
		ui.Row().Style(style.Wrap(true), style.Gap(24), style.Align(style.Start)).Children(func() {
			// Bar chart for spacing.
			ui.Column().Style(style.Grow(1), style.Basis(280), style.Gap(8)).Children(func() {
				ui.Text(m.LabFoundSpaceScale()).Style(style.FontSize(fontBody), style.FontWeight(600))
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
						ui.Text(sp.name).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(88))
						ui.Box().Style(style.Width(sp.px*4), style.Height(10), style.Radius(5), style.Background(tk.Accent))
					})
				}
			})

			// Concentric nesting: radius 24 minus inset 12 gives radius 12; height 44 minus two 4-unit insets gives height 36.
			ui.Column().Style(style.Grow(1), style.Basis(300), style.Gap(10)).Children(func() {
				ui.Text(m.LabFoundConcentric()).Style(style.FontSize(fontBody), style.FontWeight(600))
				ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Wrap(true)).Children(func() {
					// Panel radius 24 minus padding 12 gives a child radius of 12.
					ui.Box().Style(style.Width(136), style.Height(92), style.Padding(menuPad), style.Radius(menuR), style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Border)).
						Children(func() {
							ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(menuItemR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceElevated), style.BorderWidth(1), style.BorderColor(tk.BorderStrong)).
								Children(func() {
									ui.Text("R24 → R12").Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
								})
						})
					// A 44-DIP bar (R22) with a 4-DIP inset gives a 36-DIP button (R18).
					ui.Row().Style(style.Height(barH), style.Padding(barPad), style.Gap(6), style.Radius(capsR), style.Align(style.Center), style.Background(tk.SurfaceSubtle), style.BorderWidth(1), style.BorderColor(tk.Border)).Children(func() {
						ui.Box().Style(style.Height(barBtn), style.Padding(0, 14), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceElevated), style.BorderWidth(1), style.BorderColor(tk.BorderStrong)).Children(func() {
							ui.Text("H44 → H36").Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"))
						})
						ui.Box().Style(style.Width(barBtn), style.Height(barBtn), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.Accent)).Children(func() {
							ui.Icon(iconLabSparkles).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkOnAccent))
						})
					})
				})
			})
		})
	})

	l.labSpecimen(m.LabFoundGlass(), "Regular · Frost · Solid", glassPreview)
}

const glassPreviewW = 640

func glassPreview() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	stripes := []style.Color{
		style.RGB(236, 92, 112), style.RGB(28, 28, 34), style.RGB(250, 214, 92), style.RGB(72, 132, 230),
		style.RGB(245, 245, 245), style.RGB(56, 178, 140), style.RGB(150, 90, 210), style.RGB(30, 30, 30),
	}
	ui.Box().Style(style.Width(glassPreviewW), style.Height(176), style.Radius(12), style.Overflow(style.Clip), style.Margin(4, 0, 8, 0)).Label(m.SettingsGlassPreview()).Children(func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(120), style.Top(0), style.Width(glassPreviewW-120), style.Height(176)).Children(func() {
			for i := range 20 {
				ui.Box().Style(style.Width((glassPreviewW-120)/20), style.Height(176), style.Background(stripes[i%len(stripes)]))
			}
		})
		navGlass(ui.Row().Style(style.Position(style.Absolute), style.Left(16), style.Top(16), style.Padding(4), style.Gap(6), style.Radius(22), style.Align(style.Center), style.Width(glassPreviewW-32), style.Height(44))).
			Children(func() {
				ui.Text(m.SettingsGlassPreviewAll(45)).Style(style.FontSize(fontBody), style.FontWeight(600), style.Padding(0, 12))
				ui.Text(m.SettingsGlassPreviewFollowing(15)).Style(style.FontSize(fontBody), style.Padding(0, 12))
				ui.Box().Style(style.Grow(1))
				for _, item := range []struct {
					key, label string
					selected   bool
				}{
					{"sort", m.SettingsGlassPreviewSort(), false},
					{"filter", m.SettingsGlassFilter(), true},
				} {
					glassButton(ui.ButtonBase().Key("settings-glass-preview-"+item.key).Label(item.label).Style(style.Height(36), style.Padding(0, 14), style.Radius(18)), t, item.selected).
						Children(func() { glassText(item.label).Style(style.FontSize(fontBody), style.SingleLine(true)) })
				}
			})
		panelGlass(ui.Column().Style(style.Position(style.Absolute), style.Right(16), style.Bottom(16), style.Width(260), style.Padding(14, 16), style.Gap(4), style.Radius(sheetR))).
			Children(func() {
				ui.Text(m.SettingsGlassPreviewProgress()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
				ui.Text(m.SettingsGlassPreviewCaption()).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
	})
}
