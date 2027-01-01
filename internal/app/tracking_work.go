package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// workFetchConcurrency caps concurrent WorkForManga and MangaDetail RPCs per batch so multi-source
// unread downloads and tracking syncs overlap network RTT without saturating Shiki or Suwayomi.
const workFetchConcurrency = 6

// trackScope targets a multi-source work when the server supports work-level tracking, and a single manga otherwise.
type trackScope struct {
	work    int64
	primary int
	members []int
}

func (sc trackScope) byWork() bool { return sc.work != 0 }

// trackScopeOf checks current server-side membership for every operation instead of relying on stale UI state.
func trackScopeOf(ctx context.Context, s backend.Conn, mangaID int) (trackScope, error) {
	wt, ok := s.(backend.WorkTracking)
	ws, ok2 := s.(backend.Works)
	if !ok || !ok2 {
		return trackScope{}, nil
	}
	if supported, err := wt.WorkTrackingSupported(ctx); err != nil || !supported {
		return trackScope{}, err
	}
	w, err := ws.WorkForManga(ctx, mangaID)
	if errors.Is(err, backend.ErrNotFound) || err == nil && len(w.MangaIDs) < 2 {
		return trackScope{}, nil
	}
	if err != nil {
		return trackScope{}, err
	}
	return trackScope{work: w.ID, primary: w.PrimaryMangaID, members: w.MangaIDs}, nil
}

// acceptWork checks the returned entry and open manga's membership, then reloads and accepts the work's bindings.
func (out *trackCommandResult) acceptWork(ctx context.Context, s backend.Conn, sc trackScope, mangaID int, w backend.WorkTrack, err error, trackerID int, remoteID string, unconfirmed catalogError) error {
	if err != nil {
		return incomplete(err, unconfirmed)
	}
	if w.TrackerID != trackerID || w.RemoteID != remoteID || !slices.Contains(w.MangaIDs, mangaID) {
		return catalogError(locales.Messages.TrackingErrorLinkUnconfirmed)
	}
	records, err := trackRecords(ctx, s, sc, mangaID)
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorMissingRecords)
	}
	out.records, out.loaded = records, true
	out.changed++
	return nil
}

// trackRecords projects work-level bindings onto the manga open in the UI, regardless of which member was first bound.
func trackRecords(ctx context.Context, s backend.Conn, sc trackScope, mangaID int) ([]backend.Track, error) {
	if !sc.byWork() {
		return s.Tracks(ctx, mangaID)
	}
	got, err := s.(backend.WorkTracking).WorkTracks(ctx, sc.work)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Track, len(got))
	for i, w := range got {
		out[i] = w.Track
		out[i].MangaID = mangaID
	}
	return out, nil
}

// conflictedTrackers finds sites with multiple bindings. The user must unbind extra entries after linking their members.
func conflictedTrackers(records []backend.Track) []int {
	var seen, out []int
	for _, r := range records {
		if slices.Contains(seen, r.TrackerID) && !slices.Contains(out, r.TrackerID) {
			out = append(out, r.TrackerID)
		}
		seen = append(seen, r.TrackerID)
	}
	return out
}

// workChapters merges member chapters and marks which source versions were read.
func workChapters(ctx context.Context, s backend.Conn, sc trackScope) (workch.Unified, map[workch.Ref]bool, error) {
	u, chs, err := unifyMembers(ctx, s, sc.primary, sc.members)
	read := map[workch.Ref]bool{}
	for r, c := range chs {
		if c.Read {
			read[r] = true
		}
	}
	return u, read, err
}

// unifyMembers returns the unified view and original chapter versions. It must fetch every member's current chapters:
// unifying only some members could mistake a source-only chapter for a gap or count the same chapter twice.
func unifyMembers(ctx context.Context, s backend.Books, primary int, members []int) (workch.Unified, map[workch.Ref]backend.Chapter, error) {
	return unifyMembersWithSources(ctx, s, primary, members, nil)
}

func unifyMembersWithSources(ctx context.Context, s backend.Books, primary int, members []int, managed map[int]bool) (workch.Unified, map[workch.Ref]backend.Chapter, error) {
	switch len(members) {
	case 0:
		return workch.Unify(primary, nil, nil), map[workch.Ref]backend.Chapter{}, nil
	case 1:
		if err := ctx.Err(); err != nil {
			return workch.Unified{}, nil, err
		}
		d, err := s.MangaDetail(ctx, members[0], false)
		if err != nil {
			return workch.Unified{}, nil, err
		}
		details := [1]backend.MangaDetail{d}
		u, chs := unifyFetchedMembers(primary, members, details[:], managed)
		return u, chs, nil
	}
	details := make([]backend.MangaDetail, len(members))
	if err := runWorkBounded(ctx, len(members), workFetchConcurrency, func(reqCtx context.Context, i int) error {
		d, err := s.MangaDetail(reqCtx, members[i], false)
		if err != nil {
			return err
		}
		details[i] = d
		return nil
	}); err != nil {
		return workch.Unified{}, nil, err
	}
	u, chs := unifyFetchedMembers(primary, members, details, managed)
	return u, chs, nil
}

// unifyFetchedMembers assembles unified chapters in the original members order so concurrent fetches remain deterministic.
func unifyFetchedMembers(primary int, members []int, details []backend.MangaDetail, managed map[int]bool) (workch.Unified, map[workch.Ref]backend.Chapter) {
	sources := make([]workch.Source, len(members))
	chs := map[workch.Ref]backend.Chapter{}
	for idx, id := range members {
		d := details[idx]
		if managed != nil && d.Local {
			managed[id] = true
		}
		src := workch.Source{Manga: id, Title: d.Title, Chapters: make([]workch.Chapter, len(d.Chapters))}
		for i, c := range d.Chapters {
			src.Chapters[i] = workch.Chapter{ID: c.ID, Name: c.Name, Scanlator: c.Scanlator, Missing: c.Missing}
			chs[workch.Ref{Manga: id, Chapter: c.ID}] = c
		}
		sources[idx] = src
	}
	return workch.Unify(primary, sources, nil), chs
}

// runWorkBounded executes fn for indices [0, n) with at most limit concurrent workers.
// On the first non-nil error it records the error before canceling reqCtx so in-flight siblings abort without masking the root error.
func runWorkBounded(ctx context.Context, n, limit int, fn func(context.Context, int) error) error {
	if n <= 0 {
		return nil
	}
	if n == 1 || limit <= 1 {
		for i := range n {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := fn(ctx, i); err != nil {
				return err
			}
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		next     atomic.Int64
		errMu    sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	recordErr := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancel()
	}

	workers := min(n, limit)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				if reqCtx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				if err := fn(reqCtx, i); err != nil {
					recordErr(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// trackableEntries keeps unambiguous, non-conflicting chapters and parts from the continuously numbered main sequence.
// Seasons, volumes, separate source sequences, fractional chapters, extras, and entries that only share a chapter's number
// (their keys carry a Ref) cannot be matched reliably to the tracker.
func trackableEntries(u workch.Unified) []workch.Entry {
	if len(u.Sequences) == 0 || u.Sequences[0].Scheme != workch.Continuous {
		return nil
	}
	var out []workch.Entry
	for _, e := range u.Sequences[0].Entries {
		k := e.Key
		if e.Conflict != 0 || e.Match == workch.Ambiguous || k.Season != 0 || k.Ref != (workch.Ref{}) || !(k.Kind == workch.Regular || k.Kind == workch.Part) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// workTrackProgress finds the highest reliably numbered chapter read. Any read version completes a whole chapter.
// Count a split chapter only if all its parts are read and form a complete sequence from 1, with at least two parts and no unresolved 「下篇」.
func workTrackProgress(u workch.Unified, read map[workch.Ref]bool) float64 {
	whole := map[workch.Num]bool{}
	parts := map[workch.Num]map[int8]bool{}
	for _, e := range trackableEntries(u) {
		done := slices.ContainsFunc(e.Versions, func(r workch.Ref) bool { return read[r] })
		if e.Key.Kind == workch.Regular {
			whole[e.Key.Num] = whole[e.Key.Num] || done
			continue
		}
		if parts[e.Key.Num] == nil {
			parts[e.Key.Num] = map[int8]bool{}
		}
		parts[e.Key.Num][e.Key.Part] = parts[e.Key.Num][e.Key.Part] || done
	}
	var top workch.Num
	for n, done := range whole {
		if done {
			top = max(top, n)
		}
	}
	for n, ps := range parts {
		if len(ps) >= 2 && splitDone(ps) {
			top = max(top, n)
		}
	}
	return float64(top) / 1000
}

// splitDone requires read parts at 1..n. A lone unresolved 「下篇」 has no usable index in that range.
func splitDone(ps map[int8]bool) bool {
	for i := 1; i <= len(ps); i++ {
		if !ps[int8(i)] {
			return false
		}
	}
	return true
}

// workPullTargets returns all unread versions at or before remote progress, limited to entries eligible for tracking.
func workPullTargets(u workch.Unified, read map[workch.Ref]bool, remote float64) []workch.Ref {
	var out []workch.Ref
	for _, e := range trackableEntries(u) {
		if float64(e.Key.Num) > remote*1000 {
			continue
		}
		for _, r := range e.Versions {
			if !read[r] {
				out = append(out, r)
			}
		}
	}
	return out
}
