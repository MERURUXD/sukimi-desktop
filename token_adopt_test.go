package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 旧版只有一槽的令牌搬进上次那台服务端的槽；没有上次的服务端就删掉。
func TestAdoptLegacyToken(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "refresh-token")
	ring := backend.FileKeyring{Dir: filepath.Join(dir, "tokens")}
	if err := (backend.FileTokens{Path: legacy}).Save("虚构令牌"); err != nil {
		t.Skipf("本机存不了令牌：%v", err)
	}
	cfg := &config{Server: "http://a.example"}
	adoptLegacyToken(legacy, ring, cfg)
	if got, err := ring.For(cfg.Server, cfg.lastAccount().Instance).Load(); err != nil || got != "虚构令牌" {
		t.Fatalf("搬过去的令牌 %q，%v", got, err)
	}
	if _, err := os.Stat(legacy); err == nil {
		t.Fatal("旧文件还在")
	}

	(backend.FileTokens{Path: legacy}).Save("没人认")
	adoptLegacyToken(legacy, ring, &config{})
	if _, err := os.Stat(legacy); err == nil {
		t.Fatal("没有上次的服务端时旧文件还在")
	}
}
