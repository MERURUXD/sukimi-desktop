package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func (a *app) startLibraryAction() bool {
	if a.libraryWriting {
		return false
	}
	// 快照里的分类、在不在书库可能已经过时，按它改会盖掉别处的改动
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

// endLibraryWrite 结束一次书库写。写期间被挡下的重载在这里补跑，
// 不能只在某个调用点补，否则任何一处漏掉都会静默吞掉一次重载（如回到窗口时的 checkAway）。
func (a *app) endLibraryWrite() {
	a.libraryWriting = false
	if !a.libraryPending {
		return
	}
	a.libraryPending = false
	a.loadLibrary()
}

func (a *app) startLibraryWrite() bool {
	if !a.startLibraryAction() {
		return false
	}
	a.libraryQuery++
	a.readerRequest++
	a.busy = false
	return true
}

func (a *app) markLibrary(ids []int, read bool) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	a.removeConfirm = nil
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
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
		}
		return func() {
			a.endLibraryWrite()
			if err != nil {
				a.fail(a.messages().LibraryMarkFailed(errorDetail(a.messages(), err)))
				return
			}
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

func (a *app) askRemoveLibrary(ids []int) {
	if a.libraryWriting || len(ids) == 0 {
		return
	}
	if !a.removalConfirmed(ids) {
		selection := a.librarySelection(ids)
		a.removeConfirm = &selection
		a.removeUntil = a.now.Add(removeArm)
		// 提示和确认的时限一样长：提示收起了，再点就是重新开始
		message := a.messages().LibraryRemoveConfirmation()
		if a.workEditor != nil && slices.ContainsFunc(ids, func(id int) bool {
			card := a.shelfWorks[id]
			return card != nil && card.work.multi()
		}) {
			message = a.messages().LibraryRemoveWorkConfirmation()
		}
		a.sayFor(message, removeArm)
		return
	}
	a.removeLibrary(ids)
}

func (a *app) removalConfirmed(ids []int) bool {
	prev := a.removeConfirm
	if prev == nil || len(ids) == 0 || !a.now.Before(a.removeUntil) {
		return false
	}
	// 两次点击之间其他设备可能已把同一个来源并入另一部作品。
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
			removed := slices.Clone(ids)
			if selection.editor != nil {
				for _, target := range selection.targets {
					if card := a.shelfWorks[target.MangaID]; card != nil {
						removed = append(removed, card.work.MangaIDs...)
						for _, id := range card.work.MangaIDs {
							delete(a.shelfWorks, id)
						}
					}
				}
			}
			a.droppedFromLibrary(removed)
			a.removeConfirm = nil
			if a.picking {
				a.togglePicking()
			}
		}
	})
}

// droppedFromLibrary 记下服务端已移出书库的条目：留作临时对象，界面不必等重载。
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
	a.leaveEmptyLibraryCategory()
	a.homeStale() // 更新页仅展示书库内作品，移出后需标记陈旧以重取
}
