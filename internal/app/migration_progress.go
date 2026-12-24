package app

import (
	"context"
	"log"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

// unsentProgress returns a function that saves reading progress of a manga the server has not accepted yet: failed writes
// kept for this session and progress queued with local copies. The server copies progress from the old entry, so whatever
// is still missing there would not reach the new one. Like offline replay, it only moves progress forward.
//
// Call it on the UI thread once the migration holds the library write, which keeps the reader from adding more. The
// migration's worker runs the function before reading the old entry.
func (a *app) unsentProgress(id int) func() error {
	s, ctx, gen, turn := a.conn, a.sessionCtx, a.gen, a.progressLock()
	var failed []progress.Write
	for _, w := range a.unsaved.writes {
		if w.Manga == id {
			failed = append(failed, w)
		}
	}
	var queued []offline.Progress
	store := a.offStore()
	if store != nil && store.Owner() == a.account {
		for _, p := range store.Pending() {
			if store.MangaOf(p.Chapter) == id {
				queued = append(queued, p)
			}
		}
	}
	return func() error {
		if len(failed)+len(queued) == 0 {
			return nil
		}
		if err := turn.take(ctx); err != nil {
			return err
		}
		defer turn.release()
		return a.sendUnsent(ctx, s, gen, id, failed, queued, store)
	}
}

func (a *app) sendUnsent(ctx context.Context, s backend.Conn, gen, id int, failed []progress.Write, queued []offline.Progress, store *offline.Store) error {
	d, err := s.MangaDetail(ctx, id, false)
	if err != nil {
		return err
	}
	type state struct {
		page int
		read bool
	}
	known := map[int]state{}
	for _, c := range d.Chapters {
		known[c.ID] = state{c.LastPage, c.Read}
	}
	// send reports whether the server now has p.
	send := func(p offline.Progress) (bool, error) {
		st, ok := known[p.Chapter]
		if !ok {
			return false, nil
		}
		w, ok := replay(p, st.read, st.page)
		if !ok {
			return true, nil
		}
		var saved backend.Unread
		if s.Kind() == backend.Suwayomi {
			// Suwayomi saves a page only after fetching the page list, which the old source may no longer serve. Migration copies
			// just the read flag there, so set that alone.
			if !w.Read {
				return false, nil
			}
			unread, err := s.MarkChapters(ctx, []int{w.Chapter}, true)
			if err != nil {
				return false, err
			}
			if len(unread) != 1 {
				return false, backend.ErrIncomplete
			}
			saved, w.Page = unread[0], st.page
		} else if saved, err = s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At}); err != nil {
			return false, err
		}
		known[w.Chapter] = state{w.Page, st.read || w.Read}
		a.post(func() {
			if gen == a.gen {
				a.savedAt(saved, []int{w.Chapter}, p.At, func(c *chapter) {
					c.lastPage, c.lastReadAt = w.Page, p.At
					c.read = c.read || w.Read
				})
			}
		})
		return true, nil
	}
	for _, w := range failed {
		done, err := send(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: w.At})
		if err != nil {
			return err
		}
		if done {
			a.post(func() {
				if gen == a.gen {
					a.unsaved.settle(w)
				}
			})
		}
	}
	for _, p := range queued {
		if !store.Queued(p) {
			continue // A replay sent it meanwhile.
		}
		done, err := send(p)
		if err != nil {
			return err
		}
		if done {
			if err := store.Settle(p); err != nil {
				log.Printf("Could not drop offline progress sent before a migration: %v", err)
			}
		}
	}
	return nil
}
