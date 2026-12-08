package main

import (
	"errors"
	"sync/atomic"
	"testing"
)

func TestAboutOpensDataDirectoryAndReportsError(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.openSettings(zh.SettingsTabAbout())
	var called atomic.Int32
	h.a.shell.openDataDir = func() error { called.Add(1); return errors.New("无法访问（测试）") }
	h.click(zh.SettingsActionOpenFolder())
	h.until("打开失败提示", func() bool { return h.shownText(zh.SettingsDataDirOpenFailed("")) != "" })
	if called.Load() != 1 {
		t.Fatal("没有调用系统打开操作")
	}
	h.a.shell.openDataDir = func() error { called.Add(1); return nil }
	h.tt.Advance(failLife)
	h.until("失败提示到时收起", func() bool { return h.failures() == 0 })
	h.click(zh.SettingsActionOpenFolder())
	h.until("重试打开", func() bool { return called.Load() == 2 })
	if n := h.failures(); n != 0 {
		t.Fatalf("重试成功后仍有 %d 条失败提示", n)
	}
}
