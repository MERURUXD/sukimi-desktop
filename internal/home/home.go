// Package home 实现首页规则（对齐网页版 features/home，时间单位均为秒）。
package home

import (
	"strconv"
)

const StaleDays = 14

const staleSec = StaleDays * 86400

// LastPage 从 0 起；Pages 为 0 表示未知，LastReadAt 为 0 表示未读。
type Chapter struct {
	ID         int
	Name       string
	Number     float64 // 服务端解析出的话号，解析不出时 ≤ 0
	Pages      int
	LastPage   int
	Read       bool
	LastReadAt int64
}

type Target struct {
	Chapter Chapter
	Next    bool // 已接续到第一话未读
	Page    string
	Bar     bool
	Pct     float32 // 0..1
}

// 对齐网页版 readingTarget；全读完时 ok 为 false。
func ReadingTarget(last Chapter, firstUnread *Chapter) (t Target, ok bool) {
	ch := last
	if last.Read {
		if firstUnread == nil {
			return Target{}, false
		}
		ch = *firstUnread
	}
	t = Target{Chapter: ch, Next: ch.ID != last.ID}
	// 未读过时不画空进度条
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

// 输入须按阅读时间倒序；Visible 为假表示已在历史记录中移除且之后未再读。
type Read struct {
	Manga       int
	Chapter     Chapter
	FirstUnread *Chapter
	Visible     bool
}

type Reading struct {
	Read
	Target Target
}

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

func Recent(lastReadAt, now int64) bool { return now-lastReadAt <= staleSec }

// 对齐网页版 isVisible；hiddenAt 为当前账号在历史中移除该话的时间戳。
func Visible(lastReadAt int64, hiddenAt []int64) bool {
	for _, h := range hiddenAt {
		if lastReadAt <= h {
			return false
		}
	}
	return true
}

type Work struct {
	Unread     int
	LastReadAt int64
	// EverRead 表示存在仅带已读标记、无阅读时间的章节（如 Tachiyomi 导入）
	EverRead bool
	Visible  bool
}

func Stale(w Work, now int64) bool {
	return w.Unread > 0 && w.LastReadAt > 0 && now-w.LastReadAt > staleSec && w.Visible
}

func NotStarted(w Work) bool { return w.Unread > 0 && w.LastReadAt <= 0 && !w.EverRead }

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
