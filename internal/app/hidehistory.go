package app

import (
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// hideHistory hides all loaded records for the same title and day so an earlier chapter does not replace the one removed.
func (a *app) hideHistory(h *history, entry read, now time.Time) {
	if h.hiding {
		return
	}
	day := localDay(time.Unix(entry.at, 0).In(now.Location()))
	ids := []int{}
	seen := map[int]bool{}
	latest := entry.at
	ref := a.personalRef(entry.manga)
	for _, r := range h.rows {
		if a.personalRef(r.manga) == ref && localDay(time.Unix(r.at, 0).In(now.Location())).Equal(day) && !r.hidden {
			if !seen[r.id] {
				seen[r.id] = true
				ids = append(ids, r.id)
			}
			latest = max(latest, r.at)
		}
	}
	if len(ids) == 0 {
		return
	}
	h.hiding = true
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.HideHistory(ctx, ids, latest)
		return func() {
			defer a.finishHistoryWrite(h)
			switch {
			case errors.Is(err, backend.ErrAccountUnknown):
				a.fail(a.messages().HistoryUserNotReady())
				return
			case err != nil:
				a.fail(a.messages().HistoryHideFailed(errorDetail(a.messages(), err)))
				return
			}
			for i := range h.rows {
				if seen[h.rows[i].id] {
					h.rows[i].hidden = true
				}
			}
			h.rev++
			// Refresh to include the saved metadata and invalidate any pending pagination.
			a.loadHistory(h, false)
			a.homeStale()
			// Away notices depend on the title's last-read time. The backends differ: Suwayomi keeps a hide timestamp,
			// while Shiki removes the read timestamp, which may expose an earlier last read. Reread the server instead of guessing locally.
			a.loadLibrary()

			msg := a.messages().HistoryHiddenCount(len(ids))
			if s.Kind() == backend.Shiki {
				a.say(msg)
				return
			}
			batch := slices.Clone(ids)
			a.sayAction(msg, a.messages().SettingsUndo(), undoLife, func() {
				a.unhideHistory(h, batch)
			})
		}
	})
}

func (a *app) finishHistoryWrite(h *history) {
	h.hiding = false
	if ids := h.pendingUndo; len(ids) > 0 {
		h.pendingUndo = nil
		a.unhideHistory(h, ids)
	}
}

// unhideHistory restores only the records hidden by that batch, leaving other hidden entries alone.
func (a *app) unhideHistory(h *history, ids []int) {
	if h.hiding {
		h.pendingUndo = append(h.pendingUndo, ids...)
		return
	}
	h.hiding = true
	s, ctx := a.conn, a.sessionCtx
	batch := slices.Clone(ids)
	a.later(func() func() {
		err := s.HideHistory(ctx, batch, 0)
		return func() {
			defer a.finishHistoryWrite(h)
			switch {
			case errors.Is(err, backend.ErrAccountUnknown):
				a.fail(a.messages().HistoryUserNotReady())
				return
			case err != nil:
				a.fail(a.messages().HistoryHideFailed(errorDetail(a.messages(), err)))
				return
			}
			if a.history == h {
				a.loadHistory(h, false)
			} else if a.history != nil {
				a.history.stale = true
			}
			a.homeStale()
			a.loadLibrary()
		}
	})
}
