package main

import (
	"fmt"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

const (
	readerPanelW = 320
	swatchD      = 34
)

// 阅读器里「阅读设置」弹层：改动和设置页「阅读」是同一份偏好。
func (a *app) readerSettingsBody(c *ui.Context) {
	r := a.reader
	strip := r.mode == "strip"
	// 窗口矮时面板里滚动，不顶出底栏
	ui.Scroll(c).MaxHeight(max(200, r.viewH-160)).Children(func() {
		ui.Column(c).Padding(panelPad - 1).Gap(10).Children(func() {
			ui.Text(c, "阅读设置").FontSize(fontTitle).FontWeight(700)
			ui.Row(c).Wrap().Gap(8).Children(func() {
				full := "全屏"
				if a.readerFull {
					full = "退出全屏"
				}
				if a.shell.setFullScreen != nil {
					softButton(c, full).Tooltip(full + "（F）").OnClick(a.toggleFullScreen)
				}
				reload := "重新载入本话"
				if r.reloading {
					reload = "正在重新载入…"
				}
				softButton(c, reload).Disabled(r.reloading).Tooltip("重新取页面列表和图片，停在这一页").OnClick(a.reloadChapter)
				save := "保存这一页"
				if len(r.spread()) > 1 {
					save = "保存这两页"
				}
				softButton(c, save).OnClick(a.savePage)
			})
			if strip {
				panelGroup(c, "长条")
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Slider(c.Key("长条宽度"), &r.stripWidth, stripMin, stripMax).Step(5).Label("长条宽度").Grow(1)
					ui.Textf(c, "宽度 %d%%", int(math.Round(r.stripWidth))).FontSize(fontSmall).TextColor(c.Theme().TextMuted).FontFeatures("tnum")
				})
				panelSwitch(c, "页间留缝", r.gap, a.setGap)
			} else {
				panelGroup(c, "拼版")
				panelSwitch(c, "双页", r.twoUp, a.setDouble)
				if r.twoUp {
					panelSwitch(c, "首页单独显示", a.cfg.offsetFirst(), a.setOffsetFirst)
					panelHint(c, "跨页大图独占一屏；Shift + B 给页码大的那页加书签")
				}
				panelGroup(c, "缩放适配")
				// 面板窄，用短名；设置页里是全称
				i := pick(readerFits, r.fit)
				if capsuleTabs(c.Key("缩放适配"), &i, "整页", "宽度", "高度", "原图").Label("缩放适配").Changed() {
					a.setFit(readerFits[i].value)
				}
				panelHint(c, "Ctrl + 滚轮或双指捏合缩放；比窗口大时滚轮先移动画面，到头再翻页")
			}

			if a.session != nil {
				panelGroup(c, "记住设置")
				panelSwitch(c, "按作品记住阅读方式", a.cfg.rememberLayout(), a.setRemember)
				if a.cfg.rememberLayout() {
					panelSwitch(c, "只对这台电脑生效", a.cfg.ReaderPerDevice, a.setPerDevice)
					panelHint(c, "阅读方式、方向、拼版和缩放按作品存在服务端，换设备也一样")
				} else {
					panelHint(c, "关着时这里改的是所有作品的默认")
				}
			}

			panelGroup(c, "页面处理")
			panelSwitch(c, "自动裁掉白边", a.cfg.ReaderCrop, a.setCrop)
			panelSwitch(c, "宽页拆成两半", a.cfg.ReaderSplit, a.setSplit)
			switch {
			case strip && !r.gap:
				panelHint(c, "无缝长条不裁边也不拆页，免得条漫接缝错开")
			case !strip && r.twoUp && a.cfg.ReaderSplit:
				panelHint(c, "双页时跨页大图本来就独占一屏，不拆")
			case a.cfg.ReaderSplit:
				panelHint(c, "跨页大图按阅读方向分两次显示")
			}
			a.filterControls(c)

			panelGroup(c, "背景")
			a.bgSwatches(c)

			panelGroup(c, "点击分区")
			z := pick(readerTaps, a.cfg.readerTap())
			if capsuleTabs(c.Key("点击分区"), &z, labels(readerTaps)...).Label("点击分区").Changed() {
				a.setTapZones(readerTaps[z].value)
			}
			panelHint(c, tapHint(a.cfg.readerTap()))

			panelGroup(c, "翻页与加载")
			panelLine(c, "预加载页数", func() { a.preloadStepper(c) })
			panelSwitch(c, "读完自动进下一话", a.cfg.autoNext(), a.setAutoNext)
			panelSwitch(c, "阅读时屏幕常亮", a.cfg.keepAwake(), a.setKeepAwake)

			if a.session != nil && r.d.user != nil {
				a.bookmarkChips(c)
			}

		})
	})
}

func tapHint(z string) string {
	switch z {
	case "lr":
		return "点左右各 30% 翻页"
	case "tb":
		return "点上面 30% 上一页，下面 30% 下一页"
	case "off":
		return "点击不翻页，用滚轮或按键翻"
	}
	return "分页左右分，长条上下分"
}

// 面板里的控件不缩进，分组标题去掉侧栏用的左右内边距
func panelGroup(c *ui.Context, title string) {
	navGroup(c, c.Theme(), title).Padding(8, 0, 0)
}

func panelHint(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(fontSmall).TextColor(c.Theme().TextMuted).Wrap()
}

func panelLine(c *ui.Context, label string, control func()) {
	ui.Row(c).MinHeight(36).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(fontBody).Grow(1).MinWidth(0)
		control()
	})
}

func (a *app) bgSwatches(c *ui.Context) {
	t := c.Theme()
	cur := a.cfg.readerBg()
	ui.Row(c).Gap(10).Children(func() {
		for _, o := range readerBgs {
			on := o.value == cur
			b := ui.ButtonBase(c.Key("背景-"+o.value)).Label(o.label+"背景").Tooltip(o.label).Checked(on).
				Size(swatchD, swatchD).Radius(swatchD/2).Background(readerBackground(t, o.value)).
				Border(2, t.Border)
			if on {
				b.Border(2, t.Text)
			}
			b.OnClick(func() { a.setReaderBg(o.value) })
		}
	})
}

func (a *app) preloadStepper(c *ui.Context) {
	n := a.cfg.readerPreload()
	ui.Row(c).Height(32).Padding(2).Radius(16).Gap(2).AlignItems(ui.Center).Background(fillColor(c.Theme())).Children(func() {
		step := func(label, glyph string, to int, ok bool) {
			b := ui.ButtonBase(c.Key(label)).Label(label).Size(28, 28).Radius(14).Center().Disabled(!ok)
			switch {
			case !ok:
				b.Opacity(0.4)
			case b.Hovered():
				b.Background(rowHover)
			}
			b.OnClick(func() { a.setPreload(to) }).Children(func() {
				ui.Text(c, glyph).FontSize(fontBody).FontWeight(600)
			})
		}
		step("少预加载一页", "−", n-1, n > preloadMin)
		ui.Textf(c, "%d", n).Width(24).TextAlign(ui.Center).FontSize(fontBody).FontWeight(700).FontFeatures("tnum")
		step("多预加载一页", "+", n+1, n < preloadMax)
	})
}

func (a *app) bookmarkChips(c *ui.Context) {
	r := a.reader
	p := r.pages[r.index]
	marks := parsePageBookmarks(r.d.chapters[p.ch].meta[pageBookmarkKey(*r.d.user)])
	panelGroup(c, "本话书签")
	if len(marks) == 0 {
		panelHint(c, "点顶栏的书签按钮或按 B，给这一页加书签")
		return
	}
	lo := slices.IndexFunc(r.pages, func(q page) bool { return q.ch == p.ch })
	ui.Row(c).Wrap().Gap(6).Children(func() {
		for _, n := range marks {
			if n >= p.total {
				continue
			}
			label := fmt.Sprintf("第 %d 页", n+1)
			glassButton(ui.ButtonBase(c.Key(label)).Label("跳到书签"+label).Height(32).Padding(0, 14).Radius(16), c.Theme(), n == p.num).
				OnClick(func() { a.show(lo + n) }).
				Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
		}
	})
}

func panelSwitch(c *ui.Context, label string, on bool, set func(bool)) {
	panelLine(c, label, func() {
		v := on
		if ui.Switch(c.Key(label), &v).Label(label).Changed() {
			set(v)
		}
	})
}

// 滤镜滑条绑在阅读器上，松手前每一档都存一次、重做一遍窗口里的几页。
func (a *app) filterControls(c *ui.Context) {
	r, t := a.reader, c.Theme()
	cf := a.cfg
	set := func() { a.setFilters(int(r.bright), int(r.warm), cf.ReaderGray, cf.ReaderInvert) }
	slider := func(label string, v *float64, lo, hi float64) {
		panelLine(c, label, func() {
			ui.Slider(c.Key(label), v, lo, hi).Step(5).Label(label).Width(150).OnChange(set)
			ui.Textf(c, "%d%%", int(*v)).Width(40).TextAlign(ui.End).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum")
		})
	}
	slider("亮度", &r.bright, 30, 100)
	slider("暖色", &r.warm, 0, 60)
	panelSwitch(c, "灰度", cf.ReaderGray, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert) })
	panelSwitch(c, "反色", cf.ReaderInvert, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v) })
	if cf.look(false).filtered() {
		softButton(c, "滤镜恢复默认").OnClick(func() {
			r.bright, r.warm = 100, 0
			a.setFilters(100, 0, false, false)
		})
	}
}
