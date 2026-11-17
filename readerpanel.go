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
					panelButton(c, full).Tooltip(full + "（F）").OnClick(a.toggleFullScreen)
				}
				reload := "重新载入本话"
				if r.reloading {
					reload = "正在重新载入…"
				}
				panelButton(c, reload).Disabled(r.reloading).Tooltip("重新取页面列表和图片，停在这一页").OnClick(a.reloadChapter)
				panelButton(c, "保存这一页").OnClick(a.savePage)
			})
			if strip {
				panelGroup(c, "长条", fmt.Sprintf("宽度 %d%%", int(math.Round(r.stripWidth))))
				ui.Slider(c.Key("长条宽度"), &r.stripWidth, stripMin, stripMax).Step(5).Label("长条宽度")
			} else {
				panelGroup(c, "缩放适配", "Z")
				// 面板窄，用短名；设置页里是全称
				i := pick(readerFits, r.fit)
				if capsuleTabs(c.Key("缩放适配"), &i, "整页", "宽度", "高度", "原图").Label("缩放适配").Changed() {
					a.setFit(readerFits[i].value)
				}
				panelHint(c, "Ctrl + 滚轮或双指捏合缩放；比窗口大时滚轮先移动画面，到头再翻页")
			}

			panelGroup(c, "背景", "")
			a.bgSwatches(c)

			panelGroup(c, "点击分区", "")
			z := pick(readerTaps, a.cfg.readerTap())
			if capsuleTabs(c.Key("点击分区"), &z, labels(readerTaps)...).Label("点击分区").Changed() {
				a.setTapZones(readerTaps[z].value)
			}
			panelHint(c, tapHint(a.cfg.readerTap()))

			panelGroup(c, "翻页与加载", "")
			panelLine(c, "预加载页数", func() { a.preloadStepper(c) })
			panelLine(c, "读完自动进下一话", func() {
				on := a.cfg.autoNext()
				if ui.Switch(c.Key("读完自动进下一话"), &on).Label("读完自动进下一话").Changed() {
					a.setAutoNext(on)
				}
			})
			panelLine(c, "阅读时屏幕常亮", func() {
				on := a.cfg.keepAwake()
				if ui.Switch(c.Key("阅读时屏幕常亮"), &on).Label("阅读时屏幕常亮").Changed() {
					a.setKeepAwake(on)
				}
			})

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

// 字样同侧栏小分组 navGroup；面板里的控件不缩进，所以不带它的左右内边距
func panelGroup(c *ui.Context, title, meta string) {
	t := c.Theme()
	ui.Row(c).Margin(8, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Grow(1)
		if meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum")
		}
	})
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

func panelButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(label)).Label(label).Height(32).Padding(0, 14).Radius(16).Background(fillColor(t))
	if b.Hovered() {
		b.Background(rowHover)
	}
	return b.Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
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
	panelGroup(c, "本话书签", "")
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
			b := panelButton(c, label).Label("跳到书签" + label)
			if n == p.num {
				b.Background(navSelected(c.Theme()))
			}
			b.OnClick(func() { a.show(lo + n) })
		}
	})
}
