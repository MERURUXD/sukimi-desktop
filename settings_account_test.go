package main

import (
	"context"
	"github.com/egoist/mygo/ui"
	"strconv"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func shikiSettings(t *testing.T, c *client.Client) api.UserSettings {
	t.Helper()
	v, err := c.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// 连着 Shiki 时个人设置在书库、下载两栏：改一项写一项；超出上限的不发；别的设备改了这边跟着变。
func TestShikiAccountSettings(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("推送连上", func() bool { return h.a.live })

	openSettingsTab(h, "downloads")
	h.until("下载栏", func() bool { return h.tt.HasText(zh.SettingsDeleteAfterRead()) })
	h.clickSettingControl(zh.SettingsDeleteAfterRead())
	h.until("读完删除写到服务端", func() bool { return shikiSettings(t, admin).DeleteAfterRead })
	hoverRow(h, zh.SettingsIgnoreReuploads())
	h.settle()
	if !h.tt.HasText(zh.SettingsNeedsOn(zh.SettingsAutoDownloadChapters())) {
		t.Error("自动下载没开时，下面几项没说原因")
	}
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.until("写完", func() bool { return h.a.accountSettings.saving == "" })
	h.clickSettingControl(zh.SettingsAutoDownloadChapters())
	h.until("自动下载写到服务端", func() bool { return shikiSettings(t, admin).AutoDownload })
	h.until("写完", func() bool { return h.a.accountSettings.saving == "" })

	h.until("上限可填", func() bool { return h.a.settingTexts["dl-limit"] != nil })
	act(func() { h.a.settingTexts["dl-limit"].text = "1001" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("超出上限的提示", func() bool {
		return h.tt.HasText(zh.SettingsAutoDownloadLimitTooMany(strconv.Itoa(backend.MaxAutoDownloadLimit)))
	})
	if shikiSettings(t, admin).AutoDownloadLimit != 0 {
		t.Fatal("超出上限的值发出去了")
	}

	openSettingsTab(h, "library")
	h.until("书库栏", func() bool { return h.tt.HasText(zh.SettingsSkipCompleted()) })
	if !shikiSettings(t, admin).UpdateSkipCompleted {
		t.Fatal("Shiki 默认跳过已完结")
	}
	h.clickSettingControl(zh.SettingsSkipCompleted())
	h.until("跳过已完结写到服务端", func() bool { return !shikiSettings(t, admin).UpdateSkipCompleted })

	no := false
	if _, err := admin.UpdateSettings(context.Background(), api.UserSettingsPatch{UpdateSkipUnread: &no}); err != nil {
		t.Fatal(err)
	}
	h.until("别的设备改了跟着变", func() bool { return !h.a.accountSettings.v.UpdateSkipUnread })
}

// 变更到时个人设置正在读：途中那份作废，再读一次。
func TestAccountSettingsChangeDuringLoad(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "library")
	h.until("书库栏", func() bool { return h.a.accountSettings != nil && h.a.accountSettings.loaded })

	as := h.a.accountSettings
	h.a.loadAccountSettings()
	reads := as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads == reads {
		t.Fatal("正在读的个人设置应重读")
	}
	h.until("重读完", func() bool { return !as.loading })

	// 保存途中收到变更：不和保存重叠着读，保存完再读
	no := false
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &no})
	reads = as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads != reads || as.loading || !as.again {
		t.Fatal("保存途中不该重读，应排到保存之后")
	}
	h.until("保存完再读", func() bool { return as.saving == "" && as.reads > reads && !as.loading })
	if as.v.UpdateSkipUnread {
		t.Fatal("重读后应是保存后的值")
	}
}
