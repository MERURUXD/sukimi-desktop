package app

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
	act(func() {})() // 换了拨号器，让连接页重读
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("main window", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if h.a.conn.Kind() != backend.Shiki || h.a.info.Auth != backend.AuthNone || !h.a.account.Resolved() {
		t.Fatalf("unexpected session %s, authentication method %v, account %+v", h.a.conn.Kind(), h.a.info.Auth, h.a.account)
	}
	if h.a.cfg.Server != connect.LocalAddr {
		t.Fatalf("unexpected stored address: %q", h.a.cfg.Server)
	}
	act(func() { h.a.settingsTab = tabServer })()
	h.click(zh.NavSettings())
	h.until("Server tab", func() bool { return h.tt.HasText(zh.SettingsServerCurrent()) })
	if !h.tt.HasText(zh.ServerLocal()) || h.tt.HasText(zh.SettingsServerSignOut()) {
		t.Fatalf("unexpected server settings tab: %q", h.tt.Texts())
	}
	// 内置的书库不在数据目录里：关于里单独给出它的位置
	h.click(zh.SettingsTabAbout())
	h.until("About tab", func() bool { return h.tt.HasText(zh.SettingsLocalShikiData()) })

	// 换去 Suwayomi：内置的关了，留下的会话不再通
	local := h.a.conn
	act(func() { h.a.changeServer() })()
	h.tt.Frame()
	h.connect()
	h.until("connection to Suwayomi established", func() bool { return h.a.conn != nil && h.a.conn.Kind() == backend.Suwayomi })
	if _, err := local.Categories(t.Context()); err == nil {
		t.Fatal("Built-in Shiki kept running after switching servers")
	}
}

// 没有数据目录（演示模式等）时内置 Shiki 起不来，连接页不列这一项。
func TestBuiltInShikiWithoutDataDirectory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	if h.tt.HasText(zh.AuthRunLocal()) {
		t.Fatal("Run locally was still listed without a data directory")
	}
}

// 内置起不来时地址框填回刚才连着的那台，不是更早换去内置前的那台。
func TestFailedLocalSwitchRefillsCurrentRemote(t *testing.T) {
	a := &app{cfg: &config{Server: "http://a.example", LastRemote: "http://b.example"}, server: connect.LocalAddr}
	a.dropLocalAddr()
	if a.server != "http://a.example" {
		t.Fatalf("unexpected address field: %q", a.server)
	}
}

// 从 Suwayomi 换去内置 Shiki 再「切换服务端」：地址框填回原来那台，不用重打。
func TestChangeServerFromBuiltInRefillsLastRemote(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	h.connect()
	h.until("connection to Suwayomi established", func() bool { return h.a.screen == screenMain && !h.a.busy })
	act(func() { h.a.changeServer() })()
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("open the embedded server", func() bool { return h.a.screen == screenMain && !h.a.busy && h.a.cfg.Server == connect.LocalAddr })
	act(func() { h.a.changeServer() })()
	if h.a.server != h.url {
		t.Fatalf("address field: got %q, want %q", h.a.server, h.url)
	}
}

// 内置 Shiki 的数据目录被别的 Shiki 占着：连接页说清是哪种情况、怎么办，不说「连不上」。
func TestBuiltInShikiInUseSaysSo(t *testing.T) {
	dir := t.TempDir()
	other := connect.NewDialer(dir)
	t.Cleanup(func() { stopLocal(other) })
	if _, err := other.Probe(t.Context(), connect.LocalAddr); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(dir)
	t.Cleanup(func() { stopLocal(h.a.dial) })
	act(func() {})() // 换了拨号器，让连接页重读
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("in-use notice", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthLocalInUse()) })
	if h.a.screen == screenMain {
		t.Fatal("The main screen opened even though built-in Shiki could not start")
	}
}
