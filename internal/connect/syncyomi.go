package connect

import (
	"context"
	"net/http"
	"strings"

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
// after the embedded library commits a write that SyncYomi would exchange.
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

type statusWriter struct {
	http.ResponseWriter
	code    int
	written bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.written {
		w.code, w.written = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.written = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
