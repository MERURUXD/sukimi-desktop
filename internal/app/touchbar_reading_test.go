package app

import (
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/style"
)

func TestHomeTouchBarContinueAndPrivacy(t *testing.T) {
	a := nsfwWorkFixture()
	a.shell.locale = func() string { return "zh-Hans" }
	read := func(id int, title string) homeRead {
		ch := home.Chapter{ID: 100 + id, Name: "雨夜", LastPage: 4, Pages: 12}
		return homeRead{title: title, Reading: home.Reading{
			Read:   home.Read{Manga: id, Chapter: ch},
			Target: home.Target{Chapter: ch, Started: true, Bar: true},
		}}
	}
	p := &homePage{reads: []homeRead{read(1, "山海"), read(2, "星河")}}
	a.homePage = p
	build := func() *browseBar {
		b := &browseBar{}
		a.homeTouchBar(b)
		return b
	}
	checkPrivate := func() {
		t.Helper()
		b := build()
		for _, c := range b.controls {
			if c.Kind == "progress" || strings.Contains(c.Label, "星河") || strings.Contains(c.Label, "山海") || c.Label == zh.CommonContinueReading() {
				t.Fatalf("Continue Reading should not be visible: %+v", c)
			}
		}
	}
	checkPrivate()
	a.nsfwRevealed = true
	b := build()
	i := barControlIndex(t, b, "山海 · 雨夜")
	if c := b.controls[i]; c.Kind != "progress" || c.Current != 5 || c.Total != 12 {
		t.Fatalf("incorrect reading progress: %+v", c)
	}
	b.actions[barControlIndex(t, b, "›")](0)
	barControlIndex(t, build(), "星河 · 雨夜")
	p.reads[0], p.reads[1] = p.reads[1], p.reads[0]
	p.cur = 1
	barControlIndex(t, build(), "星河 · 雨夜")
	a.cfg.Home.Hidden = []string{"continue"}
	checkPrivate()
	a.cfg.Home.Hidden = nil
	a.nsfwRevealed = false
	checkPrivate()
}

func TestDetailTouchBarTrackAndSources(t *testing.T) {
	a := &app{cfg: &config{}}
	a.shell.locale = func() string { return "zh-Hans" }
	d := &detail{m: &manga{id: 1}, chapters: []chapter{{id: 11, name: "晨光", read: true}, {id: 12, name: "夕照"}}}
	other := &detail{m: &manga{id: 2}, chapters: []chapter{{id: 21, name: "晨光乙"}}}
	d.work = &workDetail{
		work:    backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
		members: []backend.Manga{{ID: 1, SourceName: "甲社"}, {ID: 2, SourceName: "乙社"}},
		others:  map[int]*detail{2: other},
	}
	first := lineKey{id: 11}
	second := lineKey{id: 12}
	d.viewAt = contentEpoch.Peek()
	d.view = &chapterView{mode: listUnified, next: 12, primary: 1,
		lines: []chapterLine{
			{key: first, versions: []chapterLoc{{d, 0}, {other, 0}}},
			{key: lineKey{kind: lineVersion, id: 21}, versions: []chapterLoc{{other, 0}}},
			{key: lineKey{kind: lineConflict}},
			{key: second, versions: []chapterLoc{{d, 1}}},
		},
		index: map[lineKey]int{first: 0, second: 3},
	}
	row := -1
	d.list.jump = func(i int, align style.Alignment) { row = i }
	b := &browseBar{}
	a.detailTouchBar(b, d)
	i := barControlIndex(t, b, "夕照")
	if c := b.controls[i]; c.Kind != "track" || c.Current != 1 || c.Total != 2 || !strings.Contains(c.Labels[0], "晨光") {
		t.Fatalf("incorrect chapter track: %+v", c)
	}
	b.actions[i](1)
	if row != 5 || a.barChapterID != 12 || a.reader != nil || d.chapters[1].read {
		t.Fatalf("release should only jump to row 5; got row %d, chapter %d", row, a.barChapterID)
	}
	b.actions[i](-1)
	b.actions[i](2)
	if row != 5 || a.barChapterID != 12 {
		t.Fatal("an out-of-bounds position changed the location")
	}
	child := &browseBar{}
	b.panels[barControlIndex(t, b, zh.DetailChapterSources())](child)
	child.actions[barControlIndex(t, child, "乙社")](0)
	if d.work.view != 2 || a.barChapterID != 0 {
		t.Fatal("switching sources did not clear the chapter position")
	}
	d.view = nil
	b = &browseBar{}
	a.detailTouchBar(b, d)
	barControlIndex(t, b, "晨光乙")
}

func TestDetailTouchBarPickVisibleChapters(t *testing.T) {
	a := &app{cfg: &config{}}
	a.shell.locale = func() string { return "zh-Hans" }
	d := &detail{m: &manga{id: 1}, filter: 1, chapters: []chapter{{id: 11, name: "晨光", read: true}, {id: 12, name: "夕照"}, {id: 13, name: "星夜"}}}
	click := func(label string) {
		t.Helper()
		b := &browseBar{}
		a.detailTouchBar(b, d)
		b.actions[barControlIndex(t, b, label)](0)
	}
	click(zh.DetailSelect())
	click(zh.DetailSelectAll())
	if len(d.picked) != 2 || !d.picked[12] || !d.picked[13] {
		t.Fatalf("incorrect Select All range: %v", d.picked)
	}
	b := &browseBar{}
	a.detailTouchBar(b, d)
	barControlIndex(t, b, zh.DetailPickSelected(2))
	barControlIndex(t, b, zh.DetailMarkRead())
	barControlIndex(t, b, zh.DetailDownload())
	click(zh.DetailSelectNone())
	if len(d.picked) != 0 {
		t.Fatal("clearing Select All did not clear selected chapters")
	}
	click(zh.DetailExitSelect())
	if d.picking {
		t.Fatal("did not exit selection mode")
	}
}
