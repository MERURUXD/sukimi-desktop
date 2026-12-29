package app

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// bookmarkZoom is a bookmarked page enlarged over the list, like a cover on the detail page. From there it can go on to
// fill the window as the reader, or back to its place.
type bookmarkZoom struct {
	it         BookmarkGalleryItem
	open       bool
	opening    bool // The reader was asked for.
	full       *ui.Bitmap
	fullCancel context.CancelFunc
	fullSeq    uint64
	spread     *ui.Bitmap // The spread the page is half of, at full size.
	joining    bool       // The other half is being looked for.
	at         ui.Rect    // Where the picture is drawn.
	shown      float32    // How far it is on its way there.
	back       ui.Rect    // Where it returns from after the reader could not open, instead of its place in the list.
}

func (a *app) zoomBookmark(h *history, it BookmarkGalleryItem) {
	z := &bookmarkZoom{it: it, open: true}
	h.marks.zoom = z
	a.loadBookmarkZoom(h, z)
}

// loadBookmarkZoom reads the original, and the spread it belongs to if the reader joins those. While the thumbnail is still being fetched there may be none; it is read again
// once that lands.
func (a *app) loadBookmarkZoom(h *history, z *bookmarkZoom) {
	if z == nil || !z.open {
		return
	}
	if rtl, on := a.bookmarkJoins(z.it.MangaID, z.it.WorkID); on && z.spread == nil && !z.joining {
		if bmp, _ := a.bookmarkPageThumb(z.it); bmp != nil { // So the original is stored.
			z.joining = true
			a.findBookmarkSpread(z.it, rtl, true, func(bmp *ui.Bitmap) {
				if z.joining = false; a.history == h && h.marks.zoom == z {
					z.spread = bmp
				}
			})
		}
	}
	if z.full != nil || z.fullCancel != nil {
		return
	}
	st, _ := a.bookmarkMediaStore()
	if st == nil || a.sessionCtx == nil {
		return
	}
	z.fullSeq++
	seq := z.fullSeq
	ctx, cancel := context.WithCancel(a.sessionCtx)
	z.fullCancel = cancel
	a.later(func() func() {
		defer cancel()
		var bmp *ui.Bitmap
		if ctx.Err() == nil {
			if data, _, err := st.OpenImage(z.it.Key); err == nil && ctx.Err() == nil {
				if decoded, err := decodePage(data); err == nil && ctx.Err() == nil {
					bmp = decoded
				}
			}
		}
		canceled := ctx.Err() != nil
		return func() {
			if z.fullSeq == seq {
				z.fullCancel = nil
			}
			if canceled || z.fullSeq != seq || bmp == nil {
				return
			}
			if a.history == h && h.marks.zoom == z && z.full == nil {
				z.full = bmp
			}
		}
	})
}

// bookmarkZoomSpread is the joined spread at the best size at hand, or nil if the page shows alone, and whether the page
// is its left half.
func (a *app) bookmarkZoomSpread(z *bookmarkZoom) (*ui.Bitmap, bool) {
	sp := a.bookmarkSpreadOf(z.it)
	if sp == nil || sp.bmp == nil {
		return nil, false
	}
	if z.spread != nil {
		return z.spread, sp.left
	}
	return sp.bmp, sp.left
}

func (a *app) bookmarkZoomPage(z *bookmarkZoom) *ui.Bitmap {
	if z.full != nil {
		return z.full
	}
	bmp, _ := a.bookmarkPageThumb(z.it)
	return bmp
}

func (a *app) bookmarkZoomImage(z *bookmarkZoom) *ui.Bitmap {
	if bmp, _ := a.bookmarkZoomSpread(z); bmp != nil {
		return bmp
	}
	return a.bookmarkZoomPage(z)
}

// closeBookmarkZoom sends the picture back, and drops a reader or spread fetch still on its way.
func (a *app) closeBookmarkZoom(z *bookmarkZoom) {
	if z == nil {
		return
	}
	z.open, z.back = false, ui.Rect{}
	if z.fullCancel != nil {
		z.fullCancel()
		z.fullCancel = nil
	}
	z.fullSeq++
	z.joining = false
	if g := a.bookmarkGallery; g != nil {
		if sp := g.spreads[z.it.Key]; sp != nil && sp.asking {
			if !sp.checked {
				g.deleteSpread(z.it.Key)
			} else {
				if sp.cancel != nil {
					sp.cancel()
					sp.cancel = nil
				}
				sp.asking = false
				sp.seq++
			}
		}
	}
	if z.opening && a.screen == screenMain && a.readerReqCancel != nil {
		a.cancelReaderRequest()
		a.readerRequest++
	}
	z.opening = false
}

// bookmarkZoomDoor lets the reader grow out of the enlarged picture it was opened from.
func (a *app) bookmarkZoomDoor(m *readerMotion) {
	if a.history == nil {
		return
	}
	z := a.history.marks.zoom
	if z == nil || !z.open || z.at.W <= 0 || a.entry != bookmarkEntry(z.it.Key) {
		return
	}
	m.over, m.door, m.doorR = true, z.at, coverR
	m.pic, m.dim = a.bookmarkZoomImage(z), coverZoomDim*z.shown
}

func (a *app) bookmarkZoomView(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	winSize := c.Size()
	h.marks.zoomView.onCleanup(func() {
		if h.marks.zoom != nil {
			a.closeBookmarkZoom(h.marks.zoom)
		}
		h.marks.zoom, h.marks.away = nil, ""
		a.releaseBookmarkSpreadsIfClosed()
	})
	ui.DynamicOn(live(func() *bookmarkZoom { return h.marks.zoom }), func(z *bookmarkZoom) {
		if z == nil {
			return
		}
		a.showBookmarkThumb(z.it.Key)
		mg, entry := a.bookmarkManga(z.it), bookmarkEntry(z.it.Key)
		image := live(func() *ui.Bitmap { return a.bookmarkZoomImage(z) })
		big := ui.NewSignal(ui.Rect{})
		// A spread found while the page shows alone unfolds from it.
		joined := live(func() bool { bmp, _ := a.bookmarkZoomSpread(z); return bmp != nil })
		unfold := ui.NewAnimated(boolF(ui.Untrack(joined)), coverZoomAnim)
		ui.Watch(joined, func(on, _ bool) {
			if kitPrefs().ReduceMotion {
				unfold.Jump(boolF(on))
				return
			}
			unfold.Set(boolF(on))
		})
		open := bridgeBool(&z.open)
		a.zoomPicture(zoomFlight{
			open:    open.Get,
			fresh:   z.shown <= 0, // Not when the view was rebuilt around it.
			covered: func() bool { return ui.Untrack(h.list.state().Y) > 0 },
			away: func(v bool) {
				h.marks.away = ""
				if v {
					h.marks.away = bookmarkItemKey(z.it.Key)
				}
			},
			view: &h.marks.zoomPic,
			closed: func() {
				if h.marks.zoom == z {
					h.marks.zoom = nil
				}
				a.releaseBookmarkSpreadsIfClosed()
				touch()
			},
			from: func() (ui.Rect, float32, coverShadow) {
				if z.back.W > 0 {
					return z.back, 0, coverShadow{}
				}
				return a.doors[entry].el.Bounds(), coverR, coverShadow{}
			},
			dimmed: func() bool { return z.back.W > 0 },
			posed: func(r ui.Rect, p float32) {
				if z.at, z.shown = r, p; p >= 1 {
					z.back = ui.Rect{}
				}
			},
			body: func() {
				ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(darkTheme.Surface)).Children(func() {
					type face struct{ has, spread, left bool }
					ui.DynamicOn(live(func() face {
						bmp, left := a.bookmarkZoomSpread(z)
						return face{image() != nil, bmp != nil, left}
					}), func(f face) {
						if !f.has {
							bookmarkBlank(false, m, darkTheme.TextMuted)
							return
						}
						img := ui.Image(live(func() ui.ImageSource { return a.bookmarkZoomImage(z) })).Fit(ui.Cover)
						if f.spread { // While it unfolds, the half that was there stays in view.
							img.ObjectPosition(boolF(!f.left), 0.5)
						}
						a.nsfwImage(img.Element, mg, true).Style(style.Width(style.Fill), style.Height(style.Fill))
					})
				})
			},
		}, big)
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				a.closeBookmarkZoom(z)
			}
		})
		size := func() (float32, float32) {
			win := winSize.Get()
			h := zoomHeight(win.Height)
			w := float32(560)
			if win.Width > 0 {
				w = max(200, win.Width-2*(barBtn+16+24)) // The close button stands beside the picture.
			}
			epoch.Get()
			ratio := float32(bookmarkRatio)
			if bmp := a.bookmarkZoomPage(z); bmp != nil {
				ratio = max(bitmapRatio(bmp), bookmarkMinRatio)
			}
			if bmp, _ := a.bookmarkZoomSpread(z); bmp != nil {
				ratio = lerp(ratio, bitmapRatio(bmp), unfold.Get())
			}
			if h*ratio > w {
				h = w / ratio
			}
			return h * ratio, h
		}
		place := bookmarkPlace(m, z.it)
		if bookmarkLost(z.it) {
			place = joinDot(place, m.GallerySourceUnavailable())
		}
		zoomDialog(open, m.GalleryZoomed(), big, size, func() string { return joinDot(z.it.Title, place) }, func(face func(ui.Element)) {
			opening := live(func() bool { return z.opening && a.readerReqCancel != nil })
			ui.Row().Style(style.Gap(20), style.Align(style.Center), style.MaxWidth(func() style.Length {
				return style.Px(max(winSize.Get().Width-64, 200))
			})).Children(func() {
				ui.Column().Style(style.Gap(2), style.MinWidth(0), style.Shrink(1)).Children(func() {
					ui.Text(z.it.Title).Style(style.FontSize(fontTitle), style.FontWeight(600), style.SingleLine(true), style.TextColor(style.Hex("#ffffff")))
					ui.Text(place).Style(style.FontSize(fontSmall), style.SingleLine(true), style.FontFeatures("tnum"), style.TextColor(style.RGBA(255, 255, 255, 0.72)))
				})
				label := func() string {
					if opening() {
						return m.CommonOpening()
					}
					return m.GalleryReadHere()
				}
				zoomButton("bookmark-read", label, iconPlay, face).Disabled(opening).OnClick(act(func() {
					z.opening = true
					var lead *readerLead
					if !bookmarkLost(z.it) { // That leads to the work instead.
						lead = a.leadFrom(z)
					}
					a.readBookmarkWith(z.it, lead)
				}))
			})
		})
	})
}
