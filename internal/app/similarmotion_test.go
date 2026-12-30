package app

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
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
	s := newSimilarHarness(t, 1200, 800)
	s.motionOn()
	s.click(zh.SimilarEntryAria())
	frames, n := t.TempDir(), 0
	record := func(count int) {
		for range count {
			s.tt.Frame()
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), s.tt.Image())
			n++
		}
	}
	s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
	record(12)
	s.drain("covers", func() bool {
		for _, c := range s.a.similarInfo.covers.byURL {
			if c.image == nil {
				return false
			}
		}
		return true
	})
	record(25)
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
