package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The reader's top-center notices (chapter transitions, look-back notes and stitch changes) share one capsule,
// so a notice following another resizes it and crossfades the text instead of closing one capsule over the next.

const (
	noticePad        = 4
	noticeIconMargin = 8
	noticeH          = 40
	noticeW          = 560
	noticeSide       = 16 // Least distance to the window's sides.
	noticeGap        = 12 // Least distance to the top controls beside it.
)

// noticeKey identifies the notice shown. At most one field is set; zero shows none.
type noticeKey struct {
	cross  crossView
	resume uint64
	stitch stitchToast
}

func (a *app) noticeShown() noticeKey {
	r := a.reader
	switch {
	case a.crossShown():
		x := r.cross
		return noticeKey{cross: crossView{x.kind, x.from, x.to, x.source, x.list, r.ended[x.from], x.seq}}
	case a.resumeShown():
		return noticeKey{resume: r.resume.seq}
	case a.stitchShown():
		return noticeKey{stitch: r.stitchToast}
	}
	return noticeKey{}
}

// topBlocks reports whether something centered in the window and w wide would touch the top controls.
// back is the width of the capsule holding Back.
func (a *app) topBlocks(w, back float32) bool {
	half := ui.Current().Size().Get().Width / 2
	return half-w/2 < pastLights(edge)+back+noticeGap || half+w/2 > 2*half-a.capsRoom()
}

// readerNotice draws the capsule level with the top controls, and moves it below them only while they would touch.
func (a *app) readerNotice(showBar func() bool, back *ui.Signal[float32]) {
	c := ui.Current()
	m := locales.In(c.Locale())
	hover, focus := ui.NewSignal(false), ui.NewSignal(false)
	a.crossTimer()
	a.resumeTimer(hover, focus)
	a.stitchTimer()

	reduce := kitPrefs().ReduceMotion
	limit := func() float32 { return max(0, min(noticeW, c.Size().Get().Width-2*noticeSide)) }
	// The width the capsule is heading for; zero until a new capsule is laid out.
	width := ui.NewSignal(float32(0))
	drop := ui.NewAnimated(0, ui.Animation{Duration: 320 * time.Millisecond, Ease: kitEaseOut})
	type spot struct{ sized, below bool }
	ui.Watch(live(func() spot {
		w := width.Get()
		return spot{w > 0, w > 0 && showBar() && a.topBlocks(w, back.Get())}
	}), func(now, was spot) {
		if !now.sized {
			return
		}
		var y float32
		if now.below {
			y = barH + 8 - (barH-noticeH)/2
		}
		// A capsule just appearing starts in its place.
		if reduce || !was.sized {
			drop.Jump(y)
		} else {
			drop.Set(y)
		}
	})

	ui.Row().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(edge+(barH-noticeH)/2), style.Justify(style.Center),
		style.Y(drop.Get),
	).PassThrough(true).Children(func() {
		ui.Show(live(func() bool { return a.noticeShown() != noticeKey{} }), func() {
			box := ui.Row().Style(
				style.Height(noticeH), style.NoShrink(true), style.Padding(noticePad), style.Radius(noticeH/2),
				style.Align(style.Center), style.Justify(style.Center),
			)
			navGlass(box).PassThrough(true)
			box.OnHover(hover.Set)
			ui.Watch(box.FocusWithin, func(in, _ bool) { focus.Set(in) })
			ui.OnCleanup(func() {
				hover.Set(false)
				focus.Set(false)
				width.Set(0)
			})
			animateCapsule(box, noticeH/2, false)
			iconStyle, contentStyle := capsuleReveal(box, noticeH, noticePad+noticeIconMargin)
			box.Children(func() {
				ui.DynamicOn(live(a.noticeShown), func(k noticeKey) {
					// Lay the content out at its final width while the capsule resizes around it, so the text does not truncate on the way.
					row := ui.Row().Style(
						style.NoShrink(true), style.MaxWidth(func() float32 { return max(0, limit()-2*noticePad-2) }),
						style.Gap(8), style.Align(style.Center),
					)
					row.PassThrough(true)
					if !reduce {
						row.Style(
							style.Enter(style.Opacity(0), style.Y(6)), style.Exit(style.Opacity(0), style.Y(-6)),
							ui.Animate(&ui.Transition{
								Opacity: true, Pose: true,
								Animation:    ui.Animation{Delay: 48 * time.Millisecond, Duration: 220 * time.Millisecond, Ease: kitEaseOut},
								ExitDuration: 100 * time.Millisecond, ExitDelay: -1,
							}),
						)
					}
					size := row.Size()
					ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
						if w > 0 {
							width.Set(w + 2*noticePad + 2)
						}
					})
					row.Children(func() {
						switch {
						case k.cross != crossView{}:
							a.crossBody(m, k.cross, iconStyle, contentStyle)
						case k.resume != 0:
							a.resumeBody(m, iconStyle, contentStyle)
						case k.stitch != stitchToast{}:
							stitchBody(m, k.stitch, iconStyle, contentStyle)
						}
					})
				})
			})
		})
	})
}
