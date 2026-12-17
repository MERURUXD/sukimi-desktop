package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// checkTextFields 往当前界面上每个能用的输入框里打两个字，焦点要一直在它身上。
// 套在输入框外面的块跟着状态重建时，第一个字打完框就换了一个，后面的字和回车全丢。
func checkTextFields(t *testing.T, h *harness, where string) (seen int) {
	t.Helper()
	h.runFor(150 * time.Millisecond) // 等分栏要的服务端数据
	h.settle()
	var names []string
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleTextField && !n.Disabled && !n.ReadOnly {
			names = append(names, n.Name)
		}
	}
	for _, name := range names {
		// 点输入框本身：设置行的名称和它的输入框同名
		scrollInto(h, name)
		box, ok := h.tt.AccessByRole(ui.RoleTextField, name)
		if !ok || box.Bounds.H == 0 {
			t.Errorf("%s: could not find visible input %q", where, name)
			continue
		}
		h.tt.ClickAt(ui.Point{X: box.Bounds.X + box.Bounds.W/2, Y: box.Bounds.Y + box.Bounds.H/2})
		h.tt.Frame()
		if !h.tt.Focused(name) {
			t.Errorf("%s: clicking %q did not focus it", where, name)
			continue
		}
		for i, r := range "12" {
			typeKeys(h.tt, string(r))
			if !h.tt.Focused(name) {
				t.Errorf("%s: %q lost focus after the %dth character", where, name, i+1)
				break
			}
		}
	}
	return len(names)
}

func TestTextFieldsKeepFocusWhileTyping(t *testing.T) {
	heavyTest(t)
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(t.TempDir())
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	// 超分缓存那一行只在占了空间时出现；第一次打开缓存会清掉统计
	h.a.upscaleCache()
	act(func() { h.a.upscale.cacheBytes, h.a.upscale.cacheKnown = 1<<20, true })()

	total := 0
	visit := func(where string, open func()) {
		t.Helper()
		act(open)()
		total += checkTextFields(t, h, where)
	}
	for _, s := range []struct {
		name    string
		section string
	}{{"书库", sectionLib}, {"更新", sectionUpdate}, {"历史", sectionHistory}, {"下载", sectionDownload}, {"浏览图源", sectionBrowse}} {
		visit(s.name, func() { h.a.goTo(s.section) })
	}
	visit("浏览扩展", func() { h.a.browse.tab = 1 })
	visit("图源页", func() { h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular) })
	visit("全部搜索", func() { h.a.searchInput = "作品"; h.a.startSearch() })
	for _, tab := range settingsTabs {
		visit("设置 "+tab.id, func() { h.a.goTo(sectionSettings); h.a.settingsTab = tab.id })
	}
	if total < 10 {
		t.Errorf("only found %d inputs; traversal did not visit the expected pages", total)
	}
}

// 账号、用户管理这些输入框只在 Shiki 上出现。
func TestShikiTextFieldsKeepFocusWhileTyping(t *testing.T) {
	heavyTest(t)
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), 2400)
	h.onShiki(srv)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })
	total := 0
	for _, tab := range settingsTabs {
		openSettingsTab(h, tab.id)
		total += checkTextFields(t, h, "设置 "+tab.id)
	}
	if total < 5 {
		t.Errorf("only found %d inputs; traversal did not visit the expected pages", total)
	}
}
