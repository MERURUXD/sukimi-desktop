package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

const (
	// readTimeBatchSize caps manga IDs per ReadingSamples RPC so large libraries
	// stay bounded per request.
	readTimeBatchSize = 200
	// readTimeFetchWorkers bounds concurrent ReadingSamples batch RPCs.
	readTimeFetchWorkers = 4
	// readTimeMaxExtraIDs caps non-baseline incremental manga entries retained
	// in readTimeStore so long browsing sessions stay bounded in memory.
	readTimeMaxExtraIDs = 64
	// detailChapterIndexThreshold switches multi-source chapter lookups from linear
	// scan to a lazy per-member map once a source exceeds this many chapters.
	detailChapterIndexThreshold = 32
)

// readTimeState models the lifecycle of the account-scoped reading-pace index.
type readTimeState uint8

const (
	readTimeUnloaded readTimeState = iota
	readTimeLoading
	readTimeReady
	readTimeEmpty
	readTimeUnsupported
	readTimeFailed
)

// readTimeStore holds reading-speed samples and the pre-indexed *readspeed.Index
// for the active account session. Full loads batch ReadingLog{Limit: 100} and
// chunked ReadingSamples calls covering requested, active, home, and library
// manga. When the baseline cache is fresh, requests for newly seen non-library
// manga fetch only the missing delta IDs and merge them into the index.
type workOnlySnapCache struct {
	index *readspeed.Index
	rev   uint64
	state readTimeState
	mode  string
	ids   []int
	snap  readspeed.WorkSnapshot
	valid bool
}

type readTimeStore struct {
	state         readTimeState
	index         *readspeed.Index
	samples       []readspeed.Sample
	err           error
	seq           int
	rev           uint64
	stale         bool
	sampled       map[int]struct{}
	inFlight      map[int]struct{}
	deltaInFlight bool
	cancel        context.CancelFunc
	pendingExtra  []int
	extraOrder    []int
	workOnlyCache workOnlySnapCache
}

func (st *readTimeStore) cancelInFlight() {
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

func (a *app) resetReadTime() {
	a.readTime.cancelInFlight()
	a.readTime = readTimeStore{}
}

// markReadTimeStale bumps the invalidation revision so active estimates refresh
// on the next ensure/load call after reading sessions upload or library data changes.
func (a *app) markReadTimeStale() {
	st := &a.readTime
	if st.state == readTimeUnloaded || st.state == readTimeUnsupported {
		return
	}
	st.rev++
	st.stale = true
}

func (a *app) defaultReadingMode() string {
	if a.cfg != nil && a.cfg.Reading == "strip" {
		return readspeed.Strip
	}
	return readspeed.Paged
}

// ensureReadTime triggers a batched load when unloaded, stale, or missing any
// requested manga ID. It does not auto-retry after readTimeFailed or probe
// readTimeUnsupported servers.
func (a *app) ensureReadTime(extraIDs ...int) {
	if a.conn == nil {
		return
	}
	st := &a.readTime
	if _, ok := a.conn.(backend.ReadingSamples); !ok {
		st.cancelInFlight()
		st.state = readTimeUnsupported
		st.index, st.samples, st.err, st.stale = nil, nil, nil, false
		st.sampled, st.inFlight, st.deltaInFlight = nil, nil, false
		st.pendingExtra, st.extraOrder = nil, nil
		return
	}
	switch st.state {
	case readTimeUnsupported, readTimeFailed:
		return
	case readTimeLoading:
		if coversAllIDs(st.inFlight, extraIDs) {
			return
		}
		if st.deltaInFlight {
			if coversAllIDs(st.sampled, extraIDs) {
				st.extraOrder = touchExtraOrder(st.extraOrder, extraIDs)
				return
			}
		} else {
			if missing := missingFromSet(st.inFlight, extraIDs); len(missing) > 0 {
				st.pendingExtra = mergeUniqueIDs(st.pendingExtra, missing)
			}
			return
		}
	case readTimeReady, readTimeEmpty:
		if !st.stale && coversAllIDs(st.sampled, extraIDs) {
			st.extraOrder = touchExtraOrder(st.extraOrder, extraIDs)
			return
		}
	}
	a.loadReadTime(extraIDs...)
}

// retryReadTime retries a failed (or stale) batched load without retrying
// unsupported servers.
func (a *app) retryReadTime(extraIDs ...int) {
	if a.readTime.state == readTimeUnsupported {
		return
	}
	a.readTime.pendingExtra = nil
	a.loadReadTime(extraIDs...)
}

// loadReadTime executes a batched ReadingLog{Limit: 100} + chunked ReadingSamples
// fetch covering extraIDs, active details/reader, home continue entries, library
// manga, and any IDs carried over from a superseded in-flight request.
// When the store already holds a fresh index and only new extraIDs are missing,
// it fetches only the delta IDs and merges the returned samples.
func (a *app) loadReadTime(extraIDs ...int) {
	st := &a.readTime
	s, ok := a.conn.(backend.ReadingSamples)
	if !ok {
		st.cancelInFlight()
		st.seq++
		st.state = readTimeUnsupported
		st.index, st.samples, st.err, st.stale = nil, nil, nil, false
		st.sampled, st.inFlight, st.deltaInFlight = nil, nil, false
		st.pendingExtra, st.extraOrder = nil, nil
		return
	}

	// Fetch only missing delta IDs when the baseline cache is fresh so adding a
	// non-library title does not re-send the entire library.
	canDelta := (st.state == readTimeReady || st.state == readTimeEmpty || (st.state == readTimeLoading && st.deltaInFlight)) &&
		!st.stale && st.index != nil
	if canDelta {
		deltaIDs := missingFromSet(st.sampled, extraIDs)
		if st.deltaInFlight {
			deltaIDs = mergeUniqueIDs(idSlice(st.inFlight), deltaIDs)
		}
		if len(deltaIDs) > 0 {
			st.cancelInFlight()
			st.seq++
			gen, seq, startRev := a.gen, st.seq, st.rev
			ctx, cancel := context.WithCancel(a.sessionCtx)
			st.cancel = cancel
			st.state = readTimeLoading
			st.err = nil
			st.deltaInFlight = true
			st.inFlight = idSet(deltaIDs)
			reqIDs := slices.Clone(deltaIDs)
			baseSamples := slices.Clone(st.samples)
			a.later(func() func() {
				defer cancel()
				got, err := fetchReadingSamples(ctx, s, reqIDs)
				var (
					merged []readspeed.Sample
					idx    *readspeed.Index
					state  readTimeState
				)
				if err == nil {
					added := convertSamples(got)
					if len(baseSamples)+len(added) > 0 {
						merged = make([]readspeed.Sample, 0, len(baseSamples)+len(added))
						merged = append(merged, baseSamples...)
						merged = append(merged, added...)
					}
					idx = readspeed.NewIndex(merged)
					state = stateForSamples(merged)
				}
				return func() {
					if gen != a.gen || seq != a.readTime.seq {
						return
					}
					cur := &a.readTime
					cur.cancel = nil
					cur.inFlight = nil
					cur.deltaInFlight = false
					switch {
					case errors.Is(err, backend.ErrNotSupported):
						cur.state = readTimeUnsupported
						cur.index, cur.samples, cur.sampled = nil, nil, nil
						cur.pendingExtra, cur.extraOrder = nil, nil
						cur.err, cur.stale = nil, false
					case errors.Is(err, context.Canceled):
						// Preserve the existing baseline index; only mark stale.
						cur.state = stateForSamples(cur.samples)
						cur.err, cur.stale = nil, true
					case err != nil:
						cur.state = readTimeFailed
						cur.index, cur.samples, cur.sampled = nil, nil, nil
						cur.pendingExtra, cur.extraOrder = nil, nil
						cur.err, cur.stale = err, true
					default:
						if cur.sampled == nil {
							cur.sampled = make(map[int]struct{}, len(reqIDs))
						}
						for _, id := range reqIDs {
							if id > 0 {
								cur.sampled[id] = struct{}{}
							}
						}
						cur.extraOrder = appendExtraOrder(cur.extraOrder, reqIDs)
						if evicted := a.evictExtraReadTimeIDs(cur); len(evicted) > 0 {
							merged = filterSamplesOut(merged, evicted)
							idx = readspeed.NewIndex(merged)
							state = stateForSamples(merged)
						}
						cur.samples = merged
						cur.index = idx
						cur.err = nil
						cur.state = state
						cur.stale = cur.rev != startRev
					}
				}
			})
			return
		}
	}

	// Carry pending IDs from a superseded full load so earlier callers' IDs are not dropped.
	var carried []int
	if st.state == readTimeLoading && len(st.inFlight) > 0 {
		carried = idSlice(st.inFlight)
	}
	if len(st.pendingExtra) > 0 {
		carried = mergeUniqueIDs(carried, st.pendingExtra)
		st.pendingExtra = nil
	}
	ids := a.readTimeCandidateIDs(mergeUniqueIDs(carried, extraIDs))
	rl, _ := a.conn.(backend.ReadingLog)
	if len(ids) == 0 && rl == nil {
		st.cancelInFlight()
		st.seq++
		st.state = readTimeEmpty
		st.index = readspeed.NewIndex(nil)
		st.samples = nil
		st.err = nil
		st.stale = false
		st.sampled = nil
		st.inFlight = nil
		st.deltaInFlight = false
		st.pendingExtra = nil
		st.extraOrder = nil
		return
	}
	st.cancelInFlight()
	st.seq++
	gen, seq, startRev := a.gen, st.seq, st.rev
	ctx, cancel := context.WithCancel(a.sessionCtx)
	st.cancel = cancel
	st.state = readTimeLoading
	st.err = nil
	st.deltaInFlight = false
	st.inFlight = idSet(ids)
	st.pendingExtra = nil

	baseIDs := slices.Clone(ids)
	a.later(func() func() {
		defer cancel()
		reqIDs := baseIDs
		var logErr error
		if rl != nil {
			page, err := rl.ReadingLog(ctx, backend.ReadingLogQuery{Limit: 100})
			switch {
			case err == nil:
				recent := 0
				for _, e := range page.Items {
					if e.Manga > 0 && recent < paceRecent && !slices.Contains(reqIDs, e.Manga) {
						reqIDs = append(reqIDs, e.Manga)
						recent++
					}
				}
			case errors.Is(err, backend.ErrNotSupported):
				// Older servers without ReadingLog simply sample reqIDs.
			default:
				logErr = err
			}
		}
		var got []backend.ReadingSample
		var err error
		if len(reqIDs) > 0 {
			got, err = fetchReadingSamples(ctx, s, reqIDs)
		} else if logErr != nil {
			err = logErr
		}
		var (
			out     []readspeed.Sample
			idx     *readspeed.Index
			sampled map[int]struct{}
			state   readTimeState
		)
		if err == nil {
			out = convertSamples(got)
			idx = readspeed.NewIndex(out)
			sampled = idSet(reqIDs)
			state = stateForSamples(out)
		}
		return func() {
			if gen != a.gen || seq != a.readTime.seq {
				return
			}
			cur := &a.readTime
			cur.cancel = nil
			cur.inFlight = nil
			cur.deltaInFlight = false
			pending := cur.pendingExtra
			cur.pendingExtra = nil
			switch {
			case errors.Is(err, backend.ErrNotSupported):
				cur.state = readTimeUnsupported
				cur.index, cur.samples, cur.sampled, cur.extraOrder = nil, nil, nil, nil
				cur.err, cur.stale = nil, false
			case errors.Is(err, context.Canceled):
				cur.state = readTimeUnloaded
				cur.index, cur.samples, cur.sampled, cur.extraOrder = nil, nil, nil, nil
				cur.err, cur.stale = nil, true
			case err != nil:
				cur.state = readTimeFailed
				cur.index, cur.samples, cur.sampled, cur.extraOrder = nil, nil, nil, nil
				cur.err, cur.stale = err, true
			default:
				cur.samples = out
				cur.index = idx
				cur.sampled = sampled
				cur.extraOrder = nil
				cur.err = nil
				cur.state = state
				// Keep stale when ReadingLog failed so dropped recent titles refresh later.
				cur.stale = cur.rev != startRev || logErr != nil
				if len(pending) > 0 && !cur.stale {
					if missing := missingFromSet(cur.sampled, pending); len(missing) > 0 {
						a.ensureReadTime(missing...)
					}
				}
			}
		}
	})
}

func fetchReadingSamples(ctx context.Context, s backend.ReadingSamples, ids []int) ([]backend.ReadingSample, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) <= readTimeBatchSize {
		return s.ReadingSamples(ctx, ids)
	}
	batches := (len(ids) + readTimeBatchSize - 1) / readTimeBatchSize
	workers := min(readTimeFetchWorkers, batches)
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make([][]backend.ReadingSample, batches)
	var (
		next     atomic.Int64
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				b := int(next.Add(1) - 1)
				if b >= batches {
					return
				}
				if batchCtx.Err() != nil {
					return
				}
				start := b * readTimeBatchSize
				end := min(start+readTimeBatchSize, len(ids))
				got, err := s.ReadingSamples(batchCtx, ids[start:end])
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
					return
				}
				results[b] = got
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	total := 0
	for _, r := range results {
		total += len(r)
	}
	if total == 0 {
		return nil, nil
	}
	all := make([]backend.ReadingSample, 0, total)
	for _, r := range results {
		all = append(all, r...)
	}
	return all, nil
}

func convertSamples(got []backend.ReadingSample) []readspeed.Sample {
	if len(got) == 0 {
		return nil
	}
	out := make([]readspeed.Sample, len(got))
	for i, g := range got {
		out[i] = readspeed.Sample{
			Manga:     g.Manga,
			Session:   g.Session,
			Active:    g.Active,
			Pages:     g.Pages,
			PageCount: g.PageCount,
		}
	}
	return out
}

func stateForSamples(samples []readspeed.Sample) readTimeState {
	if len(samples) == 0 {
		return readTimeEmpty
	}
	return readTimeReady
}

func (a *app) readTimeCandidateIDs(extra []int) []int {
	seen := map[int]struct{}{}
	var ids []int
	add := func(id int) {
		if id <= 0 {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, id := range extra {
		add(id)
	}
	for _, d := range a.liveDetails() {
		if d.m != nil {
			add(d.m.id)
		}
		if d.work != nil {
			for _, id := range d.work.work.MangaIDs {
				add(id)
			}
		}
	}
	if a.homePage != nil {
		for _, r := range a.homePage.reads {
			add(r.Manga)
		}
	}
	for _, m := range a.mangas {
		if m == nil {
			continue
		}
		add(m.id)
		if m.work != nil {
			for _, id := range m.work.MangaIDs {
				add(id)
			}
		}
	}
	return ids
}

func (a *app) readTimeReadyIndex(mangaIDs []int, mode string) (*readspeed.Index, string, bool) {
	st := &a.readTime
	if st.index == nil {
		return nil, "", false
	}
	switch {
	case st.state == readTimeReady:
	case st.state == readTimeLoading && st.deltaInFlight && coversAllIDs(st.sampled, mangaIDs):
	default:
		return nil, "", false
	}
	if mode == "" {
		mode = a.defaultReadingMode()
	}
	return st.index, mode, true
}

func (a *app) readTimeSnapshot(mangaIDs []int, mode string) (readspeed.WorkSnapshot, bool) {
	idx, mode, ok := a.readTimeReadyIndex(mangaIDs, mode)
	if !ok {
		return readspeed.WorkSnapshot{}, false
	}
	return idx.NewWorkSnapshot(mangaIDs, mode), true
}

func (a *app) readTimeWorkOnlySnapshot(mangaIDs []int, mode string) (readspeed.WorkSnapshot, bool) {
	idx, mode, ok := a.readTimeReadyIndex(mangaIDs, mode)
	if !ok {
		return readspeed.WorkSnapshot{}, false
	}
	c := &a.readTime.workOnlyCache
	if c.valid && c.index == idx && c.rev == a.readTime.rev && c.state == a.readTime.state && c.mode == mode && slices.Equal(c.ids, mangaIDs) {
		return c.snap, true
	}
	snap := idx.NewWorkOnlySnapshot(mangaIDs, mode)
	*c = workOnlySnapCache{
		index: idx,
		rev:   a.readTime.rev,
		state: a.readTime.state,
		mode:  mode,
		ids:   slices.Clone(mangaIDs),
		snap:  snap,
		valid: true,
	}
	return snap, true
}

func (a *app) detailMemberIDs(d *detail) []int {
	if d == nil {
		return nil
	}
	if d.work != nil && d.work.work.ID != 0 && len(d.work.work.MangaIDs) > 0 {
		return d.work.work.MangaIDs
	}
	if d.m != nil && d.m.id > 0 {
		return []int{d.m.id}
	}
	return nil
}

func detailUnavailable(d *detail) bool {
	return d == nil || d.m == nil || d.loading || d.err != nil || (len(d.chapters) == 0 && d.m.total > 0)
}

// detailWorkInput builds a readspeed.WorkInput from a loaded detail without
// duplicating workch unification. It returns ok=false while chapters are still
// loading, failed to load, or missing despite a positive total. For multi-source
// works it reuses d.work.base.unified and returns ok=false when unification is
// not ready or is partial.
func detailWorkInput(d *detail, mode string) (readspeed.WorkInput, bool) {
	if detailUnavailable(d) {
		return readspeed.WorkInput{}, false
	}
	in := readspeed.WorkInput{Mode: mode}
	if d.work != nil && d.work.multi() {
		in.MangaIDs = slices.Clone(d.work.work.MangaIDs)
		u := d.work.base.unified
		if len(u.Sequences) == 0 || u.Partial {
			return readspeed.WorkInput{}, false
		}
		type memberChapterLookup struct {
			mangaID int
			d       *detail
			byID    map[int]int
		}
		var membersBuf [4]memberChapterLookup
		members := membersBuf[:0]
		lookupMember := func(mangaID int) (*memberChapterLookup, bool) {
			for i := range members {
				if members[i].mangaID == mangaID {
					return &members[i], true
				}
			}
			md := d.member(mangaID)
			if detailUnavailable(md) {
				return nil, false
			}
			var byID map[int]int
			if len(md.chapters) > detailChapterIndexThreshold {
				byID = make(map[int]int, len(md.chapters))
				for i, c := range md.chapters {
					// Keep the first occurrence to match slices.IndexFunc semantics.
					if _, dup := byID[c.id]; !dup {
						byID[c.id] = i
					}
				}
			}
			members = append(members, memberChapterLookup{
				mangaID: mangaID,
				d:       md,
				byID:    byID,
			})
			return &members[len(members)-1], true
		}

		capHint := 0
		for _, seq := range u.Sequences {
			capHint += len(seq.Entries)
		}
		byRef := make(map[workch.Ref]readspeed.ChapterInput, capHint)
		for _, seq := range u.Sequences {
			for _, e := range seq.Entries {
				for _, ref := range e.Versions {
					if _, exists := byRef[ref]; exists {
						continue
					}
					ml, ok := lookupMember(ref.Manga)
					if !ok {
						return readspeed.WorkInput{}, false
					}
					var idx int
					if ml.byID != nil {
						var found bool
						idx, found = ml.byID[ref.Chapter]
						if !found {
							return readspeed.WorkInput{}, false
						}
					} else {
						idx = ml.d.indexOf(ref.Chapter)
						if idx < 0 {
							return readspeed.WorkInput{}, false
						}
					}
					c := ml.d.chapters[idx]
					byRef[ref] = readspeed.ChapterInput{
						ID:       c.id,
						Pages:    c.pages,
						LastPage: c.lastPage,
						Read:     c.read,
					}
				}
			}
		}
		uCopy := u
		in.Unified = &uCopy
		in.ByRef = byRef
		return in, true
	}
	in.MangaIDs = []int{d.m.id}
	in.Chapters = make([]readspeed.ChapterInput, len(d.chapters))
	for i, c := range d.chapters {
		in.Chapters[i] = readspeed.ChapterInput{
			ID:       c.id,
			Pages:    c.pages,
			LastPage: c.lastPage,
			Read:     c.read,
		}
	}
	return in, true
}

// detailReadingEstimate returns the whole-work catch-up estimate for a detail.
func (a *app) detailReadingEstimate(d *detail, mode string) (readspeed.WorkEstimate, bool) {
	if d == nil {
		return readspeed.WorkEstimate{}, false
	}
	if mode == "" {
		mode = a.defaultReadingMode()
	}
	in, ok := detailWorkInput(d, mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	snap, ok := a.readTimeSnapshot(in.MangaIDs, in.Mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	return snap.EstimateWork(in)
}

// detailChapterEstimate returns the total reading estimate for one chapter size.
func (a *app) detailChapterEstimate(d *detail, pages int, mode string) (readspeed.WorkEstimate, bool) {
	ids := a.detailMemberIDs(d)
	if len(ids) == 0 {
		return readspeed.WorkEstimate{}, false
	}
	snap, ok := a.readTimeSnapshot(ids, mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	return snap.EstimateChapter(pages)
}

// detailWorkReadingEstimate returns the whole-work catch-up estimate for the
// detail page using only samples belonging to this work.
func (a *app) detailWorkReadingEstimate(d *detail, mode string) (readspeed.WorkEstimate, bool) {
	if d == nil {
		return readspeed.WorkEstimate{}, false
	}
	if mode == "" {
		mode = a.defaultReadingMode()
	}
	in, ok := detailWorkInput(d, mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	snap, ok := a.readTimeWorkOnlySnapshot(in.MangaIDs, in.Mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	return snap.EstimateWork(in)
}

// detailWorkChapterRemaining returns the remaining reading time for a detail
// chapter row using only samples belonging to this work.
func (a *app) detailWorkChapterRemaining(d *detail, ch chapter, mode string) (readspeed.WorkEstimate, bool) {
	ids := a.detailMemberIDs(d)
	if len(ids) == 0 {
		return readspeed.WorkEstimate{}, false
	}
	snap, ok := a.readTimeWorkOnlySnapshot(ids, mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	return snap.EstimateChapterRemaining(readspeed.ChapterInput{
		ID:       ch.id,
		Pages:    ch.pages,
		LastPage: ch.lastPage,
		Read:     ch.read,
	}, -1)
}

// detailChapterRemaining returns the remaining reading time for a chapter row.
func (a *app) detailChapterRemaining(d *detail, ch chapter, mode string) (readspeed.WorkEstimate, bool) {
	ids := a.detailMemberIDs(d)
	if len(ids) == 0 {
		return readspeed.WorkEstimate{}, false
	}
	snap, ok := a.readTimeSnapshot(ids, mode)
	if !ok {
		return readspeed.WorkEstimate{}, false
	}
	return snap.EstimateChapterRemaining(readspeed.ChapterInput{
		ID:       ch.id,
		Pages:    ch.pages,
		LastPage: ch.lastPage,
		Read:     ch.read,
	}, -1)
}

// continueReadingEstimate returns the remaining time for a Home Continue Reading
// target chapter and, when a matching live detail is available, the work catch-up.
func (a *app) continueReadingEstimate(r homeRead) (readspeed.ContinueEstimate, bool) {
	ids := []int{r.Manga}
	if m := a.workMangaForEstimate(r.Manga); m != nil && m.work != nil && len(m.work.MangaIDs) > 0 {
		ids = m.work.MangaIDs
	}
	mode := a.defaultReadingMode()
	snap, ok := a.readTimeSnapshot(ids, mode)
	if !ok {
		return readspeed.ContinueEstimate{}, false
	}
	target := readspeed.ChapterInput{
		ID:       r.Target.Chapter.ID,
		Pages:    r.Target.Chapter.Pages,
		LastPage: r.Target.Chapter.LastPage,
		Read:     r.Target.Chapter.Read,
	}
	var workIn readspeed.WorkInput
	for _, d := range a.liveDetails() {
		if d.m != nil && (d.m.id == r.Manga || d.work != nil && slices.Contains(d.work.work.MangaIDs, r.Manga)) {
			if in, ok := detailWorkInput(d, mode); ok {
				workIn = in
			}
			break
		}
	}
	return snap.EstimateContinue(target, workIn)
}

// workEstimatedDuration is the batch smart-shelf lookup helper for estimatedMinutes.
// It returns (0, false) whenever pace, state, or required unread page counts are
// unknown, unloaded, empty, unsupported, or failed — never silently returning 0.
func (a *app) workEstimatedDuration(primaryMangaID int) (time.Duration, bool) {
	if primaryMangaID <= 0 || a.readTime.index == nil {
		return 0, false
	}
	if a.readTime.state != readTimeReady && !(a.readTime.state == readTimeLoading && a.readTime.deltaInFlight) {
		return 0, false
	}
	for _, d := range a.liveDetails() {
		if d.m != nil && (d.m.id == primaryMangaID || d.work != nil && slices.Contains(d.work.work.MangaIDs, primaryMangaID)) {
			if est, ok := a.detailReadingEstimate(d, ""); ok {
				return est.Duration, true
			}
			if detailUnavailable(d) || (d.work != nil && d.work.multi()) {
				return 0, false
			}
			break
		}
	}
	m := a.workMangaForEstimate(primaryMangaID)
	if m == nil {
		return 0, false
	}
	ids := []int{m.id}
	if m.work != nil && len(m.work.MangaIDs) > 0 {
		ids = m.work.MangaIDs
	}
	snap, ok := a.readTimeSnapshot(ids, a.defaultReadingMode())
	if !ok || !snap.HasPace {
		return 0, false
	}
	if m.unread == 0 {
		if m.total > 0 {
			return 0, true
		}
		return 0, false
	}
	if m.unread < 0 || snap.Typical <= 0 {
		return 0, false
	}
	return time.Duration(m.unread*snap.Typical) * snap.Pace.PerPage, true
}

// workMangaForEstimate prefers the grouped work card over the raw library entry:
// only the card carries the work's member IDs and work-level unread counts, so a
// raw primary entry would undercount and limit pace to one source.
func (a *app) workMangaForEstimate(primaryMangaID int) *manga {
	if primaryMangaID <= 0 {
		return nil
	}
	if card := a.shelfWorks[primaryMangaID]; card != nil && card.work != nil {
		return card
	}
	return a.mangaByID(primaryMangaID)
}

func idSet(ids []int) map[int]struct{} {
	if len(ids) == 0 {
		return nil
	}
	s := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id > 0 {
			s[id] = struct{}{}
		}
	}
	return s
}

func idSlice(set map[int]struct{}) []int {
	if len(set) == 0 {
		return nil
	}
	out := make([]int, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}

func missingFromSet(set map[int]struct{}, ids []int) []int {
	var out []int
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := set[id]; !ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func mergeUniqueIDs(a, b []int) []int {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(a)+len(b))
	out := make([]int, 0, len(a)+len(b))
	for _, list := range [][]int{a, b} {
		for _, id := range list {
			if id <= 0 {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func coversAllIDs(set map[int]struct{}, ids []int) bool {
	if len(ids) == 0 {
		return true
	}
	if len(set) == 0 {
		return false
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := set[id]; !ok {
			return false
		}
	}
	return true
}

func (a *app) liveDetailIDSet() map[int]struct{} {
	details := a.liveDetails()
	if len(details) == 0 {
		return nil
	}
	var active map[int]struct{}
	add := func(id int) {
		if id <= 0 {
			return
		}
		if active == nil {
			active = make(map[int]struct{}, len(details))
		}
		active[id] = struct{}{}
	}
	for _, d := range details {
		if d.m != nil {
			add(d.m.id)
		}
		if d.work != nil {
			for _, id := range d.work.work.MangaIDs {
				add(id)
			}
		}
	}
	return active
}

func appendExtraOrder(order []int, ids []int) []int {
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if idx := slices.Index(order, id); idx >= 0 {
			order = append(order[:idx], order[idx+1:]...)
		}
		order = append(order, id)
	}
	return order
}

func touchExtraOrder(order []int, ids []int) []int {
	if len(order) == 0 || len(ids) == 0 {
		return order
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if idx := slices.Index(order, id); idx >= 0 && idx < len(order)-1 {
			order = append(order[:idx], order[idx+1:]...)
			order = append(order, id)
		}
	}
	return order
}

func (a *app) evictExtraReadTimeIDs(st *readTimeStore) map[int]struct{} {
	if len(st.extraOrder) <= readTimeMaxExtraIDs {
		return nil
	}
	active := a.liveDetailIDSet()
	excess := len(st.extraOrder) - readTimeMaxExtraIDs
	var evicted map[int]struct{}
	kept := st.extraOrder[:0]
	for _, id := range st.extraOrder {
		if excess > 0 {
			if _, isActive := active[id]; !isActive {
				if evicted == nil {
					evicted = make(map[int]struct{}, excess)
				}
				evicted[id] = struct{}{}
				delete(st.sampled, id)
				excess--
				continue
			}
		}
		kept = append(kept, id)
	}
	clear(st.extraOrder[len(kept):])
	st.extraOrder = kept
	return evicted
}

func filterSamplesOut(samples []readspeed.Sample, drop map[int]struct{}) []readspeed.Sample {
	if len(samples) == 0 || len(drop) == 0 {
		return samples
	}
	out := make([]readspeed.Sample, 0, len(samples))
	for _, s := range samples {
		if _, ok := drop[s.Manga]; !ok {
			out = append(out, s)
		}
	}
	return out
}
