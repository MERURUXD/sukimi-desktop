package app

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
)

// Followed Updates shares the Home week and calendar data. Write after loadWeek; completing an update check, leaving the reader, or marking read triggers a refresh.
// Omit titles hidden on Home and write only blurred covers when blurring applies, as in Continue Reading.

// updatesWidgetWorks limits titles on medium and large widgets. Keep a separate pool of the same size for the favorites-only view.
const updatesWidgetWorks = 3

func (a *app) writeUpdatesWidget(p *homePage) {
	if a.widgets == nil || a.account.Key() == "" || !p.week.loaded {
		return
	}
	in := a.widgetInputs()
	if a.widgetsWait(in) {
		return
	}
	// Use persisted hiding preferences, not weekUps: the Shift+H reveal applies only inside the app, not on the desktop.
	ups := slices.DeleteFunc(slices.Clone(p.week.ups), func(u home.Update) bool { return a.offHome(a.weekManga(p, u.Manga)) })
	picked := a.remindShelves()
	if a.remindLoading() && slices.ContainsFunc(picked, a.shelfUnread) {
		return // Written once the shelves are read.
	}
	data := updatesSnapshot(ups, func(id int) bool { return a.onAnyShelf(picked, id) }, a.personalRepresentative, a.now)
	data.FavName = a.remindName(a.messages())
	if u := a.updates; u != nil {
		data.Checked = u.lastCheck
	}
	covers := make([]widgetCover, len(data.Works))
	for i := range data.Works {
		it := &data.Works[i]
		m := a.weekManga(p, it.Manga)
		it.Title, it.Sensitive = m.title, a.coverHidden(m)
		covers[i] = widgetCover{it.Manga, m.coverSrc(), it.Sensitive}
	}
	// Write on a new fetch seq so snapshot timestamps stay current. A reading-only rev change is not a new fetch.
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

// updatesSnapshot bins new chapters by local day from the earlier of the calendar's first cell and the start of the rolling seven-day window through today.
// Pick works with unread updates this week, grouping source entries by representative, and link to the earliest unread chapter in that week.
// Treat a slightly future timestamp as today, matching Home.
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

// civilDays measures the difference between the inputs' local calendar dates without daylight-saving offsets.
func civilDays(a, b time.Time) int {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return int(time.Date(by, bm, bd, 12, 0, 0, 0, time.UTC).Sub(time.Date(ay, am, ad, 12, 0, 0, 0, time.UTC)) / (24 * time.Hour))
}
