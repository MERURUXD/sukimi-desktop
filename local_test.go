package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
)

// 在连接页选在本机运行：起内置 Shiki，不用登录直接进主界面，地址记成本机；换去别的服务端时关掉它。
func TestRunsBuiltInShiki(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("进主界面", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if h.a.conn.Kind() != backend.Shiki || h.a.info.Auth != backend.AuthNone || !h.a.account.Resolved() {
		t.Fatalf("会话 %s，登录方式 %v，账号 %+v", h.a.conn.Kind(), h.a.info.Auth, h.a.account)
	}
	if h.a.cfg.Server != connect.LocalAddr {
		t.Fatalf("记下的地址 %q", h.a.cfg.Server)
	}
	h.a.settingsTab = tabServer
	h.click(zh.NavSettings())
	h.until("服务端分栏", func() bool { return h.tt.HasText(zh.SettingsServerCurrent()) })
	if !h.tt.HasText(zh.ServerLocal()) || h.tt.HasText(zh.SettingsServerSignOut()) {
		t.Fatalf("服务端分栏：%q", h.tt.Texts())
	}
	// 内置的书库不在数据目录里：关于里单独给出它的位置
	h.click(zh.SettingsTabAbout())
	h.until("关于分栏", func() bool { return h.tt.HasText(zh.SettingsLocalShikiData()) })

	// 换去 Suwayomi：内置的关了，留下的会话不再通
	local := h.a.conn
	h.a.changeServer()
	h.tt.Frame()
	h.connect()
	h.until("连上 Suwayomi", func() bool { return h.a.conn != nil && h.a.conn.Kind() == backend.Suwayomi })
	if _, err := local.Categories(t.Context()); err == nil {
		t.Fatal("换了服务端，内置 Shiki 还在跑")
	}
}

// 没有数据目录（演示模式等）时内置 Shiki 起不来，连接页不列这一项。
func TestBuiltInShikiWithoutDataDirectory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	if h.tt.HasText(zh.AuthRunLocal()) {
		t.Fatal("没有数据目录还列着「在本机运行」")
	}
}
