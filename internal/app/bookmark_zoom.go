package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// bookmarkZoom is a bookmarked page enlarged over the list, like a cover on the detail page. From there it can go on to
// fill the window as the reader, or back to its place.
type bookmarkZoom struct {
	it      BookmarkGalleryItem
	open    bool
	opening bool // The reader was asked for.
	full    *ui.Bitmap
	at      ui.Rect // Where the picture is drawn.
	shown   float32 // How far it is on its way there.
}

func (a *app) zoomBookmark(h *history, it BookmarkGalleryItem) {
	z := &bookmarkZoom{it: it, open: true}
	h.marks.zoom = z
	a.loadBookmarkZoom(h, z)
}

// loadBookmarkZoom reads the original. While the thumbnail is still being fetched there may be none; it is read again
// once that lands.
func (a *app) loadBookmarkZoom(h *history, z *bookmarkZoom) {
	if z.full != nil {
		return
	}
	st, _ := a.bookmarkMediaStore()
	if st == nil {
		return
	}
	a.later(func() func() {
		data, _, err := st.OpenImage(z.it.Key)
		if err != nil {
			return nil
		}
		bmp, err := decodePage(data)
		if err != nil {
			return nil
		}
		return func() {
			if a.history == h && h.marks.zoom == z && z.full == nil {
				z.full = bmp
			}
		}
	})
}

func (a *app) bookmarkZoomImage(z *bookmarkZoom) *ui.Bitmap {
	if z.full != nil {
		return z.full
	}
	bmp, _ := a.bookmarkItemThumb(z.it)
	return bmp
}

// closeBookmarkZoom sends the picture back, and drops a reader still on its way.
func (a *app) closeBookmarkZoom(z *bookmarkZoom) {
	z.open = false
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
	ui.OnCleanup(func() { h.marks.zoom, h.marks.away = nil, "" })
	ui.DynamicOn(live(func() *bookmarkZoom { return h.marks.zoom }), func(z *bookmarkZoom) {
		if z == nil {
			return
		}
		a.showBookmarkThumb(z.it.Key)
		mg, entry := a.bookmarkManga(z.it), bookmarkEntry(z.it.Key)
		image := live(func() *ui.Bitmap { return a.bookmarkZoomImage(z) })
		big := ui.NewSignal(ui.Rect{})
		open := bridgeBool(&z.open)
		zoomPicture(zoomFlight{
			open:    open.Get,
			fresh:   true,
			covered: func() bool { return ui.Untrack(h.list.state().Y) > 0 },
			away: func(v bool) {
				h.marks.away = ""
				if v {
					h.marks.away = bookmarkItemKey(z.it.Key)
				}
			},
			closed: func() {
				if h.marks.zoom == z {
					h.marks.zoom = nil
				}
				touch()
			},
			from: func() (ui.Rect, float32, coverShadow) {
				return a.doors[entry].el.Bounds(), coverR, coverShadow{}
			},
			posed: func(r ui.Rect, p float32) { z.at, z.shown = r, p },
			body: func() {
				ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(darkTheme.Surface)).Children(func() {
					ui.DynamicOn(func() bool { return image() != nil }, func(has bool) {
						if !has {
							bookmarkBlank(false, m, darkTheme.TextMuted)
							return
						}
						img := ui.Image(live(func() ui.ImageSource { return a.bookmarkZoomImage(z) })).Fit(ui.Cover)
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
			ratio := max(bitmapRatio(image()), bookmarkMinRatio)
			if image() == nil {
				ratio = bookmarkRatio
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
					a.readBookmark(z.it)
				}))
			})
		})
	})
}
