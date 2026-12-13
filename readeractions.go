package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/egoist/mygo"
)

// 阅读器偏好的改动都即刻存盘；阅读器开着时同步到它身上。

// 阅读方式、方向、拼版、缩放：阅读器开着时改这部作品的（见 keepLayout），设置页里改全局默认。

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

// 改了记不记、按不按设备记，开着的阅读器换成新规则下的阅读方式：
// 否则关掉记住后再改一项，会把这部作品的设置整个当成全局默认存下。
// 中途打开记住时用这次会话记着的作品设置，下次打开再向服务端核对。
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
		a.readerMoved() // 长条刚打开时要补接下一话
	}
}

// 长条滚动不经过 turn 的话界判断：关了自动进下一话时，已经接在后面的几话要摘掉，不然照样滚得进去。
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

// 屏幕常亮只在看得见的阅读器里、开关开着时生效：关窗默认缩到托盘，不能一直亮着。
func (a *app) syncAwake() {
	a.syncTouchBar()
	want := a.reader != nil && a.screen == screenReader && a.cfg.keepAwake() && !a.windowAway
	switch {
	case want && a.awakeRelease == nil && a.shell.keepAwake != nil:
		a.awakeRelease = a.shell.keepAwake()
	case !want && a.awakeRelease != nil:
		a.awakeRelease()
		a.awakeRelease = nil
	}
}

// 只记阅读器自己开的全屏，退出阅读器时还原。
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

// 双页时 B 是页码小的一页，Shift + B 是页码大的一页（同网页版）。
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

// 重新取这一话的页面列表和图片，停在原来那页。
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
				return // 途中换了话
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

// 原样存服务端（或本机副本）给的图，不重新编码。
// 原样存服务端（或本机副本）给的图，不重新编码；双页时这一屏两页逐页问存哪里（同网页版）。
func (a *app) savePage() {
	r := a.reader
	m := a.messages()
	var ps []page
	for _, i := range r.spread() {
		ps = append(ps, r.pages[i])
	}
	s, st, ctx, dialog := a.conn, a.offStore(), a.sessionCtx, a.saveDialog()
	names := make([]string, len(ps))
	ids := make([]int, len(ps))
	for k, p := range ps {
		at := r.stepOf(p)
		names[k] = m.ReaderSaveName(at.d.m.title, at.chapter().name, p.num+1)
		ids[k] = at.id
	}
	report := func(text string) func() {
		return func() {
			if a.reader == r {
				r.notice = text
			}
		}
	}
	a.later(func() func() {
		saved := 0
		for k, p := range ps {
			var data []byte
			var err error
			switch {
			case p.local:
				data, err = st.Page(ids[k], p.num)
			case s == nil:
				err = catalogError(locales.Messages.ReaderNotConnected)
			default:
				data, err = s.Fetch(ctx, p.path)
			}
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
			// 不替用户补扩展名：补了可能盖掉对话框没问过的同名文件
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

// 拼版、页面处理的设置。改了处理设置时已载入的页先照旧显示，后台按新设置重做，不再下载。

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
		a.showSpread(r.index, r.pin, 0) // 尺寸和进度都按新的这一屏重算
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
		a.syncReaderUpscale()
		a.readerMoved()
	} else if wasPreview {
		// 拖回原值也要换回预览前的图。
		a.loadPages()
	}
}
