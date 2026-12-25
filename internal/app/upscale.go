package app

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
	"sync"
	"sync/atomic"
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
	runner    upscale.Runner // A nil runner uses the installed plugins; tests can supply a substitute.
	ownRunner *upscale.ONNXRunner
	gen       uint64 // Keep the generation increasing across reader opens so the scheduler accepts new work.

	installed  map[upscale.EngineID]bool
	present    map[upscale.EngineID]bool
	sizes      map[upscale.EngineID]int64
	installing map[upscale.EngineID]*upscaleInstallJob
	removing   map[upscale.EngineID]bool // Disable both install and uninstall while a background uninstall is running.
	err        map[upscale.EngineID]error

	// retiring holds completion channels for detached schedulers and runners.
	// Stopping a worker can take seconds; wait for it to release plugin files off the UI thread.
	retiring []chan struct{}
	// removals holds completion channels for uninstalls; quit waits so file removal is not abandoned midway.
	removals []chan struct{}
	// unsaved keeps inference output until its cache write finishes, so crop and filter changes can reuse it.
	// unsavedN counts concurrent writes per key. Only the UI thread accesses either map.
	// Key by cache instance as well: a late callback from an old session must not find or remove new results.
	unsaved  map[unsavedKey]image.Image
	unsavedN map[unsavedKey]int
	// saves increases with each successful cache write. On a lookup miss, an intervening write
	// may have moved this result out of unsaved and onto disk (see lookupPageUpscale).
	saves uint64

	cacheBytes    int64
	cacheKnown    bool
	cacheMeasured bool   // Whether usage has been measured; cacheBytes is initially zero without a scan.
	cacheSeq      uint64 // Each scan or clear takes a sequence number; ignore outdated scan results.
	cacheClearing bool
	// cacheJobs holds completion channels for trims and clears; quit waits so deletion completes.
	cacheJobs []chan struct{}
	// cacheScans tracks usage scans, including those after a trim. Quit need not wait for the read-only scan;
	// test teardown waits before deleting the cache directory or restoring a scan hook.
	cacheScans sync.WaitGroup
	// trimMu serializes trims started by a limit change with clears. trimGen identifies the last saved limit;
	// a queued trim skips deletion if a newer limit has superseded it.
	trimMu   sync.Mutex
	trimGen  atomic.Uint64
	clearMu  sync.RWMutex
	clearGen atomic.Uint64
	// trimRetry means a save could not take trimMu and has posted a retry to the UI thread.
	// Do not post another retry until that trim starts its directory walk.
	trimRetry atomic.Bool
}

type unsavedKey struct {
	cache *upscale.Cache
	key   string
}

// Usage scans, trims, and clears walk the cache directory off the UI thread. Tests can inject slow hooks.
var (
	upscaleCacheUsage = (*upscale.Cache).Usage
	upscaleCacheClear = (*upscale.Cache).Clear
	upscaleCacheTrim  = upscale.Trim
)

func (a *app) upscalePluginRoot() string {
	if a.cacheRoot == "" {
		return ""
	}
	return filepath.Join(a.cacheRoot, "upscale-plugins")
}

func (a *app) upscaleCacheRoot() string {
	if a.cacheRoot != "" && a.cfg != nil && a.cfg.UpscaleDir != "" {
		return a.cfg.UpscaleDir
	}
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
		u.cacheKnown, u.cacheMeasured = false, false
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
			u.ownRunner = upscale.NewONNXRunner(a.upscaleManager(), upscale.GPUAuto)
		}
		runner = u.ownRunner
	}
	u.sched = upscale.NewScheduler(runner)
	return u.sched
}

// upscaleStopper returns background work that waits for retiring runners, then stops the current worker.
func (a *app) upscaleStopper(id upscale.EngineID) func() {
	own := a.upscale.ownRunner
	other, _ := a.upscale.runner.(interface{ StopEngine(upscale.EngineID) })
	retiring := slices.Clone(a.upscale.retiring)
	return func() {
		for _, done := range retiring {
			<-done
		}
		if own != nil {
			own.StopEngine(id)
		}
		if other != nil {
			other.StopEngine(id)
		}
	}
}

func (a *app) resetUpscaleSession() {
	u := &a.upscale
	u.cache = nil
	u.cacheRoot = ""
	u.cacheServer = ""
	u.cacheBytes = 0
	u.unsaved, u.unsavedN = nil, nil
	u.cacheKnown, u.cacheMeasured = false, false
	u.cacheSeq++
	u.cacheClearing = false
}

// retireUpscale cancels pending installs and detaches the scheduler and runner for background shutdown.
// Once Close returns there are no more scheduler callbacks. finishPageUpscaleResult drops already-posted stale results.
func (a *app) retireUpscale() {
	u := &a.upscale
	for _, job := range u.installing {
		if job != nil && job.cancel != nil {
			job.cancel()
		}
	}
	u.installing = nil
	sched, own := u.sched, u.ownRunner
	if sched != nil {
		// Cancel queued and in-flight work now; background Close may not have started yet.
		u.gen++
		sched.Reset(u.gen)
	}
	u.sched, u.ownRunner = nil, nil
	other, _ := u.runner.(interface{ Close() })
	u.retiring = slices.DeleteFunc(u.retiring, func(done chan struct{}) bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if sched == nil && own == nil && other == nil {
		return
	}
	done := make(chan struct{})
	u.retiring = append(u.retiring, done)
	go func() {
		defer close(done)
		if sched != nil {
			sched.Close()
		}
		if own != nil {
			own.Close()
		}
		if other != nil {
			other.Close()
		}
	}()
}

// waitUpscale joins background shutdown, uninstalls, and cache jobs on quit.
// finishQuit reaches this point only after cache deletions finish, so the UI thread does not wait on disk.
func (a *app) waitUpscale() {
	for _, done := range a.upscale.retiring {
		<-done
	}
	a.upscale.retiring = nil
	for _, done := range a.upscale.removals {
		<-done
	}
	a.upscale.removals = nil
	for _, done := range a.upscale.cacheJobs {
		<-done
	}
	a.upscale.cacheJobs = nil
}

// cacheJob tracks a cache deletion and returns its background completion function.
// Completion posts then, if non-nil, to the UI thread even after a session change; quit also waits for the deletion.
// Quit hides the windows and defers final cleanup until deletions finish (see quitPending and finishQuit).
func (a *app) cacheJob() func(then func()) {
	done := make(chan struct{})
	a.upscale.cacheJobs = append(a.upscale.cacheJobs, done)
	return func(then func()) {
		close(done)
		a.post(func() {
			a.dropCacheJobs()
			if then != nil {
				then()
			}
			a.finishMigrationQuit()
		})
	}
}

// cacheJobsActive reports whether deletions are still running. Call on the UI thread.
func (a *app) cacheJobsActive() bool {
	a.dropCacheJobs()
	return len(a.upscale.cacheJobs) > 0
}

// dropCacheJobs removes completed jobs from the UI thread's list.
func (a *app) dropCacheJobs() {
	a.upscale.cacheJobs = slices.DeleteFunc(a.upscale.cacheJobs, func(done chan struct{}) bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func (a *app) closeUpscale() {
	a.retireUpscale()
	a.waitUpscale()
}

func (a *app) refreshUpscaleInstalled() map[upscale.EngineID]bool {
	mgr := a.upscaleManager()
	engines := mgr.Engines()
	installed := make(map[upscale.EngineID]bool, len(engines))
	sizes := make(map[upscale.EngineID]int64, len(engines))
	present := make(map[upscale.EngineID]bool)
	for _, spec := range engines {
		if inst, ok := mgr.Installed(spec.ID); ok {
			installed[spec.ID] = true
			sizes[spec.ID] = inst.SizeBytes
			present[spec.ID] = true
		} else {
			present[spec.ID] = mgr.Present(spec.ID)
		}
	}
	a.upscale.installed = installed
	a.upscale.present = present
	a.upscale.sizes = sizes
	return installed
}

func (a *app) upscaleInstalled() map[upscale.EngineID]bool {
	if a.upscale.installed == nil {
		return a.refreshUpscaleInstalled()
	}
	return a.upscale.installed
}

func (a *app) upscaleDownloadSize(spec upscale.EngineSpec) int64 {
	installed := a.upscaleInstalled()
	var size int64
	if !installed[spec.ID] {
		size = spec.ArchiveBytes
	}
	if dep, ok := a.upscaleManager().Lookup(spec.RequiresEngine); ok && !installed[dep.ID] {
		size += dep.ArchiveBytes
	}
	return size
}

func (a *app) startEngineInstall(id upscale.EngineID) {
	mgr := a.upscaleManager()
	spec, ok := mgr.Lookup(id)
	if !ok {
		return
	}
	if len(a.upscale.installing) > 0 || len(a.upscale.removing) > 0 {
		return
	}
	u := &a.upscale
	if u.installing == nil {
		u.installing = make(map[upscale.EngineID]*upscaleInstallJob)
	}
	if u.err != nil {
		delete(u.err, id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &upscaleInstallJob{total: a.upscaleDownloadSize(spec), cancel: cancel}
	u.installing[id] = job

	var lastAt time.Time
	var lastDone int64
	stop := a.upscaleStopper(id)
	go func() {
		stop()
		defer cancel()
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
					u.err = make(map[upscale.EngineID]error)
				}
				u.err[id] = err
				return
			}
			if err == nil {
				a.syncReaderUpscale()
			}
		})
	}()
}

func (a *app) cancelEngineInstall(id upscale.EngineID) {
	if job := a.upscale.installing[id]; job != nil && job.cancel != nil {
		job.cancel()
		job.cancel = nil
	}
}

// uninstallEngine stops the worker before removing plugin files, off the UI thread.
// The result survives session changes because the plugin directory is shared across servers.
func (a *app) uninstallEngine(id upscale.EngineID) {
	u := &a.upscale
	if len(u.installing) > 0 || u.removing[id] {
		return
	}
	if u.err != nil {
		delete(u.err, id)
	}
	if u.removing == nil {
		u.removing = make(map[upscale.EngineID]bool)
	}
	u.removing[id] = true
	// Stop using AI upscaling now; replan for the installed plugins after the uninstall finishes.
	a.syncReaderUpscale()
	mgr := a.upscaleManager()
	stop := a.upscaleStopper(id)
	done := make(chan struct{})
	u.removals = append(slices.DeleteFunc(u.removals, func(c chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}), done)
	go func() {
		stop()
		err := mgr.Uninstall(id)
		close(done)
		a.post(func() {
			delete(u.removing, id)
			if err != nil {
				if u.err == nil {
					u.err = make(map[upscale.EngineID]error)
				}
				u.err[id] = err
			}
			a.refreshUpscaleInstalled()
			a.syncReaderUpscale()
		})
	}()
}

// refreshUpscaleCacheUsage measures usage in the background, leaving the previous reading visible meanwhile.
func (a *app) refreshUpscaleCacheUsage() {
	a.scanUpscaleCache(nil)
}

// cacheDeleted records a deletion under root on the UI thread. An empty server matches all servers.
// Invalidate any affected usage scan: it may have counted files the deletion has just removed.
// Match directories, not Cache objects; logging back into the same server can reopen the same directory.
// The return value reports whether the current session's usage was invalidated.
func (a *app) cacheDeleted(root, server string) bool {
	u := &a.upscale
	if u.cache == nil || u.cacheRoot != root || server != "" && u.cacheServer != server {
		return false
	}
	u.cacheSeq++
	u.cacheKnown = false
	return true
}

// scanUpscaleCache measures the current server's usage after an optional whole-root trim.
// Ignore the result if the cache changes, a clear runs, or a newer scan starts.
func (a *app) scanUpscaleCache(before func()) {
	u := &a.upscale
	cache, root := a.upscaleCache(), a.upscaleCacheRoot()
	u.cacheKnown = true
	u.cacheSeq++
	seq := u.cacheSeq
	if cache == nil {
		u.cacheBytes, u.cacheMeasured = 0, true
		if before == nil {
			return
		}
	}
	var finish func(then func())
	if before != nil {
		finish = a.cacheJob()
	}
	u.cacheScans.Add(1)
	a.later(func() func() {
		defer u.cacheScans.Done()
		if before != nil {
			before()
			// A trim spans all servers, so scans started before it finishes may count removed files,
			// even after a session switch. Use the scan below for the same cache because it runs after deletion;
			// an old session's result is discarded instead of applying its byte count to the new cache.
			finish(func() {
				if a.cacheDeleted(root, "") && u.cache == cache {
					seq = u.cacheSeq
					u.cacheKnown = true
				}
			})
		}
		if cache == nil {
			return nil
		}
		n := upscaleCacheUsage(cache)
		return func() {
			if u.cacheSeq == seq && u.cache == cache {
				u.cacheBytes, u.cacheMeasured = n, true
			}
		}
	})
}

// clearUpscaleCache deletes the current server's derived cache and refreshes the reader that was open when it began.
func (a *app) clearUpscaleCache() {
	u := &a.upscale
	cache := a.upscaleCache()
	if cache == nil {
		u.cacheBytes = 0
		u.cacheKnown = true
		return
	}
	if u.cacheClearing {
		return
	}
	u.cacheClearing = true
	root, server, r := u.cacheRoot, u.cacheServer, a.reader
	finish := a.cacheJob()
	a.later(func() func() {
		// Serialize with trims: if a clear deletes already-counted files, the trimmer cannot deduct them
		// after a failed removal and can delete too much from other servers.
		u.trimMu.Lock()
		u.clearMu.Lock()
		u.clearGen.Add(1)
		err := upscaleCacheClear(cache)
		u.clearMu.Unlock()
		u.trimMu.Unlock()
		// Keep the completion callback after logout; a new session for the same server may have scanned before deletion finished.
		finish(func() {
			same := u.cache == cache
			if same {
				u.cacheClearing = false
			}
			// Discard usage scans started during the clear; they may have seen a partial directory.
			if !a.cacheDeleted(root, server) || !same {
				return
			}
			if err != nil {
				a.fail(errorDetail(a.messages(), err))
				return
			}
			// Show zero provisionally; the reader might have saved a new page since deletion finished.
			// Overwriting that write's invalidation would leave zero and the disabled Clear button stuck.
			// cacheDeleted already marked usage stale. Refresh visible Settings now, or on its next open.
			u.cacheBytes, u.cacheMeasured = 0, true
			a.refreshStorageIfShown()
			// A reader opened during the clear has already looked up pages against the cache it saw. Leave it alone.
			if r != nil && a.reader == r {
				a.syncReaderUpscale()
			}
		})
		return nil
	})
}

// setUpscaleCacheLimit saves the limit, then trims and measures usage in the background.
func (a *app) setUpscaleCacheLimit(mb int) {
	a.cfg.UpscaleCacheLimitMB = mb
	a.saveConfig()
	a.trimUpscaleCache()
}

// retryUpscaleTrim runs on the UI thread after a save could not take the trim lock.
// A trim or clear may already have walked that page's directory; try again so the cache does not stay over its limit.
func (a *app) retryUpscaleTrim() {
	if a.quitting == quitDone || a.upscaleCacheRoot() == "" {
		a.upscale.trimRetry.Store(false)
		return
	}
	a.trimUpscaleCache()
}

// trimUpscaleCache trims to the current saved limit in the background, then measures usage.
func (a *app) trimUpscaleCache() {
	if root := a.upscaleCacheRoot(); root != "" {
		u := &a.upscale
		limit, gen := a.cfg.upscaleCacheLimit(), u.trimGen.Add(1)
		a.scanUpscaleCache(func() {
			u.trimMu.Lock()
			defer u.trimMu.Unlock()
			// The walk is about to start. Coalesce retries until then, but allow a save during the walk to request another trim.
			u.trimRetry.Store(false)
			// If the limit changed while waiting, let the newer run trim; the stale, possibly lower limit must not delete files.
			if u.trimGen.Load() != gen {
				return
			}
			upscaleCacheTrim(root, limit)
		})
	}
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

func pageUpscalePriority(first, last, i int) int {
	switch {
	case i > last:
		return i - last
	case i < first:
		return decodeAhead + first - i
	default:
		return 0
	}
}

func (p *page) clearUpscale() {
	p.upscaled = nil
	p.upscaleKey = ""
	p.upscaleDecision = upscale.Decision{}
	p.upscalePending = false
	p.upscaleDone = false
	p.upscaleErr = nil
	p.upscaleRev = 0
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
		for _, e := range r.stitched {
			e.clearUpscale()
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
	for _, e := range r.stitched {
		e.clearUpscale()
	}
	if isAIEnhance(a.rc().readerEnhance()) {
		a.scheduleReaderUpscale()
	}
}

// relookReaderUpscale leaves queued and in-flight inference alone: crop and filter settings don't change its output.
// Reprocess arrived results with the new settings and discard old display bitmaps. Reuse disk results when available.
func (a *app) relookReaderUpscale() {
	r := a.reader
	if r == nil {
		return
	}
	for i := range r.pages {
		p := &r.pages[i]
		if p.upscalePending {
			continue
		}
		// Reprocess the output still in memory so that an in-flight cache write doesn't force another inference.
		if out := a.upscale.unsavedOf(p.upscaleKey); out != nil && p.upscaleDone {
			a.relookUnsaved(r, i, out)
			continue
		}
		p.clearUpscale()
	}
	for sk, e := range r.stitched {
		if e.upscalePending {
			continue
		}
		if out := a.upscale.unsavedOf(e.upscaleKey); out != nil && e.upscaleDone {
			a.relookUnsavedStitched(r, sk, e.reload1, e.reload2, out)
			continue
		}
		e.clearUpscale()
	}
	a.scheduleReaderUpscale()
}

// relookUnsaved applies the current crop and filters to page i without waiting for its cache write.
func (a *app) relookUnsaved(r *reader, i int, out image.Image) {
	p := &r.pages[i]
	p.upscalePending = true
	key, reload, rev, gen, dec, ckey, look := r.key(*p), p.reload, p.upscaleRev, a.upscale.gen, p.upscaleDecision, p.upscaleKey, r.look
	redo := func(l pageLook) (shownPage, error) { return processImage(out, l), nil }
	a.later(func() func() {
		shown, err := redo(look)
		return func() {
			a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, look, shown, err, redo)
		}
	})
}

// unsavedOf returns pending output for key only from the current cache; old sessions' writes do not qualify.
func (u *upscaleState) unsavedOf(key string) image.Image {
	if u.cache == nil {
		return nil
	}
	return u.unsaved[unsavedKey{u.cache, key}]
}

// holdUnsaved retains output while cache writes run; count writes because the same key can be in flight twice.
func (u *upscaleState) holdUnsaved(cache *upscale.Cache, ckey string, out image.Image) {
	if u.unsaved == nil {
		u.unsaved = make(map[unsavedKey]image.Image)
		u.unsavedN = make(map[unsavedKey]int)
	}
	key := unsavedKey{cache, ckey}
	u.unsaved[key] = out
	u.unsavedN[key]++
}

func (u *upscaleState) dropUnsaved(cache *upscale.Cache, ckey string) {
	key := unsavedKey{cache, ckey}
	if u.unsavedN[key] <= 1 {
		delete(u.unsaved, key)
		delete(u.unsavedN, key)
		return
	}
	u.unsavedN[key]--
}

func (a *app) scheduleReaderUpscale() {
	r := a.reader
	if r == nil || !isAIEnhance(a.rc().readerEnhance()) {
		return
	}
	if r.upscaleRev == 0 {
		r.upscaleRev = 1
	}
	lo, hi := r.upscaleWindow()
	lo, hi = max(0, lo), min(hi, len(r.pages)-1)
	var priorities map[string]int
	if a.upscale.sched != nil {
		priorities = make(map[string]int)
	}

	mode := upscale.RouteMode(a.rc().readerEnhance())
	installed := maps.Clone(a.upscaleInstalled())
	if len(a.upscale.removing) > 0 {
		// Do not restart inference and take new plugin file handles while uninstall is stopping the worker and removing files.
		clear(installed)
	}
	model := a.cfg.upscaleModel()
	look := r.look
	cache := a.upscaleCache()
	cacheRoot := a.upscaleCacheRoot()
	cacheLimit := a.cfg.upscaleCacheLimit()

	// Schedule Route A unified upscaling for confirmed stitched spreads first, then skip those halves below.
	stitchedPages := a.scheduleStitchedUpscale(lo, hi, priorities, mode, installed, model, look, cache, cacheRoot, cacheLimit)
	if a.upscale.sched != nil {
		// As page dimensions arrive, spread layout may change without a readerMoved notification.
		first, last := r.shownRange()
		for i := range r.pages {
			p := &r.pages[i]
			if !p.upscalePending {
				continue
			}
			if i < lo || i > hi || stitchedPages[i] {
				p.clearUpscale()
				continue
			}
			if p.upscaleKey != "" {
				priorities[p.upscaleKey] = pageUpscalePriority(first, last, i)
			}
		}
		a.upscale.sched.SetWindow(priorities)
	}

	for i := lo; i <= hi; i++ {
		if stitchedPages[i] {
			continue
		}
		p := &r.pages[i]
		if p.image == nil || len(p.data) == 0 || p.err != nil {
			continue
		}
		targetH := pageTargetPxH(r, i, a.scale)
		if p.upscaleRev == r.upscaleRev {
			// In Auto mode, reconsider a high-resolution shader result if the target grows after a resize or zoom.
			if p.upscaleDone && p.upscaleDecision.Kind == upscale.DecisionShader && p.upscaleDecision.Reason == upscale.ReasonHighRes &&
				mode == upscale.ModeAuto && targetH > p.upscaleTargetH {
				p.upscaleDone = false
			}
			if p.upscalePending || p.upscaleDone || p.upscaleErr != nil {
				continue
			}
		}
		p.upscalePending = true
		p.upscaleDone = false
		p.upscaleErr = nil
		p.upscaleRev = r.upscaleRev
		p.upscaleTargetH = targetH

		key := r.key(*p)
		chID := r.stepOf(*p).id
		pageNum := p.num
		reload := p.reload
		rev := r.upscaleRev
		gen := a.upscale.gen
		saves := a.upscale.saves
		data := p.data
		bmpW, bmpH := p.image.Size()

		a.later(func() func() {
			prof := upscale.ImageProfile{Width: bmpW, Height: bmpH}
			// Read original dimensions from the header: the bitmap may be cropped or rotated, and routing needs no full decode.
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
				prof.Width, prof.Height = cfg.Width, cfg.Height
			}
			dec := upscale.Route(upscale.RouteRequest{
				Mode:      mode,
				Profile:   prof,
				TargetH:   targetH,
				Model:     model,
				Installed: installed,
			})
			if dec.Kind != upscale.DecisionAI {
				return func() {
					a.finishPageUpscaleDecision(r, key, reload, rev, dec)
				}
			}

			hash := sha256.Sum256(data)
			ckey := upscale.CacheKeyForModel(chID, pageNum, dec.Model, hash, installed)
			return a.lookupPageUpscale(r, key, reload, rev, gen, dec, ckey, look, imageExt(data), data, cache, cacheRoot, cacheLimit, saves)
		})
	}
}

// lookupPageUpscale checks disk off the UI thread and returns a UI callback. On a miss, reuse pending output
// before queuing inference. saves is the UI thread's successful-write count from before the disk lookup.
func (a *app) lookupPageUpscale(r *reader, key pageKey, reload int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, ext string, data []byte, cache *upscale.Cache, cacheRoot string, cacheLimit int64, saves uint64) func() {
	if cache != nil {
		if cached, ok := upscaleCacheGet(cache, ckey); ok {
			if shown, perr := processPage(cached, look); perr == nil && shown.bmp != nil {
				return func() {
					a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, look, shown, nil, func(l pageLook) (shownPage, error) { return processPage(cached, l) })
				}
			}
		}
	}
	return func() {
		k := r.find(key)
		// Ignore changes to look here; finishPageUpscaleResult applies the current crop and filters without new inference.
		if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev || a.upscale.gen != gen {
			return
		}
		if lo, hi := r.upscaleWindow(); k < lo || k > hi {
			r.pages[k].clearUpscale()
			return
		}
		r.pages[k].upscaleDecision = dec
		r.pages[k].upscaleKey = ckey
		// Reuse output still being written, for example after switching away and back to the enhancement mode.
		if out := a.upscale.unsavedOf(ckey); out != nil {
			a.relookUnsaved(r, k, out)
			return
		}
		// A write may have committed this result to disk and removed it from unsaved since the miss. Look again.
		if cache != nil && a.upscale.saves != saves {
			saves, look := a.upscale.saves, r.look
			a.later(func() func() {
				return a.lookupPageUpscale(r, key, reload, rev, gen, dec, ckey, look, ext, data, cache, cacheRoot, cacheLimit, saves)
			})
			return
		}
		a.submitPageUpscaleJob(r, k, key, reload, rev, gen, dec, ckey, r.look, ext, data, cache, cacheRoot, cacheLimit)
	}
}

// upscaleCacheGet reads from disk; tests can pause the lookup before it returns.
var upscaleCacheGet = (*upscale.Cache).Get

// upscalePutImage stores inference output; tests can inject a slow write.
var upscalePutImage = (*upscale.Cache).PutImage

func (a *app) submitPageUpscaleJob(r *reader, k int, key pageKey, reload int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, ext string, data []byte, cache *upscale.Cache, cacheRoot string, cacheLimit int64) {
	first, last := r.shownRange()
	clearGen := a.upscale.clearGen.Load()
	trimMu, trimRetry := &a.upscale.trimMu, &a.upscale.trimRetry
	a.upscaleScheduler().Submit(upscale.Job{
		Key:        ckey,
		Generation: gen,
		Priority:   pageUpscalePriority(first, last, k),
		Model:      dec.Model,
		Ext:        ext,
		Data:       data,
		OnDone: func(out image.Image, err error) {
			var shown shownPage
			if err == nil && out.Bounds().Empty() {
				err = errors.New("empty upscaled image")
			}
			if err == nil {
				shown = processImage(out, look)
			}
			saving := err == nil && cache != nil
			a.post(func() {
				if saving {
					a.upscale.holdUnsaved(cache, ckey, out)
				}
				a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, look, shown, err, func(l pageLook) (shownPage, error) { return processImage(out, l), nil })
			})
			// Show the upscaled page before encoding it to PNG, which can take hundreds of milliseconds.
			// Encoding reads pixels shared with the bitmap; retain out in unsaved so crop or filter changes need no new inference.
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

func (a *app) finishPageUpscaleDecision(r *reader, key pageKey, reload int, rev uint64, dec upscale.Decision) {
	k := r.find(key)
	if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev {
		return
	}
	p := &r.pages[k]
	p.upscaleDecision = dec
	p.upscalePending = false
	p.upscaleDone = true
	if dec.Kind == upscale.DecisionShader && dec.Reason == upscale.ReasonHighRes &&
		isAIEnhance(a.rc().readerEnhance()) && pageTargetPxH(r, k, a.scale) > p.upscaleTargetH {
		a.scheduleReaderUpscale()
	}
}

// redo reapplies crop and filters to the same output if settings change during processing.
func (a *app) finishPageUpscaleResult(r *reader, key pageKey, reload int, rev, gen uint64, dec upscale.Decision, ckey string, look pageLook, shown shownPage, err error, redo func(pageLook) (shownPage, error)) {
	k := r.find(key)
	if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev || a.upscale.gen != gen {
		return
	}
	p := &r.pages[k]
	p.upscaleDecision = dec
	p.upscaleKey = ckey
	p.upscalePending = false
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("Could not upscale the page: %v", err)
			p.upscaleErr = detailOf(err)
		}
		return
	}
	if lo, hi := r.upscaleWindow(); k < lo || k > hi {
		return
	}
	if look != r.look && redo != nil {
		p.upscalePending = true
		now := r.look
		a.later(func() func() {
			shown, err := redo(now)
			if err == nil && shown.bmp == nil {
				err = errors.New("empty upscaled image")
			}
			return func() {
				a.finishPageUpscaleResult(r, key, reload, rev, gen, dec, ckey, now, shown, err, redo)
			}
		})
		return
	}
	p.upscaled = shown.bmp
	p.upscaleLook = look
	p.upscaleDone = true
}

func upscaleErrorMessage(m locales.Messages, err error) string {
	switch {
	case err == nil:
		return ""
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
