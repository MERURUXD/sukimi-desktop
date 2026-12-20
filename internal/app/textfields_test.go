package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// checkTextFields types two characters into every enabled, editable input on the current screen and verifies focus stays on it.
// If an outer wrapper rebuilds when state changes, the input gets replaced after the first character and subsequent input is lost.
func checkTextFields(t *testing.T, h *harness, where string) (seen int) {
	t.Helper()
	h.until("tab data", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	var names []string
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleTextField && !n.Disabled && !n.ReadOnly {
			names = append(names, n.Name)
		}
	}
	for _, name := range names {
		// Click the field itself; the settings row and its input share the same name.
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
	// Create the cache dir before newHarness and join workers so RemoveAll runs after writes finish.
	cacheDir := t.TempDir()
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(cacheDir)
	joinCacheWorkers(t, h)
	total := checkTextFields(t, h, "connect page")
	act(func() { h.a.server = "" })()
	h.tt.Frame()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	// The upscale cache row appears only when it occupies space. The first cache open clears its statistics.
	h.a.upscaleCache()
	act(func() { h.a.upscale.cacheBytes, h.a.upscale.cacheKnown = 1<<20, true })()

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

// Account and user management fields appear only on Shiki.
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
