package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/egoist/mygo/ui"
)

// routePages is the number of synthetic pages in each chapter.
const routePages = 3

// servePages supplies synthetic pages for the real Shiki test server, which has no source plugins. Each chapter has routePages images with its own base color.
func servePages(w http.ResponseWriter, r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/chapters/")
	if !ok || r.Method != http.MethodGet {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "pages" {
		return false
	}
	ch, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	if len(parts) == 2 {
		var items []string
		for n := range routePages {
			items = append(items, fmt.Sprintf(`{"index":%d,"url":"/api/v1/chapters/%d/pages/%d"}`, n, ch, n))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
		return true
	}
	n, _ := strconv.Atoi(parts[2])
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(fakePage(ch, n))
	return true
}

// serveSourcesAvailable makes sources imported from the fixture backup appear available, as they would be with their plugins installed.
func serveSourcesAvailable(w http.ResponseWriter, r *http.Request, inner http.Handler) {
	rec := httptest.NewRecorder()
	inner.ServeHTTP(rec, r)
	var srcs []api.Source
	if err := json.Unmarshal(rec.Body.Bytes(), &srcs); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for i := range srcs {
		srcs[i].Available = true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(srcs)
}

var fakePages sync.Map

// fakePage generates a portrait image whose base color varies by chapter and whose shading varies by page.
func fakePage(ch, n int) []byte {
	key := [2]int{ch, n}
	if b, ok := fakePages.Load(key); ok {
		return b.([]byte)
	}
	const w, h = 300, 430
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	base := color.RGBA{uint8(120 + ch*37%120), uint8(110 + ch*53%110), uint8(130 + ch*71%100), 255}
	for y := range h {
		shade := 1 - 0.25*float64(y)/h - 0.08*float64(n)
		for x := range w {
			c := base
			c.R, c.G, c.B = uint8(float64(c.R)*shade), uint8(float64(c.G)*shade), uint8(float64(c.B)*shade)
			if (x/24+y/24)%2 == 0 {
				c.R, c.G, c.B = c.R-c.R/12, c.G-c.G/12, c.B-c.B/12
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	fakePages.Store(key, buf.Bytes())
	return buf.Bytes()
}

// readAt opens the named chapter in source k of the unified work.
func (u *unifiedHarness) readAt(k int, name string) {
	u.t.Helper()
	md := u.a.detail.member(u.ids[k])
	i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
	if i < 0 {
		u.t.Fatalf("Source %d has no %s", k, name)
	}
	act(func() { u.a.openChapter(md, i, "") })()
	u.until("open "+name, func() bool { return u.reading(k, name, 1) })
}

// reading checks source k, chapter name, and the one-based page once the reader's page-list requests have settled.
func (u *unifiedHarness) reading(k int, name string, page int) bool {
	r := u.a.reader
	if r == nil || len(r.pages) == 0 || u.a.screen != screenReader {
		return false
	}
	s, p := r.here(), r.pages[r.index]
	return s.d.m.id == u.ids[k] && s.chapter().name == name && p.num+1 == page && len(r.fetching) == 0
}

// readThrough advances from the first page of the current chapter through its final page, then one step past it.
func (u *unifiedHarness) readThrough() {
	for range routePages {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
}

func (u *unifiedHarness) state(k int, name string) (read bool, lastPage int, readAt bool) {
	u.t.Helper()
	d, err := u.s.Admin().Manga(u.t.Context(), int64(u.ids[k]))
	if err != nil {
		u.t.Fatal(err)
	}
	for _, ch := range d.Chapters {
		if ch.Name == name {
			return ch.State.Read, ch.State.LastPage, ch.State.LastReadAt != nil
		}
	}
	u.t.Fatalf("source %d does not have %s", k, name)
	return
}

func (u *unifiedHarness) flushed() bool { return !u.a.progress().Pending() }

func routeHarness(t *testing.T, srcs ...unifiedSource) *unifiedHarness {
	t.Helper()
	u := newUnifiedHarness(t, unifiedBook(srcs...))
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	return u
}

var (
	bamboo = func(chapters ...string) unifiedSource {
		return unifiedSource{source: "竹林书屋", title: "潮汐", chapters: chapters}
	}
	paper = func(chapters ...string) unifiedSource {
		return unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: chapters}
	}
)

// A has Chapters 1–10 and B has Chapters 1–30. Finishing A's Chapter 10 continues to B's Chapter 11 and reports the source switch.
// Going back follows the route to A's Chapter 10, not B's. Progress goes only to the version actually read.
func TestReaderRouteSwitchesSourceWithNotice(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	if !u.tt.HasText(zh.ReaderRouteMenu()) {
		t.Fatal("Top bar for a multi-source work should have a route correction menu button")
	}
	u.readThrough()
	u.until("switch to B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 1) })
	u.until("top bar reports the switch to B", func() bool { return u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) })

	u.tt.Key(0, ui.KeyPageDown)
	u.until("next page saves progress at page 2 of B's Chapter 11", func() bool {
		_, last, _ := u.state(1, "第 11 话")
		return u.flushed() && last == 1
	})
	if read, _, _ := u.state(0, "第10话"); !read {
		t.Error("Finished Chapter 10 from A should be marked read")
	}
	if read, last, at := u.state(1, "第 10 话"); read || last != 0 || at {
		t.Errorf("Untouched Chapter 10 from B had progress written: read=%v, page %d, has reading time=%v", read, last, at)
	}

	u.click(zh.ReaderPreviousChapter())
	u.until("Previous Chapter returns along the route to A's Chapter 10", func() bool { return u.reading(0, "第10话", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("Next Chapter returns to B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 2) })
}

// A is missing Chapter 11. Reliable boundaries allow filling that gap from B, then returning to A.
func TestReaderRouteFillsGapThenReturns(t *testing.T) {
	a := append(numbered("第%d话", 1, 10), numbered("第%d话", 12, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("Chapter 11 filled in from B", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	u.readThrough()
	u.until("return to A's Chapter 12 after filling the gap", func() bool {
		return u.reading(0, "第12话", 1) && u.tt.HasText(zh.ReaderRouteReturned("竹林书屋"))
	})
}

// A whole chapter that overlaps a split chapter in another source is a conflict. After A's Chapter 27, offer B's two parts and A's Chapter 28.
func TestReaderRouteConflictAsks(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.readAt(0, "第27话")
	u.readThrough()
	u.until("stop and ask", func() bool {
		return u.tt.HasText(zh.ReaderRouteAskTitle()) && u.tt.HasText(zh.ReaderRouteAskConflict())
	})
	for _, row := range []string{"第27话上 · 灯塔文库", "第27话下 · 灯塔文库", "第28话 · 竹林书屋"} {
		if !u.tt.HasText(row) {
			if _, ok := u.tt.Find(row); !ok {
				t.Fatalf("Candidate list is missing %s: %q", row, u.tt.Texts())
			}
		}
	}
	if !u.reading(0, "第27话", routePages) {
		t.Fatal("Chapter should not change while the prompt is open")
	}
	u.click("第28话 · 竹林书屋")
	u.until("Chapter 28 selected", func() bool { return u.reading(0, "第28话", 1) && u.a.reader.ask == nil })
}

// Extras unique to another source are only suggested. Open the extras list and select one to start reading it.
func TestReaderRouteSpecialElsewhereIsOnlyAHint(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "番外 夏日祭", "第 3 话"))
	u.readAt(0, "第2话")
	u.readThrough()
	u.until("reading continues with A's Chapter 3 and a hint about extras on other sources", func() bool {
		return u.reading(0, "第3话", 1) && u.tt.HasText(zh.ReaderRouteExtras())
	})
	if u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) {
		t.Fatal("No source changed, so the UI should not report a switch to B")
	}
	u.click(zh.ReaderRouteExtrasOpen())
	u.until("bonus chapters listed", func() bool {
		return u.tt.HasText(zh.ReaderRouteExtrasTitle()) && u.tt.HasText(zh.ReaderRouteExtrasNote())
	})
	u.click("番外 夏日祭 · 纸上书店")
	u.until("read a bonus chapter", func() bool { return u.reading(1, "番外 夏日祭", 1) })
	// The extra precedes Chapter 3. Looking back just after opening Chapter 3 does not finish it, and finishing the extra returns to Chapter 3.
	u.until("write completion", u.flushed)
	if read, last, _ := u.state(0, "第3话"); read || last != 0 {
		t.Errorf("Looking back at an extra marked A's Chapter 3 as completed: read=%v, page %d", read, last)
	}
	u.readThrough()
	u.until("return to A's Chapter 3 after finishing the extra", func() bool { return u.reading(0, "第3话", 1) })
}

// Route corrections can switch versions (at that version's own progress), return before a source switch, or skip a duplicate without writing progress or marking it read.
func TestReaderRouteCorrections(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	openMenu := func() {
		u.t.Helper()
		u.tt.Advance(time.Second)
		u.click(zh.ReaderRouteMenu())
		u.until("correction menu", func() bool { return u.tt.HasText(zh.ReaderRoutePick()) })
	}

	u.readAt(0, "第5话")
	openMenu()
	u.click(zh.ReaderRouteSwitchVersion())
	u.until("alternative version listed", func() bool { return u.tt.HasText(zh.ReaderRouteVersionsNote()) })
	u.click("第 5 话 · 纸上书店")
	u.until("switch to B's Chapter 5", func() bool { return u.reading(1, "第 5 话", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("continue following B after switching versions", func() bool { return u.reading(1, "第 6 话", 1) })

	u.readAt(0, "第10话")
	u.readThrough()
	u.until("switch to B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 1) })
	openMenu()
	u.click(zh.ReaderRouteBack())
	u.until("return to A's Chapter 10 from before the source switch", func() bool { return u.reading(0, "第10话", 1) })

	u.click(zh.ReaderNextChapter())
	u.until("B's Chapter 11 again", func() bool { return u.reading(1, "第 11 话", 1) })
	openMenu()
	u.click(zh.ReaderRouteSkip())
	u.until("skip B's Chapter 11 and read Chapter 12", func() bool { return u.reading(1, "第 12 话", 1) })
	u.until("write completion", u.flushed)
	if read, last, at := u.state(1, "第 11 话"); read || last != 0 || at {
		t.Errorf("Skipped chapter had progress written: read=%v, page %d, has reading time=%v", read, last, at)
	}
	u.click(zh.ReaderPreviousChapter())
	u.until("skipped chapter still on the route and reachable by going back", func() bool { return u.reading(1, "第 11 话", 1) })
}

// Skipping a duplicate within the debounce window after reaching its last page must still drop the pending finished write and leave the chapter unread.
func TestReaderRouteSkipDuplicateOnLastPageBeforeDelay(t *testing.T) {
	prevDelay := progressDelay
	progressDelay = time.Hour
	t.Cleanup(func() { progressDelay = prevDelay })

	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("switch to B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 1) })
	u.a.progress().Flush()
	u.until("chapter 10 write completed", u.flushed)

	for range routePages - 1 {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("last page of B's Chapter 11 with pending read write", func() bool {
		return u.reading(1, "第 11 话", routePages) && u.a.progress().Pending()
	})

	u.tt.Advance(time.Second)
	u.click(zh.ReaderRouteMenu())
	u.until("correction menu", func() bool { return u.tt.HasText(zh.ReaderRouteSkip()) })
	u.click(zh.ReaderRouteSkip())
	u.until("skip B's Chapter 11 and read Chapter 12", func() bool { return u.reading(1, "第 12 话", 1) })

	if u.a.progress().Pending() {
		t.Error("Pending progress write remained after skipDuplicate")
	}
	u.a.progress().Flush()
	u.until("write completion", u.flushed)
	if read, last, at := u.state(1, "第 11 话"); read || last != 0 || at {
		t.Errorf("Skipped chapter had progress written after reaching last page: read=%v, page %d, has reading time=%v", read, last, at)
	}
}

// A missing source list does not block the next chapter from the same source, but it prevents confirming that the current chapter is the last.
func TestReaderRoutePartialDoesNotGuess(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(0, "第9话")
	u.readThrough()
	u.until("continue reading Chapter 10 from the same source", func() bool { return u.reading(0, "第10话", 1) })
	u.readThrough()
	u.until("unconfirmed result notice", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) })
	if u.a.reader.end != nil || u.tt.HasText(zh.ReaderLastChapter()) || !u.reading(0, "第10话", routePages) {
		t.Fatal("If a source could not be fetched, the reader should not announce the final chapter or switch chapters")
	}
}

// A single-source work continues in source order without a route correction menu or a source-switch notice.
func TestReaderRouteSingleSourceUnchanged(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "番外 夏日祭", "第2话"))
	u.readAt(0, "第1话")
	if u.a.reader.rt != nil || u.tt.HasText(zh.ReaderRouteMenu()) {
		t.Fatal("Single-source work should not have a session route or route correction menu")
	}
	u.readThrough()
	u.until("extra opens in source order", func() bool { return u.reading(0, "番外 夏日祭", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("chapter 2", func() bool { return u.reading(0, "第2话", 1) })
	u.readThrough()
	u.until("completion screen after finishing the final chapter", func() bool { return u.a.reader.end != nil && u.tt.HasText(zh.ReaderEndLast()) })
}

// In strip mode, prefetch appends B's Chapter 11 after A's Chapter 10 without a notice. Scrolling into it is when the source actually changes.
func TestReaderRouteStripEntersOnRead(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	r := u.a.reader
	u.until("B's Chapter 11 prefetched and appended", func() bool {
		return len(r.path) == 2 && r.path[1].d.m.id == u.ids[1] && r.path[1].chapter().name == "第 11 话"
	})
	if u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) {
		t.Fatal("Source switch was reported while still reading A's Chapter 10")
	}
	for range routePages {
		u.tt.Key(0, ui.KeyDown)
		u.tt.Frame()
	}
	u.until("source switch notice appears after scrolling into B's Chapter 11", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteSwitched("纸上书店"))
	})
}

// Choosing a later version in a conflict does not finish the unread chapter: from A's Chapter 27 page 1 to the second part of B's Chapter 27.
func TestReaderRouteSwitchVersionLeavesUnfinished(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.readAt(0, "第27话")
	u.tt.Advance(time.Second)
	u.click(zh.ReaderRouteMenu())
	u.until("correction menu", func() bool { return u.tt.HasText(zh.ReaderRouteSwitchVersion()) })
	u.click(zh.ReaderRouteSwitchVersion())
	u.until("other versions listed", func() bool { return u.tt.HasText(zh.ReaderRouteVersionsNote()) })
	u.click("第27话下 · 灯塔文库")
	u.until("switch to B's Chapter 27, second part", func() bool { return u.reading(1, "第27话下", 1) })
	u.until("write completion", u.flushed)
	if read, last, _ := u.state(0, "第27话"); read || last != 0 {
		t.Errorf("Switching versions marked A's Chapter 27 as finished: read=%v, page %d", read, last)
	}
}

// A's Chapter 12 was prefetched in source order before a route existed. When the route is learned, invalidate that unread prefetch,
// so finishing Chapter 10 leads to B's Chapter 11 instead of silently skipping it.
func TestReaderRouteRevalidatesPrefetch(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 10), "第12话")...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	r := u.a.reader
	md := u.a.detail.member(u.ids[0])
	i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == "第12话" })
	act(func() {
		r.rt = nil // Simulate opening before source membership is known, when prefetch follows source order.
		u.a.fetchChapter(r, step{d: md, id: md.chapters[i].id}, joinAppend)
	})()
	u.until("Chapter 12 prefetched and appended in source order", func() bool { return len(r.fetching) == 0 && len(r.path) == 2 })
	act(u.a.readerMoved)() // Simulate the reader callback after member lists arrive and the route can be built.
	if r.rt == nil || len(r.path) != 1 {
		t.Fatalf("Enabling the route should invalidate prefetched Chapter 12: route=%v, %d appended chapters", r.rt != nil, len(r.path))
	}
	u.readThrough()
	u.until("fill the gap with B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 1) })
}

// If work membership is learned after opening, build the route before handling Next chapter, even before the first page turn.
// A is missing Chapter 11, so choose B's Chapter 11 rather than A's Chapter 12.
func TestReaderRouteStartsBeforeStepping(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 10), "第12话")...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	act(func() { u.a.reader.rt = nil })() // Simulate opening before work membership was known.
	u.click(zh.ReaderNextChapter())
	u.until("switch to B's Chapter 11", func() bool { return u.reading(1, "第 11 话", 1) })
}

// A multi-source chapter opened directly (Home, History, Updates, or Downloads) owns a work detail and loads member lists without opening a detail screen.
// It can still continue from A's Chapter 10 to B's Chapter 11. Discard the reader-owned detail on close.
func TestReaderRouteWithoutDetail(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	d := u.a.detail
	id := d.chapters[slices.IndexFunc(d.chapters, func(c chapter) bool { return c.name == "第10话" })].id
	act(func() { u.a.closeDetail() })()
	u.settle()
	act(func() {
		u.a.readChapterByID(u.a.mangaRef(u.ids[0], "潮汐", ""), id, entryKey(entryHistory, id), func() {})
	})()
	u.until("A's Chapter 10 opens", func() bool { return u.reading(0, "第10话", 1) })
	if u.a.detail != nil {
		t.Fatal("The detail page should not open for this")
	}
	u.until("route correction menu shows the work's sources", func() bool { return u.tt.HasText(zh.ReaderRouteMenu()) })
	u.readThrough()
	u.until("switch to B's Chapter 11", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteSwitched("纸上书店"))
	})
	home := u.a.reader.home
	act(func() { u.a.leaveReader() })()
	if len(u.a.workHomes()) != 0 || home.work.ctx.Err() == nil {
		t.Fatal("Work details owned by the reader should be discarded when the reader closes")
	}
}

// homeRead builds a Home Continue reading card for source k, where last was finished and the server nominates next.
func (u *unifiedHarness) homeRead(k int, last, next string) homeRead {
	u.t.Helper()
	md := u.a.detail.member(u.ids[k])
	id := func(name string) int {
		i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
		if i < 0 {
			u.t.Fatalf("Source %d has no %s", k, name)
		}
		return md.chapters[i].id
	}
	var r homeRead
	r.Manga, r.title = u.ids[k], md.m.title
	r.Chapter = home.Chapter{ID: id(last), Name: last, Read: true}
	r.Target = home.Target{Chapter: home.Chapter{ID: id(next), Name: next}, Next: true}
	return r
}

// A has no Chapter 10, and the server suggests A's Chapter 11 after Chapter 9. Home resume uses the route and fills Chapter 10 from B.
// The top bar identifies B, and continuing returns to A's Chapter 11.
func TestHomeResumeFillsGap(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	u.until("library recognizes the work's multiple sources", func() bool { return u.a.multiWork(u.ids[0]) })
	p := &homePage{}
	act(func() { u.a.homeContinue(p, r) })()
	u.until("fill the gap with B's Chapter 10", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	if p.opening != 0 || u.a.resuming != nil {
		t.Fatal("After opening, the card should stop showing Opening and Continue Reading should close")
	}
	u.readThrough()
	u.until("return to A's Chapter 11 after filling the gap", func() bool { return u.reading(0, "第11话", 1) })
	u.click(zh.ReaderPreviousChapter())
	u.until("Previous Chapter returns along the route to B's Chapter 10", func() bool { return u.reading(1, "第 10 话", 1) })
}

// A's local snapshot ends at Chapter 9, but the server has Chapter 10. Home resume waits for the fresh A list before planning,
// and opens A's Chapter 10 instead of filling a gap that only exists in the snapshot.
func TestHomeResumeWaitsForFreshList(t *testing.T) {
	heavyTest(t)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	r := u.homeRead(0, "第9话", "第10话")
	u.useSnaps()
	act(func() {
		d := u.a.detail
		d.chapters = slices.DeleteFunc(slices.Clone(d.chapters), func(c chapter) bool { return c.name == "第10话" })
		u.a.closeDetail() // Closing details persists the deliberately stale chapter list.
	})()
	u.until("A's snapshot ends at Chapter 9", func() bool {
		snap, ok := loadDetailSnap(u.a.snaps, u.a.account, u.a.conn.Kind(), u.ids[0])
		return ok && len(snap.Chapters) == 9
	})
	u.until("library recognizes the work's multiple sources", func() bool { return u.a.multiWork(u.ids[0]) })
	u.mu.Lock()
	u.slow = map[int]time.Duration{u.ids[0]: 300 * time.Millisecond} // A's fresh list arrives after B's.
	u.mu.Unlock()
	act(func() { u.a.homeContinue(&homePage{}, r) })()
	u.until("read A's Chapter 10", func() bool { return u.reading(0, "第10话", 1) })
}

// B's list failed and A would skip from Chapter 9 to 11. Resume falls back to A's detail so the reader can choose, instead of guessing.
func TestHomeResumePartialDoesNotGuess(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := newUnifiedHarness(t, unifiedBook(bamboo(a...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	u.until("library recognizes the work's multiple sources", func() bool { return u.a.multiWork(u.ids[0]) })
	p := &homePage{}
	act(func() { u.a.homeContinue(p, r) })()
	u.until("return to details with an explanation", func() bool {
		d := u.a.detail
		return d != nil && d.m.id == u.ids[0] && u.tt.HasText(zh.WorkResumeUnsure())
	})
	if u.a.reader != nil || p.opening != 0 || u.a.resuming != nil {
		t.Fatal("Uncertain match should not open the reader; the card and Continue Reading panel should close")
	}
}

// For a single-source work, Home resume opens the server's next chapter without waiting for other sources.
func TestHomeResumeSingleSourceUnchanged(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)...))
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	act(func() { u.a.homeContinue(&homePage{}, r) })()
	u.until("A's Chapter 11 opens", func() bool { return u.reading(0, "第11话", 1) })
	if u.a.reader.rt != nil {
		t.Fatal("Single-source work should not have a session route")
	}
}

// From Details, Continue reading after A's Chapter 9 fills Chapter 10 from B rather than jumping to A's Chapter 11.
func TestDetailResumeFillsGap(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第9话")
	for range routePages - 1 {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("last page of A's Chapter 9 reached and completion saved", func() bool {
		read, _, _ := u.state(0, "第9话")
		return u.reading(0, "第9话", routePages) && u.flushed() && read
	})
	act(func() { u.a.leaveReader() })()
	u.settle()
	u.click(zh.CommonContinueReading())
	u.until("fill the gap with B's Chapter 10", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	if u.a.resuming != nil || u.a.detail.work.reading {
		t.Fatal("Continue Reading should close after the reader opens")
	}
}

// When source A only has Chapter 1 and it is finished, Continue reading crosses to source B's Chapter 2 instead of reopening A's Chapter 1.
func TestDetailResumeSingleChapterSourceCrossesToNext(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 1)...), paper(numbered("第 %d 话", 1, 3)...))
	u.readThroughOnly("第1话")
	u.click(zh.CommonContinueReading())
	u.until("cross to B's Chapter 2", func() bool {
		return u.reading(1, "第 2 话", 1)
	})
	if u.a.resuming != nil || u.a.detail.work.reading {
		t.Fatal("Continue Reading should close after crossing to the next chapter")
	}
}

// When all sources have reached the last chapter and all chapters are finished, Continue reading falls back to restarting Chapter 1 instead of showing WorkResumeUnsure.
func TestDetailResumeAllSourcesEndedRestarts(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
	var earlier []int
	for _, c := range u.a.detail.member(u.ids[0]).chapters {
		if c.name == "第1话" || c.name == "第2话" {
			earlier = append(earlier, c.id)
		}
	}
	if _, err := u.a.conn.MarkChapters(t.Context(), earlier, true); err != nil {
		t.Fatal(err)
	}
	u.readThroughOnly("第3话")
	u.click(zh.CommonContinueReading())
	u.until("fall back to A's Chapter 1", func() bool {
		return u.reading(0, "第1话", 1)
	})
	if u.tt.HasText(zh.WorkResumeUnsure()) {
		t.Fatal("All-sources-ended fallback should not show WorkResumeUnsure")
	}
	if u.a.resuming != nil || u.a.detail.work.reading {
		t.Fatal("Continue Reading should close after falling back to Chapter 1")
	}
}

// When all sources have reached the end and the fallback chapter is unreadable without an offline copy, prompt to choose a source instead of opening the reader.
func TestDetailResumeEndFallbackChecksDestination(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 1)...), paper(numbered("第 %d 话", 1, 1)...))
	u.readThroughOnly("第1话")
	u.pages.Store(false) // Sources are no longer reported as installed.
	u.click(zh.CommonContinueReading())
	u.until("reader selection prompt", func() bool {
		w := u.a.detail.work
		return w.open && w.mode == workSheetChooseRead && !w.reading
	})
	if u.a.reader != nil || u.a.resuming != nil {
		t.Fatal("Unreadable fallback chapter should not open the reader")
	}
}

// Context-menu Continue reading uses the same work route as the main Details button, filling Chapter 10 from B rather than staying on A.
func TestMenuResumeFollowsWork(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	act(u.a.closeDetail)()
	u.settle()
	act(func() {
		m := u.a.mangaByID(u.ids[0])
		u.a.resumeItem(m, func() *detail { return u.a.openDetail(m) }).do()
	})()
	u.until("fill the gap with B's Chapter 10", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
}

// readThroughOnly finishes and saves A's named chapter, then returns to Details without opening the next one.
func (u *unifiedHarness) readThroughOnly(name string) {
	u.t.Helper()
	u.readAt(0, name)
	for range routePages - 1 {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("last page reached and completion saved", func() bool {
		read, _, _ := u.state(0, name)
		return u.reading(0, name, routePages) && u.flushed() && read
	})
	act(func() { u.a.leaveReader() })()
	u.settle()
}

// If the chosen resume chapter was delisted and has no offline copy, prompt for a chapter instead of opening it, just as for a single source.
func TestDetailResumeChecksDestination(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	act(func() {
		md := u.a.detail.member(u.ids[1])
		md.chapters[slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == "第 10 话" })].missing = true
	})()
	u.settle()
	u.click(zh.CommonContinueReading())
	u.until("reader selection prompt", func() bool {
		w := u.a.detail.work
		return w.open && w.mode == workSheetChooseRead && !w.reading
	})
	if u.a.reader != nil {
		t.Fatal("Delisted chapter should not open")
	}
}

// If the Sources sheet opens while verifying the resume target, discard the result without opening the reader or replacing that sheet.
func TestDetailResumeYieldsToSourcesSheet(t *testing.T) {
	heavyTest(t)
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	u.mu.Lock()
	u.slowPlugins = 400 * time.Millisecond // Planning does not check source plugins. Only verification of the chosen chapter lists them.
	u.mu.Unlock()
	u.click(zh.CommonContinueReading())
	w := u.a.detail.work
	u.until("verification of the selected resume chapter", func() bool { return u.slowLists.Load() > 0 && w.reading })
	act(func() { u.a.openWorkSources(u.a.detail) })()
	request := u.a.readerRequest
	u.until("verification completed", func() bool { return !w.reading })
	u.settle()
	if u.a.readerRequest != request || !w.open || w.mode != workSheetSources {
		t.Fatalf("Interacting with the sources popup should cancel resume: reader opened=%v, popup=%v / %v", u.a.readerRequest != request, w.open, w.mode)
	}
}

// Resetting the session cancels work resume; old-session details are no longer live and cannot become snapshots for the new session.
func TestResumeDroppedOnSessionReset(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	home := &detail{m: u.a.mangaRef(u.ids[0], "潮汐", "")}
	act(func() {
		u.a.resumeWork(&resume{
			home: home, last: workch.Ref{Manga: u.ids[0], Chapter: 1},
			valid: func() bool { return true }, done: func() {}, single: func(func()) {}, unsure: func() {},
		})
		if !slices.Contains(u.a.liveDetails(), home) {
			t.Error("Detail view should count as open while resume is waiting on it")
		}
		u.a.resetSession()
	})()
	if u.a.resuming != nil || slices.Contains(u.a.liveDetails(), home) {
		t.Fatal("Session reset should cancel resume")
	}
}

func routeNames(u *unifiedHarness) []string {
	r := u.a.reader
	var names []string
	for _, st := range r.rt.path.Steps() {
		s, ok := r.rt.at(st.Ref)
		if !ok {
			u.t.Fatalf("unresolved route step %+v", st.Ref)
		}
		names = append(names, s.chapter().name)
	}
	return names
}

// In strip mode with a prefetched short chapter below the current focus (r.here() != ask.at),
// picking a conflict branch must preserve the prefetched chapter in r.rt.path so Previous Chapter
// returns to it step by step, while canceling or failing to load must leave r.rt.path unpolluted.
func TestReaderRouteStripConflictPreservesPrefetchedChapter(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第26话")
	u.until("strip prefetches A's Chapter 27 while focus remains on Chapter 26", func() bool {
		r := u.a.reader
		return len(r.path) == 2 && r.here().chapter().name == "第26话" && r.path[1].chapter().name == "第27话" && len(r.fetching) == 0
	})
	if got := routeNames(u); !slices.Equal(got, []string{"第26话"}) {
		t.Fatalf("initial route = %v, want [第26话]", got)
	}

	// Opening and dismissing the conflict sheet must not mutate r.rt.path.
	act(func() { u.a.pastEnd(true) })()
	u.until("conflict sheet opens for prefetched Chapter 27", func() bool {
		return u.a.reader.ask != nil && u.a.reader.ask.open && u.a.reader.ask.at.chapter().name == "第27话"
	})
	act(func() { u.a.reader.ask.open = false })()
	u.settle()
	if got := routeNames(u); !slices.Equal(got, []string{"第26话"}) {
		t.Fatalf("canceled ask polluted route = %v, want [第26话]", got)
	}

	// A failed target load must not pollute r.rt.path.
	u.pages.Store(false)
	act(func() { u.a.pastEnd(true) })()
	u.until("conflict sheet reopens", func() bool { return u.a.reader.ask != nil && u.a.reader.ask.open })
	u.click("第27话上 · 灯塔文库")
	u.until("failed load settles", func() bool { return len(u.a.reader.fetching) == 0 && u.a.reader.notice != nil })
	if got := routeNames(u); !slices.Equal(got, []string{"第26话"}) {
		t.Fatalf("failed load polluted route = %v, want [第26话]", got)
	}

	// Picking B's split chapter succeeds and preserves A's Chapter 27 in r.rt.path.
	u.pages.Store(true)
	act(func() { u.a.pastEnd(true) })()
	u.until("conflict sheet opens again", func() bool { return u.a.reader.ask != nil && u.a.reader.ask.open })
	u.click("第27话上 · 灯塔文库")
	u.until("B's Chapter 27a loads", func() bool { return u.reading(1, "第27话上", 1) })
	if got := routeNames(u); !slices.Equal(got, []string{"第26话", "第27话", "第27话上"}) {
		t.Fatalf("route after pick = %v, want [第26话 第27话 第27话上]", got)
	}

	u.click(zh.ReaderPreviousChapter())
	u.until("Previous Chapter returns to A's Chapter 27", func() bool { return u.reading(0, "第27话", 1) })
	u.click(zh.ReaderPreviousChapter())
	u.until("Previous Chapter returns to A's Chapter 26", func() bool { return u.reading(0, "第26话", 1) })
}

// When multiple short chapters are prefetched below the current strip focus (len(r.path) > 2),
// routeAt(ask.at) must project every intermediate chapter so backward navigation is step-by-step reversible.
func TestReaderRouteStripMultiPrefetchPreservesAllSteps(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第25话")
	u.until("Chapter 26 prefetched", func() bool {
		r := u.a.reader
		return len(r.path) >= 2 && r.path[1].chapter().name == "第26话" && len(r.fetching) == 0
	})
	act(func() {
		r := u.a.reader
		next, ok := r.after(r.path[len(r.path)-1])
		if !ok {
			t.Fatal("expected Chapter 27 after Chapter 26")
		}
		u.a.fetchChapter(r, next, joinAppend)
	})()
	u.until("Chapter 27 appended while focus stays on Chapter 25", func() bool {
		r := u.a.reader
		return len(r.path) == 3 && r.here().chapter().name == "第25话" && r.path[2].chapter().name == "第27话" && len(r.fetching) == 0
	})

	act(func() { u.a.pastEnd(true) })()
	u.until("conflict sheet opens at Chapter 27", func() bool { return u.a.reader.ask != nil && u.a.reader.ask.open })
	u.click("第27话上 · 灯塔文库")
	u.until("B's Chapter 27a loads", func() bool { return u.reading(1, "第27话上", 1) })
	if got := routeNames(u); !slices.Equal(got, []string{"第25话", "第26话", "第27话", "第27话上"}) {
		t.Fatalf("route after multi-prefetch pick = %v, want [第25话 第26话 第27话 第27话上]", got)
	}

	for _, want := range []string{"第27话", "第26话", "第25话"} {
		u.click(zh.ReaderPreviousChapter())
		u.until("Previous Chapter returns to "+want, func() bool { return u.reading(0, want, 1) })
	}
}

// In strip mode when ask.at is a prefetched chapter ahead of r.here(), askExtras must detour from
// the projected tail ask.at (preserving preceding prefetched chapters and returning to ask.at afterward),
// and askRoute must record the projected stable source.
func TestReaderRouteStripExtrasDetourAndProjectedFrom(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "番外 夏日祭", "第 3 话"))
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第1话")
	u.until("Chapter 2 prefetched", func() bool {
		r := u.a.reader
		return len(r.path) >= 2 && r.path[1].chapter().name == "第2话" && len(r.fetching) == 0
	})
	act(func() {
		r := u.a.reader
		next, ok := r.after(r.path[len(r.path)-1])
		if !ok {
			t.Fatal("expected Chapter 3 after Chapter 2")
		}
		u.a.fetchChapter(r, next, joinAppend)
	})()
	u.until("Chapter 3 appended while focus stays on Chapter 1", func() bool {
		r := u.a.reader
		return len(r.path) == 3 && r.here().chapter().name == "第1话" && r.path[2].chapter().name == "第3话" && len(r.fetching) == 0
	})
	var ch3 step
	var extra workch.Step
	act(func() {
		r := u.a.reader
		ch3 = r.path[2]
		_, n := r.routeAt(ch3)
		if len(n.Extras) == 0 {
			t.Fatal("expected extra between Chapter 2 and Chapter 3")
		}
		extra = n.Extras[0]
		u.a.askRoute(ch3, askExtras, n.Extras)
	})()
	u.until("extras sheet opens for prefetched Chapter 3", func() bool { return u.a.reader.ask != nil && u.a.reader.ask.open })
	u.click("番外 夏日祭 · 纸上书店")
	u.until("extra loads", func() bool { return u.reading(1, "番外 夏日祭", 1) })
	if got := routeNames(u); !slices.Equal(got, []string{"第1话", "第2话", "番外 夏日祭"}) {
		t.Fatalf("detour route = %v, want [第1话 第2话 番外 夏日祭]", got)
	}
	if o := u.a.reader.onward(u.a.reader.here()); o.kind != onGo || o.to != ch3 {
		t.Fatalf("after detour from %+v, onward = %+v (want onGo to %+v)", extra.Ref, o, ch3)
	}

	// Verify askRoute records projected stable source when a prefetched chapter switches sources.
	u2 := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 12)...))
	u2.a.cfg.Reading = "strip"
	u2.readAt(0, "第10话")
	u2.until("B's Chapter 11 prefetched while focus stays on A's Chapter 10", func() bool {
		r := u2.a.reader
		return len(r.path) == 2 && r.here().d.m.id == u2.ids[0] && r.path[1].d.m.id == u2.ids[1] && len(r.fetching) == 0
	})
	act(func() {
		r := u2.a.reader
		u2.a.askRoute(r.path[1], askBoundary, []workch.Step{{Ref: ref(r.path[1]), Via: workch.User}})
	})()
	if got := u2.a.reader.ask.from; got != u2.ids[1] {
		t.Fatalf("askRoute.from = %d, want projected stable source %d (source B)", got, u2.ids[1])
	}
}

// Advancing past the last page of the final main chapter when another source has trailing extras
// must preserve routeHint.extras and surface the extras entry on the completion screen.
func TestReaderRoutePastEndPreservesOtherSourceExtras(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "第 3 话", "番外 尾声"))
	pressKey := func(k ui.Key) {
		u.tt.Key(0, k)
		u.tt.Frame()
	}
	u.readAt(0, "第3话")
	for range routePages - 1 {
		pressKey(ui.KeyPageDown)
	}
	u.until("on last page of Chapter 3 with end confirmed", func() bool {
		r := u.a.reader
		if r == nil || len(r.path) == 0 {
			return false
		}
		last := r.path[len(r.path)-1]
		return u.reading(0, "第3话", routePages) && u.a.endState(last) == endKnown
	})

	pressKey(ui.KeyPageDown)
	u.until("completion screen opens", func() bool { return u.a.reader.end != nil })

	if got := len(u.a.reader.shownHint().extras); got != 1 {
		t.Fatalf("shownHint().extras = %d on completion screen, want 1", got)
	}
	if !u.tt.HasText(zh.ReaderRouteExtras()) {
		t.Fatalf("completion screen missing extras prompt %q; texts=%q", zh.ReaderRouteExtras(), u.tt.Texts())
	}
	if _, ok := u.tt.Find(zh.ReaderRouteExtrasOpen()); !ok {
		t.Fatalf("completion screen missing extras button %q; texts=%q", zh.ReaderRouteExtrasOpen(), u.tt.Texts())
	}

	// Turning back with PageUp returns to the last page with the extras hint pill intact.
	pressKey(ui.KeyPageUp)
	u.until("returned to last page with extras hint visible", func() bool {
		return u.a.reader.end == nil && u.reading(0, "第3话", routePages) &&
			len(u.a.reader.shownHint().extras) == 1 && u.tt.HasText(zh.ReaderRouteExtras())
	})

	// Return to the completion screen and open the extra directly from it.
	pressKey(ui.KeyPageDown)
	u.until("completion screen reopens", func() bool { return u.a.reader.end != nil })
	u.click(zh.ReaderRouteExtrasOpen())
	u.until("extras sheet opens from completion screen", func() bool {
		return u.a.reader.ask != nil && u.a.reader.ask.open && u.tt.HasText(zh.ReaderRouteExtrasTitle())
	})
	u.click("番外 尾声 · 纸上书店")
	u.until("extra chapter loads and exits completion screen", func() bool {
		return u.a.reader.end == nil && u.reading(1, "番外 尾声", 1)
	})

	// Finishing the extra chapter reaches completion without repeating the extras prompt.
	for range routePages - 1 {
		pressKey(ui.KeyPageDown)
	}
	u.until("on last page of extra with end confirmed", func() bool {
		r := u.a.reader
		if r == nil || len(r.path) == 0 {
			return false
		}
		last := r.path[len(r.path)-1]
		return u.reading(1, "番外 尾声", routePages) && u.a.endState(last) == endKnown
	})
	pressKey(ui.KeyPageDown)
	u.until("completion screen opens after extra", func() bool { return u.a.reader.end != nil })
	if u.tt.HasText(zh.ReaderRouteExtras()) {
		t.Fatalf("completion screen after finishing extra should not show extras prompt; texts=%q", u.tt.Texts())
	}
}

// Verify pastEnd with trailing extras handles endPending/endUnknown without premature completion,
// aligns r.here() in strip mode without losing extras, and keeps no-extras works unchanged.
func TestReaderRoutePastEndExtrasEdgeCases(t *testing.T) {
	t.Run("pending-and-unknown-do-not-finish", func(t *testing.T) {
		u := routeHarness(t, bamboo("第1话", "第2话"), paper("第 1 话", "第 2 话", "番外 后日谈"))
		u.readAt(0, "第2话")
		for range routePages - 1 {
			u.tt.Key(0, ui.KeyPageDown)
			u.tt.Frame()
		}
		u.until("on last page of Chapter 2 with end confirmed", func() bool {
			r := u.a.reader
			if r == nil || len(r.path) == 0 {
				return false
			}
			last := r.path[len(r.path)-1]
			return u.reading(0, "第2话", routePages) && u.a.endState(last) == endKnown
		})

		// endPending: must show loading capsule, stay out of completion, and still record extras.
		act(func() {
			r := u.a.reader
			r.hint = routeHint{}
			r.path[len(r.path)-1].d.refreshing = true
			u.a.pastEnd(true)
		})()
		u.settle()
		if u.a.reader.end != nil {
			t.Fatal("endPending entered completion screen prematurely")
		}
		if u.a.reader.cross.kind != crossLoading {
			t.Fatalf("endPending cross.kind = %v, want crossLoading", u.a.reader.cross.kind)
		}
		if got := len(u.a.reader.shownHint().extras); got != 1 {
			t.Fatalf("endPending shownHint().extras = %d, want 1", got)
		}

		// endUnknown: must show unsure capsule, stay out of completion, and still record extras.
		act(func() {
			r := u.a.reader
			last := r.path[len(r.path)-1]
			last.d.refreshing = false
			delete(r.endAsked, last.d)
			r.hint = routeHint{}
			u.a.pastEnd(true)
		})()
		u.settle()
		if u.a.reader.end != nil {
			t.Fatal("endUnknown entered completion screen prematurely")
		}
		if u.a.reader.cross.kind != crossUnsure {
			t.Fatalf("endUnknown cross.kind = %v, want crossUnsure", u.a.reader.cross.kind)
		}
		if got := len(u.a.reader.shownHint().extras); got != 1 {
			t.Fatalf("endUnknown shownHint().extras = %d, want 1", got)
		}
	})

	t.Run("strip-mode-aligns-here-and-keeps-extras", func(t *testing.T) {
		u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "第 3 话", "番外 尾声"))
		u.a.cfg.Reading = "strip"
		u.readAt(0, "第2话")
		u.until("Chapter 3 prefetched while focus stays on Chapter 2", func() bool {
			r := u.a.reader
			return len(r.path) == 2 && r.here().chapter().name == "第2话" && r.path[1].chapter().name == "第3话" && len(r.fetching) == 0
		})
		act(func() { u.a.confirmEnd(false) })()
		u.until("end confirmed for prefetched Chapter 3", func() bool {
			r := u.a.reader
			return u.a.endState(r.path[len(r.path)-1]) == endKnown
		})
		var aligned step
		var hintExtras int
		act(func() {
			u.a.pastEnd(true)
			r := u.a.reader
			aligned = r.here()
			hintExtras = len(r.shownHint().extras)
		})()
		u.until("strip completion screen opens", func() bool { return u.a.reader.end != nil })
		r := u.a.reader
		last := r.path[len(r.path)-1]
		if aligned != last {
			t.Fatalf("strip finish did not align r.here() to last: got %v, want %v", aligned, last)
		}
		if hintExtras != 1 {
			t.Fatalf("strip shownHint().extras = %d, want 1", hintExtras)
		}
		if got := len(r.end.extras); got != 1 {
			t.Fatalf("strip end.extras = %d, want 1", got)
		}
		if !u.tt.HasText(zh.ReaderRouteExtras()) {
			t.Fatalf("strip completion screen missing extras prompt %q; texts=%q", zh.ReaderRouteExtras(), u.tt.Texts())
		}
	})

	t.Run("no-extras-unchanged", func(t *testing.T) {
		u := routeHarness(t, bamboo("第1话", "第2话"), paper("第 1 话", "第 2 话"))
		u.readAt(0, "第2话")
		for range routePages - 1 {
			u.tt.Key(0, ui.KeyPageDown)
			u.tt.Frame()
		}
		u.until("on last page of Chapter 2 with end confirmed", func() bool {
			r := u.a.reader
			if r == nil || len(r.path) == 0 {
				return false
			}
			last := r.path[len(r.path)-1]
			return u.reading(0, "第2话", routePages) && u.a.endState(last) == endKnown
		})
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
		u.until("completion screen opens", func() bool { return u.a.reader.end != nil })
		if u.tt.HasText(zh.ReaderRouteExtras()) {
			t.Fatalf("no-extras completion screen unexpectedly showed extras prompt; texts=%q", u.tt.Texts())
		}
	})
}

// Trackpad swipe and keyboard page turns into the completion screen must stay consistent:
// entering-chapter extras from before the final chapter must not leak onto the completion screen,
// while trailing extras after the final chapter must appear for both interactions.
func TestReaderRoutePastEndSwipeKeyboardConsistency(t *testing.T) {
	t.Run("entering-extras-without-trailing", func(t *testing.T) {
		// Source B has an extra between Chapter 2 and Chapter 3, but no trailing extra after Chapter 3.
		u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "番外 夏日祭", "第 3 话"))
		u.readAt(0, "第2话")
		u.click(zh.ReaderNextChapter())
		u.until("entered Chapter 3 with entering-chapter extra hint", func() bool {
			return u.reading(0, "第3话", 1) && len(u.a.reader.shownHint().extras) == 1
		})
		for range routePages - 1 {
			u.tt.Key(0, ui.KeyPageDown)
			u.tt.Frame()
		}
		u.until("on last page of Chapter 3 with end confirmed", func() bool {
			r := u.a.reader
			if r == nil || len(r.path) == 0 {
				return false
			}
			last := r.path[len(r.path)-1]
			return u.reading(0, "第3话", routePages) && u.a.endState(last) == endKnown
		})

		// Trackpad swipe forward renders preview then commits completion; neither should show extras.
		setPrefs(u.tt, ui.Preferences{TextScale: 1})
		dx := float32(u.a.reader.nextSide(false)) * 500
		u.fingers(dx, 0, 5)
		preview := u.a.reader.swipe.preview
		if preview == nil {
			t.Fatal("expected swipe preview on last page")
		}
		if len(preview.extras) != 0 {
			t.Fatalf("swipe preview.extras = %d, want 0", len(preview.extras))
		}
		u.lift()
		u.tt.Advance(swipeSettle + 50*time.Millisecond)
		u.tt.Frame()
		u.until("trackpad swipe opens completion screen", func() bool { return u.a.reader.end != nil })
		if u.a.reader.end != preview {
			t.Fatal("trackpad swipe did not reuse preview readerEnd")
		}
		if len(u.a.reader.end.extras) != 0 {
			t.Fatalf("trackpad swipe end.extras = %d, want 0", len(u.a.reader.end.extras))
		}
		if u.tt.HasText(zh.ReaderRouteExtras()) {
			t.Fatalf("trackpad swipe completion screen unexpectedly showed extras prompt; texts=%q", u.tt.Texts())
		}
		if _, ok := u.tt.Find(zh.ReaderRouteExtrasOpen()); ok {
			t.Fatal("trackpad swipe completion screen unexpectedly showed extras button")
		}

		// Return to last page (entering extra hint remains intact), then enter completion via keyboard.
		u.tt.Key(0, ui.KeyPageUp)
		u.tt.Frame()
		u.until("returned to last page with entering extra hint intact", func() bool {
			return u.a.reader.end == nil && u.reading(0, "第3话", routePages) && len(u.a.reader.shownHint().extras) == 1
		})
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
		u.until("keyboard turn opens completion screen", func() bool { return u.a.reader.end != nil })
		if len(u.a.reader.end.extras) != 0 {
			t.Fatalf("keyboard end.extras = %d, want 0", len(u.a.reader.end.extras))
		}
		if u.tt.HasText(zh.ReaderRouteExtras()) {
			t.Fatalf("keyboard completion screen unexpectedly showed extras prompt; texts=%q", u.tt.Texts())
		}
		if _, ok := u.tt.Find(zh.ReaderRouteExtrasOpen()); ok {
			t.Fatal("keyboard completion screen unexpectedly showed extras button")
		}
	})

	t.Run("swipe-and-keyboard-both-show-trailing-extras", func(t *testing.T) {
		u := routeHarness(t, bamboo("第1话", "第2话"), paper("第 1 话", "第 2 话", "番外 后日谈"))
		u.readAt(0, "第2话")
		for range routePages - 1 {
			u.tt.Key(0, ui.KeyPageDown)
			u.tt.Frame()
		}
		u.until("on last page of Chapter 2 with end confirmed", func() bool {
			r := u.a.reader
			if r == nil || len(r.path) == 0 {
				return false
			}
			last := r.path[len(r.path)-1]
			return u.reading(0, "第2话", routePages) && u.a.endState(last) == endKnown
		})

		// Trackpad swipe forward renders preview with trailing extras and commits completion.
		setPrefs(u.tt, ui.Preferences{TextScale: 1})
		dx := float32(u.a.reader.nextSide(false)) * 500
		u.fingers(dx, 0, 5)
		preview := u.a.reader.swipe.preview
		if preview == nil || len(preview.extras) != 1 {
			t.Fatalf("swipe preview.extras = %v, want 1 extra", preview)
		}
		if !u.tt.HasText(zh.ReaderRouteExtras()) {
			t.Fatalf("swipe preview missing extras prompt %q; texts=%q", zh.ReaderRouteExtras(), u.tt.Texts())
		}
		u.lift()
		u.tt.Advance(swipeSettle + 50*time.Millisecond)
		u.tt.Frame()
		u.until("trackpad swipe opens completion screen with extras entry", func() bool {
			r := u.a.reader
			return r.end != nil && len(r.end.extras) == 1 && len(r.shownHint().extras) == 1 && u.tt.HasText(zh.ReaderRouteExtras())
		})
		if u.a.reader.end != preview {
			t.Fatal("trackpad swipe did not reuse preview readerEnd")
		}
		if _, ok := u.tt.Find(zh.ReaderRouteExtrasOpen()); !ok {
			t.Fatalf("trackpad swipe completion screen missing extras button %q; texts=%q", zh.ReaderRouteExtrasOpen(), u.tt.Texts())
		}

		// Turning back with PageUp preserves shownHint().extras; keyboard turn also shows the extras entry.
		u.tt.Key(0, ui.KeyPageUp)
		u.tt.Frame()
		u.until("returned to last page with swipe extras hint visible", func() bool {
			return u.a.reader.end == nil && u.reading(0, "第2话", routePages) &&
				len(u.a.reader.shownHint().extras) == 1 && u.tt.HasText(zh.ReaderRouteExtras())
		})
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
		u.until("keyboard turn opens completion screen with extras entry", func() bool {
			r := u.a.reader
			return r.end != nil && len(r.end.extras) == 1 && u.tt.HasText(zh.ReaderRouteExtras())
		})
		if _, ok := u.tt.Find(zh.ReaderRouteExtrasOpen()); !ok {
			t.Fatalf("keyboard completion screen missing extras button %q; texts=%q", zh.ReaderRouteExtrasOpen(), u.tt.Texts())
		}
	})
}
