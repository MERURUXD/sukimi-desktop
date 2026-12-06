package main

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 批量迁移：把书库里一个图源的漫画一部部迁到另一个图源。每部按书名在目标图源里搜，
// 书名对得上且只有一个的自动选上，其余由用户选或跳过；用户确认后逐部走单部迁移的同一套执行。
// 有已读或书签的话在目标上按话号对不上时，那一部保留旧条目，免得移出后丢了这些记录。

type batchPhase uint8

const (
	batchChoose  batchPhase = iota // 选目标图源
	batchMatch                     // 搜索、核对
	batchRunning                   // 迁移中
	batchDone
)

type batchItemState uint8

const (
	batchSearching batchItemState = iota
	batchSearchFailed
	batchReady   // 搜完了；to 为空即没选上
	batchSkipped // 用户选了不迁
	batchQueued
	batchMigrating
	batchMigrated
	batchKept // 迁好了，但有对不上的已读或书签，旧条目留着
	batchFailed
	batchUnconfirmed // 迁好了但结果没读全；再迁只重读
)

type batchItem struct {
	from    *manga
	hits    []*manga
	inLib   map[int]bool
	to      *manga
	state   batchItemState
	err     migrationText
	picking bool // 展开候选
	// retryAt 非零：搜索被图源限流，到这个时刻自动重搜
	retryAt time.Time
	lost    int // 对不上话号的已读、书签数；大于零时保留了旧条目
	// mig 是这一部迁过之后的状态（恢复、警告、没读全的结果），与单部迁移同一套；还没迁过为空
	mig *migrationState
}

// pinned 是这一部有没收尾的迁移（旧条目移出待确认或待清理、结果没读全）：目标定死，再迁接着收尾。
func (it *batchItem) pinned() bool {
	m := it.mig
	return m != nil && (m.sourceRemoved || m.removeAttempted || len(m.cleanupKeys) > 0 || m.refreshError != nil)
}

func (it *batchItem) runnable() bool {
	return it.to != nil && (it.state == batchReady || it.state == batchFailed || it.state == batchUnconfirmed)
}

type batchMigration struct {
	open bool
	// keep：迁移中关掉了面板，迁完也留着结果，等用户从设置里再打开
	keep             bool
	fromID, fromName string
	target           string // 目标图源 ID
	targets          []source
	srcState         loadState
	items            []*batchItem
	phase            batchPhase
	removeOld        bool
	stopping         bool
	problem          migrationText
	// stop 让迁移在这一部迁完后停下；不取消 ctx，免得一部迁到一半被打断
	stop atomic.Bool

	ctx    context.Context
	cancel context.CancelFunc
	// slots 容量 1：各部的搜索都打到同一个目标图源，并发搜容易被源站限流，逐部串行。
	// 换目标图源时沿用同一份，被取消的旧请求退出前仍占着它。
	slots chan struct{}
}

// 搜索被限流时，占着 slots 等一阵再搜同一部，整批跟着停下；图源没说等多久就等 batchThrottleWait。
// 同一部连着被限流 batchThrottleTries 次才算失败。
var batchThrottleWait = 2 * time.Minute

const batchThrottleTries = 5

// busy 是这一批还在后台做事（搜索或迁移）：关掉面板也留着，别的图源先不能开。
func (b *batchMigration) busy() bool { return b != nil && (b.running() || b.searching()) }

func (b *batchMigration) running() bool { return b != nil && b.phase == batchRunning }

// owns 是这一批还没迁完的各部（新旧两头）：排着队的也算，免得轮到之前别处写了它、迁移读不到。
func (b *batchMigration) owns(id int) bool {
	if !b.running() {
		return false
	}
	for _, it := range b.items {
		if (it.state == batchQueued || it.state == batchMigrating) && (it.from.id == id || it.to != nil && it.to.id == id) {
			return true
		}
	}
	return false
}

func (b *batchMigration) chosen() int {
	n := 0
	for _, it := range b.items {
		if it.runnable() {
			n++
		}
	}
	return n
}

// needsChoice 是搜到几个结果、还没选上的一部：列在最前，等用户挑。
func (b *batchMigration) needsChoice(it *batchItem) bool {
	return (b.phase == batchMatch || b.phase == batchDone) && it.state == batchReady && it.to == nil && len(it.hits) > 0 && !it.pinned()
}

// grouped 把待选的各部排在前面，各组内仍按书名。
func (b *batchMigration) grouped() (pick, rest []*batchItem) {
	for _, it := range b.items {
		if b.needsChoice(it) {
			pick = append(pick, it)
		} else {
			rest = append(rest, it)
		}
	}
	return pick, rest
}

func (b *batchMigration) searching() bool {
	return slices.ContainsFunc(b.items, func(it *batchItem) bool { return it.state == batchSearching })
}

// librarySources 是书库里各图源和各有几部，图源没装的也列（名字是服务端记着的）。
type librarySource struct {
	id, name string
	count    int
}

func (a *app) librarySources() []librarySource {
	var out []librarySource
	for _, m := range a.mangas {
		if m.source == "" {
			continue
		}
		i := slices.IndexFunc(out, func(s librarySource) bool { return s.id == m.source })
		if i < 0 {
			out = append(out, librarySource{id: m.source, name: m.sourceName})
			i = len(out) - 1
		}
		out[i].count++
		if out[i].name == "" {
			out[i].name = m.sourceName
		}
	}
	slices.SortStableFunc(out, func(x, y librarySource) int { return y.count - x.count })
	return out
}

func (a *app) openBatchMigration(src librarySource) {
	if b := a.batchMig; b != nil && b.fromID == src.id && (b.running() || b.keep) {
		b.open, b.keep = true, false
		return
	}
	if a.conn == nil || a.batchMig.busy() {
		return
	}
	a.closeBatchMigration()
	ctx, cancel := context.WithCancel(a.sessionCtx)
	b := &batchMigration{open: true, fromID: src.id, fromName: src.name, removeOld: true,
		srcState: loadState{loading: true}, ctx: ctx, cancel: cancel, slots: make(chan struct{}, 1)}
	for _, m := range a.mangas {
		if m.source == src.id {
			b.items = append(b.items, &batchItem{from: m, state: batchReady})
		}
	}
	slices.SortStableFunc(b.items, func(x, y *batchItem) int { return strings.Compare(x.from.title, y.from.title) })
	a.batchMig = b
	s := a.conn
	a.later(func() func() {
		r, err := s.Sources(ctx)
		return func() {
			if a.batchMig != b || ctx.Err() != nil {
				return
			}
			if err != nil {
				b.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
				return
			}
			b.srcState = loadState{loaded: true}
			for _, src := range sourcesOf(r) {
				if src.id != b.fromID {
					b.targets = append(b.targets, src)
				}
			}
		}
	})
}

func (a *app) closeBatchMigration() {
	b := a.batchMig
	if b == nil {
		return
	}
	if b.busy() {
		b.open, b.keep = false, true
		return
	}
	b.cancel()
	a.batchMig = nil
}

// matchBatch 在目标图源里按书名搜每一部。换目标图源时重来，之前的选择作废；
// 迁好了的和没收尾的（目标定死）不动。
func (a *app) matchBatch(target string) {
	b := a.batchMig
	if b == nil || b.running() || target == "" || target == b.fromID {
		return
	}
	b.cancel()
	b.ctx, b.cancel = context.WithCancel(a.sessionCtx)
	b.target, b.phase, b.problem = target, batchMatch, nil
	for _, it := range b.items {
		if it.pinned() || it.state == batchMigrated || it.state == batchKept {
			continue
		}
		*it = batchItem{from: it.from}
		a.searchBatchItem(b, it)
	}
}

func (a *app) searchBatchItem(b *batchMigration, it *batchItem) {
	it.state, it.err, it.hits, it.inLib, it.to, it.retryAt = batchSearching, nil, nil, nil, nil, time.Time{}
	sess, ctx, slots, target := a.conn, b.ctx, b.slots, b.target
	name := ""
	if i := slices.IndexFunc(b.targets, func(s source) bool { return s.id == target }); i >= 0 {
		name = b.targets[i].name
	}
	q, timeout := it.from.title, searchWaitFor
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		// 停止时让出的空位和 ctx 结束同时就绪，select 随机选，可能先拿到空位
		if ctx.Err() != nil {
			return nil
		}
		var r backend.Page[backend.Manga]
		var err error
		for try := 1; ; try++ {
			reqCtx, cancel := context.WithTimeout(ctx, timeout)
			r, err = sess.Browse(reqCtx, backend.BrowseQuery{Source: target, Listing: backend.Search, Query: q})
			cancel()
			after, throttled := backend.Throttled(err)
			if !throttled || try == batchThrottleTries {
				break
			}
			wait := batchThrottleWait
			if after > 0 {
				wait = after + 2*time.Second
			}
			at := time.Now().Add(wait)
			a.post(func() {
				if a.batchMig == b && ctx.Err() == nil {
					it.retryAt = at
				}
			})
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil
			}
			a.post(func() {
				if a.batchMig == b && ctx.Err() == nil {
					it.retryAt = time.Time{}
				}
			})
		}
		return func() {
			if a.batchMig != b || ctx.Err() != nil {
				return
			}
			it.retryAt = time.Time{}
			defer a.batchSearchSettled(b)
			if err != nil {
				it.state = batchSearchFailed
				if ctxTimedOut(err) {
					it.err = func(m locales.Messages) string { return m.MigrationSearchTimeout(int(timeout.Seconds())) }
				} else {
					it.err = func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, err)) }
				}
				return
			}
			it.state, it.inLib = batchReady, map[int]bool{}
			key := titleKey(it.from.title)
			var same []*manga
			for _, n := range r.Items {
				if n.ID == it.from.id {
					continue
				}
				m := &manga{id: n.ID, title: n.Title, path: n.Cover, search: strings.ToLower(n.Title),
					status: n.Status, source: target, sourceName: name}
				it.hits = append(it.hits, m)
				it.inLib[n.ID] = n.InLibrary
				if key != "" && titleKey(n.Title) == key {
					same = append(same, m)
				}
			}
			// 还有下一页时同名的可能不止这一个，交给用户选
			if len(same) == 1 && r.Next == "" {
				it.to = same[0]
			}
		}
	})
}

// stopBatchSearch 停下还没搜完的各部，留作搜索失败，可逐部重试。
func (a *app) stopBatchSearch() {
	b := a.batchMig
	if b == nil || b.running() || !b.searching() {
		return
	}
	b.cancel()
	b.ctx, b.cancel = context.WithCancel(a.sessionCtx)
	for _, it := range b.items {
		if it.state == batchSearching {
			it.state, it.err, it.retryAt = batchSearchFailed, locales.Messages.MigrationBatchSearchStopped, time.Time{}
		}
	}
}

// batchSearchSettled 在面板关着时搜完最后一部，提示回来核对。
func (a *app) batchSearchSettled(b *batchMigration) {
	if !b.open && !b.searching() {
		a.say(a.messages().MigrationBatchSearchDone(b.fromName))
	}
}

func (a *app) pickBatchTarget(it *batchItem, to *manga) {
	if b := a.batchMig; b == nil || b.running() || !slices.Contains(b.items, it) || it.pinned() {
		return
	}
	it.to, it.picking = to, false
	it.state, it.err = batchReady, nil
	if to == nil {
		it.state = batchSkipped
	}
}

// batchJob 是开始时在界面线程上取的一部：m 是它迁移状态的副本，迁的时候读出的恢复结论写在副本上。
type batchJob struct {
	it *batchItem
	m  migrationState
	// to 是这一部的目标图源：定死的那部可能与整批现在选的不同
	to string
	// 排着队没轮到就停了的，回到排队前的状态
	state batchItemState
	err   migrationText
}

// runBatchJob 迁一部。迁好了只是结果没读全（unconfirmed）或移出没确认的，先像单部迁移的重读那样只读一次：
// 迁好了的读全就到此为止；确认移出了只做清理；没移出就整部重迁；仍读不出照旧失败。
// 迁失败过的（结果也可能没读全）照常整部重迁，失败的那一步要重做。preview 是迁之前读两边就失败了。
func runBatchJob(ctx context.Context, s backend.Conn, m *migrationState, unconfirmed, removeOld bool, lost int) (result migrationResult, _ int, preview error) {
	pair := m.pair
	if unconfirmed || m.removeAttempted {
		result = migrationResult{plannedRead: m.pendingRead, plannedBookmarks: m.pendingBookmarks, removeAttempted: m.removeAttempted}
		result.refresh(ctx, s, pair)
		switch {
		case result.removalNeedsRead():
			result.err = result.refreshErr
			return result, lost, nil
		case !m.removeAttempted:
			return result, lost, nil
		}
		m.removeAttempted = false
		m.sourceRemoved = m.sourceRemoved || result.removed
	}
	if m.sourceRemoved {
		return executeMigrationCleanup(ctx, s, pair, m.cleanupKeys, func(migrationText) {}), lost, nil
	}
	from, err := readMigrationBook(ctx, s, pair.from, false)
	var to backend.MigrationBook
	if err == nil {
		// 先让目标从图源取一次章节：浏览里搜到的还没有章节，没法按话号对
		to, err = readMigrationBook(ctx, s, pair.to, true)
	}
	if err == nil {
		err = validateMigrationPair(from, to, false)
	}
	if err != nil {
		return migrationResult{}, 0, err
	}
	// 有已读、书签对不上话号的，移出旧条目会丢这些记录：这一部保留旧条目
	lost = migration.Unmatched(chapterPlan(from), chapterPlan(to))
	opts := defaultMigrationOptions()
	opts.keepOld = !removeOld || lost > 0
	return executeMigration(ctx, s, pair, opts, func(migrationText) {}), lost, nil
}

func (a *app) startBatch() {
	b := a.batchMig
	if b == nil {
		return
	}
	var items []*batchItem
	for _, it := range b.items {
		if it.runnable() {
			items = append(items, it)
		}
	}
	a.startBatchItems(items)
}

func (a *app) retryBatchItem(it *batchItem) {
	if it == nil || (it.state != batchFailed && it.state != batchUnconfirmed) {
		return
	}
	a.startBatchItems([]*batchItem{it})
}

func (a *app) startBatchItems(items []*batchItem) {
	b := a.batchMig
	if b == nil || b.running() || b.searching() || len(items) == 0 || a.conn == nil || a.quitting != quitRunning || a.migrationActive() {
		return
	}
	var jobs []batchJob
	targets := map[int]bool{}
	for _, it := range items {
		if !it.runnable() {
			continue
		}
		// 两部迁到同一个目标：前一部迁完后的追踪同步会被还排着队的后一部挡掉，合并两部也少见，不让一起迁
		if targets[it.to.id] {
			title := it.to.title
			b.problem = func(m locales.Messages) string { return m.MigrationBatchSameTarget(title) }
			return
		}
		targets[it.to.id] = true
		pair := migrationPair{it.from.id, it.to.id}
		if conflict := a.migrationConflict(pair); conflict != nil {
			b.problem = conflict
			return
		}
		if it.mig == nil || it.mig.pair != pair {
			it.mig = &migrationState{pair: pair}
		}
		m := *it.mig
		m.cleanupKeys = slices.Clone(m.cleanupKeys)
		jobs = append(jobs, batchJob{it: it, m: m, to: it.to.source, state: it.state, err: it.err})
	}
	if len(jobs) == 0 {
		return
	}
	if !a.startLibraryWrite() {
		b.problem = locales.Messages.MigrationBusy
		return
	}
	for _, j := range jobs {
		j.it.state, j.it.err, j.it.picking = batchQueued, nil, false
	}
	b.phase, b.stopping, b.problem = batchRunning, false, nil
	b.stop.Store(false)
	s, ctx, gen, removeOld, from := a.conn, a.sessionCtx, a.gen, b.removeOld, b.fromID
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		var moved []string // 迁成了的目标图源
		for _, j := range jobs {
			if b.stop.Load() || ctx.Err() != nil {
				break
			}
			it, m := j.it, j.m
			a.post(func() {
				if gen == a.gen && a.batchMig == b {
					it.state = batchMigrating
				}
			})
			result, lost, err := runBatchJob(ctx, s, &m, j.state == batchUnconfirmed, removeOld, it.lost)
			// 目标作品在书库里（收尾没成、回包丢了也算），这部就到了目标图源上
			if err == nil && result.targetInLibrary(m.pair.to) && !slices.Contains(moved, j.to) {
				moved = append(moved, j.to)
			}
			a.post(func() {
				if gen != a.gen || a.batchMig != b {
					return
				}
				if err != nil {
					it.state = batchFailed
					it.err = func(msg locales.Messages) string { return msg.MigrationPreviewError(errorDetail(msg, err)) }
					return
				}
				// 先放开这一部，收尾里的追踪同步才写得了它
				it.state, it.lost = batchReady, lost
				it.mig.migrationRecovery = m.migrationRecovery
				a.settleMigration(it.mig, result, dl, progress)
				switch {
				case result.err != nil:
					it.state = batchFailed
					it.err = func(msg locales.Messages) string { return errorDetail(msg, result.err) }
				case it.mig.refreshError != nil:
					it.state, it.err = batchUnconfirmed, it.mig.refreshError
				case removeOld && lost > 0:
					it.state = batchKept
					it.err = func(msg locales.Messages) string { return msg.MigrationBatchKeptOld(lost) }
				default:
					it.state = batchMigrated
				}
			})
		}
		var nsfwErr error
		if len(moved) > 0 {
			nsfwErr = carryNSFWSource(ctx, s, from, moved)
		}
		return func() {
			if gen != a.gen {
				a.finishMigrationQuit() // 换了服务端，书库写入等状态已经重置
				return
			}
			a.endLibraryWrite()
			if len(moved) > 0 {
				a.loadMarks(marks.NSFW)
			}
			if a.batchMig == b {
				b.phase, b.stopping = batchDone, false
				if nsfwErr != nil {
					b.problem = func(m locales.Messages) string { return m.MigrationBatchNSFWSourceFailed(errorDetail(m, nsfwErr)) }
				}
				for _, j := range jobs {
					if j.it.state == batchQueued || j.it.state == batchMigrating {
						j.it.state, j.it.err = j.state, j.err
					}
				}
			}
			a.finishMigrationQuit()
		}
	})
}

// carryNSFWSource 让迁到新图源的作品接着按图源算 NSFW：旧图源整个标了的，迁成了的目标图源 to 也标上，已标的不动。
// 旧图源的标记留着，它本身还是那样。
func carryNSFWSource(ctx context.Context, s backend.Conn, from string, to []string) error {
	old := marks.NSFWSourceKey(from)
	keys := []string{old}
	for _, id := range to {
		keys = append(keys, marks.NSFWSourceKey(id))
	}
	got, err := s.GlobalMetaKeys(ctx, keys)
	if err != nil {
		return markError(err, locales.Messages.MigrationErrorMissingMarks)
	}
	if got[old] != "1" {
		return nil
	}
	var set []backend.MetaEntry
	for _, k := range keys[1:] {
		if got[k] != "1" {
			set = append(set, backend.MetaEntry{Key: k, Value: "1"})
		}
	}
	if len(set) == 0 {
		return nil
	}
	return markError(s.SetGlobalMeta(ctx, set), locales.Messages.MigrationErrorAllMarksUnconfirmed)
}

func (a *app) stopBatch() {
	if b := a.batchMig; b.running() {
		b.stopping = true
		b.stop.Store(true)
	}
}

// stopBatchForQuit 在开始退出时让整批迁完当前这部就停，不管当前这部成没成。
func (a *app) stopBatchForQuit() {
	if b := a.batchMig; b.running() {
		b.stop.Store(true)
	}
}
