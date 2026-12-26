package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type stubDownloadServer struct {
	mu          sync.Mutex
	downloads   []api.Download
	downloader  api.Downloader
	covers      map[int64]string
	omitSummary map[int64]bool
	rtt         time.Duration

	downloadsReqs  atomic.Int64
	downloaderReqs atomic.Int64
	summariesReqs  atomic.Int64
	totalReqs      atomic.Int64
	respBytes      atomic.Int64
	lastSummaryIDs []int64

	onDownloads  func(http.ResponseWriter, *http.Request) bool
	onDownloader func(http.ResponseWriter, *http.Request) bool
	onSummaries  func(http.ResponseWriter, *http.Request, []int64) bool

	sseMu      sync.Mutex
	sseConns   int
	sseStreams []chan api.Event
	sseReady   chan int
}

func newStubDownloadServer(t testing.TB) (*stubDownloadServer, *httptest.Server) {
	t.Helper()
	st := &stubDownloadServer{
		covers:      map[int64]string{},
		omitSummary: map[int64]bool{},
		sseReady:    make(chan int, 8),
	}
	srv := httptest.NewServer(http.HandlerFunc(st.serveHTTP))
	t.Cleanup(srv.Close)
	return st, srv
}

func (st *stubDownloadServer) writeJSON(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	st.respBytes.Add(int64(len(b)))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (st *stubDownloadServer) sleepRTT(ctx context.Context) bool {
	if st.rtt <= 0 {
		return true
	}
	timer := time.NewTimer(st.rtt)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (st *stubDownloadServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v1/downloads":
		st.totalReqs.Add(1)
		st.downloadsReqs.Add(1)
		if !st.sleepRTT(r.Context()) {
			return
		}
		if st.onDownloads != nil && st.onDownloads(w, r) {
			return
		}
		st.mu.Lock()
		items := slices.Clone(st.downloads)
		st.mu.Unlock()
		st.writeJSON(w, items)

	case "/api/v1/downloader":
		st.totalReqs.Add(1)
		st.downloaderReqs.Add(1)
		if !st.sleepRTT(r.Context()) {
			return
		}
		if st.onDownloader != nil && st.onDownloader(w, r) {
			return
		}
		st.mu.Lock()
		d := st.downloader
		st.mu.Unlock()
		st.writeJSON(w, d)

	case "/api/v1/manga/summaries":
		st.totalReqs.Add(1)
		st.summariesReqs.Add(1)
		if !st.sleepRTT(r.Context()) {
			return
		}
		var req api.MangaSummariesRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		st.lastSummaryIDs = slices.Clone(req.IDs)
		st.mu.Unlock()
		if st.onSummaries != nil && st.onSummaries(w, r, req.IDs) {
			return
		}
		st.mu.Lock()
		out := make([]api.MangaSummary, 0, len(req.IDs))
		for _, id := range req.IDs {
			if st.omitSummary[id] {
				continue
			}
			out = append(out, syntheticMangaSummary(id, st.covers[id]))
		}
		st.mu.Unlock()
		st.writeJSON(w, out)

	case "/api/v1/library/update":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"running":[]}`))

	case "/api/v1/events":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(": connected\n\n"))
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}
		ch := make(chan api.Event, 16)
		st.sseMu.Lock()
		st.sseConns++
		connNum := st.sseConns
		st.sseStreams = append(st.sseStreams, ch)
		st.sseMu.Unlock()
		select {
		case st.sseReady <- connNum:
		default:
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				b, _ := json.Marshal(ev)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}

	case "/api/v1/auth/logout":
		w.WriteHeader(http.StatusNoContent)

	default:
		http.NotFound(w, r)
	}
}

func (st *stubDownloadServer) pushEvent(ev api.Event) {
	st.sseMu.Lock()
	defer st.sseMu.Unlock()
	for _, ch := range st.sseStreams {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (st *stubDownloadServer) dropStreams() {
	st.sseMu.Lock()
	streams := st.sseStreams
	st.sseStreams = nil
	st.sseMu.Unlock()
	for _, ch := range streams {
		close(ch)
	}
}

func syntheticMangaSummary(id int64, cover string) api.MangaSummary {
	now := time.Unix(1_760_000_000, 0).UTC()
	return api.MangaSummary{
		Manga: api.Manga{
			ID:           id,
			SourceID:     4242,
			URL:          fmt.Sprintf("/fictional/manga/%d", id),
			Title:        fmt.Sprintf("Fictional Manga %d", id),
			Author:       fmt.Sprintf("Author %d", id),
			Artist:       fmt.Sprintf("Artist %d", id),
			Description:  strings.Repeat("Synthetic synopsis text for benchmark payload sizing. ", 6),
			Genres:       []string{"Adventure", "Mystery", "Fantasy", "Slice of Life"},
			Status:       1,
			ThumbnailURL: fmt.Sprintf("https://example.invalid/thumb/%d.jpg", id),
			Cover:        cover,
			Initialized:  true,
		},
		InLibrary:       true,
		ChapterCount:    120,
		UnreadCount:     14,
		DownloadedCount: 8,
		LastReadAt:      &now,
		LastReadChapter: &api.ChapterRef{ID: id*1000 + 106, Name: "Chapter 106", Number: 106},
		FirstUnreadChapter: &api.UnreadChapter{
			ID:        id*1000 + 107,
			Name:      "Chapter 107",
			Number:    107,
			PageCount: 24,
		},
		LatestFetchedAt:  &now,
		LatestUploadedAt: &now,
	}
}

func seedSyntheticQueue(st *stubDownloadServer, queueLen, mangaCount int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.downloads = make([]api.Download, queueLen)
	st.covers = make(map[int64]string, mangaCount)
	states := []string{api.DownloadDownloading, api.DownloadQueued, api.DownloadDone, api.DownloadFailed}
	for m := 1; m <= mangaCount; m++ {
		st.covers[int64(m)] = fmt.Sprintf("/api/v1/covers/%d?v=1", m)
	}
	for i := range queueLen {
		mangaID := int64((i % mangaCount) + 1)
		pages := 20
		done := i % 21
		st.downloads[i] = api.Download{
			ChapterID:   int64(10_000 + i),
			MangaID:     mangaID,
			SourceID:    4242,
			MangaTitle:  fmt.Sprintf("Fictional Manga %d", mangaID),
			ChapterName: fmt.Sprintf("Chapter %d", i+1),
			State:       states[i%len(states)],
			Done:        done,
			Pages:       pages,
			Tries:       i % 3,
		}
	}
}

// Fail-first regression test: /api/v1/downloads and /api/v1/downloader are independent
// and must run concurrently rather than sequentially.
func TestDownloadQueueFetchesDownloadsAndDownloaderConcurrently(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	bothArrived := make(chan struct{})
	var inflight atomic.Int32
	barrier := func(w http.ResponseWriter, r *http.Request) bool {
		if inflight.Add(1) == 2 {
			close(bothArrived)
		}
		select {
		case <-bothArrived:
			return false
		case <-time.After(250 * time.Millisecond):
			http.Error(w, `{"code":"internal","message":"requests were not concurrent"}`, http.StatusInternalServerError)
			return true
		case <-r.Context().Done():
			return true
		}
	}
	st.onDownloads = barrier
	st.onDownloader = barrier

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("DownloadQueue did not fetch downloads and downloader concurrently: %v", err)
	}
}

// Fail-first regression test: steady-state polls must reuse cached covers and skip
// redundant POST /api/v1/manga/summaries requests while returning identical output.
func TestDownloadQueueCachesCoversAcrossPolls(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	seedSyntheticQueue(st, 6, 2)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	cold, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("cold DownloadQueue failed: %v", err)
	}
	if got := st.summariesReqs.Load(); got != 1 {
		t.Fatalf("cold summaries requests = %d, want 1", got)
	}

	warm, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("warm DownloadQueue failed: %v", err)
	}
	if got := st.summariesReqs.Load(); got != 1 {
		t.Fatalf("warm poll triggered redundant summaries request: total = %d, want 1", got)
	}
	if !reflect.DeepEqual(cold, warm) {
		t.Fatalf("warm poll output differed from cold poll:\ncold: %+v\nwarm: %+v", cold, warm)
	}
}

func TestDownloadQueueEmptyQueue(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	st.downloader = api.Downloader{Paused: true, Full: true, FilesMissing: true}

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	got, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("DownloadQueue failed: %v", err)
	}
	if got.Running || !got.Full || !got.FilesMissing || len(got.Items) != 0 {
		t.Fatalf("unexpected empty queue result: %+v", got)
	}
	if reqs := st.summariesReqs.Load(); reqs != 0 {
		t.Fatalf("empty queue called summaries %d times, want 0", reqs)
	}
}

func TestDownloadQueuePartialMissingSummariesAndRecovery(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	seedSyntheticQueue(st, 3, 2)
	st.omitSummary[2] = true

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	first, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("first poll failed: %v", err)
	}
	if first.Items[0].Cover != "/api/v1/covers/1?v=1" || first.Items[1].Cover != "" {
		t.Fatalf("unexpected covers with omitted summary: item0=%q item1=%q", first.Items[0].Cover, first.Items[1].Cover)
	}

	// Once the server provides summary 2, the next poll should fetch only ID 2 (not 1) and recover its cover.
	st.mu.Lock()
	st.omitSummary[2] = false
	st.covers[2] = "/api/v1/covers/2?v=recovered"
	st.mu.Unlock()

	second, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("second poll failed: %v", err)
	}
	if second.Items[1].Cover != "/api/v1/covers/2?v=recovered" {
		t.Fatalf("cover did not recover after server populated summary: got %q", second.Items[1].Cover)
	}
	st.mu.Lock()
	lastIDs := slices.Clone(st.lastSummaryIDs)
	st.mu.Unlock()
	if !slices.Equal(lastIDs, []int64{2}) {
		t.Fatalf("recovery poll requested summary IDs %v, want [2]", lastIDs)
	}

	// Third poll should be fully cached.
	before := st.summariesReqs.Load()
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("third poll failed: %v", err)
	}
	if after := st.summariesReqs.Load(); after != before {
		t.Fatalf("expected 0 summaries calls after recovery, got %d", after-before)
	}
}

func TestDownloadQueueUnknownStateAndProgress(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	st.covers[10] = "/api/v1/covers/10?v=1"
	st.downloads = []api.Download{
		{ChapterID: 101, MangaID: 10, SourceID: 77, MangaTitle: "Star", ChapterName: "Ch 1", State: "unexpected_future_state", Done: 0, Pages: 0, Tries: 1},
		{ChapterID: 102, MangaID: 10, SourceID: 77, MangaTitle: "Star", ChapterName: "Ch 2", State: api.DownloadDownloading, Done: 5, Pages: 20, Tries: 2},
		{ChapterID: 103, MangaID: 10, SourceID: 77, MangaTitle: "Star", ChapterName: "Ch 3", State: api.DownloadDone, Done: 20, Pages: 20, Tries: 0},
		{ChapterID: 104, MangaID: 10, SourceID: 77, MangaTitle: "Star", ChapterName: "Ch 4", State: api.DownloadFailed, Done: 3, Pages: 12, Tries: 3},
	}

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	got, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("DownloadQueue failed: %v", err)
	}
	want := backend.DownloadQueue{
		Running: true,
		Items: []backend.Download{
			{Chapter: 101, Manga: 10, Title: "Star", Cover: "/api/v1/covers/10?v=1", SourceID: "77", Name: "Ch 1", Pages: 0, Progress: 0, State: backend.DownloadQueued, Tries: 1},
			{Chapter: 102, Manga: 10, Title: "Star", Cover: "/api/v1/covers/10?v=1", SourceID: "77", Name: "Ch 2", Pages: 20, Progress: 0.25, State: backend.DownloadDownloading, Tries: 2},
			{Chapter: 103, Manga: 10, Title: "Star", Cover: "/api/v1/covers/10?v=1", SourceID: "77", Name: "Ch 3", Pages: 20, Progress: 1, State: backend.DownloadFinished, Tries: 0},
			{Chapter: 104, Manga: 10, Title: "Star", Cover: "/api/v1/covers/10?v=1", SourceID: "77", Name: "Ch 4", Pages: 12, Progress: 0.25, State: backend.DownloadFailed, Tries: 3},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DownloadQueue mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestDownloadQueueInvalidatesCoversOnMangaEvent(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	seedSyntheticQueue(st, 2, 2)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("initial DownloadQueue failed: %v", err)
	}

	changedCh := make(chan backend.Change, 8)
	watchCtx, stopWatch := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watchCtx, backend.Watcher{
			Live:    func(bool) {},
			Job:     func(backend.UpdateJob) {},
			Changed: func(c backend.Change) { changedCh <- c },
		})
	}()
	t.Cleanup(func() { stopWatch(); <-done })

	select {
	case <-st.sseReady:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE connection")
	}

	// Selective invalidation for manga 1 only.
	st.mu.Lock()
	st.covers[1] = "/api/v1/covers/1?v=2"
	st.covers[2] = "/api/v1/covers/2?v=2"
	st.mu.Unlock()
	st.pushEvent(api.Event{Type: api.EventManga, Changed: &api.Changed{MangaIDs: []int64{1}}})
	select {
	case <-changedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for selective EventManga")
	}

	got, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("DownloadQueue after selective EventManga failed: %v", err)
	}
	if got.Items[0].Cover != "/api/v1/covers/1?v=2" {
		t.Fatalf("manga 1 cover = %q, want updated v=2", got.Items[0].Cover)
	}
	if got.Items[1].Cover != "/api/v1/covers/2?v=1" {
		t.Fatalf("manga 2 cover = %q, want still cached v=1", got.Items[1].Cover)
	}
	st.mu.Lock()
	lastIDs := slices.Clone(st.lastSummaryIDs)
	st.mu.Unlock()
	if !slices.Equal(lastIDs, []int64{1}) {
		t.Fatalf("selective invalidation requested %v, want [1]", lastIDs)
	}

	// Empty MangaIDs clears the entire cover cache.
	st.pushEvent(api.Event{Type: api.EventManga, Changed: &api.Changed{}})
	select {
	case <-changedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for full EventManga")
	}

	got, err = se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("DownloadQueue after full EventManga failed: %v", err)
	}
	if got.Items[1].Cover != "/api/v1/covers/2?v=2" {
		t.Fatalf("manga 2 cover after full invalidation = %q, want v=2", got.Items[1].Cover)
	}
}

func TestDownloadQueueInvalidatesCoversOnSSEReconnect(t *testing.T) {
	t.Cleanup(sk.SetRetryBackoff(15*time.Millisecond, 50*time.Millisecond))
	st, srv := newStubDownloadServer(t)
	seedSyntheticQueue(st, 2, 2)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("initial DownloadQueue failed: %v", err)
	}

	watchCtx, stopWatch := context.WithCancel(t.Context())
	done := make(chan struct{})
	liveCh := make(chan bool, 8)
	go func() {
		defer close(done)
		se.Watch(watchCtx, backend.Watcher{
			Live: func(up bool) { liveCh <- up },
			Job:  func(backend.UpdateJob) {},
		})
	}()
	t.Cleanup(func() { stopWatch(); <-done })

	// Wait for first SSE connection.
	select {
	case <-st.sseReady:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial SSE connection")
	}

	// Update cover on server, then drop the SSE stream to trigger reconnect.
	st.mu.Lock()
	st.covers[1] = "/api/v1/covers/1?v=reconnected"
	st.mu.Unlock()
	st.dropStreams()

	// Wait for second SSE connection and its Live(true) signal (which happens right after cache clear).
	select {
	case connNum := <-st.sseReady:
		if connNum < 2 {
			t.Fatalf("expected reconnect connNum >= 2, got %d", connNum)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE reconnect")
	}
	// Drain until we see the second Live(true).
	trueCount := 0
	deadline := time.After(2 * time.Second)
	for trueCount < 2 {
		select {
		case up := <-liveCh:
			if up {
				trueCount++
			}
		case <-deadline:
			t.Fatalf("timed out waiting for second Live(true), saw %d", trueCount)
		}
	}

	got, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("DownloadQueue after reconnect failed: %v", err)
	}
	if got.Items[0].Cover != "/api/v1/covers/1?v=reconnected" {
		t.Fatalf("cover after SSE reconnect = %q, want v=reconnected", got.Items[0].Cover)
	}
}

func TestDownloadQueueSignOutIsolatesCoverCache(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	seedSyntheticQueue(st, 2, 2)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("epoch 0 DownloadQueue failed: %v", err)
	}

	// Update server cover and SignOut; epoch 1 must not see epoch 0's cached cover.
	st.mu.Lock()
	st.covers[1] = "/api/v1/covers/1?v=epoch1"
	st.mu.Unlock()
	if err := se.SignOut(); err != nil {
		t.Fatalf("SignOut failed: %v", err)
	}

	got, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("epoch 1 DownloadQueue failed: %v", err)
	}
	if got.Items[0].Cover != "/api/v1/covers/1?v=epoch1" {
		t.Fatalf("epoch 1 cover = %q, want v=epoch1", got.Items[0].Cover)
	}

	// Now test an in-flight summaries response crossing SignOut: it must return ErrNoToken
	// and must NOT write stale covers into the new epoch's cache.
	if err := se.SignOut(); err != nil {
		t.Fatalf("second SignOut failed: %v", err)
	}
	inSummaries := make(chan struct{})
	releaseSummaries := make(chan struct{})
	var blockedOnce atomic.Bool
	st.onSummaries = func(w http.ResponseWriter, r *http.Request, ids []int64) bool {
		if blockedOnce.CompareAndSwap(false, true) {
			close(inSummaries)
			select {
			case <-releaseSummaries:
			case <-r.Context().Done():
				return true
			}
			st.writeJSON(w, []api.MangaSummary{
				syntheticMangaSummary(1, "/api/v1/covers/1?v=stale-from-old-epoch"),
				syntheticMangaSummary(2, "/api/v1/covers/2?v=stale-from-old-epoch"),
			})
			return true
		}
		return false
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := se.DownloadQueue(t.Context())
		errCh <- err
	}()

	select {
	case <-inSummaries:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for summaries request to start")
	}

	st.mu.Lock()
	st.covers[1] = "/api/v1/covers/1?v=epoch3-fresh"
	st.mu.Unlock()
	if err := se.SignOut(); err != nil {
		t.Fatalf("third SignOut failed: %v", err)
	}
	close(releaseSummaries)

	select {
	case err := <-errCh:
		if !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("in-flight DownloadQueue across SignOut returned %v, want ErrNoToken", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight DownloadQueue to finish")
	}

	fresh, err := se.DownloadQueue(t.Context())
	if err != nil {
		t.Fatalf("epoch 3 DownloadQueue failed: %v", err)
	}
	if fresh.Items[0].Cover != "/api/v1/covers/1?v=epoch3-fresh" {
		t.Fatalf("epoch 3 cover = %q, want v=epoch3-fresh (stale write leaked)", fresh.Items[0].Cover)
	}
}

func TestDownloadQueueCoverCacheCapacityCap(t *testing.T) {
	st, srv := newStubDownloadServer(t)
	// First batch: 2048 unique manga IDs (1..2048) with minimal summary payloads for fast -race execution.
	seedSyntheticQueue(st, 2048, 2048)
	st.onSummaries = func(w http.ResponseWriter, r *http.Request, ids []int64) bool {
		st.mu.Lock()
		out := make([]api.MangaSummary, 0, len(ids))
		for _, id := range ids {
			out = append(out, api.MangaSummary{Manga: api.Manga{ID: id, Cover: st.covers[id]}})
		}
		st.mu.Unlock()
		st.writeJSON(w, out)
		return true
	}

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("first batch DownloadQueue failed: %v", err)
	}
	if got := st.summariesReqs.Load(); got != 1 {
		t.Fatalf("first batch summaries reqs = %d, want 1", got)
	}

	// Second batch: 1 new manga ID (2049), which pushes total over the 2048 cap and triggers cache clear/rebuild.
	st.mu.Lock()
	st.covers[2049] = "/api/v1/covers/2049?v=1"
	st.downloads = []api.Download{
		{ChapterID: 99999, MangaID: 2049, SourceID: 4242, MangaTitle: "Overflow", ChapterName: "Ch 1", State: api.DownloadQueued},
	}
	st.mu.Unlock()
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("overflow DownloadQueue failed: %v", err)
	}
	if got := st.summariesReqs.Load(); got != 2 {
		t.Fatalf("overflow summaries reqs = %d, want 2", got)
	}

	// Now polling manga 1 again must miss cache (since cap reset cleared older entries).
	st.mu.Lock()
	st.downloads = []api.Download{
		{ChapterID: 10001, MangaID: 1, SourceID: 4242, MangaTitle: "Fictional Manga 1", ChapterName: "Ch 1", State: api.DownloadQueued},
	}
	st.mu.Unlock()
	if _, err := se.DownloadQueue(t.Context()); err != nil {
		t.Fatalf("post-cap DownloadQueue failed: %v", err)
	}
	if got := st.summariesReqs.Load(); got != 3 {
		t.Fatalf("expected cache cap reset to evict manga 1 and trigger summaries call 3, got %d", got)
	}
}

func TestDownloadQueueErrorPropagation(t *testing.T) {
	t.Run("downloads error not masked by downloader cancellation", func(t *testing.T) {
		st, srv := newStubDownloadServer(t)
		st.onDownloads = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":"internal","message":"downloads boom"}`))
			return true
		}
		st.onDownloader = func(w http.ResponseWriter, r *http.Request) bool {
			<-r.Context().Done()
			return true
		}

		se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		_, err := se.DownloadQueue(t.Context())
		if !errors.Is(err, backend.ErrServer) {
			t.Fatalf("err = %v, want backend.ErrServer (not context.Canceled)", err)
		}
	})

	t.Run("downloader error not masked by downloads cancellation", func(t *testing.T) {
		st, srv := newStubDownloadServer(t)
		st.onDownloads = func(w http.ResponseWriter, r *http.Request) bool {
			<-r.Context().Done()
			return true
		}
		st.onDownloader = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"unavailable","message":"downloader down"}`))
			return true
		}

		se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		_, err := se.DownloadQueue(t.Context())
		if !errors.Is(err, backend.ErrUnavailable) {
			t.Fatalf("err = %v, want backend.ErrUnavailable (not context.Canceled)", err)
		}
	})

	t.Run("summaries error propagates", func(t *testing.T) {
		st, srv := newStubDownloadServer(t)
		seedSyntheticQueue(st, 2, 2)
		st.onSummaries = func(w http.ResponseWriter, r *http.Request, ids []int64) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":"too_many_requests","message":"slow down"}`))
			return true
		}

		se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		_, err := se.DownloadQueue(t.Context())
		if !errors.Is(err, backend.ErrServerBusy) {
			t.Fatalf("err = %v, want backend.ErrServerBusy", err)
		}
	})
}

func BenchmarkDownloadQueue(b *testing.B) {
	scales := []struct {
		name string
		qLen int
		mCnt int
	}{
		{"empty_Q0_M0", 0, 0},
		{"small_Q5_M2", 5, 2},
		{"typical_Q50_M10", 50, 10},
		{"stress_Q2000_M300", 2000, 300},
	}
	rtts := []time.Duration{0, 50 * time.Millisecond}

	for _, rtt := range rtts {
		for _, sc := range scales {
			name := fmt.Sprintf("rtt=%s/%s", rtt, sc.name)
			b.Run(name, func(b *testing.B) {
				st, srv := newStubDownloadServer(b)
				st.rtt = rtt
				if sc.qLen > 0 {
					seedSyntheticQueue(st, sc.qLen, sc.mCnt)
				}
				se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
				// Warm up once for steady-state polling measurement.
				if _, err := se.DownloadQueue(b.Context()); err != nil {
					b.Fatalf("warmup DownloadQueue failed: %v", err)
				}
				st.totalReqs.Store(0)
				st.summariesReqs.Store(0)
				st.respBytes.Store(0)

				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := se.DownloadQueue(b.Context()); err != nil {
						b.Fatalf("DownloadQueue failed: %v", err)
					}
				}
				b.StopTimer()
				if b.N > 0 {
					b.ReportMetric(float64(st.totalReqs.Load())/float64(b.N), "reqs/op")
					b.ReportMetric(float64(st.summariesReqs.Load())/float64(b.N), "summaries_reqs/op")
					b.ReportMetric(float64(st.respBytes.Load())/float64(b.N), "resp_B/op")
				}
			})
		}
	}
}

func BenchmarkDownloadQueueCold50ms(b *testing.B) {
	st, srv := newStubDownloadServer(b)
	st.rtt = 50 * time.Millisecond
	seedSyntheticQueue(st, 50, 10)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		if _, err := se.DownloadQueue(b.Context()); err != nil {
			b.Fatalf("cold DownloadQueue failed: %v", err)
		}
	}
	b.StopTimer()
	if b.N > 0 {
		b.ReportMetric(float64(st.totalReqs.Load())/float64(b.N), "reqs/op")
		b.ReportMetric(float64(st.respBytes.Load())/float64(b.N), "resp_B/op")
	}
}
