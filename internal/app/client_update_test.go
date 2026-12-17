package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientUpdateUsesPublishedSemver(t *testing.T) {
	for _, tc := range []struct {
		current, tag string
		state        clientUpdateState
	}{
		{"0.2.9", "v0.2.10", clientUpdateAvailable},
		{"v1.0.0-rc.1", "v1.0.0", clientUpdateAvailable},
		{"1.0.0+local", "v1.0.0+release", clientUpdateCurrent},
		{"0.3.0", "v0.2.9", clientUpdateCurrent},
	} {
		t.Run(tc.current+"/"+tc.tag, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/releases/latest" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				fmt.Fprintf(w, `{"tag_name":%q,"draft":false,"prerelease":false,"html_url":"https://example.invalid/unsafe"}`, tc.tag)
			}))
			defer srv.Close()
			got, err := readClientUpdate(t.Context(), srv.Client(), srv.URL+"/releases/latest", tc.current)
			if err != nil || got.State != tc.state || got.Latest != tc.tag {
				t.Fatalf("Unexpected state or version: %+v, %v", got, err)
			}
			var page string
			if tc.state == clientUpdateAvailable {
				page = clientReleasePage + tc.tag
			}
			if got.Page != page {
				t.Fatalf("Release page = %q, want %q", got.Page, page)
			}
		})
	}
}

func TestClientUpdateDistinguishesUnpublishedAndFailedChecks(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"未发布", "", http.StatusNotFound},
		{"限流", "", http.StatusTooManyRequests},
		{"数据不完整", `{"tag_name":"v1.0.0"}`, http.StatusOK},
		{"非正式版", `{"tag_name":"v1.0.0-rc.1","draft":false,"prerelease":false}`, http.StatusOK},
		{"草稿", `{"tag_name":"v1.0.0","draft":true,"prerelease":false}`, http.StatusOK},
		{"超大响应", strings.Repeat(" ", maxReleaseReply+1), http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			got, err := readClientUpdate(t.Context(), srv.Client(), srv.URL, "0.1.0")
			if tc.status == http.StatusNotFound {
				if err != nil || got.State != clientUpdateUnpublished {
					t.Fatalf("Unpublished state was not recognized: %+v, %v", got, err)
				}
			} else if err == nil || got.State != 0 {
				t.Fatal("Failed check was treated as a valid release result")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readClientUpdate(ctx, http.DefaultClient, "http://127.0.0.1:1", "0.1.0"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancellation was not preserved: %v", err)
	}
}
