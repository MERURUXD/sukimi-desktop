package app

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Previews for Settings › Appearance. They show the user's own works through the parts the pages are made of, so that a setting
// changes a preview as it changes the page. Only the info strip has made-up data, since a work seldom has something for each cell. Settings that meet on one page share a preview. Works hidden from Home stay out of
// them and blurred covers stay blurred. Drawn covers stand in while there is nothing to show.

const (
	lookCardPicW = 156
	lookCardPicH = 98
	lookCardPicR = 10
	lookCardPad  = 6
	lookCardR    = lookCardPicR + lookCardPad

	lookGlassH   = 236
	lookSideW    = 168
	lookTileW    = 104
	lookTileH    = 139
	lookTileGap  = 12
	lookRows     = 4
	lookLoopH    = lookRows * (lookTileH + lookTileGap) // The covers repeat after this height.
	lookLoops    = 400                                  // More than anyone scrolls in one go; it starts in the middle.
	lookScrolled = 56                                   // Into a row, where the top blur shows.
	lookReach    = 8                                    // How far the pointer moves in the preview before the wheel is meant for it.

	lookDetailH   = 268
	lookDetailPad = 20
	lookRest      = 150 * time.Millisecond // Longer than between two events of a wheel.
)

// miniCover is a made-up cover: a sky from top to bottom, a disc in it, and a strip of ground.
type miniCover struct{ top, bottom, disc, ground style.Color }

var miniCovers = []miniCover{
	{style.Hex("#2b4c8c"), style.Hex("#7fb0e6"), style.Hex("#f4c982"), style.Hex("#1c2f57")},
	{style.Hex("#a8385f"), style.Hex("#f0a07c"), style.Hex("#fbe3b4"), style.Hex("#5c1f3d")},
	{style.Hex("#1f6b5c"), style.Hex("#8fd0a8"), style.Hex("#eef2c0"), style.Hex("#143f38")},
	{style.Hex("#5a44a0"), style.Hex("#c49be0"), style.Hex("#f7c4d4"), style.Hex("#33265f")},
	{style.Hex("#b5562c"), style.Hex("#f2c066"), style.Hex("#fff0c4"), style.Hex("#662c18")},
}

// paintMiniCover draws the cover numbered i. It stays inside r without a clip, which would cost a mask for each.
func paintMiniCover(p *ui.Painter, r ui.Rect, radius float32, i int) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	c := miniCovers[i%len(miniCovers)]
	p.FillGradient(r, ui.LinearGradient{Angle: 180, From: c.top, To: c.bottom}, radius)
	d := r.W * 0.42
	x := r.X + r.W*(0.2+0.14*float32(i%3))
	p.Fill(ui.Rect{X: x, Y: r.Y + r.H*0.2, W: d, H: d}, c.disc, d/2)
	g := r.H * 0.24
	p.FillRadii(ui.Rect{X: r.X, Y: r.Y + r.H - g, W: r.W, H: g}, [4]float32{0, 0, radius, radius}, c.ground)
}

// paintMiniLine draws a line of text as a bar.
func paintMiniLine(p *ui.Painter, x, y, w, h float32, c style.Color) {
	p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, c, h/2)
}

// lookChoice is one card of a choice that is easier to see than to read.
type lookChoice struct {
	value, label string
	picture      func() // Builds the picture into a box of lookCardPicW by lookCardPicH, clipped to its corners.
}

// lookChoices is a settings row that shows its options as pictures. In a narrow window the cards go below the name.
// set gets the card, for a change that spreads from it. key makes the cards' keys.
func lookChoices(key, label, hint string, choices []lookChoice, value func() string, set func(v string, card ui.Element)) {
	settingRow(label, hint, func() {
		ui.Row().Key(key).Role(ui.RoleRadioGroup).Label(label).FocusGroup(ui.Horizontal).Style(style.Gap(8), style.Wrap(true), style.Shrink(1)).Children(func() {
			for _, o := range choices {
				var card ui.Element
				card = lookCard(key+"-"+o.value, o.label, func() bool { return value() == o.value }).Role(ui.RoleRadio).Style(
					style.Padding(lookCardPad, lookCardPad, 8, lookCardPad), style.Radius(lookCardR),
				)
				card.Children(func() {
					ui.Column().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Box().AccessHidden(true).IgnoreInput(true).Style(
							style.Width(lookCardPicW), style.Height(lookCardPicH), style.Radius(lookCardPicR), style.Overflow(style.Clip),
						).Children(func() {
							o.picture()
							lookFrame(lookCardPicR)
						})
						ui.Text(o.label).Style(style.FontSize(fontSmall), style.SingleLine(true))
					})
				}).OnClick(act(func() { set(o.value, card) }))
			}
		})
	})
}

// lookCard is the face of a pictured option, which the app icons share.
func lookCard(key, label string, on func() bool) ui.Element {
	tk := kitTokens()
	hov := ui.NewSignal(false)
	return ui.ButtonBase().Key(key).Label(label).Checked(live(on)).OnHover(hov.Set).Style(
		style.BorderWidth(2),
		style.Dynamic(live(func() style.Attr {
			switch {
			case on():
				return style.Of(style.Background(tk.SurfaceSelected), style.BorderColor(tk.BorderStrong))
			case hov.Get():
				return style.Of(style.Background(rowHover), style.BorderColor(style.Transparent))
			}
			return style.Of(style.Background(style.Transparent), style.BorderColor(style.Transparent))
		})),
	)
}

// lookFrame outlines a picture, whose edge may have the color of what is around it.
func lookFrame(radius float32, more ...float32) {
	tk := kitTokens()
	edge := tk.Hairline
	if tk.HighContrast {
		edge = tk.Border
	}
	ui.Box().IgnoreInput(true).Style(lookFill(), style.Radius(radius, more...), style.BorderWidth(1), style.BorderColor(edge))
}

func lookFill() style.Attr {
	return style.Of(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
}

// lookWindow is a window of the app in the theme t, only hinted at.
func lookWindow(p *ui.Painter, r ui.Rect, t *ui.Theme) {
	tk := kitTokensFor(t, false)
	p.Fill(r, tk.Canvas, 0)
	side := ui.Rect{X: r.X + 6, Y: r.Y + 6, W: 38, H: r.H - 12}
	p.Fill(side, tk.Surface, 7)
	ink := tk.Ink.Alpha(0.28)
	for i := range 4 {
		y := side.Y + 10 + float32(i)*12
		if i == 0 {
			p.Fill(ui.Rect{X: side.X + 4, Y: y - 4, W: side.W - 8, H: 11}, tk.SurfaceSelected, 4)
		}
		p.Fill(ui.Rect{X: side.X + 8, Y: y, W: 4, H: 4}, ink, 1.5)
		paintMiniLine(p, side.X+15, y+0.5, []float32{14, 11, 15, 10}[i], 3, ink)
	}
	x := side.X + side.W + 9
	paintMiniLine(p, x, r.Y+12, 26, 4, ink)
	// Plain blocks, since colors here would draw the eye away from the choice.
	const w, h, gap = 26, 36, 5
	for i := range 6 {
		p.Fill(ui.Rect{X: x + float32(i%3)*(w+gap), Y: r.Y + 25 + float32(i/3)*(h+gap), W: w, H: h}, tk.Ink.Alpha(0.1), 4)
	}
}

func lookThemePicture(value string) func() {
	return func() {
		ui.Box().Style(lookFill()).Draw(func(p *ui.Painter, r ui.Rect) {
			switch value {
			case "light":
				lookWindow(p, r, lightTheme)
			case "dark":
				lookWindow(p, r, darkTheme)
			default: // Follow the system: half of each.
				lookWindow(p, r, lightTheme)
				var half ui.Path
				half.MoveTo(r.X+r.W*0.62, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X+r.W*0.38, r.Y+r.H).Close()
				p.ClipPath(&half, func() { lookWindow(p, r, darkTheme) })
			}
		})
	}
}

// lookWorks lists up to n works of the library that Home may show, the last read first. skip, which may be nil, leaves out more.
func (a *app) lookWorks(n int, skip func(*manga) bool) []*manga {
	if a.homeHidePending() {
		return nil
	}
	best := make([]*manga, 0, n+1)
	for _, m := range a.mangas {
		if len(best) == n && m.read <= best[n-1].read {
			continue // Before the checks below, which cost more.
		}
		if a.homeHidden(m) || a.personalRepresentative(m.id) != m.id || skip != nil && skip(m) {
			continue
		}
		at, _ := slices.BinarySearchFunc(best, m, func(x, y *manga) int {
			return cmp.Or(cmp.Compare(y.read, x.read), -1) // After those read at the same time.
		})
		best = slices.Insert(best, at, m)
		best = best[:min(len(best), n)]
	}
	return best
}

// lookStage is a preview at the top of a group of settings. It has several panes of glass, each of which reads what is behind it anew
// on every frame, so it is kept as one picture while the page or the library in the other preview scrolls, as frozen reports. At other times what
// changes in it would pay for the picture on top, so it is drawn as it is. Assistive technology skips it, and body decides what the pointer reaches.
func (a *app) lookStage(key string, slides bool, body func(width func() float32, frozen func() bool)) {
	c := ui.Current()
	settingsSectionRows++
	stage := ui.Box().Key(key).AccessHidden(true).Style(
		style.Radius(settingsTileR), style.Overflow(style.Clip), style.Background(kitTokens().Canvas),
	)
	moved, moving := lookBusy(ui.NewSignal(false))
	lookMoves(stage, moved)
	frozen := func() bool { return moving() || !slides && a.lookSliding.Get() }
	ui.Effect(func() {
		if frozen() {
			stage.Effect(flatten{})
		} else {
			stage.Effect(nil)
		}
	})
	size, win := stage.Size(), c.Size()
	stage.Children(func() {
		body(func() float32 {
			if w := size.Get().Width; w > 0 {
				return w
			}
			return max(win.Get().Width-a.sideRoom()-shelfRight, 1) // Until it is laid out.
		}, frozen)
		// The page has the same color, so an outline tells where the preview ends.
		lookFrame(settingsGroupR, settingsGroupR, settingsTileR, settingsTileR)
	})
}

// lookGlassStage is a library to scroll under the top edge, with the sidebar, a floating bar and a panel in the app's material.
func (a *app) lookGlassStage() {
	a.lookStage("look-glass", true, func(width func() float32, _ func() bool) {
		m, tk := locales.In(ui.Current().Locale()), kitTokens()
		const left = edge + lookSideW + 12
		type grid struct {
			cols  int
			works int // Changes with the works shown, so that the grid is built anew.
		}
		cols := func() int { return max(int((width()-left)/(lookTileW+lookTileGap))+1, 1) }
		var works []*manga
		shown := live(func() grid {
			n := cols()
			works = a.lookWorks(lookRows*n, nil)
			h := len(works)
			for _, w := range works {
				h = h*31 + w.id
			}
			return grid{n, h}
		})
		scroll := ui.NewScrollState()
		scroll.ScrollTo(0, lookLoops/2*lookLoopH+lookScrolled)
		slid, _ := lookBusy(a.lookSliding)
		ui.Watch(scroll.Y, func(float32, float32) { slid() })
		// The glass lets the pointer through to the covers behind it.
		over := func(el ui.Element) ui.Element { return el.IgnoreInput(true) }
		view := ui.Box()
		aimed := lookAimed(view)
		view.Style(style.Height(lookGlassH)).Children(func() {
			ui.ScrollView().Key("look-library").Style(lookFill()).TrackScroll(scroll).Scrollbars(false).IgnoreInput(func() bool { return !aimed() }).Children(func() {
				ui.DynamicOn(shown, func(g grid) {
					// The covers go round without an end, at which the page would take the wheel. Two copies are enough for the view:
					// the one it has left moves on to the other side of the next.
					ui.Box().Style(style.Height(lookLoops*lookLoopH), style.NoShrink(true)).Children(func() {
						for side := range 2 {
							loop := ui.Box().Style(
								style.Position(style.Absolute), style.Left(left), style.Right(0), style.Height(lookLoopH),
								style.Top(func() float32 { return float32(lookLoopAt(scroll.Y(), side)) * lookLoopH }),
							)
							loop.Children(func() {
								for i := range lookRows * g.cols {
									tile := ui.Box().Style(
										style.Position(style.Absolute),
										style.Left(float32(i%g.cols)*(lookTileW+lookTileGap)), style.Top(float32(i/g.cols)*(lookTileH+lookTileGap)),
										style.Width(lookTileW), style.Height(lookTileH), style.Radius(coverR), style.Overflow(style.Clip), style.Background(tk.SurfaceSubtle),
									)
									if len(works) == 0 {
										tile.Draw(func(p *ui.Painter, r ui.Rect) { paintMiniCover(p, r, coverR, i) })
										continue
									}
									tile.Children(func() {
										a.coverArtGrid(tile, works[i%len(works)], func() bool { return false }, "", func() bool { return true })
									})
								}
							})
						}
					})
				})
			})
			// Back to the middle between two visits, where the same covers show.
			view.OnHover(func(in bool) {
				if y := ui.Untrack(scroll.Y); !in && math.Abs(float64(y)/lookLoopH-lookLoops/2) > lookLoops/8 {
					scroll.ScrollTo(0, lookLoops/2*lookLoopH+float32(math.Mod(float64(y), lookLoopH)))
				}
			})
			topEdgeScrim("look-scrim", func() float32 { return 0 }, live(func() bool { return scroll.Y() > 1 }), live(func() bool { return a.cfg.TopBlur }))
			sidebarGlass(over(ui.Column()).Style(
				style.Position(style.Absolute), style.Left(edge), style.Top(edge), style.Bottom(edge), style.Width(lookSideW),
				style.Radius(chromeR), style.Padding(12, navInset), style.Gap(2),
			)).Children(func() {
				for i, it := range []struct {
					icon  *ui.SVG
					label string
				}{{iconLibrary, m.NavLibrary()}, {iconUpdates, m.NavUpdates()}, {iconHistory, m.NavHistory()}} {
					ui.Row().Style(style.Height(barBtn), style.Radius(itemR), style.Padding(0, 10), style.Gap(10), style.Align(style.Center),
						style.When(func() bool { return i == 0 }, style.Background(tk.SurfaceSelected))).Children(func() {
						ui.Icon(it.icon).Style(style.Width(18), style.Height(18), style.NoShrink(true))
						ui.Text(it.label).Style(style.FontSize(fontBody), style.SingleLine(true))
					})
				}
			})
			navGlass(over(ui.Row()).Style(
				style.Position(style.Absolute), style.Left(left), style.Top(edge), style.Height(barH), style.Radius(capsR),
				style.Padding(0, 16), style.Gap(14), style.Align(style.Center),
			)).Children(func() {
				ui.Text(m.NavLibrary()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				for _, icon := range []*ui.SVG{iconSearch, iconFilter} {
					ui.Icon(icon).Style(style.Width(18), style.Height(18), style.NoShrink(true))
				}
			})
			// The work the panel names is the first cover.
			ui.Show(live(func() bool { return shown().works != 0 && len(works) > 0 }), func() {
				panelGlass(over(ui.Column()).Style(
					style.Position(style.Absolute), style.Right(20), style.Bottom(20), style.Width(232), style.Radius(chromeR),
					style.Padding(14, 16), style.Gap(4),
				)).Children(func() {
					first := func() *manga {
						if len(works) == 0 {
							return &manga{}
						}
						return works[0]
					}
					ui.Text(live(func() string { return first().title })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
					ui.Show(live(func() bool { return first().author != "" }), func() {
						ui.Text(live(func() string { return first().author })).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
					})
				})
			})
		})
	})
}

// lookSubject is the work the preview of the detail page shows: the one left open, or else the last read. It may be nil.
func (a *app) lookSubject() *manga {
	if d := a.detail; d != nil && d.m != nil && !a.homeHidden(d.m) {
		return d.m
	}
	for _, skip := range []func(*manga) bool{a.nsfwBlurred, nil} {
		if ms := a.lookWorks(1, skip); len(ms) > 0 {
			return ms[0]
		}
	}
	return nil
}

// lookDetailOf keeps what the preview shows of m, apart from the page of m, while the tab is built anew.
func (a *app) lookDetailOf(m *manga) *detail {
	if d := a.lookDetail; d != nil && d.m.id == m.id {
		d.m = m // The library may have been read again.
		return d
	}
	a.lookDetail = &detail{m: m}
	return a.lookDetail
}

// lookDetailStage is the head of a work's page: its moving backdrop, and an info strip with something in every cell.
func (a *app) lookDetailStage() {
	a.lookStage("look-detail", false, func(width func() float32, frozen func() bool) {
		c := ui.Current()
		m, tk, t := locales.In(c.Locale()), kitTokens(), ui.Untrack(c.Theme)
		ui.DynamicOn(live(a.lookSubject), func(work *manga) {
			// Once the strip has made the preview taller, it stays so without the strip, or the switch would leave the pointer.
			var tall ui.Size
			body := ui.Column().IgnoreInput(true)
			size := body.Size()
			body.Style(style.MinHeight(func() float32 {
				now := size.Get()
				if now.Width != tall.Width {
					tall = ui.Size{Width: now.Width}
				}
				tall.Height = max(tall.Height, now.Height, lookDetailH)
				return tall.Height
			}), style.Padding(lookDetailPad), style.Gap(16))
			if work == nil {
				work = &manga{}
			}
			d := a.lookDetailOf(work)
			still := func() bool { return !frozen() }
			back := ui.Box().IgnoreInput(true).Style(lookFill(), style.ZIndex(-1), style.Overflow(style.Clip))
			back.Children(func() {
				ui.Show(live(func() bool { return d.m.id != 0 && a.cover(d.m) != nil }), func() {
					a.detailBackdropArt(d, func() float32 { return 0 }, still)
				})
			})
			body.Children(func() {
				if work.id == 0 {
					lookDetailBlank(m)
				} else {
					ui.Row().Style(style.Gap(20), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						cover := ui.Box().Style(style.Width(96), style.Height(128), style.Radius(coverR), style.Overflow(style.Clip), style.NoShrink(true), style.Background(tk.SurfaceSubtle))
						cover.Children(func() { a.coverArt(cover, d.m, false) })
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
							ui.Text(live(func() string {
								if status := detailStatusLabel(m, d.m.status); status != "" {
									return m.DetailCategoryWithStatus(status)
								}
								return m.DetailManga()
							})).Style(style.FontSize(fontSmall), style.FontWeight(600), mutedTextStyle(tk), style.SingleLine(true))
							ui.Text(live(d.name)).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
							ui.Show(live(func() bool { return d.m.author != "" }), func() {
								ui.Text(live(func() string { return d.m.author })).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true),
									style.TextColor(live(func() style.Color { accent, _ := coverAccent(d.m, t); return accent })))
							})
						})
					})
				}
				a.detailOverviewStripOf(d, func(m locales.Messages, textScale float32) stripFace {
					if !a.cfg.detailInfoStrip() {
						return stripFace{}
					}
					return d.strip.arrange(lookStripFace(a.detailNow(), textScale, m), width()-2*lookDetailPad, m)
				}, func() []detailPageMark { return lookBookmarks }, func() style.Edges { return style.Edges{} })
			})
		})
	})
}

// lookLoopAt is the place in the column of the copy with the parity side, of the two that a view scrolled to y shows.
func lookLoopAt(y float32, side int) int {
	first := int(y / lookLoopH)
	return first + (first+side)%2
}

// lookAimed reports whether the pointer was moved over el, rather than el under a resting pointer by a scroll of the page. A wheel that
// scrolls the page goes on doing so as the preview passes under it, also with the next turn of the wheel.
func lookAimed(el ui.Element) func() bool {
	aimed := ui.NewSignal(false)
	var from ui.Point // Where the pointer was as el came to rest or the pointer came over it.
	known := false
	leave := func() {
		known = false
		if ui.Untrack(aimed.Get) {
			aimed.Set(false)
		}
	}
	el.OnPointerMove(func(x, y float32) {
		b := el.Bounds()
		now := ui.Point{X: b.X + x, Y: b.Y + y}
		if !known {
			from, known = now, true
			return
		}
		// A hand on the wheel nudges the mouse a little.
		if math.Hypot(float64(now.X-from.X), float64(now.Y-from.Y)) >= lookReach {
			aimed.Set(true)
		}
	})
	el.OnHover(func(in bool) {
		if !in {
			leave()
		}
	})
	lookMoves(el, leave)
	return aimed.Get
}

// lookMoves runs fn after each frame that shows el at another place than the one before.
func lookMoves(el ui.Element, fn func()) {
	var at ui.Rect
	ui.AfterFrame(func() {
		now := el.Bounds()
		if at.W > 0 && (now.X != at.X || now.Y != at.Y) {
			fn()
		}
		at = now
	})
}

// lookBusy sets busy from a call of touch until none came for a moment.
func lookBusy(busy *ui.Signal[bool]) (touch func(), get func() bool) {
	c := ui.Current()
	var last time.Time
	var cancel func()
	var wait func(time.Duration)
	wait = func(d time.Duration) {
		cancel = c.After(d, func() {
			cancel = nil
			if left := lookRest - c.Now().Sub(last); left > 0 {
				wait(left)
				return
			}
			busy.Set(false)
		})
	}
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
			busy.Set(false)
		}
	})
	return func() {
		last = c.Now()
		busy.Set(true)
		if cancel == nil {
			wait(lookRest)
		}
	}, busy.Get
}

// lookDetailBlank stands in for a work while the library has none to show.
func lookDetailBlank(m locales.Messages) {
	ui.Row().Style(style.Gap(20), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(96), style.Height(128), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) { paintMiniCover(p, r, coverR, 0) })
		ui.Text(m.SettingsDetailPreviewEmpty()).Style(style.FontSize(fontBody), mutedTextStyle(kitTokens()), style.Shrink(1))
	})
}

var lookBookmarks = []detailPageMark{{sample: 1}, {sample: 2}, {sample: 3}, {sample: 4}, {sample: 5}}

// lookStripFace is a made-up strip in which every cell has something to show: a weekly work, last read two days ago.
func lookStripFace(now time.Time, textScale float32, m locales.Messages) stripFace {
	const next = 3 // Days until the next chapter.
	loc := now.Location()
	day := func(n int) time.Time { return now.AddDate(0, 0, n) }
	f := stripFace{todayDay: stripRhythmTodayKey(localDay(now)), textScale: textScale}

	f.fc = forecastCellState{
		show: true, clickable: true, hasInfo: true,
		label:  m.DetailForecastNextLabel(),
		value:  formatDateWindow(m, day(next), day(next), loc),
		sub:    m.DetailForecastWeekday(formatWeekdayShort(m, day(next).Weekday())),
		rhythm: releaseRhythm{hasWin: true, winFrom: next, winTo: next},
	}
	for _, ago := range []int{32, 25, 18, 11, 4} {
		f.fc.rhythm.ago[f.fc.rhythm.n] = ago
		f.fc.rhythm.n++
	}

	for i, minutes := range []time.Duration{9, 7, 12, 8} {
		label := strconv.Itoa(27 + i)
		f.plan.segs[i] = catchUpSeg{label: label, title: label, dur: minutes * time.Minute, chapterCount: 1, next: i == 0}
		f.plan.n++
		f.cu.dur += minutes * time.Minute
	}
	f.cu.show, f.cu.unread = true, f.plan.n
	f.cu.value, f.cu.sub = m.DetailCatchUpCellValue(formatEstShort(m, f.cu.dur)), m.DetailCatchUpRemaining(f.cu.unread)

	read := 0
	for i, chapters := range []int{4, 6, 3, 8, 5} {
		date := stripDay{date: formatDateMD(day(-10 + 2*i)), chapters: chapters}
		if i > 0 {
			date.gap = 2
		}
		f.tc.days.days[i] = date
		f.tc.days.n++
		read += chapters
	}
	f.tc.show = true
	f.tc.value = m.DetailTimelineTotal(formatEstShort(m, 3*time.Hour+20*time.Minute))
	f.tc.sub = joinNonEmpty(" · ", m.DetailTimelineReadCount(read), m.DetailTimelineLast(formatDateMD(day(-2))))

	f.bmKey = bookmarksListKey{count: len(lookBookmarks)}
	f.sim = similarCell{show: true, count: 12}
	return f
}

// paintMiniPage draws the made-up comic page numbered i: a few panels on white paper, whatever the theme.
func paintMiniPage(p *ui.Painter, r ui.Rect, i int) {
	p.Fill(r, style.Hex("#f6f5f2"), 0)
	const in, gap = 3, 2
	x, y, w, h := r.X+in, r.Y+in, r.W-2*in, r.H-2*in
	tone := func(k int) style.Color {
		return []style.Color{style.Hex("#3c3c42"), style.Hex("#9a9aa2"), style.Hex("#cfcfd4")}[(i+k)%3]
	}
	top := h * []float32{0.34, 0.5, 0.6}[i%3]
	split := (w - gap) * []float32{0.6, 0.4, 0.5}[i%3]
	wide := ui.Rect{X: x, Y: y, W: w, H: top}
	pair := y + top + gap
	if i%2 == 0 { // The wide panel at the bottom.
		wide.Y, pair = y+h-top, y
	}
	p.Fill(wide, tone(0), 1)
	d := top * 0.6
	p.Fill(ui.Rect{X: x + w*0.55, Y: wide.Y + (top-d)/2, W: d, H: d}, style.Hex("#f6f5f2"), d/2)
	p.Fill(ui.Rect{X: x, Y: pair, W: split, H: h - top - gap}, tone(1), 1)
	p.Fill(ui.Rect{X: x + split + gap, Y: pair, W: w - split - gap, H: h - top - gap}, tone(2), 1)
}

// lookGlassHint tells why the choice of material changes nothing.
func lookGlassHint(m locales.Messages) string {
	if prefs := kitPrefs(); prefs.ReduceTransparency || prefs.HighContrast {
		return m.SettingsGlassStyleForcedSolid()
	}
	return ""
}
