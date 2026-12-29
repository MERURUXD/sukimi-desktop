package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Operation and page feedback are shown in different places:
// - A specific operation's success, blocked state, or failure uses a bottom notice (say or fail).
// Late background results use the same notice instead of attaching to a page.
// - Page data failures belong beneath the page heading, including a failed refresh that keeps old data; see pageProblem in loadstate.go.
//
// Failures stay up longer; hover pauses dismissal. Notices arriving while the window is hidden remain queued,
// so their display time starts only after the window is shown again, including when returning from the tray.
// A notice's type picks its icon; one without a type only informs.
const (
	toastError  = "error"
	toastDone   = "done"   // Something went through.
	toastArm    = "arm"    // Waits for a second press.
	toastDelete = "delete" // Waits for a second press that removes something.
	failLife    = 10 * time.Second
	undoLife    = 8 * time.Second
)

// say shows a notice and dismisses it after a short interval.
func (a *app) say(text string) { a.sayFor(text, 0) }

// sayFor specifies a notice duration; zero uses the default.
func (a *app) sayFor(text string, life time.Duration) {
	a.toast(ui.Toast{ID: text, Title: text, Timeout: life})
}

// done says that an operation went through.
func (a *app) done(text string) { a.toast(ui.Toast{ID: text, Title: text, Type: toastDone}) }

// sayArm asks for the second press of an action of the given type, toastArm or toastDelete, for as long as it waits.
func (a *app) sayArm(text, kind string) {
	a.toast(ui.Toast{ID: text, Title: text, Type: kind, Timeout: removeArm})
}

// sayAction adds a button such as Undo to a notice and automatically dismisses it when its time expires.
func (a *app) sayAction(text, action string, life time.Duration, onAction func()) {
	if life == 0 {
		life = undoLife
	}
	a.toast(ui.Toast{Title: text, Action: action, OnAction: onAction, Timeout: life, Type: toastDone})
}

// fail reports an operation failure with a dismiss button.
func (a *app) fail(text string) {
	a.toast(ui.Toast{ID: text, Title: text, Type: toastError, Timeout: failLife})
}

// Queue toasts first. Background callbacks have no UI Context, so toastView submits them to the window.
func (a *app) toast(t ui.Toast) {
	if t.Title != "" {
		// Wrap MyGo's notice-button callbacks with act: an action like Retry may only set fields and start work, otherwise repaint waits for the result.
		if t.OnAction != nil {
			t.OnAction = act(t.OnAction)
		}
		a.toasts = append(a.toasts, t)
		touch()
	}
}

// raiseFloor registers a bottom bar's height above the edge so notices can stack above it. Unregister on teardown.
// The highest registered floor follows mounted view structure and can therefore be updated while building a view.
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

// bottomFloor returns the highest mounted bottom-bar floor, or zero if none is mounted.
func (a *app) bottomFloor() float32 { return a.floorSignal().Get() }

// Expand from the center and reverse for dismissal. When replacing a notice, move old text away before opening the new text so it does not overlap.
func animateCapsule(box ui.Element, radius float32, stacked bool) {
	tr := &ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}
	var fromY float32
	if stacked {
		// A new row enters from below while earlier rows move up. Multiline rows take up their actual height.
		fromY = 100
		tr.Animation.Delay = 64 * time.Millisecond
		tr.ExitDelay = -1
	}
	if kitPrefs().ReduceMotion {
		box.Style(s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)), ui.Animate(tr))
		return
	}
	tr.Position, tr.Pose = stacked, true
	tr.Width = !stacked // A reader notice replacing another resizes the capsule.
	tr.Animation.Duration, tr.Animation.Ease = 480*time.Millisecond, kitEaseOut
	tr.ExitDuration = 320 * time.Millisecond
	pill := s.ClipInset(s.Inset{Left: 50, Right: 50, Percent: true, Radius: radius})
	enter := s.Of(s.Opacity(0), s.Scale(0.8), s.TranslatePercent(0, fromY))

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

// Lay out the final content throughout. Reveal the centered icon first, then slide it left as the text and buttons appear.
func capsuleReveal(box ui.Element, height, iconLeft float32) (icon, content s.Attr) {
	if kitPrefs().ReduceMotion {
		return s.Of(), s.Of()
	}
	size := box.Size()
	open := ui.NewAnimated(0, ui.Animation{Delay: 260 * time.Millisecond, Duration: 400 * time.Millisecond, Ease: ui.EaseOut})
	open.Set(1)
	box.Style(s.ClipInset(func() s.Inset {
		b := size.Get()
		closed := 1 - open.Get()
		x := 50 * max(0, 1-height/max(b.Width, 1)) * closed
		y := 50 * max(0, 1-height/max(b.Height, 1)) * closed
		return s.Inset{Percent: true, Left: x, Right: x, Top: y, Bottom: y, Radius: height / 2}
	}))
	shift := s.X(func() float32 {
		return (size.Get().Width/2 - iconLeft - toastIconSize/2) * (1 - open.Get())
	})
	return shift, s.Of(shift, s.Opacity(func() float32 { return clamp01((open.Get() - 0.2) / 0.7) }))
}

// playOnce starts the icon once, on the first active frame after it appears.
func playOnce() func() bool {
	on := ui.NewSignal(false)
	ui.OnFrame(func(ui.Frame) bool {
		on.Set(true)
		return false
	}).Start()
	return on.Get
}

// toastInsetRight keeps notices beside the reader's settings panel rather than over its actions.
func (a *app) toastInsetRight() float32 {
	r := a.reader
	if a.screen != screenReader || r == nil || r.pop != popSettings {
		return edge
	}
	// The panel stands at the dock's right end, and the dock is centered.
	return (r.viewW-min(dockW, r.viewW-32))/2 + readerPanelW + edge
}

// toastView renders app-wide notices as glass pills centered in the content area. Build it once at the root.
func (a *app) toastView() {
	c := ui.Current()
	hidden := c.WindowHidden()

	// Open menus hide notices, so hold new ones rather than let their time run out unseen.
	type toastFlush struct {
		epoch  int
		hidden bool
	}
	ui.Watch(func() toastFlush {
		return toastFlush{epoch: epoch.Get(), hidden: hidden.Get() || a.anyMenuOpen()}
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

	gauge := live(a.gaugeRoom)
	ui.ToastViewportBase(func(v ui.Element) {
		// Keep a fixed, window-sized viewport so old rows can move smoothly. Empty regions must pass input through.
		// MyGo's toast layer is above other overlays. Give open menus room so lower menu items stay clickable.
		yield := live(a.anyMenuOpen)
		v.IgnoreInput(yield).Style(s.Opacity(func() float32 {
			if yield() {
				return 0
			}
			return 1
		}))
		v.PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Justify(s.End),
			s.PaddingRight(live(a.toastInsetRight)),
			s.PaddingLeft(live(func() float32 {
				if a.screen == screenMain {
					return a.sideRoom() + edge
				}
				return edge
			})),
			s.PaddingBottom(func() float32 { return max(a.bottomFloor(), 8) + 12 + gauge() }),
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
		iconStyle, contentStyle := capsuleReveal(box, barH, toastLeft)
		failed := p.Type == toastError
		if failed {
			p.Root.Role(ui.RoleAlert)
		}
		if p.Description != "" {
			p.Root.Label(joinDot(p.Title, p.Description))
		}
		box.Children(func() {
			icon, ink := iconInfo, s.Color{}
			switch {
			case failed:
				icon, ink = iconCircleAlert, errText(t)
			case p.ID == downloadToast:
				icon = iconDownloads
			case p.Type == toastDone:
				icon = iconCircleCheck
			case p.Type == toastArm:
				icon = iconCircleAlert
			case p.Type == toastDelete:
				icon = iconTrash
			}
			ui.Box().Style(iconStyle, s.Margin(0, 4, 0, 0), s.NoShrink(true)).IgnoreInput(true).Children(func() {
				animIcon(icon, toastIconSize, iconAnimOpts{Active: playOnce(), Color: ink})
			})
			if p.Description != "" {
				ui.Column().Style(contentStyle, s.MinWidth(0), s.Shrink(1), s.Gap(2), s.Margin(6, 8, 6, 0)).Children(func() {
					ui.Text(p.Title).Style(s.FontSize(fontBody), s.FontWeight(500), s.MinWidth(0), s.Shrink(1))
					ui.Text(p.Description).Style(s.FontSize(fontSmall), s.TextColor(panelMuted()), s.MinWidth(0), s.Shrink(1))
				})
			} else {
				ui.Text(p.Title).Style(contentStyle, s.FontSize(fontBody), s.FontWeight(500), s.MinWidth(0), s.Shrink(1), s.Margin(6, 8, 6, 0))
			}
			if p.Action != "" {
				ab := p.ActionButton().Style(contentStyle,
					s.Height(barBtn), s.Padding(0, 14), s.Radius(barBtn/2),
					s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.Hover(s.Background(rowHover)),
				)
				ab.Children(func() { ui.Text(p.Action).Style(s.FontSize(fontBody), s.FontWeight(600)) })
			}
			if !failed {
				return
			}
			closeHov := ui.NewSignal(false)
			closeB := p.CloseButton().Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Style(contentStyle,
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.TextColor(panelMuted()), s.Hover(s.Background(rowHover)),
			)
			closeB.OnHover(closeHov.Set)
			closeB.Children(func() {
				animIcon(iconClose, 13, iconAnimOpts{Hovered: closeHov.Get, Color: panelMuted()})
			})
		})
	})
}
