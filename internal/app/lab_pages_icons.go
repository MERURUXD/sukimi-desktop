package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) iconsPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Dynamic(func() {
		epoch.Get()
		_ = l.iconSelected
		_ = l.iconSearch
		_ = l.iconVariant
		_ = l.iconStrokeIdx
		_ = l.iconSizeIdx
		_ = l.iconGridGuide
		_ = l.iconPlaySeq
		_ = l.iconSpotSeq
		_ = l.iconCtxQuery
		tk := kitTokens()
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
		selLabel := labIconLabel(m, selIcon.Name)
		selMotion := lineicon.NewMotion(selIcon, curStroke, curVariant)

		// 1. Line icon parameters and live controls.
		l.labSpecimen(m.LabIconsControls(), fmt.Sprintf("24×24 Grid · Stroke %g · %s", curStroke, curVariant), func() {
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
				row, _ := kitTextInput(&l.iconSearch, kitInputOpts{
					Placeholder: m.LabIconsSearchPlaceholder(),
					Label:       m.LabIconsSearchLabel(),
					Size:        sizeSM,
					Width:       240,
					Search:      true,
					Disabled:    off,
				})
				row.Style(s.NoShrink(true))
				ui.Spacer()
				kitButton(m.LabIconsPlayAll(), kitButtonOpts{
					Variant:  btnPrimary,
					Size:     sizeSM,
					Icon:     iconPlay,
					Disabled: off,
				}).OnClick(act(func() {
					l.iconPlaySeq++
					l.iconSpotSeq++
					l.logEvent("Icons → " + m.LabIconsPlayAll())
				}))
			})

			ui.Row().Style(s.Wrap(true), s.Gap(16), s.Align(s.Center)).Children(func() {
				// Variant selector.
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(m.LabIconsVariantLabel()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
					vLabels := []string{m.LabIconsVarOutline(), m.LabIconsVarLineDuo(), m.LabIconsVarFill(), m.LabIconsVarSolidTint()}
					capsuleTabsWith(&l.iconVariant, capsuleTabsOpts{Size: sizeSM}, vLabels...).OnChange(act(func() {
						l.iconSpotSeq++
						l.logEvent("Variant → " + vLabels[l.iconVariant])
					}))
				})
				// Stroke-width selector.
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(m.LabIconsStrokeLabel()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
					sLabels := []string{"1.5", "2.0", "2.25", "2.5"}
					capsuleTabsWith(&l.iconStrokeIdx, capsuleTabsOpts{Size: sizeSM}, sLabels...).OnChange(act(func() {
						l.iconSpotSeq++
						l.logEvent("Stroke → " + sLabels[l.iconStrokeIdx])
					}))
				})
				// Preview size selector.
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(m.LabIconsSizeLabel()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
					szLabels := []string{"16", "20", "24", "32"}
					capsuleTabsWith(&l.iconSizeIdx, capsuleTabsOpts{Size: sizeSM}, szLabels...).OnChange(act(func() {
						l.logEvent("Size → " + szLabels[l.iconSizeIdx] + " DIP")
					}))
				})
			})
		})

		// 2. Enlarged selection and four-variant and four-weight comparisons.
		spotSpec := fmt.Sprintf("%s · fx: %s · %.0fms", selIcon.Name, selIcon.PrimaryEffect(), selMotion.Duration())
		l.labSpecimen(m.LabIconsSpotlight(), spotSpec, func() {
			ui.Row().Style(s.Wrap(true), s.Gap(20), s.Align(s.Stretch)).Children(func() {
				// Enlarged preview stage on the left.
				stageAttrs := []s.Attr{s.Width(168), s.MinHeight(156), s.Padding(16), s.Radius(radiusMD), s.Background(tk.SurfaceSubtle), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)}
				if tk.HighContrast {
					stageAttrs = append(stageAttrs, s.BorderWidth(1), s.BorderColor(tk.Border))
				}
				stage := ui.ButtonBase().Key("icons-spot-stage").Label(m.LabIconsReplay()).Tooltip(m.LabIconsReplay()).Style(stageAttrs...)
				stageHov := ui.NewSignal(false)
				stage.OnHover(stageHov.Set)
				stage.Children(func() {
					ui.Column().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						canvas := ui.Box().Key("icons-spot-canvas").Style(s.Width(72), s.Height(72), s.Radius(radiusMD), s.Align(s.Center), s.Justify(s.Center), s.Background(tk.Surface), s.BorderWidth(1), s.BorderColor(tk.Border))
						if l.iconGridGuide {
							canvas.Draw(func(p *ui.Painter, r ui.Rect) {
								paintIconGridGuides(p, r, tk.Border)
							})
						}
						canvas.Children(func() {
							animLineIcon(selIcon, 48, curStroke, curVariant, iconAnimOpts{
								Hovered: stageHov.Get,
								PlaySeq: live(func() uint64 { return l.iconSpotSeq }),
								Color:   tk.Ink,
								Bg:      tk.Surface,
							})
						})
						ui.Text(selLabel).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true))
						ui.Text(selIcon.Name).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
					})
				})
				stage.OnClick(act(func() {
					l.iconSpotSeq++
					l.logEvent("Replay → " + selIcon.Name)
				}))

				// Metadata and variant and stroke weight comparisons on the right.
				ui.Column().Style(s.Grow(1), s.Basis(360), s.Gap(14)).Children(func() {
					ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						kitBadge("fx: "+selIcon.PrimaryEffect(), toneAccent)
						modeTag := m.LabIconsOnceTag()
						if selMotion.Loops() {
							modeTag = m.LabIconsLoopTag()
						}
						kitBadge(modeTag, toneNeutral)
						kitBadge(fmt.Sprintf("%.0fms", selMotion.Duration()), toneNeutral)
						ui.Spacer()
						kitButton(m.LabIconsGridGuide(), kitButtonOpts{
							Variant: btnSecondary,
							Size:    sizeSM,
							On:      l.iconGridGuide,
						}).OnClick(act(func() { l.iconGridGuide = !l.iconGridGuide }))
						kitButton(m.LabIconsReplay(), kitButtonOpts{
							Variant: btnGlass,
							Size:    sizeSM,
							Icon:    iconRefresh,
						}).OnClick(act(func() {
							l.iconSpotSeq++
							l.logEvent("Replay → " + selIcon.Name)
						}))
					})

					// The four variants side by side.
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Text(m.LabIconsVariantsCompare()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
						vLabels := []string{m.LabIconsVarOutline(), m.LabIconsVarLineDuo(), m.LabIconsVarFill(), m.LabIconsVarSolidTint()}
						ui.Row().Style(s.Wrap(true), s.Gap(10)).Children(func() {
							for i, v := range variants {
								tile := ui.ButtonBase().Key("spot-var-"+string(v)).Label(vLabels[i]).
									Style(s.Grow(1), s.Basis(104), s.Padding(10, 12), s.Radius(radiusMD), s.Background(pickColor(curVariant == v, tk.SurfaceSelected, tk.SurfaceSubtle)), s.Align(s.Center), s.Justify(s.Center))
								tileHov := ui.NewSignal(false)
								tile.OnHover(tileHov.Set)
								if curVariant == v || tk.HighContrast {
									tile.Style(s.BorderWidth(1), s.BorderColor(tk.Border))
								}
								tile.Children(func() {
									ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										animLineIcon(selIcon, 24, curStroke, v, iconAnimOpts{
											Hovered: tileHov.Get,
											PlaySeq: live(func() uint64 { return l.iconSpotSeq }),
											Color:   tk.Ink,
											Bg:      pickColor(curVariant == v, tk.SurfaceSelected, tk.SurfaceSubtle),
										})
										ui.Text(vLabels[i]).Style(s.FontSize(fontSmall), s.TextColor(tk.InkSecondary), s.SingleLine(true))
									})
								})
								idx := i
								tile.OnClick(act(func() {
									l.iconVariant = idx
									l.iconSpotSeq++
								}))
							}
						})
					})

					// The four stroke weights side by side.
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Text(m.LabIconsStrokesCompare()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
						sLabels := []string{"1.5 · 300", "2.0 · 400", "2.25 · 500", "2.5 · 600"}
						ui.Row().Style(s.Wrap(true), s.Gap(10)).Children(func() {
							for i, sw := range strokes {
								tile := ui.ButtonBase().Key(fmt.Sprintf("spot-sw-%d", i)).Label(sLabels[i]).
									Style(s.Grow(1), s.Basis(104), s.Padding(10, 12), s.Radius(radiusMD), s.Background(pickColor(l.iconStrokeIdx == i, tk.SurfaceSelected, tk.SurfaceSubtle)), s.Align(s.Center), s.Justify(s.Center))
								tileHov := ui.NewSignal(false)
								tile.OnHover(tileHov.Set)
								if l.iconStrokeIdx == i || tk.HighContrast {
									tile.Style(s.BorderWidth(1), s.BorderColor(tk.Border))
								}
								tile.Children(func() {
									ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										animLineIcon(selIcon, 24, sw, curVariant, iconAnimOpts{
											Hovered: tileHov.Get,
											PlaySeq: live(func() uint64 { return l.iconSpotSeq }),
											Color:   tk.Ink,
											Bg:      pickColor(l.iconStrokeIdx == i, tk.SurfaceSelected, tk.SurfaceSubtle),
										})
										ui.Text(sLabels[i]).Style(s.FontSize(fontSmall), s.TextColor(tk.InkSecondary), s.FontFeatures("tnum"), s.SingleLine(true))
									})
								})
								idx := i
								tile.OnClick(act(func() {
									l.iconStrokeIdx = idx
									l.iconSpotSeq++
								}))
							}
						})
					})
				})
			})
		})

		// 3. Animation interaction tests for buttons, icon buttons, window controls, and search.
		l.labSpecimen(m.LabIconsContexts(), "Buttons · Toolbars · Search · Window Chrome", func() {
			ui.Text(m.LabIconsCtxHint()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
				kitButton(m.LabCtrlStartReading(), kitButtonOpts{
					Variant: btnPrimary, Size: sizeMD, Icon: iconPlay, Disabled: off,
				}).OnClick(act(func() { l.logEvent("Context → Play") }))
				kitButton(m.LabNavFilter(), kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, Icon: iconFilter, TrailIcon: iconChevronsUpDown, Disabled: off,
				}).OnClick(act(func() { l.logEvent("Context → Filter") }))
				kitButton(m.LabCtrlRefresh(), kitButtonOpts{
					Variant: btnSecondary, Size: sizeMD, Icon: iconRefresh, Disabled: off,
				}).OnClick(act(func() { l.logEvent("Context → Sync") }))
				kitButton(m.LabCtrlDeleteItem(), kitButtonOpts{
					Variant: btnDanger, Size: sizeMD, Icon: iconTrash, Disabled: off,
				}).OnClick(act(func() { l.logEvent("Context → Trash") }))

				kitIconButton(labIconLabel(m, "book-open"), iconBookOpen, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
					OnClick(act(func() { l.logEvent("Context → Book Open") }))
				kitIconButton(labIconLabel(m, "globe"), iconGlobe, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
					OnClick(act(func() { l.logEvent("Context → Globe") }))
				kitIconButton(labIconLabel(m, "shuffle"), iconShuffle, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
					OnClick(act(func() { l.logEvent("Context → Shuffle") }))
				kitIconButton(labIconLabel(m, "sliders"), iconSettings2, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
					OnClick(act(func() { l.logEvent("Context → Sliders") }))

				row, _ := kitTextInput(&l.iconCtxQuery, kitInputOpts{
					Placeholder: m.CommonSearch(),
					Label:       m.CommonSearch(),
					Size:        sizeSM,
					Width:       180,
					Search:      true,
					Disabled:    off,
				})
				row.Style(s.NoShrink(true))
			})
		})

		// 4. Icon gallery grouped by application scenario.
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
			case "shelf":
				return m.LabIconsGroupShelf()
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
					label := labIconLabel(m, ic.Name)
					hay := strings.ToLower(ic.Name + " " + label + " " + ic.ZH + " " + ic.PrimaryEffect() + " " + ic.Category)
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

			l.labSpecimen(groupTitle(grp.id), m.LabIconsCount(strconv.Itoa(len(matched))), func() {
				ui.Row().Style(s.Wrap(true), s.Gap(10)).Children(func() {
					for _, ic := range matched {
						selected := ic.Name == l.iconSelected
						label := labIconLabel(m, ic.Name)
						tileBg := tk.SurfaceSubtle
						if selected {
							tileBg = tk.SurfaceSelected
						}
						tile := ui.ButtonBase().Key("icon-tile-"+ic.Name).Label(label+" "+ic.Name).Tooltip(label+" · "+ic.Name+" ("+ic.PrimaryEffect()+")").
							Style(s.Width(116), s.Height(96), s.Padding(10, 8), s.Radius(radiusMD), s.Background(tileBg), s.Align(s.Center), s.Justify(s.Center))
						tileHov := ui.NewSignal(false)
						tile.OnHover(tileHov.Set)
						// hover via style.Hover on tile creation
						if selected || tk.HighContrast {
							tile.Style(s.BorderWidth(1), s.BorderColor(tk.Border))
						}
						tile.Children(func() {
							ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Box().Style(s.Width(36), s.Height(36), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									animLineIcon(ic, curSize, curStroke, curVariant, iconAnimOpts{
										Hovered: tileHov.Get,
										PlaySeq: live(func() uint64 { return l.iconPlaySeq }),
										Color:   tk.Ink,
										Bg:      tileBg,
									})
								})
								ui.Text(label).Style(s.FontSize(fontSmall), s.FontWeight(s.Weight(pickWeight(selected, 600, 500))), s.SingleLine(true), s.MaxWidth(100))
								ui.Text(ic.Name).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true), s.MaxWidth(100))
							})
						})
						name, displayName := ic.Name, label
						tile.OnClick(act(func() {
							l.iconSelected = name
							l.iconSpotSeq++
							l.logEvent("Icon → " + displayName + " (" + name + ")")
						}))
					}
				})
			})
		}

		if totalMatched == 0 {
			l.labSpecimen(m.LabIconsEmpty(), "", func() {
				ui.Text(m.LabIconsEmpty()).Style(s.FontSize(fontBody), s.TextColor(tk.InkMuted))
			})
		}
	})
}

func pickColor(cond bool, a, b s.Color) s.Color {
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

// labIconLabel localizes the display names of all icons through the message catalog.
// Show the technical identifier separately as ic.Name.
func labIconLabel(m locales.Messages, name string) string {
	switch name {
	case "archive":
		return m.LabIconNameArchive()
	case "archive-restore":
		return m.LabIconNameArchiveRestore()
	case "arrow-down":
		return m.LabIconNameArrowDown()
	case "arrow-left-right":
		return m.LabIconNameArrowLeftRight()
	case "arrow-right":
		return m.LabIconNameArrowRight()
	case "arrow-up":
		return m.LabIconNameArrowUp()
	case "arrow-up-right":
		return m.LabIconNameArrowUpRight()
	case "bell":
		return m.LabIconNameBell()
	case "book":
		return m.LabIconNameBook()
	case "book-check":
		return m.LabIconNameBookCheck()
	case "book-open":
		return m.LabIconNameBookOpen()
	case "bookmark":
		return m.LabIconNameBookmark()
	case "chart-bar":
		return m.LabIconNameChartBar()
	case "check":
		return m.LabIconNameCheck()
	case "check-check":
		return m.LabIconNameCheckCheck()
	case "chevron-down":
		return m.LabIconNameChevronDown()
	case "chevron-left":
		return m.LabIconNameChevronLeft()
	case "chevron-right":
		return m.LabIconNameChevronRight()
	case "chevron-up":
		return m.LabIconNameChevronUp()
	case "chevrons-up-down":
		return m.LabIconNameChevronsUpDown()
	case "circle":
		return m.LabIconNameCircle()
	case "circle-check":
		return m.LabIconNameCircleCheck()
	case "circle-alert":
		return m.LabIconNameCircleAlert()
	case "info":
		return m.LabIconNameInfo()
	case "clock-check":
		return m.LabIconNameClockCheck()
	case "clock-plus":
		return m.LabIconNameClockPlus()
	case "compass":
		return m.LabIconNameCompass()
	case "copy":
		return m.LabIconNameCopy()
	case "download":
		return m.LabIconNameDownload()
	case "external-link":
		return m.LabIconNameExternalLink()
	case "eye":
		return m.LabIconNameEye()
	case "eye-off":
		return m.LabIconNameEyeOff()
	case "file-plus":
		return m.LabIconNameFilePlus()
	case "filter":
		return m.LabIconNameFilter()
	case "folder-output":
		return m.LabIconNameFolderOutput()
	case "folders":
		return m.LabIconNameFolders()
	case "gallery-vertical":
		return m.LabIconNameGalleryVertical()
	case "globe":
		return m.LabIconNameGlobe()
	case "hard-drive-download":
		return m.LabIconNameHardDriveDownload()
	case "history":
		return m.LabIconNameHistory()
	case "home":
		return m.LabIconNameHome()
	case "layers":
		return m.LabIconNameLayers()
	case "layout-grid":
		return m.LabIconNameLayoutGrid()
	case "layout-template":
		return m.LabIconNameLayoutTemplate()
	case "library":
		return m.LabIconNameLibrary()
	case "library-plus":
		return m.LabIconNameLibraryPlus()
	case "link":
		return m.LabIconNameLink()
	case "list":
		return m.LabIconNameList()
	case "list-checks":
		return m.LabIconNameListChecks()
	case "loader":
		return m.LabIconNameLoader()
	case "maximize":
		return m.LabIconNameMaximize()
	case "minus":
		return m.LabIconNameMinus()
	case "more-horizontal":
		return m.LabIconNameMoreHorizontal()
	case "palette":
		return m.LabIconNamePalette()
	case "pencil":
		return m.LabIconNamePencil()
	case "pencil-line":
		return m.LabIconNamePencilLine()
	case "pin":
		return m.LabIconNamePin()
	case "play":
		return m.LabIconNamePlay()
	case "plus":
		return m.LabIconNamePlus()
	case "rectangle-vertical":
		return m.LabIconNameRectangleVertical()
	case "search":
		return m.LabIconNameSearch()
	case "server":
		return m.LabIconNameServer()
	case "settings":
		return m.LabIconNameSettings()
	case "shapes":
		return m.LabIconNameShapes()
	case "shuffle":
		return m.LabIconNameShuffle()
	case "sliders":
		return m.LabIconNameSliders()
	case "sliders-vertical":
		return m.LabIconNameSlidersVertical()
	case "sort-asc":
		return m.LabIconNameSortAsc()
	case "sort-desc":
		return m.LabIconNameSortDesc()
	case "sparkles":
		return m.LabIconNameSparkles()
	case "square":
		return m.LabIconNameSquare()
	case "star":
		return m.LabIconNameStar()
	case "sync":
		return m.LabIconNameSync()
	case "trash":
		return m.LabIconNameTrash()
	case "upload":
		return m.LabIconNameUpload()
	case "window-restore":
		return m.LabIconNameWindowRestore()
	case "x":
		return m.LabIconNameX()
	case "x-small":
		return m.LabIconNameXSmall()
	case "heart":
		return m.LabIconNameHeart()
	case "hourglass":
		return m.LabIconNameHourglass()
	case "archive-x":
		return m.LabIconNameArchiveX()
	case "adult-content":
		return m.LabIconNameAdultContent()
	case "wand-sparkles":
		return m.LabIconNameWandSparkles()
	case "flame":
		return m.LabIconNameFlame()
	case "calendar-heart":
		return m.LabIconNameCalendarHeart()
	case "flag":
		return m.LabIconNameFlag()
	case "zap":
		return m.LabIconNameZap()
	case "trophy":
		return m.LabIconNameTrophy()
	case "gem":
		return m.LabIconNameGem()
	case "crown":
		return m.LabIconNameCrown()
	case "coffee":
		return m.LabIconNameCoffee()
	case "rocket":
		return m.LabIconNameRocket()
	case "gift":
		return m.LabIconNameGift()
	case "target":
		return m.LabIconNameTarget()
	case "feather":
		return m.LabIconNameFeather()
	case "ghost":
		return m.LabIconNameGhost()
	case "cat":
		return m.LabIconNameCat()
	case "music":
		return m.LabIconNameMusic()
	case "cake":
		return m.LabIconNameCake()
	case "umbrella":
		return m.LabIconNameUmbrella()
	case "snowflake":
		return m.LabIconNameSnowflake()
	case "film":
		return m.LabIconNameFilm()
	case "castle":
		return m.LabIconNameCastle()
	case "package":
		return m.LabIconNamePackage()
	case "mountain":
		return m.LabIconNameMountain()
	case "clover":
		return m.LabIconNameClover()
	default:
		return name
	}
}

// paintIconGridGuides draws Kubai Line's 24-by-24 guide, with a 2..22 live area and center lines.
func paintIconGridGuides(p *ui.Painter, r ui.Rect, col s.Color) {
	lineCol := col.Alpha(0.7)
	inset := r.W / 12 // Two units of margin in the 24-unit grid.
	inner := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
	p.Border(inner, lineCol, 1, 4)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	p.Line(r.X+4, cy, r.X+r.W-4, cy, 1, lineCol)
	p.Line(cx, r.Y+4, cx, r.Y+r.H-4, 1, lineCol)
}
