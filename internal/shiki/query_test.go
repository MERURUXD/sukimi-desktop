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

// limitedSession uses a real Shiki configured with cmd/shiki's 64 KiB MaxHeaderBytes.
// shikitest's ordinary httptest setup would not test the 431 returned when a query exceeds that limit.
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

// Full-library tracking sync can have thousands of IDs; do not put them all into one query.
func TestTrackedMangasSplitsLongQuery(t *testing.T) {
	t.Parallel()
	_, se := limitedSession(t)
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int{byTitle(t, lib, "星海").ID}
	// 4200 ten-digit IDs exceed cmd/shiki's 64 KiB MaxHeaderBytes (~71 KiB) if sent unbatched.
	for i := range 4200 {
		ids = append(ids, 1_000_000_000+i) // The server treats an unknown title as untracked.
	}
	got, err := se.TrackedMangas(ctx, ids)
	if err != nil || len(got) != 0 {
		t.Fatalf("Unexpected tracked titles result: %v, %v", got, err)
	}
}

// Batch metadata lookups too when many keys or long keys would exceed request limits.
func TestGlobalMetaKeysSplitsLongQuery(t *testing.T) {
	t.Parallel()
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
