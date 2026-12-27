package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/ui"
)

// Selecting local mode on Connect starts embedded Shiki and opens the main UI without sign-in, saving a local address. Switching servers stops it.
func TestRunsBuiltInShiki(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	act(func() {})() // Reload the connection page after swapping its dialer.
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
	// The embedded library is outside the app data directory; About lists its location separately.
	h.click(zh.SettingsTabAbout())
	h.until("About tab", func() bool { return h.tt.HasText(zh.SettingsLocalShikiData()) })

	// Switching to Suwayomi stops the embedded server and its old session no longer works.
	local := h.a.conn
	act(func() { h.a.changeServer() })()
	h.tt.Frame()
	h.connect()
	h.until("connection to Suwayomi established", func() bool { return h.a.conn != nil && h.a.conn.Kind() == backend.Suwayomi })
	if _, err := local.Categories(t.Context()); err == nil {
		t.Fatal("Built-in Shiki kept running after switching servers")
	}
}

// Without a data directory (for example, demo mode), embedded Shiki cannot start and Connect omits the option.
func TestBuiltInShikiWithoutDataDirectory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	if h.tt.HasText(zh.AuthRunLocal()) {
		t.Fatal("Run locally was still listed without a data directory")
	}
}

// If embedded Shiki fails to start, restore the address of the server that was just connected, not the earlier address from before a previous switch to embedded.
func TestFailedLocalSwitchRefillsCurrentRemote(t *testing.T) {
	a := &app{cfg: &config{Server: "http://a.example", LastRemote: "http://b.example"}, server: connect.LocalAddr}
	a.dropLocalAddr()
	if a.server != "http://a.example" {
		t.Fatalf("unexpected address field: %q", a.server)
	}
}

// Switch from Suwayomi to embedded Shiki and choose Switch Server. Prefill the original server address.
func TestChangeServerFromBuiltInRefillsLastRemote(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	act(func() {})() // Reload the connection page after swapping its dialer.
	h.tt.Frame()
	h.click(zh.AuthUseServer())
	h.connect()
	h.until("connection to Suwayomi established", func() bool { return h.a.screen == screenMain && !h.a.busy })
	act(func() { h.a.changeServer() })()
	h.tt.Frame()
	if !h.tt.HasText(zh.AuthServerAddress()) {
		t.Fatal("changing servers did not open the address form")
	}
	h.click(zh.SettingsActionBack())
	h.click(zh.AuthRunLocal())
	h.until("open the embedded server", func() bool { return h.a.screen == screenMain && !h.a.busy && h.a.cfg.Server == connect.LocalAddr })
	act(func() { h.a.changeServer() })()
	if h.a.server != h.url {
		t.Fatalf("address field: got %q, want %q", h.a.server, h.url)
	}
}

// If the embedded Shiki data directory is occupied by another Shiki instance, Connect explains the conflict and what to do, not just that connection failed.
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
	act(func() {})() // Reload the connection page after swapping its dialer.
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("in-use notice", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthLocalInUse()) })
	if h.a.screen == screenMain {
		t.Fatal("The main screen opened even though built-in Shiki could not start")
	}
}

// A first launch offers this computer and hides the address form behind a second step. Switching steps moves focus with it.
func TestFirstLaunchOffersThisComputer(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	act(func() {})() // Reload the connection page after swapping its dialer.
	h.tt.Frame()
	if !h.tt.HasText(zh.AuthWelcomeTitle()) || h.tt.HasText(zh.AuthServerAddress()) {
		t.Fatalf("first launch shows %q, want only the welcome step", h.tt.Texts())
	}
	if h.a.authBook.pose != bookIdle {
		t.Fatal("the opening screen took focus")
	}
	book := h.a.authBook

	h.click(zh.AuthUseServer())
	h.until("address step", func() bool { return h.tt.HasText(zh.AuthServerAddress()) })
	typeKeys(h.tt, "abc")
	if h.a.server != "abc" {
		t.Fatalf("typing after opening the address step went to %q", h.a.server)
	}
	h.a.server = ""
	h.click(zh.AuthConnect())
	h.until("empty address prompt", h.a.authFailing)

	h.click(zh.SettingsActionBack())
	h.until("welcome step", func() bool { return h.tt.HasText(zh.AuthWelcomeTitle()) })
	if h.a.authProblem != nil {
		t.Fatal("the address error followed the user back to the welcome step")
	}
	if n, ok := h.tt.AccessByRole(ui.RoleButton, zh.AuthUseServer()); !ok || !n.Focused {
		t.Fatal("going back did not return focus to the button that opened the address step")
	}
	if h.a.authBook != book {
		t.Fatal("switching steps rebuilt the book")
	}
}

// A failed attempt stays on the step it started from: embedded Shiki on the welcome step for a retry, a remote server on its address.
func TestFailedConnectKeepsItsStep(t *testing.T) {
	dir := t.TempDir()
	other := connect.NewDialer(dir)
	t.Cleanup(func() { stopLocal(other) })
	if _, err := other.Probe(t.Context(), connect.LocalAddr); err != nil {
		t.Fatal(err)
	}
	const remote = "http://127.0.0.1:1"
	for _, tc := range []struct {
		name, server string
		welcome      bool
	}{{"embedded", connect.LocalAddr, true}, {"remote", remote, false}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.a.dial = connect.NewDialer(dir)
			t.Cleanup(func() { stopLocal(h.a.dial) })
			h.a.cfg.Server, h.a.server = tc.server, tc.server
			act(h.a.start)() // As on launch with a saved server.
			h.tt.Frame()
			if got := h.tt.HasText(zh.AuthWelcomeTitle()); got != tc.welcome {
				t.Fatalf("welcome step while connecting = %v, want %v", got, tc.welcome)
			}
			if tc.welcome && !h.tt.HasText(zh.AuthLocalStarting()) {
				t.Fatalf("no starting label: %q", h.tt.Texts())
			}
			h.until("failure", func() bool { return !h.a.busy && h.a.authProblem != nil })
			if got := h.tt.HasText(zh.AuthWelcomeTitle()); got != tc.welcome {
				t.Fatalf("welcome step after failing = %v, want %v", got, tc.welcome)
			}
			if !tc.welcome && h.a.server != remote {
				t.Fatalf("address field = %q, want %q", h.a.server, remote)
			}
		})
	}
}
