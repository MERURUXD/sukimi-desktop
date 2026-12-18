package app

import (
	"fmt"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
)

// The reading-stats widget shares Home's stats. Write when loadStats succeeds, then again after missing titles resolve.
// Most Read skips unresolved titles and works hidden by NSFW policy. Ignore Shift+H reveal and store only blurred covers when appropriate.

// statsWidgetWeeks fits the large widget heatmap and is sufficient for a five-week month lookback.
const statsWidgetWeeks = 20

func (a *app) writeStatsWidget(p *homePage) {
	if a.widgets == nil || a.account.Key() == "" || !p.stats.loaded {
		return
	}
	in := a.widgetInputs()
	if (in.hide || in.blur) && a.nsfwPending() {
		return
	}
	sum := a.homeStatsSum(p)
	data := statsSnapshot(sum, a.now)
	var top widgetsnap.StatsTop
	var covers []widgetCover
	for _, w := range sum.Top {
		if m := a.statShown(w.Manga, w.Sources, func(m *manga) bool { return !(in.hide && a.isNSFW(m)) }); m != nil {
			top = widgetsnap.StatsTop{Manga: m.id, Title: m.title, N: w.N, Sensitive: in.blur && a.isNSFW(m)}
			covers = []widgetCover{{m.id, m.coverSrc(), top.Sensitive}}
			break
		}
	}
	key := fmt.Sprint(linkAccount(a.account), in.lang, p.stats.seq, data, top, covers)
	if key == a.statsLast {
		return
	}
	a.statsLast = key
	a.writeWidget(widgetsnap.Stats, covers, func(got []coverGot) any {
		if len(got) > 0 {
			top.Cover = got[0].name
			top.Sensitive = top.Sensitive && top.Cover != ""
			data.Top = &top
		}
		return data
	})
}

// statsSnapshot takes the most recent statsWidgetWeeks from Home's annual heatmap, starting on Monday and ending today.
func statsSnapshot(s home.Stats, now time.Time) widgetsnap.StatsData {
	start := max(s.Today-(int(now.Weekday())+6)%7-(statsWidgetWeeks-1)*7, 0)
	return widgetsnap.StatsData{
		From:      s.Day(start).Format(time.DateOnly),
		Heat:      append([]int{}, s.Heat[start:s.Today+1]...),
		WeekWorks: len(s.WeekWorks),
		Streak:    s.Streak,
		Longest:   s.Longest,
	}
}
