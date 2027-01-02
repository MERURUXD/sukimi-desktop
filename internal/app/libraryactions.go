package app

import (
	"log"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func (a *app) startLibraryAction() bool {
	if a.libraryWriting {
		return false
	}
	// Shelf writes do not disable controls, so say why nothing happened.
	if a.shelfWrites.busy[shelfLaneLibrary] {
		a.say(a.messages().LibraryStillRefreshing())
		return false
	}
	// Cached categories and membership may be stale. Do not base edits on the snapshot and overwrite changes made elsewhere.
	if a.libraryStale {
		a.say(a.messages().LibraryStillRefreshing())
		return false
	}
	if a.writesPending() {
		a.say(a.messages().LibrarySaveProgressPending())
		return false
	}
	if a.detail != nil && a.detail.loading {
		a.say(a.messages().LibraryLoadingChapters())
		return false
	}
	a.libraryWriting = true
	return true
}

// endLibraryWrite finishes a write and restarts any library reload deferred while it ran.
// Centralize the restart here so no caller silently drops a reload, such as one needed for checkAway on window return.
func (a *app) endLibraryWrite() {
	a.libraryWriting = false
	a.kickShelfWrites()
	if a.unsaved.pendingResend {
		// Run after the current callback completes so explicit marks can forget superseded entries first.
		a.later(func() func() { return a.resumeDeferredResend })
	}
	if a.quitting == quitFlushing {
		// Check once the current callback is done, as it may start follow-up writes such as tracking sync.
		a.later(func() func() { return a.settleQuit })
	}
	if !a.libraryPending && !a.shelfWrites.awaitingLibrary() {
		return
	}
	a.libraryPending = false
	a.loadLibrary()
}

func (a *app) startLibraryWrite() bool {
	if !a.startLibraryAction() {
		return false
	}
	if a.cancelLibraryLoad() || a.busy && a.similarInfo != nil && a.similarInfo.recheckWork {
		// Replay the superseded library load once the write finishes so an in-flight initial load,
		// remote-change refresh, or pending work regrouping is never silently dropped.
		a.libraryPending = true
	}
	a.libraryQuery++
	a.cancelReaderRequest()
	a.readerRequest++
	a.busy = false
	return true
}

func (a *app) markLibrary(ids []int, read bool) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	a.removeConfirm = nil
	s, ctx, turn, store := a.conn, a.sessionCtx, a.progressLock(), a.offStore()
	a.later(func() func() {
		if turn.take(ctx) != nil {
			return a.endLibraryWrite // The session is over.
		}
		defer turn.release()
		states, err := s.ChaptersOf(ctx, ids)
		var result []backend.Unread
		byManga := map[int][]int{}
		if err == nil {
			var chapters []int
			for _, ch := range states {
				if ch.Read != read || !read && ch.LastPage > 0 {
					chapters = append(chapters, ch.ID)
					byManga[ch.Manga] = append(byManga[ch.Manga], ch.ID)
				}
			}
			if len(chapters) > 0 {
				if err = ctx.Err(); err == nil {
					result, err = s.MarkChapters(ctx, chapters, read)
				}
			}
			if err == nil && store != nil {
				// Including chapters the server already had as marked: replaying their queued progress would undo the mark.
				all := make([]int, len(states))
				for i, ch := range states {
					all[i] = ch.ID
				}
				if err := store.MarkChapters(all, read, time.Now().Unix()); err != nil {
					log.Printf("Could not apply offline chapter marks: %v", err)
				}
			}
		}
		return func() {
			defer a.endLibraryWrite()
			if err != nil {
				a.fail(a.messages().LibraryMarkFailed(errorDetail(a.messages(), err)))
				return
			}
			a.unsaved.forgetManga(ids) // Including chapters the server already had as marked.
			if result != nil {
				for _, u := range result {
					a.saved(u, byManga[u.Manga], func(ch *chapter) {
						ch.read = read
						if !read {
							ch.lastPage = 0
						}
					})
				}
				if read {
					var trackedIDs []int
					for id := range byManga {
						trackedIDs = append(trackedIDs, id)
					}
					a.syncTrackProgressMany(trackedIDs)
				}
			}
			if a.picking {
				a.togglePicking()
			}
		}
	})
}

const removeArm = 3 * time.Second

// armedJustNow reports whether an arm lasting removeArm and ending at until is younger than
// repeatClickTime. Here the confirmation is the same control pressed again, so the second click of
// a double-click would otherwise confirm what was never read. A press that soon arms afresh, so rapid
// repeats keep waiting.
func armedJustNow(now, until time.Time) bool {
	return now.Before(until.Add(repeatClickTime - removeArm))
}

func (a *app) askRemoveLibrary(ids []int) {
	if a.libraryWriting || len(ids) == 0 {
		return
	}
	if !a.removalConfirmed(ids) {
		a.armRemoval(ids)
		// The notice and confirmation expire together. Clicking after dismissal begins a new confirmation.
		message := a.messages().LibraryRemoveConfirmation()
		if a.workEditor != nil && slices.ContainsFunc(ids, func(id int) bool {
			card := a.shelfWorks[id]
			return card != nil && card.work.multi()
		}) {
			message = a.messages().LibraryRemoveWorkConfirmation()
		}
		a.sayArm(message, toastDelete)
		return
	}
	if armedJustNow(a.now, a.removeUntil) {
		a.removeUntil = a.now.Add(removeArm)
		return
	}
	a.removeConfirm = nil
	a.removeLibrary(ids)
}

// armRemoval starts the window in which a second choice removes ids.
func (a *app) armRemoval(ids []int) {
	if a.libraryWriting || len(ids) == 0 {
		return
	}
	selection := a.librarySelection(ids)
	a.removeConfirm = &selection
	a.removeUntil = a.now.Add(removeArm)
}

func (a *app) removalConfirmed(ids []int) bool {
	prev := a.removeConfirm
	if prev == nil || len(ids) == 0 || !a.now.Before(a.removeUntil) {
		return false
	}
	// Another device may join the same source entry to a different work between the two clicks.
	current := a.librarySelection(ids)
	return slices.Equal(prev.ids, current.ids) && slices.Equal(prev.targets, current.targets)
}

func (a *app) removeLibrary(ids []int) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	s, ctx := a.conn, a.sessionCtx
	selection := a.librarySelection(ids)
	a.later(func() func() {
		var err error
		if selection.editor != nil {
			err = selection.editor.EditWorkLibrary(ctx, backend.WorkLibraryEdit{Targets: selection.targets, Action: "remove"})
		} else {
			err = s.RemoveFromLibrary(ctx, selection.ids)
		}
		return func() {
			a.endLibraryWrite()
			if selection.editor != nil {
				defer a.refreshLibraryEdit(selection.targets)
			}
			if err != nil {
				a.fail(a.messages().LibraryRemoveFailed(errorDetail(a.messages(), err)))
				return
			}
			a.droppedWorks(ids, selection.targets)
			a.removeConfirm = nil
			if a.picking {
				a.togglePicking()
			}
		}
	})
}

// droppedWorks also covers the other sources of the works targets stand for.
func (a *app) droppedWorks(ids []int, targets []backend.WorkLibraryTarget) {
	removed := slices.Clone(ids)
	for _, target := range targets {
		if card := a.shelfWorks[target.MangaID]; card != nil {
			removed = append(removed, card.work.MangaIDs...)
			for _, id := range card.work.MangaIDs {
				delete(a.shelfWorks, id)
			}
		}
	}
	a.droppedFromLibrary(removed)
	a.loadSimilarLinks()
}

// droppedFromLibrary records server-confirmed removals, keeping temporary entry objects so the UI need not wait for reload.
func (a *app) droppedFromLibrary(ids []int) {
	removed := map[int]bool{}
	if a.removedLibrary == nil {
		a.removedLibrary = map[int]bool{}
	}
	for _, id := range ids {
		removed[id] = true
		a.removedLibrary[id] = true
	}
	if a.strays == nil {
		a.strays = map[int]*manga{}
	}
	for _, m := range a.mangas {
		if removed[m.id] {
			a.strays[m.id] = m
		}
	}
	a.mangas = slices.DeleteFunc(a.mangas, func(m *manga) bool { return removed[m.id] })
	a.indexTags()
	a.trimSimilarMatches()
	a.pruneSimilarLinks() // Undoing a link reloads the new work assignments before reading bindings.
	a.homeStale()         // Updates includes only library titles. Mark its feed stale after removal so it can refetch.
}
