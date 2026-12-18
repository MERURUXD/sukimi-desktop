package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Bars and cells without duration use diagonal hatching; cover the whole area, not just one horizontal top line or several vertical lines.
func TestStatsHatchIsDiagonal(t *testing.T) {
	bg, line := s.RGB(255, 255, 255), s.RGB(0, 0, 0)
	tt := ui.NewTesterWith(func() {
		ui.Current().SetTheme(lightTheme)
		box := ui.Box().Style(s.Width(80), s.Height(80), s.Background(bg))
		box.Draw(func(pt *ui.Painter, r ui.Rect) {
			rsHatch(pt, ui.Rect{X: r.X + 10, Y: r.Y + 10, W: 40, H: 60}, 0, line, bg)
		})
	}, 80, 80, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	k := float64(img.Bounds().Dx()) / 80
	dark := func(x, y float64) bool {
		c := img.RGBAAt(int(x*k), int(y*k))
		return int(c.R)+int(c.G)+int(c.B) < 3*160
	}
	row := func(y float64) (n int) {
		for x := 11.0; x < 49; x += 0.5 {
			if dark(x, y) {
				n++
			}
		}
		return n
	}
	// Each row should intersect the hatch only partially. No solid top row, and the middle must contain hatching.
	for _, y := range []float64{10.5, 25, 40, 55, 69} {
		n := row(y)
		if n == 0 || n > 76*2/3 {
			t.Errorf("Row %.1f has %d of 76 points on a line", y, n)
		}
	}
	// A column should contain both hatch and background at different heights. A vertical stripe would fill the entire column.
	for x := 15.0; x < 45; x += 5 {
		on := 0
		for y := 12.0; y < 68; y += 1 {
			if dark(x, y) {
				on++
			}
		}
		if on == 0 || on > 56*2/3 {
			t.Errorf("Column %.0f has %d of 56 points on a line", x, on)
		}
	}
}
