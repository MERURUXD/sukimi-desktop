package app

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func offlineWorkFixture(tb testing.TB, n int) (*app, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	now := time.Date(2026, 12, 31, 23, 59, 55, 0, time.UTC)
	st, err := offline.Open(tb.TempDir(), testSyncOwner(), "https://example.invalid")
	if err != nil {
		tb.Fatal(err)
	}
	m := offline.Manga{ID: 1, Title: "星河", Author: "远山"}
	for i := range n {
		m.Chapters = append(m.Chapters, offline.Chapter{ID: i + 1, Order: i + 1, Name: fmt.Sprintf("第 %d 话", i+1), Uploaded: now.Unix()})
	}
	if err := st.PutManga(m, now.Unix()); err != nil {
		tb.Fatal(err)
	}
	for _, c := range m.Chapters {
		writeTestChapter(tb, st, m.ID, c.ID)
	}
	a := &app{cfg: &config{}, screen: screenOffline, reduceMotion: true, off: &offlineState{store: st}}
	a.off.open = a.storedDetail(&manga{id: m.ID, title: m.Title})
	tt := newTesterAt(a.view, now)
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	return a, tt
}

func TestOfflineWorkCoverRefresh(t *testing.T) {
	a, tt := offlineWorkFixture(t, 3)
	d := a.off.open
	label := func(want int) string {
		i, action := a.offlineNext(d)
		if i != want {
			t.Fatalf("next chapter index = %d, want %d", i, want)
		}
		return zh.OfflineReadAction(detailReadLabel(zh, action), d.chapters[i].name)
	}
	read := label(0)
	if err := tt.Focus(read); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	made := tt.Stats().Made
	touchCovers()
	tt.Frame()
	if n := tt.Stats().Made - made; n != 0 || !tt.Focused(read) {
		t.Errorf("unrelated cover created %d nodes, read button focused: %t", n, tt.Focused(read))
	}
	before := tt.Image()
	d.m.image = makeSyntheticThumbBitmap(3)
	touchCovers()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(zh.OfflineCoverLabel(d.m.title)); !ok || changedPixels(before, tt.Image()) < 100 {
		t.Error("the work cover did not repaint")
	}
	before = tt.Image()
	d.m.hue, d.m.sat, d.m.tinted = 10, .8, true
	touchCovers()
	tt.Frame()
	tt.Frame()
	if changedPixels(before, tt.Image()) < 100 || !tt.Focused(read) {
		t.Error("the read button should keep focus and pick up the cover color")
	}
	d.chapters[0].read = true
	touch()
	tt.Frame()
	if _, ok := tt.Find(label(1)); !ok || !tt.HasText(zh.OfflineChapterStatus(d.chapters[0].name, zh.OfflineRead())) {
		t.Fatalf("progress did not update: %q", tt.Texts())
	}
	uploaded := d.chapters[0].uploaded
	if !tt.HasText(chapterDate(zh, uploaded, testerNow(tt))) {
		t.Fatal("missing initial upload date")
	}
	tt.Advance(6 * time.Second)
	tt.Frame()
	if year := testerNow(tt).Year(); year != 2027 || !tt.HasText(chapterDate(zh, uploaded, testerNow(tt))) {
		t.Fatalf("chapter dates after new year: %q", tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Downloaded chapters") {
		t.Fatalf("locale change did not update the work: %q", tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func TestOfflineReadButtonFollowsCover(t *testing.T) {
	a, tt := offlineWorkFixture(t, 2)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, ReduceTransparency: true, TextScale: 1})
	d := a.off.open
	i, action := a.offlineNext(d)
	if i < 0 {
		t.Fatal("no readable chapter")
	}
	label := zh.OfflineReadAction(detailReadLabel(zh, action), d.chapters[i].name)
	// Sample the solid background above the text, away from the rounded edge.
	states := func() [3]color.RGBA {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		sample := func() color.RGBA {
			tt.Advance(300 * time.Millisecond)
			return tt.Image().RGBAAt(int(r.Center().X), int(r.Y+6))
		}
		tt.MoveTo(ui.Point{})
		idle := sample()
		tt.MoveTo(r.Center())
		hover := sample()
		tt.PressButton(r.Center(), 0, 1)
		press := sample()
		tt.ReleaseButton(ui.Point{}, 0)
		return [3]color.RGBA{idle, hover, press}
	}
	initial := states()
	d.m.hue, d.m.sat, d.m.tinted = 10, .8, true
	touchCovers()
	tt.Frame()
	after := states()
	touch()
	tt.Frame()
	fresh := states()
	for i := range fresh {
		if after[i] == initial[i] || after[i] != fresh[i] {
			t.Errorf("state %d: initial %v, after cover %v, remounted %v", i, initial[i], after[i], fresh[i])
		}
	}
	checkReactiveInvariants(t, tt)
}

func TestOfflineReadButtonHoldsPressAcrossCover(t *testing.T) {
	for _, key := range []bool{false, true} {
		for _, tint := range []bool{false, true} {
			t.Run(fmt.Sprintf("keyboard=%t/tint=%t", key, tint), func(t *testing.T) {
				a, tt := offlineWorkFixture(t, 2)
				// Observe the open action through its guard, without starting the reader.
				a.shell.locale = func() string { return "zh-Hans" }
				a.libraryWriting = true
				d := a.off.open
				i, action := a.offlineNext(d)
				if i < 0 {
					t.Fatal("no readable chapter")
				}
				label := zh.OfflineReadAction(detailReadLabel(zh, action), d.chapters[i].name)
				r, ok := tt.Find(label)
				if !ok {
					t.Fatal("no read button")
				}
				if key {
					if err := tt.Focus(label); err != nil {
						t.Fatal(err)
					}
					tt.KeyPress(0, ui.KeySpace)
				} else {
					tt.MoveTo(r.Center())
					tt.PressButton(r.Center(), 0, 1)
				}
				if tint {
					d.m.hue, d.m.sat, d.m.tinted = 10, .8, true
					touchCovers()
				}
				tt.Frame()
				if tt.HasText(zh.ReaderLibraryUpdating()) {
					t.Fatal("read activated before release")
				}
				if key {
					tt.KeyRelease(0, ui.KeySpace)
				} else {
					tt.ReleaseButton(r.Center(), 0)
				}
				tt.Advance(300 * time.Millisecond)
				if !tt.HasText(zh.ReaderLibraryUpdating()) {
					t.Errorf("release did not reach the read action")
				}
			})
		}
	}
}

func TestOfflineShelfSummaryRefresh(t *testing.T) {
	resetEpoch()
	// Mount just the offline page. The app shell has unrelated watches
	// that allocate on every notification in a race build.
	a := &app{
		cfg: &config{}, screen: screenOffline, server: "https://offline-demo.example", reduceMotion: true,
		off: &offlineState{shelf: []offlineWork{
			{m: &manga{id: 1, title: "星河"}, saved: 1},
			{m: &manga{id: 2, title: "远山"}, saved: 2},
		}},
	}
	tt := newTester(a.offlineView)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	check := func(m locales.Messages, saved int) {
		t.Helper()
		if want := m.OfflineShelfSummary(serverHost(m, a.server), 2, saved); !tt.HasText(want) {
			t.Fatalf("missing shelf summary %q in %q", want, tt.Texts())
		}
	}
	check(zh, 3)
	// With unchanged totals, a content tick should not reformat the summary.
	frame := func(notify func()) float64 {
		return testing.AllocsPerRun(12, func() {
			notify()
			tt.Frame()
		})
	}
	idle := frame(func() {})
	if extra := frame(touchCovers) - idle; extra > 4 {
		t.Errorf("cover-only update cost %.0f extra allocations per frame", extra)
	}
	if extra := frame(touch) - idle; extra > 4 {
		t.Errorf("unchanged shelf summary cost %.0f extra allocations per frame", extra)
	}
	a.off.shelf[0].saved = 5
	touch()
	tt.Frame()
	check(zh, 7)
	if _, ok := tt.Find(zh.OfflineWorkLabel(a.off.shelf[0].m.title, 5)); !ok {
		t.Error("changing the saved count did not refresh the tile")
	}
	a.server = "https://other.example.invalid"
	touch()
	tt.Frame()
	check(zh, 7)
	tt.SetLocale("en")
	tt.Frame()
	check(locales.In("en"), 7)
	checkReactiveInvariants(t, tt)
}

func BenchmarkOfflineWorkCoverRefresh(b *testing.B) {
	_, tt := offlineWorkFixture(b, 100)
	tt.Advance(6 * time.Second) // Let the fixture's New Year refresh complete first.
	tt.Frame()
	b.ReportAllocs()
	for b.Loop() {
		touchCovers()
		tt.Frame()
	}
}
