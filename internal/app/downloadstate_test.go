package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func waitGatedResponse(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("The stale response was not generated")
	}
}

func TestDeletedDownloadSurvivesOldLibraryResponse(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	act(func() { h.a.loadLibrary() })()
	waitGatedResponse(t, ready)
	act(func() { h.a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{2001, 2002}}) })()
	h.until("remove downloads", func() bool { return h.a.downloadSnapshot() > 0 && !h.a.downloadBusy() })
	close(release)
	// The library callback also reloads work marks, so the result count can exceed two. The callback clears busy.
	h.until("Stale library callback applied", func() bool { return *applied >= 2 && !h.a.busy })
	if h.a.mangas[1].downloaded != 0 {
		t.Fatal("A stale library response restored the download badge")
	}
	act(func() { h.a.screen = screenMain })()
	act(func() { h.a.shelf.filter = shelfFilter{dl: triOnly} })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryNoMatch()) {
		t.Fatal("The Downloaded filter still included the title after deletion")
	}
}

func TestDeletedDownloadSurvivesOldDetailResponse(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "MangaDetail")
	h.a.openDetail(h.a.mangas[1])
	waitGatedResponse(t, ready)
	applied := countPostedResults(h)
	h.a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{2001}})
	h.until("remove downloads", func() bool { return h.a.downloadSnapshot() > 0 && !h.a.downloadBusy() })
	close(release)
	// Two results do not mean the detail snapshot is ready: fill applies chapters separately. Wait for the data before indexing it.
	// Two results do not mean the detail snapshot is ready: fill applies chapters separately. Wait for the data before indexing it.
	// Work mark reload callbacks can push the count above two, so use >= rather than waiting for an exact count.
	h.until("Stale details callback applied", func() bool { return *applied >= 2 && len(h.a.detail.chapters) >= 2 })
	if h.a.detail.chapters[0].downloaded || !h.a.detail.chapters[1].downloaded {
		t.Fatal("A stale details response restored the deleted download or altered another chapter's mark")
	}
	h.a.downloadChapters(h.a.detail, []int{0})
	h.until("downloads available again", func() bool { return !h.a.downloadBusy() })
	if h.fake.Requests("EnqueueDownloads") != 1 {
		t.Fatal("The deleted chapter was still skipped when downloading")
	}
}

// Group the long queue by work: the same work gets one card in each of three groups, and failures get one card per chapter. Row keys are unique in both column modes.
// Each chapter appears in exactly one card.
func TestDownloadRowKeysStayUniqueInLongQueue(t *testing.T) {
	q := &downloads{}
	for ch := 1; ch <= 1002; ch++ {
		state := backend.DownloadQueued
		switch {
		case ch == 1:
			state = backend.DownloadDownloading
		case ch%97 == 0:
			state = backend.DownloadFailed
		case ch%13 == 0:
			state = backend.DownloadFinished
		}
		q.queue = append(q.queue, download{chapter: ch, manga: ch % 40, state: state})
	}
	for _, cols := range []int{1, 2} {
		seen := map[downloadRowKey]downloadListRow{}
		cells := map[dlCell]bool{}
		covered := map[int]int{}
		for _, r := range q.listRows(cols) {
			if prev, ok := seen[r.key()]; ok {
				t.Fatalf("%d columns: key collision between %+v and %+v", cols, r, prev)
			}
			seen[r.key()] = r
			if r.kind != dlQueueCells {
				continue
			}
			for _, k := range r.cells[:r.cols] {
				if k == (dlCell{}) {
					continue
				}
				if cells[k] {
					t.Fatalf("%d columns: cell %+v appeared twice", cols, k)
				}
				cells[k] = true
				for _, id := range q.chapters(k) {
					covered[id]++
				}
			}
		}
		for _, d := range q.queue {
			if covered[d.chapter] != 1 {
				t.Fatalf("%d columns: chapter %d appeared in %d cells", cols, d.chapter, covered[d.chapter])
			}
		}
	}
}
