package main

import (
	"errors"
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
	latest := entry.at
	ref := a.personalRef(entry.manga)
	for _, r := range h.rows {
		if a.personalRef(r.manga) == ref && localDay(time.Unix(r.at, 0).In(now.Location())).Equal(day) && !r.hidden {
			ids = append(ids, r.id)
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
			h.hiding = false
			switch {
			case errors.Is(err, backend.ErrAccountUnknown):
				a.fail(a.messages().HistoryUserNotReady())
				return
			case err != nil:
				a.fail(a.messages().HistoryHideFailed(errorDetail(a.messages(), err)))
				return
			}
			// 刷新以包含刚保存的元数据，并作废在途翻页请求。
			a.loadHistory(h, false)
			a.homeStale()
			// 「好久没看」认作品身上的最后阅读。各后端移除的含义不同（Suwayomi 记移除时刻，
			// Shiki 删掉阅读时间、最后阅读退回更早一话），按服务端重读，不在本地猜
			a.loadLibrary()
		}
	})
}
