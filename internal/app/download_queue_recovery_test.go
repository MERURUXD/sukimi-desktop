package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadQueueRecoveryAfterFastCompletion(t *testing.T) {
	c := &inventoryConn{pages: make(chan []backend.CompletedDownload, 1)}
	e := newPolicyTestEnv(t, c)
	a := e.a
	a.mangas = []*manga{{id: 1}}
	a.detail = &detail{m: a.mangas[0], chapters: []chapter{{id: 11}}}
	q := &downloads{err: detailOf(backend.ErrServer)}
	a.downloads = q
	// The first queue request failed. Its independent inventory read
	// succeeded before the task finished. Both queue snapshots are empty.
	q.collection.checked = time.Now()
	c.pages <- []backend.CompletedDownload{{Chapter: 11, Manga: 1}}
	a.applyDownloads(q, backend.DownloadQueue{Running: true})
	if !q.collection.loading {
		t.Fatal("recovered queue skipped the inventory on an open detail page")
	}
	e.waitUntil("completed while reconnecting", func() bool {
		return !q.collection.loading && a.detail.chapters[0].downloaded
	})
	a.applyDownloads(q, backend.DownloadQueue{Running: true})
	if q.collection.loading {
		t.Fatal("a routine poll triggered another inventory read")
	}
}

func TestDownloadRetryRegistersOnlySuccessfulSubmissions(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	cmd := downloadCommand{kind: downloadRetry, ids: []int{1002}}
	var got []backend.DownloadTask
	accept := func(tasks []backend.DownloadTask) { got = append(got, tasks...) }
	if r, err := executeDownload(h.a.sessionCtx, h.a.gql(), cmd, nil, accept); err == nil || len(got) != 0 {
		t.Fatalf("partial failure registered work: %+v, %v", r, err)
	}
	if r, err := executeDownload(h.a.sessionCtx, h.a.gql(), cmd, nil, accept); err != nil || len(got) != 1 || got[0].Chapter != 1002 {
		t.Fatalf("successful retry did not restore pending activity: %+v, %v", r, err)
	}
}
