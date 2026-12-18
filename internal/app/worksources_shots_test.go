package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Capture Work Sources and Browse card badges at real window sizes for design comparison. Run only when SUKIMI_WORK_SHOTS names an output directory.
// All data is fictional.
func TestWorkSourcesShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_WORK_SHOTS")
	if dir == "" {
		t.Skip("Runs only when exporting work-source screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	away := ui.Point{X: 40, Y: 660} // Keep the pointer below the sidebar so no row is hovered.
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

	// Three sources: preferred is complete and read through chapter 26; serialization lacks eight chapters and is read through 20; the collected edition reaches only chapter 12 and is unread.
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话 潮声", 1, 30), read: numbered("第%d话 潮声", 1, 26)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%03d話", 1, 22), read: numbered("第%03d話", 1, 20)},
		unifiedSource{source: "MangaHarbor", title: "Between Tides", chapters: numbered("Chapter %d", 1, 12)},
	))
	u.tt.Resize(1280, 820)
	u.settle()
	u.openSources()
	save(u.tt, "work-sources-light")
	u.tt.Resize(460, 760) // At narrow widths, the overlay shrinks to 92% of the window width. Both small-text lines must still fit.
	u.settle()
	save(u.tt, "work-sources-narrow")

	// If a source's chapters did not load, omit missing-chapter counts for all rows and reading progress for that source.
	p := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话 潮声", 1, 30), read: numbered("第%d话 潮声", 1, 18)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%03d話", 1, 22)},
		unifiedSource{source: "MangaHarbor", title: "Between Tides", chapters: numbered("Chapter %d", 1, 12)},
	), 2)
	p.tt.Resize(1280, 820)
	p.until("partial load", func() bool { return p.tt.HasText(zh.DetailSourcesLoaded(2, 3)) })
	p.openSources()
	save(p.tt, "work-sources-partial")

	// Component Lab examples cover source row states and Browse card badges.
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
