package main

import (
	"errors"
	"strings"
	"testing"
)

func TestAboutOpensDataDirectoryAndReportsError(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.openSettings(zh.SettingsTabAbout())
	called := 0
	h.a.shell.openDataDir = func() error { called++; return errors.New("无法访问（测试）") }
	h.click(zh.SettingsActionOpenFolder())
	h.until("打开失败提示", func() bool { return strings.Contains(h.a.message, zh.SettingsDataDirOpenFailed("")) })
	if called != 1 {
		t.Fatal("没有调用系统打开操作")
	}
	h.a.shell.openDataDir = func() error { return nil }
	h.click(zh.SettingsActionOpenFolder())
	h.until("重试成功", func() bool { return h.a.message == "" })
}
