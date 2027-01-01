package app

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/seam"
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

// thumbKey names one rendering of a page or stitched spread, so a reload, pairing, direction, filter or scale change makes a new thumbnail.
type thumbKey struct {
	page    pageKey
	mate    pageKey
	reload  int
	reload2 int
	rtl     bool
	look    pageLook
	scale   float32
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
	previewEpoch *ui.Signal[int]
}

func (v *pagePreview) epochSignal() *ui.Signal[int] {
	if v.previewEpoch == nil {
		v.previewEpoch = ui.NewSignal(0)
	}
	return v.previewEpoch
}

func (v *pagePreview) touch() {
	v.epochSignal().Update(func(n int) int { return n + 1 })
}

func (r *reader) touchPreview() {
	r.preview.touch()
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
	if v.previewEpoch != nil {
		v.previewEpoch.Update(func(n int) int { return n + 1 })
	}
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

// previewSpan returns the inclusive page index range for previewing page k.
// Confirmed stitched halves expand to their full spread pair.
func (r *reader) previewSpan(k int) (int, int) {
	if k < 0 || k >= len(r.pages) {
		return -1, -1
	}
	if r.stitchedAt(k) {
		return k, k + 1
	}
	if k > 0 && r.stitchedAt(k-1) {
		return k - 1, k
	}
	return k, k
}

// previewScale is the display scale, bounded like the bookmark thumbnails.
func (a *app) previewScale() float32 {
	return float32(min(max(cmp.Or(a.scale, 1.5), 1), 2.5))
}

func (r *reader) thumbKeyOf(k int, scale float32) thumbKey {
	i1, i2 := r.previewSpan(k)
	look := r.look
	look.crop = false // Show the whole page.
	if i2 > i1 {
		return thumbKey{
			page:    r.key(r.pages[i1]),
			mate:    r.key(r.pages[i2]),
			reload:  r.pages[i1].reload,
			reload2: r.pages[i2].reload,
			rtl:     r.stitchRTL(),
			look:    look,
			scale:   scale,
		}
	}
	return thumbKey{page: r.key(r.pages[i1]), reload: r.pages[i1].reload, look: look, scale: scale}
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
	i1, i2 := r.previewSpan(k)
	want := r.thumbKeyOf(k, a.previewScale())
	if r.preview.thumbs[want] != nil {
		return
	}
	r.preview.busy = true
	had := r.pages[i1].data != nil && r.pages[i2].data != nil
	ctx := a.readerCtx(r)
	var work func() *ui.Bitmap
	if i2 > i1 {
		read1 := a.localPageBytes(r.stepOf(r.pages[i1]), r.pages[i1])
		read2 := a.localPageBytes(r.stepOf(r.pages[i2]), r.pages[i2])
		rtl := r.stitchRTL()
		work = func() *ui.Bitmap { return stitchedThumb(ctx, read1, read2, rtl, want.look, want.scale) }
	} else {
		read := a.localPageBytes(r.stepOf(r.pages[i1]), r.pages[i1])
		work = func() *ui.Bitmap { return pageThumb(ctx, read, want.look, want.scale) }
	}
	a.later(func() func() {
		bmp := work()
		return func() {
			r.preview.busy = false
			if a.reader != r {
				return
			}
			if bmp != nil && r.pageListStart(want.reload) >= 0 && (want.mate == (pageKey{}) || r.pageListStart(want.reload2) >= 0) {
				r.preview.keep(want, bmp)
			}
			// Compare with what is wanted now: the page, pairing, filters or display scale may have changed while decoding.
			// Without a thumbnail, try again only then or once the required pages have arrived.
			if k := r.previewPage(); k >= 0 {
				j1, j2 := r.previewSpan(k)
				if r.thumbKeyOf(k, a.previewScale()) != want || (bmp == nil && !had && r.pages[j1].data != nil && r.pages[j2].data != nil) {
					a.loadPreview()
				}
			}
			r.touchPreview()
		}
	})
}

// stitchedThumb joins two local pages into a preview thumbnail without fetching from the network.
func stitchedThumb(ctx context.Context, read1, read2 func() []byte, rtl bool, look pageLook, scale float32) *ui.Bitmap {
	if ctx.Err() != nil {
		return nil
	}
	d1, d2 := read1(), read2()
	if len(d1) == 0 || len(d2) == 0 || ctx.Err() != nil {
		return nil
	}
	img1, _, err1 := decodeOrientedImage(d1)
	if err1 != nil || ctx.Err() != nil {
		return nil
	}
	img2, _, err2 := decodeOrientedImage(d2)
	if err2 != nil || ctx.Err() != nil {
		return nil
	}
	joined := seam.Join(img1, img2, rtl)
	b := joined.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}
	w := previewH * float32(b.Dx()) / float32(max(1, b.Dy()))
	thumb := scaledThumb(joined, int(min(previewMaxW, max(previewMinW, w))*scale+0.5))
	out, _ := lookImage(thumb, look, 1)
	return ui.NewBitmap(out)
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
		r.touchPreview()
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
		r.touchPreview()
		return
	}
	if r.preview.on {
		r.preview.on = false
		r.preview.source = previewNone
		r.touchPreview()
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
		r.touchPreview()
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
		r.touchPreview()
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
	r.touchPreview()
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
	pe := r.preview.epochSignal()
	livePreview := func() {
		epoch.Get()
		pe.Get()
	}
	type shown struct {
		key    thumbKey
		loaded bool // Try again when the page's bytes arrive under a resting pointer.
	}
	wanted := func() shown {
		livePreview()
		k := r.previewPage()
		if k < 0 {
			return shown{}
		}
		i1, i2 := r.previewSpan(k)
		return shown{r.thumbKeyOf(k, a.previewScale()), r.pages[i1].data != nil && r.pages[i2].data != nil}
	}
	ui.Watch(wanted, func(_, _ shown) { a.loadPreview() })
	// Keep the last page while fading out.
	last := -1
	page := func() int {
		livePreview()
		if k := r.previewPage(); k >= 0 {
			last = k
		}
		if last >= len(r.pages) {
			return -1
		}
		return last
	}
	span := func() (int, int) {
		return r.previewSpan(page())
	}
	stitched := func() bool {
		i1, i2 := span()
		return i1 >= 0 && i2 > i1
	}
	caption := func() string {
		i1, i2 := span()
		if i1 < 0 {
			return ""
		}
		if i2 > i1 {
			return joinDot(m.ReaderPageRange(r.pages[i1].num+1, r.pages[i2].num+1), m.ReaderStitchJoined())
		}
		return m.ReaderPage(r.pages[i1].num + 1)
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
	var (
		lastCapText   string
		lastCapStitch bool
		lastCapW      float32
		hasLastCap    bool
	)
	ui.Show(func() bool { livePreview(); return r.previewPage() >= 0 }, func() {
		contentMemo := ui.NewMemo(content)
		stitchedMemo := ui.NewMemo(stitched)
		captionMemo := ui.NewMemo(caption)
		widthMemo := ui.NewMemo(func() float32 {
			capText := captionMemo.Get()
			isStitched := stitchedMemo.Get()
			capW := float32(0)
			if capText != "" {
				if hasLastCap && capText == lastCapText && isStitched == lastCapStitch {
					capW = lastCapW
				} else {
					capW = shapeText(capText, style.Of(style.FontSize(fontSmall), style.FontWeight(600)), 0).Width
					if isStitched {
						capW += 13 + 4
					}
					capW = min(previewMaxW+2*previewPad, capW+2*previewPad+12)
					lastCapText, lastCapStitch, lastCapW, hasLastCap = capText, isStitched, capW, true
				}
			}
			return max(previewMinW, max(contentMemo.Get().w+2*previewPad, capW))
		})
		// Layout positions keep glyphs sharp on fractional segment centers.
		// A paint translation resamples the entire preview, including text.
		// A resize can move the bar without a pointer or keyboard event.
		type anchors struct{ bar, dock ui.Rect }
		bounds := func() anchors { return anchors{progress().LayoutBounds(), dock.LayoutBounds()} }
		layout := ui.NewSignal(bounds())
		ui.AfterFrame(func() { layout.Set(bounds()) })
		posX := ui.NewMemo(func() float32 {
			k, w := page(), widthMemo.Get()
			if k < 0 {
				return 0
			}
			i1, i2 := r.previewSpan(k)
			box := layout.Get()
			b, d := box.bar, box.dock
			mid := (progressX(r.pages[i1].num, b.W, r.pages[i1].total, rtl()) + progressX(r.pages[i2].num, b.W, r.pages[i2].total, rtl())) / 2
			at := b.X + mid - w/2
			// Stay within the dock's ends.
			return max(d.X, min(at, d.X+d.W-w))
		})
		type thumbSize struct{ w, h float32 }
		hasBox := ui.NewMemo(func() bool { return contentMemo.Get().h > 0 })
		hasBmp := ui.NewMemo(func() bool { return contentMemo.Get().b != nil })
		sizeMemo := ui.NewMemo(func() thumbSize {
			f := contentMemo.Get()
			return thumbSize{f.w, f.h}
		})
		navGlass(ui.Column()).Style(
			style.Position(style.Absolute), style.Bottom(dockFloor+8), style.Padding(previewPad-1), style.Gap(4),
			style.Radius(16), style.Align(style.Center),
			style.Width(widthMemo), style.Left(posX),
			style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
			ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
		).IgnoreInput(true).AccessHidden(true).Children(func() {
			ui.Show(hasBox.Get, func() {
				ui.Image(func() ui.ImageSource {
					if b := contentMemo.Get().b; b != nil {
						return b
					}
					return nil
				}).Fit(ui.Cover).Style(
					style.Radius(16-previewPad),
					style.Dynamic(func() style.Attr {
						s := sizeMemo.Get()
						return style.Of(style.Width(s.w), style.Height(s.h))
					}),
					style.Background(func() style.Color {
						if hasBmp.Get() {
							return style.Transparent
						}
						return fillColor(c.Theme())
					}),
				)
			})
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(stitchedMemo.Get, func() {
					animIcon(iconBookOpen, 13, iconAnimOpts{Active: playOnce()})
				})
				ui.Text(captionMemo.Get).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
			})
		})
	})
}
