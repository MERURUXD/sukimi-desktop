package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
)

// Persist reader preference changes immediately and apply them to the reader if it is open.

// Page and image settings changed in the reader apply to this work unless the panel is set to the global defaults;
// Settings always changes the global defaults. editPrefs applies the effects through syncReaderPrefs.

func (a *app) setFit(fit string) {
	a.editPrefs(func(c *config) { c.ReaderFit = fit }, "fit")
}

func (a *app) setWorkFit(fit string) {
	a.editPrefsFor(a.canPerWork(), func(c *config) { c.ReaderFit = fit }, "fit")
}

func (a *app) setReaderBg(bg string) {
	a.editPrefs(func(c *config) { c.ReaderBg = bg }, "bg")
}

func (a *app) setTapZones(z string) {
	a.cfg.ReaderTap = z
	a.saveConfig()
}

func (a *app) setPreload(n int) {
	n = min(preloadMax, max(preloadMin, n))
	a.cfg.ReaderPreload = n
	a.saveConfig()
	if r := a.reader; r != nil {
		r.preload = n
		a.readerMoved()
	}
}

func (a *app) setAutoNext(on bool) {
	a.cfg.setAutoNext(on)
	a.saveConfig()
	if a.reader != nil {
		a.trimAhead()
		a.readerMoved() // A newly opened strip also needs the next chapter appended.
	}
}

// Strip scrolling bypasses turn's chapter-boundary check. On turning off auto-advance, discard trailing appended chapters so scrolling cannot still enter them.
func (a *app) trimAhead() {
	r := a.reader
	if r.mode != "strip" || a.cfg.autoNext() {
		return
	}
	at := r.pages[r.index].step
	if end := slices.IndexFunc(r.pages, func(p page) bool { return p.step > at }); end > 0 {
		r.path, r.pages = r.path[:at+1], r.pages[:end]
		r.lastVisible = min(r.lastVisible, end-1)
	}
}

func (a *app) setSwipeVertical(on bool) {
	a.cfg.ReaderSwipeY = on
	a.saveConfig()
}

func (a *app) setKeepAwake(on bool) {
	a.cfg.setKeepAwake(on)
	a.saveConfig()
	a.syncAwake()
}

// Keep the display awake only while an enabled reader is visible and the system is unlocked and awake.
// Closing the window may hide it to the tray rather than stopping the reader.
func (a *app) syncAwake() {
	want := a.reader != nil && a.screen == screenReader && a.cfg.keepAwake() && !a.windowAway && !a.windowHidden && !a.systemAway()
	switch {
	case want && a.awakeRelease == nil && a.shell.keepAwake != nil:
		a.awakeRelease = a.shell.keepAwake()
	case !want && a.awakeRelease != nil:
		a.awakeRelease()
		a.awakeRelease = nil
	}
}

func (a *app) isFullScreen() bool {
	return a.shell.fullScreen != nil && a.shell.fullScreen()
}

// onLeaveFullScreen clears reader fullscreen ownership when the window leaves fullscreen natively or via win.Hide.
func (a *app) onLeaveFullScreen() {
	a.readerEnteredFull = false
}

// Track fullscreen entered by the reader itself and restore it on reader exit.
func (a *app) toggleFullScreen() {
	if a.shell.setFullScreen == nil {
		return
	}
	wasFull := a.isFullScreen()
	a.shell.setFullScreen(!wasFull)
	a.readerEnteredFull = !wasFull
}

func (a *app) leaveFullScreen() {
	if a.readerEnteredFull && a.isFullScreen() && a.shell.setFullScreen != nil {
		a.shell.setFullScreen(false)
	}
	a.readerEnteredFull = false
}

func (a *app) toggleMode() {
	if a.reader.mode == "strip" {
		a.setWorkMode(a.reader.dir)
	} else {
		a.setWorkMode("strip")
	}
}

func (a *app) flipDir() {
	switch a.reader.mode {
	case "rtl":
		a.setWorkMode("ltr")
	case "ltr":
		a.setWorkMode("rtl")
	}
}

func (a *app) stepChapter(delta int) {
	if delta > 0 {
		a.stepNext()
	} else {
		a.stepPrev()
	}
}

// In a spread, B targets the lower page number and Shift+B the higher, matching the web app.
func (a *app) toggleCurrentBookmark(later bool) {
	r := a.reader
	sp := r.spread()
	p := r.pages[sp[0]]
	if later {
		p = r.pages[sp[len(sp)-1]]
	}
	if a.conn != nil {
		s := r.stepOf(p)
		a.togglePageBookmark(s.d, s.id, p.num)
	}
}

// Reload the chapter's page list and images without leaving the current page.
func (a *app) reloadChapter() {
	r := a.reader
	if r.reloading {
		return
	}
	s := r.here()
	r.reloading, r.notice = true, nil
	r.reloadSeq++
	seq := r.reloadSeq
	ctx, cancel := context.WithCancel(a.readerCtx(r))
	r.reloadCancel, r.reloadStep = cancel, s
	load := a.pageLoader()
	var disk *diskcache.Cache
	if !r.pages[r.index].local {
		disk = a.pageDisk()
	}
	manga, total := s.d.m.id, r.pages[r.index].total
	a.pageWork.Add(1)
	a.later(func() func() {
		defer a.pageWork.Done()
		list, err := load(ctx, s.id)
		if err == nil && ctx.Err() == nil && !list.local {
			a.pageCache.forget(ctx, disk, manga, s.id, max(total, len(list.paths)))
		}
		return func() {
			canceled := ctx.Err() != nil
			cancel()
			if a.reader != r {
				return
			}
			if r.reloadSeq == seq {
				r.reloading = false
				r.reloadCancel = nil
				r.reloadStep = step{}
			}
			if canceled {
				return
			}
			if err != nil {
				r.notice = func(m locales.Messages) string { return m.ReaderReloadFailed(errorDetail(m, err)) }
				return
			}
			at := slices.Index(r.path, s)
			lo := slices.IndexFunc(r.pages, func(p page) bool { return p.step == at })
			if lo < 0 {
				return // The chapter changed while the reload was in flight.
			}
			n, cur := r.pages[lo].total, r.pages[r.index]
			r.reloads++
			add := pagesOf(at, list)
			for k := range add {
				add[k].reload = r.reloads
			}
			r.pages = slices.Replace(r.pages, lo, lo+n, add...)
			r.dropChapterSeams(s.id)
			r.preview.dropChapter(s.id)
			if cur.step == at {
				r.index = lo + min(cur.num, len(add)-1)
				a.show(r.index)
				return
			}
			oldIndex := r.index
			delta := len(add) - n
			shifted := r.index >= lo+n
			if shifted {
				r.index += delta
			}
			for i, idx := range r.pin {
				if idx >= lo+n {
					r.pin[i] = idx + delta
				}
			}
			switch {
			case r.lastVisible >= lo+n:
				r.lastVisible += delta
			case r.lastVisible >= lo:
				r.lastVisible = min(r.lastVisible, lo+len(add)-1)
			}
			r.lastVisible = min(max(r.lastVisible, r.index), len(r.pages)-1)
			if r.mode == "strip" && delta != 0 && shifted {
				// MyGo's keyed ui.List preserves the top visible row and its intra-page scroll offset across
				// item changes above it. Only re-aim ScrollTo when the list has not yet laid out at oldIndex
				// (e.g. a pending jump before layout).
				if first, last := r.list.Visible(); last < first || first != oldIndex {
					r.list.ScrollTo(r.index, style.Start)
				}
			}
			a.readerSettled()
		}
	})
}

// savePage saves the current screen. In spreads, prompt for each page's destination, as on the web.
func (a *app) savePage() {
	r := a.reader
	var keys []pageKey
	for _, i := range r.spread() {
		keys = append(keys, r.key(r.pages[i]))
	}
	a.savePages(keys)
}

// savePages writes original bytes from the server or the offline copy without re-encoding and asks for each destination.
func (a *app) savePages(keys []pageKey) {
	r := a.reader
	if r == nil || r.savingPages {
		return
	}
	m := a.messages()
	var ps []page
	var loads []func() ([]byte, error)
	var names []string
	for _, k := range keys {
		i := r.find(k)
		if i < 0 {
			continue
		}
		p := r.pages[i]
		at := r.stepOf(p)
		ps = append(ps, p)
		loads = append(loads, a.pageSource(p))
		names = append(names, savePageName(m, at.d.m.title, at.chapter().name, p.num+1))
	}
	if len(ps) == 0 {
		return
	}
	r.savingPages = true
	dialog := a.saveDialog(saveKindImage)
	done := func(msg actionMessage) func() {
		return func() {
			r.savingPages = false
			if msg != nil {
				a.readerReportMessage(r, msg)()
			}
		}
	}
	a.later(func() func() {
		saved := 0
		for k, p := range ps {
			num := p.num
			data, err := loads[k]()
			if err != nil {
				return done(func(m locales.Messages) string {
					return m.ReaderPageFetchFailed(num+1, errorDetail(m, err))
				})
			}
			ext := imageExt(data)
			path, err := dialog(mygo.SaveDialogOptions{
				Title: m.ReaderSavePageTitle(num + 1), ButtonLabel: m.ReaderSave(),
				DefaultPath: safeFileName(names[k], m.ReaderPageFilenameFallback()) + ext,
				Filters:     []mygo.FileFilter{{Name: m.ReaderImageFiles(), Extensions: []string{strings.TrimPrefix(ext, ".")}}},
			})
			switch {
			case errors.Is(err, errFileDialogBusy):
				return done(locales.Messages.CommonFileDialogBusy)
			case err != nil:
				return done(locales.Messages.ReaderSaveDialogFailed)
			case path == "":
				continue
			}
			// Do not append an extension: doing so could overwrite a different file the dialog never asked about.
			if got := strings.ToLower(filepath.Ext(path)); got != ext && !(ext == ".jpg" && got == ".jpeg") {
				return done(func(m locales.Messages) string {
					return m.ReaderSaveExtension(ext)
				})
			}
			if err := os.WriteFile(path, data, 0o666); err != nil {
				return done(func(m locales.Messages) string {
					return m.ReaderSaveWriteFailed(num + 1)
				})
			}
			saved++
		}
		switch {
		case saved == 0:
			return done(nil)
		case len(ps) > 1:
			return done(func(m locales.Messages) string {
				return m.ReaderPagesSaved(saved)
			})
		}
		return done(locales.Messages.ReaderPageSaved)
	})
}

func imageExt(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return ".avif"
	}
	return ".jpg"
}

// Spread and processing settings. While reprocessing loaded pages in the background, keep the old image visible and do not download again.

func (a *app) setDouble(on bool) {
	a.editPrefs(func(c *config) { c.ReaderDouble = on }, "double")
}

func (a *app) setOffsetFirst(on bool) {
	a.editPrefs(func(c *config) { c.ReaderOffset = onOff(on) }, "offset")
}

func (a *app) setStitch(on bool) {
	a.editPrefs(func(c *config) { c.ReaderStitch = on }, "stitch")
}

func (a *app) setSplit(on bool) {
	a.editPrefs(func(c *config) { c.ReaderSplit = on }, "split")
}

func (a *app) setGap(on bool) {
	a.editPrefs(func(c *config) { c.ReaderGap = on }, "gap")
}

func (a *app) setCrop(on bool) {
	a.editPrefs(func(c *config) { c.ReaderCrop = on }, "crop")
}

func (a *app) setEnhance(mode string) {
	switch mode {
	case enhanceSharpen:
		a.editPrefs(func(c *config) {
			c.ReaderEnhance, c.ReaderSharpen = enhanceLanczos, true
		}, "enhance", "sharpen")
		return
	case "ai_bw", "ai_color":
		mode = enhanceAI
	}
	mode = readerEnhances[pick(readerEnhances, mode)].value
	a.editPrefs(func(c *config) { prefFieldNamed("enhance").set(c, mode) }, "enhance")
}

func (a *app) setSharpen(on bool) {
	a.editPrefs(func(c *config) { prefFieldNamed("sharpen").set(c, on2pref(on)) }, "sharpen")
}

func on2pref(on bool) string {
	if on {
		return prefOn
	}
	return prefOff
}

func (a *app) setUpscaleModel(v string) {
	if v != "" {
		m, ok := upscale.LookupModel(upscale.ModelID(v))
		if !ok || m.ID == upscale.ModelWaifu2xV3Art {
			v = ""
		} else {
			v = string(m.ID)
		}
	}
	a.cfg.UpscaleModel = v
	a.saveConfig()
	a.syncReaderUpscale()
}

func (r *reader) canPreviewTone() bool { return r.accelerated || enhanceShaderOnCPU }

func (a *app) previewFilters(bright, warm int) {
	r := a.reader
	r.bright, r.warm = float64(bright), float64(warm)
	start := !r.previewing
	r.previewing = true
	if !r.canPreviewTone() || start && (r.look.bright != 100 || r.look.warm != 0) {
		a.loadPages()
		a.prepareStitchedSpreads()
	}
}

func (a *app) setFilters(bright, warm int, gray, invert bool) {
	a.editPrefs(func(c *config) {
		c.ReaderBright, c.ReaderWarm, c.ReaderGray, c.ReaderInvert = bright, warm, gray, invert
		if bright >= 100 {
			c.ReaderBright = 0
		}
	}, "bright", "warm", "gray", "invert")
	a.syncLook() // A preview that ended on the saved value still needs the original image back.
}

func (a *app) syncLook() {
	r := a.reader
	if r == nil || r.cfg == nil {
		return
	}
	r.bright, r.warm = float64(r.cfg.bright()), float64(r.cfg.ReaderWarm)
	wasPreview := r.previewing
	r.previewing = false
	if look := r.cfg.look(r.mode == "strip" && !r.gap); look != r.look {
		r.look = look
		r.lookRev++
		a.relookReaderUpscale()
		a.readerMoved()
	} else if wasPreview {
		// Reverting to the original slider value must still restore the pre-preview image.
		a.loadPages()
		a.prepareStitchedSpreads()
	}
}
