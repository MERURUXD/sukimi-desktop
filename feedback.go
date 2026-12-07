package main

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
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

// raiseFloor 登记窗口底部浮条（多选操作条等）离底边的高度，提示条叠在它们上面。
func (a *app) raiseFloor(top float32) {
	a.floor = max(a.floor, top)
}

const toastFade = 200 * time.Millisecond

// toastView 给全应用的提示条换上玻璃胶囊外观，在内容区居中。每帧调用一次，放在各屏的界面之后。
func (a *app) toastView() {
	c := ui.Current()
	now := c.Now()
	if a.toastAt == nil {
		a.toastAt = map[string]time.Time{}
	}
	// 提示的计时在窗口藏起来时照走；藏着时到的先排着，窗口再显示时会重建一帧，那时才交出去
	if a.toastsReset {
		c.CloseToast("")
		a.toastsReset = false
	}
	// TODO(mygo 1.0): c.WindowHidden() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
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
	ui.ToastViewportBase(func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(0, edge, bottom, left).AlignItems(s.Center).Gap(8)
		for id := range a.toastAt {
			if !slices.ContainsFunc(toasts, func(t ui.Toast) bool { return t.ID == id }) {
				delete(a.toastAt, id)
			}
		}
		for _, ts := range toasts {
			// TODO(mygo 1.0): ui.ToastBase is gone: ToastViewportBase's toast function gets each toast's ToastParts, and c.AddToast adds one
			p := ui.ToastBase(ts)
			box := p.Root.Row().MinHeight(barH).MaxWidth(560).Padding(barPad, barPad, barPad, 20).Gap(4).AlignItems(s.Center).Radius(barH / 2)
			navGlass(box)
			// 淡入淡出；鼠标停在提示上时计时暂停，透明度也停住
			opacity := float32(1)
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			switch left := p.Left(); {
			case now.Sub(a.toastAt[ts.ID]) < toastFade:
				opacity = float32(now.Sub(a.toastAt[ts.ID])) / float32(toastFade)
				// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
				c.AnimationFrame()
			case left > 0 && left < toastFade:
				opacity = float32(left) / float32(toastFade)
				c.AnimationFrame()
			case left > 0:
				// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
				c.After(left - toastFade)
			}
			box.Style(ui.LiveOpacity(opacity))
			failed := ts.Type == toastError
			box.Children(func() {
				text := ui.Text(ts.Title).Style(s.FontSize(fontBody), s.MinWidth(0), s.Shrink(1), s.Margin(6, 8, 6, 0))
				if failed {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					text.TextColor(errText(t))
				}
				if ts.Action != "" {
					// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
					act := p.ActionButton().Height(barBtn).Padding(0, 14).Radius(barBtn / 2).Shrink(0).Center()
					act.Children(func() { ui.Text(ts.Action).Style(s.FontSize(fontBody), s.FontWeight(600)) })
					if act.Hovered() {
						act.Background(rowHover)
					}
				}
				if !failed {
					return
				}
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				closeB := p.CloseButton().Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
					Shrink(0).TextColor(s.Palette.TextMuted).Children(func() { ui.Icon(iconClose).Size(13, 13) })
				if closeB.Hovered() {
					closeB.Background(rowHover)
				}
			})
		}
	})
}
