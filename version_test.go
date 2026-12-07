//go:build mygo1pending

package main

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
	h.until("提示太旧", func() bool { return h.tt.HasText(zh.AuthServerTooOld("v2.3.1", suwayomi.MinServerVersion)) })
	if h.a.screen != screenConnect || h.fake.Requests("Library") != 0 {
		t.Errorf("太旧的服务端也连进去了：界面 %v", h.a.screen)
	}
	if h.a.cfg.Server != "" {
		t.Error("太旧的服务端地址也存下来了")
	}
}

func TestUnknownServerVersionIsAllowedWithHint(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Version = "preview"
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	h.until("设置里提示", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasSuffix(s, " preview"+zh.SettingsServerVersionUnknown()) {
				return true
			}
		}
		return false
	})
}

func TestAppVersionMatchesMygoJSON(t *testing.T) {
	b, err := os.ReadFile("mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != appVersion {
		t.Errorf("mygo.json 是 %q，界面上写的是 %q", m.Version, appVersion)
	}
}
