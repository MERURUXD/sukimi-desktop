package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Keep the failed state (closed book, red inputs) until the user edits an input. Resubmitting re-evaluates it.
// The opening screen leaves focus alone. Tab focuses the first input and opens the initially closed book.
func TestAuthOpensWithoutFocus(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	if p := h.a.authBook.pose; p != bookIdle {
		t.Fatalf("Initial book pose = %v, want closed", p)
	}
	h.tt.Key(0, ui.KeyTab)
	h.until("book opens after tabbing to the address field", func() bool { return h.a.authBook.pose == bookFocus })
	typeKeys(h.tt, "abc")
	if h.a.server != "abc" {
		t.Fatalf("Input after Tab went to %q, want the address field", h.a.server)
	}
}

func TestAuthFailingClearsOnEdit(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// The first frame has no measured window height. Sizing the scroll area from that value lets autofocus scroll the form and button out of reach.
	h.click(zh.AuthConnect())
	h.until("empty address prompt", func() bool { return h.a.authProblem != nil })
	if !h.a.authFailing() {
		t.Fatal("Submitting an empty address should put the book in the error pose")
	}
	h.typeInto(zh.AuthServerAddress(), "abc")
	h.until("edited input", func() bool { return !h.a.authFailing() })
	if h.a.authProblem == nil {
		t.Fatal("Editing the address should not clear the error message itself")
	}
	if h.a.server != "abc" {
		t.Fatalf("Input value = %q, want abc", h.a.server)
	}
	h.until("book leaves the error pose", func() bool { return h.a.authBook.pose != bookFailed })
	h.a.server = ""
	h.click(zh.AuthConnect())
	h.until("book returns to the error pose after resubmission", h.a.authFailing)
}

// With SUKIMI_AUTH_SHOTS set, capture login with the language menu, setup at minimum width, and connection at a wide width.
func TestAuthLayoutShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_AUTH_SHOTS")
	if dir == "" {
		t.Skip("Set SUKIMI_AUTH_SHOTS to export screenshots")
	}
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.chosenLocale = func() string { return "" }
	h.a.shell.setLocale = func(string) {}
	h.a.dial = connect.NewDialer(t.TempDir())
	touch()
	save := func(name string) {
		h.tt.Advance(2 * time.Second)
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, "auth-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	h.tt.Resize(900, 600)
	h.a.screen = screenLogin
	touch()
	save("login")
	h.click(zh.SettingsPickerAria(zh.SettingsLanguage(), zh.SettingsLanguageSystem()))
	save("login-language")
	h.tt.Resize(860, 480)
	h.a.screen = screenSetup
	touch()
	save("setup-narrow")
	h.tt.Resize(1400, 900)
	h.a.screen = screenConnect
	touch()
	save("connect-wide")
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Resize(900, 600)
	save("welcome-en")
}

// With SUKIMI_AUTH_SHOTS set, capture the opaque connection page on both steps, connecting and failed, in both themes.
func TestAuthBookShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_AUTH_SHOTS")
	if dir == "" {
		t.Skip("Set SUKIMI_AUTH_SHOTS to export screenshots")
	}
	for _, dark := range []bool{false, true} {
		h := newHarness(t, "NONE", nil, "")
		h.a.dial = connect.NewDialer(t.TempDir()) // The connection page shows built-in Shiki when its data directory is configured, as in production.
		touch()
		h.tt.Resize(900, 600)
		h.tt.SetDark(dark)
		h.tt.Advance(2 * time.Second)
		theme := map[bool]string{false: "light", true: "dark"}[dark]
		shot := func(name string) {
			h.tt.Advance(2 * time.Second)
			h.tt.Frame()
			f, err := os.Create(filepath.Join(dir, "auth-"+theme+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		h.tt.MoveTo(ui.Point{X: 700, Y: 120})
		shot("welcome")
		h.a.busy = true
		touch()
		shot("welcome-busy")
		h.a.busy, h.a.authProblem = false, locales.Messages.AuthLocalInUse
		touch()
		shot("welcome-failed")
		h.tt.Resize(860, 480)
		shot("welcome-narrow")
		h.tt.Resize(900, 600)
		h.click(zh.AuthUseServer())
		h.tt.MoveTo(ui.Point{X: 700, Y: 120})
		shot("focus")
		h.a.busy = true
		touch()
		shot("busy")
		h.a.busy = false
		h.a.server = ""
		touch()
		h.tt.Frame()
		h.click(zh.AuthConnect())
		shot("failed")
	}
}
