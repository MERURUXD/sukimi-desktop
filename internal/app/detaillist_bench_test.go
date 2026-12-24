package app

import (
	"fmt"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type benchConn struct{ backend.Conn }

func benchDetailChapters(mangaID, baseChapterID, count int) *detail {
	chs := make([]chapter, count)
	for i := range count {
		chs[i] = chapter{
			id:         baseChapterID + i,
			order:      i + 1,
			name:       fmt.Sprintf("第 %d 话", i+1),
			pages:      24,
			read:       i < count/4,
			downloaded: i%5 == 0,
			bookmarked: i%17 == 0,
			uploaded:   1700000000 + int64(i)*86400,
		}
	}
	return &detail{
		m:        &manga{id: mangaID, title: fmt.Sprintf("虚构作品 %d", mangaID)},
		chapters: chs,
		fresh:    true,
	}
}

func benchOfflineApp(b *testing.B, d *detail, queued int) *app {
	b.Helper()
	st, err := offline.Open(b.TempDir(), suwayomiAccount("https://bench.example"), "https://bench.example")
	if err != nil {
		b.Fatal(err)
	}
	a := &app{
		cfg:  &config{},
		conn: benchConn{},
		off:  &offlineState{store: st, running: true},
	}
	locs := make([]chapterLoc, 0, queued)
	for i := range queued {
		locs = append(locs, chapterLoc{d: d, i: i})
	}
	a.saveOfflineLocs(locs)
	if len(a.off.jobs) != queued {
		b.Fatalf("queued %d jobs; want %d", len(a.off.jobs), queued)
	}
	return a
}

// BenchmarkDetailChapterViewOfflineQueue measures rebuilding chapterView and reading visible row states with empty and long offline queues.
func BenchmarkDetailChapterViewOfflineQueue(b *testing.B) {
	const chapters = 1000
	const visibleRows = 40

	for _, queued := range []int{0, 500} {
		b.Run(fmt.Sprintf("SingleSource_1000ch_%dqueued", queued), func(b *testing.B) {
			d := benchDetailChapters(1, 10000, chapters)
			a := benchOfflineApp(b, d, queued)
			// Warm chapterBase headings cache as in normal scrolling/downloading frames.
			_ = a.buildChapterView(d)

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				v := a.buildChapterView(d)
				for i := range min(visibleRows, len(v.lines)) {
					_ = a.lineState(v, &v.lines[i])
				}
			}
		})

		b.Run(fmt.Sprintf("Unified2Sources_1000ch_%dqueued", queued), func(b *testing.B) {
			d1 := benchDetailChapters(1, 10000, chapters)
			d2 := benchDetailChapters(2, 20000, chapters)
			d1.work = &workDetail{
				work:    backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
				members: []backend.Manga{{ID: 1, SourceName: "甲社"}, {ID: 2, SourceName: "乙社"}},
				others:  map[int]*detail{2: d2},
			}
			a := benchOfflineApp(b, d1, queued)
			// Warm unified alignment cache as in normal downloading frames.
			_ = a.buildChapterView(d1)

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				v := a.buildChapterView(d1)
				for i := range min(visibleRows, len(v.lines)) {
					_ = a.lineState(v, &v.lines[i])
				}
			}
		})
	}
}

// BenchmarkSaveOfflineLocs measures deduplicating and enqueuing a large batch against an existing queue.
func BenchmarkSaveOfflineLocs(b *testing.B) {
	const chapters = 1000
	const existing = 500
	const incoming = 500

	d := benchDetailChapters(1, 10000, chapters)
	st, err := offline.Open(b.TempDir(), suwayomiAccount("https://bench.example"), "https://bench.example")
	if err != nil {
		b.Fatal(err)
	}
	baseLocs := make([]chapterLoc, existing)
	for i := range existing {
		baseLocs[i] = chapterLoc{d: d, i: i}
	}
	addLocs := make([]chapterLoc, 0, incoming+100)
	// Include 100 duplicates (50 already queued + 50 repeated within the batch).
	for i := range 50 {
		addLocs = append(addLocs, chapterLoc{d: d, i: i})
	}
	for i := existing; i < existing+incoming; i++ {
		addLocs = append(addLocs, chapterLoc{d: d, i: i})
	}
	for i := existing; i < existing+50; i++ {
		addLocs = append(addLocs, chapterLoc{d: d, i: i})
	}

	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		a := &app{
			cfg:  &config{},
			conn: benchConn{},
			off:  &offlineState{store: st, running: true},
		}
		a.saveOfflineLocs(baseLocs)
		b.StartTimer()
		a.saveOfflineLocs(addLocs)
	}
}

// Covers landing leave the chapter rows alone; anything else arranges them again.
func TestChapterRowsSurviveCoversLanding(t *testing.T) {
	d := benchDetailChapters(1, 10000, 20)
	a := &app{cfg: &config{}, conn: benchConn{}}
	before := a.chapterView(d)
	actCovers(func() { d.m.hue, d.m.tinted = 90, true })()
	if a.chapterView(d) != before {
		t.Error("a cover landing arranged the chapters again")
	}
	unread := before.counts[1]
	act(func() { d.chapters[19].read = true })()
	if after := a.chapterView(d); after == before || after.counts[1] != unread-1 {
		t.Errorf("after reading a chapter: %d unread, want %d", after.counts[1], unread-1)
	}
}

// BenchmarkChapterViewCoverLanding is one cover landing under an open detail.
func BenchmarkChapterViewCoverLanding(b *testing.B) {
	d := benchDetailChapters(1, 10000, 1000)
	a := &app{cfg: &config{}, conn: benchConn{}}
	b.ReportAllocs()
	for b.Loop() {
		touchCovers()
		a.chapterView(d)
	}
}
