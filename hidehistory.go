package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// hideHistory 把同一天同一部的已加载记录一起隐藏，避免删掉最后一话后又露出前一话。
func (a *app) hideHistory(h *history, entry read, now time.Time) {
	if h.user == nil {
		a.message = "还没取得当前账号，无法移除历史记录"
		return
	}
	if h.hiding {
		return
	}
	day := historyDay(entry.at, now)
	ids := []int{}
	latest := entry.at
	for _, r := range h.rows {
		if r.manga == entry.manga && historyDay(r.at, now) == day && !r.hidden {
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
				a.message = "历史记录没移除：" + err.Error()
				return
			}
			// 使正在路上的历史读取作废，重新读取才能包含刚保存的元数据。
			a.loadHistory(h, 0)
			a.homeStale() // 首页的继续阅读也不再显示这条
			// 书库不重读，好久没看认的是作品身上那份标记，跟着补上
			for _, m := range a.mangas {
				if m.id == entry.manga {
					m.readHides = append(m.readHides, hideMark{key, latest})
				}
			}
		}
	})
}
