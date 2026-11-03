package main

import (
	"strings"
	"testing"
)

func TestOldServerIsStoppedAtConnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Version = "v2.3.1"
	h.connect()
	h.until("提示太旧", func() bool { return strings.Contains(h.a.message, "v2.3.1 太旧") && h.tt.HasText(h.a.message) })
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
	h.click("设置")
	h.until("设置里提示", func() bool {
		for _, s := range h.tt.Texts() {
			if strings.HasSuffix(s, " · preview（认不出版本号，可能不兼容）") {
				return true
			}
		}
		return false
	})
}
