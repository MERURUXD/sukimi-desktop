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

func syncTrackCommand(ctx context.Context, s backend.Conn, mangaID int, kind trackCommandKind, trackers []backend.Tracker, out trackCommandResult) trackCommandResult {
	var usable []backend.Track
	for _, r := range out.records {
		if _, err := usableTracker(s, trackers, r.TrackerID); err == nil {
			usable = append(usable, r)
		}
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
				err = out.accept(r, mangaID, record.TrackerID, record.ID, "")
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
				err = out.accept(rec, mangaID, record.TrackerID, record.ID, "")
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
		out.recover(ctx, s, mangaID)
	}
	return out
}

// markPulled 把话号不超过网站进度的未读章节标成已读。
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
					a.pushTrackProgress(id)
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
	return a.writesPending() || a.trackingPending() || a.migrationActive() || a.offlineMoving || a.metaWrites.busy() || a.tagBusy || len(a.tagQueue) > 0 || a.marks.personal.writing > 0 || a.widgetsPending() || a.reading.sending
}

func (a *app) finishTrackingQuit() {
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}
