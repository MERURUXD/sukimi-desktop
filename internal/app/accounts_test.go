package app

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// freshShiki starts a Shiki instance with no accounts and returns its address and the setup token from its data directory.
func freshShiki(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := shiki.New(context.Background(), shiki.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		s.CloseStreams()
		ts.Close()
		s.Close()
	})
	tok, err := os.ReadFile(filepath.Join(dir, shiki.SetupTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	return ts, strings.TrimSpace(string(tok))
}

// Connecting to a fresh Shiki opens setup for the first admin. Report invalid tokens or mismatched passwords, and clear inputs as soon as they are submitted.
func TestShikiFirstRunSetup(t *testing.T) {
	ts, token := freshShiki(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1100), float32(1000))
	h.url = ts.URL
	h.connect()
	h.until("initial setup screen", func() bool { return h.a.screen == screenSetup && !h.a.busy && h.tt.HasText(zh.AuthSetupTitle()) })

	fill := func(tok, pw, again string) {
		t.Helper()
		h.typeInto(zh.AuthSetupToken(), tok)
		h.a.username = "管理员甲"
		h.typeInto(zh.AuthPassword(), pw)
		h.typeInto(zh.AuthPasswordAgain(), again)
		h.click(zh.AuthSetupSubmit())
	}
	fill(token, "secret-pass-1", "secret-pass-2")
	if !h.tt.HasText(zh.AuthPasswordMismatch()) || h.a.password != "" || h.a.password2 != "" || h.a.setupToken != "" {
		t.Fatal("Mismatched passwords were not explained, or the fields were not cleared")
	}
	fill("wrong-token", "secret-pass-1", "secret-pass-1")
	h.until("invalid setup token notice", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthSetupBadToken()) })
	fill(token, "secret-pass-1", "secret-pass-1")
	h.until("main window", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if _, err := h.store.Load(); err != nil {
		t.Fatal("No token was saved after setup")
	}
	c := client.New(ts.URL, nil)
	if _, err := c.Login(context.Background(), "管理员甲", "secret-pass-1"); err != nil {
		t.Fatalf("Could not sign in as the newly created administrator: %v", err)
	}
}

// An incorrect current password is reported in place. Success returns to sign-in with a prompt to sign in again; the new password works.
func TestShikiChangePassword(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("读者乙", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(1600))
	h.onShiki(s)
	h.connect()
	h.shikiLogin("读者乙", "reader-pass-1")
	openSettingsTab(h, tabServer)
	h.until("Account section", func() bool { return h.tt.HasText(zh.SettingsChangePassword()) })
	if h.tt.HasText(zh.SettingsUsers()) {
		t.Error("A regular account should not see user management")
	}
	h.click(zh.SettingsChangePasswordAction())
	h.tt.Frame()
	h.typeInto(zh.SettingsCurrentPassword(), "nope-nope-1")
	h.typeInto(zh.SettingsNewPassword(), "reader-pass-2")
	h.typeInto(zh.AuthPasswordAgain(), "reader-pass-2")
	h.click(zh.SettingsActionSave())
	h.until("incorrect current password notice", func() bool { return h.tt.HasText(zh.SettingsCurrentPasswordWrong()) })
	if v := h.a.accounts; v.current != "" || v.next != "" || v.again != "" {
		t.Fatal("The password fields were not cleared after submission")
	}
	h.typeInto(zh.SettingsCurrentPassword(), "reader-pass-1")
	h.typeInto(zh.SettingsNewPassword(), "reader-pass-2")
	h.typeInto(zh.AuthPasswordAgain(), "reader-pass-2")
	h.click(zh.SettingsActionSave())
	h.until("return to sign-in", func() bool { return h.a.screen == screenLogin && h.tt.HasText(zh.AuthPasswordChanged()) })
	if _, err := h.store.Load(); err == nil {
		t.Fatal("The old token was retained")
	}
	act(func() { h.a.username = "" })()
	h.shikiLogin("读者乙", "reader-pass-2")
}

// Admins can create accounts, reset other users' passwords, and confirm deletion. They cannot delete their own account.
func TestShikiUserManagement(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(1800))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("account management", func() bool { return h.tt.HasText(shikitest.AdminName) && h.tt.HasText(zh.SettingsNewUser()) })

	h.a.accounts.newName = "读者丙"
	h.typeInto(zh.AuthPassword(), "short")
	h.click(zh.SettingsCreateUser())
	h.until("password too short notice", func() bool { return h.tt.HasText(zh.AuthPasswordTooShort("8")) })
	h.typeInto(zh.AuthPassword(), "reader-pass-1")
	h.click(zh.SettingsCreateUser())
	h.until("new account in the list", func() bool { return !h.a.accounts.busy && h.tt.HasText("读者丙") && h.a.accounts.newName == "" })
	s.Login("读者丙", "reader-pass-1")

	hoverRow(h, "读者丙")
	h.click(zh.SettingsResetPassword())
	h.tt.Frame()
	h.typeInto(zh.SettingsNewPasswordFor("读者丙"), "reader-pass-9")
	h.click(zh.SettingsActionSave())
	h.until("reset completion", func() bool { return !h.a.accounts.busy && h.a.accounts.resetFor == 0 && !h.a.accounts.loading })
	s.Login("读者丙", "reader-pass-9")

	hoverRow(h, "读者丙")
	h.click(zh.SettingsDeleteUser("读者丙"))
	h.until("deletion confirmation", func() bool { return h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丙")) })
	h.click(zh.SettingsActionDelete())
	h.until("item removed", func() bool { return !h.a.accounts.busy && !h.a.accounts.loading && !h.tt.HasText("读者丙") })

	hoverRow(h, shikitest.AdminName)
	if h.tt.HasText(zh.SettingsResetPassword()) {
		t.Error("The current user's row should not offer reset or delete")
	}
}

// Inline password reset on a narrow window must truncate long usernames, keep the password input usable, and keep Cancel/Save within the content right edge.
func TestShikiResetPasswordRowNarrowLongName(t *testing.T) {
	const (
		winW     = 860
		winH     = 720
		longName = "very_long_reader_account_name_exceeding_fifty_chars_01"
	)

	s := shikitest.Start(t)
	s.AddUser(longName, "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(winW), float32(1800))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("account management with long username", func() bool {
		return h.tt.HasText(shikitest.AdminName) && h.tt.HasText(longName)
	})

	hoverRow(h, longName)
	h.click(zh.SettingsResetPassword())
	h.until("inline reset password row", func() bool {
		return h.a.accounts != nil && h.a.accounts.resetFor != 0 && h.tt.HasText(zh.SettingsActionSave())
	})

	cases := []struct {
		name   string
		locale string
		dark   bool
	}{
		{name: "zh-Hans/light", locale: "zh-Hans", dark: false},
		{name: "zh-Hans/dark", locale: "zh-Hans", dark: true},
		{name: "en/light", locale: "en", dark: false},
		{name: "en/dark", locale: "en", dark: true},
	}

	limit := float32(winW - shelfRight)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := locales.In(tc.locale)
			h.tt.SetLocale(tc.locale)
			h.tt.SetDark(tc.dark)
			h.tt.Resize(float32(winW), float32(winH))
			h.tt.Frame()

			nameRect, ok := h.tt.Find(longName)
			if !ok {
				t.Fatalf("long username %q is missing; visible text: %q", longName, h.tt.Texts())
			}
			inputRect, ok := h.tt.Find(m.SettingsNewPasswordFor(longName))
			if !ok {
				t.Fatalf("password input %q is missing; visible text: %q", m.SettingsNewPasswordFor(longName), h.tt.Texts())
			}
			cancelRect, ok := h.tt.Find(m.CommonCancel())
			if !ok {
				t.Fatalf("cancel button %q is missing; visible text: %q", m.CommonCancel(), h.tt.Texts())
			}
			saveRect, ok := h.tt.Find(m.SettingsActionSave())
			if !ok {
				t.Fatalf("save button %q is missing; visible text: %q", m.SettingsActionSave(), h.tt.Texts())
			}

			if inputRect.W < 140 {
				t.Errorf("password input width = %.1f, want >= 140 (name=%+v input=%+v cancel=%+v save=%+v)", inputRect.W, nameRect, inputRect, cancelRect, saveRect)
			}
			if right := cancelRect.X + cancelRect.W; right > limit+1 {
				t.Errorf("cancel button right edge = %.1f, exceeds content right limit %.1f", right, limit)
			}
			if right := saveRect.X + saveRect.W; right > limit+1 {
				t.Errorf("save button right edge = %.1f, exceeds content right limit %.1f", right, limit)
			}
			if nameRect.X+nameRect.W > inputRect.X+0.5 {
				t.Errorf("username (right=%.1f) overlaps password input (left=%.1f)", nameRect.X+nameRect.W, inputRect.X)
			}
			if inputRect.X+inputRect.W > cancelRect.X+0.5 {
				t.Errorf("password input (right=%.1f) overlaps cancel button (left=%.1f)", inputRect.X+inputRect.W, cancelRect.X)
			}
			if cancelRect.X+cancelRect.W > saveRect.X+0.5 {
				t.Errorf("cancel button (right=%.1f) overlaps save button (left=%.1f)", cancelRect.X+cancelRect.W, saveRect.X)
			}
		})
	}
}

// If the setup session is authenticated but the token could not be saved locally, open the main UI and warn that the next launch requires sign-in.
func TestSignedInWithWarningEntersMain(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.a.signIn(func(ctx context.Context, s backend.Conn) error {
		if err := s.Login(ctx, apitest.Username, apitest.Password); err != nil {
			return err
		}
		return signedIn{errors.New("凭据管理器不可用")}
	}, func(error) catalogError {
		t.Fatal("The sign-in warning should not be treated as a failure")
		return nil
	})
	h.until("main screen with the sign-in warning", func() bool {
		return h.a.screen == screenMain && h.tt.HasText(zh.AuthTokenNotSaved("凭据管理器不可用"))
	})
}
