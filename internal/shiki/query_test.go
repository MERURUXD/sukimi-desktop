package shiki_test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// limitedSession 连一个照 cmd/shiki 设了请求头上限（MaxHeaderBytes 64 KiB）的真 Shiki：
// shikitest 用的 httptest 不设，测不到放进查询串的参数太多时的 431。
func limitedSession(t *testing.T) (*shikitest.Server, *sk.Session) {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	ts := httptest.NewUnstartedServer(s.Shiki.Handler())
	ts.Config.MaxHeaderBytes = 64 << 10
	ts.Start()
	t.Cleanup(ts.Close)
	se := sk.NewSession(ts.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	return s, se
}

// 整库同步追踪进度时把所有作品号放进查询串一次问，几千部就超过服务端收的请求头。
func TestTrackedMangasSplitsLongQuery(t *testing.T) {
	_, se := limitedSession(t)
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int{byTitle(t, lib, "星海").ID}
	for i := range 6000 {
		ids = append(ids, 1_000_000+i) // 不存在的作品，服务端当没绑定
	}
	got, err := se.TrackedMangas(ctx, ids)
	if err != nil || len(got) != 0 {
		t.Fatalf("Unexpected tracked titles result: %v, %v", got, err)
	}
}

// 按键读元数据：键长、键多时也要分批，不能撞上请求头上限。
func TestGlobalMetaKeysSplitsLongQuery(t *testing.T) {
	_, se := limitedSession(t)
	var entries []backend.MetaEntry
	var keys []string
	for i := range 500 {
		k := fmt.Sprintf("sukimi.test.query.%03d.%s", i, strings.Repeat("k", 300))
		keys = append(keys, k)
		entries = append(entries, backend.MetaEntry{Key: k, Value: fmt.Sprint(i)})
	}
	if err := se.SetGlobalMeta(ctx, entries); err != nil {
		t.Fatal(err)
	}
	got, err := se.GlobalMetaKeys(ctx, keys)
	if err != nil || len(got) != len(keys) || got[keys[499]] != "499" {
		t.Fatalf("Unexpected readback result: %d entries, %v", len(got), err)
	}
}
