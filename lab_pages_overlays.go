package main

import (
	"fmt"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (l *labState) overlaysPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. popMorph 水滴形变菜单与弹出面板
	l.labSpecimen(c, m.LabOvPopMorph(), "SDF Metaball Bridge · Optical Blur · Keyboard Nav", func() {
		ui.Text(c, m.LabOvPopMorphHint()).
			FontSize(fontSmall).TextColor(tk.InkMuted)
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			// 1a. 玻璃按钮触发 ActionMenu
			actBtn := kitButton(c.Key("ov-action-btn"), m.LabOvActionMenu(), kitButtonOpts{
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
				Disabled:  off,
			})
			l.host.actionMenu(c, "lab-action-menu", actBtn, ui.AnchorTopStart, m.LabOvActionMenu(), popSource{glass: true}, func() []menuItem {
				return []menuItem{
					{label: m.LibraryCheckUpdates(), icon: iconRefresh, do: func() { l.logEvent("ActionMenu → Check updates"); l.host.say(m.LibraryCheckUpdates()) }},
					{label: m.LibrarySameTitleMigrate(), icon: iconMigrate, do: func() { l.logEvent("ActionMenu → Migrate") }},
					{label: m.CommonViewDetails(), icon: iconCopy, do: func() { l.logEvent("ActionMenu → Details") }},
					{separator: true},
					{label: m.SettingsActionDelete(), icon: iconTrash, danger: true, do: func() {
						l.logEvent("ActionMenu → Delete")
						l.host.fail(m.SettingsActionDelete())
					}},
				}
			})

			// 1b. 裸图标按钮触发外部形变菜单
			bareBtn := kitIconButton(c.Key("ov-bare-btn"), m.LabOvBareMenu(), iconSettings, kitButtonOpts{
				Variant:  btnGhost,
				Size:     sizeMD,
				Disabled: off,
			})
			l.host.choiceMenu(c, "lab-bare-menu", bareBtn, ui.AnchorTopStart, m.LabOvBareMenu(), popSource{glass: false}, []menuChoice{
				{label: m.SettingsDefault(), on: true, do: func() { l.logEvent("BareMenu → Default") }},
				{label: m.LabStateCompact(), do: func() { l.logEvent("BareMenu → Compact") }},
				{label: m.LabCtrlSortUpdated(), gap: true, do: func() { l.logEvent("BareMenu → Updated") }},
			})

			// 1c. 富交互 Popover 面板
			popBtn := kitButton(c.Key("ov-pop-btn"), m.LabOvFilterPopover(), kitButtonOpts{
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
				p.AttachTo(popBtn, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(8, 0, 0, 0).Width(300).Label(m.LabOvFilterPopover()).AutoFocus()
			}, func() {
				ui.Column(c).Padding(16).Gap(12).Children(func() {
					ui.Text(c, m.LabOvQuickFilter()).FontSize(fontTitle).FontWeight(600)
					capsuleTabs(c.Key("ov-pop-tabs"), &l.popFilterTab, m.CommonAll(), m.DetailStatusOngoing(), m.DetailStatusCompleted())
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.LabOvOnlyUnread()).FontSize(fontBody).Grow(1)
						toggle(c.Key("ov-pop-unread"), &l.popOnlyUnread).Label(m.LabOvOnlyUnread())
					})
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.LabOvCoverSize()).FontSize(fontSmall).TextColor(tk.InkMuted)
						slider(c.Key("ov-pop-zoom"), &l.popZoom, 40, 100).Step(2).Label(m.LabOvCoverSize()).Grow(1)
					})
				})
			})
		})
	})

	// 2. 模态面板 Sheet、确认对话框 Dialog 与右键菜单
	l.labSpecimen(c, m.LabOvModals(), "openDialog · sheetEnter · menuView", func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("ov-open-sheet"), m.LabOvOpenSheet(), kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sizeMD,
				Icon:     iconLabLayers,
				Disabled: off,
			}).OnClick(func() {
				l.sheetOpen = true
				l.logEvent("Open Modal Sheet")
			})

			kitButton(c.Key("ov-open-dialog"), m.LabOvOpenDialog(), kitButtonOpts{
				Variant:  btnSecondary,
				Size:     sizeMD,
				Disabled: off,
			}).OnClick(func() {
				l.dialogOpen = true
				l.logEvent("Open Confirmation Dialog")
			})

			ctxArea := kitButton(c.Key("ov-ctx-btn"), m.LabOvOpenContext(), kitButtonOpts{
				Variant:  btnGlass,
				Size:     sizeMD,
				Disabled: off,
			})
			ctxArea.OnClick(func() {
				l.host.openMenuBelow(ctxArea, "lab-ctx", m.LabOvOpenContext(), []menuItem{
					{label: m.CommonViewDetails(), icon: iconArrowUpRight, do: func() { l.logEvent("ContextMenu → Open") }},
					{label: m.UpdatesMarkRead(), icon: iconCheckAll, do: func() { l.logEvent("ContextMenu → Mark read") }},
					{separator: true},
					{label: m.SettingsActionDelete(), icon: iconTrash, danger: true, do: func() { l.logEvent("ContextMenu → Delete") }},
				})
			})
		})
	})
}

// overlayDialogs 挂载 Component Lab 的真实 openDialog 模态框（统一经 openDialog 满足 TestOverlaysAreKeyed）。
func (l *labState) overlayDialogs(c *ui.Context) {
	t := c.Theme()
	tk := kitTokens(c)
	m := locales.In(c.Locale())

	openDialog(c, "lab-sheet", &l.sheetOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).MaxHeight(520).Padding(20, 12, 20, 12).Radius(sheetR)).Label(m.LabOvSheetTitle())
		sheetHead(c, m.LabOvSheetTitle(), func() { l.sheetOpen = false })
		ui.Box(c).Height(10)
		names := [4]string{"正在追更", "完结收藏", "科幻与悬疑", "待补经典"}
		ui.Column(c).Gap(2).Children(func() {
			for i, name := range names {
				idx := i
				if kitCheckRow(c, fmt.Sprintf("lab-sh-chk-%d", i), name, "", l.sheetChecks[i], false, func() {
					kitBadge(c, fmt.Sprintf("%d", (i+2)*7), toneNeutral)
				}).Clicked() {
					l.sheetChecks[idx] = !l.sheetChecks[idx]
				}
			}
		})
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.LabOvSheetHint()).FontSize(fontSmall).TextColor(tk.InkMuted)
			ui.Spacer(c)
			softPill(c, m.CommonCancel()).OnClick(func() { l.sheetOpen = false })
			kitButton(c.Key("lab-sh-done"), m.CommonDone(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Padding(0, 20).
				OnClick(func() {
					l.sheetOpen = false
					l.logEvent("Sheet saved")
					l.host.say(m.CommonDone())
				})
		})
	})

	openDialog(c, "lab-dialog", &l.dialogOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).Padding(22, 12, 20, 12).Radius(sheetR)).Label(m.LabOvDialogTitle())
		ui.Text(c, m.LabOvDialogTitle()).FontSize(fontTitle).Bold().Margin(0, 10)
		ui.RadioGroup(c, func() {
			kitRadioRow(c, "lab-dlg-tray", &l.dialogChoice, "tray", m.CloseMinimizeToTray(), "", false)
			kitRadioRow(c, "lab-dlg-quit", &l.dialogChoice, "quit", m.CloseQuitSukimi(), "", false)
		}).Gap(2).Margin(14, 0, 0, 0)
		ui.Text(c, m.LabOvDialogHint()).FontSize(fontSmall).TextColor(tk.InkMuted).Margin(12, 10, 0, 10)
		ui.Row(c).Gap(8).Margin(18, 8, 0, 8).Children(func() {
			ui.Spacer(c)
			softPill(c, m.CommonCancel()).OnClick(func() { l.dialogOpen = false })
			kitButton(c.Key("lab-dlg-ok"), m.LabOvConfirm(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Padding(0, 20).
				OnClick(func() {
					l.dialogOpen = false
					l.logEvent("Dialog → " + l.dialogChoice)
				})
		})
	})
}

func (l *labState) feedbackPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 玻璃胶囊提示条 Toast 触发器
	l.labSpecimen(c, m.LabFbToasts(), "toastView · Auto-Fade · Floor-Aware", func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("fb-toast-info"), m.LabFbToastInfo(), kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.say(m.LabFbToastInfo())
					l.logEvent("Toast → Info")
				})
			kitButton(c.Key("fb-toast-action"), m.LabFbToastAction(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.toast(ui.Toast{
						ID:      "lab-undo",
						Title:   m.LabFbToastAction(),
						Action:  m.SettingsActionUndo(),
						Timeout: 5 * time.Second,
					})
					l.logEvent("Toast → Action")
				})
			kitButton(c.Key("fb-toast-err"), m.LabFbToastError(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.fail(m.LabFbToastError())
					l.logEvent("Toast → Error")
				})
		})
	})

	// 2. 语义徽章、状态点与行内横幅
	l.labSpecimen(c, m.LabFbBadges(), "kitBadge · kitStatusDot · kitBanner", func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			kitBadge(c, "Neutral · 12", toneNeutral)
			kitBadge(c, "Accent · 3", toneAccent)
			kitBadge(c, m.SettingsServerConnected(), toneSuccess)
			kitBadge(c, m.UpdatesQueued(), toneWarning)
			kitBadge(c, m.SettingsServerDisconnected(), toneDanger)
			kitBadge(c, "Liquid Glass", toneGlass)
		})
		ui.Row(c).Wrap().Gap(18).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			kitStatusDot(c, m.NavLiveOnline(), toneSuccess)
			kitStatusDot(c, m.UpdatesQueued(), toneWarning)
			kitStatusDot(c, m.NavLiveOffline(), toneNeutral)
			kitStatusDot(c, m.SettingsServerDisconnected(), toneDanger)
		})
		ui.Column(c).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			kitBanner(c, m.SettingsServerConnected(), m.ServerLocal(), toneSuccess, nil)
			kitBanner(c, m.ServerLost(), m.ServerLostReadOffline(), toneWarning, func() {
				kitButton(c.Key("fb-banner-act"), m.CommonRetry(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → Warning") })
			})
			kitBanner(c, m.UpdatesLoadFailed(m.SettingsServerDisconnected()), "", toneDanger, func() {
				kitButton(c.Key("fb-banner-retry"), m.CommonRetry(), kitButtonOpts{Variant: btnDanger, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → Retry") })
			})
		})
	})

	// 3. 进度条与 GPU 扫光骨架屏
	l.labSpecimen(c, m.LabFbProgress(), "kitProgressBar · kitShimmerShader", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabFbDetProgress()).FontSize(fontSmall).TextColor(tk.InkMuted).Width(84)
				kitProgressBar(c.Key("fb-prog-det"), float32(l.progressVal), 6)
				ui.Textf(c, "%.0f%%", l.progressVal*100).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(40).TextAlign(ui.End)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabFbAdjustProgress()).FontSize(fontSmall).TextColor(tk.InkMuted).Width(84)
				slider(c.Key("fb-prog-sl"), &l.progressVal, 0, 1).Step(0.02).Label(m.LabFbAdjustProgress()).Width(240)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.LabFbIndetProgress()).FontSize(fontSmall).TextColor(tk.InkMuted).Width(84)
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
				ui.Text(c, m.LabFbSpinnerLabel()).FontSize(fontSmall).TextColor(tk.InkMuted)
			})
		})
	})

	// 4. 应用共用空态与报错块（loadstate.go）
	l.labSpecimen(c, m.LabFbLoadStates(), "loadstate.go · emptyBlock · failBlock · pageProblem", func() {
		ui.Row(c).Wrap().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(220).Gap(8).Padding(14).Radius(rowR).Background(tk.SurfaceSubtle).Children(func() {
				emptyBlock(c, m.LibraryEmpty(), m.LibraryNoLibrary())
			})
			ui.Column(c).Grow(1).Basis(220).Gap(10).Padding(14).Radius(rowR).Background(tk.SurfaceSubtle).Children(func() {
				failBlock(c, m.ServerLost(), func() { l.logEvent("failBlock → Retry") })
			})
		})
		pageProblem(c, m.ServerLost(), func() { l.logEvent("pageProblem → Retry") })
	})
}

type labSpringKey int

func (l *labState) motionPage(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	reduce := kitPrefs(c).ReduceMotion

	// 1. 三档弹簧物理对比轨道
	l.labSpecimen(c, m.LabMotSprings(), "Snappy · Fluid · Settle", func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			kitButton(c.Key("mot-spring-go"), m.LabMotFireSprings(), kitButtonOpts{
				Variant: btnPrimary, Size: sizeSM, Icon: iconPlay,
			}).OnClick(func() {
				l.springFired = !l.springFired
				l.logEvent("Springs triggered")
			})
			ui.Text(c, m.LabMotSpringsHint()).FontSize(fontSmall).TextColor(tk.InkMuted)
		})

		tracks := []struct {
			name, spec string
			opt        ui.SpringOptions
		}{
			{"kitSpringSnappy", "200ms · Bounce 0.10", kitSpringSnappy},
			{"kitSpringFluid", "260ms · Bounce 0.12", kitSpringFluid},
			{"kitSpringSettle", "220ms · Bounce 0.00", kitSpringSettle},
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
	l.labSpecimen(c, m.LabMotMorphSandbox(), "morphSurface · Continuous Metaball Merge", func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.LabMotMorphProgress()).FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-morph-scrub"), &l.morphScrub, 0, 1).Step(0.01).Label(m.LabMotMorphProgress()).Width(240)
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
	l.labSpecimen(c, m.LabMotLensSandbox(), "sliderLensShader · Zoom + Snell + Dispersion", func() {
		ui.Row(c).Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.LabMotLensPos()).FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-lens-pos"), &l.lensScrub, 0, 1).Step(0.01).Label(m.LabMotLensPos()).Width(200)
			ui.Text(c, m.LabMotLensZoom()).FontSize(fontSmall).TextColor(tk.InkMuted)
			slider(c.Key("mot-lens-zoom"), &l.lensZoom, 0, 0.28).Step(0.01).Label(m.LabMotLensZoom()).Width(140)
			kitButton(c.Key("mot-lens-auto"), m.LabMotLensAuto(), kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, On: l.lensAutoSweep,
			}).OnClick(func() {
				l.lensAutoSweep = !l.lensAutoSweep
				l.logEvent(fmt.Sprintf("Auto sweep → %v", l.lensAutoSweep))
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
	l.labSpecimen(c, m.LabMotSlideAndReveal(), "rowSlide · themeShift Circular Clip", func() {
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Padding(4).Gap(4).Radius(radiusMD).Background(tk.SurfaceSubtle).Border(1, tk.Hairline).Children(func() {
				for i, label := range []string{m.LabNavFoundations(), m.LabNavControls(), m.LabNavOverlays(), m.LabNavMotion()} {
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
			btn := kitButton(c.Key("mot-theme-reveal"), m.LabMotThemeReveal(), kitButtonOpts{
				Variant: btnGlass, Size: sizeMD, Icon: iconLabSparkles,
			})
			at := btn.Bounds()
			btn.OnClick(func() {
				dark := c.Theme().Dark
				l.host.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
				l.dark = !dark
				l.logEvent("themeShift reveal")
			})
		})
	})
}
