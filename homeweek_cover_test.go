package main

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

func TestHomeWeekCoverKeepsRoundedPrivacyBoundary(t *testing.T) {
	h := homeHarness(t)
	h.a.cfg.NSFWHide = "off" // 测的是模糊，作品得留在首页
	h.fake.SetGlobalMeta(marks.NSFWMangaKey(apitest.UserID, 1), "1")
	h.connect()
	h.until("封面和隐私标记", func() bool {
		return h.homeLoaded() && h.a.marksReady(marks.NSFW) && h.a.mangaByID(1).image != nil
	})
	p := h.a.homePage
	hover, done := false, false
	const inset = 20
	view := func(c *ui.Context) {
		ui.Box(c).Fill().Background(c.Theme().Background).Children(func() {
			ui.Box(c).Absolute().Left(inset).Top(inset).Size(100, 90).Children(func() {
				unread := 1
				if done {
					unread = 0
				}
				h.a.weekStack(c, p, home.Lane{ID: home.LaneUpdates, Kind: home.Updates}, 0,
					[]home.Entry{{Manga: 1, Unread: unread}}, 0, false, hover)
			})
		})
	}
	tt := ui.NewTesterWith(view, 160, 120, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	var concealed *image.RGBA
	for _, step := range []struct {
		name string
		show bool
		read bool
	}{
		{"隐私模糊", false, false},
		{"悬停看清", true, false},
		{"已读蒙层", true, true},
		{"离开后恢复模糊", false, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			hover, done = step.show, step.read
			tt.Advance(time.Second)
			tt.Frame()
			img := tt.Image()
			base := img.RGBAAt(0, 0)
			for y := range 120 {
				for x := range 160 {
					outside := x < inset-1 || x > inset+weekCoverW || y < inset-1 || y > inset+weekCoverH
					corner := (x == inset || x == inset+weekCoverW-1) && (y == inset || y == inset+weekCoverH-1)
					if (outside || corner) && img.RGBAAt(x, y) != base {
						t.Fatalf("封面溢出或圆角被填满，位置 (%d,%d)", x, y)
					}
				}
			}
			if concealed == nil {
				concealed = image.NewRGBA(img.Bounds())
				copy(concealed.Pix, img.Pix)
			} else if step.show && !step.read {
				changed := 0
				for y := inset + 5; y < inset+weekCoverH-5; y++ {
					for x := inset + 5; x < inset+weekCoverW-5; x++ {
						if img.RGBAAt(x, y) != concealed.RGBAAt(x, y) {
							changed++
						}
					}
				}
				if changed < 100 {
					t.Fatal("悬停后没有从模糊封面恢复清楚图像")
				}
			} else if !step.show && !step.read && !bytes.Equal(img.Pix, concealed.Pix) {
				t.Fatal("离开后没有恢复原来的隐私模糊画面")
			}
		})
	}
}
