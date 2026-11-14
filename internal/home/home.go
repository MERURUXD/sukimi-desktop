// Package home 是首页的纯规则：继续阅读挑哪几部、读到哪、好久没看和还没开始读怎么算、
// 随机推荐怎么挑、模块怎么排。规则照抄网页版 features/home（reading.ts、picks.ts、preferences.ts），
// 不共用代码。时间都是秒。
package home

import (
	"strconv"
)

// StaleDays 天以上没打开的，从「继续阅读」挪到「好久没看」。
const StaleDays = 14

const staleSec = StaleDays * 86400

// Chapter 是一话的阅读状态。LastPage 从 0 起；Pages 为 0 是服务端还没数过；LastReadAt 为 0 是没读过。
type Chapter struct {
	ID         int
	Name       string
	Pages      int
	LastPage   int
	Read       bool
	LastReadAt int64
}

// Target 是「继续阅读」要打开的那一话和它的进度文字。
type Target struct {
	Chapter Chapter
	Next    bool    // 最近读的那话读完了，打开的是下一话
	Page    string  // 「尚未开始」「读到第 3 页」「12 / 30 页」
	Bar     bool    // 页数知道、也开始读了才画进度条
	Pct     float32 // 0 到 1
}

// ReadingTarget 是接着读哪一话：没读完就是这一话，读完了就是第一话未读；都读完了 ok 为 false。
// 标题、页码和进度都取实际要打开的那话（网页版 readingTarget）。
func ReadingTarget(last Chapter, firstUnread *Chapter) (t Target, ok bool) {
	ch := last
	if last.Read {
		if firstUnread == nil {
			return Target{}, false
		}
		ch = *firstUnread
	}
	t = Target{Chapter: ch, Next: ch.ID != last.ID}
	// 还没读过就不给进度：一条空进度条看不出意思，文字已经说明
	if ch.LastReadAt <= 0 {
		t.Page = "尚未开始"
		return t, true
	}
	page := max(0, ch.LastPage) + 1
	if ch.Pages <= 0 {
		t.Page = "读到第 " + strconv.Itoa(page) + " 页"
		return t, true
	}
	cur := min(page, ch.Pages)
	t.Page = strconv.Itoa(cur) + " / " + strconv.Itoa(ch.Pages) + " 页"
	t.Bar, t.Pct = true, float32(cur)/float32(ch.Pages)
	return t, true
}

// Read 是最近读过的一话（服务端按阅读时间倒序给）。Visible 为假是在历史里删掉了、之后没再读。
type Read struct {
	Manga       int
	Chapter     Chapter
	FirstUnread *Chapter
	Visible     bool
}

// Reading 是继续阅读的一部：最近读的那话和要打开的那话。
type Reading struct {
	Read
	Target Target
}

// Continue 挑继续阅读：删掉的记录不算，按作品去重留最近读的那话，
// 最近 StaleDays 天里读过、还有得读的，最多 n 部，最近读的在前。
func Continue(reads []Read, now int64, n int) []Reading {
	seen := map[int]bool{}
	var out []Reading
	for _, r := range reads {
		if len(out) == n {
			break
		}
		if !r.Visible || seen[r.Manga] {
			continue
		}
		seen[r.Manga] = true
		if !Recent(r.Chapter.LastReadAt, now) {
			continue
		}
		if t, ok := ReadingTarget(r.Chapter, r.FirstUnread); ok {
			out = append(out, Reading{Read: r, Target: t})
		}
	}
	return out
}

// Recent：两周内读过，算继续阅读而不是好久没看。
func Recent(lastReadAt, now int64) bool { return now-lastReadAt <= staleSec }

// Visible：最近读的时间晚于历史里删掉它时记下的时间（网页版 isVisible）；hiddenAt 是当前账号的那几个。
func Visible(lastReadAt int64, hiddenAt []int64) bool {
	for _, h := range hiddenAt {
		if lastReadAt <= h {
			return false
		}
	}
	return true
}

// Work 是书库里一部作品首页要看的几样。EverRead 是有标了已读的章节：
// Tachiyomi 时期导入的已读章节只有这个标记，没有阅读时间。
type Work struct {
	Unread     int
	LastReadAt int64
	EverRead   bool
	Visible    bool // 最近读的那话没在历史里删掉
}

// Stale：读到一半、超过 StaleDays 天没打开（网页版 isStale）。
func Stale(w Work, now int64) bool {
	return w.Unread > 0 && w.LastReadAt > 0 && now-w.LastReadAt > staleSec && w.Visible
}

// NotStarted：还有章节、一话都没读过，既没有阅读时间也没有标了已读的（网页版 notStarted）。
func NotStarted(w Work) bool { return w.Unread > 0 && w.LastReadAt <= 0 && !w.EverRead }

// Ago 是「多久以前」：刚刚、N 分钟前、N 小时前、昨天、N 天前，再早按月、按年。
func Ago(at, now int64) string {
	d := now - at
	switch {
	case d < 60:
		return "刚刚"
	case d < 3600:
		return strconv.FormatInt(d/60, 10) + " 分钟前"
	case d < 86400:
		return strconv.FormatInt(d/3600, 10) + " 小时前"
	case d < 2*86400:
		return "昨天"
	}
	return Elapsed(d) + "前"
}

// Elapsed 是一段一天以上的时长：N 天，满 30 天按月，满 365 天按年。
func Elapsed(d int64) string {
	days := max(d/86400, 1)
	switch {
	case days < 30:
		return strconv.FormatInt(days, 10) + " 天"
	case days < 365:
		return strconv.FormatInt(days/30, 10) + " 个月"
	}
	return strconv.FormatInt(days/365, 10) + " 年"
}
