package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

func (l *labState) controlsPage(c *ui.Context) {
	tk := kitTokens(c)
	sz := l.activeSize()
	off := l.forceDisabled
	loading := l.forceLoading

	// 1. 按钮层级矩阵
	l.labSpecimen(c, "按钮层级与变体", "6 Variants · Optical Padding · Press Micro-Scale", func() {
		primaryLabel := l.copy("开始阅读", "继续阅读第 128 话", "继续阅读《超长作品标题测试：跨越星海的旅途与回响》第 128 话", "Start Reading")
		glassLabel := l.copy("筛选与排序", "按最近更新筛选书库", "按最近更新与未读状态筛选当前全部书库作品", "Filter & Sort")
		secLabel := l.copy("次要操作", "管理离线副本存储", "管理本地缓存与离线阅读副本存储目录", "Secondary")
		ghostLabel := l.copy("重置", "恢复默认布局", "恢复所有小组件与工具栏默认布局设置", "Reset")
		dangerLabel := l.copy("移除书库", "永久删除本地副本", "永久删除此作品及其全部分卷的本地离线副本", "Remove")
		linkLabel := l.copy("查看全部", "打开分类管理", "前往设置中的书库分类与标签管理页面", "View All")

		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			if kitButton(c.Key("ctrl-btn-primary"), primaryLabel, kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sz,
				Icon:     iconPlay,
				Disabled: off,
				Loading:  loading,
			}).Clicked() {
				l.logEvent("Primary 按钮触发")
			}
			if kitButton(c.Key("ctrl-btn-accent"), l.copy("封面强调色", "封面提取主色", "封面提取高饱和主色主按钮压力测试", "Cover Accent"), kitButtonOpts{
				Variant:  btnPrimary,
				Size:     sz,
				Icon:     iconLabSparkles,
				Disabled: off,
				Loading:  loading,
				Accent:   hsl(214, 0.72, pickAlpha(tk.Dark, 0.72, 0.38)),
				OnAccent: pickAccentInk(tk.Dark),
			}).Clicked() {
				l.logEvent("Cover Accent 主按钮触发")
			}
			if kitButton(c.Key("ctrl-btn-glass"), glassLabel, kitButtonOpts{
				Variant:   btnGlass,
				Size:      sz,
				Icon:      iconFilter,
				TrailIcon: iconChevronsUpDown,
				On:        l.btnSelected,
				Disabled:  off,
				Loading:   loading,
			}).Clicked() {
				l.btnSelected = !l.btnSelected
				l.logEvent(fmt.Sprintf("Glass 按钮切换选中态 → %v", l.btnSelected))
			}
			if kitButton(c.Key("ctrl-btn-secondary"), secLabel, kitButtonOpts{
				Variant:  btnSecondary,
				Size:     sz,
				On:       l.btnSelected,
				Disabled: off,
				Loading:  loading,
			}).Clicked() {
				l.logEvent("Secondary 按钮触发")
			}
			if kitButton(c.Key("ctrl-btn-ghost"), ghostLabel, kitButtonOpts{
				Variant:  btnGhost,
				Size:     sz,
				Icon:     iconRefresh,
				Disabled: off,
				Loading:  loading,
			}).Clicked() {
				l.logEvent("Ghost 按钮触发")
			}
			if kitButton(c.Key("ctrl-btn-danger"), dangerLabel, kitButtonOpts{
				Variant:  btnDanger,
				Size:     sz,
				Icon:     iconTrash,
				Disabled: off,
				Loading:  loading,
			}).Clicked() {
				l.logEvent("Danger 按钮触发")
			}
			if kitButton(c.Key("ctrl-btn-link"), linkLabel, kitButtonOpts{
				Variant:  btnLink,
				Disabled: off,
			}).Clicked() {
				l.logEvent("Link 按钮触发")
			}
		})

		// 尺寸标尺对比行：SM (32) vs MD (36) vs LG (44)
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "尺寸标尺：").FontSize(fontSmall).TextColor(tk.InkMuted)
			kitButton(c.Key("ctrl-sz-sm"), "SM · 32", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: off}).
				OnClick(func() { l.logEvent("sizeSM 32 DIP") })
			kitButton(c.Key("ctrl-sz-md"), "MD · 36", kitButtonOpts{Variant: btnGlass, Size: sizeMD, Disabled: off}).
				OnClick(func() { l.logEvent("sizeMD 36 DIP") })
			kitButton(c.Key("ctrl-sz-lg"), "LG · 44", kitButtonOpts{Variant: btnPrimary, Size: sizeLG, Disabled: off}).
				OnClick(func() { l.logEvent("sizeLG 44 DIP") })
		})
	})

	// 2. 图标按钮与角标
	l.labSpecimen(c, "图标按钮与角标", "Circular · 30 / 32 / 36 DIP", func() {
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			kitIconButton(c.Key("ic-glass"), "刷新书库", iconRefresh, kitButtonOpts{
				Variant: btnGlass, Size: sz, Disabled: off, Loading: loading,
			}).OnClick(func() { l.logEvent("Icon Glass 刷新") })
			ib := kitIconButton(c.Key("ic-glass-on"), "筛选已开启", iconFilter, kitButtonOpts{
				Variant: btnGlass, Size: sz, On: true, Disabled: off,
			})
			ib.Children(func() { countDot(c, "3") })
			ib.OnClick(func() { l.logEvent("Icon Glass 筛选（带角标）") })

			kitIconButton(c.Key("ic-primary"), "开始阅读", iconPlay, kitButtonOpts{
				Variant: btnPrimary, Size: sz, Disabled: off, Loading: loading,
			}).OnClick(func() { l.logEvent("Icon Primary 播放") })
			kitIconButton(c.Key("ic-secondary"), "多选模式", iconMulti, kitButtonOpts{
				Variant: btnSecondary, Size: sz, On: l.btnSelected, Disabled: off,
			}).OnClick(func() {
				l.btnSelected = !l.btnSelected
				l.logEvent("Icon Secondary 切换")
			})
			kitIconButton(c.Key("ic-ghost"), "重命名", iconRename, kitButtonOpts{
				Variant: btnGhost, Size: sizeSM, Disabled: off,
			}).OnClick(func() { l.logEvent("Icon Ghost 重命名") })
			kitIconButton(c.Key("ic-danger"), "删除项目", iconTrash, kitButtonOpts{
				Variant: btnDanger, Size: sz, Disabled: off,
			}).OnClick(func() { l.logEvent("Icon Danger 删除") })
		})
	})

	// 3. 液态镜片控件组：开关、滑块、分段选择器
	l.labSpecimen(c, "液态镜片开关、滑块与分段选择器", "sliderLensShader · Rubberband Stretch", func() {
		ui.Row(c).Wrap().Gap(24).AlignItems(ui.Start).Children(func() {
			// 开关组
			ui.Column(c).Grow(1).Basis(240).Gap(10).Children(func() {
				ui.Text(c, "Toggle 开关（支持拖动与边缘拉扯）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if toggle(c.Key("lab-tg-a"), &l.toggleA).Label("开启状态开关").Disabled(off).Changed() {
						l.logEvent(fmt.Sprintf("Toggle A → %v", l.toggleA))
					}
					ui.Text(c, l.copy("自动检查更新", "启动时自动检查书库章节更新", "启动与唤醒后在后台自动静默检查书库内所有作品的章节更新", "Auto check updates")).
						FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if toggle(c.Key("lab-tg-b"), &l.toggleB).Label("关闭状态开关").Disabled(off).Changed() {
						l.logEvent(fmt.Sprintf("Toggle B → %v", l.toggleB))
					}
					ui.Text(c, l.copy("仅提醒特别关心", "只推送特别关心作品的新话提醒", "仅在特别关心标记作品更新且窗口未聚焦时发送系统通知", "Favorites only")).
						FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					sw := toggle(c.Key("lab-tg-disabled"), &l.toggleC).Label("禁用开关示例").Disabled(true)
					sw.Opacity(0.45)
					ui.Text(c, "禁用态参照（Disabled）").FontSize(fontBody).TextColor(tk.InkMuted).SingleLine()
				})
			})

			// 滑块组
			ui.Column(c).Grow(1).Basis(280).Gap(12).Children(func() {
				ui.Text(c, "Slider 滑块（按住抬起为折射镜片）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if slider(c.Key("lab-sl-main"), &l.sliderVal, 0, 100).Step(1).Label("主滑块").Disabled(off).Grow(1).Changed() {
						l.logEvent(fmt.Sprintf("Slider → %.0f%%", l.sliderVal))
					}
					ui.Textf(c, "%.0f%%", l.sliderVal).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(40).TextAlign(ui.End)
				})
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if slider(c.Key("lab-sl-bright"), &l.sliderBright, 30, 100).Step(5).Label("阅读亮度").Disabled(off).Grow(1).Changed() {
						l.logEvent(fmt.Sprintf("亮度滑块 → %.0f%%", l.sliderBright))
					}
					ui.Textf(c, "%.0f%%", l.sliderBright).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(40).TextAlign(ui.End)
				})
			})
		})

		// 分段选择器
		ui.Column(c).Gap(10).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "CapsuleTabs 分段选择器（点击或按住滑块拖动）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
			ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
				seg3Labels := []string{
					l.copy("全部", "全部作品", "全部书库与稍后再看作品", "All"),
					l.copy("未读", "尚未读完", "仍有未读章节的作品", "Unread"),
					l.copy("离线", "本机副本", "已下载到本机缓存的离线副本", "Offline"),
				}
				if capsuleTabs(c.Key("lab-seg-3"), &l.seg3, seg3Labels...).Changed() {
					l.logEvent("分段选择器 3 → " + seg3Labels[l.seg3])
				}
				seg4Labels := []string{"单页", "双页", "条漫", "适应宽"}
				if capsuleTabs(c.Key("lab-seg-4"), &l.seg4, seg4Labels...).Changed() {
					l.logEvent("分段选择器 4 → " + seg4Labels[l.seg4])
				}
			})
		})
	})

	// 4. 文本输入、勾选、单选与下拉选择
	l.labSpecimen(c, "输入框与选择控件", "kitTextInput · kitCheckRow · kitRadioRow · popMorph Picker", func() {
		// 输入框矩阵
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			kitTextInput(c.Key("lab-in-text"), &l.inputText, kitInputOpts{
				Placeholder: "输入作品名或作者…",
				Label:       "标准输入框",
				Size:        sz,
				Width:       220,
				Clearable:   true,
				Disabled:    off,
			})
			kitTextInput(c.Key("lab-in-search"), &l.inputSearch, kitInputOpts{
				Placeholder: l.copy("搜索书库…", "搜索书库作品、作者或标签…", "输入作品名、原名、作者或分类标签以过滤书库", "Search library…"),
				Label:       "搜索输入框",
				Size:        sz,
				Width:       220,
				Icon:        iconSearch,
				Clearable:   true,
				Disabled:    off,
			})
			kitTextInput(c.Key("lab-in-num"), &l.inputNum, kitInputOpts{
				Placeholder: "0",
				Label:       "数值输入",
				Size:        sz,
				Width:       130,
				Unit:        "话",
				Disabled:    off,
			})
			kitTextInput(c.Key("lab-in-pwd"), &l.inputPwd, kitInputOpts{
				Placeholder: "API Key",
				Label:       "密码输入",
				Size:        sz,
				Width:       180,
				Password:    true,
				Disabled:    off,
			})
			kitTextInput(c.Key("lab-in-invalid"), &l.inputInvalid, kitInputOpts{
				Placeholder: "服务端地址",
				Label:       "校验失败输入框",
				Size:        sz,
				Width:       210,
				Invalid:     true,
				Disabled:    off,
			})
		})

		// 勾选框与单选框并排对比
		ui.Row(c).Wrap().Gap(20).Margin(4, 0, 0, 0).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(260).Gap(2).Children(func() {
				ui.Text(c, "kitCheckRow（6 DIP 柔角 + 弹簧勾选）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Margin(0, 0, 4, 10)
				if kitCheckRow(c, "lab-chk-a", l.copy("包含在全局更新", "在每次书库更新时包含此分类", "在定时与手动检查更新时包含此分类下的全部在读作品", "Include in global update"), "默认开启，排除后需手动刷新", l.checkA, off, func() {
					kitBadge(c, "推荐", toneSuccess)
				}).Clicked() && !off {
					l.checkA = !l.checkA
					l.logEvent(fmt.Sprintf("Check A → %v", l.checkA))
				}
				if kitCheckRow(c, "lab-chk-b", "迁移时同时删除旧源下载", "", l.checkB, off, nil).Clicked() && !off {
					l.checkB = !l.checkB
					l.logEvent(fmt.Sprintf("Check B → %v", l.checkB))
				}
				if kitCheckRow(c, "lab-chk-c", "保留阅读页书签与进度", "跨设备同步已启用", l.checkC, off, nil).Clicked() && !off {
					l.checkC = !l.checkC
					l.logEvent(fmt.Sprintf("Check C → %v", l.checkC))
				}
			})

			ui.Column(c).Grow(1).Basis(260).Gap(2).Children(func() {
				ui.Text(c, "kitRadioRow（rowSlide + 弹簧内点）").FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Margin(0, 0, 4, 10)
				ui.RadioGroup(c, func() {
					opts := []struct{ id, label, hint string }{
						{"liquid", "液态玻璃（Liquid）", "Snell 折射边 + 自适应对比度"},
						{"frost", "柔和磨砂（Frost）", "纯高斯背景模糊，无边缘折射"},
						{"solid", "实底表面（Solid）", "高效率不透明表面，零背景采样"},
					}
					for _, o := range opts {
						if kitRadioRow(c, "lab-rad-"+o.id, &l.radioVal, o.id, o.label, o.hint, off).Changed() {
							l.logEvent("Radio → " + o.label)
						}
					}
				}).Gap(2)
			})
		})

		// popMorph 下拉选择器
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "popMorph 选择器：").FontSize(fontSmall).TextColor(tk.InkMuted)
			styleNames := map[string]string{"liquid": "液态玻璃", "mygo": "标准玻璃", "frost": "柔和磨砂", "solid": "纯实底"}
			l.host.pickButtonAt(c, "lab-pick-style", "材质选择", styleNames[l.pickVal], off, ui.AnchorTopStart, []menuChoice{
				{label: "液态玻璃", on: l.pickVal == "liquid", do: func() { l.pickVal = "liquid"; l.logEvent("Picker → 液态玻璃") }},
				{label: "标准玻璃", on: l.pickVal == "mygo", do: func() { l.pickVal = "mygo"; l.logEvent("Picker → 标准玻璃") }},
				{label: "柔和磨砂", on: l.pickVal == "frost", do: func() { l.pickVal = "frost"; l.logEvent("Picker → 柔和磨砂") }},
				{label: "纯实底", on: l.pickVal == "solid", do: func() { l.pickVal = "solid"; l.logEvent("Picker → 纯实底") }},
			})
			sortNames := map[string]string{"updated": "按最近更新", "read": "按最近阅读", "title": "按作品名称", "unread": "按未读话数"}
			l.host.pickButtonAt(c, "lab-pick-sort", "排序方式", sortNames[l.pickSortVal], off, ui.AnchorTopStart, []menuChoice{
				{label: "按最近更新", on: l.pickSortVal == "updated", do: func() { l.pickSortVal = "updated"; l.logEvent("排序 → 按最近更新") }},
				{label: "按最近阅读", on: l.pickSortVal == "read", do: func() { l.pickSortVal = "read"; l.logEvent("排序 → 按最近阅读") }},
				{label: "按作品名称", on: l.pickSortVal == "title", do: func() { l.pickSortVal = "title"; l.logEvent("排序 → 按作品名称") }},
				{label: "按未读话数", on: l.pickSortVal == "unread", do: func() { l.pickSortVal = "unread"; l.logEvent("排序 → 按未读话数") }},
			})
		})
	})
}

func pickAccentInk(dark bool) ui.Color {
	if dark {
		return ui.Hex("#111111")
	}
	return ui.Hex("#ffffff")
}
