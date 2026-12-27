package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"log"
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// seamKey identifies the inner border between page num and page num+1 in chapter ch for a reading direction.
type seamKey struct {
	ch  int
	num int
	rtl bool
}

// stitchKey identifies a confirmed split spread formed by two consecutive pages in chapter ch.
type stitchKey struct {
	ch   int
	num1 int
	num2 int
	rtl  bool
}

// stitchedEntry holds the Route A merged base bitmap and unified AI upscale state for one confirmed split spread.
// Cropping, filters, AI super-resolution, and GPU enhancement all run on the single joined canvas so no seam appears.
type stitchedEntry struct {
	reload1, reload2 int
	look             pageLook
	loading          bool
	image            *ui.Bitmap
	w, h             int
	aspect           float32
	origW, origH     int
	origSeamFrac     float32 // Visual seam X / origW on the uncropped joined image.
	seamFrac         float32 // Visual seam X / w on the displayed (possibly cropped) image.

	upscaled        *ui.Bitmap
	upscaleKey      string
	upscaleDecision upscale.Decision
	upscalePending  bool
	upscaleDone     bool
	upscaleErr      catalogError
	upscaleRev      uint64
	upscaleTargetH  int
	upscaleLook     pageLook
}

func (e *stitchedEntry) clearUpscale() {
	e.upscaled = nil
	e.upscaleKey = ""
	e.upscaleDecision = upscale.Decision{}
	e.upscalePending = false
	e.upscaleDone = false
	e.upscaleErr = nil
	e.upscaleRev = 0
	e.upscaleTargetH = 0
	e.upscaleLook = pageLook{}
}

func (r *reader) stitching() bool {
	return r != nil && r.double() && r.cfg != nil && r.cfg.ReaderStitch
}

func (r *reader) stitchRTL() bool { return r.mode == "rtl" }

// stitchFn returns the active pairing callback for spreads.go, or nil when stitching is off.
func (r *reader) stitchFn() func(int) bool {
	if !r.stitching() {
		return nil
	}
	return r.stitchedAt
}

func (r *reader) seamResult(i int) (seam.Result, bool) {
	if i < 0 || i+1 >= len(r.pages) || r.pages[i].step != r.pages[i+1].step {
		return seam.Result{}, false
	}
	p1, p2 := r.pages[i], r.pages[i+1]
	if p2.num != p1.num+1 {
		return seam.Result{}, false
	}
	res, ok := r.seams[seamKey{ch: r.stepOf(p1).id, num: p1.num, rtl: r.stitchRTL()}]
	return res, ok
}

// stitchedAt reports whether pages i and i+1 are confirmed halves of a split spread.
// When adjacent candidates overlap, only the stronger seam wins so no page is claimed twice.
func (r *reader) stitchedAt(i int) bool {
	if !r.stitching() {
		return false
	}
	cur, ok := r.seamResult(i)
	if !ok || !cur.Match {
		return false
	}
	if prev, ok := r.seamResult(i - 1); ok && prev.Match && prev.Score > cur.Score {
		return false
	}
	if next, ok := r.seamResult(i + 1); ok && next.Match && next.Score >= cur.Score {
		return false
	}
	return true
}

func (r *reader) stitchedKeyFor(sp []int) (stitchKey, bool) {
	if !r.stitching() || len(sp) != 2 || sp[1] != sp[0]+1 || !r.stitchedAt(sp[0]) {
		return stitchKey{}, false
	}
	p1, p2 := r.pages[sp[0]], r.pages[sp[1]]
	return stitchKey{ch: r.stepOf(p1).id, num1: p1.num, num2: p2.num, rtl: r.stitchRTL()}, true
}

// stitchedEntryFor returns the stitchedEntry for sp if sp is a confirmed stitched spread and an entry exists.
func (r *reader) stitchedEntryFor(sp []int) *stitchedEntry {
	sk, ok := r.stitchedKeyFor(sp)
	if !ok || r.stitched == nil {
		return nil
	}
	e := r.stitched[sk]
	if e == nil || e.reload1 != r.pages[sp[0]].reload || e.reload2 != r.pages[sp[1]].reload {
		return nil
	}
	return e
}

// readyStitched returns the stitchedEntry for sp only when its merged base bitmap is ready to draw.
func (r *reader) readyStitched(sp []int) *stitchedEntry {
	e := r.stitchedEntryFor(sp)
	if e == nil || e.image == nil {
		return nil
	}
	return e
}

// updateSeamsAround evaluates the seam on both sides of page k using cached edge summaries,
// returning true if any new seam result was added.
func (r *reader) updateSeamsAround(k int) bool {
	if !r.stitching() || k < 0 || k >= len(r.pages) {
		return false
	}
	if r.seams == nil {
		r.seams = make(map[seamKey]seam.Result)
	}
	rtl := r.stitchRTL()
	added := false
	for _, i := range []int{k - 1, k} {
		if i < 0 || i+1 >= len(r.pages) || r.pages[i].step != r.pages[i+1].step {
			continue
		}
		p1, p2 := r.pages[i], r.pages[i+1]
		if p1.edges == nil || p2.edges == nil || p2.num != p1.num+1 {
			continue
		}
		sk := seamKey{ch: r.stepOf(p1).id, num: p1.num, rtl: rtl}
		if _, exists := r.seams[sk]; exists {
			continue
		}
		r.seams[sk] = seam.Compare(p1.edges, p2.edges, rtl)
		added = true
	}
	return added
}

// refreshAllSeams evaluates seams for every adjacent pair that already has edge summaries in the current direction,
// returning true if any new seam result was computed.
func (r *reader) refreshAllSeams() bool {
	if !r.stitching() {
		return false
	}
	added := false
	for i := range r.pages {
		if r.updateSeamsAround(i) {
			added = true
		}
	}
	return added
}

// dropChapterSeams removes cached seam results and stitched bitmaps for chapter chID after a chapter reload.
func (r *reader) dropChapterSeams(chID int) {
	for k := range r.seams {
		if k.ch == chID {
			delete(r.seams, k)
		}
	}
	for k := range r.stitched {
		if k.ch == chID {
			delete(r.stitched, k)
		}
	}
	for k := range r.stitchToasted {
		if k[0] == chID {
			delete(r.stitchToasted, k)
		}
	}
}

// trimStitched drops stitched entries that are outside the window, no longer active for the current
// mode/direction/pairing, or whose bitmaps fall outside the decode and upscale windows.
func (r *reader) trimStitched(dlo, dhi, ulo, uhi int) {
	if len(r.stitched) == 0 {
		return
	}
	if !r.stitching() {
		r.stitched = nil
		return
	}
	lo, hi := r.window()
	rtl := r.stitchRTL()
	for sk, e := range r.stitched {
		i1 := r.find(pageKey{sk.ch, sk.num1})
		i2 := r.find(pageKey{sk.ch, sk.num2})
		if i1 < 0 || i2 < 0 || i2 < lo || i1 > hi || sk.rtl != rtl || !r.stitchedAt(i1) {
			delete(r.stitched, sk)
			continue
		}
		if i2 < dlo || i1 > dhi {
			e.image = nil
		}
		if i2 < ulo || i1 > uhi {
			e.clearUpscale()
		}
	}
}

// decodeOrientedImage decodes raw image bytes and applies EXIF orientation so edges and joins match display orientation.
func decodeOrientedImage(data []byte) (image.Image, float32, error) {
	img, err := decodeImage(data)
	if err != nil {
		return nil, 0, err
	}
	b := img.Bounds()
	orig := float32(b.Dx()) / float32(b.Dy())
	o := exifOrientation(data)
	if o >= 5 {
		orig = 1 / orig
	}
	if o != 1 {
		img = orientNRGBA(nrgbaOf(img, b), o)
	}
	return img, orig, nil
}

// processPageWithEdges processes a page like processPage and optionally extracts compact pre-crop border summaries.
func processPageWithEdges(data []byte, look pageLook, needEdges bool) (shownPage, *seam.Edges, error) {
	if !needEdges {
		shown, err := processPage(data, look)
		return shown, nil, err
	}
	img, err := decodeImage(data)
	if errors.Is(err, errImageTooLarge) {
		return shownPage{}, nil, err
	}
	if err != nil {
		// Fall back to MyGo decoding for formats Go's standard library cannot decode (such as AVIF).
		bmp, derr := decodePage(data)
		if derr != nil {
			return shownPage{}, nil, derr
		}
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, nil, nil
	}
	o := exifOrientation(data)
	oriented := img
	if o != 1 {
		oriented = orientNRGBA(nrgbaOf(img, img.Bounds()), o)
	}
	edges := seam.Extract(oriented)
	if look.plain() {
		bmp := ui.NewBitmap(oriented)
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, edges, nil
	}
	out, orig := lookImage(img, look, o)
	return shownPage{ui.NewBitmap(out), out.Rect.Dx(), out.Rect.Dy(), orig}, edges, nil
}

// ensureWindowEdges lazily extracts border summaries from already-downloaded page bytes in the preload window
// (for example, when the user enables stitching while reading) and refreshes seams for the current direction.
func (a *app) ensureWindowEdges() {
	r := a.reader
	if !r.stitching() {
		return
	}
	if r.refreshAllSeams() {
		a.reconcileStitchedSpread()
	}
	lo, hi := r.window()
	lo, hi = max(0, lo), min(hi, len(r.pages)-1)
	for i := lo; i <= hi; i++ {
		p := &r.pages[i]
		if p.edges != nil || p.edgesLoading || p.loading || len(p.data) == 0 || p.err != nil {
			continue
		}
		p.edgesLoading = true
		key, reload, data := r.key(*p), p.reload, p.data
		a.later(func() func() {
			img, _, err := decodeOrientedImage(data)
			var edges *seam.Edges
			if err == nil {
				edges = seam.Extract(img)
			}
			return func() {
				if a.reader != r {
					return
				}
				k := r.find(key)
				if k < 0 || r.pages[k].reload != reload {
					return
				}
				r.pages[k].edgesLoading = false
				if edges == nil {
					return
				}
				r.pages[k].edges = edges
				r.updateSeamsAround(k)
				a.reconcileStitchedSpread()
			}
		})
	}
}

// reconcileStitchedSpread updates the pinned spread if newly discovered seams invalidate it,
// notifies the user if the visible spread shifted, then prepares merged bitmaps and unified AI upscaling.
func (a *app) reconcileStitchedSpread() {
	r := a.reader
	if !r.stitching() {
		return
	}
	prevPin := slices.Clone(r.pin)
	sp := r.spread()
	if !slices.Equal(r.pin, sp) {
		r.pin = slices.Clone(sp)
		r.pinEnd = false
		a.maybeToastStitchRepin(prevPin, sp)
		r.trimBitmaps()
		a.loadPages()
		a.trackProgress(false)
	}
	a.prepareStitchedSpreads()
	a.scheduleReaderUpscale()
}

// syncReaderStitch applies toggling ReaderStitch on or off in the open reader.
func (a *app) syncReaderStitch() {
	r := a.reader
	if r == nil {
		return
	}
	r.stitchToast = stitchToast{}
	r.stitchToasted = nil
	if r.stitching() {
		r.refreshAllSeams()
		r.pin = nil
		r.pinEnd = false
		a.ensureWindowEdges()
		a.prepareStitchedSpreads()
		a.readerMoved()
		a.syncReaderUpscale()
		return
	}
	r.stitched = nil
	r.pin = nil
	r.pinEnd = false
	a.readerMoved()
	a.syncReaderUpscale()
}

type stitchToastKind uint8

const (
	stitchToastNone stitchToastKind = iota
	stitchToastAdjusted
	stitchToastMerged
	stitchToastSoloBefore
)

type stitchToast struct {
	kind          stitchToastKind
	first, second int // One-based page numbers of the stitched spread.
	seq           uint64
}

func (a *app) showStitchToast(kind stitchToastKind, first, second int) {
	r := a.reader
	if r == nil || kind == stitchToastNone {
		return
	}
	r.stitchToastSeq++
	r.stitchToast = stitchToast{kind: kind, first: first, second: second, seq: r.stitchToastSeq}
}

// maybeToastStitchRepin shows a top-center capsule when an asynchronously detected stitch shifts the visible spread.
func (a *app) maybeToastStitchRepin(prevPin, newPin []int) {
	r := a.reader
	if !r.stitching() || len(prevPin) == 0 || len(newPin) == 0 || slices.Equal(prevPin, newPin) {
		return
	}
	switch {
	case len(newPin) == 2 && r.stitchedAt(newPin[0]):
		a.showStitchToast(stitchToastMerged, r.pages[newPin[0]].num+1, r.pages[newPin[1]].num+1)
	case len(newPin) == 1:
		i := newPin[0]
		if i+2 < len(r.pages) && r.pages[i].step == r.pages[i+2].step && r.stitchedAt(i+1) {
			if r.stitchToasted == nil {
				r.stitchToasted = make(map[pageKey]bool)
			}
			r.stitchToasted[r.key(r.pages[i])] = true
			a.showStitchToast(stitchToastAdjusted, r.pages[i+1].num+1, r.pages[i+2].num+1)
		}
	}
}

// noteForcedSoloForStitch informs the user once when navigating onto a portrait page shown alone to keep the next stitched spread intact.
func (a *app) noteForcedSoloForStitch() {
	r := a.reader
	if !r.stitching() || len(r.pages) == 0 {
		return
	}
	sp := r.spread()
	if len(sp) != 1 {
		return
	}
	i := sp[0]
	if i+2 >= len(r.pages) || r.pages[i].step != r.pages[i+2].step {
		return
	}
	if pageWide(r.pages[i]) || pageWide(r.pages[i+1]) || (r.cfg.offsetFirst() && r.pages[i].num == 0) {
		return
	}
	if !r.stitchedAt(i + 1) {
		return
	}
	k := r.key(r.pages[i])
	if r.stitchToasted[k] {
		return
	}
	if r.stitchToasted == nil {
		r.stitchToasted = make(map[pageKey]bool)
	}
	r.stitchToasted[k] = true
	a.showStitchToast(stitchToastSoloBefore, r.pages[i+1].num+1, r.pages[i+2].num+1)
}

func stitchToastText(m locales.Messages, t stitchToast) string {
	switch t.kind {
	case stitchToastAdjusted:
		return m.ReaderStitchAdjusted(t.first, t.second)
	case stitchToastMerged:
		return m.ReaderStitchMerged(t.first, t.second)
	case stitchToastSoloBefore:
		return m.ReaderStitchSoloBefore(t.first, t.second)
	default:
		return ""
	}
}

// stitchCapsule renders a transient top-center glass toast matching crossCapsule when stitching alters double-page pairing.
func (a *app) stitchCapsule(showBar func() bool) {
	c := ui.Current()
	r := a.reader
	m := locales.In(c.Locale())

	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.Watch(live(func() uint64 { return r.stitchToast.seq }), func(_, _ uint64) {
		stop()
		if r.stitchToast.kind == stitchToastNone {
			return
		}
		seq := r.stitchToast.seq
		cancel = c.After(crossStay, act(func() {
			cancel = nil
			if r.stitchToast.seq == seq {
				r.stitchToast = stitchToast{}
			}
		}))
	})
	ui.OnCleanup(stop)

	shown := func() bool {
		epoch.Get()
		return r.mode != "strip" && r.end == nil && r.stitchToast.kind != stitchToastNone &&
			!a.motion.entering() && !r.compareOrig &&
			r.cross.kind == crossNone && r.resume.kind == resumeNone
	}

	reduce := kitPrefs().ReduceMotion
	place := ui.Row().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Padding(0, 16), style.Justify(style.Center),
		style.Top(func() float32 {
			if showBar() {
				return edge + barH + 8
			}
			return edge
		}),
	).PassThrough(true)
	if !reduce {
		place.Style(ui.Animate(&ui.Transition{Position: true, Animation: ui.Animation{Duration: 320 * time.Millisecond, Ease: kitEaseOut}}))
	}
	place.Children(func() {
		ui.Show(shown, func() {
			box := ui.Row().Style(
				style.Height(crossH), style.MaxWidth(crossW), style.MinWidth(0), style.Shrink(1),
				style.Padding(crossPad), style.Gap(8), style.Radius(crossH/2), style.Align(style.Center),
			)
			navGlass(box).PassThrough(true)
			animateCapsule(box, crossH/2, false)
			iconStyle, contentStyle := capsuleReveal(box, crossH, crossPad+crossIconMargin)
			box.Children(func() {
				ui.DynamicOn(live(func() stitchToast { return r.stitchToast }), func(t stitchToast) {
					ui.Box().Style(iconStyle, style.Margin(0, 0, 0, crossIconMargin), style.NoShrink(true)).IgnoreInput(true).Children(func() {
						animIcon(iconBookOpen, toastIconSize, iconAnimOpts{Active: playOnce()})
					})
					ui.Text(stitchToastText(m, t)).Style(
						contentStyle, style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true),
						style.MinWidth(0), style.Shrink(1), style.Margin(0, 8, 0, 0),
					).IgnoreInput(true)
				})
			})
		})
	})
}

// prepareStitchedSpreads builds unified cropped/filtered base bitmaps for stitched spreads in the decode window.
func (a *app) prepareStitchedSpreads() {
	r := a.reader
	if !r.stitching() {
		return
	}
	dlo, dhi := r.decodeWindow()
	start := max(0, dlo-1)
	end := min(dhi, len(r.pages)-2)
	first, last := r.shownRange()
	rtl := r.stitchRTL()

	for i := start; i <= end; i++ {
		if i+1 < dlo || i > dhi || !r.stitchedAt(i) {
			continue
		}
		p1, p2 := r.pages[i], r.pages[i+1]
		if len(p1.data) == 0 || len(p2.data) == 0 || p1.err != nil || p2.err != nil {
			continue
		}
		shown := i <= last && i+1 >= first
		wantLook := r.look
		if shown && r.previewing {
			if r.canPreviewTone() {
				wantLook.bright, wantLook.warm = 100, 0
			} else {
				wantLook.bright, wantLook.warm = int(r.bright), int(r.warm)
			}
		}
		sk := stitchKey{ch: r.stepOf(p1).id, num1: p1.num, num2: p2.num, rtl: rtl}
		if r.stitched == nil {
			r.stitched = make(map[stitchKey]*stitchedEntry)
		}
		e := r.stitched[sk]
		if e == nil {
			e = &stitchedEntry{reload1: p1.reload, reload2: p2.reload}
			r.stitched[sk] = e
		}
		if e.loading || (e.image != nil && e.look == wantLook && e.reload1 == p1.reload && e.reload2 == p2.reload) {
			continue
		}
		e.loading = true
		d1, d2 := p1.data, p2.data
		rel1, rel2 := p1.reload, p2.reload
		baseLook := r.look
		a.later(func() func() {
			img1, _, err1 := decodeOrientedImage(d1)
			img2, _, err2 := decodeOrientedImage(d2)
			var out shownPage
			var origW, origH int
			var origSeamFrac, seamFrac float32
			var err error
			if err1 != nil {
				err = err1
			} else if err2 != nil {
				err = err2
			} else {
				joined := seam.Join(img1, img2, rtl)
				origW, origH = joined.Bounds().Dx(), joined.Bounds().Dy()
				leftW := img1.Bounds().Dx()
				if rtl {
					leftW = img2.Bounds().Dx()
				}
				if origW > 0 {
					origSeamFrac = float32(leftW) / float32(origW)
				}
				out, seamFrac = processStitchedImage(joined, wantLook, origSeamFrac)
			}
			return func() {
				if a.reader != r {
					return
				}
				cur := r.stitched[sk]
				if cur != e {
					return
				}
				e.loading = false
				i1 := r.find(pageKey{sk.ch, sk.num1})
				i2 := r.find(pageKey{sk.ch, sk.num2})
				if i1 < 0 || i2 < 0 || r.pages[i1].reload != rel1 || r.pages[i2].reload != rel2 {
					delete(r.stitched, sk)
					return
				}
				if wantLook != r.look && (!r.previewing || baseLook != r.look) {
					a.prepareStitchedSpreads()
					return
				}
				if err != nil {
					log.Printf("Could not stitch spread %d+%d: %v", sk.num1+1, sk.num2+1, err)
					return
				}
				e.reload1, e.reload2 = rel1, rel2
				e.look = wantLook
				e.image = out.bmp
				e.w, e.h = out.w, out.h
				if out.h > 0 {
					e.aspect = float32(out.w) / float32(out.h)
				}
				e.origW, e.origH = origW, origH
				e.origSeamFrac = origSeamFrac
				e.seamFrac = seamFrac
				if wantLook == r.look {
					a.scheduleReaderUpscale()
				}
			}
		})
	}
}

// stitchedTargetPxH computes the physical target render height for a stitched spread.
func stitchedTargetPxH(r *reader, i1, i2 int, scale float32) int {
	if r == nil || r.viewW <= 0 || r.viewH <= 0 || i1 < 0 || i2 >= len(r.pages) {
		return 0
	}
	if scale <= 0 {
		scale = 1
	}
	var dispH float32
	if slices.Contains(r.spread(), i1) {
		_, dispH = r.shownSize()
	} else {
		_, dispH = r.fitSize(r.layoutShape([]int{i1, i2}, false))
	}
	return int(math.Round(float64(dispH * scale)))
}

// processStitchedImage applies look (unified crop + filters) and computes the exact visual seam fraction in the cropped output.
func processStitchedImage(joined image.Image, look pageLook, origSeamFrac float32) (shownPage, float32) {
	if origSeamFrac <= 0 || origSeamFrac >= 1 {
		origSeamFrac = 0.5
	}
	if look.plain() {
		return processImage(joined, look), origSeamFrac
	}
	b := joined.Bounds()
	cropBox := b
	if look.crop {
		if box, ok := contentBox(joined); ok {
			cropBox = box
		}
	}
	seamFrac := origSeamFrac
	if b.Dx() > 0 && cropBox.Dx() > 0 {
		seamX := float32(b.Min.X) + origSeamFrac*float32(b.Dx())
		seamFrac = max(0.05, min(0.95, (seamX-float32(cropBox.Min.X))/float32(cropBox.Dx())))
	}
	out := nrgbaOf(joined, cropBox)
	if look.filtered() {
		applyFilters(out.Pix, look)
	}
	return shownPage{ui.NewBitmap(out), out.Rect.Dx(), out.Rect.Dy(), float32(b.Dx()) / float32(b.Dy())}, seamFrac
}

// scheduleStitchedUpscale queues unified AI upscaling for stitched spreads in [lo, hi]
// and returns the set of page indices covered by those stitched spreads so single-page upscaling skips them.
func (a *app) scheduleStitchedUpscale(lo, hi int, priorities map[string]int, mode upscale.RouteMode, installed map[upscale.EngineID]bool, model upscale.ModelID, look pageLook, cache *upscale.Cache, cacheRoot string, cacheLimit int64) map[int]bool {
	r := a.reader
	if !r.stitching() {
		// Clear stitched upscale state so stale bitmaps are released and dropped jobs can be rescheduled if double-page mode resumes.
		for _, e := range r.stitched {
			if e.upscalePending || e.upscaled != nil || e.upscaleDone || e.upscaleErr != nil {
				e.clearUpscale()
			}
		}
		return nil
	}
	first, last := r.shownRange()
	rtl := r.stitchRTL()
	covered := make(map[int]bool)

	// Retain priorities for still-pending stitched spreads in window, and clear stale ones outside [lo, hi], opposite direction, or no longer stitched.
	for sk, e := range r.stitched {
		i1 := r.find(pageKey{sk.ch, sk.num1})
		i2 := r.find(pageKey{sk.ch, sk.num2})
		if i1 < 0 || i2 < 0 || i2 < lo || i1 > hi || sk.rtl != rtl || !r.stitchedAt(i1) {
			e.clearUpscale()
			continue
		}
		if e.upscalePending && priorities != nil && e.upscaleKey != "" {
			priorities[e.upscaleKey] = min(pageUpscalePriority(first, last, i1), pageUpscalePriority(first, last, i2))
		}
	}

	start := max(0, lo-1)
	end := min(hi, len(r.pages)-2)
	for i := start; i <= end; i++ {
		if i+1 < lo || i > hi || !r.stitchedAt(i) {
			continue
		}
		p1, p2 := &r.pages[i], &r.pages[i+1]
		if len(p1.data) == 0 || len(p2.data) == 0 || p1.err != nil || p2.err != nil {
			continue
		}
		covered[i] = true
		covered[i+1] = true
		// Drop any in-flight or completed single-page upscale state for halves now owned by a stitched spread.
		if p1.upscalePending || p1.upscaled != nil || p1.upscaleDone || p1.upscaleErr != nil {
			p1.clearUpscale()
		}
		if p2.upscalePending || p2.upscaled != nil || p2.upscaleDone || p2.upscaleErr != nil {
			p2.clearUpscale()
		}

		sk := stitchKey{ch: r.stepOf(*p1).id, num1: p1.num, num2: p2.num, rtl: rtl}
		if r.stitched == nil {
			r.stitched = make(map[stitchKey]*stitchedEntry)
		}
		e := r.stitched[sk]
		if e == nil {
			e = &stitchedEntry{reload1: p1.reload, reload2: p2.reload}
			r.stitched[sk] = e
		}
		if e.reload1 != p1.reload || e.reload2 != p2.reload {
			e.clearUpscale()
			e.reload1, e.reload2 = p1.reload, p2.reload
		}

		targetH := stitchedTargetPxH(r, i, i+1, a.scale)
		if e.upscaleRev == r.upscaleRev {
			if e.upscaleDone && e.upscaleDecision.Kind == upscale.DecisionShader && e.upscaleDecision.Reason == upscale.ReasonHighRes &&
				mode == upscale.ModeAuto && targetH > e.upscaleTargetH {
				e.upscaleDone = false
			}
			if e.upscalePending || e.upscaleDone || e.upscaleErr != nil {
				continue
			}
		}

		e.upscalePending = true
		e.upscaleDone = false
		e.upscaleErr = nil
		e.upscaleRev = r.upscaleRev
		e.upscaleTargetH = targetH

		rel1, rel2 := p1.reload, p2.reload
		rev, gen, saves := r.upscaleRev, a.upscale.gen, a.upscale.saves
		d1, d2 := p1.data, p2.data
		origW, origH := e.origW, e.origH

		a.later(func() func() {
			prof := stitchedImageProfile(d1, d2, origW, origH)
			dec := upscale.Route(upscale.RouteRequest{
				Mode:      mode,
				Profile:   prof,
				TargetH:   targetH,
				Model:     model,
				Installed: installed,
				Stitched:  true,
			})
			if dec.Kind != upscale.DecisionAI {
				return func() {
					a.finishStitchedUpscaleDecision(r, sk, rel1, rel2, rev, dec)
				}
			}

			h1 := sha256.Sum256(d1)
			h2 := sha256.Sum256(d2)
			ckey := upscale.StitchedCacheKeyForModel(sk.ch, sk.num1, sk.num2, sk.rtl, dec.Model, h1, h2, installed)
			return a.lookupStitchedUpscale(r, sk, rel1, rel2, rev, gen, dec, ckey, look, d1, d2, cache, cacheRoot, cacheLimit, saves)
		})
	}
	return covered
}

func stitchedImageProfile(d1, d2 []byte, knownW, knownH int) upscale.ImageProfile {
	if knownW > 0 && knownH > 0 {
		return upscale.ImageProfile{Width: knownW, Height: knownH}
	}
	w1, h1 := orientedConfigSize(d1)
	w2, h2 := orientedConfigSize(d2)
	if w1 <= 0 || h1 <= 0 || w2 <= 0 || h2 <= 0 {
		return upscale.ImageProfile{}
	}
	return upscale.ImageProfile{Width: w1 + w2, Height: min(h1, h2)}
}

func orientedConfigSize(data []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	if exifOrientation(data) >= 5 {
		return cfg.Height, cfg.Width
	}
	return cfg.Width, cfg.Height
}

func (a *app) lookupStitchedUpscale(r *reader, sk stitchKey, rel1, rel2 int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, d1, d2 []byte, cache *upscale.Cache, cacheRoot string, cacheLimit int64, saves uint64) func() {
	if cache != nil {
		if cached, ok := upscaleCacheGet(cache, ckey); ok {
			if shown, perr := processPage(cached, look); perr == nil && shown.bmp != nil {
				return func() {
					a.finishStitchedUpscaleResult(r, sk, rel1, rel2, rev, gen, dec, ckey, look, shown, nil, func(l pageLook) (shownPage, error) { return processPage(cached, l) })
				}
			}
		}
	}
	return func() {
		if a.reader != r || a.upscale.gen != gen {
			return
		}
		e := r.stitched[sk]
		i1 := r.find(pageKey{sk.ch, sk.num1})
		i2 := r.find(pageKey{sk.ch, sk.num2})
		if e == nil || i1 < 0 || i2 < 0 || r.pages[i1].reload != rel1 || r.pages[i2].reload != rel2 || e.upscaleRev != rev {
			return
		}
		if lo, hi := r.upscaleWindow(); i2 < lo || i1 > hi || !r.stitching() || sk.rtl != r.stitchRTL() || !r.stitchedAt(i1) {
			e.clearUpscale()
			return
		}
		e.upscaleDecision = dec
		e.upscaleKey = ckey
		if out := a.upscale.unsavedOf(ckey); out != nil {
			a.relookUnsavedStitched(r, sk, rel1, rel2, out)
			return
		}
		if cache != nil && a.upscale.saves != saves {
			saves, look := a.upscale.saves, r.look
			a.later(func() func() {
				return a.lookupStitchedUpscale(r, sk, rel1, rel2, rev, gen, dec, ckey, look, d1, d2, cache, cacheRoot, cacheLimit, saves)
			})
			return
		}
		// Encode the joined spread PNG off the UI thread, then submit the unified upscale job.
		wantLook := r.look
		a.later(func() func() {
			img1, _, err1 := decodeOrientedImage(d1)
			img2, _, err2 := decodeOrientedImage(d2)
			var buf bytes.Buffer
			var err error
			if err1 != nil {
				err = err1
			} else if err2 != nil {
				err = err2
			} else {
				joined := seam.Join(img1, img2, sk.rtl)
				err = upscale.EncodePNG(&buf, joined)
			}
			return func() {
				if a.reader != r || a.upscale.gen != gen {
					return
				}
				cur := r.stitched[sk]
				j1 := r.find(pageKey{sk.ch, sk.num1})
				j2 := r.find(pageKey{sk.ch, sk.num2})
				if cur != e || j1 < 0 || j2 < 0 || r.pages[j1].reload != rel1 || r.pages[j2].reload != rel2 || e.upscaleRev != rev {
					return
				}
				if err != nil {
					a.finishStitchedUpscaleResult(r, sk, rel1, rel2, rev, gen, dec, ckey, wantLook, shownPage{}, err, nil)
					return
				}
				a.submitStitchedUpscaleJob(r, j1, j2, sk, rel1, rel2, rev, gen, dec, ckey, r.look, buf.Bytes(), cache, cacheRoot, cacheLimit)
			}
		})
	}
}

func (a *app) submitStitchedUpscaleJob(r *reader, i1, i2 int, sk stitchKey, rel1, rel2 int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, data []byte, cache *upscale.Cache, cacheRoot string, cacheLimit int64) {
	first, last := r.shownRange()
	clearGen := a.upscale.clearGen.Load()
	trimMu, trimRetry := &a.upscale.trimMu, &a.upscale.trimRetry
	a.upscaleScheduler().Submit(upscale.Job{
		Key:        ckey,
		Generation: gen,
		Priority:   min(pageUpscalePriority(first, last, i1), pageUpscalePriority(first, last, i2)),
		Model:      dec.Model,
		Ext:        ".png",
		Data:       data,
		OnDone: func(out image.Image, err error) {
			var shown shownPage
			if err == nil && out.Bounds().Empty() {
				err = errors.New("empty upscaled stitched spread")
			}
			if err == nil {
				shown = processImage(out, look)
			}
			saving := err == nil && cache != nil
			a.post(func() {
				if saving {
					a.upscale.holdUnsaved(cache, ckey, out)
				}
				a.finishStitchedUpscaleResult(r, sk, rel1, rel2, rev, gen, dec, ckey, look, shown, err, func(l pageLook) (shownPage, error) { return processImage(out, l), nil })
			})
			if saving {
				saved := false
				if a.upscale.clearMu.TryRLock() {
					saved = clearGen == a.upscale.clearGen.Load() && upscalePutImage(cache, ckey, out) == nil
					a.upscale.clearMu.RUnlock()
				}
				if saved && cacheRoot != "" {
					if trimMu.TryLock() {
						upscaleCacheTrim(cacheRoot, cacheLimit)
						trimMu.Unlock()
					} else if trimRetry.CompareAndSwap(false, true) {
						a.post(a.retryUpscaleTrim)
					}
				}
				a.post(func() {
					a.upscale.dropUnsaved(cache, ckey)
					if saved {
						a.upscale.saves++
						a.upscale.cacheKnown = false
					}
				})
			}
		},
	})
}

func (a *app) relookUnsavedStitched(r *reader, sk stitchKey, rel1, rel2 int, out image.Image) {
	e := r.stitched[sk]
	if e == nil {
		return
	}
	e.upscalePending = true
	rev, gen, dec, ckey, look := e.upscaleRev, a.upscale.gen, e.upscaleDecision, e.upscaleKey, r.look
	redo := func(l pageLook) (shownPage, error) { return processImage(out, l), nil }
	a.later(func() func() {
		shown, err := redo(look)
		return func() {
			a.finishStitchedUpscaleResult(r, sk, rel1, rel2, rev, gen, dec, ckey, look, shown, err, redo)
		}
	})
}

func (a *app) finishStitchedUpscaleDecision(r *reader, sk stitchKey, rel1, rel2 int, rev uint64, dec upscale.Decision) {
	if a.reader != r {
		return
	}
	e := r.stitched[sk]
	i1 := r.find(pageKey{sk.ch, sk.num1})
	i2 := r.find(pageKey{sk.ch, sk.num2})
	if e == nil || i1 < 0 || i2 < 0 || r.pages[i1].reload != rel1 || r.pages[i2].reload != rel2 || e.upscaleRev != rev {
		return
	}
	e.upscaleDecision = dec
	e.upscalePending = false
	e.upscaleDone = true
	if dec.Kind == upscale.DecisionShader && dec.Reason == upscale.ReasonHighRes &&
		isAIEnhance(a.rc().readerEnhance()) && stitchedTargetPxH(r, i1, i2, a.scale) > e.upscaleTargetH {
		a.scheduleReaderUpscale()
	}
}

func (a *app) finishStitchedUpscaleResult(r *reader, sk stitchKey, rel1, rel2 int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, shown shownPage, err error, redo func(pageLook) (shownPage, error)) {
	if a.reader != r || a.upscale.gen != gen {
		return
	}
	e := r.stitched[sk]
	i1 := r.find(pageKey{sk.ch, sk.num1})
	i2 := r.find(pageKey{sk.ch, sk.num2})
	if e == nil || i1 < 0 || i2 < 0 || r.pages[i1].reload != rel1 || r.pages[i2].reload != rel2 || e.upscaleRev != rev {
		return
	}
	e.upscaleDecision = dec
	e.upscaleKey = ckey
	e.upscalePending = false
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("Could not upscale stitched spread %d+%d: %v", sk.num1+1, sk.num2+1, err)
			e.upscaleErr = detailOf(err)
		}
		return
	}
	if lo, hi := r.upscaleWindow(); i2 < lo || i1 > hi || !r.stitching() || sk.rtl != r.stitchRTL() || !r.stitchedAt(i1) {
		return
	}
	if look != r.look && redo != nil {
		e.upscalePending = true
		now := r.look
		a.later(func() func() {
			shown, err := redo(now)
			if err == nil && shown.bmp == nil {
				err = errors.New("empty upscaled stitched spread")
			}
			return func() {
				a.finishStitchedUpscaleResult(r, sk, rel1, rel2, rev, gen, dec, ckey, now, shown, err, redo)
			}
		})
		return
	}
	e.upscaled = shown.bmp
	e.upscaleLook = look
	e.upscaleDone = true
}

func (a *app) displayStitchedBitmap(e *stitchedEntry, mode string) *ui.Bitmap {
	if isAIEnhance(mode) && e.upscaled != nil && a.reader != nil && e.upscaleLook == a.reader.look && (!a.reader.previewing || e.look == a.reader.look) {
		return e.upscaled
	}
	return e.image
}

// stitchedPageImage draws a Route A merged spread as a single bitmap and GPU shader pass so Lanczos3 and CAS never clamp at the seam.
func (a *app) stitchedPageImage(sk stitchKey, label string, interacting *ui.Memo[bool]) ui.Element {
	c := ui.Current()
	r := a.reader
	return ui.Box().Label(label).Children(func() {
		ui.DynamicOn(func() pageArt {
			epoch.Get()
			e := r.stitched[sk]
			if e == nil || e.image == nil {
				return pageArt{}
			}
			mode := a.rc().readerEnhance()
			if a.holdingOriginal(c) {
				mode = enhanceOff
			}
			k := pageArt{bmp: a.displayStitchedBitmap(e, mode)}
			look := e.look
			if k.bmp == e.upscaled {
				look = e.upscaleLook
			}
			if r.canPreviewTone() && look.bright == 100 && look.warm == 0 && (r.bright != 100 || r.warm != 0) {
				k.tone = pageTone{int(r.bright), int(r.warm)}
				k.enhanced = true
			} else if !r.previewing && mode != enhanceOff && (interacting == nil || !interacting.Get()) {
				k.enhanced, k.sharp = true, a.rc().readerSharpen()
				k.cached = r.pop == popSettings || interacting != nil && r.fitsLayer()
			}
			return k
		}, func(k pageArt) {
			if k.bmp == nil {
				return
			}
			if !k.enhanced {
				ui.Image(k.bmp).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
				return
			}
			drawPageArt(k, ui.Rect{}, true)
		})
	})
}
