package main

import (
	"fmt"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) controlsPage() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	sz := l.activeSize()
	off := l.forceDisabled
	loading := l.forceLoading

	// 1. 按钮层级矩阵
	l.labSpecimen(m.LabCtrlButtons(), "6 Variants · Optical Padding · Press Micro-Scale", func() {
		primaryLabel := l.copy("开始阅读", "继续阅读第 128 话", "继续阅读《超长作品标题测试：跨越星海的旅途与回响》第 128 话", "Start Reading")
		glassLabel := l.copy("筛选与排序", "按最近更新筛选书库", "按最近更新与未读状态筛选当前全部书库作品", "Filter & Sort")
		secLabel := l.copy("次要操作", "管理离线副本存储", "管理本地缓存与离线阅读副本存储目录", "Secondary")
		ghostLabel := l.copy("重置", "恢复默认布局", "恢复所有小组件与工具栏默认布局设置", "Reset")
		dangerLabel := l.copy("移除书库", "永久删除本地副本", "永久删除此作品及其全部分卷的本地离线副本", "Remove")
		linkLabel := l.copy("查看全部", "打开分类管理", "前往设置中的书库分类与标签管理页面", "View All")

		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(primaryLabel, kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sz,
				Icon:     iconPlay,
				Disabled: off,
				Loading:  loading,
			}).OnClick(func() {
				l.logEvent("Primary 按钮触发")
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(l.copy("封面强调色", "封面提取主色", "封面提取高饱和主色主按钮压力测试", "Cover Accent"), kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sz,
				Icon:     iconLabSparkles,
				Disabled: off,
				Loading:  loading,
				Accent:   hsl(214, 0.72, pickAlpha(tk.Dark, 0.72, 0.38)),
				OnAccent: pickAccentInk(tk.Dark),
			}).OnClick(func() {
				l.logEvent("Cover Accent 主按钮触发")
			})
			// TODO(mygo 1.0): this handler changes l.btnSelected, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(glassLabel, kitButtonOpts{
				Variant:   btnGlass,
				Size:      sz,
				Icon:      iconFilter,
				TrailIcon: iconChevronsUpDown,
				On:        l.btnSelected,
				Disabled:  off,
				Loading:   loading,
			}).OnClick(func() {
				l.btnSelected = !l.btnSelected
				l.logEvent(fmt.Sprintf("Glass 按钮切换选中态 → %v", l.btnSelected))
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(secLabel, kitButtonOpts{
				Variant:  btnSecondary,
				Size:     sz,
				On:       l.btnSelected,
				Disabled: off,
				Loading:  loading,
			}).OnClick(func() {
				l.logEvent("Secondary 按钮触发")
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(ghostLabel, kitButtonOpts{
				Variant:  btnGhost,
				Size:     sz,
				Icon:     iconRefresh,
				Disabled: off,
				Loading:  loading,
			}).OnClick(func() {
				l.logEvent("Ghost 按钮触发")
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(dangerLabel, kitButtonOpts{
				Variant:  btnDanger,
				Size:     sz,
				Icon:     iconTrash,
				Disabled: off,
				Loading:  loading,
			}).OnClick(func() {
				l.logEvent("Danger 按钮触发")
			})
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton(linkLabel, kitButtonOpts{
				Variant:  btnLink,
				Disabled: off,
			}).OnClick(func() {
				l.logEvent("Link 按钮触发")
			})
		})

		// 尺寸标尺对比行：SM (32) vs MD (36) vs LG (44)
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center), s.Margin(4, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabCtrlSizeScale()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton("SM · 32", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: off}).
				OnClick(func() { l.logEvent("sizeSM 32 DIP") })
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton("MD · 36", kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("sizeMD 36 DIP") })
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			kitButton("LG · 44", kitButtonOpts{Variant: btnPrimary, Size: sizeLG, Disabled: off}).
				OnClick(func() { l.logEvent("sizeLG 44 DIP") })
		})
	})

	// 2. 图标按钮与角标
	l.labSpecimen(m.LabCtrlIconButtons(), "Circular · 30 / 32 / 36 DIP", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.LabCtrlRefresh(), iconRefresh, kitButtonOpts{
				Variant: btnGlass, Size: sz, Disabled: off, Loading: loading,
			}).OnClick(func() { l.logEvent("Icon Glass") })
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			ib := kitIconButton(m.LabCtrlFilterOn(), iconFilter, kitButtonOpts{
				Variant: btnGlass, Size: sz, On: true, Disabled: off,
			})
			ib.Children(func() { countDot("3") })
			ib.OnClick(func() { l.logEvent("Icon Glass (Badge)") })

			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.LabCtrlStartReading(), iconPlay, kitButtonOpts{
				Variant: btnPrimary, Size: sz, Disabled: off, Loading: loading,
			}).OnClick(func() { l.logEvent("Icon Primary") })
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.LabCtrlMultiSelect(), iconMulti, kitButtonOpts{
				Variant: btnSecondary, Size: sz, On: l.btnSelected, Disabled: off,
			}).OnClick(func() {
				l.btnSelected = !l.btnSelected
				l.logEvent("Icon Secondary")
			})
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.LabCtrlRename(), iconRename, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: off,
			}).OnClick(func() { l.logEvent("Icon Ghost") })
			// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
			kitIconButton(m.LabCtrlDeleteItem(), iconTrash, kitButtonOpts{
				Variant: btnDanger, Size: sz, Disabled: off,
			}).OnClick(func() { l.logEvent("Icon Danger") })
		})
	})

	// 3. 液态镜片控件组：开关、滑块、分段选择器
	l.labSpecimen(m.LabCtrlLensGroup(), "sliderLensShader · Rubberband Stretch", func() {
		ui.Row().Style(s.Wrap(true), s.Gap(24), s.Align(s.Start)).Children(func() {
			// 开关组
			ui.Column().Style(s.Grow(1), s.Basis(240), s.Gap(10)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabCtrlToggleHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					lbl := l.copy("自动检查更新", "启动时自动检查书库章节更新", "启动与唤醒后在后台自动静默检查书库内所有作品的章节更新", "Auto check updates")
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if toggle(&l.toggleA).Label(lbl).Disabled(off).Changed() {
						l.logEvent(fmt.Sprintf("Toggle A → %v", l.toggleA))
					}
					ui.Text(lbl).Style(s.FontSize(fontBody), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					lbl := l.copy("仅提醒特别关心", "只推送特别关心作品的新话提醒", "仅在特别关心标记作品更新且窗口未聚焦时发送系统通知", "Favorites only")
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if toggle(&l.toggleB).Label(lbl).Disabled(off).Changed() {
						l.logEvent(fmt.Sprintf("Toggle B → %v", l.toggleB))
					}
					ui.Text(lbl).Style(s.FontSize(fontBody), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					sw := toggle(&l.toggleC).Label(m.LabCtrlDisabledRef()).Disabled(true)
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					sw.Style(ui.LiveOpacity(0.45))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.LabCtrlDisabledRef()).Style(s.FontSize(fontBody), s.TextColor(tk.InkMuted), s.SingleLine(true))
				})
			})

			// 滑块组
			ui.Column().Style(s.Grow(1), s.Basis(280), s.Gap(12)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabCtrlSliderHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if slider(&l.sliderVal, 0, 100).Step(1).Label(m.LabCtrlMainSlider()).Disabled(off).Style(s.Grow(1)).Changed() {
						l.logEvent(fmt.Sprintf("Slider → %.0f%%", l.sliderVal))
					}
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%.0f%%", l.sliderVal).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.Width(40), s.TextAlign(s.End))
				})
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if slider(&l.sliderBright, 30, 100).Step(5).Label(m.LabCtrlBrightness()).Disabled(off).Style(s.Grow(1)).Changed() {
						l.logEvent(fmt.Sprintf("Brightness → %.0f%%", l.sliderBright))
					}
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%.0f%%", l.sliderBright).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.Width(40), s.TextAlign(s.End))
				})
			})
		})

		// 分段选择器
		ui.Column().Style(s.Gap(10), s.Margin(4, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabCtrlTabsHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted))
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
				seg3Labels := []string{
					l.copy("全部", "全部作品", "全部书库与稍后再看作品", "All"),
					l.copy("未读", "尚未读完", "仍有未读章节的作品", "Unread"),
					l.copy("离线", "本机副本", "已下载到本机缓存的离线副本", "Offline"),
				}
				// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabsWith(&l.seg3, capsuleTabsOpts{Size: sz}, seg3Labels...).Disabled(off).Changed() {
					l.logEvent("Tabs 3 → " + seg3Labels[l.seg3])
				}
				seg4Labels := []string{m.LabCtrlSinglePage(), m.LabCtrlDoublePage(), m.LabCtrlStrip(), m.LabCtrlFitWidth()}
				// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabsWith(&l.seg4, capsuleTabsOpts{Size: sz}, seg4Labels...).Disabled(off).Changed() {
					l.logEvent("Tabs 4 → " + seg4Labels[l.seg4])
				}
			})
			// 尺寸标尺对比行：SM (32) vs MD (36) vs LG (44)
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center), s.Margin(2, 0, 0, 0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabCtrlSizeScale()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
				// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabsWith(&l.segSM, capsuleTabsOpts{Size: sizeSM}, "SM", "32", "DIP").Disabled(off).Changed() {
					l.logEvent(fmt.Sprintf("Tabs SM → %d", l.segSM))
				}
				// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabsWith(&l.segMD, capsuleTabsOpts{Size: sizeMD}, "MD", "36", "DIP").Disabled(off).Changed() {
					l.logEvent(fmt.Sprintf("Tabs MD → %d", l.segMD))
				}
				// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if capsuleTabsWith(&l.segLG, capsuleTabsOpts{Size: sizeLG}, "LG", "44", "DIP").Disabled(off).Changed() {
					l.logEvent(fmt.Sprintf("Tabs LG → %d", l.segLG))
				}
			})
		})
	})

	// 4. 文本输入、勾选、单选与下拉选择
	l.labSpecimen(m.LabCtrlInputsGroup(), "kitTextInput · kitCheckRow · kitRadioRow · popMorph Picker", func() {
		// 输入框矩阵
		ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			kitTextInput(&l.inputText, kitInputOpts{
				Placeholder: m.LabCtrlInputPlaceholder(),
				Label:       m.LabCtrlInputLabel(),
				Size:        sz,
				Width:       220,
				Clearable:   true,
				Disabled:    off,
			})
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			kitTextInput(&l.inputSearch, kitInputOpts{
				Placeholder: l.copy("搜索书库…", "搜索书库作品、作者或标签…", "输入作品名、原名、作者或分类标签以过滤书库", "Search library…"),
				Label:       m.LabCtrlSearchLabel(),
				Size:        sz,
				Width:       220,
				Icon:        iconSearch,
				Clearable:   true,
				Disabled:    off,
			})
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			kitTextInput(&l.inputNum, kitInputOpts{
				Placeholder: "0",
				Label:       m.LabCtrlNumberLabel(),
				Size:        sz,
				Width:       130,
				Unit:        m.LabCtrlChapterUnit(),
				Disabled:    off,
			})
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			kitTextInput(&l.inputPwd, kitInputOpts{
				Placeholder: "API Key",
				Label:       m.LabCtrlPasswordLabel(),
				Size:        sz,
				Width:       180,
				Password:    true,
				Disabled:    off,
			})
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			kitTextInput(&l.inputInvalid, kitInputOpts{
				Placeholder: m.LabCtrlServerPlaceholder(),
				Label:       m.LabCtrlInvalidLabel(),
				Size:        sz,
				Width:       210,
				Invalid:     true,
				Disabled:    off,
			})
		})

		// 勾选框与单选框并排对比
		ui.Row().Style(s.Wrap(true), s.Gap(20), s.Margin(4, 0, 0, 0), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(260), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabCtrlCheckHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted), s.Margin(0, 0, 4, rowPadX))
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if kitCheckRow("lab-chk-a", l.copy("包含在全局更新", "在每次书库更新时包含此分类", "在定时与手动检查更新时包含此分类下的全部在读作品", "Include in global update"), m.LabCtrlCheckHint(), l.checkA, off, func() {
					kitBadge(m.LabCtrlRecommended(), toneSuccess)
				}).Clicked() && !off {
					l.checkA = !l.checkA
					l.logEvent(fmt.Sprintf("Check A → %v", l.checkA))
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if kitCheckRow("lab-chk-b", m.LabCtrlCheckDeleteOld(), "", l.checkB, off, nil).Clicked() && !off {
					l.checkB = !l.checkB
					l.logEvent(fmt.Sprintf("Check B → %v", l.checkB))
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if kitCheckRow("lab-chk-c", m.LabCtrlCheckKeepMarks(), m.LabCtrlCheckSyncHint(), l.checkC, off, nil).Clicked() && !off {
					l.checkC = !l.checkC
					l.logEvent(fmt.Sprintf("Check C → %v", l.checkC))
				}
			})

			ui.Column().Style(s.Grow(1), s.Basis(260), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabCtrlRadioHeading()).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(tk.InkMuted), s.Margin(0, 0, 4, rowPadX))
				ui.RadioGroup(func() {
					opts := []struct{ id, label, hint string }{
						{"liquid", m.LabCtrlRadioLiquid(), m.LabCtrlRadioLiquidHint()},
						{"frost", m.LabCtrlRadioFrost(), m.LabCtrlRadioFrostHint()},
						{"solid", m.LabCtrlRadioSolid(), m.LabCtrlRadioSolidHint()},
					}
					for _, o := range opts {
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if kitRadioRow("lab-rad-"+o.id, &l.radioVal, o.id, o.label, o.hint, off).Changed() {
							l.logEvent("Radio → " + o.label)
						}
					}
				}).Style(s.Gap(2))
			})
		})

		// popMorph 下拉选择器
		ui.Row().Style(s.Wrap(true), s.Gap(16), s.Align(s.Center), s.Margin(4, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabCtrlPickerPrefix()).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			styleNames := map[string]string{
				"liquid": m.SettingsGlassStyleLiquid(),
				"mygo":   m.SettingsGlassStyleStandard(),
				"frost":  m.SettingsGlassStyleFrost(),
				"solid":  m.SettingsGlassStyleSolid(),
			}
			l.host.pickButtonAt("lab-pick-style", m.LabCtrlPickerMaterial(), styleNames[l.pickVal], off, s.AnchorTopStart, []menuChoice{
				{label: styleNames["liquid"], on: l.pickVal == "liquid", do: func() { l.pickVal = "liquid"; l.logEvent("Picker → " + styleNames["liquid"]) }},
				{label: styleNames["mygo"], on: l.pickVal == "mygo", do: func() { l.pickVal = "mygo"; l.logEvent("Picker → " + styleNames["mygo"]) }},
				{label: styleNames["frost"], on: l.pickVal == "frost", do: func() { l.pickVal = "frost"; l.logEvent("Picker → " + styleNames["frost"]) }},
				{label: styleNames["solid"], on: l.pickVal == "solid", do: func() { l.pickVal = "solid"; l.logEvent("Picker → " + styleNames["solid"]) }},
			})
			sortNames := map[string]string{
				"updated": m.LabCtrlSortUpdated(),
				"read":    m.LabCtrlSortRead(),
				"title":   m.LabCtrlSortTitle(),
				"unread":  m.LabCtrlSortUnread(),
			}
			l.host.pickButtonAt("lab-pick-sort", m.LabCtrlPickerSort(), sortNames[l.pickSortVal], off, s.AnchorTopStart, []menuChoice{
				{label: sortNames["updated"], on: l.pickSortVal == "updated", do: func() { l.pickSortVal = "updated"; l.logEvent("Sort → " + sortNames["updated"]) }},
				{label: sortNames["read"], on: l.pickSortVal == "read", do: func() { l.pickSortVal = "read"; l.logEvent("Sort → " + sortNames["read"]) }},
				{label: sortNames["title"], on: l.pickSortVal == "title", do: func() { l.pickSortVal = "title"; l.logEvent("Sort → " + sortNames["title"]) }},
				{label: sortNames["unread"], on: l.pickSortVal == "unread", do: func() { l.pickSortVal = "unread"; l.logEvent("Sort → " + sortNames["unread"]) }},
			})
		})
	})
}

func pickAccentInk(dark bool) s.Color {
	if dark {
		return s.Hex("#111111")
	}
	return s.Hex("#ffffff")
}
