package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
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

func TestSpinnerDefaultAndOverrideLabels(t *testing.T) {
	for _, loc := range []string{"zh-Hans", "en"} {
		t.Run(loc, func(t *testing.T) {
			wantDefault := locales.In(loc).CommonLoading()
			const custom = "虚构关联中"
			tt := ui.NewTester(func() {
				ui.Row().Style(s.Gap(12)).Children(func() {
					spinner()
					spinnerColored(s.Hex("#d04040"))
					spinner().Label(custom)
				})
			}, 240, 80)
			defer tt.Close()
			tt.SetLocale(loc)
			tt.Frame()

			var defaults, customs int
			for _, n := range tt.AccessAll() {
				if n.Role != ui.RoleProgress {
					continue
				}
				switch n.Name {
				case wantDefault:
					defaults++
				case custom:
					customs++
				default:
					t.Errorf("unexpected RoleProgress label %q", n.Name)
				}
			}
			if defaults != 2 || customs != 1 {
				t.Fatalf("locale=%s: got %d default (%q) and %d custom (%q) progress nodes; want 2 and 1",
					loc, defaults, wantDefault, customs, custom)
			}
		})
	}
}
