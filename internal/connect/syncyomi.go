package connect

import (
	"bytes"
	"context"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/MERURUXD/shiki"
)

type SyncYomiConfig = shiki.SyncYomiConfig
type SyncYomiCoverage = shiki.SyncYomiCoverage

var ErrSyncYomiConsent = shiki.ErrSyncYomiConsent

// LocalSync exposes only the host operations, never a network endpoint.
type LocalSync interface {
	PreviewSyncYomi(context.Context) (SyncYomiCoverage, error)
	SyncYomi(context.Context, SyncYomiConfig, func(string)) error
}

func (d *Dialer) LocalSync() LocalSync {
	if d != nil {
		if srv := d.srv.Load(); srv != nil {
			return srv
		}
	}
	return nil
}

// OnLocalWrite replaces the callback that runs, on the request goroutine,
// after the embedded library commits a write that SyncYomi would exchange and
// before the caller receives the response.
// SyncYomi applies remote changes in the host, outside the HTTP handler, so
// a merge never reports itself. Pass nil to stop notifications.
func (d *Dialer) OnLocalWrite(fn func()) {
	if d == nil {
		return
	}
	if fn == nil {
		d.wrote.Store(nil)
		return
	}
	d.wrote.Store(&fn)
}

// syncedWrite reports whether r changes the library, categories, reading
// progress, bookmarks or history. Reads sent as POST and catalog refreshes
// are excluded, so they do not schedule a sync.
func syncedWrite(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return false
	}
	p, ok := strings.CutPrefix(r.URL.Path, "/api/v1/")
	if !ok {
		return false
	}
	switch {
	case p == "library/update":
		return false
	case p == "chapters/state", p == "history/delete", p == "backup/import", p == "categories":
		return true
	case strings.HasPrefix(p, "library/"), strings.HasPrefix(p, "categories/"):
		return true
	case strings.HasPrefix(p, "manga/") && strings.HasSuffix(p, "/migrate"):
		return true
	}
	return false
}

// heldResponse keeps a synced write's response until the handler returns, so
// the host hears of the commit before the caller sees the result. Without it
// the in-process transport hands the body to the caller first, and a follow-up
// step could run before the notification. These routes answer with small JSON
// bodies and never flush.
type heldResponse struct {
	w      http.ResponseWriter
	header http.Header
	code   int
	body   bytes.Buffer
	wrote  bool
}

func holdResponse(w http.ResponseWriter) *heldResponse {
	return &heldResponse{w: w, header: http.Header{}, code: http.StatusOK}
}

func (h *heldResponse) Header() http.Header { return h.header }

func (h *heldResponse) WriteHeader(code int) {
	if !h.wrote {
		h.code, h.wrote = code, true
	}
}

func (h *heldResponse) Write(b []byte) (int, error) {
	h.wrote = true
	return h.body.Write(b)
}

// SetReadDeadline keeps the request body's deadline reachable through
// http.ResponseController, as it was without the hold.
func (h *heldResponse) SetReadDeadline(t time.Time) error {
	return http.NewResponseController(h.w).SetReadDeadline(t)
}

// send passes the held response on.
func (h *heldResponse) send() {
	maps.Copy(h.w.Header(), h.header)
	h.w.WriteHeader(h.code)
	_, _ = h.w.Write(h.body.Bytes())
}
