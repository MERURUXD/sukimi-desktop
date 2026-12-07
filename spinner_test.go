package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func spinnerTester(reduce bool) *ui.Tester {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Center().Gap(24).Children(func() {
			spinner(c).Size(48, 48)
			spinner(c).Size(16, 16)
			spinnerColored(c, ui.Hex("#d04040")).Size(24, 24).Opacity(0.7)
		})
	}, 240, 80)
	tt.SetPreferences(ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	tt.Frame()
	return tt
}

func TestSpinnerTurnsUnlessReduced(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		tt := spinnerTester(reduce)
		first := tt.Image()
		moved := false
		for range 12 {
			tt.Advance(130 * time.Millisecond)
			if !bytes.Equal(first.Pix, tt.Image().Pix) {
				moved = true
			}
		}
		if moved == reduce {
			t.Errorf("ReduceMotion=%v 时载入指示 moved=%v", reduce, moved)
		}
	}
}
