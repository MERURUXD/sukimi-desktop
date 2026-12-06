package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (l *labState) iconsPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	off := l.forceDisabled

	variants := lineicon.AllVariants
	strokes := lineicon.StrokePresets
	sizes := []float32{16, 20, 24, 32}

	curVariant := variants[min(max(l.iconVariant, 0), len(variants)-1)]
	curStroke := strokes[min(max(l.iconStrokeIdx, 0), len(strokes)-1)]
	curSize := sizes[min(max(l.iconSizeIdx, 0), len(sizes)-1)]

	if l.iconSelected == "" || lineicon.Get(l.iconSelected) == nil {
		l.iconSelected = "home"
	}
	selIcon := lineicon.MustGet(l.iconSelected)
	selMotion := lineicon.NewMotion(selIcon, curStroke, curVariant)

	// 1. 线性图标参数与实时演练控制台
	l.labSpecimen(c, m.LabIconsControls(), fmt.Sprintf("24×24 Grid · Stroke %g · %s", curStroke, curVariant), func() {
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			row, _ := kitTextInput(c.Key("icons-search"), &l.iconSearch, kitInputOpts{
				Placeholder: m.LabIconsSearchPlaceholder(),
				Label:       m.LabIconsSearchLabel(),
				Size:        sizeSM,
				Width:       240,
				Search:      true,
				Disabled:    off,
			})
			row.Shrink(0)
			ui.Spacer(c)
			kitButton(c.Key("icons-play-all"), m.LabIconsPlayAll(), kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sizeSM,
				Icon:     iconPlay,
				Disabled: off,
			}).OnClick(func() {
				l.iconPlaySeq++
				l.iconSpotSeq++
				l.logEvent("Icons → " + m.LabIconsPlayAll())
			})
		})

		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			// 变体切换
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabIconsVariantLabel()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
				vLabels := []string{m.LabIconsVarOutline(), m.LabIconsVarLineDuo(), m.LabIconsVarFill(), m.LabIconsVarSolidTint()}
				if capsuleTabsWith(c.Key("icons-var-tabs"), &l.iconVariant, capsuleTabsOpts{Size: sizeSM}, vLabels...).Changed() {
					l.iconSpotSeq++
					l.logEvent("Variant → " + vLabels[l.iconVariant])
				}
			})
			// 字重线宽切换
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabIconsStrokeLabel()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
				sLabels := []string{"1.5", "2.0", "2.25", "2.5"}
				if capsuleTabsWith(c.Key("icons-stroke-tabs"), &l.iconStrokeIdx, capsuleTabsOpts{Size: sizeSM}, sLabels...).Changed() {
					l.iconSpotSeq++
					l.logEvent("Stroke → " + sLabels[l.iconStrokeIdx])
				}
			})
			// 预览尺寸切换
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabIconsSizeLabel()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
				szLabels := []string{"16", "20", "24", "32"}
				if capsuleTabsWith(c.Key("icons-size-tabs"), &l.iconSizeIdx, capsuleTabsOpts{Size: sizeSM}, szLabels...).Changed() {
					l.logEvent("Size → " + szLabels[l.iconSizeIdx] + " DIP")
				}
			})
		})
	})

	// 2. 选中图标放大检视 + 四变体与四档线宽对照
	spotSpec := fmt.Sprintf("%s · fx: %s · %.0fms", selIcon.Name, selIcon.PrimaryEffect(), selMotion.Duration())
	l.labSpecimen(c, m.LabIconsSpotlight(), spotSpec, func() {
		ui.Row(c).Wrap().Gap(20).AlignItems(ui.Stretch).Children(func() {
			// 左侧放大舞台
			stage := ui.ButtonBase(c.Key("icons-spot-stage")).Label(m.LabIconsReplay()).Tooltip(m.LabIconsReplay()).
				Width(168).MinHeight(156).Padding(16).Radius(radiusMD).Background(tk.SurfaceSubtle).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
			if tk.HighContrast {
				stage.Border(1, tk.Border)
			}
			stage.Children(func() {
				ui.Column(c).Gap(10).AlignItems(ui.Center).Children(func() {
					canvas := ui.Box(c.Key("icons-spot-canvas")).Size(72, 72).Radius(radiusMD).Center().Background(tk.Surface).Border(1, tk.Border)
					if l.iconGridGuide {
						canvas.Draw(func(p *ui.Painter, r ui.Rect) {
							paintIconGridGuides(p, r, tk.Border)
						})
					}
					canvas.Children(func() {
						animLineIcon(c.Key("icons-spot-glyph"), selIcon, 48, curStroke, curVariant, iconAnimOpts{
							Hovered: stage.Hovered(),
							PlaySeq: l.iconSpotSeq,
							Color:   tk.Ink,
							Bg:      tk.Surface,
						})
					})
					ui.Text(c, selIcon.ZH).FontSize(fontBody).FontWeight(600).SingleLine()
					ui.Text(c, selIcon.Name).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
				})
			})
			stage.OnClick(func() {
				l.iconSpotSeq++
				l.logEvent("Replay → " + selIcon.Name)
			})

			// 右侧：元信息 + 四变体对照 + 四档字重对照
			ui.Column(c).Grow(1).Basis(360).Gap(14).Children(func() {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					kitBadge(c, "fx: "+selIcon.PrimaryEffect(), toneAccent)
					modeTag := m.LabIconsOnceTag()
					if selMotion.Loops() {
						modeTag = m.LabIconsLoopTag()
					}
					kitBadge(c, modeTag, toneNeutral)
					kitBadge(c, fmt.Sprintf("%.0fms", selMotion.Duration()), toneNeutral)
					ui.Spacer(c)
					kitButton(c.Key("icons-spot-grid"), m.LabIconsGridGuide(), kitButtonOpts{
						Variant: btnSecondary,
						Size:    sizeSM,
						On:      l.iconGridGuide,
					}).OnClick(func() { l.iconGridGuide = !l.iconGridGuide })
					kitButton(c.Key("icons-spot-replay"), m.LabIconsReplay(), kitButtonOpts{
						Variant: btnGlass,
						Size:    sizeSM,
						Icon:    iconRefresh,
					}).OnClick(func() {
						l.iconSpotSeq++
						l.logEvent("Replay → " + selIcon.Name)
					})
				})

				// 四种变体并排对照
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, m.LabIconsVariantsCompare()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					vLabels := []string{m.LabIconsVarOutline(), m.LabIconsVarLineDuo(), m.LabIconsVarFill(), m.LabIconsVarSolidTint()}
					ui.Row(c).Wrap().Gap(10).Children(func() {
						for i, v := range variants {
							tile := ui.ButtonBase(c.Key("spot-var-"+string(v))).Label(vLabels[i]).
								Grow(1).Basis(104).Padding(10, 12).Radius(radiusMD).
								Background(pickColor(curVariant == v, tk.SurfaceSelected, tk.SurfaceSubtle)).
								AlignItems(ui.Center).Justify(ui.Center)
							if curVariant == v || tk.HighContrast {
								tile.Border(1, tk.Border)
							}
							tile.Children(func() {
								ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
									animLineIcon(c.Key("spot-var-ic"), selIcon, 24, curStroke, v, iconAnimOpts{
										Hovered: tile.Hovered(),
										PlaySeq: l.iconSpotSeq,
										Color:   tk.Ink,
										Bg:      pickColor(curVariant == v, tk.SurfaceSelected, tk.SurfaceSubtle),
									})
									ui.Text(c, vLabels[i]).FontSize(fontSmall).TextColor(tk.InkSecondary).SingleLine()
								})
							})
							idx := i
							tile.OnClick(func() {
								l.iconVariant = idx
								l.iconSpotSeq++
							})
						}
					})
				})

				// 四档字重线宽并排对照
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, m.LabIconsStrokesCompare()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					sLabels := []string{"1.5 · 300", "2.0 · 400", "2.25 · 500", "2.5 · 600"}
					ui.Row(c).Wrap().Gap(10).Children(func() {
						for i, sw := range strokes {
							tile := ui.ButtonBase(c.Key(fmt.Sprintf("spot-sw-%d", i))).Label(sLabels[i]).
								Grow(1).Basis(104).Padding(10, 12).Radius(radiusMD).
								Background(pickColor(l.iconStrokeIdx == i, tk.SurfaceSelected, tk.SurfaceSubtle)).
								AlignItems(ui.Center).Justify(ui.Center)
							if l.iconStrokeIdx == i || tk.HighContrast {
								tile.Border(1, tk.Border)
							}
							tile.Children(func() {
								ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
									animLineIcon(c.Key("spot-sw-ic"), selIcon, 24, sw, curVariant, iconAnimOpts{
										Hovered: tile.Hovered(),
										PlaySeq: l.iconSpotSeq,
										Color:   tk.Ink,
										Bg:      pickColor(l.iconStrokeIdx == i, tk.SurfaceSelected, tk.SurfaceSubtle),
									})
									ui.Text(c, sLabels[i]).FontSize(fontSmall).TextColor(tk.InkSecondary).FontFeatures("tnum").SingleLine()
								})
							})
							idx := i
							tile.OnClick(func() {
								l.iconStrokeIdx = idx
								l.iconSpotSeq++
							})
						}
					})
				})
			})
		})
	})

	// 3. 动效扩展范围场景实测（按钮 / 图标钮 / 窗口按钮 / 搜索框）
	l.labSpecimen(c, m.LabIconsContexts(), "Buttons · Toolbars · Search · Window Chrome", func() {
		ui.Text(c, m.LabIconsCtxHint()).FontSize(fontSmall).TextColor(tk.InkMuted).Wrap()
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("icons-ctx-read"), m.LabCtrlStartReading(), kitButtonOpts{
				Variant: btnPrimary, Size: sizeMD, Icon: iconPlay, Disabled: off,
			}).OnClick(func() { l.logEvent("Context → Play") })
			kitButton(c.Key("icons-ctx-filter"), m.LabNavFilter(), kitButtonOpts{
				Variant: btnGlass, Size: sizeMD, Icon: iconFilter, TrailIcon: iconChevronsUpDown, Disabled: off,
			}).OnClick(func() { l.logEvent("Context → Filter") })
			kitButton(c.Key("icons-ctx-sync"), m.LabCtrlRefresh(), kitButtonOpts{
				Variant: btnSecondary, Size: sizeMD, Icon: iconRefresh, Disabled: off,
			}).OnClick(func() { l.logEvent("Context → Sync") })
			kitButton(c.Key("icons-ctx-trash"), m.LabCtrlDeleteItem(), kitButtonOpts{
				Variant: btnDanger, Size: sizeMD, Icon: iconTrash, Disabled: off,
			}).OnClick(func() { l.logEvent("Context → Trash") })

			kitIconButton(c.Key("icons-ctx-book"), "Book Open", iconBookOpen, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("Context → Book Open") })
			kitIconButton(c.Key("icons-ctx-globe"), "Globe", iconGlobe, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("Context → Globe") })
			kitIconButton(c.Key("icons-ctx-shuffle"), "Shuffle", iconShuffle, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("Context → Shuffle") })
			kitIconButton(c.Key("icons-ctx-sliders"), "Sliders", iconSettings2, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("Context → Sliders") })

			row, _ := kitTextInput(c.Key("icons-ctx-search"), &l.iconCtxQuery, kitInputOpts{
				Placeholder: m.CommonSearch(),
				Label:       m.CommonSearch(),
				Size:        sizeSM,
				Width:       180,
				Search:      true,
				Disabled:    off,
			})
			row.Shrink(0)
		})
	})

	// 4. 按业务场景分组的全量图标墙
	q := strings.ToLower(strings.TrimSpace(l.iconSearch))
	groupTitle := func(id string) string {
		switch id {
		case "nav":
			return m.LabIconsGroupNav()
		case "direction":
			return m.LabIconsGroupDirection()
		case "reading":
			return m.LabIconsGroupReading()
		case "actions":
			return m.LabIconsGroupActions()
		case "lab":
			return m.LabIconsGroupLab()
		default:
			return id
		}
	}

	totalMatched := 0
	for _, grp := range appIconGroups {
		var matched []*lineicon.Icon
		for _, name := range grp.icons {
			ic := lineicon.Get(name)
			if ic == nil {
				continue
			}
			if q != "" {
				hay := strings.ToLower(ic.Name + " " + ic.ZH + " " + ic.PrimaryEffect() + " " + ic.Category)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			matched = append(matched, ic)
		}
		if len(matched) == 0 {
			continue
		}
		totalMatched += len(matched)

		l.labSpecimen(c, groupTitle(grp.id), m.LabIconsCount(strconv.Itoa(len(matched))), func() {
			ui.Row(c).Wrap().Gap(10).Children(func() {
				for _, ic := range matched {
					selected := ic.Name == l.iconSelected
					tileBg := tk.SurfaceSubtle
					if selected {
						tileBg = tk.SurfaceSelected
					}
					tile := ui.ButtonBase(c.Key("icon-tile-"+ic.Name)).Label(ic.ZH+" "+ic.Name).Tooltip(ic.ZH+" · "+ic.Name+" ("+ic.PrimaryEffect()+")").
						Width(116).Height(96).Padding(10, 8).Radius(radiusMD).Background(tileBg).
						AlignItems(ui.Center).Justify(ui.Center)
					if !selected && tile.Hovered() {
						tile.Background(tk.SurfaceHover)
					}
					if selected || tk.HighContrast {
						tile.Border(1, tk.Border)
					}
					tile.Children(func() {
						ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(36, 36).Center().Children(func() {
								animLineIcon(c.Key("tile-glyph"), ic, curSize, curStroke, curVariant, iconAnimOpts{
									Hovered: tile.Hovered(),
									PlaySeq: l.iconPlaySeq,
									Color:   tk.Ink,
									Bg:      tileBg,
								})
							})
							ui.Text(c, ic.ZH).FontSize(fontSmall).FontWeight(pickWeight(selected, 600, 500)).SingleLine().MaxWidth(100)
							ui.Text(c, ic.Name).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine().MaxWidth(100)
						})
					})
					name, zhName := ic.Name, ic.ZH
					tile.OnClick(func() {
						l.iconSelected = name
						l.iconSpotSeq++
						l.logEvent("Icon → " + zhName + " (" + name + ")")
					})
				}
			})
		})
	}

	if totalMatched == 0 {
		l.labSpecimen(c, m.LabIconsEmpty(), "", func() {
			ui.Text(c, m.LabIconsEmpty()).FontSize(fontBody).TextColor(tk.InkMuted)
		})
	}
}

func pickColor(cond bool, a, b ui.Color) ui.Color {
	if cond {
		return a
	}
	return b
}

func pickWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

// paintIconGridGuides 在放大舞台上画出 Kubai Line 的 24×24 参考框（2..22 可用区与十字中线）。
func paintIconGridGuides(p *ui.Painter, r ui.Rect, col ui.Color) {
	lineCol := col.Alpha(0.7)
	inset := r.W / 12 // 2/24 可用区边距
	inner := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
	p.Stroke(inner, lineCol, 4, 1)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	p.Line(r.X+4, cy, r.X+r.W-4, cy, 1, lineCol)
	p.Line(cx, r.Y+4, cx, r.Y+r.H-4, 1, lineCol)
}
