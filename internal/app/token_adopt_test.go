package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Move a legacy single-slot token into the last server's slot. If config cannot identify that server, keep the token for a later attempt.
func TestAdoptLegacyToken(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "refresh-token")
	ring := backend.FileKeyring{Dir: filepath.Join(dir, "tokens")}
	if err := (backend.FileTokens{Path: legacy}).Save("虚构令牌"); err != nil {
		t.Skipf("Cannot store tokens on this machine: %v", err)
	}
	cfg := &config{Server: "http://a.example"}
	adoptLegacyToken(legacy, ring, cfg)
	if got, err := ring.For(cfg.Server, cfg.lastAccount().Instance).Load(); err != nil || got != "虚构令牌" {
		t.Fatalf("Migrated token = %q, err=%v", got, err)
	}
	if _, err := os.Stat(legacy); err == nil {
		t.Fatal("Old file still exists")
	}

	// If signing in after a downgrade left a newer legacy token, use that token.
	slot := ring.Path(cfg.Server, cfg.lastAccount().Instance)
	os.Chtimes(slot, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	(backend.FileTokens{Path: legacy}).Save("旧版新登录的")
	adoptLegacyToken(legacy, ring, cfg)
	if got, _ := ring.For(cfg.Server, cfg.lastAccount().Instance).Load(); got != "旧版新登录的" {
		t.Fatalf("Retained token = %q", got)
	}
	// If the slot is newer, remove the legacy file.
	(backend.FileTokens{Path: legacy}).Save("过期的")
	os.Chtimes(legacy, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour))
	adoptLegacyToken(legacy, ring, cfg)
	if got, _ := ring.For(cfg.Server, cfg.lastAccount().Instance).Load(); got != "旧版新登录的" {
		t.Fatalf("Retained token = %q", got)
	}

	// An unreadable legacy file must not replace a usable slotted token.
	os.WriteFile(legacy, []byte("坏的"), 0o600)
	adoptLegacyToken(legacy, ring, cfg)
	if got, _ := ring.For(cfg.Server, cfg.lastAccount().Instance).Load(); got != "旧版新登录的" {
		t.Fatalf("Retained token = %q", got)
	}

	(backend.FileTokens{Path: legacy}).Save("等配置恢复")
	adoptLegacyToken(legacy, ring, &config{})
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("Old token was deleted when the server could not be identified")
	}
}
