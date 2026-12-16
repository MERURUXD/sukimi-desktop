package app

import (
	"fmt"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
)

// 「阅读统计」与首页阅读统计同源：loadStats 取到就写，作品书名补齐后再写一次。
// 「读得最多」跳过还没取到书名的作品与按设置隐藏的敏感作品（不认 Shift + H 临时显示，同「追更新」）；模糊时只写模糊后的封面。

// statsWidgetWeeks 是大号热力图的周数，也够月范围回看 5 周。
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

// statsSnapshot 从首页一年的热力图里截出最近 statsWidgetWeeks 周（第一格是周一）到今天。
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
