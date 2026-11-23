package main

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 操作结果的提示分两处：
//   - 某次操作的结果（成功、被挡下、失败）用窗口底部的提示条，say / fail；
//     后台任务晚到的结果也走这里，不挂在某一页上。
//   - 页面自身的数据状态（载入失败、刷新失败仍显示旧数据）留在页面标题下，见 loadstate.go 的 pageProblem。
//
// 失败提示留得久些，鼠标停在上面时计时暂停。窗口藏起来时到的提示留在队里，
// 等窗口再显示才开始计时，藏在托盘时到的结果回来还看得到。
const (
	toastError = "error"
	failLife   = 10 * time.Second
)

// say 提示一次操作的结果，几秒后自动收起。
func (a *app) say(text string) { a.sayFor(text, 0) }

// sayFor 是指定显示多久的 say，0 为默认的几秒。
func (a *app) sayFor(text string, life time.Duration) {
	a.toast(ui.Toast{ID: text, Title: text, Timeout: life})
}

// fail 报告一次操作失败，带关闭钮。
func (a *app) fail(text string) {
	a.toast(ui.Toast{ID: text, Title: text, Type: toastError, Timeout: failLife})
}

// toast 先排队：后台回调没有 Context，下一帧由 toastView 交给窗口。
func (a *app) toast(t ui.Toast) {
	if t.Title != "" {
		a.toasts = append(a.toasts, t)
	}
}

// raiseFloor 登记窗口底部浮条（「最近在读」、多选操作条等）离底边的高度，提示条叠在它们上面。
func (a *app) raiseFloor(top float32) {
	a.floor = max(a.floor, top)
}

const toastFade = 200 * time.Millisecond

// toastView 给全应用的提示条换上玻璃胶囊外观，在内容区居中。每帧调用一次，放在各屏的界面之后。
func (a *app) toastView(c *ui.Context) {
	now := c.Now()
	if a.toastAt == nil {
		a.toastAt = map[string]time.Time{}
	}
	// 提示的计时在窗口藏起来时照走；藏着时到的先排着，窗口再显示时会重建一帧，那时才交出去
	if a.toastsReset {
		c.CloseToast("")
		a.toastsReset = false
	}
	if !c.WindowHidden() {
		for _, t := range a.toasts {
			a.toastAt[c.AddToast(t)] = now
		}
		a.toasts = a.toasts[:0]
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	left := float32(edge)
	if a.screen == screenMain { // 只有主界面有侧栏
		left = sideRoom + edge
	}
	bottom := max(a.floor, 8) + 12
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(0, edge, bottom, left).AlignItems(ui.Center).Gap(8)
		for id := range a.toastAt {
			if !slices.ContainsFunc(toasts, func(t ui.Toast) bool { return t.ID == id }) {
				delete(a.toastAt, id)
			}
		}
		for _, ts := range toasts {
			p := ui.ToastBase(c, ts)
			box := p.Root.Row().MinHeight(barH).MaxWidth(560).Padding(barPad, barPad, barPad, 20).Gap(4).AlignItems(ui.Center).Radius(barH / 2)
			navGlass(box)
			// 淡入淡出；鼠标停在提示上时计时暂停，透明度也停住
			opacity := float32(1)
			switch left := p.Left(); {
			case now.Sub(a.toastAt[ts.ID]) < toastFade:
				opacity = float32(now.Sub(a.toastAt[ts.ID])) / float32(toastFade)
				c.AnimationFrame()
			case left > 0 && left < toastFade:
				opacity = float32(left) / float32(toastFade)
				c.AnimationFrame()
			case left > 0:
				c.After(left - toastFade)
			}
			box.Opacity(opacity)
			failed := ts.Type == toastError
			box.Children(func() {
				text := ui.Text(c, ts.Title).FontSize(fontBody).Wrap().MinWidth(0).Shrink(1).Margin(6, 8, 6, 0)
				if failed {
					text.TextColor(errText(t))
				}
				if ts.Action != "" {
					act := p.ActionButton().Height(barBtn).Padding(0, 14).Radius(barBtn / 2).Shrink(0).Center()
					act.Children(func() { ui.Text(c, ts.Action).FontSize(fontBody).FontWeight(600) })
					if act.Hovered() {
						act.Background(rowHover)
					}
				}
				if !failed {
					return
				}
				closeB := p.CloseButton().Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
					Shrink(0).TextColor(t.TextMuted).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
				if closeB.Hovered() {
					closeB.Background(rowHover)
				}
			})
		}
	})
}
