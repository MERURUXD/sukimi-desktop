package main

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
)

// 「追更新」与首页「这一周」、月历同源：loadWeek 取到就写（检查更新一轮结束、离开阅读器、标记已读都会让它重取），
// 首页隐藏的敏感作品不算，模糊时只写模糊后的封面，同「继续阅读」。

// updatesWidgetWorks 是中、大号列出的作品数；特别关心另挑这么多部，范围切到只看特别关心时用。
const updatesWidgetWorks = 3

func (a *app) writeUpdatesWidget(p *homePage) {
	if a.widgets == nil || a.account.Key() == "" || !p.week.loaded {
		return
	}
	in := a.widgetInputs()
	if (in.hide || in.blur) && a.nsfwPending() {
		return
	}
	// 按持久的隐藏设置筛，不用 weekUps：Shift + H 临时显示只管应用里，不该漏到桌面上
	ups := p.week.ups
	if in.hide {
		ups = slices.DeleteFunc(slices.Clone(ups), func(u home.Update) bool { return a.isNSFW(a.weekManga(p, u.Manga)) })
	}
	fav := a.markTimes(marks.Favorite)
	data := updatesSnapshot(ups, func(id int) bool { _, ok := fav[id]; return ok }, a.personalRepresentative, a.now)
	if u := a.updates; u != nil {
		data.Checked = u.lastCheck
	}
	covers := make([]widgetCover, len(data.Works))
	for i := range data.Works {
		it := &data.Works[i]
		m := a.weekManga(p, it.Manga)
		it.Title, it.Sensitive = m.title, in.blur && a.isNSFW(m)
		covers[i] = widgetCover{it.Manga, m.coverSrc(), it.Sensitive}
	}
	// 换了一次取数（seq）仍要写，快照的更新时间才跟得上；只是阅读记录刷新了（rev）不算
	key := fmt.Sprint(linkAccount(a.account), in.lang, p.week.seq, data, covers)
	if key == a.updatesLast {
		return
	}
	a.updatesLast = key
	a.writeWidget(widgetsnap.Updates, covers, func(got []coverGot) any {
		for i := range data.Works {
			it := &data.Works[i]
			it.Cover = got[i].name
			it.Sensitive = it.Sensitive && it.Cover != ""
		}
		return data
	})
}

// updatesSnapshot 把新章节按本地日期分到月历起点（本月 1 号与最近 7 天里较早的那天）到今天的每一格，
// 再挑出本周有未读新章节的作品：同一部作品的多个图源合为一行（representative），点开去本周最早一话未读的。
// 略超前于 now 的时间算今天，同首页。
func updatesSnapshot(ups []home.Update, favorite func(int) bool, representative func(int) int, now time.Time) widgetsnap.UpdatesData {
	loc := now.Location()
	from := time.Unix(home.Since(now, true), 0).In(loc)
	n := civilDays(from, now) + 1
	data := widgetsnap.UpdatesData{From: from.Format(time.DateOnly), Days: make([]widgetsnap.UpdatesDay, n), Works: []widgetsnap.UpdatesWork{}}
	type dayWork struct{ day, work int }
	seen, seenFav := map[dayWork]bool{}, map[dayWork]bool{}
	type work struct {
		widgetsnap.UpdatesWork
		first int64
	}
	works := map[int]*work{}
	for _, u := range ups {
		if u.At <= 0 {
			continue
		}
		i := min(civilDays(from, time.Unix(u.At, 0).In(loc)), n-1)
		if i < 0 {
			continue
		}
		fav, id := favorite(u.Manga), representative(u.Manga)
		d, k := &data.Days[i], dayWork{i, id}
		d.Chapters++
		if !seen[k] {
			seen[k] = true
			d.Works++
		}
		if fav {
			d.FavChapters++
			if !seenFav[k] {
				seenFav[k] = true
				d.FavWorks++
			}
		}
		data.Last = max(data.Last, u.At)
		if u.Read {
			continue
		}
		d.Unread++
		if fav {
			d.FavUnread++
		}
		if i < n-home.WeekDays {
			continue
		}
		w := works[id]
		if w == nil {
			w = &work{}
			works[id] = w
		}
		w.Unread = append(w.Unread, widgetsnap.UnreadChapter{ID: u.ChapterID, At: u.At})
		w.Favorite = w.Favorite || fav
		if w.first == 0 || u.At < w.first {
			w.first, w.Manga = u.At, u.Manga
		}
		if u.At > w.At {
			w.At, w.Latest = u.At, u.Chapter
		}
	}
	all := make([]*work, 0, len(works))
	for _, w := range works {
		all = append(all, w)
	}
	slices.SortFunc(all, func(x, y *work) int { return cmp.Or(cmp.Compare(y.At, x.At), cmp.Compare(x.Manga, y.Manga)) })
	favs := 0
	for i, w := range all {
		keep := i < updatesWidgetWorks
		if w.Favorite {
			keep = keep || favs < updatesWidgetWorks
			favs++
		}
		if keep {
			slices.SortFunc(w.Unread, func(x, y widgetsnap.UnreadChapter) int {
				return cmp.Or(cmp.Compare(x.At, y.At), cmp.Compare(x.ID, y.ID))
			})
			data.Works = append(data.Works, w.UpdatesWork)
		}
	}
	return data
}

// civilDays 是从 a 那天到 b 那天隔了几个日历日（按各自的本地日期，不受夏令时影响）。
func civilDays(a, b time.Time) int {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return int(time.Date(by, bm, bd, 12, 0, 0, 0, time.UTC).Sub(time.Date(ay, am, ad, 12, 0, 0, 0, time.UTC)) / (24 * time.Hour))
}
