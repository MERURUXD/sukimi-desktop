package connect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Detect Shiki first and Suwayomi second, then open the adapter for the detected backend.
func TestProbeTellsBackendsApart(t *testing.T) {
	sh := shikitest.Start(t)
	suwa := httptest.NewServer(apitest.New("NONE"))
	t.Cleanup(suwa.Close)
	for _, c := range []struct {
		url  string
		want backend.Instance
	}{
		{sh.URL, backend.Instance{Kind: backend.Shiki, ID: sh.InstanceID}},
		{suwa.URL, backend.SuwayomiAt(suwa.URL)},
	} {
		info, err := probe(context.Background(), c.url)
		if err != nil || info.Instance != c.want {
			t.Fatalf("%s: %+v, %v", c.url, info, err)
		}
		if got := open(c.url, info, &backend.MemoryTokens{}, nil).Kind(); got != c.want.Kind {
			t.Fatalf("%s opened an unexpected session: %s", c.url, got)
		}
	}
}

// A BASIC_AUTH Suwayomi server authenticates version requests too. A rejected Shiki probe must still identify Suwayomi and report unsupported authentication.
func TestBasicAuthServerIsStillUnsupportedSuwayomi(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="suwayomi"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	if _, err := probe(context.Background(), srv.URL); !errors.Is(err, backend.ErrUnsupportedAuth) {
		t.Fatalf("err = %v", err)
	}
}
