package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// hideHistory 把同一天同一部的已加载记录一起隐藏，避免删掉最后一话后又露出前一话。
func (a *app) hideHistory(h *history, entry read, now time.Time) {
	if h.user == nil {
		a.message = a.messages().HistoryUserNotReady()
		return
	}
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
	a.message = ""
	s, ctx := a.session, a.sessionCtx
	key := hiddenKeyPrefix + "." + strconv.Itoa(*h.user)
	value := strconv.FormatInt(latest, 10)
	a.later(func() func() {
		_, err := api.HideHistory(ctx, s, ids, key, value)
		return func() {
			h.hiding = false
			if err != nil {
				a.message = a.messages().HistoryHideFailed(errorDetail(a.messages(), err))
				return
			}
			// 刷新以包含刚保存的元数据，并作废在途翻页请求。
			a.loadHistory(h, 0)
			a.homeStale()
			// 书库不重读，好久没看认的是作品身上那份标记，跟着补上
			for _, m := range a.mangas {
				if m.id == entry.manga {
					m.readHides = append(m.readHides, hideMark{key, latest})
				}
			}
		}
	})
}
