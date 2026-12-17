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

// 先按 Shiki 认、不是再按 Suwayomi 认；开会话按认出的后端开。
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

// 连版本都要鉴权的 Suwayomi（BASIC_AUTH）：Shiki 那一问被拒后照样按 Suwayomi 认，报不支持的登录方式。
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
