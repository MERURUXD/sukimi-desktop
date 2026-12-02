package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"log"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	_ "golang.org/x/image/webp"
)

type upscaleInstallJob struct {
	done   int64
	total  int64
	cancel context.CancelFunc
}

type upscaleState struct {
	manager     *upscale.Manager
	managerRoot string
	autoManager bool

	cache       *upscale.Cache
	cacheRoot   string
	cacheServer string

	sched     *upscale.Scheduler
	runner    upscale.Runner // nil 时按已安装插件构造 MultiRunner；测试可注入替身
	ownRunner *upscale.MultiRunner
	gen       uint64 // 单调递增代数，避免退出重进阅读器时重置为 0 被调度器丢弃

	installed  map[upscale.EngineID]bool
	sizes      map[upscale.EngineID]int64
	installing map[upscale.EngineID]*upscaleInstallJob
	err        map[upscale.EngineID]string

	cacheBytes int64
	cacheKnown bool
}

func (a *app) upscalePluginRoot() string {
	if a.cacheRoot == "" {
		return ""
	}
	return filepath.Join(a.cacheRoot, "upscale-plugins")
}

func (a *app) upscaleCacheRoot() string {
	return a.cacheRoot
}

func (a *app) upscaleManager() *upscale.Manager {
	u := &a.upscale
	root := a.upscalePluginRoot()
	if u.manager == nil || (u.autoManager && u.managerRoot != root) {
		u.manager = upscale.NewManager(root)
		u.managerRoot = root
		u.autoManager = true
		u.installed = nil
		u.sizes = nil
		if root != "" {
			u.manager.SweepStale()
		}
	}
	return u.manager
}

func (a *app) upscaleCache() *upscale.Cache {
	u := &a.upscale
	root, server := a.upscaleCacheRoot(), a.serverInstance().Key()
	if root == "" || server == "" {
		u.cache = nil
		u.cacheRoot, u.cacheServer = "", ""
		return nil
	}
	if u.cache == nil || u.cacheRoot != root || u.cacheServer != server {
		u.cache = upscale.OpenCache(root, a.serverInstance())
		u.cacheRoot, u.cacheServer = root, server
		u.cacheKnown = false
	}
	return u.cache
}

func (a *app) upscaleScheduler() *upscale.Scheduler {
	u := &a.upscale
	if u.sched != nil {
		return u.sched
	}
	runner := u.runner
	if runner == nil {
		if u.ownRunner == nil {
			u.ownRunner = upscale.NewMultiRunner(a.upscaleManager(), upscale.GPUAuto)
		}
		runner = u.ownRunner
	}
	u.sched = upscale.NewScheduler(runner)
	return u.sched
}

func (a *app) stopUpscaleEngine(id upscale.EngineID) {
	if r := a.upscale.ownRunner; r != nil {
		r.StopEngine(id)
	}
	if s, ok := a.upscale.runner.(interface{ StopEngine(upscale.EngineID) }); ok {
		s.StopEngine(id)
	}
}

func (a *app) resetUpscaleSession() {
	u := &a.upscale
	u.cache = nil
	u.cacheRoot = ""
	u.cacheServer = ""
	u.cacheBytes = 0
	u.cacheKnown = false
}

func (a *app) closeUpscale() {
	u := &a.upscale
	for _, job := range u.installing {
		if job != nil && job.cancel != nil {
			job.cancel()
		}
	}
	u.installing = nil
	if u.sched != nil {
		u.sched.Close()
		u.sched = nil
	}
	if u.ownRunner != nil {
		u.ownRunner.Close()
		u.ownRunner = nil
	}
	if c, ok := u.runner.(interface{ Close() }); ok {
		c.Close()
	}
}

func (a *app) refreshUpscaleInstalled() map[upscale.EngineID]bool {
	mgr := a.upscaleManager()
	engines := mgr.Engines()
	installed := make(map[upscale.EngineID]bool, len(engines))
	sizes := make(map[upscale.EngineID]int64, len(engines))
	for _, spec := range engines {
		if inst, ok := mgr.Installed(spec.ID); ok {
			installed[spec.ID] = true
			sizes[spec.ID] = inst.SizeBytes
		}
	}
	a.upscale.installed = installed
	a.upscale.sizes = sizes
	return installed
}

func (a *app) upscaleInstalled() map[upscale.EngineID]bool {
	if a.upscale.installed == nil {
		return a.refreshUpscaleInstalled()
	}
	return a.upscale.installed
}

func (a *app) startEngineInstall(id upscale.EngineID) {
	mgr := a.upscaleManager()
	spec, ok := mgr.Lookup(id)
	if !ok {
		return
	}
	u := &a.upscale
	if u.installing != nil && u.installing[id] != nil {
		return
	}
	if u.installing == nil {
		u.installing = make(map[upscale.EngineID]*upscaleInstallJob)
	}
	if u.err != nil {
		delete(u.err, id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &upscaleInstallJob{total: spec.ArchiveBytes, cancel: cancel}
	u.installing[id] = job

	var lastAt time.Time
	var lastDone int64
	go func() {
		a.stopUpscaleEngine(id)
		err := mgr.Install(ctx, id, func(done, total int64) {
			now := time.Now()
			if done != total && lastDone != 0 && done-lastDone < 256<<10 && now.Sub(lastAt) < 80*time.Millisecond {
				return
			}
			lastDone, lastAt = done, now
			a.post(func() {
				if u.installing == nil || u.installing[id] != job {
					return
				}
				job.done = done
				if total > 0 {
					job.total = total
				}
			})
		})
		a.post(func() {
			if u.installing != nil && u.installing[id] == job {
				delete(u.installing, id)
			}
			a.refreshUpscaleInstalled()
			if err != nil && !errors.Is(err, context.Canceled) {
				if u.err == nil {
					u.err = make(map[upscale.EngineID]string)
				}
				u.err[id] = upscaleErrorMessage(a.messages(), err)
				return
			}
			if err == nil {
				a.syncReaderUpscale()
			}
		})
	}()
}

func (a *app) cancelEngineInstall(id upscale.EngineID) {
	u := &a.upscale
	if u.installing == nil {
		return
	}
	job := u.installing[id]
	if job == nil {
		return
	}
	if job.cancel != nil {
		job.cancel()
	}
	delete(u.installing, id)
}

func (a *app) uninstallEngine(id upscale.EngineID) {
	u := &a.upscale
	if u.err != nil {
		delete(u.err, id)
	}
	a.stopUpscaleEngine(id)
	if err := a.upscaleManager().Uninstall(id); err != nil {
		if u.err == nil {
			u.err = make(map[upscale.EngineID]string)
		}
		u.err[id] = upscaleErrorMessage(a.messages(), err)
	}
	a.refreshUpscaleInstalled()
	a.syncReaderUpscale()
}

func (a *app) refreshUpscaleCacheUsage() {
	cache := a.upscaleCache()
	if cache == nil {
		a.upscale.cacheBytes = 0
		a.upscale.cacheKnown = true
		return
	}
	a.upscale.cacheBytes = cache.Usage()
	a.upscale.cacheKnown = true
}

func (a *app) clearUpscaleCache() {
	cache := a.upscaleCache()
	if cache == nil {
		a.upscale.cacheBytes = 0
		a.upscale.cacheKnown = true
		return
	}
	if err := cache.Clear(); err != nil {
		a.fail(errorDetail(a.messages(), err))
		return
	}
	a.upscale.cacheBytes = 0
	a.upscale.cacheKnown = true
	a.syncReaderUpscale()
}

func pageTargetPxH(r *reader, i int, scale float32) int {
	if r == nil || r.viewW <= 0 || r.viewH <= 0 || i < 0 || i >= len(r.pages) {
		return 0
	}
	if scale <= 0 {
		scale = 1
	}
	p := r.pages[i]
	if r.mode == "strip" {
		dispW := r.viewW * float32(r.stripWidth) / 100
		if dispW <= 0 {
			dispW = r.viewW
		}
		dispH := r.viewH
		if p.aspect > 0 {
			aspect := p.aspect
			if r.splits(i) {
				aspect /= 2
			}
			dispH = dispW / aspect
		}
		return int(math.Round(float64(dispH * scale)))
	}
	var dispH float32
	if slices.Contains(r.spread(), i) {
		_, dispH = r.shownSize()
	} else if p.aspect > 0 {
		aspect := p.aspect
		if r.splits(i) {
			aspect /= 2
		}
		h := r.viewW / aspect
		switch {
		case r.fit == "height" || r.fit == "screen" && h > r.viewH:
			h = r.viewH
		case r.fit == "original" && p.width > 0:
			width := p.width
			if r.splits(i) {
				width /= 2
			}
			h = width / aspect
		}
		dispH = h
	} else {
		dispH = r.viewH
	}
	return int(math.Round(float64(dispH * scale)))
}

func pageUpscalePriority(r *reader, i int) int {
	cur := r.spread()
	if slices.Contains(cur, i) {
		return 0
	}
	d := i - r.index
	if d > 0 {
		return d
	}
	return len(r.pages) - d
}

func (p *page) clearUpscale() {
	p.upscaled = nil
	p.upscaleKey = ""
	p.upscaleDecision = upscale.Decision{}
	p.upscalePending = false
	p.upscaleDone = false
	p.upscaleErr = ""
	p.upscaleRev = 0
	p.upscalePriority = 0
	p.upscaleTargetH = 0
	p.upscaleLook = pageLook{}
}

func (a *app) resetReaderUpscale() {
	a.upscale.gen++
	if a.upscale.sched != nil {
		a.upscale.sched.Reset(a.upscale.gen)
	}
	if r := a.reader; r != nil {
		for i := range r.pages {
			r.pages[i].clearUpscale()
		}
	}
}

func (a *app) syncReaderUpscale() {
	r := a.reader
	if r == nil {
		return
	}
	a.upscale.gen++
	r.upscaleRev++
	if a.upscale.sched != nil {
		a.upscale.sched.Reset(a.upscale.gen)
	}
	for i := range r.pages {
		r.pages[i].clearUpscale()
	}
	if isAIEnhance(a.cfg.readerEnhance()) {
		a.scheduleReaderUpscale()
	}
}

func (a *app) scheduleReaderUpscale() {
	r := a.reader
	if r == nil || !isAIEnhance(a.cfg.readerEnhance()) {
		return
	}
	if r.upscaleRev == 0 {
		r.upscaleRev = 1
	}
	lo, hi := r.window()
	if a.upscale.sched != nil {
		keep := make(map[string]bool)
		for i := lo; i <= hi && i < len(r.pages); i++ {
			if i >= 0 && r.pages[i].upscaleKey != "" {
				keep[r.pages[i].upscaleKey] = true
			}
		}
		a.upscale.sched.Prune(func(k string) bool { return keep[k] })
	}

	mode := upscale.RouteMode(a.cfg.readerEnhance())
	installed := maps.Clone(a.upscaleInstalled())
	ovBW, ovColor := a.cfg.upscaleModelBW(), a.cfg.upscaleModelColor()
	look := r.look
	cache := a.upscaleCache()
	cacheRoot := a.upscaleCacheRoot()
	cacheLimit := a.cfg.upscaleCacheLimit()

	for i := lo; i <= hi && i < len(r.pages); i++ {
		if i < 0 {
			continue
		}
		p := &r.pages[i]
		if p.image == nil || len(p.data) == 0 || p.err != "" {
			continue
		}
		targetH := pageTargetPxH(r, i, a.scale)
		if p.upscaleRev == r.upscaleRev {
			if p.upscalePending && p.upscaleKey != "" && p.upscalePriority > 0 && pageUpscalePriority(r, i) == 0 && a.upscale.sched != nil {
				a.submitPageUpscaleJob(r, i, p.key(r.d), p.reload, r.upscaleRev, a.upscale.gen, p.upscaleDecision, p.upscaleKey, look, imageExt(p.data), p.data, cache, cacheRoot, cacheLimit)
			}
			// 自动模式下原图先前因「高分辨率仅用着色器」跳过时，若渲染目标变大（放大窗口或缩放），重新评估是否改走 AI。
			if p.upscaleDone && p.upscaleDecision.Kind == upscale.DecisionShader && p.upscaleDecision.Reason == upscale.ReasonHighRes &&
				mode == upscale.ModeAuto && targetH > p.upscaleTargetH {
				p.upscaleDone = false
			}
			if p.upscalePending || p.upscaleDone || p.upscaleErr != "" {
				continue
			}
		}
		p.upscalePending = true
		p.upscaleDone = false
		p.upscaleErr = ""
		p.upscaleRev = r.upscaleRev
		p.upscaleTargetH = targetH

		key := p.key(r.d)
		chID := r.d.chapters[p.ch].id
		pageNum := p.num
		reload := p.reload
		rev := r.upscaleRev
		gen := a.upscale.gen
		data := p.data
		bmpW, bmpH := p.image.Size()

		a.later(func() func() {
			prof := upscale.ImageProfile{Width: bmpW, Height: bmpH}
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				prof = upscale.Analyze(img)
			} else if bmpW <= 0 || bmpH <= 0 {
				dec := upscale.Decision{Kind: upscale.DecisionShader, Reason: upscale.ReasonInvalid}
				return func() {
					a.finishPageUpscaleDecision(r, key, reload, rev, dec)
				}
			}
			dec := upscale.Route(upscale.RouteRequest{
				Mode:          mode,
				Profile:       prof,
				TargetH:       targetH,
				OverrideBW:    ovBW,
				OverrideColor: ovColor,
				Installed:     installed,
			})
			if dec.Kind != upscale.DecisionAI {
				return func() {
					a.finishPageUpscaleDecision(r, key, reload, rev, dec)
				}
			}

			hash := sha256.Sum256(data)
			ckey := upscale.CacheKey(chID, pageNum, dec.Model, hash)
			if cache != nil {
				if cached, ok := cache.Get(ckey); ok {
					if shown, perr := processPage(cached, look); perr == nil && shown.bmp != nil {
						return func() {
							a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, look, shown, nil, false)
						}
					}
				}
			}

			ext := imageExt(data)
			return func() {
				k := slices.IndexFunc(r.pages, func(p page) bool { return p.key(r.d) == key })
				lo2, hi2 := r.window()
				if a.reader != r || k < 0 || k < lo2 || k > hi2 ||
					r.pages[k].reload != reload || r.pages[k].upscaleRev != rev ||
					a.upscale.gen != gen || look != r.look {
					if a.reader == r && k >= 0 && r.pages[k].upscaleRev == rev {
						r.pages[k].upscalePending = false
					}
					return
				}
				r.pages[k].upscaleDecision = dec
				r.pages[k].upscaleKey = ckey
				a.submitPageUpscaleJob(r, k, key, reload, rev, gen, dec, ckey, look, ext, data, cache, cacheRoot, cacheLimit)
			}
		})
	}
}

func (a *app) submitPageUpscaleJob(r *reader, k int, key any, reload int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, ext string, data []byte, cache *upscale.Cache, cacheRoot string, cacheLimit int64) {
	prio := pageUpscalePriority(r, k)
	r.pages[k].upscalePriority = prio
	sched := a.upscaleScheduler()
	sched.Submit(upscale.Job{
		Key:        ckey,
		Generation: gen,
		Priority:   prio,
		Model:      dec.Model,
		Ext:        ext,
		Data:       data,
		OnDone: func(out []byte, err error) {
			var shown shownPage
			if err == nil && len(out) == 0 {
				err = errors.New("empty upscaled image")
			}
			if err == nil {
				if cache != nil {
					if putErr := cache.Put(ckey, out); putErr == nil && cacheRoot != "" {
						upscale.Trim(cacheRoot, cacheLimit)
					}
				}
				shown, err = processPage(out, look)
				if err == nil && shown.bmp == nil {
					err = errors.New("empty upscaled image")
				}
			}
			a.post(func() {
				a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, look, shown, err, true)
			})
		},
	})
}

func (a *app) finishPageUpscaleDecision(r *reader, key any, reload int, rev uint64, dec upscale.Decision) {
	k := slices.IndexFunc(r.pages, func(p page) bool { return p.key(r.d) == key })
	if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev {
		return
	}
	p := &r.pages[k]
	p.upscaleDecision = dec
	p.upscalePending = false
	p.upscaleDone = true
	if dec.Kind == upscale.DecisionShader && dec.Reason == upscale.ReasonHighRes &&
		isAIEnhance(a.cfg.readerEnhance()) && pageTargetPxH(r, k, a.scale) > p.upscaleTargetH {
		a.scheduleReaderUpscale()
	}
}

func (a *app) finishPageUpscaleResult(r *reader, key any, reload int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, shown shownPage, err error, fromInference bool) {
	k := slices.IndexFunc(r.pages, func(p page) bool { return p.key(r.d) == key })
	if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev || a.upscale.gen != gen {
		return
	}
	p := &r.pages[k]
	p.upscaleDecision = dec
	p.upscaleKey = ckey
	p.upscalePending = false
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("页面超分失败：%v", err)
			p.upscaleErr = errorDetail(a.messages(), err)
		}
		return
	}
	if lo, hi := r.window(); k < lo || k > hi {
		return
	}
	p.upscaled = shown.bmp
	p.upscaleLook = look
	p.upscaleDone = true
	if fromInference {
		a.upscale.cacheKnown = false
	}
}

func upscaleErrorMessage(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, upscale.ErrNoDirectory):
		return m.SettingsUpscaleNoDirectory()
	case errors.Is(err, upscale.ErrChecksumMismatch):
		return m.SettingsUpscaleChecksumFailed()
	case errors.Is(err, upscale.ErrUnsafeArchive):
		return m.SettingsUpscaleUnsafeArchive()
	case errors.Is(err, upscale.ErrInstallBusy):
		return m.SettingsUpscaleBusy()
	default:
		return errorDetail(m, err)
	}
}
