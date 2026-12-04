package main

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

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
)

type batchItem struct {
	from    *manga
	hits    []*manga
	inLib   map[int]bool
	to      *manga
	state   batchItemState
	err     migrationText
	picking bool // 展开候选
	// warnings 是迁好了但有没带过去的东西（追踪关联等），迁完照样显示
	warnings []migrationText
	recovery migrationRecovery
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
	slots  chan struct{}
}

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
		if it.to != nil && (it.state == batchReady || it.state == batchFailed) {
			n++
		}
	}
	return n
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
	if a.conn == nil || a.batchMig.running() {
		return
	}
	a.closeBatchMigration()
	ctx, cancel := context.WithCancel(a.sessionCtx)
	b := &batchMigration{open: true, fromID: src.id, fromName: src.name, removeOld: true,
		srcState: loadState{loading: true}, ctx: ctx, cancel: cancel, slots: make(chan struct{}, searchParallel)}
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
				b.srcState = loadState{err: a.messages().MigrationSourcesLoadFailed(errorDetail(a.messages(), err))}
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
	if b.running() {
		b.open, b.keep = false, true
		return
	}
	b.cancel()
	a.batchMig = nil
}

// matchBatch 在目标图源里按书名搜每一部。换目标图源时重来，之前的选择作废。
func (a *app) matchBatch(target string) {
	b := a.batchMig
	if b == nil || b.running() || target == "" || target == b.fromID {
		return
	}
	b.cancel()
	b.ctx, b.cancel = context.WithCancel(a.sessionCtx)
	b.target, b.phase, b.problem = target, batchMatch, nil
	for _, it := range b.items {
		*it = batchItem{from: it.from}
		a.searchBatchItem(b, it)
	}
}

func (a *app) searchBatchItem(b *batchMigration, it *batchItem) {
	it.state, it.err, it.hits, it.inLib, it.to = batchSearching, nil, nil, nil, nil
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
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		r, err := sess.Browse(reqCtx, backend.BrowseQuery{Source: target, Listing: backend.Search, Query: q})
		return func() {
			if a.batchMig != b || ctx.Err() != nil {
				return
			}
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

func (a *app) pickBatchTarget(it *batchItem, to *manga) {
	if b := a.batchMig; b == nil || b.running() || !slices.Contains(b.items, it) {
		return
	}
	it.to, it.picking = to, false
	it.state, it.err = batchReady, nil
	if to == nil {
		it.state = batchSkipped
	}
}

// startBatch 依次迁选好的各部。整批占着书库写入；一部失败不影响下一部，失败的可以再迁。
type batchJob struct {
	it       *batchItem
	pair     migrationPair
	recovery migrationRecovery
}

// runBatchJob 迁一部。上次发了移出却没确认的先读一次：移出了只做清理，没移出就整部重迁，读不出照旧失败。
// rec 是这一部的恢复状态，读出的结论写回去；preview 是迁之前读两边就失败了。
func runBatchJob(ctx context.Context, s backend.Conn, pair migrationPair, rec *migrationRecovery, removeOld bool) (result migrationResult, lost int, preview error) {
	if rec.removeAttempted {
		check := migrationResult{removeAttempted: true}
		check.refresh(ctx, s, pair)
		if check.removalNeedsRead() {
			check.err = check.refreshErr
			return check, 0, nil
		}
		rec.removeAttempted, rec.sourceRemoved = false, rec.sourceRemoved || check.removed
	}
	if rec.sourceRemoved {
		return executeMigrationCleanup(ctx, s, pair, rec.cleanupKeys, func(migrationText) {}), 0, nil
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
	if b == nil || b.running() || b.searching() || b.chosen() == 0 || a.conn == nil || a.quitting != quitRunning || a.migrationActive() {
		return
	}
	var jobs []batchJob
	for _, it := range b.items {
		if it.to != nil && (it.state == batchReady || it.state == batchFailed) {
			pair := migrationPair{it.from.id, it.to.id}
			if conflict := a.migrationConflict(pair); conflict != nil {
				b.problem = conflict
				return
			}
			jobs = append(jobs, batchJob{it: it, pair: pair, recovery: it.recovery})
		}
	}
	if !a.startLibraryWrite() {
		b.problem = locales.Messages.MigrationBusy
		return
	}
	for _, j := range jobs {
		j.it.state, j.it.err, j.it.warnings, j.it.picking = batchQueued, nil, nil, false
	}
	b.phase, b.stopping, b.problem = batchRunning, false, nil
	b.stop.Store(false)
	s, ctx, gen, removeOld := a.conn, a.sessionCtx, a.gen, b.removeOld
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		var migrated, read []int
		for _, j := range jobs {
			if b.stop.Load() || ctx.Err() != nil {
				break
			}
			it, pair := j.it, j.pair
			a.post(func() {
				if gen == a.gen && a.batchMig == b {
					it.state = batchMigrating
				}
			})
			rec := j.recovery
			rec.cleanupKeys = slices.Clone(rec.cleanupKeys)
			result, lost, err := runBatchJob(ctx, s, pair, &rec, removeOld)
			if err != nil {
				a.post(func() {
					if gen == a.gen && a.batchMig == b {
						it.state = batchFailed
						it.err = func(m locales.Messages) string { return m.MigrationPreviewError(errorDetail(m, err)) }
					}
				})
				continue
			}
			migrated = append(migrated, pair.to)
			if len(result.readIDs()) > 0 {
				read = append(read, pair.to)
			}
			a.post(func() {
				if gen != a.gen {
					return
				}
				a.applyMigrationResult(&migrationState{pair: pair}, result, dl, progress)
				if a.batchMig != b {
					return
				}
				it.warnings = result.warnings
				it.recovery = rec
				it.recovery.record(result)
				switch {
				case result.err != nil:
					it.state = batchFailed
					it.err = func(m locales.Messages) string { return errorDetail(m, result.err) }
				case removeOld && lost > 0:
					it.state = batchKept
					it.err = func(m locales.Messages) string { return m.MigrationBatchKeptOld(lost) }
				default:
					it.state = batchMigrated
				}
			})
		}
		return func() {
			if gen != a.gen {
				a.finishMigrationQuit() // 换了服务端，书库写入等状态已经重置
				return
			}
			a.endLibraryWrite()
			for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
				a.loadMarks(f)
			}
			if a.tracking != nil {
				for _, id := range migrated {
					if t := a.tracking.mangas[id]; t != nil {
						t.loaded = false
						a.loadMangaTracks(id)
					}
				}
			}
			if len(read) > 0 {
				a.syncTrackProgressMany(read)
			}
			if a.batchMig == b {
				b.phase, b.stopping = batchDone, false
				for _, it := range b.items {
					if it.state == batchQueued || it.state == batchMigrating {
						it.state = batchReady
					}
				}
			}
			a.finishMigrationQuit()
		}
	})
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
