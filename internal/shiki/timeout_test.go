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

// /info 回 5xx、429 时说服务端出错，不当成「不是 Shiki」再按 Suwayomi 试一遍。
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

// 响应头到了、响应体卡住（半开连接）时，普通请求到上限就报错，不一直挂着。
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

// 异常或恶意的服务端回一个超大的 JSON：client 包会把它整个解码进内存，响应体得在上限处截住。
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
	if _, err := sk.Probe(ctx, srv.URL); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized response should return ErrResponseTooLarge, got %v", err)
	}
}

// 普通请求同源跳到导出备份的路径（那里本身不限大小）：上限按最初的请求定，跳过去的回复照样截住。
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
	if _, err := sk.Probe(ctx, srv.URL); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized response after a redirect should return ErrResponseTooLarge, got %v", err)
	}
}

// 备份路径只是不套超时：预览、校验、导入回的是 JSON，照样限大小。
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
