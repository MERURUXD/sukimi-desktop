package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

func (l *labState) overlaysPage(c *ui.Context) {
	tk := kitTokens(c)
	off := l.forceDisabled

	// 1. popMorph 水滴形变菜单与弹出面板
	l.labSpecimen(c, "水滴形变浮层（popMorph）", "SDF Metaball Bridge · Optical Blur · Keyboard Nav", func() {
		ui.Text(c, "点击下方按钮观察玻璃按钮 / 裸图标按钮与面板之间的连续 SDF 融合形变：").
			FontSize(fontSmall).TextColor(tk.InkMuted)
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			// 1a. 玻璃按钮触发 ActionMenu
			actBtn := kitButton(c.Key("ov-action-btn"), "动作菜单", kitButtonOpts{
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
				Disabled:  off,
			})
			l.host.actionMenu(c, "lab-action-menu", actBtn, ui.AnchorTopStart, "示例动作菜单", popSource{glass: true}, func() []menuItem {
				return []menuItem{
					{label: "立即检查更新", icon: iconRefresh, do: func() { l.logEvent("ActionMenu → 检查更新"); l.host.say("已触发检查更新") }},
					{label: "迁移到其他图源", icon: iconMigrate, do: func() { l.logEvent("ActionMenu → 迁移图源") }},
					{label: "复制作品链接", icon: iconCopy, do: func() { l.logEvent("ActionMenu → 复制链接"); l.host.say("已复制示例链接") }},
					{separator: true},
					{label: "从书库移除", icon: iconTrash, danger: true, do: func() {
						l.logEvent("ActionMenu → 移除书库（危险）")
						l.host.fail("演示：危险操作已拦截")
					}},
				}
			})

			// 1b. 裸图标按钮触发外部形变菜单
			bareBtn := kitIconButton(c.Key("ov-bare-btn"), "裸图标菜单", iconSettings, kitButtonOpts{
				Variant:  btnGhost,
				Size:     sizeMD,
				Disabled: off,
			})
			l.host.choiceMenu(c, "lab-bare-menu", bareBtn, ui.AnchorTopStart, "外部触发菜单", popSource{glass: false}, []menuChoice{
				{label: "默认视图", on: true, do: func() { l.logEvent("BareMenu → 默认视图") }},
				{label: "紧凑网格", do: func() { l.logEvent("BareMenu → 紧凑网格") }},
				{label: "按更新时间分组", gap: true, do: func() { l.logEvent("BareMenu → 按时间分组") }},
			})

			// 1c. 富交互 Popover 面板
			popBtn := kitButton(c.Key("ov-pop-btn"), "筛选面板 Popover", kitButtonOpts{
				Variant:  btnGlass,
				Size:     sizeMD,
				Icon:     iconFilter,
				On:       l.popOpen,
				Disabled: off,
			})
			popBtn.OnClick(func() {
				l.popOpen = !l.popOpen
				l.logEvent(fmt.Sprintf("Popover → %v", l.popOpen))
			})
			popMorph(c, popBtn, &l.popOpen, &l.popMotion, popSource{glass: true}, menuR, func(p ui.Element) {
				p.AttachTo(popBtn, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(8, 0, 0, 0).Width(300).Label("示例筛选面板").AutoFocus()
			}, func() {
				ui.Column(c).Padding(16).Gap(12).Children(func() {
					ui.Text(c, "快速筛选").FontSize(fontTitle).FontWeight(600)
					capsuleTabs(c.Key("ov-pop-tabs"), &l.popFilterTab, "全部", "连载中", "已完结")
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "仅显示未读").FontSize(fontBody).Grow(1)
						toggle(c.Key("ov-pop-unread"), &l.popOnlyUnread).Label("仅显示未读")
					})
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "封面尺寸").FontSize(fontSmall).TextColor(tk.InkMuted)
						slider(c.Key("ov-pop-zoom"), &l.popZoom, 40, 100).Step(2).Label("封面尺寸").Grow(1)
					})
				})
			})
		})
	})

	// 2. 模态面板 Sheet、确认对话框 Dialog 与右键菜单
	l.labSpecimen(c, "模态 Sheet、对话框与右键菜单", "openDialog · sheetEnter · menuView", func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("ov-open-sheet"), "打开分类 Sheet", kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sizeMD,
				Icon:     iconLabLayers,
				Disabled: off,
			}).OnClick(func() {
				l.sheetOpen = true
				l.logEvent("打开 Modal Sheet")
			})

			kitButton(c.Key("ov-open-dialog"), "打开确认 Dialog", kitButtonOpts{
				Variant:  btnSecondary,
				Size:     sizeMD,
				Disabled: off,
			}).OnClick(func() {
				l.dialogOpen = true
				l.logEvent("打开 Confirmation Dialog")
			})

			ctxArea := kitButton(c.Key("ov-ctx-btn"), "打开右键风格菜单", kitButtonOpts{
				Variant:  btnGlass,
				Size:     sizeMD,
				Disabled: off,
			})
			ctxArea.OnClick(func() {
				l.host.openMenuBelow(ctxArea, "lab-ctx", "上下文菜单示例", []menuItem{
					{label: "在新标签打开", icon: iconArrowUpRight, do: func() { l.logEvent("ContextMenu → 打开") }},
					{label: "标记为已读", icon: iconCheckAll, do: func() { l.logEvent("ContextMenu → 标为已读") }},
					{separator: true},
					{label: "删除下载缓存", icon: iconTrash, danger: true, do: func() { l.logEvent("ContextMenu → 删除缓存") }},
				})
			})
		})
	})
}

// overlayDialogs 挂载 Component Lab 的真实 openDialog 模态框（统一经 openDialog 满足 TestOverlaysAreKeyed）。
func (l *labState) overlayDialogs(c *ui.Context) {
	t := c.Theme()
	tk := kitTokens(c)

	openDialog(c, "lab-sheet", &l.sheetOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).MaxHeight(520).Padding(20, 12, 20, 12).Radius(sheetR)).Label("示例分类面板")
		sheetHead(c, "修改作品分类", func() { l.sheetOpen = false })
		ui.Box(c).Height(10)
		names := [4]string{"正在追更", "完结收藏", "科幻与悬疑", "待补经典"}
		ui.Column(c).Gap(2).Children(func() {
			for i, name := range names {
				idx := i
				if kitCheckRow(c, fmt.Sprintf("lab-sh-chk-%d", i), name, "", l.sheetChecks[i], false, func() {
					kitBadge(c, fmt.Sprintf("%d 部", (i+2)*7), toneNeutral)
				}).Clicked() {
					l.sheetChecks[idx] = !l.sheetChecks[idx]
				}
			}
		})
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "勾选立即生效").FontSize(fontSmall).TextColor(tk.InkMuted)
			ui.Spacer(c)
			softPill(c, "取消").OnClick(func() { l.sheetOpen = false })
			kitButton(c.Key("lab-sh-done"), "完成", kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Padding(0, 20).
				OnClick(func() {
					l.sheetOpen = false
					l.logEvent("Sheet 保存并关闭")
					l.host.say("已更新示例分类")
				})
		})
	})

	openDialog(c, "lab-dialog", &l.dialogOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).Padding(22, 12, 20, 12).Radius(sheetR)).Label("示例确认对话框")
		ui.Text(c, "关闭主窗口时要做什么？").FontSize(fontTitle).Bold().Margin(0, 10)
		ui.RadioGroup(c, func() {
			kitRadioRow(c, "lab-dlg-tray", &l.dialogChoice, "tray", "最小化到系统托盘", "后台继续检查更新与下载队列", false)
			kitRadioRow(c, "lab-dlg-quit", &l.dialogChoice, "quit", "直接退出 Sukimi", "立即停止所有后台任务并关闭", false)
		}).Gap(2).Margin(14, 0, 0, 0)
		ui.Text(c, "之后仍可在「设置 → 通用」中随时修改此行为。").FontSize(fontSmall).TextColor(tk.InkMuted).Margin(12, 10, 0, 10)
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, "取消").OnClick(func() { l.dialogOpen = false })
			kitButton(c.Key("lab-dlg-ok"), "确定", kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Padding(0, 20).
				OnClick(func() {
					l.dialogOpen = false
					l.logEvent("Dialog 确认 → " + l.dialogChoice)
				})
		})
	})
}

func (l *labState) feedbackPage(c *ui.Context) {
	tk := kitTokens(c)
	off := l.forceDisabled

	// 1. 玻璃胶囊提示条 Toast 触发器
	l.labSpecimen(c, "全局玻璃提示条（Toast）", "toastView · Auto-Fade · Floor-Aware", func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("fb-toast-info"), "发送普通提示", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.say("已将 3 部作品加入稍后再看")
					l.logEvent("Toast → 普通提示")
				})
			kitButton(c.Key("fb-toast-action"), "发送带撤销提示", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.toast(ui.Toast{
						ID:      "lab-undo",
						Title:   "已移除《迷宫饭》的本地离线副本",
						Action:  "撤销",
						Timeout: 5 * time.Second,
					})
					l.logEvent("Toast → 带动作提示")
				})
			kitButton(c.Key("fb-toast-err"), "发送错误提示", kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.fail("连接服务端超时，请检查本地网络与地址设置")
					l.logEvent("Toast → 错误提示")
				})
		})
	})

	// 2. 语义徽章、状态点与行内横幅
	l.labSpecimen(c, "徽章、状态点与语义横幅", "kitBadge · kitStatusDot · kitBanner", func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			kitBadge(c, "Neutral · 12", toneNeutral)
			kitBadge(c, "Accent · 3", toneAccent)
			kitBadge(c, "在线同步", toneSuccess)
			kitBadge(c, "待验证", toneWarning)
			kitBadge(c, "连接断开", toneDanger)
			kitBadge(c, "Liquid Glass", toneGlass)
		})
		ui.Row(c).Wrap().Gap(18).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			kitStatusDot(c, "服务端在线", toneSuccess)
			kitStatusDot(c, "正在重连", toneWarning)
			kitStatusDot(c, "离线缓存", toneNeutral)
			kitStatusDot(c, "同步失败", toneDanger)
		})
		ui.Column(c).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			kitBanner(c, "内置 Shiki 服务端已就绪", "本机连接延迟 < 2 ms，封面缓存与阅读进度实时同步。", toneSuccess, nil)
			kitBanner(c, "检测到离线副本目录空间不足", "建议清理已读完的离线缓存，或在设置中更换存储路径。", toneWarning, func() {
				kitButton(c.Key("fb-banner-act"), "去清理", kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → 去清理") })
			})
			kitBanner(c, "书库刷新失败，当前展示本机快照", "网络恢复后可随时手动重试。", toneDanger, func() {
				kitButton(c.Key("fb-banner-retry"), "重试", kitButtonOpts{Variant: btnDanger, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → 重试") })
			})
		})
	})

	// 3. 进度条与 GPU 扫光骨架屏
	l.labSpecimen(c, "进度条与 GPU 扫光骨架屏", "kitProgressBar · kitShimmerShader", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "确定进度").FontSize(fontSmall).TextColor(tk.InkMuted).Width(72)
				kitProgressBar(c.Key("fb-prog-det"), float32(l.progressVal), 6)
				ui.Textf(c, "%.0f%%", l.progressVal*100).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(40).TextAlign(ui.End)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "调节数值").FontSize(fontSmall).TextColor(tk.InkMuted).Width(72)
				slider(c.Key("fb-prog-sl"), &l.progressVal, 0, 1).Step(0.02).Label("进度调节").Width(240)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "不定进度").FontSize(fontSmall).TextColor(tk.InkMuted).Width(72)
				kitProgressBar(c.Key("fb-prog-indet"), -1, 6)
			})
		})

		// 骨架屏组合
		ui.Row(c).Wrap().Gap(16).Margin(8, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).Basis(260).Gap(12).AlignItems(ui.Center).Padding(12).Radius(rowR).Background(tk.SurfaceSubtle).Children(func() {
				kitSkeleton(c.Key("sk-cov"), 42, 56, miniR)
				ui.Column(c).Grow(1).Gap(8).Children(func() {
					kitSkeleton(c.Key("sk-t1"), 0, 14, 7)
					kitSkeleton(c.Key("sk-t2"), 120, 10, 5)
				})
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(18, 18)
				ui.Text(c, "标准 Spinner 加载态").FontSize(fontSmall).TextColor(tk.InkMuted)
			})
		})
	})

	// 4. 应用共用空态与报错块（loadstate.go）
	l.labSpecimen(c, "空状态与错误回退块", "loadstate.go · emptyBlock · failBlock · pageProblem", func() {
		ui.Row(c).Wrap().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(220).Gap(8).Padding(14).Radius(rowR).Background(tk.SurfaceSubtle).Children(func() {
				emptyBlock(c, "书库里还没有作品", "去「浏览」挑几部喜欢的漫画加入收藏，更新会自动推送到这里。")
			})
			ui.Column(c).Grow(1).Basis(220).Gap(10).Padding(14).Radius(rowR).Background(tk.SurfaceSubtle).Children(func() {
				failBlock(c, "暂时连不上服务端，无法拉取最新章节。", func() { l.logEvent("failBlock → 重试") })
			})
		})
		pageProblem(c, "刷新更新列表失败，下方仍显示上次缓存的记录。", func() { l.logEvent("pageProblem → 重试") })
	})
}

type labSpringKey int

func (l *labState) motionPage(c *ui.Context) {
	tk := kitTokens(c)
	reduce := kitPrefs(c).ReduceMotion

	// 1. 三档弹簧物理对比轨道
	l.labSpecimen(c, "弹簧物理曲线对比", "Snappy · Fluid · Settle", func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("mot-spring-go"), "触发弹簧往返", kitButtonOpts{
				Variant: btnPrimary, Size: sizeSM, Icon: iconPlay,
			}).OnClick(func() {
				l.springFired = !l.springFired
				l.logEvent("触发弹簧物理对比")
			})
			ui.Text(c, "观察不同阻尼与过冲在相同位移下的收敛节奏").FontSize(fontSmall).TextColor(tk.InkMuted)
		})

		tracks := []struct {
			name, spec string
			opt        ui.SpringOptions
		}{
			{"kitSpringSnappy", "200ms · Bounce 0.10（开关/勾选）", kitSpringSnappy},
			{"kitSpringFluid", "260ms · Bounce 0.12（胶囊滑块）", kitSpringFluid},
			{"kitSpringSettle", "220ms · Bounce 0.00（弹窗进场）", kitSpringSettle},
		}
		target := float32(b2i(l.springFired))
		ui.Column(c).Gap(10).Children(func() {
			for i, tr := range tracks {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Width(210).Shrink(0).Gap(1).Children(func() {
						ui.Text(c, tr.name).FontSize(fontBody).FontWeight(600)
						ui.Text(c, tr.spec).FontSize(fontSmall).TextColor(tk.InkMuted)
					})
					lane := ui.Box(c.Key("mot-lane-"+fmt.Sprint(i))).Grow(1).Height(28).Radius(14).
						Background(tk.SurfaceSubtle).Border(1, tk.Hairline)
					p := target
					if !reduce {
						p = lane.Spring(labSpringKey(i), target, tr.opt)
					}
					lane.Draw(func(pt *ui.Painter, r ui.Rect) {
						pad := float32(4)
						kw := float32(44)
						kh := r.H - 2*pad
						x := r.X + pad + (r.W-2*pad-kw)*p
						pt.Fill(ui.Rect{X: x, Y: r.Y + pad, W: kw, H: kh}, tk.Accent, kh/2)
					})
				})
			}
		})
	})

	// 2. 可拖动检视的 SDF 水滴融合形变沙盒（morphSurface）
	l.labSpecimen(c, "SDF 水滴融合形变沙盒", "morphSurface · Continuous Metaball Merge", func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "形变进度").FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-morph-scrub"), &l.morphScrub, 0, 1).Step(0.01).Label("水滴形变进度").Width(240)
			ui.Textf(c, "%.0f%%", l.morphScrub*100).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(40).TextAlign(ui.End)
		})
		// 在高对比彩条舞台上实时绘制 Platter + Drop 融合过程，直观检视液桥颈部折射与法线连续性
		stage := ui.Box(c.Key("mot-morph-stage")).Height(168).Radius(radiusMD).Clip().Border(1, tk.Hairline)
		u := float32(l.morphScrub)
		stripes := []ui.Color{
			ui.RGB(236, 92, 112), ui.RGB(28, 28, 34), ui.RGB(250, 214, 92), ui.RGB(72, 132, 230),
			ui.RGB(245, 245, 245), ui.RGB(56, 178, 140), ui.RGB(150, 90, 210), ui.RGB(30, 30, 34),
		}
		stage.Children(func() {
			ui.Row(c).Fill().Children(func() {
				for i := range 22 {
					ui.Box(c).Grow(1).FillHeight().Background(stripes[i%len(stripes)])
				}
			})
			// 水滴居中铺展：按舞台实际宽度计算起点，让液桥融合视觉重心落在舞台中央
			stageW := stage.LayoutBounds().W
			if stageW <= 0 {
				stageW = 720
			}
			baseX := max((stageW-360)*0.5, 28)
			drop := ui.Rect{X: baseX, Y: 66, W: 84, H: 36}
			plW := lerp(84, 240, u)
			plH := lerp(36, 128, u)
			plX := lerp(baseX, baseX+112, u)
			plY := 84 - plH/2
			plR := lerp(18, 24, u)
			mergeK := float32(36) * (4 * u * (1 - u)) // 中段液桥融合最强，起止收归零
			ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Material(morphSurface{
				Platter:            ui.Rect{X: plX, Y: plY, W: plW, H: plH},
				PlatterR:           plR,
				Drop:               drop,
				DropR:              18,
				Merge:              mergeK,
				StyleMix:           u,
				Alpha:              1,
				DropInteractive:    true,
				PlatterInteractive: false,
				Rev:                glassRev,
			})
		})
	})

	// 3. sliderLensShader 光学镜片沙盒
	l.labSpecimen(c, "滑块镜片光学折射沙盒", "sliderLensShader · Zoom + Snell + Dispersion", func() {
		ui.Row(c).Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "镜片位置").FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-lens-pos"), &l.lensScrub, 0, 1).Step(0.01).Label("镜片位置").Width(200)
			ui.Text(c, "放大倍率").FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-lens-zoom"), &l.lensZoom, 0, 0.28).Step(0.01).Label("放大倍率").Width(140)
			kitButton(c.Key("mot-lens-auto"), "自动巡航", kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, On: l.lensAutoSweep,
			}).OnClick(func() {
				l.lensAutoSweep = !l.lensAutoSweep
				l.logEvent(fmt.Sprintf("镜片自动巡航 → %v", l.lensAutoSweep))
			})
		})
		lensStage := ui.Box(c.Key("mot-lens-stage")).Height(88).Radius(radiusMD).Clip().Background(tk.SurfaceSubtle).Border(1, tk.Hairline)
		pos := float32(l.lensScrub)
		if l.lensAutoSweep && !reduce {
			phase := lensStage.Loop("lens-sweep", 2800*time.Millisecond, ui.EaseInOut)
			// 0 -> 1 -> 0 往复
			if phase <= 0.5 {
				pos = phase * 2
			} else {
				pos = (1 - phase) * 2
			}
		}
		lensStage.Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Padding(0, 24).Gap(20).Children(func() {
				for _, word := range []string{"SUKIMI", "LIQUID", "GLASS", "128/240", "REFRACT"} {
					ui.Text(c, word).FontSize(fontHead).Bold().FontFeatures("tnum").SingleLine()
				}
			})
		})
		lensStage.DrawOver(func(p *ui.Painter, r ui.Rect) {
			lw, lh := float32(132), float32(52)
			x := r.X + 12 + max(r.W-24-lw, 0)*pos
			y := r.Y + (r.H-lh)/2
			paintSliderLens(p, sliderLensParams{
				box:        ui.Rect{X: x, Y: y, W: lw, H: lh},
				lift:       1,
				zoom:       float32(l.lensZoom),
				rimRatio:   0.38,
				rimMax:     15,
				shiftRatio: 0.90,
				dispersion: 0.20,
			})
		})
	})

	// 4. rowSlide 共享元素指示器 + 整屏主题圆形扩散
	l.labSpecimen(c, "共享元素滑动与整屏主题揭示", "rowSlide · themeShift Circular Clip", func() {
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Padding(4).Gap(4).Radius(radiusMD).Background(tk.SurfaceSubtle).Border(1, tk.Hairline).Children(func() {
				for i, label := range []string{"总览", "细节", "材质", "性能"} {
					on := l.slideTab == i
					b := ui.ButtonBase(c.Key("mot-slide-"+fmt.Sprint(i))).Label(label).Height(32).Padding(0, 14).Radius(8).Center()
					b.Children(func() {
						if on {
							rowSlide(c, "mot-slide-demo", tk.SurfaceSelected, 8)
						}
						w := 400
						if on {
							w = 600
						}
						ui.Text(c, label).FontSize(fontBody).FontWeight(w).SingleLine()
					})
					idx, lbl := i, label
					b.OnClick(func() {
						l.slideTab = idx
						l.logEvent("rowSlide → " + lbl)
					})
				}
			})
			btn := kitButton(c.Key("mot-theme-reveal"), "触发整屏主题圆形扩散", kitButtonOpts{
				Variant: btnGlass, Size: sizeMD, Icon: iconLabSparkles,
			})
			at := btn.Bounds()
			btn.OnClick(func() {
				dark := c.Theme().Dark
				l.host.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
				l.dark = !dark
				l.logEvent("触发整屏 themeShift 圆形扩散")
			})
		})
	})
}
