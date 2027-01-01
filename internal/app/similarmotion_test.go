package app

import (
	"fmt"
	"image"
	"image/draw"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func (s *similarHarness) names() (out []string) {
	step := s.a.similar.step()
	shown, _ := similarFiltered(s.a.similarItems(step), step)
	for _, it := range shown {
		out = append(out, s.a.similarTitle("zh-Hans", it.media))
	}
	return out
}

func TestSimilarGlidesWithSidebar(t *testing.T) {
	s := newSimilarHarness(t, 1200, 1500)
	s.open()
	s.motionOn()
	names := s.names()[1:] // The preview repeats the first title.
	cols := func() int {
		return similarCols(1200, s.a.pageRoom(1200)+shelfRight-similarRoom(1200))
	}
	s.glideCheck("folding", names, cols, true)
	s.glideCheck("opening", names, cols, true)

	s.tt.Resize(1600, 1500)
	s.settle()
	cols = func() int {
		return similarCols(1600, s.a.pageRoom(1600)+shelfRight-similarRoom(1600))
	}
	if cols() == similarCols(1600, s.a.pageRoom(1600)+shelfRight-similarRoom(1600)+sideW-railW) {
		s.glideCheck("folding with the columns kept", names, cols, false)
	}
}

// Covers that stay after a filter glide to their new places.
func TestSimilarGlidesWithFilter(t *testing.T) {
	s := newSimilarHarness(t, 1280, 1500)
	s.open()
	s.motionOn()
	name := "玻璃森林"
	at := func() ui.Rect { r, _ := s.tt.Find(name); return r }
	from := at()
	act(func() { s.a.similar.step().shelf = similarNotInLibrary })()
	s.tt.Frame()
	s.tt.Frame()
	half := at()
	s.settle()
	to := at()
	if rectGap(from, to) < 40 {
		t.Fatalf("the filter did not move the cover: %+v", to)
	}
	if rectGap(half, from) >= rectGap(to, from) || rectGap(half, to) < 5 {
		t.Errorf("the cover jumped from %+v to %+v, at %+v on the way", from, to, half)
	}
}

func (s *similarHarness) libraryOf() map[int64]int {
	out := map[int64]int{}
	for _, it := range s.a.similarItems(s.a.similar.step()) {
		if it.lib != nil {
			out[it.media.ID] = it.lib.id
		}
	}
	return out
}

// Library entries are often named after another translation, so their bindings tell first.
func TestSimilarFindsLibraryByBinding(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	names := []string{"AniList", "MyAnimeList", "Bangumi"}
	var trackers []apitest.Tracker
	for i, name := range names {
		tracker := fakeTracker(i + 1)
		tracker.Name = name
		trackers = append(trackers, tracker)
	}
	s.fake.SetTrackers(trackers)
	track := func(id, tracker, manga int, remote, title string) apitest.Track {
		r := fakeTrack(id, tracker, manga)
		r.RemoteID, r.Title = remote, title
		return r
	}
	s.fake.SetTracks([]apitest.Track{
		track(11, 1, 3, "3", "Any"),          // AniList's own number.
		track(12, 2, 4, "105", "Any"),        // MyAnimeList's.
		track(13, 3, 5, "60", "Any"),         // Bangumi's.
		track(14, 3, 6, "999", "运送星星的船"),     // Only the title of the binding.
		track(15, 1, 2, "9", "Another work"), // The number is another site's.
	})
	s.ani.works = slices.Clone(fakeSimilarWorks)
	s.ani.works[4].mal = 105
	fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "夜更けの珈琲店") {
			_, _ = io.WriteString(w, `{"data":[`+subjectJSON(61, "夜更けの珈琲店", "")+`,`+subjectJSON(60, "夜更けの珈琲店", "")+`]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	})
	s.a.bangumiStore = nil
	act(func() { // Under names that no title of the works matches.
		all := slices.Clone(s.a.mangas)
		for id := len(all) + 1; id <= 6; id++ {
			all = append(all, &manga{id: id, title: "某部译名 " + strconv.Itoa(id)})
		}
		s.a.acceptLibrarySnapshot(all, s.a.categories, nil, 0, 0)
	})()
	s.open()
	s.settleBangumi()
	want := map[int64]int{2: 2, 3: 3, 5: 4, 6: 5, 7: 6, 9: 2}
	s.until("bindings", func() bool {
		got := s.libraryOf()
		for work, manga := range want {
			if got[work] != manga {
				return false
			}
		}
		return len(got) == len(want)
	})
}

// Correcting the work of an entry takes the mark off the work it was taken for, even when the title says otherwise.
func TestSimilarChoiceMovesLibraryMark(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	entry := s.a.mangaByID(2) // Carries the title of work 2.
	marked := func(work, manga int64) {
		t.Helper()
		if got := s.libraryOf(); got[2] != int(work) || got[3] != int(manga) {
			t.Errorf("works 2 and 3 are entries %d and %d, want %d and %d", got[2], got[3], work, manga)
		}
	}
	choose := func(id int64) {
		act(func() {
			s.a.fixSimilar(s.a.similar, &similarStep{m: entry}, s.a.similarStore().results[1].Recommendations[id-2])
		})()
		s.until("choice", func() bool { return s.a.similarStore().results[id] != nil })
	}
	marked(2, 0)
	act(func() { // Nor does a binding keep it.
		links := &s.a.similarStore().links
		links.of = map[int][]similarLink{2: {{siteKey(siteAniList, 5), ""}}}
		links.version++
	})()
	if s.libraryOf()[5] != 2 {
		t.Fatal("the binding does not count")
	}
	choose(3)
	marked(0, 2)
	if got := s.libraryOf()[5]; got != 0 {
		t.Errorf("work 5 is still entry %d by its binding", got)
	}
	choose(4)
	marked(0, 0)
	choose(2)
	marked(2, 0)

	// The other sources of the work follow it.
	act(func() {
		other := &manga{id: 40, title: entry.title}
		s.a.mangas = append(s.a.mangas, other)
		card := &manga{id: 2, work: &shelfWork{Work: backend.Work{ID: 1, PrimaryMangaID: 2, MangaIDs: []int{2, 40}}}}
		s.a.shelfWorks = map[int]*manga{2: card, 40: card}
		s.a.libraryRev++
	})()
	choose(3)
	marked(0, 2)
}

// A new binding to another work ends what the page found before, but not what the user chose.
func TestSimilarRebindingForgetsMatch(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	d := s.a.similarStore()
	origin := s.a.similar.origin.m.id
	trackers := []backend.Tracker{{ID: 1, Name: "AniList"}, {ID: 2, Name: "MyAnimeList"}}
	kept := func(tracker int, remote string) bool {
		act(func() {
			s.a.recheckSimilarMatch(origin, []backend.Track{{TrackerID: tracker, RemoteID: remote}}, trackers)
		})()
		_, ok := d.matched[origin]
		return ok
	}
	if !kept(1, "1") || !kept(2, "101") {
		t.Error("the same work was forgotten")
	}
	if kept(2, "102") {
		t.Error("the work stays after binding another one on MyAnimeList")
	}
	s.a.setSimilarMatch(origin, similarMatch{id: 1, sure: true})
	if kept(1, "3") {
		t.Error("the work stays after binding another one on AniList")
	}
	s.a.setSimilarMatch(origin, similarMatch{id: 1, sure: true, chosen: true})
	if !kept(1, "3") {
		t.Error("a binding overruled the user's choice")
	}
}

func TestSimilarFindsLibraryByAlias(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	media := &s.a.similarStore().results[1].Recommendations[1]
	if s.a.similarEntry(media) != nil {
		t.Fatal("the work is already marked")
	}
	s.a.similarStore().setSubject(s.a.similar, media.ID, similarSubject{aliases: []string{"虚构作品 3"}, ids: []int64{30}})
	if lib := s.a.similarEntry(media); lib == nil || lib.title != "虚构作品 3" {
		t.Errorf("the alias led to %+v", lib)
	}
}

func TestSimilarMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_SIMILAR_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_SIMILAR_VIDEO to record the page")
	}
	var s *similarHarness
	frames, n := t.TempDir(), 0
	record := func(count int) {
		for range count {
			s.tt.Frame()
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), s.tt.Image())
			n++
		}
	}
	page := func(count int) func(*similarHarness) {
		return func(h *similarHarness) { s = h; record(count) }
	}
	s, arrive := similarArriving(t, page(20), page(20))
	record(25)
	for _, step := range arrive {
		step.do()
		record(35)
	}
	for range 2 { // Folded, then open again.
		s.tt.Key(ui.Ctrl, ui.KeyB)
		record(55)
	}
	set := func(count int, fn func()) { act(fn)(); record(count) }
	step := s.a.similar.step()
	set(35, func() { step.shelf = similarNotInLibrary })
	set(35, func() { step.shelf = similarAll })
	set(30, func() { step.sel = 3 })
	set(12, func() { s.a.hopSimilar(s.a.similar, *similarByID(s, 3)) })
	s.until("the next recommendations", func() bool { return s.a.similar.step().state.loaded })
	record(45)
	set(20, s.a.similarBack)
	set(40, s.a.similarBack)
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", filepath.Join(dir, "similar-motion.mp4"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
}

func similarByID(s *similarHarness, id int64) *anilist.Media {
	for _, it := range s.a.similarItems(s.a.similar.step()) {
		if it.media.ID == id {
			return it.media
		}
	}
	s.t.Fatalf("work %d is not listed", id)
	return nil
}

type arrival struct {
	name string
	at   func() ui.Rect
	do   func()
}

// similarArriving opens the page with nothing but AniList's answer, and returns what comes in after it.
func similarArriving(t *testing.T, beforeOpen, opened func(*similarHarness)) (*similarHarness, []arrival) {
	s := newSimilarHarness(t, 1200, 800)
	hold := make(chan struct{})
	s.hold.Store(&hold)
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	s.ani.works = slices.Clone(fakeSimilarWorks)
	s.ani.works[2].chinese = ""
	s.motionOn()
	s.settle()
	if beforeOpen != nil {
		beforeOpen(s)
	}
	s.click(zh.SimilarEntryAria())
	if opened != nil {
		opened(s)
	}
	s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
	card := func() ui.Rect {
		for _, name := range []string{"灯台守の手紙", "灯塔守的信"} {
			if r, ok := s.tt.Find(name); ok {
				return r
			}
		}
		t.Fatal("the work does not show")
		return ui.Rect{}
	}
	part := func(x, y, w, h float32) func() ui.Rect {
		return func() ui.Rect { r := card(); return ui.Rect{X: r.X + x, Y: r.Y + y, W: w, H: h} }
	}
	return s, []arrival{
		{"cover", part(8, 40, 160, 180), func() {
			release()
			s.drain("covers", func() bool {
				for _, c := range s.a.similarInfo.covers.byURL {
					if c.image == nil {
						return false
					}
				}
				return true
			})
		}},
		{"title", part(0, 258, 160, 26), act(func() {
			s.a.similarStore().setSubject(s.a.similar, 3, similarSubject{name: "灯塔守的信", ids: []int64{30}})
		})},
		{"mark", part(4, 4, 90, 32), act(func() {
			all := append(slices.Clone(s.a.mangas), &manga{id: 903, title: "灯塔守的信"})
			s.a.acceptLibrarySnapshot(all, s.a.categories, nil, 0, 0)
		})},
	}
}

// Covers, Chinese titles and library marks come in one after another. Each passes through states between before and after.
func TestSimilarArrivalsFade(t *testing.T) {
	s, arrive := similarArriving(t, nil, nil)
	s.settle()
	look := func(r ui.Rect) *image.RGBA {
		full := s.tt.Image()
		k := float32(full.Bounds().Dx()) / 1200
		out := image.NewRGBA(image.Rect(0, 0, int(r.W*k), int(r.H*k)))
		draw.Draw(out, out.Bounds(), full, image.Pt(int(r.X*k), int(r.Y*k)), draw.Src)
		return out
	}
	far := func(a, b *image.RGBA) (sum int) {
		for i := range a.Pix {
			sum += max(int(a.Pix[i])-int(b.Pix[i]), int(b.Pix[i])-int(a.Pix[i]))
		}
		return sum
	}
	for _, step := range arrive {
		at := step.at()
		before := look(at)
		step.do()
		s.tt.Frame()
		s.tt.Frame()
		s.tt.Frame()
		half := look(at)
		s.settle()
		after := look(at)
		whole := far(before, after)
		if whole == 0 {
			t.Fatalf("%s: nothing changed", step.name)
		}
		if far(half, before) == 0 || far(half, after) < whole/20 {
			t.Errorf("%s: jumped; %d from before and %d from after of %d on the way", step.name, far(half, before), far(half, after), whole)
		}
	}
}

// The page comes in from the right of its detail, and the detail from the left on the way back. A work opened on the page
// returns to it at once.
func TestSimilarEntersAsDrill(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	act(s.a.similarBack)()
	s.settle()
	s.motionOn()
	x := func(name string) float32 {
		r, ok := s.tt.Find(name)
		if !ok {
			t.Fatalf("%q does not show", name)
		}
		return r.X
	}
	way := func(what, name string, from float32, do func()) {
		t.Helper()
		act(do)()
		s.tt.Frame()
		s.tt.Frame()
		start := x(name)
		s.settle()
		if off := start - x(name); from == 0 && off != 0 || from != 0 && (off*from <= 0 || off/from > 1) {
			t.Errorf("%s: started %v from its place, want towards %v", what, off, from)
		}
	}
	origin := s.a.detail
	way("opening", zh.SimilarTitle(), sideSlideOffset, func() { s.a.openSimilar(origin) })
	way("back", zh.SimilarEntryAria(), -sideSlideOffset, s.a.similarBack)
	way("opening again", zh.SimilarTitle(), sideSlideOffset, func() { s.a.openSimilar(origin) })
	lib := s.a.similarItems(s.a.similar.step())[0].lib
	act(func() { s.a.openDetailFrom(lib, sectionSimilar) })()
	s.settle()
	way("back from a work", zh.SimilarTitle(), 0, s.a.closeDetail)
}
