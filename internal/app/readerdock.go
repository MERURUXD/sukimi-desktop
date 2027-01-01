package app

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The reader keeps every reading control in one dock at the bottom: chapter, previous and next chapter, progress, bookmark and settings.
// The top holds only Back, transient notices and the window controls. Each edge wakes and hides on its own (readerEdge).

const (
	dockW      = 920
	dockH      = barBtn + 16
	dockBottom = 18
	dockFloor  = dockBottom + dockH
	// Below this progress width the chapter buttons drop their text. Long labels and long titles reach it before narrow windows do.
	dockProgressMin = 280
	dockChapterMaxW = 180
	readerTopMaxW   = 520
)

// readerEdge shows one edge of the reader chrome. It wakes for barIdle, stays while busy, and once shown is kept by keep without being revealed by it.
type readerEdge struct {
	shown func() bool
	wake  func()
}

func newReaderEdge(c *ui.Context, since *time.Time, busy, keep func() bool) readerEdge {
	awake := ui.NewSignal(c.Now().Sub(*since) < barIdle)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	schedule := func(d time.Duration) {
		stop()
		cancel = c.After(d, func() {
			cancel = nil
			if !ui.Untrack(keep) {
				awake.Set(false)
			}
		})
	}
	wake := func() {
		*since = c.Now()
		awake.Set(true)
		schedule(barIdle)
	}
	if awake.Peek() {
		schedule(barIdle - c.Now().Sub(*since))
	}
	ui.OnCleanup(stop)
	ui.Watch(busy, func(now, was bool) {
		if was && !now {
			wake()
		}
	})
	ui.Watch(keep, func(now, was bool) {
		if was && !now && awake.Peek() {
			wake()
		}
	})
	return readerEdge{shown: func() bool { return awake.Get() || busy() }, wake: wake}
}

// readerTop draws Back and, beside it, the return from a look-back, result notices and source-switch hints. It returns the row, the capsule and Back.
func (a *app) readerTop() (row, caps, back ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	right := live(func() float32 {
		if macUI || a.isFullScreen() {
			return edge
		}
		return 14 + capsW + sideGap
	})
	row = ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return pastLights(edge) }), style.Right(right), style.Height(barH)).DragWindow()
	row.Children(func() {
		// Reduce the padding by one to account for the glass border.
		caps = ui.Row().Style(style.MaxWidth(readerTopMaxW), style.MinWidth(0), style.Shrink(1), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(caps).Children(func() {
			back = barIcon(m.ReaderBack(), iconBack, 22, false).Style(style.NoShrink(true)).Tooltip(m.ReaderBackShortcut()).OnClick(act(a.closeReader))
			a.rewindButton(m)
			noticeText := live(func() string {
				if r.bookmarkError != nil {
					return r.bookmarkError.text(m)
				}
				return r.notice.text(m)
			})
			ui.Show(func() bool { return noticeText() != "" }, func() {
				ui.Row().Style(
					style.Height(28), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12), style.Margin(0, 6, 0, 0),
					style.Radius(14), style.Align(style.Center),
					style.Background(func() style.Color { return fillColor(c.Theme()) }),
				).Children(func() {
					ui.Text(noticeText).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0)).TooltipTruncated()
				})
			})
			a.readerHint(r)
		})
	})
	return row, caps, back
}

// readerDock draws the dock and returns it with its last control. Seeking keeps the dock visible when a drag leaves it.
func (a *app) readerDock(seeking *ui.Signal[bool]) (dock, last ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	a.raiseFloor(dockFloor)
	dock = ui.Row().Style(
		style.Position(style.Absolute), style.Bottom(dockBottom), style.Height(dockH),
		style.Padding(0, 8-1), style.Gap(8), style.Radius(dockH/2), style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			epoch.Get()
			w := min(dockW, r.viewW-32)
			if w <= 0 {
				return style.Of(style.Width(0), style.Opacity(0))
			}
			return style.Of(style.Left((r.viewW-w)/2), style.Width(w))
		}),
	)
	var chapters, settings, progress ui.Element
	navGlass(dock).Children(func() {
		chapters = a.dockChapter(r)
		ui.Show(live(func() bool { return r.rt != nil }), func() { a.routeButton(r) })
		barDivider()
		ui.DynamicOn(live(func() bool { return r.mode == "rtl" }), func(rtl bool) {
			prevOn := live(func() bool { _, ok := r.before(r.here()); return ok })
			// Multi-source navigation stays actionable while pending, uncertain, or awaiting a choice so the reader can see why it cannot continue.
			nextOn := live(func() bool {
				k := r.onward(r.here()).kind
				return k == onGo || r.rt != nil && k != onEnd
			})
			prev := func() { a.chapterButton(m.ReaderPreviousChapter(), prevOn, rtl, func() { a.stepChapter(-1) }) }
			next := func() { a.chapterButton(m.ReaderNextChapter(), nextOn, !rtl, func() { a.stepChapter(1) }) }
			if rtl {
				next()
			} else {
				prev()
			}
			a.dockCounter(r)
			progress = a.pageProgress(rtl, seeking)
			a.watchDockTight(r, progress)
			if rtl {
				prev()
			} else {
				next()
			}
		})
		barDivider()
		ui.Row().Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
			a.dockBookmark(r)
			settings = barIconBaseLive(m.ReaderSettings(), iconSettings2, 20, live(func() bool { return r.pop == popSettings })).
				HasPopup(ui.PopupDialog).Expanded(live(func() bool { return r.pop == popSettings })).
				Tooltip(live(func() string {
					if r.setMotion.closed() {
						return m.ReaderSettings()
					}
					return ""
				})).
				OnClick(act(func() { r.toggle(popSettings) }))
		})
	})
	a.previewView(dock, func() ui.Element { return progress }, func() bool { return r.mode == "rtl" })
	a.chapterMenu(dock, chapters)
	a.readerSettings(dock, settings)
	return dock, settings
}

// dockChapter names the current chapter and opens the chapter menu. Its group carries the work and chapter for screen readers.
func (a *app) dockChapter(r *reader) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	name := live(func() string { return r.here().chapter().name })
	full := live(func() string { return r.d.name() + " · " + name() })
	open := live(func() bool { return r.pop == popChapters })
	hovered := ui.NewSignal(false)
	var b ui.Element
	ui.Row().Label(full).Style(style.NoShrink(true), style.MaxWidth(dockChapterMaxW)).Children(func() {
		b = ui.ButtonBase().Key("chapters").Label(m.ReaderChapters()).Value(name).Description(full).
			HasPopup(ui.PopupDialog).Expanded(open).Style(
			style.Height(barBtn), style.MinWidth(0), style.Shrink(1), style.Padding(0, 10, 0, 14), style.Radius(barBtn/2),
			style.Background(func() style.Color {
				if open() {
					return navSelected(c.Theme())
				}
				if hovered.Get() {
					return rowHover
				}
				return style.Transparent
			}),
		).
			// Suppress the tooltip while the popover is open or morphing: MyGo otherwise hides the popover on the same anchor.
			Tooltip(live(func() string {
				if r.chMotion.closed() {
					return joinDot(m.ReaderChapters(), full())
				}
				return ""
			})).
			OnClick(act(r.openChapterMenu))
		b.OnHover(hovered.Set)
		b.Children(func() {
			ui.Row().Style(style.Gap(4), style.MinWidth(0), style.Align(style.Center)).Children(func() {
				ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
				animIcon(iconUp, 16, iconAnimOpts{Hovered: hovered.Get})
			})
		})
	})
	return b
}

// dockCounter shows the page position. The stitched status and estimated time left sit under it, within the dock's height.
func (a *app) dockCounter(r *reader) {
	m := locales.In(ui.Current().Locale())
	pageText := live(func() string {
		p := r.pages[r.index]
		counter := strconv.Itoa(p.num + 1)
		if sp := r.spread(); len(sp) > 1 {
			counter = fmt.Sprintf("%d-%d", r.pages[sp[0]].num+1, r.pages[sp[len(sp)-1]].num+1)
		}
		return fmt.Sprintf("%s / %d", counter, p.total)
	})
	stitched := live(func() bool {
		_, ok := r.stitchedKeyFor(r.spread())
		return ok
	})
	remain := live(func() string {
		if _, ch, _, ok := a.readerRemaining(); ok {
			return remainText(m, ch)
		}
		return ""
	})
	sub := live(func() string {
		left := remain()
		if stitched() {
			return joinDot(m.ReaderStitchJoined(), left)
		}
		return left
	})
	tip := live(func() string {
		var stitchTip, remainTip string
		if stitched() {
			sp := r.spread()
			stitchTip = m.ReaderStitchMerged(r.pages[sp[0]].num+1, r.pages[sp[1]].num+1)
		}
		if pace, ch, up, ok := a.readerRemaining(); ok {
			remainTip = readerRemainTip(m, pace, readerMode(r), ch, up)
		}
		return joinDot(stitchTip, remainTip)
	})
	label := live(func() string {
		return joinDot(pageText(), sub())
	})
	// Focusable status node exposes the page counter, stitched state, chapter remaining time, and (via Tooltip) catch-up tip to keyboard and screen reader users.
	ui.Column().Focusable().Role(ui.RoleStatus).Label(label).
		Style(style.MinWidth(72), style.NoShrink(true), style.Height(barBtn), style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center)).
		Tooltip(tip).
		Children(func() {
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(stitched, func() {
					animIcon(iconBookOpen, 13, iconAnimOpts{Active: playOnce()})
				})
				ui.Text(pageText).Style(style.TextAlign(style.Center), style.FontSize(fontBody), style.FontWeight(700), style.FontFeatures("tnum"))
			})
			ui.DynamicOn(sub, func(s string) {
				if s != "" {
					ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(glassMuted()), style.SingleLine(true), style.FontFeatures("tnum"))
				}
			})
		})
}

func (a *app) dockBookmark(r *reader) {
	if a.conn == nil {
		return
	}
	type bmKey struct {
		ch      step
		num     int
		rev     uint64
		pending bool
		trusted bool
		unknown bool
	}
	ui.DynamicOn(live(func() bmKey {
		p := r.pages[r.index]
		s := r.stepOf(p)
		a.bookmarkSnapshot()
		return bmKey{
			ch:      s,
			num:     p.num,
			rev:     a.bookmarks.revision,
			pending: a.bookmarks.pages[s.id].pending,
			trusted: a.pageMarksWritable(s.d),
			unknown: s.d.pageMarksUnknown,
		}
	}), func(_ bmKey) {
		a.pageBookmarkButton(r, r.pages[r.index])
	})
}

// Horizontal padding, and the chevron with its gap, around a chapter button's text.
const (
	chapterBtnPad  = 14
	chapterBtnIcon = 18 + 6
)

func chapterButtonW(label string) float32 {
	return shapeText(label, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width + 2*chapterBtnPad + chapterBtnIcon
}

// watchDockTight collapses the chapter buttons when the progress would be too short with their text.
// Always judge the width it would have with the text, so collapsing cannot flip the decision back.
func (a *app) watchDockTight(r *reader, progress ui.Element) {
	m := locales.In(ui.Current().Locale())
	saved := chapterButtonW(m.ReaderPreviousChapter()) + chapterButtonW(m.ReaderNextChapter()) - 2*barBtn
	size := progress.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
		if w <= 0 {
			return
		}
		if r.dockTight {
			w -= saved
		}
		if tight := w < dockProgressMin; tight != r.dockTight {
			r.dockTight = tight
			touch()
		}
	})
}

func (a *app) chapterButton(label string, enabled func() bool, after bool, do func()) ui.Element {
	r := a.reader
	tight := live(func() bool { return r.dockTight })
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Disabled(func() bool { return !enabled() }).
		Tooltip(func() string {
			if tight() {
				return label
			}
			return ""
		}).
		Style(
			style.Height(barBtn), style.NoShrink(true), style.Radius(barBtn/2),
			style.Dynamic(func() style.Attr {
				if tight() {
					return style.Of(style.Width(barBtn), style.Justify(style.Center))
				}
				return style.Padding(0, chapterBtnPad)
			}),
			style.Hover(style.Background(rowHover)),
			style.Disabled(style.Opacity(0.4)),
		)
	b.OnHover(func(in bool) { hovered.Set(in) })
	type look struct{ on, tight bool }
	b.OnClick(act(do)).Children(func() {
		ui.DynamicOn(func() look { return look{enabled(), tight()} }, func(k look) {
			if k.tight {
				// A lone chevron would read as turning one page.
				icon := iconSkipBack
				if after {
					icon = iconSkipForward
				}
				barGlyph(icon, 20, iconAnimOpts{Hovered: hovered.Get, Disabled: !k.on})
				return
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				if !after {
					animIcon(iconBack, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !k.on})
				}
				ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				if after {
					animIcon(iconChevron, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !k.on})
				}
			})
		})
	})
	return b
}

type segState uint8

const (
	segPending segState = iota
	segLoaded
	segRead
	segCurrent
)

func segOf(k int, cur []int, p page) segState {
	switch {
	case slices.Contains(cur, k):
		return segCurrent
	case k < cur[0]:
		return segRead
	case p.data != nil:
		return segLoaded
	}
	return segPending
}

func segColor(s segState, t *ui.Theme, accent style.Color) style.Color {
	switch s {
	case segCurrent:
		return accent
	case segRead:
		return t.Text.Alpha(0.55)
	case segLoaded:
		return t.Text.Alpha(0.3)
	}
	return trackColor(t)
}

func (a *app) pageProgress(rtl bool, seeking *ui.Signal[bool]) ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	dir := ui.LeftToRight
	if rtl {
		dir = ui.RightToLeft
	}
	type chSpan struct {
		ch        step
		lo, total int
	}
	// Set direction on the parent before creating the slider; otherwise its hit testing still assumes left-to-right.
	row := ui.Row().Direction(dir).Style(style.Grow(1), style.MinWidth(0), style.Height(barBtn), style.Gap(3), style.Align(style.Center))
	a.trackPreview(row, rtl)
	return row.Children(func() {
		ui.DynamicOn(live(func() chSpan {
			p := r.pages[r.index]
			lo := slices.IndexFunc(r.pages, func(q page) bool { return q.step == p.step })
			return chSpan{ch: r.stepOf(p), lo: lo, total: p.total}
		}), func(sp chSpan) {
			if sp.lo < 0 || sp.total <= 0 {
				return
			}
			if sp.total > segMax {
				sl := slider(&r.seek, 1, float64(sp.total), ui.SliderOptions{Step: 1}).Style(style.Grow(1), style.MinWidth(0)).Label(m.ReaderJumpPage()).
					OnChange(act(func() { a.show(sp.lo + min(sp.total-1, max(0, int(math.Round(r.seek))-1))) }))
				sl.OnPointer(func(e ui.PointerEvent) {
					switch e.Kind {
					case ui.PointerPress:
						if e.Button == 0 {
							seeking.Set(true)
						}
					case ui.PointerRelease, ui.PointerCancel:
						seeking.Set(false)
					}
				})
				return
			}
			// Keep the focus group and its ReaderJumpPage label on the segmented branch so the >segMax slider keeps a unique label.
			segActive := make([]*ui.Signal[bool], sp.total)
			for i := range segActive {
				segActive[i] = ui.NewSignal(false)
			}
			hoveredIdx, focusedIdx := -1, -1
			syncSeg := func(k int) {
				if i := k - sp.lo; i >= 0 && i < len(segActive) {
					segActive[i].Set(hoveredIdx == k || focusedIdx == k)
				}
			}
			ui.Row().Direction(dir).Role(ui.RoleGroup).Label(m.ReaderJumpPage()).FocusGroup(ui.Horizontal).
				Style(style.Grow(1), style.MinWidth(0), style.Height(barBtn), style.Gap(3), style.Align(style.Center)).
				Children(func() {
					for k := sp.lo; k < sp.lo+sp.total; k++ {
						focused := ui.NewSignal(false)
						key := pageKey{sp.ch.id, r.pages[k].num}
						isCur := live(func() bool { return k < len(r.pages) && slices.Contains(r.spread(), k) })
						desc := live(func() string {
							if k < len(r.pages) && ((k < len(r.pages)-1 && r.stitchedAt(k)) || (k > sp.lo && r.stitchedAt(k-1))) {
								return m.ReaderStitchJoined()
							}
							return ""
						})
						seg := ui.ButtonBase().Label(m.ReaderJumpToPage(r.pages[k].num+1)).Description(desc).Checked(isCur).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
						if ui.Untrack(isCur) {
							seg.Current(ui.CurrentPage)
						}
						// Element.Current is non-reactive, so sync it as the active spread changes within the chapter.
						ui.Watch(isCur, func(now, _ bool) {
							if now {
								seg.Current(ui.CurrentPage)
							} else {
								seg.Current(ui.CurrentNone)
							}
						})
						seg.OnHover(func(in bool) {
							prev := hoveredIdx
							if in {
								hoveredIdx = k
							} else if hoveredIdx == k {
								hoveredIdx = -1
							}
							if hoveredIdx != prev {
								syncSeg(prev)
								syncSeg(hoveredIdx)
							}
						})
						seg.OnFocus(func(in bool) {
							show := in && seg.FocusVisible()
							focused.Set(show)
							prev := focusedIdx
							if show {
								focusedIdx = k
								if focusedIdx != prev {
									syncSeg(prev)
									syncSeg(focusedIdx)
								}
								a.showFocusPreview(key)
							} else {
								if focusedIdx == k {
									focusedIdx = -1
									syncSeg(prev)
								}
								a.clearFocusPreview(key)
							}
						})
						ui.OnCleanup(func() {
							if hoveredIdx == k {
								hoveredIdx = -1
								syncSeg(k)
							}
							if focused.Peek() {
								if focusedIdx == k {
									focusedIdx = -1
									syncSeg(k)
								}
								a.clearFocusPreview(key)
							}
						})
						seg.OnClick(act(func() { a.show(k) })).Children(func() {
							ui.Box().Style(style.Grow(1), style.Dynamic(func() style.Attr {
								epoch.Get()
								t := c.Theme()
								accent := t.Text
								if r.d.m.tinted {
									accent, _ = coverAccent(r.d.m, t)
								}
								if k >= len(r.pages) {
									return style.Of(style.Height(6), style.Radius(4), style.Margin(0), style.Background(trackColor(t)))
								}
								joinNext := k < len(r.pages)-1 && r.stitchedAt(k)
								joinPrev := k > sp.lo && r.stitchedAt(k-1)
								i := k - sp.lo
								isActive := segActive[i].Get()
								if joinNext && i+1 < len(segActive) && segActive[i+1].Get() {
									isActive = true
								}
								if joinPrev && i-1 >= 0 && segActive[i-1].Get() {
									isActive = true
								}
								s := segOf(k, r.spread(), r.pages[k])
								h := float32(6)
								switch {
								case s == segCurrent:
									h = 14
								case isActive:
									h = 12
								}
								// Fuse confirmed stitched pairs across the 3 DIP gap so both halves read as one spread.
								joinRight := (!rtl && joinNext) || (rtl && joinPrev)
								joinLeft := (rtl && joinNext) || (!rtl && joinPrev)
								rad := style.Radius(4)
								margin := style.Margin(0)
								if joinRight {
									rad = style.Radius(4, 0, 0, 4)
									margin = style.Margin(0, -1.5, 0, 0)
								} else if joinLeft {
									rad = style.Radius(0, 4, 4, 0)
									margin = style.Margin(0, 0, 0, -1.5)
								}
								return style.Of(style.Height(h), rad, margin, style.Background(segColor(s, t, accent)))
							}))
						})
					}
				})
		})
	})
}
