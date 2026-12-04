package main

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
)

func (l *labState) navigationPage(c *ui.Context) {
	tk := kitTokens(c)
	off := l.forceDisabled

	// 1. 浮动玻璃顶栏（同心圆角 H44 -> H36）
	l.labSpecimen(c, "浮动玻璃工具栏", "barH 44 · barPad 4 · ctrlH 36 · Concentric Capsule", func() {
		navGlass(ui.Row(c.Key("nav-demo-toolbar")).Height(barH).Padding(barPad - 1).Gap(8).Radius(capsR).AlignItems(ui.Center)).
			Children(func() {
				tabLabels := []string{
					l.copy("全部", "全部书库", "全部收藏与连载书库作品", "All"),
					l.copy("追更", "每周追更", "正在追更连载的关注列表", "Following"),
					l.copy("稍后", "稍后再看", "标记为稍后再看的作品", "Later"),
				}
				if capsuleTabs(c.Key("nav-demo-tabs"), &l.navBarTab, tabLabels...).Changed() {
					l.logEvent("顶栏切换 → " + tabLabels[l.navBarTab])
				}
				ui.Spacer(c)
				flt := kitIconButton(c.Key("nav-demo-filter"), "筛选", iconFilter, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarFilter, Disabled: off,
				})
				if l.navBarFilter {
					flt.Children(func() { countDot(c, "2") })
				}
				flt.OnClick(func() {
					l.navBarFilter = !l.navBarFilter
					l.logEvent(fmt.Sprintf("顶栏筛选 → %v", l.navBarFilter))
				})
				kitIconButton(c.Key("nav-demo-sort"), "排序", iconSortDesc, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, Disabled: off,
				}).OnClick(func() { l.logEvent("顶栏排序点击") })
				kitIconButton(c.Key("nav-demo-multi"), "多选", iconMulti, kitButtonOpts{
					Variant: btnGlass, Size: sizeMD, On: l.navBarMulti, Disabled: off,
				}).OnClick(func() {
					l.navBarMulti = !l.navBarMulti
					l.logEvent(fmt.Sprintf("多选模式 → %v", l.navBarMulti))
				})
			})

		// 底部多选浮动操作岛
		ui.Text(c, "多选底部操作岛（Floating Pick Island）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Margin(6, 0, 0, 0)
		navGlass(ui.Row(c.Key("nav-demo-island")).Height(barH).Padding(barPad-1, barPad-1, barPad-1, 16).Gap(8).Radius(capsR).AlignItems(ui.Center)).
			Children(func() {
				ui.Text(c, "已选 3 部").FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine()
				kitButton(c.Key("nav-island-all"), "全选", kitButtonOpts{Variant: btnLink, Disabled: off}).
					OnClick(func() { l.logEvent("操作岛 → 全选") })
				ui.Spacer(c)
				kitButton(c.Key("nav-island-cat"), "分类", kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconLabGrid, Disabled: off}).
					OnClick(func() { l.logEvent("操作岛 → 修改分类") })
				kitButton(c.Key("nav-island-dl"), "下载", kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: iconDownloaded, Disabled: off}).
					OnClick(func() { l.logEvent("操作岛 → 批量下载") })
				kitIconButton(c.Key("nav-island-close"), "退出多选", iconClose, kitButtonOpts{Variant: btnGhost, Size: sizeMD, Disabled: off}).
					OnClick(func() { l.logEvent("操作岛 → 退出多选") })
			})
	})

	// 2. 侧栏导航项与分组节奏
	l.labSpecimen(c, "侧栏导航组与页面标题节奏", "rowSlide · Unread Badge · Section Head", func() {
		ui.Row(c).Wrap().Gap(20).AlignItems(ui.Start).Children(func() {
			// 嵌入式模拟侧栏面板
			navGlass(ui.Column(c.Key("nav-demo-side")).Width(220).Padding(12, 8).Gap(2).Radius(chromeR)).Children(func() {
				navGroup(c, c.Theme(), "阅读空间")
				items := []struct {
					id, label string
					icon      *ui.SVG
					badge     string
					muted     string
				}{
					{"home", "首页", iconLabCompass, "", ""},
					{"library", "书库", iconLabGrid, "", ""},
					{"updates", "更新", iconLabBell, "12", ""},
					{"downloads", "下载", iconDownloaded, "", "4"},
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
						ui.Icon(c, it.icon).Size(15, 15).TextColor(tk.Ink).Opacity(pickAlpha(on, 1.0, 0.7)).Shrink(0)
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
						l.logEvent("侧栏项 → " + lbl)
					})
				}
			})

			// 返回胶囊 + 页面标题 + 分组标题组合
			ui.Column(c).Grow(1).Basis(300).Gap(14).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					kitButton(c.Key("nav-back-demo"), "返回书库", kitButtonOpts{
						Variant: btnGlass, Size: sizeMD, Icon: iconBack, Disabled: off,
					}).OnClick(func() { l.logEvent("返回胶囊点击") })
					kitBadge(c, "详情顶栏返回", toneNeutral)
				})
				pageTitle(c, l.copy("书库", "我的漫画书库", "全部收藏作品与跨服务端书库总览", "Library"), "128 部作品")
				sectionHead(c, "最近更新", "今日 6 话", func() {
					kitButton(c.Key("nav-sec-all"), "全部", kitButtonOpts{
						Variant: btnGlass, Size: sizeSM, TrailIcon: iconChevron, Disabled: off,
					}).OnClick(func() { l.logEvent("分组「全部」点击") })
				})
			})
		})
	})
}

func (l *labState) cardsPage(c *ui.Context) {
	tk := kitTokens(c)
	off := l.forceDisabled

	// 1. 三档卡片表面对比
	l.labSpecimen(c, "三档卡片容器层次", "Surface · Subtle · Liquid Glass", func() {
		ui.Row(c).Wrap().Gap(14).Children(func() {
			cards := []struct {
				kind  kitCardKind
				title string
				desc  string
				tag   string
			}{
				{cardSurface, "实底卡片 · cardSurface", "一级内容承托，1 DIP 光学细边与画布自然分离", "R20 · #fafafa / #212121"},
				{cardSubtle, "柔底卡片 · cardSubtle", "半透明中性柔底，适合嵌在卡片或流光背景之上", "R20 · fillColor"},
				{cardGlass, "玻璃浮板 · cardGlass", "液态玻璃材质与折射边缘，随顶部背景动态变化", "R20 · navGlass"},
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
	l.labSpecimen(c, "漫画封面卡片与多选态", "3:4 Cover · liftCover Shadow · pickDot", func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("cards-pick-toggle"), "切换多选态", kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, Icon: iconMulti, On: l.cardsPicking, Disabled: off,
			}).OnClick(func() {
				l.cardsPicking = !l.cardsPicking
				l.logEvent(fmt.Sprintf("封面多选态 → %v", l.cardsPicking))
			})
			ui.Text(c, "悬停封面观察阴影抬升，开启多选后点击勾选").FontSize(fontSmall).TextColor(tk.InkMuted)
		})

		titles := []struct {
			title, sub string
			fav        bool
			dl         int
			unread     int
		}{
			{l.copy("葬送的芙莉莲", "葬送的芙莉莲 · Sousou no Frieren", "葬送的芙莉莲：跨越千年的旅途与魔法师的记忆超长标题测试", "Frieren: Beyond Journey's End"), "第 138 话 · 昨日更新", true, 24, 3},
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
									coverBadge(c, "特别关心", iconStarFill)
								}
								if item.dl > 0 {
									coverBadge(c, "已下载", iconDownloaded)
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
	l.labSpecimen(c, "交互列表行与设置行", "kitListRow · settingRow · kitKeycap", func() {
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

		ui.Box(c).Height(1).Background(tk.Hairline).Margin(4, 0)
		// 设置行与键帽组合
		settingRow(c, "快捷键键帽样式（kitKeycap）", "8 DIP 柔和圆角与 1 DIP 光学描边，清晰区分于普通徽章", func() {
			ui.Row(c).Gap(6).Wrap().Children(func() {
				kitKeycap(c, "← →")
				kitKeycap(c, "Shift + B")
				kitKeycap(c, "Ctrl + 滚轮")
				kitKeycap(c, "Esc")
			})
		})
	})
}
