package app

import (
	"fmt"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Build fictional in-memory chapter lists for one source, unified versions, source-only chapters, conflicts, differing structures, and partial loads.
// Include differing source structures and partially loaded sources. Reuse chapterHead and chapterLineRow for the relevant specimen rows.
func (l *labState) chapterSpecimens() {
	c := ui.Current()
	m := locales.In(c.Locale())
	l.labSpecimen(m.LabChaptersSingle(), "chapterHead · chapterLineRow · workch.Heads", func() {
		l.chapterSample("single", func(v *chapterView) (int, int) { return 0, 8 })
	})
	l.labSpecimen(m.LabChaptersUnified(), "workch.Unify · versionsButton · versionRow · choiceMenu", func() {
		l.chapterSample("unified", func(v *chapterView) (int, int) { return 0, 9 })
	})
	l.labSpecimen(m.LabChaptersConflict(), "lineConflict", func() {
		l.chapterSample("conflict", func(v *chapterView) (int, int) {
			for k, ln := range v.lines {
				if ln.key.kind == lineConflict {
					return k - 1, k + 5
				}
			}
			return 0, 0
		})
	})
	l.labSpecimen(m.LabChaptersSection(), "lineSection", func() {
		l.chapterSample("section", func(v *chapterView) (int, int) {
			for k, ln := range v.lines {
				if ln.key.kind == lineSection {
					return k - 2, k + 4
				}
			}
			return 0, 0
		})
	})
	l.labSpecimen(m.LabChaptersPartial(), "pageProblem · DetailSourcesLoaded", func() {
		l.chapterSample("partial", func(v *chapterView) (int, int) { return 0, 5 })
	})
	l.routeSpecimens()
}

// chapterSample renders the named specimen header and the rows in window, indexed by chapterView.lines.
func (l *labState) chapterSample(name string, window func(*chapterView) (int, int)) {
	a, d := l.host, l.chapterDetail(name)
	c := ui.Current()
	winSize := c.Size()
	compact := ui.NewMemo(func() bool { return winSize.Get().Width < chCompactAt })
	ui.Column().Style(s.Gap(0)).Children(func() {
		a.chapterHead(d)
		ui.Dynamic(func() {
			epoch.Get()
			v := a.chapterView(d)
			from, to := window(v)
			for k := max(from, 0); k < min(to, len(v.lines)); k++ {
				key := v.lines[k].key
				ui.Row().Key(fmt.Sprint(key)).Children(func() { a.chapterLineRow(d, key, c.Now, compact.Get) })
			}
		})
	})
}

var labChapterTitles = []string{
	"出航", "潮声", "灯塔", "旧照片", "雨夜", "海图", "归途", "小插曲", "再会", "雨季", "终点站", "新的航线",
	"浮标", "港口", "信号", "风向", "夜航", "回声", "岬角", "潮间带", "沙洲", "渡口", "汽笛", "远岸",
	"海雾", "返程", "告别", "归途", "旧照片", "再会", "雨季", "终点站",
}

// labChapters creates chapters in oldest-first source order from names; set supplies the rest of each chapter's state.
func labChapters(manga int, names []string, now int64, set func(n int, c *chapter)) []chapter {
	out := make([]chapter, len(names))
	for i, name := range names {
		out[i] = chapter{id: manga*1000 + i + 1, order: i + 1, name: name, number: -1, uploaded: now - int64(len(names)-i)*5*86400, pages: 24}
		if set != nil {
			set(i+1, &out[i])
		}
	}
	return out
}

func labNamed(format string, from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf(format, n, labChapterTitles[(n-1)%len(labChapterTitles)]))
	}
	return out
}

func labNumbered(format string, from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf(format, n))
	}
	return out
}

func labManga(id int, title string) *manga {
	return &manga{id: id, title: title, hue: 196, sat: 0.55, tinted: true}
}

// labWork groups members with the first as preferred; members in failed have not loaded their chapters.
func labWork(members []*detail, sources []string, failed ...int) *detail {
	d := members[0]
	w := &workDetail{supported: true, checked: true, others: map[int]*detail{}}
	w.work = backend.Work{ID: int64(d.m.id), PrimaryMangaID: d.m.id}
	for k, md := range members {
		w.work.MangaIDs = append(w.work.MangaIDs, md.m.id)
		w.members = append(w.members, backend.Manga{ID: md.m.id, Title: md.m.title, SourceName: sources[k]})
		if k > 0 {
			w.others[md.m.id] = md
		}
	}
	for _, k := range failed {
		md := members[k]
		md.chapters, md.loading = nil, true
		md.err = catalogError(locales.Messages.LabChaptersFailedFixture)
	}
	d.work = w
	return d
}

func (l *labState) chapterDetail(name string) *detail {
	if d := l.chapterSamples[name]; d != nil {
		return d
	}
	// Use fixed fictional dates independent of today or Tester's epoch-based clock.
	now := time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local).Unix()
	read := func(upTo int) func(int, *chapter) {
		return func(n int, c *chapter) { c.read = n <= upTo }
	}
	var d *detail
	switch name {
	case "single":
		names := append(labNamed("第%d话 %s", 1, 8), "番外 夏日祭")
		names = append(names, labNamed("第%d话 %s", 9, 12)...)
		names = append(names, "公式书 · 角色设定集")
		d = &detail{m: labManga(9101, "潮汐之间"), chapters: labChapters(9101, names, now, func(n int, c *chapter) {
			c.read = n <= 9
			switch n {
			case 7:
				c.bookmarked = true
			case 10:
				c.lastPage, c.pages, c.lastReadAt = 13, 32, now-3600
			case 11:
				c.downloaded = true
			}
		})}
	case "unified":
		bamboo := &detail{m: labManga(9201, "潮汐之间"), chapters: labChapters(9201, labNamed("第%d话 %s", 1, 30), now, read(28))}
		sky := &detail{m: labManga(9202, "潮汐之间 连载版"), chapters: labChapters(9202, append(labNumbered("第%03d話", 1, 32), "番外 夏日祭"), now, func(n int, c *chapter) {
			c.scanlator = "雨夜汉化"
			if n == 29 {
				c.lastPage, c.pages, c.lastReadAt = 7, 22, now-7200
			}
		})}
		harbor := &detail{m: labManga(9203, "Between Tides"), chapters: labChapters(9203, labNumbered("Chapter %d", 1, 29), now, func(n int, c *chapter) {
			c.scanlator, c.pages = "EN", 20
		})}
		d = labWork([]*detail{bamboo, sky, harbor}, []string{"竹林书屋", "青空漫画", "MangaHarbor"})
		d.work.expanded = map[int]bool{bamboo.chapters[28].id: true}
	case "conflict":
		parts := append(labNumbered("第%d話", 1, 26), "第27話（上）告别", "第27話（下）告别")
		parts = append(parts, labNumbered("第%d話", 28, 32)...)
		bamboo := &detail{m: labManga(9301, "潮汐之间"), chapters: labChapters(9301, labNamed("第%d话 %s", 1, 30), now, read(27))}
		sky := &detail{m: labManga(9302, "潮汐之间 连载版"), chapters: labChapters(9302, parts, now, read(27))}
		d = labWork([]*detail{bamboo, sky}, []string{"竹林书屋", "青空漫画"})
	case "route":
		parts := append(labNumbered("第%d話", 1, 26), "第27話（上）告别", "第27話（下）告别")
		parts = append(parts, labNumbered("第%d話", 28, 32)...)
		bamboo := &detail{m: labManga(9601, "潮汐之间"), chapters: labChapters(9601, labNamed("第%d话 %s", 1, 30), now, read(26))}
		sky := &detail{m: labManga(9602, "潮汐之间 连载版"), chapters: labChapters(9602, parts, now, func(n int, c *chapter) {
			c.read, c.scanlator = n <= 20, "雨夜汉化"
			if n == 27 {
				c.lastPage, c.pages, c.lastReadAt = 8, 22, now-7200
			}
		})}
		d = labWork([]*detail{bamboo, sky}, []string{"竹林书屋", "青空漫画"})
	case "section":
		bamboo := &detail{m: labManga(9401, "潮汐之间"), chapters: labChapters(9401, labNamed("第%d话 %s", 1, 12), now, read(4))}
		paper := &detail{m: labManga(9402, "潮汐之间 单行本"), chapters: labChapters(9402, labNumbered("第%d卷", 1, 6), now, read(5))}
		d = labWork([]*detail{bamboo, paper}, []string{"竹林书屋", "纸上书店"})
		d.asc = true
	default: // partial
		bamboo := &detail{m: labManga(9501, "潮汐之间"), chapters: labChapters(9501, labNamed("第%d话 %s", 1, 10), now, read(6))}
		sky := &detail{m: labManga(9502, "潮汐之间 连载版"), chapters: labChapters(9502, labNumbered("第%d話", 1, 12), now, nil)}
		harbor := &detail{m: labManga(9503, "Between Tides"), chapters: nil}
		d = labWork([]*detail{bamboo, sky, harbor}, []string{"竹林书屋", "青空漫画", "MangaHarbor"}, 2)
	}
	if l.chapterSamples == nil {
		l.chapterSamples = map[string]*detail{}
	}
	l.chapterSamples[name] = d
	return d
}
