package app

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

// When the full title does not fit, move the reading-mode and turn-direction controls into Reading Settings. They still work there and return when space permits.
func TestReaderTopCollapsesModeButtonsWhenNarrow(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	showBar := func() {
		h.tt.MoveTo(ui.Point{X: 400, Y: 300})
		h.tt.Advance(time.Second)
		h.tt.MoveTo(ui.Point{X: 300, Y: 20})
		h.tt.Advance(time.Second)
	}
	h.tt.Resize(float32(1200), float32(700))
	showBar()
	if r.topNarrow || !h.tt.HasText(zh.ReaderPageDirection()) {
		t.Fatalf("The top bar should not collapse in a wide window; visible text: %q", h.tt.Texts())
	}

	h.tt.Resize(float32(620), float32(700))
	showBar()
	if !r.topNarrow || h.tt.HasText(zh.ReaderPageDirection()) {
		t.Fatalf("The page direction button stayed in the top bar in a narrow window; visible text: %q", h.tt.Texts())
	}
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	if !h.tt.HasText(zh.SettingsPickerAria(zh.ReaderPageDirection(), zh.ReaderDirectionRTL())) {
		t.Fatalf("Reader settings did not show the page direction control; visible text: %q", h.tt.Texts())
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.ReaderPaged()), zh.ReaderStrip())
	h.until("switch to long strip", func() bool { return r.mode == "strip" })

	h.tt.Resize(float32(1200), float32(700))
	showBar()
	if r.topNarrow {
		t.Fatal("The top bar did not restore its controls after widening the window")
	}
}
