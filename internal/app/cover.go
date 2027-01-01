package app

import (
	"image"
	"image/draw"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

// Downscale covers off the UI thread and keep the thumbnails in memory within coverBudget, avoiding original-image redecodes after resize or texture eviction.
const (
	// Make thumbnails slightly wider than the widest grid or detail cover, but keep draw sizes above half scale to avoid another MyGo downsample.
	coverThumbW = 256
	coverBudget = 128 << 20
	// Keep recently visible covers so scrolling just out of view does not immediately trigger a download.
	coverKeep = 5 * time.Second
)

type coverUse struct {
	seen   time.Time
	bytes  int
	opaque bool       // Every pixel is solid, so nothing under the image can show.
	frost  *ui.Bitmap // The small blurred copy that badge glass samples, nil if the decoder gave no pixels to blur.
}

// Match the web CoverImg motion: sweep a diagonal shimmer over the placeholder, then fade in the arriving cover.
// Show covers already in memory when mounted without fading them again.
const (
	shimmerPeriod = 1600 * time.Millisecond
	// A slow, subtle shimmer only needs about 30 FPS, cutting page rebuilds compared with AnimationFrame.
	// It also avoids letting Tester draw twenty frames per input while its clock is frozen.
	shimmerStep = 33 * time.Millisecond
	coverFadeIn = 400 * time.Millisecond
)

// coverLoading requires a cover path, no failure, and an active cover worker queue.
// Offline covers keep a static placeholder rather than a shimmer, and without workers or after failure we also avoid a perpetual shimmer.
func (a *app) coverLoading(m *manga) bool {
	return m.image == nil && !m.offlineCover && m.path != "" && !m.coverFailed && a.coverJobs != nil
}

// Keep the sweep aligned across a strip as loading cards scroll in and
// out. Only visible strip covers need the timer, one per strip.
type coverSweep struct {
	phase *ui.Signal[float32]
	users int
	next  time.Time
	stop  func()
}

func (s *coverSweep) join() func() float32 {
	if s.users == 0 {
		c := ui.Current()
		at := func(now time.Time) float32 {
			return ui.EaseInOut(float32(now.UnixNano()%int64(shimmerPeriod)) / float32(shimmerPeriod))
		}
		// A jump can remove the old cards before any new ones mount.
		// Resume the same step when it has not yet expired.
		now := c.Now()
		if !s.next.After(now) {
			s.phase = ui.NewSignal(at(now))
			s.next = now.Add(shimmerStep)
		}
		var tick func()
		tick = func() {
			now := c.Now()
			s.phase.Set(at(now))
			s.next = now.Add(shimmerStep)
			s.stop = c.After(shimmerStep, tick)
		}
		s.stop = c.After(s.next.Sub(now), tick)
	}
	s.users++
	ui.OnCleanup(func() {
		s.users--
		if s.users == 0 {
			s.stop()
			s.stop = nil
		}
	})
	return s.phase.Get
}

// coverShimmer draws the loading sweep inside an already clipped box.
func (a *app) coverShimmer(box ui.Element) {
	if a.reduceMotion {
		return
	}
	phase := new(coverSweep).join()
	size := box.Size()
	ui.Box().Style(
		style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0),
		style.Width(func() style.Length { return style.Px(2.2 * size.Get().Width) }),
		style.X(func() float32 { return lerp(-1.92, 0.72, phase()) * size.Get().Width }),
		ui.GradientFill(shimmerGlow()),
	)
}

func shimmerGlow() ui.LinearGradient {
	glow := style.Palette.Text
	return ui.LinearGradient{Angle: 105, Stops: []ui.GradientStop{
		{Color: glow.Alpha(0), At: 0.3}, {Color: glow.Alpha(0.07), At: 0.5}, {Color: glow.Alpha(0), At: 0.7},
	}}
}

// Observe a stationary box while loading. Only draw the sweep near the
// viewport, and keep its clock running only while a cover is visible.
func (s *coverSweep) shimmer(near ui.Reader[bool]) {
	box := func() ui.Element {
		return ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Top(0), style.Right(0), style.Bottom(0), style.Left(0),
		)
	}
	layer := box()
	visible := layer.InView(ui.InViewOptions{})
	draw := func(ink ui.Element) {
		glow := shimmerGlow()
		var phase float32
		ink.Draw(func(p *ui.Painter, r ui.Rect) {
			r.X += lerp(-1.92, 0.72, phase) * r.W
			r.W *= 2.2
			p.FillGradient(r, glow, 0)
		})
		ui.Watch(visible.Get, func(on, _ bool) {
			if on {
				ui.Watch(s.join(), func(v, _ float32) {
					phase = v
					ink.Repaint()
				})
			}
		})
	}
	if near == nil {
		draw(layer)
		return
	}
	layer.Children(func() {
		ui.Show(near.Get, func() { draw(box()) })
	})
}

// coverArt renders the image if available, with arrival fade and NSFW blur as appropriate, or shimmers while loading.
// Otherwise leave the caller's background or initials visible. Call inside the children of an already clipped box.
func (a *app) coverArt(box ui.Element, m *manga, show bool) ui.Element {
	return a.coverArtLive(box, m, func() bool { return show }, "")
}

func (a *app) coverArtLive(box ui.Element, m *manga, show func() bool, label string) ui.Element {
	return a.coverArtIn(box, m, show, label, nil, coverViewport{})
}

// coverArtGrid is coverArtLive for a grid's tiles. While plain reports true, a settled cover rounds itself, which spares the GPU a clip on every tile.
// plain must be false while something else reaches the corners of box, or while box is lifted: a moved image smooths its corners differently than a clip.
func (a *app) coverArtGrid(box ui.Element, m *manga, show func() bool, label string, plain func() bool) ui.Element {
	return a.coverArtIn(box, m, show, label, plain, coverViewport{})
}

// Long shelves and strips keep offscreen cards mounted. The offline
// shelf requests by row. A strip watches individual cards instead.
type coverViewport struct {
	byRow bool
	strip *coverSweep
}

func (a *app) coverArtIn(box ui.Element, m *manga, show func() bool, label string, plain func() bool, viewport coverViewport) ui.Element {
	c := ui.Current()
	progress := func() float32 {
		if m.image == nil {
			m.coverWaited = true
			return 0
		}
		if m.coverWaited {
			m.coverWaited, m.coverShownAt = false, c.Now()
			// A cover that arrived with reduced motion is already settled; enabling motion and rebuilding the tile must not replay its fade.
			if a.reduceMotion {
				m.coverShownAt = time.Time{}
			}
		}
		if a.reduceMotion || m.coverShownAt.IsZero() {
			return 1
		}
		return clamp01(float32(c.Now().Sub(m.coverShownAt)) / float32(coverFadeIn))
	}
	fade := ui.NewAnimated(float32(0), ui.Animation{Duration: coverFadeIn, Ease: ui.EaseOut})
	resume := func() {
		v := progress()
		fade.Jump(v)
		if v < 1 && m.image != nil {
			fade.Set(1)
		}
	}
	ui.Watch(live(func() bool { return m.image != nil }), func(bool, bool) { resume() })
	blur, opaque := a.nsfwBlurLevel(m, show), a.coverOpaque(m)
	// Blur and fading let the placeholder show through, and blur also spreads past the box.
	settled := func() bool { return opaque() && fade.Get() >= 1 && blur.Get() <= 0 }
	bare := func() bool { return plain != nil && plain() && settled() }
	box.Style(style.Dynamic(func() style.Attr {
		switch {
		case bare():
			return style.Of(style.Background(style.Transparent), style.Overflow(style.Visible))
		case settled():
			return style.Of(style.Background(style.Transparent))
		}
		return style.Of()
	}))
	var near ui.Reader[bool]
	var missing func()
	if viewport.strip != nil {
		near = box.InView(ui.InViewOptions{Margin: style.Pad(miniCoverNear)})
		if !viewport.byRow && !a.reduceMotion {
			// Loaded cards need only the prefetch check for cache retention.
			missing = func() {
				ui.Show(live(func() bool { return a.coverLoading(m) }), func() { viewport.strip.shimmer(near) })
			}
		}
	}
	var out ui.Element
	ui.Show(live(func() bool {
		if !viewport.byRow && (near == nil || near.Get()) {
			a.wantCover(m)
		}
		return m.image != nil
	}), func() {
		img := ui.Image(live(func() ui.ImageSource { return m.image })).Fit(ui.Cover)
		if label != "" {
			img.Label(label)
		}
		out = nsfwBlurred(img.Element, blur).Style(style.Width(style.Fill), style.Height(style.Fill), style.Opacity(fade.Get))
		if plain != nil {
			out.Style(style.When(bare, style.Radius(coverR)))
		}
	}, missing)
	// Local shelf covers have no online loading indicator.
	if !viewport.byRow && viewport.strip == nil {
		ui.Show(live(func() bool { return a.coverLoading(m) }), func() { a.coverShimmer(box) })
	}
	return out
}

func (a *app) cover(m *manga) *ui.Bitmap {
	a.wantCover(m)
	return m.image
}

// Before mainView reports the display scale, assume 1.5 for the initial frame.
func (a *app) thumbPx() int {
	s := a.scale
	if s == 0 {
		s = 1.5
	}
	return int(coverThumbW*min(max(s, 1), 3) + 0.5)
}

func (a *app) coverLanded(bmp *ui.Bitmap, size int) {
	if bmp == nil {
		return
	}
	if a.covers == nil {
		a.covers = map[*ui.Bitmap]*coverUse{}
	}
	if old, ok := a.covers[bmp]; ok {
		a.coverBytes -= old.bytes
	}
	a.covers[bmp] = &coverUse{seen: a.now, bytes: size}
	a.coverBytes += size
	if a.coverBytes > coverBudget {
		a.trimCovers()
	}
}

// replaceCover releases a shared old bitmap from the budget only after its final reference is gone.
func (a *app) replaceCover(m *manga, bmp *ui.Bitmap, size int) {
	old := m.image
	m.image = bmp
	if u, ok := a.covers[old]; ok && old != bmp && !a.hasCoverOwner(old) {
		a.coverBytes -= u.bytes
		delete(a.covers, old)
	}
	a.coverLanded(bmp, size)
}

// coverOpaque reports whether m's image hides what is under it.
func (a *app) coverOpaque(m *manga) func() bool {
	return live(func() bool {
		u := a.covers[m.image]
		return u != nil && u.opaque
	})
}

// noteOpaque records whether the cover just stored hides what is under it, and its copy for badge glass.
func (a *app) noteOpaque(c decodedCover) {
	if u := a.covers[c.bmp]; u != nil {
		u.opaque, u.frost = c.opaque, c.frost
	}
}

func (a *app) coverMangas(yield func(*manga) bool) {
	for _, set := range [...]iter.Seq[*manga]{
		slices.Values(a.mangas), maps.Values(a.strays), maps.Values(a.icons), maps.Values(a.shelfWorks),
	} {
		for m := range set {
			if m != nil && !yield(m) {
				return
			}
		}
	}
	if a.detail != nil && a.detail.m != nil && !yield(a.detail.m) {
		return
	}
	if a.reader != nil && a.reader.d != nil && a.reader.d.m != nil && !yield(a.reader.d.m) {
		return
	}
	if a.off != nil {
		for _, w := range a.off.shelf {
			if w.m != nil && !yield(w.m) {
				return
			}
		}
		if a.off.open != nil && a.off.open.m != nil && !yield(a.off.open.m) {
			return
		}
	}
	a.viewCoverMangas(yield)
}

// viewCoverMangas yields non-nil manga pointers held by active browse, search,
// library-add, and migration views so coverMangas and hasCoverManga share one owner list.
func (a *app) viewCoverMangas(yield func(*manga) bool) {
	yieldSlice := func(ms []*manga) bool {
		for _, m := range ms {
			if m != nil && !yield(m) {
				return false
			}
		}
		return true
	}
	if a.browse != nil {
		if a.browse.open != nil && !yieldSlice(a.browse.open.items) {
			return
		}
		for id, r := range a.browse.pins {
			if r == nil || !a.isPinned(id) {
				continue
			}
			if !yieldSlice(r.items) {
				return
			}
		}
	}
	if a.search != nil {
		for _, h := range a.search.hits {
			if h != nil && !yieldSlice(h.items) {
				return
			}
		}
		for _, h := range a.search.order {
			if h != nil && !yieldSlice(h.items) {
				return
			}
		}
	}
	if a.similar != nil {
		if m := a.similar.origin.m; m != nil && !yield(m) {
			return
		}
		for _, h := range a.similar.hunts {
			for _, hit := range h.hits {
				if !yieldSlice(hit.items) {
					return
				}
			}
		}
	}
	if a.libraryAdd != nil {
		if a.libraryAdd.target != nil && !yield(a.libraryAdd.target) {
			return
		}
		if !yieldSlice(a.libraryAdd.matches) {
			return
		}
	}
	if a.migSheet != nil {
		if a.migSheet.from != nil && !yield(a.migSheet.from) {
			return
		}
		if a.migSheet.to != nil && !yield(a.migSheet.to) {
			return
		}
	}
	if a.migrationSearch != nil {
		for _, h := range a.migrationSearch.hits {
			if h != nil && !yieldSlice(h.items) {
				return
			}
		}
	}
	if a.batchMig != nil {
		for _, it := range a.batchMig.items {
			if it == nil {
				continue
			}
			// from can outlive its library entry, and to can outlive the hits of a repeated search.
			if it.from != nil && !yield(it.from) {
				return
			}
			if it.to != nil && !yield(it.to) {
				return
			}
			if !yieldSlice(it.hits) {
				return
			}
		}
	}
}

func (a *app) hasCoverOwner(bmp *ui.Bitmap) bool {
	for m := range a.coverMangas {
		if m.image == bmp {
			return true
		}
	}
	return false
}

// hasCoverManga reports whether target is still owned by an active cover holder,
// preventing late async decode callbacks from re-entering a.covers after a stray is pruned.
func (a *app) hasCoverManga(target *manga) bool {
	if target == nil {
		return false
	}
	if a.mangaByID(target.id) == target || a.strays[target.id] == target || a.shelfWorks[target.id] == target {
		return true
	}
	if target.path != "" && a.icons[target.path] == target {
		return true
	}
	if a.detail != nil && a.detail.m == target {
		return true
	}
	if a.reader != nil && a.reader.d != nil && a.reader.d.m == target {
		return true
	}
	for m := range a.viewCoverMangas {
		if m == target {
			return true
		}
	}
	return false
}

// Trim to three quarters of the limit so small subsequent additions do not repeatedly trigger eviction.
// Remove accounting for unreferenced images first, then evict by least recent display.
func (a *app) trimCovers() {
	live := map[*ui.Bitmap]bool{}
	for m := range a.coverMangas {
		if m.image != nil {
			live[m.image] = true
		}
	}
	for bmp, u := range a.covers {
		if !live[bmp] {
			a.coverBytes -= u.bytes
			delete(a.covers, bmp)
		}
	}
	type entry struct {
		bmp *ui.Bitmap
		use *coverUse
	}
	var old []entry
	for bmp, u := range a.covers {
		if a.now.Sub(u.seen) > coverKeep {
			old = append(old, entry{bmp, u})
		}
	}
	slices.SortFunc(old, func(x, y entry) int { return x.use.seen.Compare(y.use.seen) })
	gone := map[*ui.Bitmap]bool{}
	for _, e := range old {
		if a.coverBytes <= coverBudget*3/4 {
			break
		}
		a.coverBytes -= e.use.bytes
		delete(a.covers, e.bmp)
		gone[e.bmp] = true
	}
	if len(gone) == 0 {
		return
	}
	for m := range a.coverMangas {
		if m.image != nil && gone[m.image] {
			m.image, m.requested, m.coverPx = nil, false, 0
		}
	}
}

// Run this off the UI thread so decoding cannot block rendering.
func makeCover(data []byte, maxW int) (decodedCover, error) {
	if err := checkImagePixels(data); err != nil {
		return decodedCover{}, err
	}
	var c decodedCover
	img, decodeErr := decodeImage(data)
	if decodeErr == nil {
		c.hue, c.sat, c.tinted = coverTint(img)
		c.palette = coverPalette(img)
	}
	if decodeErr != nil || exifOrientation(data) > 1 {
		// Use MyGo for formats the standard library does not support or for EXIF orientation; it applies orientation automatically.
		// MyGo limits the longest edge. The cap below matches the main path for portrait covers and allows landscape covers at most twice as wide.
		bmp, err := ui.DecodeBitmapScaled(data, 2*maxW)
		if err != nil {
			return decodedCover{}, err
		}
		w, h := bmp.Size()
		c.bmp, c.size = bmp, 4*w*h
		c.opaque = decodeErr == nil // Only JPEG carries the orientation read above, and JPEG has no alpha.
		return c, nil
	}
	thumb := scaledThumb(img, maxW)
	b := thumb.Bounds()
	c.bmp, c.size, c.opaque = ui.NewBitmap(thumb), 4*b.Dx()*b.Dy(), thumb.Opaque()
	c.frost = coverFrost(thumb)
	return c, nil
}

func scaledThumb(img image.Image, maxW int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// Cap the height so extremely tall images do not retain excessive pixel memory after scaling.
	if maxH := 2 * maxW; w > maxW || h > maxH {
		k := min(float64(maxW)/float64(w), float64(maxH)/float64(h))
		w, h = max(1, int(float64(w)*k+0.5)), max(1, int(float64(h)*k+0.5))
	}
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(thumb, thumb.Bounds(), img, b.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(thumb, thumb.Bounds(), img, b, xdraw.Src, nil)
	}
	return thumb
}
