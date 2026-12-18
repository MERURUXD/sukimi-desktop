package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestAppIconAssets(t *testing.T) {
	for _, native := range []string{appIconCoral, appIconDev} {
		setForTest(t, &buildIcon, native)
		for _, old := range []string{"", "sakura", "paper", "ink", "unknown"} {
			id := (&config{AppIcon: old}).appIcon()
			if id != native || windowIconFor(id) != nil {
				t.Fatalf("%q did not restore the build's default icon %q", old, native)
			}
		}
		for _, opt := range appIcons {
			id := opt.value
			if id != native && !bytes.Equal(windowIconFor(id), appIconRaw(id)) {
				t.Fatalf("Switching to %s did not apply its icon", id)
			}
			img, err := png.DecodeConfig(bytes.NewReader(appIconRaw(id)))
			if err != nil || img.Width != 1024 || img.Height != 1024 {
				t.Fatalf("%s source image: %v %v", id, img, err)
			}
			if w, h := appIconPreview(id).Size(); w != 128 || h != 128 {
				t.Fatal("Incorrect preview dimensions")
			}
		}
	}
}

func TestTrayIcons(t *testing.T) {
	for _, mac := range []bool{true, false} {
		setForTest(t, &macUI, mac)
		a, b := trayOptions(appIconCoral), trayOptions(appIconDev)
		if a.IconIsTemplate != mac || b.IconIsTemplate != mac || bytes.Equal(a.Icon, b.Icon) != mac {
			t.Fatalf("Tray icon does not match platform: mac=%t", mac)
		}
		for _, raw := range [][]byte{a.Icon, b.Icon} {
			im, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			n := 32
			if mac {
				n = 36
			}
			if im.Bounds().Dx() != n || im.Bounds().Dy() != n {
				t.Fatal(im.Bounds())
			}
			if !mac {
				continue
			}
			// The center scan line should cross three distinct pages, not a single solid base.
			runs := 0
			inside := false
			for y := range n {
				for x := range n {
					r, g, b, a := im.At(x, y).RGBA()
					if r|g|b != 0 {
						t.Fatal("Menu bar template contains color")
					}
					if y == n/2 {
						if a >= 32768 && !inside {
							runs++
						}
						inside = a >= 32768
					}
				}
			}
			if runs != 3 {
				t.Fatalf("The center of the template contains only %d color blocks", runs)
			}
		}
	}
}

func TestSettingsAppIconSwitch(t *testing.T) {
	setForTest(t, &buildIcon, appIconCoral)
	h := libraryUIHarness(t)
	var calls []string
	var nextErr error
	h.a.shell.setAppIcon = func(id string) error {
		if nextErr != nil {
			return nextErr
		}
		calls = append(calls, id)
		return nil
	}

	h.openSettings(zh.SettingsTabLook())
	h.until("application icon", func() bool { return h.tt.HasText(zh.SettingsAppIcon()) })

	for _, label := range []string{zh.SettingsAppIconCoral(), zh.SettingsAppIconDev()} {
		if !h.tt.HasText(label) {
			t.Fatalf("Missing icon option %q; UI text: %q", label, h.tt.Texts())
		}
	}
	if info, ok := h.tt.AccessNamed(zh.SettingsAppIconCoral()); !ok || !info.Checked {
		t.Fatalf("Default icon should be selected: ok=%v info=%+v", ok, info)
	}

	if err := h.tt.Hover(zh.SettingsAppIconCoral()); err != nil {
		t.Fatal(err)
	}
	h.tt.Advance(time.Second)
	var labels int
	for _, s := range h.tt.Texts() {
		if s == zh.SettingsAppIconCoral() {
			labels++
		}
	}
	if labels != 1 {
		t.Errorf("Duplicate icon name and tooltip: %q", h.tt.Texts())
	}

	h.click(zh.SettingsAppIconDev())
	if !slices.Equal(calls, []string{appIconDev}) || h.a.cfg.AppIcon != appIconDev {
		t.Fatalf("Unexpected state after switching to blue-purple: calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}
	if info, ok := h.tt.AccessNamed(zh.SettingsAppIconDev()); !ok || !info.Checked {
		t.Fatalf("Blue-purple should be selected: ok=%v info=%+v", ok, info)
	}

	raw, err := os.ReadFile(h.a.cfg.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved config
	if err := json.Unmarshal(raw, &saved); err != nil || saved.AppIcon != appIconDev {
		t.Fatalf("Incorrect persisted configuration: %q, %v", raw, err)
	}

	// Clicking the selected icon again must not fire another change callback.
	h.click(zh.SettingsAppIconDev())
	if !slices.Equal(calls, []string{appIconDev}) {
		t.Fatalf("Clicking the current icon again triggered a switch: calls=%v", calls)
	}

	h.click(zh.SettingsAppIconCoral())
	if !slices.Equal(calls, []string{appIconDev, appIconCoral}) || h.a.cfg.AppIcon != "" {
		t.Fatalf("Unexpected state after restoring the default: calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}

	// Option labels update when the language changes.
	en := locales.In("en")
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, label := range []string{en.SettingsAppIcon(), en.SettingsAppIconCoral(), en.SettingsAppIconDev()} {
		if !h.tt.HasText(label) {
			t.Fatalf("Missing text %q after switching to English; UI text: %q", label, h.tt.Texts())
		}
	}

	// If applying an icon fails at runtime, show a message and leave the configuration unchanged.
	nextErr = errors.New("图标失败")
	h.click(en.SettingsAppIconDev())
	wantErr := en.SettingsAppIconFailed("图标失败")
	h.until("icon failure notice", func() bool { return h.shownText(wantErr) != "" })
	if h.a.cfg.AppIcon != "" {
		t.Fatalf("Failed switch should leave configuration unchanged: cfg=%q", h.a.cfg.AppIcon)
	}
}
