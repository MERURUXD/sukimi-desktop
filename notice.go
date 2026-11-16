package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

const noticeChapters = "new-chapters"

// 超过此数量合并为一条汇总通知，避免刷屏。
const noticeEach = 3

type chapterNotice struct{ id, title, body string }

// rows 须按抓取时间降序排列（新的在前）。
func chapterNotices(rows []update, since int64) []chapterNotice {
	type group struct {
		first update
		n     int
	}
	var groups []*group
	at := map[int]*group{}
	for _, r := range rows {
		if r.fetched <= since || r.read {
			continue
		}
		g := at[r.manga]
		if g == nil {
			g = &group{first: r}
			at[r.manga] = g
			groups = append(groups, g)
		}
		g.n++
	}
	if len(groups) > noticeEach {
		var titles []string
		for _, g := range groups[:noticeEach] {
			titles = append(titles, g.first.title)
		}
		return []chapterNotice{{noticeChapters, strconv.Itoa(len(groups)) + " 部漫画有新章节", strings.Join(titles, "、") + " 等"}}
	}
	var out []chapterNotice
	for _, g := range groups {
		body := "新章节：" + g.first.name
		if g.n > 1 {
			body += " 等 " + strconv.Itoa(g.n) + " 话"
		}
		out = append(out, chapterNotice{noticeChapters + "-" + strconv.Itoa(g.first.manga), g.first.title, body})
	}
	return out
}

// 仅挂在全量重取列表之后（开机、检查结束、重连均经此），newest 为秒级时间戳。
func (a *app) noticeFeed(rows []update, newest int64) {
	// 检查到一半时先不算：这一轮结束还会重取，到时一起提醒
	if a.job != nil && a.job.running {
		return
	}
	since := a.cfg.NoticeSince
	// 列表是空的也记一个基线，之后的第一批新章节才不会被当成「头一次」
	newest = max(newest, 1)
	if newest <= since {
		return
	}
	// 关着提醒、人就在窗口前时也照样挪基线：不然之后会把攒下的旧章节一口气倒出来
	a.cfg.NoticeSince = newest
	a.saveConfig()
	// since 为 0 是头一次连这台服务端：只记基线，不把已有的更新都提醒一遍
	if since == 0 || !a.cfg.chapterNotice() || a.shell.notify == nil {
		return
	}
	if a.shell.focused != nil && a.shell.focused() {
		return
	}
	for _, n := range chapterNotices(rows, since) {
		a.shell.notify(n.id, n.title, n.body)
	}
}

func (a *app) noticeClicked(id string) {
	if strings.HasPrefix(id, noticeChapters) && a.screen == screenMain {
		a.section = sectionUpdate
	}
}

// 推送断线期间服务端可能已自发完成一轮更新检查，重连后靠对比检查时间补查。
func (a *app) catchUp() {
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		st, err := api.UpdateStatus(ctx, s)
		if err != nil {
			return nil
		}
		last, err := api.LastUpdate(ctx, s)
		if err != nil {
			return nil
		}
		return func() {
			was := a.job != nil && a.job.running
			j := st.LibraryUpdateStatus.JobsInfo
			a.jobChanged(updateJob{j.IsRunning, j.FinishedJobs, j.TotalJobs})
			at, _ := strconv.ParseInt(last.LastUpdateTimestamp.Timestamp, 10, 64)
			// 还在查的等它结束；刚才 jobChanged 已经当结束处理过的不再来一遍
			if u := a.updates; u != nil && !was && !j.IsRunning && at != u.lastCheck {
				a.roundEnded()
			}
		}
	})
}
