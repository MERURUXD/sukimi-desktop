package main

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestHomeWeekCoverKeepsRoundedPrivacyBoundary(t *testing.T) {
	h := homeHarness(t)
	h.a.cfg.NSFWHide = "off" // 测的是模糊，作品得留在首页
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("封面和隐私标记", func() bool {
		return h.homeLoaded() && h.a.marksReady(marks.NSFW) && h.a.mangaByID(1).image != nil
	})
	p := h.a.homePage
	done := false
	const inset = 20
	coverH := (weekCoverW*4 + 2) / 3
	view := func(c *ui.Context) {
		ui.Box(c).Fill().Background(c.Theme().Background).Children(func() {
			ui.Row(c).Absolute().Left(inset).Top(inset).Size(weekCoverW, float32(coverH+48)).Children(func() {
				unread := 1
				if done {
					unread = 0
				}
				h.a.weekRailTile(c, p, &p.week, home.WeekEntry{
					Entry: home.Entry{Manga: 1, Chapter: "第 2 话", Chapters: 1, Unread: unread},
					Kind:  home.LaneUpdates,
				}, 0, weekCoverW, 1, weekMotion{}, weekColors(c.Theme()))
			})
		})
	}
	tt := ui.NewTesterWith(view, weekCoverW+2*inset, coverH+2*inset+60, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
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
			done = step.read
			if step.show {
				tt.Move(float32(inset+weekCoverW/2), float32(inset+coverH/2))
			} else {
				tt.Move(1, 1)
			}
			tt.Advance(time.Second)
			tt.Frame()
			img := tt.Image()
			base := img.RGBAAt(0, 0)
			for y := range inset + coverH {
				for x := range weekCoverW + 2*inset {
					if y < inset-6 || x < inset-6 || x > inset+weekCoverW+6 {
						if img.RGBAAt(x, y) != base && !step.show {
							t.Fatalf("封面溢出，位置 (%d,%d)", x, y)
						}
					}
				}
			}
			if !step.show {
				for _, corner := range [][2]int{{inset, inset}, {inset + weekCoverW - 1, inset}, {inset, inset + coverH - 1}, {inset + weekCoverW - 1, inset + coverH - 1}} {
					if img.RGBAAt(corner[0], corner[1]) != base {
						t.Fatalf("圆角被填满，位置 (%d,%d)", corner[0], corner[1])
					}
				}
			}
			if concealed == nil {
				concealed = image.NewRGBA(img.Bounds())
				copy(concealed.Pix, img.Pix)
			} else if step.show && !step.read {
				changed := 0
				for y := inset + 12; y < inset+coverH-12; y++ {
					for x := inset + 12; x < inset+weekCoverW-12; x++ {
						if img.RGBAAt(x, y) != concealed.RGBAAt(x, y) {
							changed++
						}
					}
				}
				if changed < 400 {
					t.Fatal("悬停后没有从模糊封面恢复清楚图像")
				}
			} else if !step.show && !step.read && !bytes.Equal(img.Pix, concealed.Pix) {
				t.Fatal("离开后没有恢复原来的隐私模糊画面")
			}
		})
	}
}
