package shiki_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// brokenTokens fails both persistence and deletion.
type brokenTokens struct{ backend.MemoryTokens }

var errDisk = errors.New("凭据管理器不可用")

func (*brokenTokens) Save(string) error { return errDisk }
func (*brokenTokens) Clear() error      { return errDisk }

// A failed token save after setup returns TokenSaveError but leaves the current session signed in.
func TestSetupTokenNotSavedStillSignedIn(t *testing.T) {
	dir := t.TempDir()
	srv, err := shiki.New(context.Background(), shiki.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.CloseStreams()
		ts.Close()
		srv.Close()
	})
	tok, err := os.ReadFile(filepath.Join(dir, shiki.SetupTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	se := sk.NewSession(ts.URL, backend.AuthLogin, &brokenTokens{}, nil)
	err = se.Setup(ctx, strings.TrimSpace(string(tok)), "管理员", "admin-pass-1")
	var save *backend.TokenSaveError
	if !errors.As(err, &save) {
		t.Fatalf("Should report that the token was not saved: %v", err)
	}
	if _, err := se.Me(ctx); err != nil {
		t.Fatalf("Current session should still be signed in: %v", err)
	}
}

// Local token deletion failure does not turn a successful password change into an error; the server already revoked it.
func TestChangePasswordIgnoresTokenClearFailure(t *testing.T) {
	s := shikitest.Start(t)
	se := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	broken := sk.NewSession(s.URL, backend.AuthLogin, &brokenTokens{}, nil)
	if err := broken.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err == nil {
		t.Fatal("An unsaved token should report an error")
	}
	if err := broken.ChangePassword(ctx, shikitest.AdminPassword, "new-pass-123"); err != nil {
		t.Fatalf("Failure to clear the local token after a successful password change should not count as a password change failure: %v", err)
	}
}
