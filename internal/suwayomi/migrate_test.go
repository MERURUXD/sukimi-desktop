package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// migrateFake forwards requests to the fake server. drop errors before forwarding; lose forwards the write but replaces the response with an error.
type migrateFake struct {
	f          *apitest.Server
	mu         sync.Mutex
	drop, lose map[string]bool
	sent       []string
}

func (m *migrateFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct{ OperationName string }
	_ = json.Unmarshal(body, &req)
	m.mu.Lock()
	m.sent = append(m.sent, req.OperationName)
	drop, lose := m.drop[req.OperationName], m.lose[req.OperationName]
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if drop {
		io.WriteString(w, `{"errors":[{"message":"虚构断线"}]}`)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	rec := httptest.NewRecorder()
	m.f.ServeHTTP(rec, r)
	if lose {
		io.WriteString(w, `{"errors":[{"message":"回包丢失"}]}`)
		return
	}
	w.Write(rec.Body.Bytes())
}

func (m *migrateFake) count(op string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, o := range m.sent {
		if o == op {
			n++
		}
	}
	return n
}

// Entry 1 is in the library on source 1; entry 4 on source 3 is not. Their first chapters match, and the original is read, bookmarked, and downloaded.
func migrateFixture(t *testing.T) (*migrateFake, *Session) {
	t.Helper()
	f := apitest.New("NONE")
	f.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 2, Name: "虚构分类"}})
	target := apitest.FakeManga(4)
	target.Source = 3
	f.SetManga(4, target)
	old, next := apitest.ChapterID(1, 1), apitest.ChapterID(4, 1)
	c := f.ChapterState(old)
	c.Read, c.Bookmarked = true, true
	f.SetChapter(old, c)
	c = f.ChapterState(next)
	c.Read, c.Bookmarked = false, false
	f.SetChapter(next, c)
	f.SetTrackChapterNumber(old, 1)
	f.SetTrackChapterNumber(next, 1)
	f.SetDownloaded(old, true)
	f.Queue = []apitest.Download{}
	m := &migrateFake{f: f, drop: map[string]bool{}, lose: map[string]bool{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return m, NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

var migrateAll = backend.MigrateOptions{Read: true, Bookmarks: true, Categories: []int{2}, DeleteDownloads: true}

func inLibrary(t *testing.T, s *Session, id int) bool {
	t.Helper()
	b, err := s.MigrationBook(context.Background(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	return b.InLibrary
}

func TestMigrateCarriesEverythingThenRemovesOld(t *testing.T) {
	m, s := migrateFixture(t)
	var steps []backend.MigrateStep
	r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(st backend.MigrateStep) { steps = append(steps, st) })
	if err != nil {
		t.Fatal(err)
	}
	want := []backend.MigrateStep{backend.MigrateAddTarget, backend.MigrateCategories, backend.MigrateRead, backend.MigrateBookmarks, backend.MigrateDeleteDownloads, backend.MigrateRemoveOld}
	if !slices.Equal(steps, want) {
		t.Fatalf("Steps = %v, want %v", steps, want)
	}
	next := apitest.ChapterID(4, 1)
	if !r.Attempted || r.Added == nil || r.Added.ID != 4 || !r.Removed || !slices.Equal(r.Read, []int{next}) || !slices.Equal(r.Bookmarked, []int{next}) || len(r.Deleted) != 1 {
		t.Fatalf("Unexpected migration result: %+v", r)
	}
	if inLibrary(t, s, 1) || !inLibrary(t, s, 4) || m.count("RemoveLibraryMangas") != 1 {
		t.Fatal("Old work was not removed or target was not added to the library")
	}
}

func TestMigrateKeepOldNeverDeletes(t *testing.T) {
	m, s := migrateFixture(t)
	opts := migrateAll
	opts.KeepOld = true
	r, err := s.Migrate(context.Background(), 1, 4, opts, func(backend.MigrateStep) {})
	if err != nil {
		t.Fatal(err)
	}
	if r.RemoveAttempted || len(r.Deleted) != 0 || m.count("DeleteDownloads") != 0 || m.count("RemoveLibraryMangas") != 0 || !inLibrary(t, s, 1) {
		t.Fatalf("Migration deleted data while keeping the old work: %+v", r)
	}
}

// A required step failure stops the move and identifies the step. Keep the original in the library and skip subsequent writes.
func TestMigrateStopsAtTheFailedStep(t *testing.T) {
	for _, tc := range []struct {
		op    string
		step  backend.MigrateStep
		lose  bool
		after []string
	}{
		{"AddLibraryManga", backend.MigrateAddTarget, false, []string{"SetLibraryCategories", "MarkChapters"}},
		{"SetLibraryCategories", backend.MigrateCategories, true, []string{"MarkChapters", "SetBookmarks"}},
		{"MarkChapters", backend.MigrateRead, false, []string{"SetBookmarks", "DeleteDownloads"}},
		{"SetBookmarks", backend.MigrateBookmarks, true, []string{"DeleteDownloads"}},
		{"Downloads", backend.MigrateDeleteDownloads, false, []string{"DeleteDownloads"}},
		{"DeleteDownloads", backend.MigrateDeleteDownloads, true, nil},
	} {
		t.Run(tc.op, func(t *testing.T) {
			m, s := migrateFixture(t)
			if tc.lose {
				m.lose[tc.op] = true
			} else {
				m.drop[tc.op] = true
			}
			r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
			var failed *backend.MigrateStepError
			if !errors.As(err, &failed) || failed.Step != tc.step {
				t.Fatalf("Error = %v, want migration to stop at step %d", err, tc.step)
			}
			if !r.Attempted || r.RemoveAttempted || m.count("RemoveLibraryMangas") != 0 || !inLibrary(t, s, 1) {
				t.Fatalf("Migration removed the old work despite failing: %+v", r)
			}
			for _, op := range tc.after {
				if m.count(op) != 0 {
					t.Fatalf("Still sent %s after failure", op)
				}
			}
		})
	}
}

func TestMigrateKeepsOldWhileItDownloads(t *testing.T) {
	m, s := migrateFixture(t)
	m.f.Queue = []apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 2), State: "DOWNLOADING"}}
	_, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
	if !errors.Is(err, backend.ErrStillDownloading) || m.count("DeleteDownloads") != 0 || !inLibrary(t, s, 1) {
		t.Fatalf("Migration should stop while the old work is downloading: %v", err)
	}
}

func TestMigrateUnconfirmedRemovalIsReported(t *testing.T) {
	m, s := migrateFixture(t)
	m.lose["RemoveLibraryMangas"] = true
	r, err := s.Migrate(context.Background(), 1, 4, migrateAll, func(backend.MigrateStep) {})
	var failed *backend.MigrateStepError
	if !errors.As(err, &failed) || failed.Step != backend.MigrateRemoveOld || !r.RemoveAttempted || r.Removed {
		t.Fatalf("Unconfirmed removal should be reported: result=%+v, err=%v", r, err)
	}
}
