package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
)

func TestUpdatesTouchBarDayRows(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	u := &updates{rows: []update{
		{manga: 1, fetched: now.Unix()}, {manga: 1, fetched: now.Unix()}, {manga: 2, fetched: now.Unix()}, {manga: 3, fetched: now.Unix()},
		{manga: 4, fetched: now.AddDate(0, 0, -1).Unix()},
	}}
	a := &app{now: now, updates: u, job: &updateJob{running: true, done: 2, total: 9}}
	a.shell.locale = func() string { return "zh-Hans" }
	a.updateDays(u)
	u.lines = feedLayout([]int{3, 1}, 2)
	row := -1
	u.list.visible = func() (int, int) { return 5, 6 }
	u.list.jump = func(i int, _ style.Alignment) { row = i }
	b := &browseBar{}
	a.updatesTouchBar(b)
	track := b.controls[1]
	if track.Current != 1 || !slices.Equal(track.Labels, []string{zh.FormatToday() + " · " + zh.UpdatesChapterCount(4), zh.FormatYesterday() + " · " + zh.UpdatesChapterCount(1)}) {
		t.Fatalf("track = %+v", track)
	}
	b.actions[1](1)
	if row != 4 {
		t.Fatalf("yesterday header = %d", row)
	}
	b.actions[0](0)
	if row != 1 {
		t.Fatalf("today header = %d", row)
	}
	if b.controls[barControlIndex(t, b, zh.UpdatesCheckProgress(2, 9))].Enabled {
		t.Fatal("running check enabled")
	}
}

func TestHistoryTouchBarHiddenAndFilteredDays(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	h := &history{query: "match", rows: []read{
		{manga: 1, title: "match", hidden: true, at: now.Unix()},
		{manga: 3, title: "other", at: now.Unix()},
		{manga: 4, title: "match", at: now.AddDate(0, 0, -1).Unix()},
	}, lines: feedLayout([]int{1}, 1)}
	a := &app{now: now, history: h}
	a.shell.locale = func() string { return "zh-Hans" }
	b := &browseBar{}
	a.historyTouchBar(b)
	if got := b.controls[1].Labels; !slices.Equal(got, []string{zh.FormatYesterday() + " · " + zh.HistorySeriesCount(1)}) {
		t.Fatalf("history dates = %v", got)
	}
	h.query = "absent"
	b = &browseBar{}
	a.historyTouchBar(b)
	for _, c := range b.controls {
		if len(c.Labels) > 0 {
			t.Fatal("stale track after filtering")
		}
	}
}

func TestDownloadsTouchBarQueue(t *testing.T) {
	q := &downloads{loaded: true, running: true, listCols: 2, queue: []download{
		{manga: 1, chapter: 1, state: backend.DownloadFailed},
		{manga: 2, chapter: 2, state: backend.DownloadQueued},
		{manga: 3, chapter: 3, state: backend.DownloadQueued},
		{manga: 3, chapter: 4, state: backend.DownloadQueued},
		{manga: 4, chapter: 5, state: backend.DownloadDownloading, progress: 0.75},
		{manga: 5, chapter: 6, state: backend.DownloadFinished},
	}}
	a := &app{downloads: q}
	a.shell.locale = func() string { return "zh-Hans" }
	row := -1
	q.list.jump = func(i int, _ style.Alignment) { row = i }
	b := &browseBar{}
	a.downloadsTouchBar(b)
	if c := b.controls[0]; c.Current != 75 || c.Total != 100 {
		t.Fatalf("progress = %+v", c)
	}
	b.actions[0](0)
	if row != 5 {
		t.Fatalf("active row = %d", row)
	}
	child := &browseBar{}
	b.panels[barControlIndex(t, b, zh.DownloadsMore())](child)
	child.actions[barControlIndex(t, child, zh.DownloadsGroupFinished()+" · 1")](0)
	if row != 6 {
		t.Fatalf("finished header = %d", row)
	}
	q.command = &downloadCommand{kind: downloadStop}
	b = &browseBar{}
	a.downloadsTouchBar(b)
	for _, label := range []string{zh.DownloadsPauseAll(), zh.DownloadsRetryAllFailed()} {
		if b.controls[barControlIndex(t, b, label)].Enabled {
			t.Fatalf("busy action enabled: %s", label)
		}
	}
}

func TestDownloadsTouchBarTargetsVisibleQueue(t *testing.T) {
	q := &downloads{loaded: true, listCols: 1, running: true}
	q.collection.byChapter = map[int]backend.CompletedDownload{8: {Chapter: 8, Manga: 3}}
	a := &app{downloads: q}
	a.shell.locale = func() string { return "zh-Hans" }
	bar := func() *browseBar {
		b := &browseBar{}
		a.downloadsTouchBar(b)
		return b
	}
	for _, queue := range [][]download{nil, {{chapter: 8, manga: 3, state: backend.DownloadFinished}}} {
		q.queue = queue
		b := bar()
		if c := b.controls[0]; c.Enabled || c.Label != zh.DownloadsQueueEmpty() {
			t.Fatalf("an empty queue with a readable file showed %+v", c)
		}
		p := &browseBar{}
		b.panels[barControlIndex(t, b, zh.DownloadsMore())](p)
		for _, c := range p.controls {
			if c.Label == zh.DownloadsGroupFinished()+" · 1" {
				t.Fatal("Touch Bar offered a jump to a hidden queue section")
			}
		}
	}
	q.queue = append(q.queue, download{manga: 5, chapter: 11, state: backend.DownloadDownloading})
	for _, tab := range []downloadTab{downloadRecent, downloadOffline} {
		q.tab = tab
		row := -1
		q.list.jump = func(i int, _ style.Alignment) {
			if q.tab != downloadAll {
				t.Error("scroll targeted a tab without the queue")
			}
			row = i
		}
		b := bar()
		b.actions[0](0)
		if q.tab != downloadAll || row != 2 {
			t.Errorf("queue target: tab %d row %d", q.tab, row)
		}
	}
}
