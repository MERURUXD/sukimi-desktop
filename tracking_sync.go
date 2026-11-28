package main

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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

func syncTrackCommand(ctx context.Context, s *api.Session, mangaID int, kind trackCommandKind, trackers []api.TrackerFields, out trackCommandResult) trackCommandResult {
	var usable []api.TrackRecordFields
	for _, r := range out.records {
		if _, err := usableTracker(trackers, r.TrackerId); err == nil {
			usable = append(usable, r)
		}
	}
	if len(usable) == 0 {
		return out
	}
	var failures []error
	if kind == trackPush {
		chapters, err := api.TrackingChapters(ctx, trackingClient{s}, mangaID)
		if err == nil && chapters.Chapters.Nodes == nil {
			err = catalogError(locales.Messages.TrackingErrorMissingChapters)
		}
		if err != nil {
			out.err = err
			return out
		}
		var local []trackingChapter
		for _, ch := range chapters.Chapters.Nodes {
			local = append(local, trackingChapter{ch.ChapterNumber, ch.User.IsRead})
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
			r, err := api.UpdateTrack(ctx, trackingClient{s}, api.UpdateTrackInput{RecordId: record.Id, LastChapterRead: &read})
			if err == nil {
				if r.UpdateTrack.TrackRecord == nil {
					err = catalogError(locales.Messages.TrackingErrorPushUnconfirmed)
				} else {
					err = out.accept(r.UpdateTrack.TrackRecord.TrackRecordFields, mangaID, record.TrackerId, record.Id, "")
				}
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
			r, err := api.FetchTrack(ctx, trackingClient{s}, record.Id)
			if err == nil {
				rec := r.FetchTrack.TrackRecord.TrackRecordFields
				err = out.accept(rec, mangaID, record.TrackerId, record.Id, "")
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
			r, err := api.TrackingChapters(ctx, trackingClient{s}, mangaID)
			if err == nil && r.Chapters.Nodes == nil {
				err = catalogError(locales.Messages.TrackingErrorMissingChapters)
			}
			if err == nil {
				var ids []int
				for _, ch := range r.Chapters.Nodes {
					if !ch.User.IsRead && ch.ChapterNumber > 0 && ch.ChapterNumber <= remote {
						ids = append(ids, ch.Id)
					}
				}
				if len(ids) > 0 {
					if err = ctx.Err(); err == nil {
						out.saved, err = api.MarkChapters(ctx, trackingClient{s}, ids, true, nil)
						if err == nil {
							err = confirmedTrackChapters(out.saved, mangaID, ids)
							if err == nil {
								out.changed = len(ids)
							}
						}
						if err != nil {
							out.saved = nil
						}
					}
				}
			}
			if err != nil {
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

func confirmedTrackChapters(r *api.MarkChaptersResponse, mangaID int, ids []int) error {
	if r == nil || r.UpdateChapters == nil || len(r.UpdateChapters.Chapters) != len(ids) {
		return catalogError(locales.Messages.TrackingErrorPullUnconfirmed)
	}
	seen := map[int]bool{}
	for _, ch := range r.UpdateChapters.Chapters {
		if !slices.Contains(ids, ch.Id) || seen[ch.Id] || ch.Manga.Id != mangaID || !ch.User.IsRead {
			return catalogError(locales.Messages.TrackingErrorPullMismatch)
		}
		seen[ch.Id] = true
	}
	return nil
}

func (a *app) syncTrackProgressMany(ids []int) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || a.session == nil {
		return
	}
	t := a.trackingData()
	t.discovering++
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.TrackedMangaIds(ctx, trackingClient{s}, ids)
		if err == nil && r.TrackRecords.Nodes == nil {
			err = catalogError(locales.Messages.TrackingErrorMissingBindings)
		}
		return func() {
			t.discovering--
			if err != nil {
				t.problem = catalogErrorWithCause{func(m locales.Messages) string {
					return m.TrackingAutoSyncError(errorDetail(m, err))
				}, err}
			} else {
				seen := map[int]bool{}
				for _, record := range r.TrackRecords.Nodes {
					if !seen[record.MangaId] && slices.Contains(ids, record.MangaId) {
						seen[record.MangaId] = true
						a.pushTrackProgress(record.MangaId)
					}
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
	return a.writesPending() || a.trackingPending() || a.migrationActive() || a.metaWrites.busy() || a.tagBusy || len(a.tagQueue) > 0
}

func (a *app) finishTrackingQuit() {
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}
