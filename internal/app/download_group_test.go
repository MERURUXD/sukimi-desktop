package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadQueueGroupTracksActiveChapter(t *testing.T) {
	q := &downloads{queue: []download{
		{manga: 1, chapter: 1, state: backend.DownloadQueued},
		{manga: 2, chapter: 2, state: backend.DownloadDownloading},
		{manga: 1, chapter: 3, state: backend.DownloadFailed},
		{manga: 1, chapter: 4, state: backend.DownloadDownloading},
		{manga: 1, chapter: 5, state: backend.DownloadDownloading},
		{manga: 1, chapter: 6, state: backend.DownloadFinished},
	}}
	k := dlCell{manga: 1, section: backend.DownloadQueued}
	g := q.group(k)
	if !slices.Equal(g.ids, []int{1, 4, 5}) || g.current != &q.queue[3] || !q.pausedState(k.section) {
		t.Fatalf("group=%+v", g)
	}
	q.queue = slices.Clone(q.queue) // As in a new poll, replace the snapshot before changing states.
	q.queue[3].state = backend.DownloadQueued
	q.queue[4].state = backend.DownloadQueued
	if g := q.group(k); g.current != &q.queue[0] {
		t.Fatalf("waiting group lost its first chapter: %+v", g)
	}
	q.full = true
	if q.pausedState(k.section) || q.pausedState(backend.DownloadDownloading) {
		t.Fatal("out of space is not a manual pause")
	}
}

// Match the visible group summaries on a long paused queue.
func BenchmarkDownloadQueueGroups(b *testing.B) {
	q := &downloads{}
	for i := range 10000 {
		q.queue = append(q.queue, download{manga: i/1000 + 1, chapter: i + 1, state: backend.DownloadQueued})
	}
	b.ReportAllocs()
	for b.Loop() {
		for i := range 10 {
			k := dlCell{manga: i + 1, section: backend.DownloadQueued}
			g := q.group(k)
			if len(g.ids) != 1000 || g.current.chapter != 1000*i+1 || !q.pausedState(k.section) {
				b.Fatal("wrong group summary")
			}
		}
	}
}
