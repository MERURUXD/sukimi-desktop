package shiki_test

import (
	"errors"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Administrators see settings defaults and can patch individual fields. Invalid values leave existing ones unchanged; ordinary users cannot read or write settings.
func TestServerSettings(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	got, err := se.ServerSettings(ctx)
	if err != nil || got.DownloadsAtOnce != 3 || got.UpdateSourcesAtOnce != 3 || got.ImageCacheMiB != 1024 || got.BackupKeep != 7 {
		t.Fatalf("Unexpected default settings: %+v, %v", got, err)
	}
	n, proxy := 5, "socks5://127.0.0.1:1080"
	want := got
	want.DownloadsAtOnce, want.Proxy = n, proxy
	if got, err = se.SetServerSettings(ctx, backend.ServerSettingsPatch{DownloadsAtOnce: &n, Proxy: &proxy}); err != nil || got != want {
		t.Fatalf("After update: %+v, %v; want %+v", got, err, want)
	}
	bad := 2
	if _, err := se.SetServerSettings(ctx, backend.ServerSettingsPatch{LibraryUpdateHours: &bad}); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Unexpected result for an update interval below 6 hours: %v", err)
	}
	if got, err = se.ServerSettings(ctx); err != nil || got != want {
		t.Fatalf("Unexpected settings after rejection: %+v, %v", got, err)
	}

	s.AddUser("reader", "reader-pass-1")
	user := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := user.Login(ctx, "reader", "reader-pass-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := user.ServerSettings(ctx); !errors.Is(err, backend.ErrForbidden) {
		t.Fatalf("Read as a non-admin user: %v", err)
	}
	if _, err := user.SetServerSettings(ctx, backend.ServerSettingsPatch{DownloadsAtOnce: &n}); !errors.Is(err, backend.ErrForbidden) {
		t.Fatalf("Write as a non-admin user: %v", err)
	}
}
