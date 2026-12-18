package app

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/egoist/mygo"
)

// Persist reader preference changes immediately and apply them to the reader if it is open.

// Layout, direction, spread, and zoom changes from the reader apply to this title when enabled (see keepLayout); Settings sets global defaults.

func (a *app) setFit(fit string) {
	r := a.reader
	if r == nil {
		a.cfg.ReaderFit = fit
		a.saveConfig()
		return
	}
	before := r.layout
	r.fit = fit
	a.keepLayout(before)
	a.resetZoom()
}

// On changes to title or per-device persistence, recompute the open reader's layout under the new rule.
// Otherwise, the first edit after disabling remembered settings could save the title's entire layout as the global default.
// Enabling remembered settings mid-read uses the work settings held in this session. Check the server next time the reader opens.
func (a *app) setRemember(on bool) {
	a.cfg.ReaderRemember = onOff(on)
	a.saveConfig()
	a.relayout()
}

func (a *app) setPerDevice(on bool) {
	a.cfg.ReaderPerDevice = on
	a.saveConfig()
	a.relayout()
}

func (a *app) relayout() {
	r := a.reader
	if r == nil {
		return
	}
	if l := a.readerLayout(r.d); l != r.layout {
		r.layout = l
		a.reflow()
	}
}

func (a *app) setReaderBg(bg string) {
	a.cfg.ReaderBg = bg
	a.saveConfig()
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

// Keep the display awake only while an enabled reader is visible. Closing the window may hide it to the tray rather than stopping the reader.
func (a *app) syncAwake() {
	want := a.reader != nil && a.screen == screenReader && a.cfg.keepAwake() && !a.windowAway
	switch {
	case want && a.awakeRelease == nil && a.shell.keepAwake != nil:
		a.awakeRelease = a.shell.keepAwake()
	case !want && a.awakeRelease != nil:
		a.awakeRelease()
		a.awakeRelease = nil
	}
}

// Track fullscreen entered by the reader itself and restore it on reader exit.
func (a *app) toggleFullScreen() {
	if a.shell.setFullScreen == nil {
		return
	}
	on := !a.shell.fullScreen()
	a.shell.setFullScreen(on)
	a.readerFull = on
}

func (a *app) leaveFullScreen() {
	if a.readerFull && a.shell.setFullScreen != nil {
		a.shell.setFullScreen(false)
	}
	a.readerFull = false
}

func (a *app) toggleMode() {
	if a.reader.mode == "strip" {
		a.setMode(a.reader.dir)
	} else {
		a.setMode("strip")
	}
}

func (a *app) flipDir() {
	switch a.reader.mode {
	case "rtl":
		a.setMode("ltr")
	case "ltr":
		a.setMode("rtl")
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
	r.reloading, r.notice = true, ""
	load, ctx := a.pageLoader(), a.sessionCtx
	disk, manga, total := a.pageDisk(), s.d.m.id, r.pages[r.index].total
	a.later(func() func() {
		list, err := load(ctx, s.id)
		if err == nil {
			a.pageCache.forget(disk, manga, s.id, max(total, len(list.paths)))
		}
		return func() {
			if a.reader != r {
				return
			}
			r.reloading = false
			if err != nil {
				r.notice = a.messages().ReaderReloadFailed(errorDetail(a.messages(), err))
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
			switch {
			case cur.step == at:
				r.index = lo + min(cur.num, len(add)-1)
			case r.index >= lo+n:
				r.index += len(add) - n
			}
			a.show(r.index)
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
	dialog := a.saveDialog()
	report := func(text string) func() { return a.readerReport(r, text) }
	a.later(func() func() {
		saved := 0
		for k, p := range ps {
			data, err := loads[k]()
			if err != nil {
				return report(m.ReaderPageFetchFailed(p.num+1, errorDetail(m, err)))
			}
			ext := imageExt(data)
			path, err := dialog(mygo.SaveDialogOptions{
				Title: m.ReaderSavePageTitle(p.num + 1), ButtonLabel: m.ReaderSave(),
				DefaultPath: safeFileName(names[k], m.ReaderPageFilenameFallback()) + ext,
				Filters:     []mygo.FileFilter{{Name: m.ReaderImageFiles(), Extensions: []string{strings.TrimPrefix(ext, ".")}}},
			})
			switch {
			case err != nil:
				return report(m.ReaderSaveDialogFailed())
			case path == "":
				continue
			}
			// Do not append an extension: doing so could overwrite a different file the dialog never asked about.
			if got := strings.ToLower(filepath.Ext(path)); got != ext && !(ext == ".jpg" && got == ".jpeg") {
				return report(m.ReaderSaveExtension(ext))
			}
			if err := os.WriteFile(path, data, 0o666); err != nil {
				return report(m.ReaderSaveWriteFailed(p.num + 1))
			}
			saved++
		}
		switch {
		case saved == 0:
			return nil
		case len(ps) > 1:
			return report(m.ReaderPagesSaved(saved))
		}
		return report(m.ReaderPageSaved())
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
	r := a.reader
	if r == nil {
		a.cfg.ReaderDouble = on
		a.saveConfig()
		return
	}
	before := r.layout
	r.twoUp = on
	a.keepLayout(before)
	a.syncLook()
	a.show(r.index)
}

func (a *app) setOffsetFirst(on bool) {
	a.cfg.ReaderOffset = onOff(on)
	a.saveConfig()
	if a.reader != nil {
		a.show(a.reader.index)
	}
}

func (a *app) setSplit(on bool) {
	a.cfg.ReaderSplit = on
	a.saveConfig()
	if r := a.reader; r != nil {
		a.showSpread(r.index, r.pin, 0) // Recompute dimensions and progress for the new spread.
	}
}

func (a *app) setGap(on bool) {
	r := a.reader
	if r == nil {
		a.cfg.ReaderGap = on
		a.saveConfig()
		return
	}
	before := r.layout
	r.gap = on
	a.keepLayout(before)
	a.syncLook()
}

func (a *app) setCrop(on bool) {
	a.cfg.ReaderCrop = on
	a.saveConfig()
	a.syncLook()
}

func (a *app) setEnhance(mode string) {
	if a.cfg.ReaderEnhance == enhanceSharpen {
		a.cfg.ReaderSharpen = true
	}
	switch mode {
	case enhanceSharpen:
		mode = enhanceLanczos
		a.cfg.ReaderSharpen = true
	case "ai_bw", "ai_color":
		mode = enhanceAI
	}
	mode = readerEnhances[pick(readerEnhances, mode)].value
	if mode == enhanceOff {
		a.cfg.ReaderEnhance = ""
	} else {
		a.cfg.ReaderEnhance = mode
	}
	a.saveConfig()
	a.syncReaderUpscale()
}

func (a *app) setSharpen(on bool) {
	if a.cfg.ReaderEnhance == enhanceSharpen {
		a.cfg.ReaderEnhance = enhanceLanczos
	}
	a.cfg.ReaderSharpen = on
	a.saveConfig()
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
	}
}

func (a *app) setFilters(bright, warm int, gray, invert bool) {
	a.cfg.ReaderBright, a.cfg.ReaderWarm, a.cfg.ReaderGray, a.cfg.ReaderInvert = bright, warm, gray, invert
	if bright >= 100 {
		a.cfg.ReaderBright = 0
	}
	a.syncLook()
	a.saveConfig()
}

func (a *app) syncLook() {
	r := a.reader
	if r == nil {
		return
	}
	r.bright, r.warm = float64(a.cfg.bright()), float64(a.cfg.ReaderWarm)
	wasPreview := r.previewing
	r.previewing = false
	if look := a.cfg.look(r.mode == "strip" && !r.gap); look != r.look {
		r.look = look
		r.lookRev++
		a.relookReaderUpscale()
		a.readerMoved()
	} else if wasPreview {
		// Reverting to the original slider value must still restore the pre-preview image.
		a.loadPages()
	}
}
