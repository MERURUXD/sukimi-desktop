package app

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type trackingChapter struct {
	number float64
	read   bool
}

func readTrackProgress(chapters []trackingChapter) float64 {
	var numbers []float64
	for _, ch := range chapters {
		if ch.number > 0 && !math.IsNaN(ch.number) && !math.IsInf(ch.number, 0) {
			numbers = append(numbers, ch.number)
		}
	}
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)
	var runs [][]float64
	for _, n := range numbers {
		if len(runs) == 0 {
			runs = append(runs, []float64{n})
			continue
		}
		last := runs[len(runs)-1]
		prev := last[len(last)-1]
		if n-prev > math.Max(10, prev*.2) {
			runs = append(runs, []float64{n})
		} else {
			runs[len(runs)-1] = append(last, n)
		}
	}
	for len(runs) > 1 {
		year := true
		for _, n := range runs[len(runs)-1] {
			year = year && n >= 1900 && n <= 2100 && n == math.Trunc(n)
		}
		if !year {
			break
		}
		runs = runs[:len(runs)-1]
	}
	if len(runs) == 0 {
		return 0
	}
	last := runs[len(runs)-1]
	cap := last[len(last)-1]
	progress := 0.0
	for _, ch := range chapters {
		if ch.read && ch.number > progress && ch.number <= cap {
			progress = ch.number
		}
	}
	return progress
}

func syncTrackCommand(ctx context.Context, s backend.Conn, mangaID int, sc trackScope, kind trackCommandKind, trackers []backend.Tracker, out trackCommandResult) trackCommandResult {
	var usable []backend.Track
	for _, r := range out.records {
		if _, err := usableTracker(s, trackers, r.TrackerID); err == nil {
			usable = append(usable, r)
		}
	}
	if sc.byWork() {
		return syncWorkTrackCommand(ctx, s, mangaID, sc, kind, usable, out)
	}
	if len(usable) == 0 {
		return out
	}
	var failures []error
	if kind == trackPush {
		chapters, err := s.ChaptersOf(ctx, []int{mangaID})
		if err != nil {
			out.err = incomplete(err, locales.Messages.TrackingErrorMissingChapters)
			return out
		}
		var local []trackingChapter
		for _, ch := range chapters {
			if ch.Manga == mangaID {
				local = append(local, trackingChapter{ch.Number, ch.Read})
			}
		}
		read := readTrackProgress(local)
		for _, record := range usable {
			if read <= record.LastChapterRead {
				continue
			}
			if err := ctx.Err(); err != nil {
				failures = append(failures, err)
				break
			}
			r, err := s.UpdateTrack(ctx, record.ID, backend.TrackPatch{LastChapterRead: &read})
			err = incomplete(err, locales.Messages.TrackingErrorPushUnconfirmed)
			if err == nil {
				err = out.accept(r, mangaID, record.TrackerID, record.ID, record.RemoteID)
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
	} else {
		remote, fresh := 0.0, false
		for _, record := range usable {
			if err := ctx.Err(); err != nil {
				failures = append(failures, err)
				break
			}
			rec, err := s.RefreshTrack(ctx, record.ID)
			err = incomplete(err, locales.Messages.TrackingErrorRecordUnconfirmed)
			if err == nil {
				err = out.accept(rec, mangaID, record.TrackerID, record.ID, record.RemoteID)
				if err == nil && rec.LastChapterRead >= 0 && !math.IsNaN(rec.LastChapterRead) && !math.IsInf(rec.LastChapterRead, 0) {
					remote, fresh = math.Max(remote, rec.LastChapterRead), true
				}
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
		out.changed = 0
		if fresh && remote > 0 && ctx.Err() == nil {
			if err := out.markPulled(ctx, s, mangaID, remote); err != nil {
				failures = append(failures, err)
			}
		}
	}
	out.err = errors.Join(failures...)
	if out.err != nil {
		out.recover(ctx, s, sc, mangaID)
	}
	return out
}

// syncWorkTrackCommand pushes or pulls unified progress for a multi-source work. Use one call per binding and report any conflicting tracker skipped.
// Push through a forward-only endpoint so stale or concurrent pushes cannot roll back tracker progress.
func syncWorkTrackCommand(ctx context.Context, s backend.Conn, mangaID int, sc trackScope, kind trackCommandKind, usable []backend.Track, out trackCommandResult) trackCommandResult {
	wt := s.(backend.WorkTracking)
	var failures []error
	if conflicted := conflictedTrackers(out.records); len(conflicted) > 0 {
		failures = append(failures, catalogError(locales.Messages.TrackingErrorConflict))
		usable = slices.DeleteFunc(usable, func(r backend.Track) bool { return slices.Contains(conflicted, r.TrackerID) })
	}
	if len(usable) > 0 && kind == trackPush {
		u, read, err := workChapters(ctx, s, sc)
		if err != nil {
			out.err = incomplete(err, locales.Messages.TrackingErrorMissingChapters)
			return out
		}
		progress := workTrackProgress(u, read)
		for _, r := range usable {
			if progress <= r.LastChapterRead {
				continue
			}
			if err := ctx.Err(); err != nil {
				failures = append(failures, err)
				break
			}
			w, err := wt.AdvanceWorkTrack(ctx, sc.work, r.TrackerID, r.RemoteID, progress)
			if err := out.acceptWork(ctx, s, sc, mangaID, w, err, r.TrackerID, r.RemoteID, locales.Messages.TrackingErrorPushUnconfirmed); err != nil {
				failures = append(failures, err)
			}
		}
	} else if len(usable) > 0 {
		remote, fresh := 0.0, false
		for _, r := range usable {
			if err := ctx.Err(); err != nil {
				failures = append(failures, err)
				break
			}
			w, err := wt.RefreshWorkTrack(ctx, sc.work, r.TrackerID, r.RemoteID)
			if err := out.acceptWork(ctx, s, sc, mangaID, w, err, r.TrackerID, r.RemoteID, locales.Messages.TrackingErrorRecordUnconfirmed); err != nil {
				failures = append(failures, err)
			} else if n := w.LastChapterRead; n >= 0 && !math.IsNaN(n) && !math.IsInf(n, 0) {
				remote, fresh = math.Max(remote, n), true
			}
		}
		out.changed = 0
		if fresh && remote > 0 && ctx.Err() == nil {
			if err := out.markPulledWork(ctx, s, sc, remote); err != nil {
				failures = append(failures, err)
			}
		}
	}
	out.err = errors.Join(failures...)
	if out.err != nil {
		out.recover(ctx, s, sc, mangaID)
	}
	return out
}

// markPulledWork marks chapters read across sources when their numbers can be matched reliably and the tracker progress covers them.
func (out *trackCommandResult) markPulledWork(ctx context.Context, s backend.Conn, sc trackScope, remote float64) error {
	u, read, err := workChapters(ctx, s, sc)
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorMissingChapters)
	}
	var ids []int
	for _, r := range workPullTargets(u, read, remote) {
		ids = append(ids, r.Chapter)
	}
	if len(ids) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unread, err := s.MarkChapters(ctx, ids, true)
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorPullUnconfirmed)
	}
	out.saved, out.changed = ids, len(ids)
	for _, u := range unread {
		if slices.Contains(sc.members, u.Manga) {
			out.unread = append(out.unread, u)
		}
	}
	return nil
}

// markPulled marks unread chapters whose numbers do not exceed the tracker's progress.
func (out *trackCommandResult) markPulled(ctx context.Context, s backend.Conn, mangaID int, remote float64) error {
	chapters, err := s.ChaptersOf(ctx, []int{mangaID})
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorMissingChapters)
	}
	var ids []int
	for _, ch := range chapters {
		if ch.Manga == mangaID && !ch.Read && ch.Number > 0 && ch.Number <= remote {
			ids = append(ids, ch.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unread, err := s.MarkChapters(ctx, ids, true)
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorPullUnconfirmed)
	}
	out.saved, out.changed = ids, len(ids)
	for _, u := range unread {
		if u.Manga == mangaID {
			out.unread = append(out.unread, u)
		}
	}
	return nil
}

func (a *app) syncTrackProgressMany(ids []int) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || a.conn == nil {
		return
	}
	t := a.trackingData()
	t.discovering++
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		tracked, err := s.TrackedMangas(ctx, ids)
		err = incomplete(err, locales.Messages.TrackingErrorMissingBindings)
		return func() {
			t.discovering--
			if err != nil {
				t.problem = catalogErrorWithCause{func(m locales.Messages) string {
					return m.TrackingAutoSyncError(errorDetail(m, err))
				}, err}
			} else {
				for _, id := range tracked {
					a.enqueueTrack(id, trackCommand{kind: trackPush})
				}
			}
			a.finishTrackingQuit()
		}
	})
}

func (a *app) trackingPending() bool {
	if a.tracking == nil {
		return false
	}
	if a.tracking.discovering > 0 {
		return true
	}
	for _, m := range a.tracking.mangas {
		if m.running || len(m.queue) > 0 {
			return true
		}
	}
	return false
}

func (a *app) quitPending() bool {
	return a.writesPending() || a.trackingPending() || a.migrationActive() || a.libraryWriting || a.workWrites > 0 || a.offlineMoving || a.offlineCleaning || a.metaWrites.busy() || a.tagBusy || len(a.tagQueue) > 0 || a.marks.personal.writing > 0 || a.shelfWrites.unsent() || a.widgetsPending() || a.reading.sending || a.cacheJobsActive() || a.updateBusy() || a.pageCache.activeWork()
}

func (a *app) finishTrackingQuit() {
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}
