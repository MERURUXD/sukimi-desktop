package main

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.LibraryChapterStates(ctx, s, ids)
		var result *api.MarkChaptersResponse
		if err == nil {
			var chapters []int
			for _, ch := range r.Chapters.Nodes {
				if ch.User.IsRead != read || !read && ch.User.LastPageRead > 0 {
					chapters = append(chapters, ch.Id)
				}
			}
			var page *int
			if !read {
				zero := 0
				page = &zero
			}
			if len(chapters) > 0 {
				if err = ctx.Err(); err == nil {
					result, err = api.MarkChapters(ctx, s, chapters, read, page)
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
				byManga := map[int][]int{}
				counts := map[int]int{}
				for _, ch := range result.UpdateChapters.Chapters {
					m := ch.Manga
					byManga[m.Id] = append(byManga[m.Id], ch.Id)
					counts[m.Id] = m.User.UnreadCount
				}
				for id, chapters := range byManga {
					a.saved(unreadCount{id, counts[id]}, chapters, func(ch *chapter) {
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
		a.removeConfirm = slices.Clone(ids)
		a.removeUntil = time.Now().Add(removeArm)
		// 提示和确认的时限一样长：提示收起了，再点就是重新开始
		a.sayFor(a.messages().LibraryRemoveConfirmation(), removeArm)
		return
	}
	a.removeLibrary(ids)
}

func (a *app) removalConfirmed(ids []int) bool {
	return len(ids) > 0 && slices.Equal(a.removeConfirm, ids) && time.Now().Before(a.removeUntil)
}

func (a *app) removeLibrary(ids []int) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.RemoveLibraryMangas(ctx, s, ids)
		return func() {
			a.endLibraryWrite()
			if err != nil {
				a.fail(a.messages().LibraryRemoveFailed(errorDetail(a.messages(), err)))
				return
			}
			removed := map[int]bool{}
			if a.removedLibrary == nil {
				a.removedLibrary = map[int]bool{}
			}
			for _, m := range r.UpdateMangas.Mangas {
				if !m.User.InLibrary {
					removed[m.Id] = true
					a.removedLibrary[m.Id] = true
				}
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
			a.homeStale() // 更新页仅展示书库内作品，移出后需标记陈旧以重取
			a.removeConfirm = nil
			if a.picking {
				a.togglePicking()
			}
		}
	})
}
