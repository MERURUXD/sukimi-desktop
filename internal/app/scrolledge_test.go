package app

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Where a sheet's content runs on below, the line saying so must be there as the sheet opens, before any input repaints it.
func TestScrollEdgeShowsMoreBelowOnOpening(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(100), style.Height(60)).Children(func() {
			scrollEdge(ui.ScrollView().Style(style.Height(40))).Children(func() {
				ui.Box().Style(style.Height(200), style.NoShrink(true))
			})
		})
	}, 100, 60)
	for range 3 {
		tt.Frame()
	}
	img := tt.Image()
	scale := img.Bounds().Dx() / 100
	if line, above := img.At(50*scale, 40*scale-1), img.At(50*scale, 36*scale); line == above {
		t.Fatalf("no line at the bottom of the view: %v", line)
	}
}
