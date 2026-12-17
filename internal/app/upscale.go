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
	runner    upscale.Runner // nil 时按已安装插件构造 ONNXRunner；测试可注入替身
	ownRunner *upscale.ONNXRunner
	gen       uint64 // 单调递增代数，避免退出重进阅读器时重置为 0 被调度器丢弃

	installed  map[upscale.EngineID]bool
	present    map[upscale.EngineID]bool
	sizes      map[upscale.EngineID]int64
	installing map[upscale.EngineID]*upscaleInstallJob
	removing   map[upscale.EngineID]bool // 卸载在后台进行，期间安装、卸载按钮都不可用
	err        map[upscale.EngineID]string

	// retiring 是已从界面摘下、正在后台关闭的调度器与执行器，关完时各自关闭。
	// 停子进程最长要等几秒，界面线程不能等；装卸插件前要等它们放开插件文件。
	retiring []chan struct{}
	// removals 是后台进行中的卸载，删完文件时各自关闭；退出前要等它们做完，免得卸载半途被丢下。
	removals []chan struct{}
	// unsaved 是放大完、还在写进缓存的结果（按缓存与缓存键）：写完之前改裁边或滤镜，就地重做，不再推理。
	// unsavedN 是每个键在写的份数。只在界面线程读写。
	// 键带着写入的那个缓存：换会话后旧会话迟到的回调只碰得到旧缓存名下的条目，新会话查不到也删不掉。
	unsaved  map[unsavedKey]image.Image
	unsavedN map[unsavedKey]int
	// saves 是写好的缓存份数，只增不减。后台查缓存未命中、回到界面线程之前若有写好的，
	// 那一份可能正是这一页，已从 unsaved 摘掉，要再查一次盘（见 lookupPageUpscale）。
	saves uint64

	cacheBytes    int64
	cacheKnown    bool
	cacheMeasured bool   // 当前缓存的占用已统计出来过；之前 cacheBytes 的 0 不是量出来的
	cacheSeq      uint64 // 每次统计、清空占一个序号，只认领最新一次的结果
	cacheClearing bool
	// cacheJobs 是后台进行中的裁剪与清空，做完时各自关闭；退出前要等它们，免得删到一半被丢下。
	cacheJobs []chan struct{}
	// cacheScans 记后台进行中的统计（包括先裁剪再统计的）。统计只读不写，退出不等它；
	// 测试收尾要等它走完，才能删缓存目录、换回统计的替身钩子。
	cacheScans sync.WaitGroup
	// trimMu 让设置里改上限引起的裁剪与清空一个接一个做；trimGen 是最新一次保存的上限的序号，
	// 排着队的裁剪轮到时已被更新的上限取代，就不再按旧上限删。
	trimMu   sync.Mutex
	trimGen  atomic.Uint64
	clearMu  sync.RWMutex
	clearGen atomic.Uint64
	// trimRetry 表示阅读器存页时没抢到 trimMu、补一次裁剪已排进界面线程还没开始走目录：
	// 再有存页抢不到锁就不必重复排。
	trimRetry atomic.Bool
}

type unsavedKey struct {
	cache *upscale.Cache
	key   string
}

// 缓存目录的统计、裁剪、清空都要走遍目录，只在后台调用；测试可换成慢的替身。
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

// upscaleStopper 返回在后台调用的停止函数：先等退役中的执行器关完，再停当前执行器的子进程。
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

// retireUpscale 取消在途安装，把调度器和执行器从界面状态摘下并在后台关闭，不等它们退出。
// 关闭后调度器不再回调；已在路上的结果由 finishPageUpscaleResult 按阅读器与代数丢弃。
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
		// 先撤销旧会话的排队和在途任务，避免后台 Close 开始前仍交付结果。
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

// waitUpscale 等后台关闭、卸载与缓存删除全部结束，只在退出时用：退出前要把子进程收掉，卸载也要做完。
// 退出流程等缓存删除做完才走到这里（见 finishQuit），界面线程不会在这里等磁盘。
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

// cacheJob 登记一项后台的缓存删除，返回删完时在后台调用的收尾。
// 收尾把 then（可为 nil）送回界面线程，不随会话作废：删除不分会话做完，退出也在等它。
// 退出时窗口先藏起来，等登记的删除都做完才收尾（见 quitPending、finishQuit），不在界面线程上干等。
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

// cacheJobsActive 报告还有没做完的后台缓存删除，只在界面线程调用。
func (a *app) cacheJobsActive() bool {
	a.dropCacheJobs()
	return len(a.upscale.cacheJobs) > 0
}

// dropCacheJobs 把已做完的从登记里摘掉，只在界面线程调用。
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
	if job := a.upscale.installing[id]; job != nil && job.cancel != nil {
		job.cancel()
		job.cancel = nil
	}
}

// uninstallEngine 在后台停子进程、删插件：停子进程最长要等几秒。
// 结果不随会话作废，插件目录不分服务端。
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
	// 阅读器立即停用 AI 超分，卸载完成后的回调再按新的安装情况重排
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
					u.err = make(map[upscale.EngineID]string)
				}
				u.err[id] = upscaleErrorMessage(a.messages(), err)
			}
			a.refreshUpscaleInstalled()
			a.syncReaderUpscale()
		})
	}()
}

// refreshUpscaleCacheUsage 在后台重新统计占用，统计期间沿用上次的数字。
func (a *app) refreshUpscaleCacheUsage() {
	a.scanUpscaleCache(nil)
}

// cacheDeleted 在界面线程上记下 root 下的缓存刚删过（server 为空时是所有服务端的）：
// 删完之前开始的统计可能数到了已删的文件，当前会话用的缓存目录在其中就作废这些统计、重新统计。
// 按目录比对而不是按缓存对象：退出登录后又登上同一台服务端，新会话用的还是这个目录。
// 返回当前会话的占用是否因此作废。
func (a *app) cacheDeleted(root, server string) bool {
	u := &a.upscale
	if u.cache == nil || u.cacheRoot != root || server != "" && u.cacheServer != server {
		return false
	}
	u.cacheSeq++
	u.cacheKnown = false
	return true
}

// scanUpscaleCache 在后台先跑 before（可为 nil，是对整个缓存根目录的裁剪），再统计当前服务端的占用。
// 期间换了缓存、清空或开了新的统计，这次的结果就作废。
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
			// 裁剪走遍所有服务端的缓存：裁剪做完前开始的统计（包括换了会话后新会话的）都可能数到已删的文件，
			// 一律作废。还是同一个缓存的话，下面这次统计在删完之后才数，认领它；换了会话就重新统计，
			// 不套用旧会话数出的字节数（下面的结果会随会话丢掉）。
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

// clearUpscaleCache 在后台删除当前服务端的派生缓存，删完再让开始清空时开着的阅读器重新取图。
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
		// 和设置里的裁剪排成一队：裁剪按走目录时数到的总量删，同时清空的话，
		// 已被清掉的文件删不成、总量不减，会接着把别的服务端的缓存多删掉。
		u.trimMu.Lock()
		u.clearMu.Lock()
		u.clearGen.Add(1)
		err := upscaleCacheClear(cache)
		u.clearMu.Unlock()
		u.trimMu.Unlock()
		// 收尾不随会话作废：期间退出登录又登上同一台服务端，新会话数的占用也可能是删完前数的
		finish(func() {
			same := u.cache == cache
			if same {
				u.cacheClearing = false
			}
			// 清空期间开始的统计可能只数到一半，一律作废
			if !a.cacheDeleted(root, server) || !same {
				return
			}
			if err != nil {
				a.fail(errorDetail(a.messages(), err))
				return
			}
			// 先显示为 0，但不当作量出来的定数：删完到这里之间阅读器可能已经存了新页，
			// 它交回时作废的占用又被这里盖回去的话，会一直显示 0、清空按钮也一直不可用。
			// cacheDeleted 已把占用标成待统计，设置页开着就马上重新统计，没开着等下次打开。
			u.cacheBytes, u.cacheMeasured = 0, true
			a.refreshStorageIfShown()
			// 清空期间新打开的阅读器取图时已经按当时的缓存来，不去重置它
			if r != nil && a.reader == r {
				a.syncReaderUpscale()
			}
		})
		return nil
	})
}

// setUpscaleCacheLimit 保存缓存上限，并在后台按新上限裁剪、重新统计。
func (a *app) setUpscaleCacheLimit(mb int) {
	a.cfg.UpscaleCacheLimitMB = mb
	a.saveConfig()
	a.trimUpscaleCache()
}

// retryUpscaleTrim 补做阅读器存页时没抢到锁的裁剪，只在界面线程调用：
// 正在做的裁剪或清空可能早已走过那页的目录，不补的话缓存会一直超过上限。
func (a *app) retryUpscaleTrim() {
	if a.quitting == quitDone || a.upscaleCacheRoot() == "" {
		a.upscale.trimRetry.Store(false)
		return
	}
	a.trimUpscaleCache()
}

// trimUpscaleCache 在后台按当前保存的上限裁剪，再重新统计。
func (a *app) trimUpscaleCache() {
	if root := a.upscaleCacheRoot(); root != "" {
		u := &a.upscale
		limit, gen := a.cfg.upscaleCacheLimit(), u.trimGen.Add(1)
		a.scanUpscaleCache(func() {
			u.trimMu.Lock()
			defer u.trimMu.Unlock()
			// 从这里起走目录，之后存的页都数得到，存页时抢不到锁要再排一次补裁剪
			u.trimRetry.Store(false)
			// 排队时又存了新上限：交给那一次按新上限裁，旧的、可能更小的上限不再删文件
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

// relookReaderUpscale 在裁边或滤镜改了时调用：超分输出与这些设置无关，在途和排队的推理照常跑完，
// 到了再按新设置处理；已经做好的位图烘入了旧设置，清掉后按新设置重做（磁盘缓存里有就不再推理）。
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
		// 刚放大完、缓存还没写好：按新样子重做手上的结果，不然缓存未命中又得推理一遍
		if out := a.upscale.unsavedOf(p.upscaleKey); out != nil && p.upscaleDone {
			a.relookUnsaved(r, i, out)
			continue
		}
		p.clearUpscale()
	}
	a.scheduleReaderUpscale()
}

// relookUnsaved 把第 i 页还没写进缓存的放大结果按当前裁边与滤镜重新处理。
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

// unsavedOf 返回当前缓存里键 key 还没写好的放大结果；别的缓存（旧会话）名下的不算。
func (u *upscaleState) unsavedOf(key string) image.Image {
	if u.cache == nil {
		return nil
	}
	return u.unsaved[unsavedKey{u.cache, key}]
}

// holdUnsaved 记下正在写进 cache 的放大结果；同一个键可能前后有两份在写，按次数配对。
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
	if r == nil || !isAIEnhance(a.cfg.readerEnhance()) {
		return
	}
	if r.upscaleRev == 0 {
		r.upscaleRev = 1
	}
	lo, hi := r.decodeWindow()
	lo, hi = max(0, lo), min(hi, len(r.pages)-1)
	if a.upscale.sched != nil {
		priorities := make(map[string]int)
		// 原图宽高陆续确定时双页拼版也会变化，此时可能还没有触发 readerMoved。
		first, last := r.shownRange()
		for i := range r.pages {
			p := &r.pages[i]
			if !p.upscalePending {
				continue
			}
			if i < lo || i > hi {
				p.clearUpscale()
				continue
			}
			if p.upscaleKey != "" {
				priorities[p.upscaleKey] = pageUpscalePriority(first, last, i)
			}
		}
		a.upscale.sched.SetWindow(priorities)
	}

	mode := upscale.RouteMode(a.cfg.readerEnhance())
	installed := maps.Clone(a.upscaleInstalled())
	if len(a.upscale.removing) > 0 {
		// 卸载进行中不派新推理：子进程停下、插件文件删完之前，不能再拉起执行器占住这些文件
		clear(installed)
	}
	model := a.cfg.upscaleModel()
	look := r.look
	cache := a.upscaleCache()
	cacheRoot := a.upscaleCacheRoot()
	cacheLimit := a.cfg.upscaleCacheLimit()

	for i := lo; i <= hi; i++ {
		p := &r.pages[i]
		if p.image == nil || len(p.data) == 0 || p.err != nil {
			continue
		}
		targetH := pageTargetPxH(r, i, a.scale)
		if p.upscaleRev == r.upscaleRev {
			// 自动模式下原图先前因「高分辨率仅用着色器」跳过时，若渲染目标变大（放大窗口或缩放），重新评估是否改走 AI。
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
			// 路由只需要原始尺寸。显示位图可能已裁边或转向，直接读图头，避免再次整页解码。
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

// lookupPageUpscale 在后台查磁盘缓存，返回回到界面线程后的处理：命中就用缓存，
// 未命中先看手上还没写好的结果，都没有才排推理。saves 是查盘之前界面线程上的 upscaleState.saves。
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
		// 不比 look：超分结果与裁边、滤镜无关，到了时按那时的设置处理（见 finishPageUpscaleResult）
		if a.reader != r || k < 0 || r.pages[k].reload != reload || r.pages[k].upscaleRev != rev || a.upscale.gen != gen {
			return
		}
		if lo, hi := r.decodeWindow(); k < lo || k > hi {
			r.pages[k].clearUpscale()
			return
		}
		r.pages[k].upscaleDecision = dec
		r.pages[k].upscaleKey = ckey
		// 同一键刚放大完、缓存还没写好（例如切走增强档又切回来）：用手上的结果重做，不再推理
		if out := a.upscale.unsavedOf(ckey); out != nil {
			a.relookUnsaved(r, k, out)
			return
		}
		// 查盘之后有缓存写好了：可能正是这一页，查盘时还没换名到位、现在已从 unsaved 摘掉。再查一次盘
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

// upscaleCacheGet 读磁盘缓存；测试可换成卡在查完之后的替身。
var upscaleCacheGet = (*upscale.Cache).Get

// upscalePutImage 把放大结果写进缓存；测试可换成慢的替身。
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
			// 先换上放大的页再写缓存：编码 PNG 要上百毫秒，不该让读者等。
			// out 与位图共用像素，编码只读不写。写完之前 unsaved 留着 out，这时改裁边或滤镜不用重新推理。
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
		isAIEnhance(a.cfg.readerEnhance()) && pageTargetPxH(r, k, a.scale) > p.upscaleTargetH {
		a.scheduleReaderUpscale()
	}
}

// redo 按给定样子重新处理超分输出：处理途中改了裁边或滤镜，就按新设置重做，不重新推理。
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
			log.Printf("页面超分失败：%v", err)
			p.upscaleErr = detailOf(err)
		}
		return
	}
	if lo, hi := r.decodeWindow(); k < lo || k > hi {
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
