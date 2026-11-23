package main

import (
	"errors"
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
	h.until("打开失败提示", func() bool { return h.shownText(zh.SettingsDataDirOpenFailed("")) != "" })
	if called != 1 {
		t.Fatal("没有调用系统打开操作")
	}
	h.a.shell.openDataDir = func() error { called++; return nil }
	h.tt.Advance(failLife)
	h.until("失败提示到时收起", func() bool { return h.failures() == 0 })
	h.click(zh.SettingsActionOpenFolder())
	if called != 2 || h.failures() != 0 {
		t.Fatalf("重试：调用 %d 次，失败提示 %d 条", called, h.failures())
	}
}
