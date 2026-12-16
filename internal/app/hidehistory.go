package app

import (
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// hideHistory 把同一天同一部的已加载记录一起隐藏，避免删掉最后一话后又露出前一话。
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
			// 刷新以包含刚保存的元数据，并作废在途翻页请求。
			a.loadHistory(h, false)
			a.homeStale()
			// 「好久没看」认作品身上的最后阅读。各后端移除的含义不同（Suwayomi 记移除时刻，
			// Shiki 删掉阅读时间、最后阅读退回更早一话），按服务端重读，不在本地猜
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

// unhideHistory 只恢复该批次隐藏的章节，不动其它已隐藏记录。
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
