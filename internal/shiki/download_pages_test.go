package shiki_test

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestCompletedDownloadPagesRequireOriginalTask(t *testing.T) {
	for _, ticket := range []string{"a/b+1", ""} {
		t.Run("receipt="+ticket, func(t *testing.T) {
			mux := completedMux(31, func(w http.ResponseWriter, r *http.Request) { t.Error("scanned the whole library") })
			var changed atomic.Bool
			mux.HandleFunc("GET /api/v1/chapters/{id}/pages", func(w http.ResponseWriter, r *http.Request) { t.Error("used unrestricted chapter pages") })
			const base = "/api/v1/downloads/completed/11/pages"
			const path = base + "/0?taskId=opaque&snapshot=file"
			mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
				if q := r.URL.Query(); !q.Has("taskId") || q.Get("taskId") != ticket {
					t.Errorf("wrong task query %q", r.URL.RawQuery)
				}
				if changed.Load() {
					writeAPIError(w, http.StatusConflict, api.CodeDownloadChanged, "changed")
					return
				}
				writeAPIJSON(w, []api.Page{{Index: 0, URL: path}})
			})
			mux.HandleFunc("GET "+base+"/0", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != path {
					t.Errorf("lost task path: %v", r.URL)
				}
				if changed.Load() {
					writeAPIError(w, http.StatusConflict, api.CodeDownloadChanged, "changed")
					return
				}
				w.Write([]byte("one"))
			})
			s := sk.NewLocal(mux)
			task := backend.DownloadTask{Chapter: 11, TaskID: ticket}
			plan, err := s.CompletedDownloadPages(t.Context(), task)
			if err != nil || len(plan.Paths) != 1 || plan.Paths[0] != path || plan.Confirm != nil {
				t.Fatalf("plan = %+v, %v", plan, err)
			}
			if b, err := s.Fetch(t.Context(), plan.Paths[0]); err != nil || string(b) != "one" {
				t.Fatalf("original = %q, %v", b, err)
			}
			changed.Store(true)
			if b, err := s.Fetch(t.Context(), plan.Paths[0]); len(b) != 0 || !errors.Is(err, backend.ErrDownloadChanged) {
				t.Fatalf("changed image = %q, %v", b, err)
			}
			if p, err := s.CompletedDownloadPages(t.Context(), task); len(p.Paths) != 0 || !errors.Is(err, backend.ErrDownloadChanged) {
				t.Fatalf("changed task = %+v, %v", p, err)
			}
		})
	}
}

// Levels 29 and 30 lack conditional page URLs. Check the same receipt
// before fetching, and again before publishing the device file.
func TestTransferAroundLegacyInventory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		level int
		id    string
		ok    bool
	}{
		{"no inventory", 28, "", true}, {"lost capability", 28, "orig", false},
		{"first receipts", 29, "orig", true}, {"legacy row", 30, "", true}, {"stale", 30, "stale", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var changed atomic.Bool
			var scans, calls atomic.Int32
			mux := completedMux(tc.level, func(w http.ResponseWriter, r *http.Request) {
				scans.Add(1)
				if tc.level < 29 {
					t.Error("queried a legacy service without an inventory")
				}
				if r.URL.Query().Get("cursor") == "" {
					writeAPIJSON(w, completedPage(1, "next"))
					return
				}
				page := completedPage(11, "more")
				if tc.id != "" {
					page.Items[0].TaskID = "orig"
				}
				if changed.Load() {
					page.Items[0].TaskID = "new"
				}
				writeAPIJSON(w, page)
			})
			mux.HandleFunc("GET /api/v1/chapters/11/pages", func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				writeAPIJSON(w, []api.Page{{Index: 0, URL: "/page"}})
			})
			s := sk.NewLocal(mux)
			p, err := s.CompletedDownloadPages(t.Context(), backend.DownloadTask{Chapter: 11, TaskID: tc.id})
			if !tc.ok {
				if calls.Load() != 0 || !errors.Is(err, backend.ErrDownloadChanged) {
					t.Fatalf("wrong task: calls=%d, %v", calls.Load(), err)
				}
				return
			}
			if err != nil || len(p.Paths) != 1 || calls.Load() != 1 {
				t.Fatalf("plan: %+v %v", p, err)
			}
			if tc.level < 29 {
				if p.Confirm != nil || scans.Load() != 0 {
					t.Fatal("legacy server acquired a new dependency")
				}
				return
			}
			if p.Confirm == nil || scans.Load() != 2 {
				t.Fatalf("receipt check or early exit missing, requests=%d", scans.Load())
			}
			if err := p.Confirm(t.Context()); err != nil {
				t.Fatal(err)
			}
			changed.Store(true)
			if err := p.Confirm(t.Context()); !errors.Is(err, backend.ErrDownloadChanged) {
				t.Fatalf("confirmed replacement: %v", err)
			}
		})
	}
}

func TestCompletedDownloadStorageFailure(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		status     int
		want       error
	}{
		{"volume", api.CodeConflict, http.StatusConflict, backend.ErrDownloadsMissing},
		{"file", api.CodeDownloadUnreadable, http.StatusServiceUnavailable, backend.ErrDownloadUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := completedMux(31, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected rescan") })
			const path = "/api/v1/downloads/completed/11/pages"
			mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
				writeAPIError(w, tc.status, tc.code, "transfer unavailable")
			})
			mux.HandleFunc("GET "+path+"/0", func(w http.ResponseWriter, r *http.Request) {
				writeAPIError(w, tc.status, tc.code, "transfer unavailable")
			})
			s := sk.NewLocal(mux)
			task := backend.DownloadTask{Chapter: 11, TaskID: "original"}
			if p, err := s.CompletedDownloadPages(t.Context(), task); len(p.Paths) != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("pages: %+v, %v", p, err)
			}
			if b, err := s.Fetch(t.Context(), path+"/0?taskId=original&snapshot=old"); len(b) != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("page: %q, %v", b, err)
			}
		})
	}
}
