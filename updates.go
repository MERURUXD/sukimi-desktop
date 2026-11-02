package main

import (
	"encoding/json"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// subscribe 订阅书库更新进度，用来验证实时推送连得上。
func (a *app) subscribe() {
	live := a.session.Live()
	gen, ctx := a.gen, a.sessionCtx
	live.OnState = func(up bool) {
		a.post(func() {
			if gen == a.gen {
				a.live = up
			}
		})
	}
	go live.Subscribe(ctx, api.LibraryUpdateStatus_Operation, nil, func(data json.RawMessage) {
		var r api.LibraryUpdateStatusResponse
		if json.Unmarshal(data, &r) != nil {
			return
		}
		job := r.LibraryUpdateStatusChanged.JobsInfo
		a.post(func() {
			if gen == a.gen {
				a.job = &job
			}
		})
	})
}

func (a *app) updatesView(c *ui.Context) {
	t := c.Theme()
	status := "实时推送未连接"
	if a.live {
		status = "实时推送已连接"
	}
	ui.Text(c, status).FontSize(12).TextColor(t.TextMuted)
	switch {
	case a.job == nil:
		ui.Text(c, "还没有收到书库更新的推送").TextColor(t.TextMuted)
	case a.job.IsRunning:
		ui.Textf(c, "书库更新中：%d / %d", a.job.FinishedJobs, a.job.TotalJobs)
	default:
		ui.Text(c, "书库更新已结束")
	}
}
