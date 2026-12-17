package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 作品来源浮层与浏览卡标记按真实窗口出图，对照设计稿自查。设了 SUKIMI_WORK_SHOTS（输出目录）才跑；
// 数据全是虚构的。
func TestWorkSourcesShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_WORK_SHOTS")
	if dir == "" {
		t.Skip("Runs only when exporting work-source screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	away := ui.Point{X: 40, Y: 660} // 指针停在侧栏底下，不让哪一行显出悬停
	save := func(tt *ui.Tester, name string) {
		t.Helper()
		setForTest(t, &glassShaderOnCPU, true)
		tt.MoveTo(away)
		for range 3 {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		setForTest(t, &glassShaderOnCPU, false)
	}

	// 三个来源：首选齐全、读到第 26 话；连载版少 8 话、读到第 20 话；单行本只出到第 12 话、还没读过
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话 潮声", 1, 30), read: numbered("第%d话 潮声", 1, 26)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%03d話", 1, 22), read: numbered("第%03d話", 1, 20)},
		unifiedSource{source: "MangaHarbor", title: "Between Tides", chapters: numbered("Chapter %d", 1, 12)},
	))
	u.tt.Resize(1280, 820)
	u.settle()
	u.openSources()
	save(u.tt, "work-sources-light")
	u.tt.Resize(460, 760) // 窄窗口：浮层按窗口宽的 92% 收，两行小字都要放得下
	u.settle()
	save(u.tt, "work-sources-narrow")

	// 一个来源的章节没取到：不说谁少几话，那一行也不写进度
	p := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话 潮声", 1, 30), read: numbered("第%d话 潮声", 1, 18)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%03d話", 1, 22)},
		unifiedSource{source: "MangaHarbor", title: "Between Tides", chapters: numbered("Chapter %d", 1, 12)},
	), 2)
	p.tt.Resize(1280, 820)
	p.until("partial load", func() bool { return p.tt.HasText(zh.DetailSourcesLoaded(2, 3)) })
	p.openSources()
	save(p.tt, "work-sources-partial")

	// Component Lab 的样例：来源行的几种状态与浏览卡的标记
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 1280, 820)
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() {
		lab.darkInit, lab.dark = true, false
		lab.page = labCompose
	})()
	tt.Frame()
	labShot := func(title, name string) {
		t.Helper()
		for range 40 {
			r, ok := tt.Find(title)
			if !ok {
				t.Fatalf("Missing Lab sample %q", title)
			}
			if r.Y <= 130 {
				break
			}
			tt.Scroll(ui.Point{X: 700, Y: 400}, 0, min(r.Y-110, 600))
			tt.Frame()
		}
		save(tt, name)
	}
	labShot(zh.LabWorkSourcesMulti(), "lab-work-sources")
	labShot(zh.LabBrowseCardMarks(), "lab-browse-marks")
}
