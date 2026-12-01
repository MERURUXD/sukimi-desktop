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
	for _, r := range h.rows {
		if r.manga == entry.manga && localDay(time.Unix(r.at, 0).In(now.Location())).Equal(day) && !r.hidden {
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
			// 书库不重读，好久没看认的是作品身上那份移除时刻，跟着补上
			for _, m := range a.mangas {
				if m.id == entry.manga {
					m.readHiddenAt = max(m.readHiddenAt, latest)
				}
			}
		}
	})
}
