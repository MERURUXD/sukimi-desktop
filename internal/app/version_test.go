package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

func TestOldServerIsStoppedAtConnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Version = "v2.3.1"
	h.connect()
	h.until("stale status", func() bool { return h.tt.HasText(zh.AuthServerTooOld("v2.3.1", suwayomi.MinServerVersion)) })
	if h.a.screen != screenConnect || h.fake.Requests("Library") != 0 {
		t.Errorf("The connection accepted an outdated server: screen %v", h.a.screen)
	}
	if h.a.cfg.Server != "" {
		t.Error("The address of an outdated server was saved")
	}
}

func TestUnknownServerVersionIsAllowedWithHint(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Version = "preview"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	h.until("notice in Settings", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasSuffix(s, " preview"+zh.SettingsServerVersionUnknown()) {
				return true
			}
		}
		return false
	})
}

func TestAppVersionMatchesMygoJSON(t *testing.T) {
	b, err := os.ReadFile(repoPath("mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != appVersion {
		t.Errorf("mygo.json specifies %q, but the UI shows %q", m.Version, appVersion)
	}
}
