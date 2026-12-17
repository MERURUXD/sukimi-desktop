package app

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
	undoLife   = 8 * time.Second
)

// say 提示一次操作的结果，几秒后自动收起。
func (a *app) say(text string) { a.sayFor(text, 0) }

// sayFor 是指定显示多久的 say，0 为默认的几秒。
func (a *app) sayFor(text string, life time.Duration) {
	a.toast(ui.Toast{ID: text, Title: text, Timeout: life})
}

// sayAction 提示一次操作的结果并附带动作钮（如限时撤销），到时自动收起。
func (a *app) sayAction(text, action string, life time.Duration, onAction func()) {
	if life == 0 {
		life = undoLife
	}
	a.toast(ui.Toast{Title: text, Action: action, OnAction: onAction, Timeout: life})
}

// fail 报告一次操作失败，带关闭钮。
func (a *app) fail(text string) {
	a.toast(ui.Toast{ID: text, Title: text, Type: toastError, Timeout: failLife})
}

// toast 先排队：后台回调没有 Context，由 toastView 交给窗口。
func (a *app) toast(t ui.Toast) {
	if t.Title != "" {
		// 提示条按钮由 mygo 直接回调，在这里经 act：重试这类回调只改字段、起后台任务，不包装则要等结果回来才刷新。
		if t.OnAction != nil {
			t.OnAction = act(t.OnAction)
		}
		a.toasts = append(a.toasts, t)
		touch()
	}
}

// raiseFloor 登记正在建的底部浮条（多选操作条等）离底边的高度，提示条叠在它们上面；浮条拆掉时撤销。
// 最高处跟着浮条的挂上与拆掉变，是视图结构本身的状态，所以允许在建视图时写。
func (a *app) raiseFloor(top float32) {
	mark := &top
	a.floorMarks = append(a.floorMarks, mark)
	a.syncFloor()
	ui.OnCleanup(func() {
		a.floorMarks = slices.DeleteFunc(a.floorMarks, func(m *float32) bool { return m == mark })
		a.syncFloor()
	})
}

func (a *app) syncFloor() {
	var top float32
	for _, m := range a.floorMarks {
		top = max(top, *m)
	}
	a.floorSignal().Set(top)
}

func (a *app) floorSignal() *ui.Signal[float32] {
	if a.floorTop == nil {
		a.floorTop = ui.NewSignal(float32(0)).OwnedWrite()
	}
	return a.floorTop
}

// bottomFloor 是挂着的底部浮条里最高的离底边高度，没有时为 0。
func (a *app) bottomFloor() float32 { return a.floorSignal().Get() }

// 从中心展开，收起时反向播放。堆叠时先让旧字退开，再展开新字，避免同一条下载提示更新时叠字。
func animateCapsule(box ui.Element, radius float32, stacked bool) {
	tr := &ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}
	var fromY float32
	if stacked {
		// 新行从下方跟着旧行上移，多行文案按自身高度让位。
		fromY = 100
		tr.Animation.Delay = 64 * time.Millisecond
		tr.ExitDelay = -1
	}
	if kitPrefs().ReduceMotion {
		box.Style(s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)), ui.Animate(tr))
		return
	}
	tr.Position, tr.Pose, tr.ClipInset = stacked, true, !stacked
	tr.Animation.Duration, tr.Animation.Ease = 480*time.Millisecond, kitEaseOut
	tr.ExitDuration = 320 * time.Millisecond
	pill := s.ClipInset(s.Inset{Left: 50, Right: 50, Percent: true, Radius: radius})
	enter := s.Of(s.Opacity(0), s.Scale(0.8), s.TranslatePercent(0, fromY))
	if !stacked {
		box.Style(s.ClipInset(s.Inset{Percent: true, Radius: radius}))
		enter = s.Of(enter, pill)
	}
	box.Style(
		s.Enter(enter),
		s.Exit(s.Opacity(0), s.Scale(0.8), pill),
		ui.Animate(tr),
	)
}

const (
	toastLeft     = 14
	toastIconSize = 20
)

// 提示始终按最终内容排版。先只露出居中的图标，再让图标沿着左边缘滑开，文字和按钮跟着显现。
func toastReveal(box ui.Element) (icon, content s.Attr) {
	if kitPrefs().ReduceMotion {
		return s.Of(), s.Of()
	}
	size := box.Size()
	open := ui.NewAnimated(0, ui.Animation{Delay: 260 * time.Millisecond, Duration: 400 * time.Millisecond, Ease: ui.EaseOut})
	open.Set(1)
	box.Style(s.ClipInset(func() s.Inset {
		b := size.Get()
		closed := 1 - open.Get()
		x := 50 * max(0, 1-barH/max(b.Width, 1)) * closed
		y := 50 * max(0, 1-barH/max(b.Height, 1)) * closed
		return s.Inset{Percent: true, Left: x, Right: x, Top: y, Bottom: y, Radius: barH / 2}
	}))
	shift := s.X(func() float32 {
		return (size.Get().Width/2 - toastLeft - toastIconSize/2) * (1 - open.Get())
	})
	return shift, s.Of(shift, s.Opacity(func() float32 { return clamp01((open.Get() - 0.2) / 0.7) }))
}

// playOnce 让图标跟着出现播一次：出现后的下一帧才算激活，图标从未激活变成激活时播。
func playOnce() func() bool {
	on := ui.NewSignal(false)
	ui.OnFrame(func(ui.Frame) bool {
		on.Set(true)
		return false
	}).Start()
	return on.Get
}

// toastView 给全应用的提示条换上玻璃胶囊外观，在内容区居中。放在根视图里只建一次。
func (a *app) toastView() {
	c := ui.Current()
	hidden := c.WindowHidden()

	type toastFlush struct {
		epoch  int
		hidden bool
	}
	ui.Watch(func() toastFlush {
		return toastFlush{epoch: epoch.Get(), hidden: hidden.Get()}
	}, func(st, _ toastFlush) {
		if a.toastsReset {
			c.CloseToast("")
			a.toastsReset = false
		}
		if !st.hidden && len(a.toasts) > 0 {
			for _, t := range a.toasts {
				c.AddToast(t)
			}
			a.toasts = a.toasts[:0]
		}
	})

	ui.ToastViewportBase(func(v ui.Element) {
		// 视口固定铺满窗口，让旧行相对它平滑移位。空白处必须把输入交给下层。
		// mygo 的提示条层永远盖在其它浮层之上：开着菜单时先让开，否则靠底的菜单项点不到
		yield := live(a.anyMenuOpen)
		v.IgnoreInput(yield).Style(s.Opacity(func() float32 {
			if yield() {
				return 0
			}
			return 1
		}))
		v.PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Justify(s.End),
			s.PaddingRight(edge),
			s.PaddingLeft(live(func() float32 {
				if a.screen == screenMain {
					return sideRoom + edge
				}
				return edge
			})),
			s.PaddingBottom(func() float32 { return max(a.bottomFloor(), 8) + 12 }),
			s.Align(s.Center), s.Gap(8),
		)
	}, func(p ui.ToastParts) {
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		box := p.Root.Style(
			s.Direction(s.Horizontal), s.MinHeight(barH), s.NoShrink(true), s.MaxWidth(560),
			s.Padding(barPad, barPad, barPad, toastLeft), s.Gap(4), s.Align(s.Center), s.Radius(barH/2),
		)
		panelGlass(box)
		animateCapsule(box, barH/2, true)
		iconStyle, contentStyle := toastReveal(box)
		failed := p.Type == toastError
		box.Children(func() {
			icon, ink := iconUpdates, s.Color{}
			if failed {
				ink = errText(t)
			} else if p.ID == downloadToast {
				icon = iconDownloads
			}
			ui.Box().Style(iconStyle, s.Margin(0, 4, 0, 0), s.NoShrink(true)).IgnoreInput(true).Children(func() {
				glassGlyph(icon, toastIconSize, iconAnimOpts{Active: playOnce(), Color: ink})
			})
			glassText(p.Title).Style(contentStyle, s.FontSize(fontBody), s.FontWeight(500), s.MinWidth(0), s.Shrink(1), s.Margin(6, 8, 6, 0))
			if p.Action != "" {
				ab := p.ActionButton().Style(contentStyle,
					s.Height(barBtn), s.Padding(0, 14), s.Radius(barBtn/2),
					s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.Hover(s.Background(rowHover)),
				)
				ab.Children(func() { glassText(p.Action).Style(s.FontSize(fontBody), s.FontWeight(600)) })
			}
			if !failed {
				return
			}
			closeHov := ui.NewSignal(false)
			closeB := p.CloseButton().Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Style(contentStyle,
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(rowHover)),
			)
			closeB.OnHover(closeHov.Set)
			closeB.Children(func() {
				glassGlyph(iconClose, 13, iconAnimOpts{Hovered: closeHov.Get, Color: s.Palette.TextMuted})
			})
		})
	})
}
