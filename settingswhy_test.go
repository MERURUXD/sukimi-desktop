package main

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

// 因另一项没开而变灰的设置项，悬停整行时说明要先开哪一项；那一项开了就没有提示。
func TestDisabledSettingSaysWhyOnHover(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1200), float32(2400))
	act(func() { h.a.cfg.ReaderDouble = false })()
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	openSettingsTab(h, "read")
	why := zh.SettingsNeedsOn(zh.SettingsDoublePage())
	h.until("阅读设置", func() bool { return h.tt.HasText(zh.SettingsFirstPageAlone()) })
	hoverRow(h, zh.SettingsFirstPageAlone())
	h.tt.Advance(2 * time.Second)
	if !h.tt.HasText(why) {
		t.Fatalf("变灰的「首页单独」悬停时没说原因；界面 %q", h.tt.Texts())
	}

	act(func() { h.a.cfg.ReaderDouble = true })()
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.tt.Advance(time.Second)
	hoverRow(h, zh.SettingsFirstPageAlone())
	h.tt.Advance(2 * time.Second)
	if h.tt.HasText(why) {
		t.Error("开了双页后「首页单独」还在说要先开双页")
	}
}
