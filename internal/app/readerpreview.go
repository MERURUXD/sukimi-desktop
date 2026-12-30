package app

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	previewH    = 200
	previewMinW = 96  // Tall strip pages are cropped to this width instead of becoming a sliver.
	previewMaxW = 280 // Spreads.
	previewPad  = 6
	previewKeep = 48 // Thumbnails kept per reader, about 20 MB at double scale.
)

// thumbKey names one rendering of a page, so a reload, filter or scale change makes a new thumbnail.
type thumbKey struct {
	page   pageKey
	reload int
	look   pageLook
	scale  float32
}

type previewKind uint8

const (
	previewNone previewKind = iota
	previewHover
	previewFocus
)

// pagePreview is the page previewed from the dock's progress by pointer hover or keyboard focus, with thumbnails of recently previewed pages.
// Thumbnails come only from bytes already on this device; pointing at or focusing the progress must never ask a source for pages.
type pagePreview struct {
	on           bool
	page         pageKey
	source       previewKind
	hoverOn      bool
	hoverPage    pageKey
	focusOn      bool
	focusPage    pageKey
	suppressed   bool
	suppressPage pageKey
	thumbs       map[thumbKey]*ui.Bitmap
	recent       []thumbKey // Oldest first.
	busy         bool
}

func (v *pagePreview) reset() {
	v.on = false
	v.page = pageKey{}
	v.source = previewNone
	v.hoverOn = false
	v.hoverPage = pageKey{}
	v.focusOn = false
	v.focusPage = pageKey{}
	v.suppressed = false
	v.suppressPage = pageKey{}
}

func (v *pagePreview) keep(k thumbKey, b *ui.Bitmap) {
	if v.thumbs == nil {
		v.thumbs = map[thumbKey]*ui.Bitmap{}
	}
	v.thumbs[k] = b
	v.recent = append(v.recent, k)
	if len(v.recent) > previewKeep {
		delete(v.thumbs, v.recent[0])
		v.recent = v.recent[1:]
	}
}

// dropChapter removes cached preview thumbnails for chapter chID after a chapter reload.
func (v *pagePreview) dropChapter(chID int) {
	for k := range v.thumbs {
		if k.page[0] == chID {
			delete(v.thumbs, k)
		}
	}
	v.recent = slices.DeleteFunc(v.recent, func(k thumbKey) bool {
		return k.page[0] == chID
	})
}

// previewPage returns the index of the page to preview, or -1 when there is none. Turning into another chapter ends the preview,
// since the progress then stands for different pages.
func (r *reader) previewPage() int {
	if !r.preview.on || r.pop != popNone || r.end != nil {
		return -1
	}
	k := r.find(r.preview.page)
	if k < 0 || r.index >= len(r.pages) || r.pages[k].step != r.pages[r.index].step {
		return -1
	}
	return k
}

// previewScale is the display scale, bounded like the bookmark thumbnails.
func (a *app) previewScale() float32 {
	return float32(min(max(cmp.Or(a.scale, 1.5), 1), 2.5))
}

func (r *reader) thumbKeyOf(k int, scale float32) thumbKey {
	look := r.look
	look.crop = false // Show the whole page.
	return thumbKey{r.key(r.pages[k]), r.pages[k].reload, look, scale}
}

// localPageBytes reads a page from memory, the offline copy or the disk cache, off-thread, and never from the server.
func (a *app) localPageBytes(s step, p page) func() []byte {
	if p.data != nil {
		return func() []byte { return p.data }
	}
	if p.local {
		fetch, ctx := a.pageFetcher(), a.readerCtx(a.reader)
		return func() []byte {
			data, _ := fetch(ctx, p, s.id)
			return data
		}
	}
	c, disk := &a.pageCache, a.pageDisk()
	key, version := pageCacheKey(s.d.m.id, s.id, p.num), pageCacheVersion(p.total, s.chapter().name)
	return func() []byte {
		data, _ := c.get(disk, key, version)
		return data
	}
}

// loadPreview renders the thumbnail of the previewed page. One runs at a time and the next takes whatever page is wanted by then,
// so sweeping across the progress does not decode every page on the way.
func (a *app) loadPreview() {
	r := a.reader
	k := r.previewPage()
	if k < 0 || r.preview.busy {
		return
	}
	want := r.thumbKeyOf(k, a.previewScale())
	if r.preview.thumbs[want] != nil {
		return
	}
	r.preview.busy = true
	had := r.pages[k].data != nil
	read, ctx := a.localPageBytes(r.stepOf(r.pages[k]), r.pages[k]), a.readerCtx(r)
	a.later(func() func() {
		bmp := pageThumb(ctx, read, want.look, want.scale)
		return func() {
			r.preview.busy = false
			if a.reader != r {
				return
			}
			if bmp != nil && r.pageListStart(want.reload) >= 0 {
				r.preview.keep(want, bmp)
			}
			// Compare with what is wanted now: the page, filters or display scale may have changed while decoding.
			// Without a thumbnail, try again only then or once the page has arrived.
			if k := r.previewPage(); k >= 0 && (r.thumbKeyOf(k, a.previewScale()) != want || bmp == nil && !had && r.pages[k].data != nil) {
				a.loadPreview()
			}
			touch()
		}
	})
}

// pageThumb returns nil when the page is not on this device or cannot be decoded; the page itself reports such errors when shown.
func pageThumb(ctx context.Context, read func() []byte, look pageLook, scale float32) *ui.Bitmap {
	if ctx.Err() != nil {
		return nil
	}
	data := read()
	if len(data) == 0 {
		return nil
	}
	img, err := decodeImage(data)
	if err != nil {
		// Formats only MyGo decodes, such as AVIF, go without filters, as on the page.
		bmp, err := decodePageScaled(data, int(previewMaxW*scale))
		if err != nil {
			return nil
		}
		return bmp
	}
	o, b := exifOrientation(data), img.Bounds()
	w := previewH * float32(b.Dx()) / float32(max(1, b.Dy()))
	if o >= 5 {
		w = previewH // Rotated later; either side can be the width.
	}
	thumb := scaledThumb(img, int(min(previewMaxW, max(previewMinW, w))*scale+0.5))
	out, _ := lookImage(thumb, look, o)
	return ui.NewBitmap(out)
}

// previewSize fits the thumbnail's box to its shape.
func previewSize(b *ui.Bitmap) (w, h float32) {
	pw, ph := b.Size()
	ratio := float32(pw) / float32(max(1, ph))
	w = previewH * ratio
	if w > previewMaxW {
		return previewMaxW, previewMaxW / ratio
	}
	return max(previewMinW, w), previewH
}

func (a *app) showHoverPreview(key pageKey) {
	r := a.reader
	if r == nil {
		return
	}
	if r.preview.suppressed {
		if r.preview.suppressPage == key {
			return
		}
		r.preview.suppressed = false
		r.preview.suppressPage = pageKey{}
	}
	r.preview.hoverOn, r.preview.hoverPage = true, key
	if !r.preview.on || r.preview.page != key || r.preview.source != previewHover {
		r.preview.on, r.preview.page, r.preview.source = true, key, previewHover
		a.loadPreview() // Before drawing, so the preview knows a thumbnail may be coming.
		touch()
	}
}

func (a *app) leaveHoverPreview() {
	r := a.reader
	if r == nil {
		return
	}
	r.preview.hoverOn = false
	r.preview.hoverPage = pageKey{}
	r.preview.suppressed = false
	r.preview.suppressPage = pageKey{}
	if r.preview.source != previewHover {
		return
	}
	if r.preview.focusOn {
		r.preview.on, r.preview.page, r.preview.source = true, r.preview.focusPage, previewFocus
		a.loadPreview()
		touch()
		return
	}
	if r.preview.on {
		r.preview.on = false
		r.preview.source = previewNone
		touch()
	}
}

func (a *app) showFocusPreview(key pageKey) {
	r := a.reader
	if r == nil {
		return
	}
	r.preview.focusOn, r.preview.focusPage = true, key
	if !r.preview.on || r.preview.page != key || r.preview.source != previewFocus {
		r.preview.on, r.preview.page, r.preview.source = true, key, previewFocus
		a.loadPreview()
		touch()
	}
}

func (a *app) clearFocusPreview(key pageKey) {
	r := a.reader
	if r == nil {
		return
	}
	if r.preview.focusOn && r.preview.focusPage == key {
		r.preview.focusOn = false
		r.preview.focusPage = pageKey{}
	}
	if r.preview.on && r.preview.source == previewFocus && r.preview.page == key {
		r.preview.on = false
		r.preview.source = previewNone
		touch()
	}
}

// dismissReaderPreview hides an open progress preview and suppresses immediate pointer reopen on the same page.
func (a *app) dismissReaderPreview(r *reader) bool {
	if r == nil || r.previewPage() < 0 {
		return false
	}
	if r.preview.source == previewHover {
		r.preview.suppressed = true
		r.preview.suppressPage = r.preview.page
	}
	r.preview.on = false
	r.preview.source = previewNone
	r.preview.focusOn = false
	r.preview.focusPage = pageKey{}
	touch()
	return true
}

// trackPreview previews the page under the pointer on row, which holds the progress. Pointer moves go to the row rather than to
// each segment, so the gaps between segments do not make the preview flicker.
func (a *app) trackPreview(row ui.Element, rtl bool) {
	r := a.reader
	row.OnPointerMove(func(x, _ float32) {
		b := row.LayoutBounds()
		if b.W <= 0 || r.index >= len(r.pages) {
			return
		}
		cur := r.pages[r.index]
		n := progressPageAt(x, b.W, cur.total, rtl)
		a.showHoverPreview(pageKey{r.path[cur.step].id, n})
	})
	row.OnHover(func(in bool) {
		if !in {
			a.leaveHoverPreview()
		}
	})
	ui.OnCleanup(func() { r.preview.reset() })
}

// sliderInset is the slider's padding, which holds half the knob at each end.
const sliderInset = 10

// progressPageAt is the page a click at x selects, matching the segments or, in long chapters, the slider.
func progressPageAt(x, w float32, total int, rtl bool) int {
	if rtl {
		x = w - x
	}
	n := int(x / w * float32(total))
	if total > segMax {
		f := max(0, min((x-sliderInset)/max(w-2*sliderInset, 1), 1))
		n = int(f*float32(total-1) + 0.5)
	}
	return min(total-1, max(0, n))
}

// progressX is the middle of page n on a progress w wide.
func progressX(n int, w float32, total int, rtl bool) float32 {
	x := (float32(n) + 0.5) / float32(max(1, total)) * w
	if total > segMax {
		x = sliderInset + float32(n)/float32(total-1)*(w-2*sliderInset)
	}
	if rtl {
		x = w - x
	}
	return x
}

// previewView floats the previewed page above its place on the progress, or only its number when the page is not on this device.
func (a *app) previewView(dock ui.Element, progress func() ui.Element, rtl func() bool) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	type shown struct {
		key    thumbKey
		loaded bool // Try again when the page's bytes arrive under a resting pointer.
	}
	wanted := live(func() shown {
		k := r.previewPage()
		if k < 0 {
			return shown{}
		}
		return shown{r.thumbKeyOf(k, a.previewScale()), r.pages[k].data != nil}
	})
	ui.Watch(wanted, func(_, _ shown) { a.loadPreview() })
	// Keep the last page while fading out.
	last := -1
	page := func() int {
		epoch.Get()
		if k := r.previewPage(); k >= 0 {
			last = k
		}
		if last >= len(r.pages) {
			return -1
		}
		return last
	}
	thumb := func() *ui.Bitmap {
		if k := page(); k >= 0 {
			return r.preview.thumbs[r.thumbKeyOf(k, a.previewScale())]
		}
		return nil
	}
	// While the next page decodes, keep the last thumbnail's frame rather than collapsing to the number and growing back.
	type frame struct {
		b    *ui.Bitmap
		w, h float32
	}
	var held frame
	content := func() frame {
		if b := thumb(); b != nil {
			w, h := previewSize(b)
			held = frame{w: w, h: h}
			return frame{b, w, h}
		}
		if !r.preview.busy && r.previewPage() >= 0 {
			held = frame{}
		}
		return held
	}
	width := func() float32 { return max(previewMinW, content().w+2*previewPad) }
	ui.Show(live(func() bool { return r.previewPage() >= 0 }), func() {
		navGlass(ui.Column()).Style(
			style.Position(style.Absolute), style.Bottom(dockFloor+8), style.Padding(previewPad-1), style.Gap(4),
			style.Radius(16), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				k, w := page(), width()
				if k < 0 {
					return style.Of(style.Width(w))
				}
				b, d := progress().LayoutBounds(), dock.LayoutBounds()
				at := b.X + progressX(r.pages[k].num, b.W, r.pages[k].total, rtl()) - w/2
				// Stay within the dock's ends.
				return style.Of(style.Width(w), style.Left(max(d.X, min(at, d.X+d.W-w))))
			}),
			style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
			ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
		).IgnoreInput(true).AccessHidden(true).Children(func() {
			ui.DynamicOn(content, func(f frame) {
				switch size := style.Of(style.Width(f.w), style.Height(f.h), style.Radius(16-previewPad)); {
				case f.b != nil:
					ui.Image(f.b).Fit(ui.Cover).Style(size)
				case f.h > 0:
					ui.Box().Style(size, style.Background(func() style.Color { return fillColor(c.Theme()) }))
				}
			})
			ui.Text(func() string {
				if k := page(); k >= 0 {
					return m.ReaderPage(r.pages[k].num + 1)
				}
				return ""
			}).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
}
