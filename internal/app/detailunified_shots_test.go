package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Capture the Details chapter list in real windows for design comparison. Requires SUKIMI_DETAIL_SHOTS; the data is fictional.
func TestDetailUnifiedShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting chapter list screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	shot := func(u *unifiedHarness, name string, setup func()) {
		t.Helper()
		for _, dark := range []bool{false, true} {
			u.tt.SetDark(dark)
			if setup != nil {
				setup()
			}
			for range 3 {
				u.tt.Advance(time.Second)
				u.tt.Frame()
			}
			mode := "light"
			if dark {
				mode = "dark"
			}
			f, err := os.Create(filepath.Join(dir, name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, u.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	titled := func(from, to int) []string {
		var out []string
		for n := from; n <= to; n++ {
			out = append(out, numbered("第%d话 ", n, n)[0]+labChapterTitles[(n-1)%len(labChapterTitles)])
		}
		return out
	}
	// Park the pointer below the sidebar so no row is hovered.
	away := ui.Point{X: 120, Y: 600}
	head := func(u *unifiedHarness) func() {
		return func() {
			act(func() { u.a.detail.list.jump(0, style.Start) })()
			u.tt.MoveTo(away)
			u.tt.Frame()
		}
	}

	parts := append(numbered("第%d話", 1, 26), "第27話（上）告别", "第27話（下）告别")
	parts = append(parts, numbered("第%d話", 28, 32)...)
	parts = append(parts, "番外 夏日祭")
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: titled(1, 30), read: titled(1, 26)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: parts, read: numbered("第%d話", 1, 20)},
		unifiedSource{source: "纸上书店", title: "潮汐之间 单行本", chapters: numbered("第%d卷", 1, 6), read: numbered("第%d卷", 1, 4)},
	))
	u.tt.Resize(1280, 1180)
	u.settle()
	shot(u, "unified-collapsed", head(u))
	act(func() {
		w := u.a.detail.work
		w.expanded = map[int]bool{u.line("30").key.id: true}
	})()
	shot(u, "unified-expanded", head(u))
	for _, l := range u.view().lines {
		if l.key.kind == lineConflict {
			k := u.view().index[l.key]
			shot(u, "conflict", func() {
				act(func() { u.a.detail.list.jump(k+2, style.Center) })()
				u.tt.MoveTo(away)
				u.tt.Frame()
			})
			break
		}
	}
	shot(u, "section", func() {
		k := u.view().index[lineKey{kind: lineSection, seq: 1}]
		act(func() { u.a.detail.list.jump(k+2, style.Center) })()
		u.tt.MoveTo(away)
		u.tt.Frame()
	})
	act(func() { u.a.detail.work.expanded = nil })()
	head(u)()
	u.settle()
	shot(u, "source-menu", func() {
		u.settle()
		if !u.tt.HasText(zh.DetailManageSources()) {
			u.click(zh.DetailSourcePicker(zh.DetailAllSources()))
		}
		u.until("source menu", func() bool { return u.tt.HasText(zh.DetailManageSources()) })
		u.tt.MoveTo(away)
	})

	p := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: titled(1, 10), read: titled(1, 6)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12)},
		unifiedSource{source: "MangaHarbor", title: "Between Tides", chapters: numbered("Chapter %d", 1, 12)},
	), 2)
	p.tt.Resize(1280, 1180)
	p.until("partial load", func() bool { return p.tt.HasText(zh.DetailMembersFailed(1)) })
	shot(p, "partial", head(p))

	single := append(titled(1, 8), "番外 夏日祭")
	single = append(single, titled(9, 12)...)
	single = append(single, "公式书 · 角色设定集")
	s := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: single, read: titled(1, 9)},
	))
	s.tt.Resize(1280, 1180)
	shot(s, "single", head(s))

	// Narrow 860x720 captures for zh-Hans and en, showing the wrapped chapter header and multi-source rows.
	u.tt.Resize(narrowestWindow, 720)
	for _, locale := range []string{"zh-Hans", "en"} {
		u.tt.SetLocale(locale)
		u.settle()
		shot(u, "narrow-860x720-"+locale, head(u))
	}
}
