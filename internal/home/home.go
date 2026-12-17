// Package home implements the Home page rules to match features/home in the web app. All times are in seconds.
package home

const StaleDays = 14

const staleSec = StaleDays * 86400

// LastPage counts from 0. Pages is 0 when the page count is unknown, and LastReadAt is 0 when no read timestamp is recorded.
type Chapter struct {
	ID         int
	Name       string
	Number     float64 // Chapter number parsed by the server; <= 0 if parsing fails.
	Pages      int
	LastPage   int
	Read       bool
	LastReadAt int64
}

type Target struct {
	Chapter Chapter
	Next    bool // The target advances to the first unread chapter.
	Started bool
	Page    int
	Pages   int
	Bar     bool
	Pct     float32 // 0..1
}

// Matches the web app's readingTarget; ok is false when all chapters are read.
func ReadingTarget(last Chapter, firstUnread *Chapter) (t Target, ok bool) {
	ch := last
	if last.Read {
		if firstUnread == nil {
			return Target{}, false
		}
		ch = *firstUnread
	}
	t = Target{Chapter: ch, Next: ch.ID != last.ID}
	// Skip the empty progress bar if the target chapter has no recorded read timestamp.
	if ch.LastReadAt <= 0 {
		return t, true
	}
	page := max(0, ch.LastPage) + 1
	t.Started = true
	if ch.Pages <= 0 {
		t.Page = page
		return t, true
	}
	cur := min(page, ch.Pages)
	t.Page, t.Pages = cur, ch.Pages
	t.Bar, t.Pct = true, float32(cur)/float32(ch.Pages)
	return t, true
}

// Pass reading records in descending order by read time. Visible is false if the chapter was removed from history and has not been read since.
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

// Matches the web app's isVisible. hiddenAt records when the current account removed this chapter from history.
func Visible(lastReadAt, hiddenAt int64) bool {
	return hiddenAt == 0 || lastReadAt > hiddenAt
}

type Work struct {
	Unread     int
	LastReadAt int64
	// EverRead accounts for chapters marked as read without a read timestamp, such as those imported from Tachiyomi.
	EverRead bool
	Visible  bool
}

func Stale(w Work, now int64) bool {
	return w.Unread > 0 && w.LastReadAt > 0 && now-w.LastReadAt > staleSec && w.Visible
}

func NotStarted(w Work) bool { return w.Unread > 0 && w.LastReadAt <= 0 && !w.EverRead }
