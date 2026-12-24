package shiki_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// Treat /info 5xx and 429 as server errors instead of retrying detection as Suwayomi.
func TestProbeServerTroubleIsNotNotShiki(t *testing.T) {
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusTooManyRequests} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "<html>bad gateway</html>", code)
		}))
		_, err := sk.Probe(ctx, srv.URL)
		srv.Close()
		var se *backend.ServerError
		if errors.Is(err, sk.ErrNotShiki) || !errors.As(err, &se) {
			t.Fatalf("%d: err = %v", code, err)
		}
	}
}

// A regular request still times out if headers arrive but the body stalls.
func TestStalledResponseTimesOut(t *testing.T) {
	defer sk.SetRequestTimeout(300 * time.Millisecond)()
	s := shikitest.Start(t)
	target, _ := url.Parse(s.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	release := make(chan struct{})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/library" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("["))
			w.(http.Flusher).Flush()
			<-release
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	t.Cleanup(func() { close(release) })
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := se.Categories(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("The stalled response did not return an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("The stalled response did not time out")
	}
}

// Limit the response body before the JSON decoder can buffer an oversized document.
func TestProbeStopsAtResponseLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"Shiki","instanceId":"synthetic","apiLevel":12,"version":"`)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `"}`)
	}))
	t.Cleanup(srv.Close)
	if _, err := sk.ProbeUntimed(ctx, srv.URL); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized response should return ErrResponseTooLarge, got %v", err)
	}
}

// Keep ordinary response limits across an allowed same-origin redirect, even when the destination is a backup path.
func TestResponseLimitSurvivesRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/backup/") {
			http.Redirect(w, r, "/api/v1/backup/export", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"Shiki","instanceId":"synthetic","apiLevel":12,"version":"`)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `"}`)
	}))
	t.Cleanup(srv.Close)
	if _, err := sk.ProbeUntimed(ctx, srv.URL); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized response after a redirect should return ErrResponseTooLarge, got %v", err)
	}
}

// Backup routes skip the regular timeout, not the JSON size cap for preview, validation, or import.
func TestBackupPreviewResponseLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"manga":"`)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `"}`)
	}))
	t.Cleanup(srv.Close)
	if _, err := client.New(srv.URL, sk.HTTPClient()).PreviewBackupExport(ctx); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized backup preview response should return ErrResponseTooLarge, got %v", err)
	}
}
