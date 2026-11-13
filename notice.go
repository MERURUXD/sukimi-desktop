package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// noticeChapters 是新章节通知的 id：逐部发的后面跟作品 id，合成一条的就是它本身。点了进「更新」。
const noticeChapters = "new-chapters"

// 这么多部以内逐部通知，再多合成一条：一次查出十几部时不刷屏
const noticeEach = 3

type chapterNotice struct{ id, title, body string }

// chapterNotices 把 rows（新的在前）里 since 之后抓到、还没读的章节写成通知。
// 在别处读过的不提醒。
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

// noticeFeed 在更新列表整个重取之后调用：比基线新的章节发通知，基线挪到 newest（这一页里最新的抓取时间，秒）。
// 开机、一轮检查结束、断线重连都会重取列表，所以只挂在这一处。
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

// noticeClicked 在点了系统通知之后调用（窗口已经叫出来）。新章节的通知进「更新」；
// 正在阅读器里或还没登录时不动，只是把窗口叫出来。
func (a *app) noticeClicked(id string) {
	if strings.HasPrefix(id, noticeChapters) && a.screen == screenMain {
		a.section = sectionUpdate
	}
}

// catchUp 在推送断过又连上之后调用：断着的时候（睡眠、断网）服务端可能自己查完了一轮，
// 结束的那条推送收不到。检查时间变了就当一轮结束处理。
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
