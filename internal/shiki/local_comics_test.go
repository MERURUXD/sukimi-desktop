package shiki_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	shikiserver "github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type forgedLocalScanJob struct{}

func (forgedLocalScanJob) ID() string { return "forged" }

func startEmbeddedLocalShiki(t *testing.T) (*shikiserver.Server, *sk.Session) {
	t.Helper()
	srv, err := shikiserver.New(t.Context(), shikiserver.Options{
		DataDir:  t.TempDir(),
		Embedded: true,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("start embedded shiki: %v", err)
	}
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			t.Errorf("shutdown embedded shiki: %v", err)
		}
	})
	se := sk.NewLocal(srv.Handler())
	if err := se.Restore(ctx); err != nil {
		t.Fatalf("restore local session: %v", err)
	}
	return srv, se
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeLocalFile(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return full
}

func makeCBZ(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pollLocalScan(t *testing.T, se *sk.Session, job backend.LocalScanJob) backend.LocalScanStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := se.LocalScanStatus(ctx, job)
		if err != nil {
			t.Fatalf("LocalScanStatus: %v", err)
		}
		if st.State != backend.LocalScanRunning {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("local scan %s did not finish in time (last status: %+v)", job.ID(), st)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func findLocalSource(t *testing.T, se *sk.Session) backend.Source {
	t.Helper()
	sources, err := se.Sources(ctx)
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	for _, src := range sources {
		if src.Local {
			return src
		}
	}
	t.Fatalf("no local source found in %+v", sources)
	return backend.Source{}
}

func TestLocalComicsEmbeddedEndToEnd(t *testing.T) {
	_, se := startEmbeddedLocalShiki(t)
	if !se.LocalComicsEmbedded() {
		t.Fatal("expected LocalComicsEmbedded() == true for NewLocal")
	}
	if ok, err := se.LocalComicsSupported(ctx); err != nil || !ok {
		t.Fatalf("LocalComicsSupported: got (%v, %v), want (true, nil)", ok, err)
	}

	rootDir := t.TempDir()
	pageBytes := tinyPNG(t)
	ch1Page1 := writeLocalFile(t, rootDir, "Fictional Series/1/01.png", pageBytes)
	writeLocalFile(t, rootDir, "Fictional Series/1/02.png", pageBytes)

	root, err := se.AddLocalRoot(ctx, rootDir)
	if err != nil {
		t.Fatalf("AddLocalRoot: %v", err)
	}
	if root.ID == "" || root.Path != rootDir || root.Offline || root.Books != 0 {
		t.Fatalf("unexpected added root: %+v", root)
	}

	job, err := se.ScanLocalRoot(ctx, root.ID)
	if err != nil {
		t.Fatalf("ScanLocalRoot: %v", err)
	}
	st := pollLocalScan(t, se, job)
	if st.State != backend.LocalScanSucceeded || st.Books != 1 || st.Failed != 0 || st.Done != 1 || st.Error != "" {
		t.Fatalf("unexpected initial scan status: %+v", st)
	}

	roots, err := se.LocalRoots(ctx)
	if err != nil {
		t.Fatalf("LocalRoots: %v", err)
	}
	if len(roots) != 1 || roots[0].ID != root.ID || roots[0].Books != 1 || roots[0].Offline {
		t.Fatalf("unexpected roots after scan: %+v", roots)
	}

	// Browse through existing Catalog/Books interfaces.
	localSrc := findLocalSource(t, se)
	if !localSrc.Local {
		t.Fatalf("expected Local == true, got %+v", localSrc)
	}
	page, err := se.Browse(ctx, backend.BrowseQuery{Source: localSrc.ID, Listing: backend.Popular})
	if err != nil {
		t.Fatalf("Browse local source: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Title != "Fictional Series" {
		t.Fatalf("unexpected browse items: %+v", page.Items)
	}

	detail, err := se.MangaDetail(ctx, page.Items[0].ID, false)
	if err != nil {
		t.Fatalf("MangaDetail: %v", err)
	}
	if len(detail.Chapters) != 1 {
		t.Fatalf("expected 1 chapter, got %d (%+v)", len(detail.Chapters), detail.Chapters)
	}
	pages, err := se.ChapterPages(ctx, detail.Chapters[0].ID)
	if err != nil {
		t.Fatalf("ChapterPages: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(pages))
	}
	fetched, err := se.Fetch(ctx, pages[0])
	if err != nil {
		t.Fatalf("Fetch page 0: %v", err)
	}
	if !bytes.Equal(fetched, pageBytes) {
		t.Fatalf("fetched page bytes mismatch: got %d bytes, want %d bytes", len(fetched), len(pageBytes))
	}

	// Incremental rescan: adding a second chapter does not duplicate the book.
	ch2Path := writeLocalFile(t, rootDir, "Fictional Series/2.cbz", makeCBZ(t, map[string][]byte{
		"01.png": pageBytes,
	}))
	job2, err := se.ScanLocalRoot(ctx, root.ID)
	if err != nil {
		t.Fatalf("second ScanLocalRoot: %v", err)
	}
	st2 := pollLocalScan(t, se, job2)
	if st2.State != backend.LocalScanSucceeded || st2.Books != 1 || st2.Failed != 0 || st2.Done != 1 {
		t.Fatalf("unexpected rescan status: %+v", st2)
	}
	page2, err := se.Browse(ctx, backend.BrowseQuery{Source: localSrc.ID, Listing: backend.Popular})
	if err != nil {
		t.Fatalf("Browse after rescan: %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].ID != page.Items[0].ID {
		t.Fatalf("rescan duplicated or replaced book: before=%+v after=%+v", page.Items, page2.Items)
	}
	detail2, err := se.MangaDetail(ctx, page.Items[0].ID, false)
	if err != nil {
		t.Fatalf("MangaDetail after rescan: %v", err)
	}
	if len(detail2.Chapters) != 2 {
		t.Fatalf("expected 2 chapters after rescan, got %d", len(detail2.Chapters))
	}

	// Remove root: index entry disappears, original comic files stay intact on disk.
	if err := se.RemoveLocalRoot(ctx, root.ID); err != nil {
		t.Fatalf("RemoveLocalRoot: %v", err)
	}
	rootsAfter, err := se.LocalRoots(ctx)
	if err != nil {
		t.Fatalf("LocalRoots after remove: %v", err)
	}
	if len(rootsAfter) != 0 {
		t.Fatalf("expected no roots after remove, got %+v", rootsAfter)
	}
	if got, err := os.ReadFile(ch1Page1); err != nil || !bytes.Equal(got, pageBytes) {
		t.Fatalf("original chapter 1 file damaged or missing after remove: err=%v len=%d", err, len(got))
	}
	if _, err := os.Stat(ch2Path); err != nil {
		t.Fatalf("original chapter 2 archive missing after remove: %v", err)
	}
}

func TestLocalComicsMissingOfflineAndDuplicateRoots(t *testing.T) {
	_, se := startEmbeddedLocalShiki(t)

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := se.AddLocalRoot(ctx, missingDir); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("AddLocalRoot(missing): got %v, want ErrRejected", err)
	}

	rootDir := t.TempDir()
	writeLocalFile(t, rootDir, "Solo Book/1/01.png", tinyPNG(t))

	first, err := se.AddLocalRoot(ctx, rootDir)
	if err != nil {
		t.Fatalf("first AddLocalRoot: %v", err)
	}
	job, err := se.ScanLocalRoot(ctx, first.ID)
	if err != nil {
		t.Fatalf("ScanLocalRoot: %v", err)
	}
	if st := pollLocalScan(t, se, job); st.State != backend.LocalScanSucceeded || st.Books != 1 {
		t.Fatalf("unexpected scan status: %+v", st)
	}

	// Re-adding the same directory returns the existing root without duplicating it.
	dup, err := se.AddLocalRoot(ctx, rootDir)
	if err != nil {
		t.Fatalf("duplicate AddLocalRoot: %v", err)
	}
	if dup.ID != first.ID || dup.Books != 1 || dup.Offline {
		t.Fatalf("unexpected duplicate root result: first=%+v dup=%+v", first, dup)
	}
	roots, err := se.LocalRoots(ctx)
	if err != nil {
		t.Fatalf("LocalRoots: %v", err)
	}
	if len(roots) != 1 {
		t.Fatalf("expected 1 root after duplicate add, got %+v", roots)
	}

	// Deleting the directory after indexing marks it offline and makes a scan fail.
	if err := os.RemoveAll(rootDir); err != nil {
		t.Fatal(err)
	}
	roots, err = se.LocalRoots(ctx)
	if err != nil {
		t.Fatalf("LocalRoots when offline: %v", err)
	}
	if len(roots) != 1 || !roots[0].Offline || roots[0].Books != 1 {
		t.Fatalf("expected offline root with 1 indexed book, got %+v", roots)
	}
	failJob, err := se.ScanLocalRoot(ctx, first.ID)
	if err != nil {
		t.Fatalf("ScanLocalRoot(offline): %v", err)
	}
	st := pollLocalScan(t, se, failJob)
	if st.State != backend.LocalScanFailed || st.Error == "" {
		t.Fatalf("expected LocalScanFailed with error for offline root, got %+v", st)
	}
}

func TestLocalComicsPartialScanFailure(t *testing.T) {
	_, se := startEmbeddedLocalShiki(t)

	rootDir := t.TempDir()
	writeLocalFile(t, rootDir, "Valid Book/1/01.png", tinyPNG(t))
	writeLocalFile(t, rootDir, "Corrupt Archive.cbz", []byte("not a valid zip archive"))

	root, err := se.AddLocalRoot(ctx, rootDir)
	if err != nil {
		t.Fatalf("AddLocalRoot: %v", err)
	}
	job, err := se.ScanLocalRoot(ctx, root.ID)
	if err != nil {
		t.Fatalf("ScanLocalRoot: %v", err)
	}
	st := pollLocalScan(t, se, job)
	if st.State != backend.LocalScanSucceeded || st.Books < 1 || st.Failed < 1 || st.Done != st.Books+st.Failed {
		t.Fatalf("expected partial failure with LocalScanSucceeded, got %+v", st)
	}
}

func TestLocalComicsEmbeddedFlagAndInputValidation(t *testing.T) {
	_, local := startEmbeddedLocalShiki(t)
	if !local.LocalComicsEmbedded() {
		t.Fatal("NewLocal session must report LocalComicsEmbedded() == true")
	}

	var mu sync.Mutex
	var hits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)

	remote := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	if remote.LocalComicsEmbedded() {
		t.Fatal("remote no-auth session must report LocalComicsEmbedded() == false")
	}

	for _, blank := range []string{"", "   ", "\t\n"} {
		if _, err := remote.AddLocalRoot(ctx, blank); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("AddLocalRoot(%q): got %v, want ErrRejected", blank, err)
		}
		if err := remote.RemoveLocalRoot(ctx, blank); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("RemoveLocalRoot(%q): got %v, want ErrRejected", blank, err)
		}
		if _, err := remote.ScanLocalRoot(ctx, blank); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("ScanLocalRoot(%q): got %v, want ErrRejected", blank, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("expected 0 HTTP requests for blank path/id validation, got %d", hits)
	}
}

func TestLocalComicsRemoteErrorsAndAPILevelGate(t *testing.T) {
	writeAPIError := func(w http.ResponseWriter, status int, code, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: msg})
	}

	t.Run("api level 16 returns ErrNotSupported without calling local routes", func(t *testing.T) {
		var mu sync.Mutex
		var localHits int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: "Shiki", InstanceID: "fake-16", APILevel: 16})
				return
			}
			mu.Lock()
			localHits++
			mu.Unlock()
			http.NotFound(w, r)
		}))
		t.Cleanup(ts.Close)

		se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		if ok, err := se.LocalComicsSupported(ctx); err != nil || ok {
			t.Fatalf("API 16 LocalComicsSupported: got (%v, %v), want (false, nil)", ok, err)
		}
		if _, err := se.LocalRoots(ctx); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("LocalRoots at API 16: got %v, want ErrNotSupported", err)
		}
		if _, err := se.AddLocalRoot(ctx, "/fiction/books"); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("AddLocalRoot at API 16: got %v, want ErrNotSupported", err)
		}
		if err := se.RemoveLocalRoot(ctx, "root-1"); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("RemoveLocalRoot at API 16: got %v, want ErrNotSupported", err)
		}
		if _, err := se.ScanLocalRoot(ctx, "root-1"); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("ScanLocalRoot at API 16: got %v, want ErrNotSupported", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if localHits != 0 {
			t.Fatalf("expected 0 requests to local endpoints at API 16, got %d", localHits)
		}
	})

	t.Run("api level 17 non-admin forbidden and disabled not found", func(t *testing.T) {
		mode := "forbidden"
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: "Shiki", InstanceID: "fake-17", APILevel: 17})
				return
			}
			if r.URL.Path == "/api/v1/sources" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]api.Source{
					{ID: 1, Name: "Plugin Src", Kind: "plugin", Available: true},
					{ID: 2, Name: "Local", Kind: "local", Available: true},
				})
				return
			}
			if r.URL.Path == "/api/v1/plugins" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]api.Plugin{})
				return
			}
			if strings.HasPrefix(r.URL.Path, "/api/v1/local/roots") {
				if mode == "forbidden" {
					writeAPIError(w, http.StatusForbidden, api.CodeForbidden, "admin required")
					return
				}
				writeAPIError(w, http.StatusNotFound, api.CodeNotFound, "no such endpoint")
				return
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(ts.Close)

		se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
		if ok, err := se.LocalComicsSupported(ctx); err != nil || !ok {
			t.Fatalf("API 17 LocalComicsSupported: got (%v, %v), want (true, nil)", ok, err)
		}
		sources, err := se.Sources(ctx)
		if err != nil {
			t.Fatalf("Sources: %v", err)
		}
		if len(sources) != 2 || sources[0].Local || !sources[1].Local {
			t.Fatalf("unexpected Local flags on sources: %+v", sources)
		}

		if _, err := se.LocalRoots(ctx); !errors.Is(err, backend.ErrForbidden) {
			t.Fatalf("non-admin LocalRoots: got %v, want ErrForbidden", err)
		}
		mode = "disabled"
		if _, err := se.LocalRoots(ctx); !errors.Is(err, backend.ErrNotFound) {
			t.Fatalf("disabled remote LocalRoots: got %v, want ErrNotFound", err)
		}
	})
}

func TestLocalComicsJobResultErrorsAndSessionIsolation(t *testing.T) {
	var mu sync.Mutex
	jobJSON := `{"id":"job-1","kind":"local.scan","state":"running","done":2,"total":0}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: "Shiki", InstanceID: "fake-job", APILevel: 17})
		case "/api/v1/local/roots/root-1/scan":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(api.Job{ID: "job-1", Kind: "local.scan", State: api.JobRunning})
		case "/api/v1/jobs/job-1":
			mu.Lock()
			raw := jobJSON
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, raw)
		case "/api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	other := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)

	job, err := se.ScanLocalRoot(ctx, "root-1")
	if err != nil {
		t.Fatalf("ScanLocalRoot: %v", err)
	}
	if st, err := se.LocalScanStatus(ctx, job); err != nil || st.State != backend.LocalScanRunning || st.Done != 2 {
		t.Fatalf("running status: got (%+v, %v)", st, err)
	}

	// Invalid / missing Result JSON must error, never silently return {0, 0}.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"missing", `{"id":"job-1","kind":"local.scan","state":"succeeded"}`},
		{"null", `{"id":"job-1","kind":"local.scan","state":"succeeded","result":null}`},
		{"string", `{"id":"job-1","kind":"local.scan","state":"succeeded","result":"bad"}`},
		{"array", `{"id":"job-1","kind":"local.scan","state":"succeeded","result":[]}`},
		{"wrong type", `{"id":"job-1","kind":"local.scan","state":"succeeded","result":{"books":"one","failed":0}}`},
	} {
		mu.Lock()
		jobJSON = tc.raw
		mu.Unlock()
		if st, err := se.LocalScanStatus(ctx, job); !errors.Is(err, backend.ErrLocalScanResult) {
			t.Fatalf("%s result: got (%+v, %v), want ErrLocalScanResult", tc.name, st, err)
		}
	}

	// Unknown job state.
	mu.Lock()
	jobJSON = `{"id":"job-1","kind":"local.scan","state":"mystery"}`
	mu.Unlock()
	if _, err := se.LocalScanStatus(ctx, job); !errors.Is(err, backend.ErrLocalScanState) {
		t.Fatalf("unknown state: got %v, want ErrLocalScanState", err)
	}

	// Nil, forged, and cross-session handles are rejected without hitting the server.
	if _, err := se.LocalScanStatus(ctx, nil); !errors.Is(err, backend.ErrLocalScanSessionChanged) {
		t.Fatalf("nil job: got %v, want ErrLocalScanSessionChanged", err)
	}
	if _, err := se.LocalScanStatus(ctx, forgedLocalScanJob{}); !errors.Is(err, backend.ErrLocalScanSessionChanged) {
		t.Fatalf("forged job: got %v, want ErrLocalScanSessionChanged", err)
	}
	if _, err := other.LocalScanStatus(ctx, job); !errors.Is(err, backend.ErrLocalScanSessionChanged) {
		t.Fatalf("cross-session job: got %v, want ErrLocalScanSessionChanged", err)
	}

	// Superseded epoch after SignOut rejects the old job.
	if err := se.SignOut(); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, err := se.LocalScanStatus(ctx, job); !errors.Is(err, backend.ErrLocalScanSessionChanged) {
		t.Fatalf("post-SignOut job: got %v, want ErrLocalScanSessionChanged", err)
	}
}

func TestLocalComicsContextCancelAndMalformedJSON(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: "Shiki", InstanceID: "fake-bad", APILevel: 17})
		case "/api/v1/local/roots":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[{"id":"r1","path":`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := se.LocalRoots(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LocalRoots: got %v, want context.Canceled", err)
	}

	if _, err := se.LocalRoots(ctx); err == nil {
		t.Fatal("expected error for malformed JSON from LocalRoots")
	}
	if _, err := se.AddLocalRoot(ctx, "/fiction/books"); err == nil {
		t.Fatal("expected error for malformed JSON from AddLocalRoot")
	}
}

func TestLocalScanStatusEpochSnapshot(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var jobHits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.ServerInfo{Name: "Shiki", InstanceID: "fake-epoch", APILevel: 17})
		case "/api/v1/local/roots/root-1/scan":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(api.Job{ID: "job-1", Kind: "local.scan", State: api.JobRunning})
		case "/api/v1/jobs/job-1":
			mu.Lock()
			jobHits++
			first := jobHits == 1
			mu.Unlock()
			if first {
				close(entered)
				<-release
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"job-1","kind":"local.scan","state":"succeeded","result":{"books":1,"failed":0}}`)
		case "/api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	job, err := se.ScanLocalRoot(ctx, "root-1")
	if err != nil {
		t.Fatalf("ScanLocalRoot: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := se.LocalScanStatus(ctx, job)
		errCh <- err
	}()
	<-entered
	if err := se.SignOut(); err != nil {
		close(release)
		t.Fatalf("SignOut: %v", err)
	}
	close(release)
	if err := <-errCh; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("in-flight LocalScanStatus across SignOut: got %v, want ErrNoToken", err)
	}

	// Subsequent poll on the new epoch must fail locally without hitting /api/v1/jobs/job-1.
	if _, err := se.LocalScanStatus(ctx, job); !errors.Is(err, backend.ErrLocalScanSessionChanged) {
		t.Fatalf("post-SignOut LocalScanStatus: got %v, want ErrLocalScanSessionChanged", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if jobHits != 1 {
		t.Fatalf("expected exactly 1 job request, got %d", jobHits)
	}
}

func TestLocalShelfResumeAfterRestart(t *testing.T) {
	data, root := t.TempDir(), t.TempDir()
	open := func(t *testing.T) *sk.Session {
		t.Helper()
		srv, err := shikiserver.New(t.Context(), shikiserver.Options{DataDir: data, Embedded: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := srv.Close(); err != nil {
				t.Error(err)
			}
		})
		se := sk.NewLocal(srv.Handler())
		if err := se.Restore(ctx); err != nil {
			t.Fatal(err)
		}
		return se
	}
	var book, chapter int
	if !t.Run("read", func(t *testing.T) {
		se := open(t)
		page := tinyPNG(t)
		writeLocalFile(t, root, "Fiction/01.zip", makeCBZ(t, map[string][]byte{"1.png": page, "2.png": page, "10.png": page}))
		r, err := se.AddLocalRoot(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		job, err := se.ScanLocalRoot(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if st := pollLocalScan(t, se, job); st.Books != 1 {
			t.Fatalf("scan: %+v", st)
		}
		list, err := se.Browse(ctx, backend.BrowseQuery{Source: findLocalSource(t, se).ID, Listing: backend.Popular})
		if err != nil || len(list.Items) != 1 {
			t.Fatalf("browse: %+v %v", list, err)
		}
		book = list.Items[0].ID
		if _, err := se.AddToLibrary(ctx, book); err != nil {
			t.Fatal(err)
		}
		d, err := se.MangaDetail(ctx, book, false)
		if err != nil || len(d.Chapters) != 1 {
			t.Fatalf("chapters: %+v %v", d, err)
		}
		chapter = d.Chapters[0].ID
		pages, err := se.ChapterPages(ctx, chapter)
		if err != nil || len(pages) != 3 {
			t.Fatalf("pages: %v %v", pages, err)
		}
		if _, err := se.SaveProgress(ctx, backend.Progress{Chapter: chapter, Page: 1, At: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}) {
		return
	}
	se := open(t)
	d, err := se.MangaDetail(ctx, book, false)
	if err != nil || len(d.Chapters) != 1 || d.Chapters[0].ID != chapter || d.Chapters[0].LastPage != 1 {
		t.Fatalf("resume: %+v %v", d, err)
	}
	pages, err := se.ChapterPages(ctx, chapter)
	if err != nil || len(pages) != 3 {
		t.Fatalf("pages after restart: %v %v", pages, err)
	}
	if _, err := se.Fetch(ctx, pages[d.Chapters[0].LastPage]); err != nil {
		t.Fatal(err)
	}
}
