package main

import (
	"fmt"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (l *labState) navigationPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 浮动玻璃顶栏（同心圆角 H44 -> H36）
	l.labSpecimen(c, m.LabNavToolbar(), "barH 44 · barPad 4 · ctrlH 36 · Concentric Capsule", func() {
		navGlass(ui.Row(c.Key("nav-demo-toolbar")).Height(barH).Padding(barPad - 1).Gap(8).Radius(capsR).AlignItems(ui.Center)).
			Children(func() {
				tabLabels := []string{
					l.copy("全部", "全部书库", "全部收藏与连载书库作品", "All"),
					l.copy("追更", "每周追更", "正在追更连载的关注列表", "Following"),
					l.copy("稍后", "稍后再看", "标记为稍后再看的作品", "Later"),
				}
				if capsuleTabs(c.Key("nav-demo-tabs"), &l.navBarTab, tabLabels...).Changed() {
					l.logEvent("Toolbar → " + tabLabels[l.navBarTab])
				}
				ui.Spacer(c)
				flt := kitIconButton(c.Key("nav-demo-filter"), m.LabNavFilter(), iconFilter, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarFilter, Disabled: off,
				})
				if l.navBarFilter {
					flt.Children(func() { countDot(c, "2") })
				}
				flt.OnClick(func() {
					l.navBarFilter = !l.navBarFilter
					l.logEvent(fmt.Sprintf("Filter → %v", l.navBarFilter))
				})
				kitIconButton(c.Key("nav-demo-sort"), m.LabNavSort(), iconSortDesc, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, Disabled: off,
				}).OnClick(func() { l.logEvent("Sort") })
				kitIconButton(c.Key("nav-demo-multi"), m.LabNavMulti(), iconMulti, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarMulti, Disabled: off,
				}).OnClick(func() {
					l.navBarMulti = !l.navBarMulti
					l.logEvent(fmt.Sprintf("Multi → %v", l.navBarMulti))
				})
			})

		// 底部多选浮动操作岛
		ui.Text(c, m.LabNavIslandHeading()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Margin(6, 0, 0, 0)
		navGlass(ui.Row(c.Key("nav-demo-island")).Height(barH).Padding(barPad-1, barPad-1, barPad-1, 16).Gap(8).Radius(capsR).AlignItems(ui.Center)).
			Children(func() {
				ui.Text(c, m.LabSelectedCount(3)).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine()
				kitButton(c.Key("nav-island-all"), m.LabNavSelectAll(), kitButtonOpts{Variant: btnLink, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Select all") })
				ui.Spacer(c)
				kitButton(c.Key("nav-island-cat"), m.LabNavCategory(), kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconLabGrid, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Categories") })
				kitButton(c.Key("nav-island-dl"), m.LabNavDownload(), kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconDownloaded, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Download") })
				kitIconButton(c.Key("nav-island-close"), m.LabNavExitMulti(), iconClose, kitButtonOpts{Variant: btnGhost, Size: sizeMD, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Close") })
			})
	})

	// 2. 侧栏导航项与分组节奏
	l.labSpecimen(c, m.LabNavSidebarHeading(), "rowSlide · Unread Badge · Section Head", func() {
		ui.Row(c).Wrap().Gap(20).AlignItems(ui.Start).Children(func() {
			// 嵌入式模拟侧栏面板
			navGlass(ui.Column(c.Key("nav-demo-side")).Width(220).Padding(12, 8).Gap(2).Radius(chromeR)).Children(func() {
				navGroup(c, c.Theme(), m.LabNavReadingSpace())
				items := []struct {
					id, label string
					icon      *ui.SVG
					badge     string
					muted     string
				}{
					{"home", m.NavHome(), iconHome, "", ""},
					{"library", m.NavLibrary(), iconLibrary, "", ""},
					{"updates", m.NavUpdates(), iconUpdates, "12", ""},
					{"downloads", m.NavDownloads(), iconDownloads, "", "4"},
				}
				for _, it := range items {
					on := l.navSideDemo == it.id
					row := ui.ButtonBase(c.Key("nav-side-"+it.id)).Label(it.label).Height(34).Padding(0, 12).Gap(10).
						Radius(itemR).AlignItems(ui.Center).Justify(ui.Start)
					if !on && row.Hovered() {
						row.Background(tk.SurfaceHover)
					}
					row.Children(func() {
						if on {
							rowSlide(c, "nav-demo-side", tk.SurfaceSelected, itemR)
						}
						animIcon(c.Key("nav-demo-icon"), it.icon, 15, iconAnimOpts{
							Hovered: row.Hovered(),
							Active:  on,
							Color:   tk.Ink,
							Opacity: pickAlpha(on, 1.0, 0.7),
						})
						w := 400
						if on {
							w = 600
						}
						ui.Text(c, it.label).FontSize(fontBody).FontWeight(w).Grow(1).MinWidth(0).SingleLine()
						if it.badge != "" {
							kitBadge(c, it.badge, toneAccent)
						}
						if it.muted != "" {
							ui.Text(c, it.muted).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum")
						}
					})
					id, lbl := it.id, it.label
					row.OnClick(func() {
						l.navSideDemo = id
						l.logEvent("Sidebar → " + lbl)
					})
				}
			})

			// 返回胶囊 + 页面标题 + 分组标题组合
			ui.Column(c).Grow(1).Basis(300).Gap(14).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					kitButton(c.Key("nav-back-demo"), m.LabNavBackLibrary(), kitButtonOpts{
						Variant: btnGlass, Size: sizeMD, Icon: iconBack, Disabled: off,
					}).OnClick(func() { l.logEvent("Back pill") })
					kitBadge(c, m.LabNavDetailBackTag(), toneNeutral)
				})
				pageTitle(c, l.copy(m.NavLibrary(), "我的漫画书库", "全部收藏作品与跨服务端书库总览", "Library"), m.LabCountManga(128))
				sectionHead(c, m.LabNavRecentUpdates(), m.LabNavTodayMeta(), func() {
					kitButton(c.Key("nav-sec-all"), m.CommonAll(), kitButtonOpts{
						Variant: btnGlass, Size: sizeSM, TrailIcon: iconChevron, Disabled: off,
					}).OnClick(func() { l.logEvent("Section All") })
				})
			})
		})
	})
}

func (l *labState) cardsPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 三档卡片表面对比
	l.labSpecimenOn(c, tk.Canvas, m.LabCardsSurfaces(), "Surface · Subtle · Liquid Glass", func() {
		ui.Row(c).Wrap().Gap(14).Children(func() {
			cards := []struct {
				kind  kitCardKind
				title string
				desc  string
				tag   string
			}{
				{cardSurface, m.LabCardsSurfaceTitle(), m.LabCardsSurfaceDesc(), "R20 · #fafafa / #212121"},
				{cardSubtle, m.LabCardsSubtleTitle(), m.LabCardsSubtleDesc(), "R20 · fillColor"},
				{cardGlass, m.LabCardsGlassTitle(), m.LabCardsGlassDesc(), "R20 · navGlass"},
			}
			for _, cd := range cards {
				kitCard(c, kitCardOpts{Kind: cd.kind, Radius: radiusLG, Padding: space4, Gap: space2}, func() {
					ui.Text(c, cd.title).FontSize(fontTitle).FontWeight(600).SingleLine()
					ui.Text(c, cd.desc).FontSize(fontSmall).TextColor(tk.InkMuted).Wrap()
					ui.Row(c).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
						kitBadge(c, cd.tag, toneNeutral)
					})
				}).Grow(1).Basis(220)
			}
		})
	})

	// 2. 漫画封面卡片网格（带悬停抬升、角标与多选态）
	l.labSpecimen(c, m.LabCardsCovers(), "3:4 Cover · liftCover Shadow · pickDot", func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("cards-pick-toggle"), m.LabCardsTogglePick(), kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, Icon: iconMulti, On: l.cardsPicking, Disabled: off,
			}).OnClick(func() {
				l.cardsPicking = !l.cardsPicking
				l.logEvent(fmt.Sprintf("Picking → %v", l.cardsPicking))
			})
			ui.Text(c, m.LabCardsPickHint()).FontSize(fontSmall).TextColor(tk.InkMuted)
		})

		titles := []struct {
			title, sub string
			fav        bool
			dl         int
			unread     int
		}{
			{l.copy("葬送的上下文", "葬送的上下文 · Sōsō no Context", "葬送的上下文：在上下文溢出之前记住每一个人的超长标题测试", "Funeral of the Context"), "第 138 话 · 昨日更新", true, 24, 3},
			{l.copy("迷宫饭", "迷宫饭 · Delicious in Dungeon", "迷宫饭：地下城魔物料理全图鉴与探索手记", "Delicious in Dungeon"), "全 97 话已读完", false, 97, 0},
			{l.copy("跃动青春", "跃动青春 · Skip and Loafer", "跃动青春：东京高中一年级与朋友们的四季日常", "Skip and Loafer"), "第 64 话 · 3 天前", true, 0, 5},
			{l.copy("蓝色时期", "蓝色时期 · Blue Period", "蓝色时期：艺大备考与油画色彩探索记录", "Blue Period"), "尚未开始 · 共 72 话", false, 12, 72},
		}
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Start).Children(func() {
			for i, item := range titles {
				picked := l.cardsPicking && l.cardsPicked[i]
				tile := ui.Column(c.Key("lab-cover-" + strconv.Itoa(i))).Width(148).Gap(8).Focusable()
				hover := tile.Hovered()
				tile.Children(func() {
					cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(tk.SurfaceSubtle)
					cover.Children(func() {
						ui.Image(c, l.sampleCovers[i%len(l.sampleCovers)]).Fill().Fit(ui.Cover)
						if l.cardsPicking {
							pickDot(c, picked, 8)
						} else if item.fav || item.dl > 0 {
							ui.Column(c).Absolute().Right(8).Top(8).Gap(4).Children(func() {
								if item.fav {
									coverBadge(c, m.LibraryFavoriteBadge(), iconStarFill)
								}
								if item.dl > 0 {
									coverBadge(c, m.LibraryDownloadedBadge(), iconDownloaded)
								}
							})
						}
					})
					liftCover(cover, !l.cardsPicking && hover)
					if l.cardsPicking && !picked {
						cover.Opacity(0.55)
					}
					if picked {
						cover.Border(2, tk.Ink)
					}
					ui.Text(c, item.title).FontSize(fontBody).FontWeight(500).SingleLine()
					if item.unread > 0 {
						unreadLine(c, item.unread)
					} else {
						ui.Text(c, item.sub).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
					}
				})
				idx, name := i, item.title
				tile.OnClick(func() {
					if l.cardsPicking {
						l.cardsPicked[idx] = !l.cardsPicked[idx]
						l.logEvent(fmt.Sprintf("多选《%s》→ %v", name, l.cardsPicked[idx]))
					} else {
						l.logEvent("打开作品卡片 → " + name)
					}
				})
			}
		})
	})

	// 3. 列表行、设置行与快捷键键帽
	l.labSpecimen(c, m.LabCardsRows(), "kitListRow · settingRow · kitKeycap", func() {
		ui.Column(c).Gap(2).Children(func() {
			rows := []struct {
				title, sub, badge string
				tone              kitTone
				coverIdx          int
			}{
				{l.copy("第 138 话 · 黄金乡的余晖", "第 138 话 · 黄金乡的余晖（汉化组精校版）", "第 138 话 · 超长章节标题溢出省略压力测试与时间信息对齐验证", "Ch. 138 · Afterglow of El Dorado"), "2 小时前 · 24 页", "未读", toneAccent, 0},
				{"第 137 话 · 北方高原", "3 天前 · 已缓存本机副本", "离线", toneSuccess, 1},
				{"第 136 话 · 昔日旅伴", "1 周前 · 已读完", "已读", toneNeutral, 2},
			}
			for i, r := range rows {
				idx, title := i, r.title
				kitListRow(c.Key("lab-row-"+strconv.Itoa(i)), r.title, r.sub, func() {
					ui.Box(c).Size(33, 44).Radius(miniR).Clip().Shrink(0).Children(func() {
						ui.Image(c, l.sampleCovers[r.coverIdx%len(l.sampleCovers)]).Fill().Fit(ui.Cover)
					})
				}, func() {
					kitBadge(c, r.badge, r.tone)
					ui.Icon(c, iconChevron).Size(14, 14).Opacity(0.5).Shrink(0)
				}).OnClick(func() {
					l.logEvent(fmt.Sprintf("列表行 #%d → %s", idx+1, title))
				})
			}
		})

		ui.Box(c).Height(space2)
		// 设置行与键帽组合
		settingsSection(c, "", "", func() {
			settingRow(c, m.LabCardsKeycapTitle(), m.LabCardsKeycapHint(), func() {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					kitKeycap(c, "← →")
					kitKeycap(c, "Shift + B")
					kitKeycap(c, "Ctrl + "+m.SettingsKeyWheel())
					kitKeycap(c, "Esc")
				})
			})
		})
	})
}
