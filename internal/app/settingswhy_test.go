package app

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

// When a setting is disabled because a prerequisite is off, hovering anywhere on the row explains what to enable. Hide the hint once it is enabled.
func TestDisabledSettingSaysWhyOnHover(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1200), float32(2400))
	act(func() { h.a.cfg.ReaderDouble = false })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	openSettingsTab(h, "read")
	why := zh.SettingsNeedsOn(zh.SettingsDoublePage())
	h.until("reader settings", func() bool { return h.tt.HasText(zh.SettingsFirstPageAlone()) })
	hoverRow(h, zh.SettingsFirstPageAlone())
	h.tt.Advance(2 * time.Second)
	if !h.tt.HasText(why) {
		t.Fatalf("Disabled First Page Alone setting gave no reason on hover; UI: %q", h.tt.Texts())
	}

	act(func() { h.a.cfg.ReaderDouble = true })()
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.tt.Advance(time.Second)
	hoverRow(h, zh.SettingsFirstPageAlone())
	h.tt.Advance(2 * time.Second)
	if h.tt.HasText(why) {
		t.Error("First Page Alone still says to enable two-page view after it was enabled")
	}
}
