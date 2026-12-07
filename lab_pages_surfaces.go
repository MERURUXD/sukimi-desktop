package main

import (
	"fmt"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) navigationPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 浮动玻璃顶栏（同心圆角 H44 -> H36）
	l.labSpecimen(m.LabNavToolbar(), "barH 44 · barPad 4 · ctrlH 36 · Concentric Capsule", func() {
		navGlass(ui.Row().Key("nav-demo-toolbar").Style(s.Height(barH), s.Padding(barPad-1), s.Gap(8), s.Radius(capsR), s.Align(s.Center))).
			Children(func() {
				tabLabels := []string{
					l.copy("全部", "全部书库", "全部收藏与连载书库作品", "All"),
					l.copy("追更", "每周追更", "正在追更连载的关注列表", "Following"),
					l.copy("稍后", "稍后再看", "标记为稍后再看的作品", "Later"),
				}
				// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabs(&l.navBarTab, tabLabels...).Changed() {
					l.logEvent("Toolbar → " + tabLabels[l.navBarTab])
				}
				ui.Spacer()
				// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
				flt := kitIconButton(m.LabNavFilter(), iconFilter, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarFilter, Disabled: off,
				})
				if l.navBarFilter {
					flt.Children(func() { countDot("2") })
				}
				flt.OnClick(func() {
					l.navBarFilter = !l.navBarFilter
					l.logEvent(fmt.Sprintf("Filter → %v", l.navBarFilter))
				})
				// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
				kitIconButton(m.LabNavSort(), iconSortDesc, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, Disabled: off,
				}).OnClick(func() { l.logEvent("Sort") })
				// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
				kitIconButton(m.LabNavMulti(), iconMulti, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarMulti, Disabled: off,
				}).OnClick(func() {
					l.navBarMulti = !l.navBarMulti
					l.logEvent(fmt.Sprintf("Multi → %v", l.navBarMulti))
				})
			})

		// 底部多选浮动操作岛
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.LabNavIslandHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted), s.Margin(6, 0, 0, 0))
		navGlass(ui.Row().Key("nav-demo-island").Style(s.Height(barH), s.Padding(barPad-1, barPad-1, barPad-1, 16), s.Gap(8), s.Radius(capsR), s.Align(s.Center))).
			Children(func() {
				ui.Text(m.LabSelectedCount(3)).Style(s.FontSize(fontBody), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabNavSelectAll(), kitButtonOpts{Variant: btnLink, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Select all") })
				ui.Spacer()
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabNavCategory(), kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconLabGrid, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Categories") })
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabNavDownload(), kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconDownloaded, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Download") })
				// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
				kitIconButton(m.LabNavExitMulti(), iconClose, kitButtonOpts{Variant: btnGhost, Size: sizeMD, Disabled: off}).
					OnClick(func() { l.logEvent("Island → Close") })
			})
	})

	// 2. 侧栏导航项与分组节奏
	l.labSpecimen(m.LabNavSidebarHeading(), "rowSlide · Unread Badge · Section Head", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(20), s.Align(s.Start)).Children(func() {
			// 嵌入式模拟侧栏面板
			navGlass(ui.Column().Key("nav-demo-side").Style(s.Width(220), s.Padding(12, 8), s.Gap(2), s.Radius(chromeR))).Children(func() {
				navGroup(c.Theme(), m.LabNavReadingSpace())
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
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, it := range items {
					on := l.navSideDemo == it.id
					row := ui.ButtonBase().Key("nav-side-"+it.id).Label(it.label).Style(s.Height(34), s.Padding(0, 12), s.Gap(10), s.Radius(itemR), s.Align(s.Center), s.Justify(s.Start))
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if !on && row.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(tk.SurfaceHover)
					}
					row.Children(func() {
						if on {
							rowSlide("nav-demo-side", tk.SurfaceSelected, itemR)
						}
						// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						animIcon(it.icon, 15, iconAnimOpts{
							Hovered: row.Hovered(),
							Active:  on,
							Color:   tk.Ink,
							Opacity: pickAlpha(on, 1.0, 0.7),
						})
						w := 400
						if on {
							w = 600
						}
						ui.Text(it.label).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(w)), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						if it.badge != "" {
							kitBadge(it.badge, toneAccent)
						}
						if it.muted != "" {
							// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(it.muted).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"))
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
			ui.Column().Style(s.Grow(1), s.Basis(300), s.Gap(14)).Children(func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton(m.LabNavBackLibrary(), kitButtonOpts{
						Variant: btnGlass, Size: sizeMD, Icon: iconBack, Disabled: off,
					}).OnClick(func() { l.logEvent("Back pill") })
					kitBadge(m.LabNavDetailBackTag(), toneNeutral)
				})
				pageTitle(l.copy(m.NavLibrary(), "我的漫画书库", "全部收藏作品与跨服务端书库总览", "Library"), m.LabCountManga(128))
				sectionHead(m.LabNavRecentUpdates(), m.LabNavTodayMeta(), func() {
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton(m.CommonAll(), kitButtonOpts{
						Variant: btnGlass, Size: sizeSM, TrailIcon: iconChevron, Disabled: off,
					}).OnClick(func() { l.logEvent("Section All") })
				})
			})
		})
	})
}

func (l *labState) cardsPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 三档卡片表面对比
	l.labSpecimenOn(tk.Canvas, m.LabCardsSurfaces(), "Surface · Subtle · Liquid Glass", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(14)).Children(func() {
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
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, cd := range cards {
				kitCard(kitCardOpts{Kind: cd.kind, Radius: radiusLG, Padding: space4, Gap: space2}, func() {
					ui.Text(cd.title).Style(s.FontSize(fontTitle), s.FontWeight(600), s.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(cd.desc).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
					ui.Row().Style(s.Margin(6, 0, 0, 0), s.Align(s.Center)).Children(func() {
						kitBadge(cd.tag, toneNeutral)
					})
				}).Style(s.Grow(1), s.Basis(220))
			}
		})
	})

	// 2. 漫画封面卡片网格（带悬停抬升、角标与多选态）
	l.labSpecimen(m.LabCardsCovers(), "3:4 Cover · liftCover Shadow · pickDot", func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabCardsTogglePick(), kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, Icon: iconMulti, On: l.cardsPicking, Disabled: off,
			}).OnClick(func() {
				l.cardsPicking = !l.cardsPicking
				l.logEvent(fmt.Sprintf("Picking → %v", l.cardsPicking))
			})
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabCardsPickHint()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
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
		ui.Row().Style(s.Wrap(true), s.Gap(16), s.Align(s.Start)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, item := range titles {
				picked := l.cardsPicking && l.cardsPicked[i]
				tile := ui.Column().Key("lab-cover-"+strconv.Itoa(i)).Style(s.Width(148), s.Gap(8)).Focusable()
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				hover := tile.Hovered()
				tile.Children(func() {
					// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					cover := ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(tk.SurfaceSubtle))
					cover.Children(func() {
						ui.Image(l.sampleCovers[i%len(l.sampleCovers)]).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
						if l.cardsPicking {
							pickDot(picked, 8)
						} else if item.fav || item.dl > 0 {
							ui.Column().Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.Gap(4)).Children(func() {
								if item.fav {
									coverBadge(m.LibraryFavoriteBadge(), iconStarFill)
								}
								if item.dl > 0 {
									coverBadge(m.LibraryDownloadedBadge(), iconDownloaded)
								}
							})
						}
					})
					liftCover(cover, !l.cardsPicking && hover)
					if l.cardsPicking && !picked {
						// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
						cover.Style(ui.LiveOpacity(0.55))
					}
					if picked {
						// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
						cover.Border(2, tk.Ink)
					}
					ui.Text(item.title).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
					if item.unread > 0 {
						unreadLine(item.unread)
					} else {
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(item.sub).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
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
	l.labSpecimen(m.LabCardsRows(), "kitListRow · settingRow · kitKeycap", func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			rows := []struct {
				title, sub, badge string
				tone              kitTone
				coverIdx          int
			}{
				{l.copy("第 138 话 · 黄金乡的余晖", "第 138 话 · 黄金乡的余晖（汉化组精校版）", "第 138 话 · 超长章节标题溢出省略压力测试与时间信息对齐验证", "Ch. 138 · Afterglow of El Dorado"), "2 小时前 · 24 页", "未读", toneAccent, 0},
				{"第 137 话 · 北方高原", "3 天前 · 已缓存本机副本", "离线", toneSuccess, 1},
				{"第 136 话 · 昔日旅伴", "1 周前 · 已读完", "已读", toneNeutral, 2},
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, r := range rows {
				idx, title := i, r.title
				// TODO(mygo 1.0): kitListRow no longer takes a context: give the key to the element it makes with .Key
				kitListRow(r.title, r.sub, func() {
					ui.Box().Size(33, 44).Style(s.Radius(miniR), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
						ui.Image(l.sampleCovers[r.coverIdx%len(l.sampleCovers)]).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					})
				}, func() {
					kitBadge(r.badge, r.tone)
					ui.Icon(iconChevron).Size(14, 14).Style(s.Opacity(0.5), s.NoShrink(true))
				}).OnClick(func() {
					l.logEvent(fmt.Sprintf("列表行 #%d → %s", idx+1, title))
				})
			}
		})

		ui.Box().Style(s.Height(space2))
		// 设置行与键帽组合
		settingsSection("", "", func() {
			settingRow(m.LabCardsKeycapTitle(), m.LabCardsKeycapHint(), func() {
				ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
					kitKeycap("← →")
					kitKeycap("Shift + B")
					kitKeycap("Ctrl + " + m.SettingsKeyWheel())
					kitKeycap("Esc")
				})
			})
		})
	})
}
