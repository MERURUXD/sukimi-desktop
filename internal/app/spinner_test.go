package app

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func spinnerTester(reduce bool) *ui.Tester {
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(24)).Children(func() {
			spinner().Style(s.Width(48), s.Height(48))
			spinner().Style(s.Width(16), s.Height(16))
			spinnerColored(s.Hex("#d04040")).Style(s.Width(24), s.Height(24)).Style(s.Opacity(0.7))
		})
	}, float32(240), float32(80))
	setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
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
			t.Errorf("with ReduceMotion=%v, loading indicator moved=%v", reduce, moved)
		}
	}
}
