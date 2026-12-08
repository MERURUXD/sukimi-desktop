package main

import (
	"fmt"
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) overlaysPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. popMorph 水滴形变菜单与弹出面板
	l.labSpecimen(m.LabOvPopMorph(), "SDF Metaball Bridge · Optical Blur · Keyboard Nav", func() {
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.LabOvPopMorphHint()).
			Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
		ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
			// 1a. 玻璃按钮触发 ActionMenu
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			actBtn := kitButton(m.LabOvActionMenu(), kitButtonOpts{
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
				Disabled:  off,
			})
			l.host.actionMenu("lab-action-menu", actBtn, s.AnchorTopStart, m.LabOvActionMenu(), popSource{glass: true}, func() []menuItem {
				return []menuItem{
					{label: m.LibraryCheckUpdates(), icon: iconRefresh, do: act(func() { l.logEvent("ActionMenu → Check updates"); l.host.say(m.LibraryCheckUpdates()) })},
					{label: m.LibrarySameTitleMigrate(), icon: iconMigrate, do: act(func() { l.logEvent("ActionMenu → Migrate") })},
					{label: m.CommonViewDetails(), icon: iconCopy, do: act(func() { l.logEvent("ActionMenu → Details") })},
					{separator: true},
					{label: m.SettingsActionDelete(), icon: iconTrash, danger: true, do: act(func() {
						l.logEvent("ActionMenu → Delete")
						l.host.fail(m.SettingsActionDelete())
					})},
				}
			})

			// 1b. 裸图标按钮触发外部形变菜单
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			bareBtn := kitIconButton(m.LabOvBareMenu(), iconSettings, kitButtonOpts{
				Variant:  btnGhost,
				Size:     sizeMD,
				Disabled: off,
			})
			l.host.choiceMenu("lab-bare-menu", bareBtn, s.AnchorTopStart, m.LabOvBareMenu(), popSource{glass: false}, []menuChoice{
				{label: m.SettingsDefault(), on: true, do: act(func() { l.logEvent("BareMenu → Default") })},
				{label: m.LabStateCompact(), do: act(func() { l.logEvent("BareMenu → Compact") })},
				{label: m.LabCtrlSortUpdated(), gap: true, do: act(func() { l.logEvent("BareMenu → Updated") })},
			})

			// 1c. 富交互 Popover 面板
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			popBtn := kitButton(m.LabOvFilterPopover(), kitButtonOpts{
				Variant:  btnGlass,
				Size:     sizeMD,
				Icon:     iconFilter,
				On:       l.popOpen,
				Disabled: off,
			})
			popBtn.OnClick(act(func() {
				l.popOpen = !l.popOpen
				l.logEvent(fmt.Sprintf("Popover → %v", l.popOpen))
			}))
			popMorph(popBtn, &l.popOpen, &l.popMotion, popSource{glass: true}, menuR,
				func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 8} },
				func(p ui.Element) {
					p.Style(s.Width(300)).Label(m.LabOvFilterPopover()).AutoFocus()
				}, func() {
					ui.Column().Style(s.Padding(16), s.Gap(12)).Children(func() {
						ui.Text(m.LabOvQuickFilter()).Style(s.FontSize(fontTitle), s.FontWeight(600))
						// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
						capsuleTabsWith(&l.popFilterTab, capsuleTabsOpts{Size: sizeSM}, m.CommonAll(), m.DetailStatusOngoing(), m.DetailStatusCompleted())
						ui.Row().Style(s.Align(s.Center)).Children(func() {
							ui.Text(m.LabOvOnlyUnread()).Style(s.FontSize(fontBody), s.Grow(1))
							// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
							toggle(live(func() bool { return l.popOnlyUnread }), act1(func(v bool) { l.popOnlyUnread = v })).Label(m.LabOvOnlyUnread())
						})
						ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
							// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(m.LabOvCoverSize()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
							// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
							slider(&l.popZoom, 40, 100, ui.SliderOptions{Step: 2}).Label(m.LabOvCoverSize()).Style(s.Grow(1))
						})
					})
				})
		})
	})

	// 2. 模态面板 Sheet、确认对话框 Dialog 与右键菜单
	l.labSpecimen(m.LabOvModals(), "openDialog · sheetEnter · menuView", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabOvOpenSheet(), kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sizeMD,
				Icon:     iconLabLayers,
				Disabled: off,
			}).OnClick(act(func() {
				l.sheetOpen = true
				l.logEvent("Open Modal Sheet")
			}))

			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabOvOpenDialog(), kitButtonOpts{
				Variant:  btnSecondary,
				Size:     sizeMD,
				Disabled: off,
			}).OnClick(act(func() {
				l.dialogOpen = true
				l.logEvent("Open Confirmation Dialog")
			}))

			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			ctxArea := kitButton(m.LabOvOpenContext(), kitButtonOpts{
				Variant:  btnGlass,
				Size:     sizeMD,
				Disabled: off,
			})
			ctxArea.OnClick(act(func() {
				l.host.openMenuBelow(ctxArea, "lab-ctx", m.LabOvOpenContext(), []menuItem{
					{label: m.CommonViewDetails(), icon: iconArrowUpRight, do: act(func() { l.logEvent("ContextMenu → Open") })},
					{label: m.UpdatesMarkRead(), icon: iconCheckAll, do: act(func() { l.logEvent("ContextMenu → Mark read") })},
					{separator: true},
					{label: m.SettingsActionDelete(), icon: iconTrash, danger: true, do: act(func() { l.logEvent("ContextMenu → Delete") })},
				})
			}))
		})
	})
}

// overlayDialogs 挂载 Component Lab 的真实 openDialog 模态框（统一经 openDialog 满足 TestOverlaysAreKeyed）。
func (l *labState) overlayDialogs() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	m := locales.In(c.Locale())

	openDialog(&l.sheetOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Style(s.Width(440), s.MaxHeight(520), s.Padding(20, 12, 20, 12), s.Radius(sheetR))).Label(m.LabOvSheetTitle())
		sheetHead(m.LabOvSheetTitle(), act(func() { l.sheetOpen = false }))
		ui.Box().Style(s.Height(10))
		names := [4]string{"正在追更", "完结收藏", "科幻与悬疑", "待补经典"}
		ui.Column().Style(s.Gap(2)).Children(func() {
			for i, name := range names {
				idx := i
				// TODO(mygo 1.0): this handler changes l.sheetChecks[idx], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				kitCheckRow(fmt.Sprintf("lab-sh-chk-%d", i), name, "",
					live(func() bool { return l.sheetChecks[idx] }), func() bool { return false },
					act(func() { l.sheetChecks[idx] = !l.sheetChecks[idx] }),
					func() { kitBadge(fmt.Sprintf("%d", (i+2)*7), toneNeutral) })
			}
		})
		ui.Row().Style(s.Gap(8), s.Margin(18, 8, 0, 8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabOvSheetHint()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			ui.Spacer()
			softPill(m.CommonCancel()).OnClick(act(func() { l.sheetOpen = false }))
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.CommonDone(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Style(s.Padding(0, 20)).
				OnClick(func() {
					l.sheetOpen = false
					l.logEvent("Sheet saved")
					l.host.say(m.CommonDone())
				})
		})
	})

	openDialog(&l.dialogOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Style(s.Width(440), s.Padding(20, 12), s.Radius(sheetR))).Label(m.LabOvDialogTitle())
		ui.Text(m.LabOvDialogTitle()).Style(s.FontSize(fontTitle), s.FontWeight(s.Bold), s.Margin(0, rowPadX))
		ui.RadioGroup(func() {
			kitRadioRow("lab-dlg-tray", &l.dialogChoice, "tray", m.CloseMinimizeToTray(), "", false)
			kitRadioRow("lab-dlg-quit", &l.dialogChoice, "quit", m.CloseQuitSukimi(), "", false)
		}).Style(s.Gap(2), s.Margin(14, 0, 0, 0))
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.LabOvDialogHint()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.Margin(12, rowPadX, 0, rowPadX))
		ui.Row().Style(s.Gap(8), s.Margin(18, 8, 0, 8)).Children(func() {
			ui.Spacer()
			softPill(m.CommonCancel()).OnClick(act(func() { l.dialogOpen = false }))
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabOvConfirm(), kitButtonOpts{Variant: btnPrimary, Size: sizeMD}).Style(s.Padding(0, 20)).
				OnClick(func() {
					l.dialogOpen = false
					l.logEvent("Dialog → " + l.dialogChoice)
				})
		})
	})
}

func (l *labState) feedbackPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	off := l.forceDisabled

	// 1. 玻璃胶囊提示条 Toast 触发器
	l.labSpecimen(m.LabFbToasts(), "toastView · Auto-Fade · Floor-Aware", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabFbToastInfo(), kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.say(m.LabFbToastInfo())
					l.logEvent("Toast → Info")
				})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabFbToastAction(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.toast(ui.Toast{
						ID:      "lab-undo",
						Title:   m.LabFbToastAction(),
						Action:  m.SettingsActionUndo(),
						Timeout: 5 * time.Second,
					})
					l.logEvent("Toast → Action")
				})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabFbToastError(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: off}).
				OnClick(func() {
					l.host.fail(m.LabFbToastError())
					l.logEvent("Toast → Error")
				})
		})
	})

	// 2. 语义徽章、状态点与行内横幅
	l.labSpecimen(m.LabFbBadges(), "kitBadge · kitStatusDot · kitBanner", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			kitBadge("Neutral · 12", toneNeutral)
			kitBadge("Accent · 3", toneAccent)
			kitBadge(m.SettingsServerConnected(), toneSuccess)
			kitBadge(m.UpdatesQueued(), toneWarning)
			kitBadge(m.SettingsServerDisconnected(), toneDanger)
			kitBadge("Liquid Glass", toneGlass)
		})
		ui.Row().Style(s.Wrap(true), s.Gap(18), s.Align(s.Center), s.Margin(4, 0, 0, 0)).Children(func() {
			kitStatusDot(m.NavLiveOnline(), toneSuccess)
			kitStatusDot(m.UpdatesQueued(), toneWarning)
			kitStatusDot(m.NavLiveOffline(), toneNeutral)
			kitStatusDot(m.SettingsServerDisconnected(), toneDanger)
		})
		ui.Column().Style(s.Gap(8), s.Margin(6, 0, 0, 0)).Children(func() {
			kitBanner(m.SettingsServerConnected(), m.ServerLocal(), toneSuccess, nil)
			kitBanner(m.ServerLost(), m.ServerLostReadOffline(), toneWarning, func() {
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.CommonRetry(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → Warning") })
			})
			kitBanner(m.UpdatesLoadFailed(m.SettingsServerDisconnected()), "", toneDanger, func() {
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.CommonRetry(), kitButtonOpts{Variant: btnDanger, Size: sizeSM}).
					OnClick(func() { l.logEvent("Banner → Retry") })
			})
		})
	})

	// 3. 进度条与 GPU 扫光骨架屏
	l.labSpecimen(m.LabFbProgress(), "kitProgressBar · kitShimmerShader", func() {
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabFbDetProgress()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.Width(84))
				// TODO(mygo 1.0): kitProgressBar no longer takes a context: give the key to the element it makes with .Key
				kitProgressBar(float32(l.progressVal), 6)
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%.0f%%", l.progressVal*100).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.Width(40), s.TextAlign(s.End))
			})
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabFbAdjustProgress()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.Width(84))
				// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
				slider(&l.progressVal, 0, 1, ui.SliderOptions{Step: 0.02}).Label(m.LabFbAdjustProgress()).Style(s.Width(240))
			})
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabFbIndetProgress()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.Width(84))
				// TODO(mygo 1.0): kitProgressBar no longer takes a context: give the key to the element it makes with .Key
				kitProgressBar(-1, 6)
			})
		})

		// 骨架屏组合
		ui.Row().Style(s.Wrap(true), s.Gap(16), s.Margin(8, 0, 0, 0), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Grow(1), s.Basis(260), s.Gap(12), s.Align(s.Center), s.Padding(12), s.Radius(rowR), s.Background(tk.SurfaceSubtle)).Children(func() {
				// TODO(mygo 1.0): kitSkeleton no longer takes a context: give the key to the element it makes with .Key
				kitSkeleton(42, 56, miniR)
				ui.Column().Style(s.Grow(1), s.Gap(8)).Children(func() {
					// TODO(mygo 1.0): kitSkeleton no longer takes a context: give the key to the element it makes with .Key
					kitSkeleton(0, 14, 7)
					// TODO(mygo 1.0): kitSkeleton no longer takes a context: give the key to the element it makes with .Key
					kitSkeleton(120, 10, 5)
				})
			})
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				spinner().Style(s.Width(18), s.Height(18))
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabFbSpinnerLabel()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			})
		})
	})

	// 4. 应用共用空态与报错块（loadstate.go）
	l.labSpecimen(m.LabFbLoadStates(), "loadstate.go · emptyBlock · failBlock · pageProblem", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(20), s.Align(s.Start)).Children(func() {
			// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Grow(1), s.Basis(220), s.Gap(8), s.Padding(14), s.Radius(rowR), s.Background(tk.SurfaceSubtle)).Children(func() {
				emptyBlock(m.LibraryEmpty(), m.LibraryNoLibrary())
			})
			// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Grow(1), s.Basis(220), s.Gap(10), s.Padding(14), s.Radius(rowR), s.Background(tk.SurfaceSubtle)).Children(func() {
				failBlock(m.ServerLost(), func() { l.logEvent("failBlock → Retry") })
			})
		})
		pageProblem(m.ServerLost(), func() { l.logEvent("pageProblem → Retry") })
	})
}

type labSpringKey int

func (l *labState) motionPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	reduce := kitPrefs().ReduceMotion

	// 1. 三档弹簧物理对比轨道
	l.labSpecimen(m.LabMotSprings(), "Snappy · Fluid · Settle", func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabMotFireSprings(), kitButtonOpts{
				Variant: btnPrimary, Size: sizeSM, Icon: iconPlay,
			}).OnClick(act(func() {
				l.springFired = !l.springFired
				l.logEvent("Springs triggered")
			}))
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabMotSpringsHint()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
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
		ui.Column().Style(s.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, tr := range tracks {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Width(210), s.NoShrink(true), s.Gap(1)).Children(func() {
						ui.Text(tr.name).Style(s.FontSize(fontBody), s.FontWeight(600))
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr.spec).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
					})
					// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					lane := ui.Box().Key("mot-lane-"+fmt.Sprint(i)).Style(s.Grow(1), s.Height(28), s.Radius(14), s.Background(tk.SurfaceSubtle))
					anim := ui.NewAnimated(0, ui.Animation{Spring: tr.opt})
					ui.Watch(live(func() float32 { return target }), func(v, _ float32) {
						if reduce {
							anim.Jump(v)
						} else {
							anim.Set(v)
						}
					})
					ui.Effect(func() { anim.Get(); lane.Repaint() })
					lane.Draw(func(pt *ui.Painter, r ui.Rect) {
						pad := float32(4)
						kw := float32(44)
						kh := r.H - 2*pad
						p := anim.Peek()
						x := r.X + pad + (r.W-2*pad-kw)*p
						pt.Fill(ui.Rect{X: x, Y: r.Y + pad, W: kw, H: kh}, tk.Accent, kh/2)
					})
				})
			}
		})
	})

	// 2. 可拖动检视的 SDF 水滴融合形变沙盒（morphSurface）
	l.labSpecimen(m.LabMotMorphSandbox(), "morphSurface · Continuous Metaball Merge", func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabMotMorphProgress()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
			slider(&l.morphScrub, 0, 1, ui.SliderOptions{Step: 0.01}).Label(m.LabMotMorphProgress()).Style(s.Width(240))
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%.0f%%", l.morphScrub*100).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.Width(40), s.TextAlign(s.End))
		})
		// 在高对比彩条舞台上实时绘制 Platter + Drop 融合过程，直观检视液桥颈部折射与法线连续性
		stage := ui.Box().Key("mot-morph-stage").Style(s.Height(168), s.Radius(radiusMD), s.Overflow(s.Clip))
		u := float32(l.morphScrub)
		stripes := []s.Color{
			s.RGB(236, 92, 112), s.RGB(28, 28, 34), s.RGB(250, 214, 92), s.RGB(72, 132, 230),
			s.RGB(245, 245, 245), s.RGB(56, 178, 140), s.RGB(150, 90, 210), s.RGB(30, 30, 34),
		}
		stage.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				for i := range 22 {
					// TODO(mygo 1.0): .Background(stripes[i%len(stripes)]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.Background(stripes[i%len(stripes)]))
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
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)).Material(morphSurface{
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
	l.labSpecimen(m.LabMotLensSandbox(), "sliderLensShader · Zoom + Snell + Dispersion", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(14), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabMotLensPos()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
			slider(&l.lensScrub, 0, 1, ui.SliderOptions{Step: 0.01}).Label(m.LabMotLensPos()).Style(s.Width(200))
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabMotLensZoom()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
			slider(&l.lensZoom, 0, 0.28, ui.SliderOptions{Step: 0.01}).Label(m.LabMotLensZoom()).Style(s.Width(140))
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(m.LabMotLensAuto(), kitButtonOpts{
				Variant: btnSecondary, Size: sizeSM, On: l.lensAutoSweep,
			}).OnClick(act(func() {
				l.lensAutoSweep = !l.lensAutoSweep
				l.logEvent(fmt.Sprintf("Auto sweep → %v", l.lensAutoSweep))
			}))
		})
		// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		lensStage := ui.Box().Key("mot-lens-stage").Style(s.Height(88), s.Radius(radiusMD), s.Overflow(s.Clip), s.Background(tk.SurfaceSubtle))
		posSig := ui.NewSignal(float32(l.lensScrub))
		ui.Watch(live(func() float32 { return float32(l.lensScrub) }), func(v, _ float32) {
			if !l.lensAutoSweep || reduce {
				posSig.Set(v)
			}
		})
		if !reduce {
			ui.OnFrame(func(frame ui.Frame) bool {
				if !l.lensAutoSweep {
					return false
				}
				ms := float64(frame.Now.UnixNano() / 1e6)
				cycle := math.Mod(ms/2800, 1)
				phase := float32(cycle)
				if phase <= 0.5 {
					posSig.Set(phase * 2)
				} else {
					posSig.Set((1 - phase) * 2)
				}
				lensStage.Repaint()
				return true
			}).Start()
		}
		lensStage.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Padding(0, 24), s.Gap(20)).Children(func() {
				for _, word := range []string{"SUKIMI", "LIQUID", "GLASS", "128/240", "REFRACT"} {
					ui.Text(word).Style(s.FontSize(fontHead), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.SingleLine(true))
				}
			})
		})
		lensStage.DrawOver(func(p *ui.Painter, r ui.Rect) {
			lw, lh := float32(132), float32(52)
			x := r.X + 12 + max(r.W-24-lw, 0)*posSig.Peek()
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
	l.labSpecimen(m.LabMotSlideAndReveal(), "rowSlide · themeShift Circular Clip", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(16), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Padding(4), s.Gap(4), s.Radius(radiusMD), s.Background(tk.SurfaceSubtle)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, label := range []string{m.LabNavFoundations(), m.LabNavControls(), m.LabNavOverlays(), m.LabNavMotion()} {
					on := l.slideTab == i
					b := ui.ButtonBase().Key("mot-slide-"+fmt.Sprint(i)).Label(label).Style(s.Height(32), s.Padding(0, 14), s.Radius(8), s.Align(s.Center), s.Justify(s.Center))
					b.Children(func() {
						if on {
							rowSlide("mot-slide-demo", tk.SurfaceSelected, 8)
						}
						w := 400
						if on {
							w = 600
						}
						ui.Text(label).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(w)), s.SingleLine(true))
					})
					idx, lbl := i, label
					b.OnClick(act(func() {
						l.slideTab = idx
						l.logEvent("rowSlide → " + lbl)
					}))
				}
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			btn := kitButton(m.LabMotThemeReveal(), kitButtonOpts{
				Variant: btnGlass, Size: sizeMD, Icon: iconLabSparkles,
			})
			at := btn.Bounds()
			btn.OnClick(act(func() {
				dark := c.Theme().Dark
				l.host.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
				l.dark = !dark
				l.logEvent("themeShift reveal")
			}))
		})
	})
}
