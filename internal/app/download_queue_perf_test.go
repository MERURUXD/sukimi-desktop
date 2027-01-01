package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// The last series is expanded while the other nine remain folded.
func longDownloadQueue() backend.DownloadQueue {
	r := backend.DownloadQueue{Running: true, Items: make([]backend.Download, 10000)}
	for i := range r.Items {
		state := backend.DownloadQueued
		switch {
		case i == 9000:
			state = backend.DownloadDownloading
		case i < 9000 && i%197 == 0:
			state = backend.DownloadFailed
		case i < 9000 && i%7 == 0:
			state = backend.DownloadFinished
		}
		r.Items[i] = backend.Download{Manga: i/1000 + 1, Chapter: i + 1, State: state}
	}
	return r
}

func TestDownloadQueueSnapshot(t *testing.T) {
	q := &downloads{loaded: true}
	a := &app{downloads: q}
	apply := func(items ...backend.Download) {
		a.applyDownloads(q, backend.DownloadQueue{Items: items})
	}
	one := backend.Download{Manga: 1, Chapter: 10, State: backend.DownloadQueued}
	two := backend.Download{Manga: 1, Chapter: 11, State: backend.DownloadDownloading}
	done := backend.Download{Manga: 1, Chapter: 10, State: backend.DownloadFinished}
	apply(one, two, done)
	if q.byChapter(10) != &q.queue[0] || a.queuedDownload(10) != &q.queue[0] || q.pending() != 2 || q.counts()[backend.DownloadFinished] != 1 {
		t.Fatal("the first task for a chapter must win, but all tasks must count")
	}
	k := dlCell{section: backend.DownloadQueued, manga: 1}
	if g := q.group(k); !slices.Equal(g.ids, []int{10, 11}) || g.current != &q.queue[1] {
		t.Fatalf("initial active group = %+v", g)
	}
	one.Chapter, two.Progress = 12, 0.75
	one.State = backend.DownloadFailed
	apply(two, done, one)
	if d := a.queuedDownload(11); d != &q.queue[0] || d.progress != 0.75 || q.pending() != 1 || q.byChapter(12) != &q.queue[2] {
		t.Fatal("same-size poll kept old positions, progress or counts")
	}
	if g := q.group(k); !slices.Equal(g.ids, []int{11}) || g.current != &q.queue[0] {
		t.Fatalf("updated active group = %+v", g)
	}
	if d := a.queuedCopy(feedChapter{ids: []int{10, 11}}); d != &q.queue[0] {
		t.Fatal("Updates did not prefer the unfinished edition")
	}
	apply()
	if q.byChapter(10) != nil || a.queuedDownload(11) != nil || q.pending() != 0 || len(q.counts()) != 0 || len(q.chapters(k)) != 0 {
		t.Fatal("clearing the queue kept old tasks")
	}
}

func TestDownloadQueueSummaryAllocations(t *testing.T) {
	q := &downloads{loaded: true}
	a := &app{downloads: q}
	a.applyDownloads(q, longDownloadQueue())
	k := dlCell{section: backend.DownloadQueued, manga: 10}
	allocs := testing.AllocsPerRun(10, func() {
		if q.pending() == 0 || len(q.chapters(k)) != 1000 || q.byChapter(10000) == nil {
			t.Fatal("missing pending chapters")
		}
	})
	if allocs > 0 {
		t.Errorf("an unchanged queue summary allocated %.0f times", allocs)
	}
}

func TestDownloadQueueInterleavedGroups(t *testing.T) {
	q := &downloads{queue: []download{
		{manga: 1, chapter: 10, state: backend.DownloadQueued},
		{manga: 2, chapter: 20, state: backend.DownloadDownloading},
		{manga: 3, chapter: 30, state: backend.DownloadFinished},
		{manga: 1, chapter: 11, state: backend.DownloadDownloading},
		{manga: 2, chapter: 21, state: backend.DownloadDownloading},
		{manga: 1, chapter: 12, state: backend.DownloadFailed},
		{manga: 1, chapter: 13, state: backend.DownloadQueued},
	}}
	q.collection.byChapter = map[int]backend.CompletedDownload{30: {Manga: 3, Chapter: 30}}
	one := q.group(dlCell{section: backend.DownloadQueued, manga: 1})
	two := q.group(dlCell{section: backend.DownloadQueued, manga: 2})
	if !slices.Equal(one.ids, []int{10, 11, 13}) || one.current != &q.queue[3] {
		t.Fatalf("first group = %+v", one)
	}
	if !slices.Equal(two.ids, []int{20, 21}) || two.current != &q.queue[1] {
		t.Fatalf("second group = %+v", two)
	}
	if more := append(one.ids, 99); more[3] != 99 || two.ids[0] != 20 {
		t.Fatal("appending to a group overwrote its neighbor")
	}
	if q.group(dlCell{section: backend.DownloadFinished, manga: 3}).current != nil {
		t.Fatal("a saved chapter stayed in the visible queue")
	}
	// Menu actions may still refer to the old snapshot when the next poll lands.
	a := &app{downloads: q}
	a.applyDownloads(q, backend.DownloadQueue{Items: []backend.Download{
		{Manga: 1, Chapter: 14, State: backend.DownloadQueued},
	}})
	if got := q.chapters(dlCell{section: backend.DownloadQueued, manga: 1}); !slices.Equal(got, []int{14}) || !slices.Equal(one.ids, []int{10, 11, 13}) {
		t.Fatal("replacing the queue changed the previous menu's targets")
	}
}

func TestDownloadQueueFollowsInventoryBetweenPolls(t *testing.T) {
	q := &downloads{loaded: true, queue: []download{
		{manga: 3, chapter: 11, state: backend.DownloadFinished},
		{manga: 3, chapter: 12, state: backend.DownloadFinished},
		{manga: 3, chapter: 13, state: backend.DownloadFinished},
	}}
	k := dlCell{section: backend.DownloadFinished, manga: 3}
	check := func(want ...int) {
		t.Helper()
		if got := q.chapters(k); !slices.Equal(got, want) || q.listedCounts()[backend.DownloadFinished] != len(want) {
			t.Fatalf("visible finished chapters = %v, want %v", got, want)
		}
		if q.counts()[backend.DownloadFinished] != 3 || q.byChapter(11) != &q.queue[0] {
			t.Fatal("filtering visible tasks changed the server queue")
		}
	}
	check(11, 12, 13)
	q.collection.byChapter = map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 3}}
	q.collection.unavailable = map[int]int{12: 3}
	q.collection.version++
	check(13)
	q.collection.checkVolume = true
	check()
	q.collection.checkVolume = false
	check(13)
	q.collection.removeDeleted([]backend.Downloaded{{Chapter: 11, Manga: 3}})
	check(11, 13)
}

func TestHomeDownloadRowsRespectPriorityAndHiding(t *testing.T) {
	a := homeLibraryApp(6)
	q := &downloads{queue: []download{
		{manga: 1, chapter: 1, state: backend.DownloadFinished},
		{manga: 2, chapter: 2, state: backend.DownloadQueued},
		{manga: 3, chapter: 3, state: backend.DownloadFailed},
		{manga: 4, chapter: 4, state: backend.DownloadDownloading},
		{manga: 4, chapter: 7, state: "new-state"},
		{manga: 5, chapter: 5, state: backend.DownloadFailed},
		{manga: 6, chapter: 6, state: backend.DownloadQueued},
	}}
	before := slices.Clone(q.queue)
	check := func(limit int, want ...int) {
		t.Helper()
		var got []int
		for _, d := range a.homeDownloadRows(q, limit) {
			got = append(got, d.chapter)
		}
		if !slices.Equal(got, want) || !slices.Equal(q.queue, before) {
			t.Fatalf("Home showed %v, want %v without reordering the queue", got, want)
		}
	}
	check(0)
	check(4, 3, 7, 5, 4)
	a.marks.values[marks.NSFWMangaKey(3)] = "1"
	a.marks.rev++
	check(4, 7, 5, 4, 2)
	check(8, 7, 5, 4, 2, 6, 1)
	a.downloads = &downloads{loaded: true, queue: []download{{manga: 2, state: "new-state"}}}
	if _, ok := a.downloadsBlock(&homePage{}, 560); !ok {
		t.Fatal("an unrecognized server state hid the whole widget")
	}
}

func BenchmarkDownloadQueueUI(b *testing.B) {
	a := homeLibraryApp(10)
	q := &downloads{loaded: true}
	a.downloads = q
	r := longDownloadQueue()
	a.applyDownloads(q, r)
	k := dlCell{section: backend.DownloadQueued, manga: 10}
	b.Run("Expanded", func(b *testing.B) {
		ids := q.chapters(k)
		for b.Loop() {
			for _, id := range ids {
				if d := q.byChapter(id); d == nil || d.chapter != id {
					b.Fatal("lost chapter", id)
				}
			}
		}
	})
	b.Run("Updates", func(b *testing.B) {
		for b.Loop() {
			for i := range 30 {
				if a.queuedDownload(10001+i) != nil {
					b.Fatal("unexpected match")
				}
			}
		}
	})
	b.Run("Summary", func(b *testing.B) {
		for b.Loop() {
			if q.pending() == 0 || len(q.chapters(k)) != 1000 {
				b.Fatal("missing pending chapters")
			}
		}
	})
	b.Run("Home", func(b *testing.B) {
		p := &homePage{}
		for b.Loop() {
			if _, ok := a.downloadsBlock(p, 560); !ok {
				b.Fatal("missing downloads on Home")
			}
		}
	})
	b.Run("Poll", func(b *testing.B) {
		for b.Loop() {
			a.applyDownloads(q, r)
			if q.pending() == 0 || q.byChapter(10000) == nil {
				b.Fatal("missing tasks after poll")
			}
		}
	})
	b.Run("PollAndList", func(b *testing.B) {
		for b.Loop() {
			a.applyDownloads(q, r)
			if q.pending() == 0 || q.byChapter(10000) == nil || len(q.listRows(2)) <= 2 || len(q.chapters(k)) != 1000 {
				b.Fatal("missing tasks on the first layout after a poll")
			}
		}
	})
}
