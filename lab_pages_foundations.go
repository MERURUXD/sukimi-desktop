package main

import (
	"fmt"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (l *labState) foundationsPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())

	// 1. 语义色彩与表面层次
	l.labSpecimen(c, m.LabFoundColors(), "Semantic Tokens · ≥ 4.5:1", func() {
		swatches := []struct {
			name, role string
			col        ui.Color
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
		ui.Row(c).Wrap().Gap(10).Children(func() {
			for _, s := range swatches {
				ui.Column(c).Width(124).Gap(6).Children(func() {
					box := ui.Box(c).Height(44).Radius(radiusMD).Background(s.col)
					if s.border {
						box.Border(1, tk.Border)
					}
					ui.Text(c, s.name).FontSize(fontBody).FontWeight(600).SingleLine()
					valStr := fmt.Sprintf("#%02x%02x%02x", s.col.R, s.col.G, s.col.B)
					if s.col.A < 255 {
						valStr = fmt.Sprintf("%s · %d%%", valStr, int(float32(s.col.A)*100/255+0.5))
					}
					ui.Text(c, fmt.Sprintf("%s · %s", s.role, valStr)).
						FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
				})
			}
		})

		// 明暗双主题并置对比条（演示 ui.Themed 局部切换）
		ui.Row(c).Wrap().Gap(12).Margin(6, 0, 0, 0).Children(func() {
			for _, pair := range []struct {
				label string
				th    *ui.Theme
			}{
				{m.LabFoundLightBase(), lightTheme},
				{m.LabFoundDarkBase(), darkTheme},
			} {
				ptk := kitTokensFor(pair.th, kitPrefs(c).HighContrast)
				ui.Themed(c.Key("dual-"+pair.label), pair.th).Grow(1).Basis(260).Padding(14).Radius(radiusMD).
					Background(ptk.Canvas).Border(1, ptk.Border).Children(func() {
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).Gap(2).Children(func() {
							ui.Text(c, pair.label).FontSize(fontBody).FontWeight(600).TextColor(ptk.Ink)
							ui.Text(c, m.LabFoundMonoHint()).FontSize(fontSmall).TextColor(ptk.InkMuted)
						})
						kitButton(c.Key("dual-btn-"+pair.label), m.LabFoundPrimaryAction(), kitButtonOpts{
							Variant: btnPrimary,
							Size:    sizeSM,
						}).OnClick(func() { l.logEvent(pair.label) })
					})
				})
			}
		})
	})

	// 2. 五档排版标尺
	l.labSpecimen(c, m.LabFoundTypography(), "Space Grotesk + Noto Sans SC", func() {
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
		ui.Column(c).Gap(10).Children(func() {
			for _, tr := range tiers {
				ui.Row(c).Gap(14).AlignItems(ui.Baseline).Children(func() {
					ui.Column(c).Width(156).Shrink(0).Gap(1).Children(func() {
						ui.Text(c, tr.token).FontSize(fontBody).FontWeight(600)
						ui.Text(c, tr.spec).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum")
					})
					var tx ui.Element
					switch tr.token {
					case "fontPage":
						tx = ui.Text(c, sample).FontSize(fontPage).FontWeight(700)
					case "fontHead":
						tx = ui.Text(c, sample).FontSize(fontHead).FontWeight(600)
					case "fontTitle":
						tx = ui.Text(c, sample).FontSize(fontTitle).FontWeight(600)
					case "fontBody":
						tx = ui.Text(c, sample).FontSize(fontBody)
					default:
						tx = ui.Text(c, sample).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum")
					}
					tx.SingleLine().Grow(1).MinWidth(0)
				})
			}
		})
	})

	// 3. 间距标尺与同心圆角几何
	l.labSpecimen(c, m.LabFoundSpacing(), "innerR = outerR − inset", func() {
		ui.Row(c).Wrap().Gap(24).AlignItems(ui.Start).Children(func() {
			// 间距柱状标尺
			ui.Column(c).Grow(1).Basis(280).Gap(8).Children(func() {
				ui.Text(c, m.LabFoundSpaceScale()).FontSize(fontBody).FontWeight(600)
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
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, sp.name).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(88)
						ui.Box(c).Width(sp.px * 4).Height(10).Radius(5).Background(tk.Accent)
					})
				}
			})

			// 同心圆角嵌套示意（24 -> pad 12 -> 12 与 44 -> pad 4 -> 36）
			ui.Column(c).Grow(1).Basis(300).Gap(10).Children(func() {
				ui.Text(c, m.LabFoundConcentric()).FontSize(fontBody).FontWeight(600)
				ui.Row(c).Gap(16).AlignItems(ui.Center).Wrap().Children(func() {
					// 面板外 24 + 内边距 12 -> 子项圆角 12
					ui.Box(c).Size(136, 92).Padding(menuPad).Radius(menuR).Background(tk.SurfaceSubtle).Border(1, tk.Border).
						Children(func() {
							ui.Box(c).Fill().Radius(menuItemR).Center().Background(tk.SurfaceElevated).Border(1, tk.BorderStrong).
								Children(func() {
									ui.Text(c, "R24 → R12").FontSize(fontSmall).FontWeight(600).FontFeatures("tnum")
								})
						})
					// 顶条高 44 (R22) + 内边距 4 -> 按钮高 36 (R18)
					ui.Row(c).Height(barH).Padding(barPad).Gap(6).Radius(capsR).AlignItems(ui.Center).
						Background(tk.SurfaceSubtle).Border(1, tk.Border).Children(func() {
						ui.Box(c).Height(barBtn).Padding(0, 14).Radius(ctrlR).Center().
							Background(tk.SurfaceElevated).Border(1, tk.BorderStrong).Children(func() {
							ui.Text(c, "H44 → H36").FontSize(fontSmall).FontWeight(600).FontFeatures("tnum")
						})
						ui.Box(c).Size(barBtn, barBtn).Radius(ctrlR).Center().
							Background(tk.Accent).Children(func() {
							ui.Icon(c, iconLabSparkles).Size(14, 14).TextColor(tk.InkOnAccent)
						})
					})
				})
			})
		})
	})

	// 4. 液态玻璃材质舞台 + 实时调参面板
	l.labSpecimen(c, m.LabFoundGlass(), "Snell Refraction · 4.5:1 Adaptive Ink", func() {
		glassPreview(c)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			label := m.LabFoundTunerOpen()
			if l.showGlassTuner {
				label = m.LabFoundTunerClose()
			}
			kitButton(c.Key("lab-tuner-toggle"), label, kitButtonOpts{
				Variant: btnSecondary,
				Size:    sizeSM,
				Icon:    iconLabTune,
			}).OnClick(func() {
				l.showGlassTuner = !l.showGlassTuner
				l.logEvent(label)
			})
			kitButton(c.Key("lab-tuner-reset"), m.LabFoundTunerReset(), kitButtonOpts{
				Variant: btnGhost,
				Size:    sizeSM,
			}).OnClick(func() {
				dark := c.Theme().Dark
				setGlassTuning(dark, glassDefaults(dark))
				l.logEvent(m.LabFoundTunerReset())
			})
		})
		if l.showGlassTuner {
			dark := c.Theme().Dark
			cur := glassTuned[b2i(dark)]
			ui.Column(c).Gap(4).Margin(4, 0, 0, 0).Children(func() {
				for _, gp := range glassParams {
					f := gp.field(&cur)
					v := float64(*f)
					shown := v
					if gp.format == "%.0f%%" {
						shown = v * 100
					}
					ui.Row(c).Height(34).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, gp.id).FontSize(fontSmall).FontWeight(500).Width(120)
						ui.Text(c, fmt.Sprintf(gp.format, shown)).FontSize(fontSmall).TextColor(tk.InkMuted).
							FontFeatures("tnum").Width(44).TextAlign(ui.End)
						if slider(c.Key("lab-gp-"+gp.id), &v, gp.min, gp.max).Step(gp.step).Width(240).Label(gp.id).Changed() {
							*f = float32(v)
							setGlassTuning(dark, cur)
						}
					})
				}
			})
		}
	})
}
