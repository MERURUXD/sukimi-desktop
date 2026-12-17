package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 没有时长记录的柱子和格子画斜线：斜线该铺满整块，不能挤成贴在顶上的一条横线或几条竖线。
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
	// 每一行都只有一部分落在斜线上：顶上一行不能整行是线，中间也得有线
	for _, y := range []float64{10.5, 25, 40, 55, 69} {
		n := row(y)
		if n == 0 || n > 76*2/3 {
			t.Errorf("Row %.1f has %d of 76 points on a line", y, n)
		}
	}
	// 同一列在不同高度上有的在线上、有的不在：竖线会整列都是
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
