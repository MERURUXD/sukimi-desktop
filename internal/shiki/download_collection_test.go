package shiki_test

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestDownloadDetailDoesNotInitializeTheSource(t *testing.T) {
	f, se := pluginSession(t, false)
	d, err := backend.DownloadDetail(t.Context(), se, 44)
	if err != nil || len(d.Chapters) != 1 || d.Chapters[0].ID != 440 || len(f.wrote()) != 0 {
		t.Fatalf("opening stored chapters contacted the source: detail %+v, writes %v, error %v", d, f.wrote(), err)
	}
}

func downloadedArchive(t *testing.T) ([]byte, [][]byte) {
	t.Helper()
	var zipFile bytes.Buffer
	z := zip.NewWriter(&zipFile)
	var pages [][]byte
	for i := range 12 {
		p, err := z.Create(fmt.Sprintf("%03d.png", i+1))
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, i+1, 2))
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write(buf.Bytes()); err != nil {
			t.Fatal(err)
		}
		pages = append(pages, buf.Bytes())
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return zipFile.Bytes(), pages
}

func TestCompletedDownloadsEmbedded(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "shiki")
	srv, err := shiki.New(ctx, shiki.Options{DataDir: dir, Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var conn backend.Conn = sk.NewLocal(srv.Handler())
	collection, ok := conn.(backend.DownloadCollection)
	if !ok {
		t.Fatal("Shiki does not implement backend.DownloadCollection")
	}
	if got, err := collection.CompletedDownloads(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty collection = %v, %v", got, err)
	}

	// Backups omit downloads. Seed a temporary catalog and real archives
	// without installing a source or contacting any image server.
	db, err := sql.Open("sqlite", filepath.Join(dir, "shiki.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `
		INSERT INTO source(id, key, kind, name) VALUES (42, 'fiction', 'foreign', 'Fiction');
		INSERT INTO manga(id, source_id, url, title, thumbnail_url, created_at)
			VALUES (71, 42, '/harbor', 'Harbor', '/harbor/cover', 1000);
		WITH RECURSIVE chapters(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM chapters WHERE n < 201)
		INSERT INTO chapter(id, manga_id, url, name, scanlator, number, source_order, fetched_at, missing_since)
			SELECT n, 71, '/harbor/' || n, 'Chapter ' || n, 'Studio', n + 0.5, 201-n, 1234567,
				CASE WHEN n = 1 THEN 2345678 END FROM chapters;
		INSERT INTO download(chapter_id, state, position, file, pages, queued_at, completed_at, retention)
			SELECT id, 'done', id, id || '.cbz', 12, 2000000, CASE WHEN id = 201 THEN 3456789 END,
				CASE WHEN id = 2 THEN 2 ELSE 1 END FROM chapter WHERE manga_id = 71;`)
	if err != nil {
		t.Fatal(err)
	}
	volume := filepath.Join(dir, "downloads")
	archive, pages := downloadedArchive(t)
	if _, err := db.ExecContext(ctx, "UPDATE download SET size = ?", len(archive)); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 201; i++ {
		if err := os.WriteFile(filepath.Join(volume, strconv.Itoa(i)+".cbz"), archive, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := collection.CompletedDownloads(ctx)
	if err != nil || len(got) != 201 {
		t.Fatalf("got %d downloads, %v, want 201", len(got), err)
	}
	listing, err := conn.(backend.DownloadListings).DownloadListings(ctx, []int{71})
	if err != nil || len(listing[71]) != 200 || listing[71][0].ID != 2 || !listing[71][0].Downloaded || listing[71][199].ID != 201 {
		t.Fatalf("live chapter context incomplete or in reverse order: %d, %v", len(listing[71]), err)
	}
	if !strings.HasPrefix(got[0].Cover, "/api/v1/manga/71/cover?") {
		t.Fatalf("missing versioned cover: %q", got[0].Cover)
	}
	for i, item := range got {
		id := 201 - i
		want := backend.CompletedDownload{
			Chapter: id, Manga: 71, SourceID: "42", Title: "Harbor", Cover: got[0].Cover,
			Name: "Chapter " + strconv.Itoa(id), Scanlator: "Studio", Order: -i, Number: float64(id) + 0.5,
			Pages: 12, FetchedAt: 1234, Missing: id == 1, Retained: id == 2,
		}
		if id == 201 {
			want.CompletedAt = 3456
		}
		if item != want {
			t.Fatalf("item %d = %+v, want %+v", i, item, want)
		}
	}
	detail, err := conn.MangaDetail(ctx, 71, false)
	if err != nil || len(detail.Chapters) != len(got) {
		t.Fatalf("got %d chapters in detail, %v", len(detail.Chapters), err)
	}
	slices.SortFunc(got, func(a, b backend.CompletedDownload) int { return cmp.Compare(a.Order, b.Order) })
	for i, ch := range detail.Chapters {
		if got[i].Chapter != ch.ID {
			t.Fatalf("chapter at %d in ascending order = %d, detail has %d", i, got[i].Chapter, ch.ID)
		}
	}

	// The oldest chapter was withdrawn, belongs to a title outside the
	// library and has no source plugin. Its saved pages must still open.
	paths, err := conn.ChapterPages(ctx, 1)
	if err != nil || len(paths) != len(pages) {
		t.Fatalf("withdrawn chapter: got %d paths, error %v", len(paths), err)
	}
	for i, path := range paths {
		if data, err := conn.Fetch(ctx, path); err != nil || !bytes.Equal(data, pages[i]) {
			t.Fatalf("wrong embedded page %d (%d bytes), error %v", i, len(data), err)
		}
	}
	if err := os.Remove(filepath.Join(volume, "201.cbz")); err != nil {
		t.Fatal(err)
	}
	if current, err := collection.CompletedDownloads(ctx); err != nil || len(current) != 201 || !current[0].Unavailable || current[1].Unavailable {
		t.Fatalf("Failed to separate inaccessible file: %v, count %d", err, len(current))
	}
	if err := os.Rename(volume, volume+".offline"); err != nil {
		t.Fatal(err)
	}
	if got, err := collection.CompletedDownloads(ctx); got != nil || !errors.Is(err, backend.ErrDownloadsMissing) {
		t.Fatalf("missing volume = %d downloads, %v", len(got), err)
	}
}

func completedPage(chapter int64, next string) api.CompletedDownloadPage {
	return api.CompletedDownloadPage{Items: []api.CompletedDownload{{
		ChapterID: chapter, MangaID: 7, SourceID: 31, MangaTitle: "Harbor", ChapterName: "Extra",
		Number: -1, Pages: 3,
	}}, Next: next}
}

func completedMux(level int, page http.HandlerFunc) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/info", func(w http.ResponseWriter, r *http.Request) {
		writeAPIJSON(w, api.ServerInfo{Name: sk.Name, APILevel: level})
	})
	mux.HandleFunc("GET /api/v1/downloads/completed", page)
	return mux
}

func TestCompletedDownloadsLegacyServer(t *testing.T) {
	se := sk.NewLocal(completedMux(28, func(w http.ResponseWriter, r *http.Request) {
		t.Error("queried completed downloads before API level 29")
	}))
	if got, err := se.CompletedDownloads(t.Context()); got != nil || !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("legacy server = %v, %v", got, err)
	}
}

func TestCompletedDownloadsRejectsIncompleteCollection(t *testing.T) {
	oversized := make([]api.CompletedDownload, 201)
	for i := range oversized {
		oversized[i] = completedPage(int64(i+10), "").Items[0]
	}
	for _, tc := range []struct {
		name string
		page api.CompletedDownloadPage
	}{
		{"missing items", api.CompletedDownloadPage{}},
		{"empty continuation", api.CompletedDownloadPage{Items: []api.CompletedDownload{}, Next: "c"}},
		{"oversized", api.CompletedDownloadPage{Items: oversized}},
		{"invalid chapter", completedPage(0, "")},
		{"invalid manga", api.CompletedDownloadPage{Items: []api.CompletedDownload{{ChapterID: 1, SourceID: 31}}}},
		{"invalid source", api.CompletedDownloadPage{Items: []api.CompletedDownload{{ChapterID: 1, MangaID: 7}}}},
		{"negative pages", api.CompletedDownloadPage{Items: []api.CompletedDownload{{ChapterID: 1, MangaID: 7, SourceID: 31, Pages: -1}}}},
		{"duplicate chapter", completedPage(3, "")},
		{"cursor stalled", completedPage(1, "b")},
		{"cursor cycle", completedPage(1, "a")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			se := sk.NewLocal(completedMux(29, func(w http.ResponseWriter, r *http.Request) {
				switch calls.Add(1) {
				case 1:
					writeAPIJSON(w, completedPage(3, "a"))
				case 2:
					writeAPIJSON(w, completedPage(2, "b"))
				case 3:
					writeAPIJSON(w, tc.page)
				default:
					t.Error("followed a broken continuation")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			if got, err := se.CompletedDownloads(t.Context()); got != nil || !errors.Is(err, backend.ErrIncomplete) {
				t.Fatalf("got %d downloads, %v, want no results and ErrIncomplete", len(got), err)
			}
		})
	}
}

func TestCompletedDownloadsAbortsPageWalk(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"missing volume", backend.ErrDownloadsMissing},
		{"unauthorized", backend.ErrNoToken},
		{"forbidden", backend.ErrForbidden},
		{"sign out", backend.ErrNoToken},
		{"cancel", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var se *sk.Session
			se = sk.NewLocal(completedMux(29, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("cursor") {
				case "":
					writeAPIJSON(w, completedPage(3, "next"))
				case "next":
					switch tc.name {
					case "missing volume":
						writeAPIError(w, http.StatusConflict, api.CodeConflict, "volume offline")
					case "unauthorized":
						writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "expired")
					case "forbidden":
						writeAPIError(w, http.StatusForbidden, api.CodeForbidden, "forbidden")
					case "sign out":
						if err := se.SignOut(); err != nil {
							t.Error(err)
						}
						writeAPIJSON(w, completedPage(2, "last"))
					case "cancel":
						cancel()
					}
				default:
					t.Error("continued after the session ended")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			if got, err := se.CompletedDownloads(ctx); got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got %v, %v, want no results and %v", got, err, tc.want)
			}
		})
	}
}

func TestCompletedDownloadsRefreshesOnlyExpiredPage(t *testing.T) {
	var calls atomic.Int32
	mux := completedMux(29, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("limit") != "200" {
			t.Error("expected limit=200")
		}
		switch calls.Add(1) {
		case 1:
			if q.Has("cursor") {
				t.Error("unexpected initial cursor")
			}
			writeAPIJSON(w, completedPage(2, "opaque+cursor&x"))
		case 2, 3:
			if q.Get("cursor") != "opaque+cursor&x" {
				t.Error("did not preserve the opaque cursor")
			}
			if r.Header.Get("Authorization") != "Bearer renewed" {
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "expired")
				return
			}
			writeAPIJSON(w, completedPage(1, ""))
		default:
			t.Error("unexpected additional request")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		writeAPIJSON(w, api.Session{AccessToken: "original", RefreshToken: "fiction", ExpiresIn: 3600})
	})
	mux.HandleFunc("POST /api/v1/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		writeAPIJSON(w, api.Session{AccessToken: "renewed", RefreshToken: "fiction-2", ExpiresIn: 3600})
	})
	se := sk.NewLocal(mux)
	if err := se.Login(t.Context(), "reader", "fiction"); err != nil {
		t.Fatal(err)
	}
	got, err := se.CompletedDownloads(t.Context())
	if err != nil || len(got) != 2 || got[0].Chapter != 2 || got[1].Chapter != 1 || got[1].Number != -1 || got[1].FetchedAt != 0 || calls.Load() != 3 {
		t.Fatalf("after refresh = %+v, %v (%d requests)", got, err, calls.Load())
	}
}

func TestDownloadReceiptsEmbedded(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	srv, err := shiki.New(ctx, shiki.Options{DataDir: dir, Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	conn := sk.NewLocal(srv.Handler())
	if err := conn.SetDownloading(ctx, false); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "shiki.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO source(id, key, kind, name) VALUES (42, 'fiction', 'foreign', 'Fiction');
		INSERT INTO manga(id, source_id, url, title, created_at) VALUES (71, 42, '/harbor', 'Harbor', 1000);
		INSERT INTO chapter(id, manga_id, url, name, number, source_order, fetched_at)
			VALUES (1, 71, '/harbor/1', 'One', 1, 1, 1234567), (2, 71, '/harbor/2', 'Two', 2, 0, 1234567);`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	reopen := func() *offline.Store {
		t.Helper()
		owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "fiction"}, 1)
		st, err := offline.Open(root, owner, "local")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := reopen()
	ids := []int{1, 2}
	var tasks []backend.DownloadTask
	_, err = conn.QueueDownloads(ctx, ids, false, func(chunk []backend.DownloadTask) { tasks = append(tasks, chunk...) })
	if err != nil || len(tasks) != 2 || tasks[0].TaskID == "" || tasks[1].TaskID == "" {
		t.Fatalf("queue receipts = %+v, err = %v", tasks, err)
	}
	q, err := conn.DownloadQueue(ctx)
	if err != nil || len(q.Items) != 2 || q.Items[0].TaskID != tasks[0].TaskID || q.Items[1].TaskID != tasks[1].TaskID {
		t.Fatalf("active queue = %+v, err = %v", q, err)
	}
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, tasks); err != nil {
		t.Fatal(err)
	}
	// Hold the dispatcher paused and control the commit boundary explicitly.
	archive, _ := downloadedArchive(t)
	finish := func(id int) {
		t.Helper()
		name := strconv.Itoa(id) + ".cbz"
		if err := os.WriteFile(filepath.Join(dir, "downloads", name), archive, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE download SET state='done', file=?, pages=12, size=?, completed_at=? WHERE chapter_id=?`,
			name, len(archive), time.Now().UnixMilli(), id); err != nil {
			t.Fatal(err)
		}
	}
	finish(1)
	if err := conn.DequeueDownloads(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if err := st.CancelDownloads(batch+1, ids); err != nil {
		t.Fatal(err)
	}
	// A different client replaces the cancelled job while the first one is away.
	other := sk.NewLocal(srv.Handler())
	if err := other.EnqueueDownloads(ctx, []int{2}); err != nil {
		t.Fatal(err)
	}
	finish(2)
	rows, err := conn.CompletedDownloads(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("shared inventory = %+v, err = %v", rows, err)
	}
	files := map[int]backend.CompletedDownload{}
	for _, row := range rows {
		files[row.Chapter] = row
	}
	st = reopen()
	done, err := st.SettleDownloads(batch+2, files, nil, true)
	if err != nil || len(done) != 1 || !slices.Equal(done[0].Chapters, []int{1}) || st.HasPendingDownloads() {
		t.Fatalf("personal activity = %+v, err = %v", done, err)
	}
	if _, err := conn.DeleteCompletedDownload(ctx, tasks[1]); !errors.Is(err, backend.ErrDownloadChanged) {
		t.Fatalf("confirmation from the first client should expire: %v", err)
	}
	if rows, err := conn.CompletedDownloads(ctx); err != nil || len(rows) != 2 {
		t.Fatalf("stale confirmation removed a replacement: %+v, %v", rows, err)
	}
	deleted, err := conn.DeleteCompletedDownload(ctx, backend.DownloadTask{Chapter: 2, TaskID: files[2].TaskID})
	if err != nil || deleted != (backend.Downloaded{Manga: 71, Chapter: 2, MangaDownloaded: 1}) {
		t.Fatalf("current confirmation: %+v, %v", deleted, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "downloads", "2.cbz")); !os.IsNotExist(err) {
		t.Fatalf("confirmed file was not removed: %v", err)
	}
}

func TestDownloadDeleteNeverFallsBackToChapterOnly(t *testing.T) {
	for _, level := range []int{28, 29, 30} {
		mux := completedMux(level, http.NotFound)
		mux.HandleFunc("POST /api/v1/downloads/delete", func(w http.ResponseWriter, _ *http.Request) {
			t.Error("unsafe deletion by chapter")
		})
		mux.HandleFunc("POST /api/v1/downloads/completed/delete", func(w http.ResponseWriter, _ *http.Request) {
			if level < 30 {
				t.Errorf("unsupported deletion at level %d", level)
			}
			writeAPIJSON(w, api.DownloadsDeleted{Manga: []api.MangaDownloads{{ID: 3, ChapterIDs: []int64{42}}}})
		})
		want := backend.ErrNotSupported
		if level == 30 {
			want = backend.ErrIncomplete
		}
		got, err := sk.NewLocal(mux).DeleteCompletedDownload(t.Context(), backend.DownloadTask{Chapter: 7})
		if !errors.Is(err, want) || got != (backend.Downloaded{}) {
			t.Fatalf("level %d: got %+v %v, want %v", level, got, err, want)
		}
	}
}

func TestLegacyDownloadReceiptRequiresFullAcceptance(t *testing.T) {
	for _, accepted := range []int{0, 1, 2} {
		mux := completedMux(28, http.NotFound)
		mux.HandleFunc("POST /api/v1/downloads/keep", func(w http.ResponseWriter, r *http.Request) {
			writeAPIJSON(w, api.DownloadEnqueued{Queued: accepted})
		})
		se := sk.NewLocal(mux)
		ids := []int{30, 42}
		var tasks []backend.DownloadTask
		n, err := se.QueueDownloads(t.Context(), ids, false, func(chunk []backend.DownloadTask) { tasks = append(tasks, chunk...) })
		var want []backend.DownloadTask
		if accepted == len(ids) {
			want = backend.ChapterTasks(ids)
		}
		if err != nil || n != accepted || !slices.Equal(tasks, want) {
			t.Errorf("legacy accepted %d of %d: queued %d, receipts %+v, want %+v, error %v", accepted, len(ids), n, tasks, want, err)
		}
	}
}

func TestLegacyUnreadReceiptIncludesBook(t *testing.T) {
	mux := completedMux(28, http.NotFound)
	mux.HandleFunc("POST /api/v1/chapters/of", func(w http.ResponseWriter, r *http.Request) {
		writeAPIJSON(w, []api.Chapter{{ID: 16, MangaID: 3}, {ID: 77, MangaID: 4}})
	})
	mux.HandleFunc("POST /api/v1/downloads/keep", func(w http.ResponseWriter, r *http.Request) {
		writeAPIJSON(w, api.DownloadEnqueued{Queued: 2})
	})
	var tasks []backend.DownloadTask
	n, err := sk.NewLocal(mux).EnqueueUnreadTasks(t.Context(), []int{4, 3}, nil, func(chunk []backend.DownloadTask) { tasks = append(tasks, chunk...) })
	want := []backend.DownloadTask{{Chapter: 77, Manga: 4}, {Chapter: 16, Manga: 3}}
	if err != nil || n != len(want) || !slices.Equal(tasks, want) {
		t.Errorf("got %+v (%d), %v; want %+v", tasks, n, err, want)
	}
}
