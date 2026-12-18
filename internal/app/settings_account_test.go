package app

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

// Shiki personal settings live in Library and Downloads. Editing one writes only that setting; values above the limit are not sent, and remote changes update this client.
func TestShikiAccountSettings(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })

	openSettingsTab(h, "downloads")
	h.until("Downloads tab", func() bool { return h.tt.HasText(zh.SettingsDeleteAfterRead()) })
	h.clickSettingControl(zh.SettingsDeleteAfterRead())
	h.until("Delete-after-reading setting saved to server", func() bool { return shikiSettings(t, admin).DeleteAfterRead })
	hoverRow(h, zh.SettingsIgnoreReuploads())
	h.settle()
	if !h.tt.HasText(zh.SettingsNeedsOn(zh.SettingsAutoDownloadChapters())) {
		t.Error("Dependent options did not explain why they were disabled with auto-download off")
	}
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.until("write completion", func() bool { return h.a.accountSettings.saving == "" })
	h.clickSettingControl(zh.SettingsAutoDownloadChapters())
	h.until("Automatic download setting saved to server", func() bool { return shikiSettings(t, admin).AutoDownload })
	h.until("write completion", func() bool { return h.a.accountSettings.saving == "" })

	h.until("limit field editable", func() bool { return h.a.settingTexts["dl-limit"] != nil })
	act(func() { h.a.settingTexts["dl-limit"].text = "1001" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("Over-limit warning", func() bool {
		return h.tt.HasText(zh.SettingsAutoDownloadLimitTooMany(strconv.Itoa(backend.MaxAutoDownloadLimit)))
	})
	if shikiSettings(t, admin).AutoDownloadLimit != 0 {
		t.Fatal("A value above the limit was sent to the server")
	}

	openSettingsTab(h, "library")
	h.until("Library tab", func() bool { return h.tt.HasText(zh.SettingsSkipCompleted()) })
	if !shikiSettings(t, admin).UpdateSkipCompleted {
		t.Fatal("Shiki should skip completed titles by default")
	}
	h.clickSettingControl(zh.SettingsSkipCompleted())
	h.until("Skip-completed setting saved to server", func() bool { return !shikiSettings(t, admin).UpdateSkipCompleted })

	no := false
	if _, err := admin.UpdateSettings(context.Background(), api.UserSettingsPatch{UpdateSkipUnread: &no}); err != nil {
		t.Fatal(err)
	}
	h.until("Settings updated after a change on another device", func() bool { return !h.a.accountSettings.v.UpdateSkipUnread })
}

// If a change arrives during a personal settings read, discard the in-flight result and read again.
func TestAccountSettingsChangeDuringLoad(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "library")
	h.until("Library tab", func() bool { return h.a.accountSettings != nil && h.a.accountSettings.loaded })

	as := h.a.accountSettings
	h.a.loadAccountSettings()
	reads := as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads == reads {
		t.Fatal("Personal settings should be refetched if they change during a load")
	}
	h.until("reload completion", func() bool { return !as.loading })

	// If a change arrives during a save, wait for the save to finish before reading.
	no := false
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &no})
	reads = as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads != reads || as.loading || !as.again {
		t.Fatal("Refetch should wait until the save finishes rather than running during it")
	}
	h.until("reload after save", func() bool { return as.saving == "" && as.reads > reads && !as.loading })
	if as.v.UpdateSkipUnread {
		t.Fatal("The post-save reload should show the saved value")
	}
}
