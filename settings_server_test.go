package main

import (
	"context"
	"errors"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 连着 Shiki 的管理员在设置 › 服务端改服务端设置：下拉改一项只写那一项；数字填错不发；
// 服务端拒掉的值提示出错，界面和服务端都留着原值。
func TestShikiServerSettingsForAdmin(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("服务端设置", func() bool {
		f := h.a.serverConf
		return f != nil && f.loaded && h.tt.HasText(zh.SettingsServerDownloadsAtOnce())
	})
	before, err := admin.ServerSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	scrollInto(h, zh.SettingsServerDownloadsAtOnce())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsServerDownloadsAtOnce(), "3"), "5")
	f := h.a.serverConf
	h.until("存上同时下载数", func() bool { return !f.saving && f.settings.DownloadsAtOnce == 5 })
	want := before
	want.DownloadsAtOnce = 5
	if got, err := admin.ServerSettings(context.Background()); err != nil || got != want {
		t.Fatalf("服务端设置 %+v, %v；要 %+v", got, err, want)
	}

	d := h.a.draftText("server-image-cache", "1024")
	d.text = "很多"
	h.tt.Frame()
	scrollInto(h, zh.SettingsActionSave())
	h.click(zh.SettingsActionSave())
	h.settle()
	if f.saving || f.saveErr != "" {
		t.Fatal("填错的数字发给了服务端")
	}
	d.text = "32"
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("服务端拒掉", func() bool { return !f.saving && f.saveErr != "" })
	if f.settings.ImageCacheMiB != 1024 || !h.tt.HasText(f.saveErr) {
		t.Fatalf("拒掉后界面是 %d，提示 %q；界面文字 %q", f.settings.ImageCacheMiB, f.saveErr, h.tt.Texts())
	}
	if got, _ := admin.ServerSettings(context.Background()); got != want {
		t.Fatalf("拒掉后服务端是 %+v", got)
	}
}

// 普通用户读不到服务端设置：只说明仅管理员可改，不报错、不给重试。
func TestShikiServerSettingsForUser(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("reader", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("reader", "reader-pass-1")
	openSettingsTab(h, tabServer)
	h.until("读设置", func() bool { f := h.a.serverConf; return f != nil && f.err != nil })
	h.settle()
	if !errors.Is(h.a.serverConf.err, backend.ErrForbidden) || !h.tt.HasText(zh.SettingsSharedReadOnly()) ||
		h.tt.HasText(zh.SettingsServerDownloadsAtOnce()) || h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("普通用户看到 %v；界面文字 %q", h.a.serverConf.err, h.tt.Texts())
	}
}
