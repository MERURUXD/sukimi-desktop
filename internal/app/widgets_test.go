package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/egoist/mygo/ui"
)

type widgetProbe struct {
	dir     string
	mu      sync.Mutex
	reloads []string
}

// withWidgets gives the harness a temporary widget snapshot directory and records requests for a system reload.
func withWidgets(h *harness) *widgetProbe {
	w := &widgetProbe{dir: h.t.TempDir()}
	h.a.widgets = widgetsnap.Open(w.dir)
	// Later cleanup runs first. Join all background snapshot writes before removing the directory; waiting for one kind does not guarantee others are done.
	h.t.Cleanup(func() { h.until("widget snapshot written", func() bool { return h.a.widgetWrites == 0 }) })
	h.a.shell.reloadWidget = func(kind string) {
		w.mu.Lock()
		w.reloads = append(w.reloads, kind)
		w.mu.Unlock()
	}
	return w
}

type continueSnap struct {
	widgetsnap.Head
	Data widgetsnap.ContinueData `json:"data"`
}

func (w *widgetProbe) read() (continueSnap, bool) {
	var s continueSnap
	raw, err := os.ReadFile(filepath.Join(w.dir, widgetsnap.DirName, "continue.json"))
	return s, err == nil && json.Unmarshal(raw, &s) == nil
}

func (w *widgetProbe) titles() []string {
	s, _ := w.read()
	var out []string
	for _, it := range s.Data.Items {
		out = append(out, it.Title)
	}
	return out
}

func (w *widgetProbe) reloaded() bool { return w.reloadedKind(widgetsnap.Continue) }

func (w *widgetProbe) reloadedKind(k widgetsnap.Kind) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(w.reloads, string(k))
}

func TestContinueWidgetMatchesHome(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("snapshot written", func() bool { _, ok := w.read(); return ok && w.reloaded() })
	s, _ := w.read()
	var home []string
	for _, r := range h.a.homePage.reads {
		home = append(home, r.title)
	}
	if got := w.titles(); len(got) == 0 || !slices.Equal(got, home) {
		t.Fatalf("Widget = %q, Home = %q", got, home)
	}
	if s.Account != linkAccount(h.a.account) || s.Account == "" || s.Status != widgetsnap.OK || s.Lang != "zh-Hans" {
		t.Errorf("Unexpected snapshot header: %+v", s.Head)
	}
	first := s.Data.Items[0]
	if first.Chapter == 0 || first.ChapterName == "" || first.ReadAt == 0 || first.Cover == "" {
		t.Errorf("First work is missing fields: %+v", first)
	}
	if _, err := os.Stat(filepath.Join(w.dir, widgetsnap.DirName, "covers", "continue", first.Cover)); err != nil {
		t.Errorf("Cover was not written: %v", err)
	}

	// Sign out: clear snapshots and return the widget to the signed-out state.
	h.a.signOut()
	if _, ok := w.read(); ok {
		t.Error("Snapshot remained after signing out")
	}
}

func TestContinueWidgetIgnoresSessionReveal(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("snapshot written", func() bool { _, ok := w.read(); return ok })
	if got := w.titles(); slices.Contains(got, "虚构作品 1") || len(got) == 0 {
		t.Fatalf("Widget listed %q with sensitive works hidden", got)
	}
	// Temporarily reveal all in this session: Home shows the titles, but the widget still omits them from its snapshot.
	act(func() { h.a.nsfwRevealed = true; h.a.syncHomeHide() })()
	h.until("Home reveals work 1", func() bool {
		return slices.ContainsFunc(h.a.homePage.reads, func(r homeRead) bool { return r.title == "虚构作品 1" })
	})
	if got := w.titles(); slices.Contains(got, "虚构作品 1") {
		t.Errorf("Widget listed the work after temporary reveal: %q", got)
	}
	// Switch to blur-only: include the work but use a blurred cover.
	act(func() { h.a.nsfwRevealed = false; h.a.cfg.NSFWHide = "off" })()
	h.until("snapshot rewritten after the setting changes", func() bool { return slices.Contains(w.titles(), "虚构作品 1") })
	s, _ := w.read()
	for _, it := range s.Data.Items {
		if blurred := strings.HasSuffix(it.Cover, "-b.jpg"); blurred != (it.Manga == 1) {
			t.Errorf("Cover for work %d is %q; only sensitive works should be blurred", it.Manga, it.Cover)
		}
		// Use the same check as Home covers, including allowed works with individual covers still masked.
		if home := h.a.nsfwBlurred(h.a.mangaRef(it.Manga, "", "")); it.Sensitive != home {
			t.Errorf("Work %d: widget blur=%v, Home blur=%v", it.Manga, it.Sensitive, home)
		}
	}
}

// The extension can read snapshots only through a read-only exception. Its path, the extension's read path, and the main app's write path must agree.
func TestWidgetSnapshotPathAgrees(t *testing.T) {
	var app struct {
		Name string `json:"name"`
	}
	raw, _ := os.ReadFile(repoPath("mygo.json"))
	if err := json.Unmarshal(raw, &app); err != nil || app.Name == "" {
		t.Fatalf("mygo.json：%v", err)
	}
	want := "/Library/Application Support/" + app.Name + "/" + widgetsnap.DirName + "/"
	ent, _ := os.ReadFile(repoPath("widgets", "Entitlements.plist"))
	if !strings.Contains(string(ent), "<string>"+want+"</string>") {
		t.Errorf("Read-only exception in Entitlements.plist is not %s", want)
	}
	swift, _ := os.ReadFile(repoPath("widgets", "Sources", "Snapshot.swift"))
	if !strings.Contains(string(swift), `"Library/Application Support/`+app.Name+"/"+widgetsnap.DirName+`"`) {
		t.Errorf("The directory read by Snapshot.swift differs from %s", want)
	}
	if m := regexp.MustCompile(`static let version = (\d+)`).FindStringSubmatch(string(swift)); m == nil || m[1] != strconv.Itoa(widgetsnap.Version) {
		t.Errorf("Snapshot.swift version %v does not match widgetsnap.Version %d", m, widgetsnap.Version)
	}
}

func TestContinueWidgetMarksOutageAndRecovers(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("snapshot written", func() bool { s, ok := w.read(); return ok && s.Status == widgetsnap.OK })

	h.down.Store(true)
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("widget shows disconnected after an outage", func() bool {
		s, _ := w.read()
		return h.a.outage && s.Status == widgetsnap.Offline && len(s.Data.Items) > 0
	})

	h.down.Store(false)
	h.post(func() { h.a.live = true; h.a.liveChanged(true) })
	h.until("disconnected state clears after recovery", func() bool { s, _ := w.read(); return !h.a.outage && s.Status == widgetsnap.OK })
}

func TestChangeServerClearsWidget(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("snapshot written", func() bool { _, ok := w.read(); return ok })
	h.post(func() { h.a.changeServer() })
	h.until("snapshot cleared", func() bool { _, ok := w.read(); return !ok })
}

// On server switch, keep the old local snapshots until the new session takes over on the UI thread. Write the new account's snapshots afterward without deleting them.
func TestConnectOtherServerReplacesWidgetAndSnaps(t *testing.T) {
	h := homeHarness(t)
	h.useSnaps()
	w := withWidgets(h)
	old := suwayomiAccount("http://old.example")
	lib := backend.Library{Categories: []backend.Category{}, Manga: []backend.Manga{{}}}
	act(func() {
		h.a.snaps.Save(h.a.snaps.Ticket(), librarySnapName, old, snapVersion(backend.Suwayomi, librarySnapFormat), &lib)
		stamp := h.a.widgets.Stamp(widgetsnap.Continue)
		h.a.widgets.Write(widgetsnap.Continue, stamp, widgetsnap.Head{Account: linkAccount(old)}, widgetsnap.ContinueData{}, nil)
	})()
	if _, ok := loadLibrarySnap(h.a.snaps, old, backend.Suwayomi); !ok {
		t.Fatal("Could not create a library snapshot for the previous server")
	}
	if s, ok := w.read(); !ok || s.Account != linkAccount(old) {
		t.Fatal("Could not create a widget snapshot for the previous server")
	}
	// Block the current-account request after the probe succeeds. The session is still opening in the background, so do not touch the old server's snapshots yet.
	release := h.fake.Hold("CurrentUser")
	defer release()
	h.connect()
	h.until("background session startup waits on account lookup", func() bool { n, _ := h.fake.Held("CurrentUser"); return n == 1 })
	if s, ok := w.read(); !ok || s.Account != linkAccount(old) {
		t.Error("Old server's widget snapshot was deleted before the new session took over")
	}
	if _, ok := loadLibrarySnap(h.a.snaps, old, backend.Suwayomi); !ok {
		t.Error("Old server's library snapshot was deleted before the new session took over")
	}
	release()
	h.until("widget snapshot written for the new account", func() bool {
		s, ok := w.read()
		return ok && s.Account != linkAccount(old) && s.Account == linkAccount(h.a.account)
	})
	h.until("new library snapshot saved", h.snapSaved)
	if _, ok := loadLibrarySnap(h.a.snaps, old, backend.Suwayomi); ok {
		t.Error("Library snapshot for the previous server still exists")
	}
}

// An expired login leaves local snapshots in place for the same account to reuse on login and marks only the connection unavailable.
func TestExpiredLoginKeepsWidgetMarkedOffline(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("snapshot written", func() bool { s, ok := w.read(); return ok && s.Status == widgetsnap.OK })
	h.post(func() { h.a.expired(h.a.conn) })
	h.until("unconnected item indicated", func() bool { s, ok := w.read(); return ok && s.Status == widgetsnap.Offline && len(s.Data.Items) > 0 })
}

func TestContinueWidgetFollowsLanguage(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	lang := "zh-Hans"
	h.a.shell.locale = func() string { return lang }
	h.connect()
	h.until("Chinese snapshot written", func() bool { s, ok := w.read(); return ok && s.Lang == "zh-Hans" })
	h.post(func() { lang = "en"; h.a.widgetsFeedback() })
	h.until("snapshot rewritten after changing language", func() bool { s, _ := w.read(); return s.Lang == "en" })
}

func TestWidgetCoverNameFollowsCoverVersion(t *testing.T) {
	a := widgetCoverName(1, coverSrc{path: "/cover/1", stamp: "100"}, false)
	if b := widgetCoverName(1, coverSrc{path: "/cover/1", stamp: "200"}, false); a == b {
		t.Errorf("The filename should change when the cover changes at the same URL: %s", a)
	}
	if b := widgetCoverName(1, coverSrc{path: "/cover/1", stamp: "100"}, true); a == b {
		t.Errorf("Blurred version should have a separate filename: %s", a)
	}
}

func TestStaleHomeRefreshesWidgetOffHome(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("snapshot written", func() bool { _, ok := w.read(); return ok && w.reloaded() })
	h.post(func() { h.a.goTo(sectionLib) })
	w.mu.Lock()
	before := len(w.reloads)
	w.mu.Unlock()
	// Emulate a pushed history change after deleting an entry. Mark Home stale without navigating to it.
	h.post(func() { h.a.homeStale() })
	h.until("widget refetched and rewritten without returning to Home", func() bool {
		w.mu.Lock()
		n := len(w.reloads)
		w.mu.Unlock()
		p := h.a.homePage
		return !p.stale && !p.loading && n > before
	})
	if h.a.section != sectionLib {
		t.Errorf("Should not navigate to Home: %s", h.a.section)
	}
}

func TestQuitFromReaderWaitsForWidget(t *testing.T) {
	setQuitWait(t, time.Hour) // Only completion of the write should trigger exit.
	h, f := turnedPage(t, "quit")
	w := withWidgets(h)
	h.fake.SetWriteDelay(100 * time.Millisecond)
	if h.a.allowClose() {
		t.Fatal("window closed with a progress write in flight")
	}
	h.until("quit after progress and widget writes complete", func() bool { return f.quits > 0 })
	s, ok := w.read()
	if !ok || len(s.Data.Items) == 0 || s.Data.Items[0].Manga != 6 {
		t.Fatalf("Widget should include work 6, which was being read just before quitting: %+v", s.Data.Items)
	}
}

func TestQuitFromReaderWaitsForUpdatesWidget(t *testing.T) {
	setQuitWait(t, time.Hour)
	h, f := turnedPage(t, "quit")
	w := withWidgets(h)
	release := h.fake.Hold("WeekUpdates")
	t.Cleanup(release)
	if h.a.allowClose() {
		t.Fatal("window closed with a progress write in flight")
	}
	h.until("recent reading fetched and Continue Reading snapshot written", func() bool {
		_, ok := w.read()
		return ok && !h.a.homePage.loading && h.a.widgetWrites == 0 && !h.a.writesPending()
	})
	if waiting, _ := h.fake.Held("WeekUpdates"); waiting == 0 || f.quits > 0 {
		t.Fatalf("With %d requests for this week's updates held, the app quit %d times", waiting, f.quits)
	}
	release()
	h.until("quit after fetching and writing this week's updates", func() bool { return f.quits > 0 })
	if _, ok := w.readUpdates(); !ok {
		t.Fatal("Updates widget was not written before quitting")
	}
}

func TestUpdatesWidgetIgnoresSessionReveal(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("snapshot written", func() bool { _, ok := w.readUpdates(); return ok })
	if !slices.ContainsFunc(h.a.homePage.week.ups, func(u home.Update) bool { return u.Manga == 1 }) {
		t.Fatal("Cannot run the test because the fake server has no updates for work 1 this week")
	}
	p := h.a.homePage
	act(func() { h.a.nsfwRevealed = true; h.a.syncHomeHide(); h.a.loadWeek(p) })()
	seq := p.week.seq
	h.until("weekly updates refetched after temporary reveal", func() bool { return !p.week.loading && p.week.seq == seq && h.a.widgetWrites == 0 })
	s, _ := w.readUpdates()
	for _, it := range s.Data.Works {
		if it.Manga == 1 {
			t.Fatalf("Widget listed a sensitive work after temporary reveal: %+v", it)
		}
	}
}

func TestReadingPagesDoesNotRewriteWidget(t *testing.T) {
	h := homeHarness(t)
	h.fake.Pages = 30 // Turn two pages without reaching the end. This does not cover the separate design behavior on finishing a chapter.
	w := withWidgets(h)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("snapshot written", func() bool { _, ok := w.read(); return ok && w.reloaded() })
	count := func() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.reloads) }
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s", apitest.ChapterID(1, 2), linkAccount(h.a.account)))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.settle()
	h.until("background write completed", func() bool { return h.a.widgetWrites == 0 })
	before := count()
	for range 2 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	saved := itoa(apitest.ChapterID(1, 2)) + ":"
	h.until("page-turn progress saved", func() bool {
		return slices.ContainsFunc(h.saves(), func(s string) bool { return strings.HasPrefix(s, saved) && s != saved+"0" })
	})
	h.settle()
	h.until("background write completed", func() bool { return h.a.widgetWrites == 0 })
	if n := count(); n != before {
		t.Errorf("Every page progress save rewrote the widget in the reader: %d system reload requests", n-before)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("widget catches up after leaving the reader", func() bool { return h.a.screen == screenMain && count() > before })
}

type kindSnap[T any] struct {
	widgetsnap.Head
	Data T `json:"data"`
}

func readKind[T any](w *widgetProbe, k widgetsnap.Kind) (kindSnap[T], bool) {
	var s kindSnap[T]
	raw, err := os.ReadFile(filepath.Join(w.dir, widgetsnap.DirName, string(k)+".json"))
	return s, err == nil && json.Unmarshal(raw, &s) == nil
}

func (w *widgetProbe) readUpdates() (kindSnap[widgetsnap.UpdatesData], bool) {
	return readKind[widgetsnap.UpdatesData](w, widgetsnap.Updates)
}

func TestUpdatesSnapshotCountsDaysAndPicksWorks(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, loc) // Friday, with the calendar starting on Monday, November 30.
	at := func(d, h int) int64 { return time.Date(2026, 12, d, h, 0, 0, 0, loc).Unix() }
	ups := []home.Update{
		{Manga: 1, Chapter: "第 12 话", At: at(11, 9), ChapterID: 112},
		{Manga: 1, Chapter: "第 11 话", At: at(9, 9), ChapterID: 111},
		{Manga: 1, Chapter: "第 10 话", At: at(8, 9), Read: true, ChapterID: 110},
		{Manga: 2, Chapter: "第 5 话", At: at(10, 20), ChapterID: 205},
		{Manga: 3, Chapter: "第 7 话", At: at(10, 8), ChapterID: 307}, // Another source of the same work as title 2.
		{Manga: 4, Chapter: "第 3 话", At: at(2, 8), ChapterID: 403},  // Before this week; include it only in the monthly calendar.
		{Manga: 5, Chapter: "第 1 话", At: at(7, 8), ChapterID: 501},
		{Manga: 6, Chapter: "第 9 话", At: at(6, 8), ChapterID: 609},
		{Manga: 7, Chapter: "第 2 话", At: at(11, 23), ChapterID: 702}, // If the timestamp is slightly ahead of the clock, count it as today.
	}
	fav := func(id int) bool { return id == 6 || id == 1 }
	rep := func(id int) int {
		if id == 3 {
			return 2
		}
		return id
	}
	got := updatesSnapshot(ups, fav, rep, now)
	if got.From != "2026-11-30" || len(got.Days) != 12 {
		t.Fatalf("Snapshot starts at %s and covers %d days", got.From, len(got.Days))
	}
	today := got.Days[11]
	if today.Chapters != 2 || today.Works != 2 || today.FavChapters != 1 || today.FavWorks != 1 {
		t.Fatalf("Unexpected counts for Today: %+v", today)
	}
	if d := got.Days[10]; d.Chapters != 2 || d.Works != 1 { // Count two sources of the same work as one.
		t.Fatalf("Unexpected counts for Yesterday: %+v", d)
	}
	unread, favUnread := 0, 0
	for _, d := range got.Days[5:] {
		unread, favUnread = unread+d.Unread, favUnread+d.FavUnread
	}
	// Keep unread counts per day so the widget can drop days no longer in this week after midnight.
	if d := got.Days[2]; d.Chapters != 1 || d.Unread != 1 || unread != 7 || favUnread != 3 || got.Last != at(11, 23) {
		t.Fatalf("12/2: %+v, unread this week %d / %d, latest %d", got.Days[2], unread, favUnread, got.Last)
	}
	var order []int
	for _, w := range got.Works {
		order = append(order, w.Manga)
	}
	// Take the three most recent overall, then fill the favorites list to three; keep title 6 even though it ranks fifth. Title 4 predates this week and is omitted.
	if !slices.Equal(order, []int{7, 1, 3, 6}) {
		t.Fatalf("Unexpected works: %v", order)
	}
	w1 := got.Works[1]
	want1 := []widgetsnap.UnreadChapter{{ID: 111, At: at(9, 9)}, {ID: 112, At: at(11, 9)}}
	if !slices.Equal(w1.Unread, want1) || w1.Latest != "第 12 话" || w1.At != at(11, 9) || !w1.Favorite {
		t.Fatalf("Work 1 %+v should open the earliest unread chapter this week", w1)
	}
	if w := got.Works[2]; len(w.Unread) != 2 || w.Unread[0].ID != 307 || w.Latest != "第 5 话" {
		t.Fatalf("Unexpected merged work: %+v", w)
	}
}

func TestUpdatesWidgetFollowsWeekData(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("snapshot written", func() bool {
		s, ok := w.readUpdates()
		return ok && len(s.Data.Works) > 0 && w.reloadedKind(widgetsnap.Updates)
	})
	s, _ := w.readUpdates()
	if s.Account != linkAccount(h.a.account) || s.Lang != "zh-Hans" {
		t.Fatalf("Unexpected snapshot header: %+v", s.Head)
	}
	week := home.WeekStart(h.a.now)
	for _, it := range s.Data.Works {
		first := int64(0)
		want := 0
		for _, u := range h.a.homePage.week.ups {
			if u.Manga == it.Manga && !u.Read && u.At >= week && (first == 0 || u.At < first) {
				first, want = u.At, u.ChapterID
			}
		}
		if want == 0 || len(it.Unread) == 0 || it.Unread[0].ID != want || it.Title == "" {
			t.Fatalf("%+v should open chapter %d", it, want)
		}
	}
	before := s.Data.Days[len(s.Data.Days)-1].Chapters
	h.fake.NewChapter(apitest.ChapterID(2, 1))
	h.a.roundEnded()
	h.until("new chapter added to the snapshot", func() bool {
		s, ok := w.readUpdates()
		return ok && s.Data.Days[len(s.Data.Days)-1].Chapters == before+1
	})
}

func TestStatsSnapshotCutsTwentyWeeksFromMonday(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, loc) // Thursday.
	day := func(d int) int64 { return now.AddDate(0, 0, -d).Unix() }
	s := home.Summarize([]home.StatRead{
		{Manga: 1, At: day(0), Read: true}, {Manga: 1, At: day(0), Read: true},
		{Manga: 2, At: day(3), Read: true}, // Monday.
		{Manga: 3, At: day(4), Read: false},
		{Manga: 4, At: day(400), Read: true}, // Outside the heatmap range.
	}, now)
	got := statsSnapshot(s, now)
	if got.From != "2026-07-27" || len(got.Heat) != 19*7+4 {
		t.Fatalf("Snapshot starts at %s and contains %d cells", got.From, len(got.Heat))
	}
	if week := got.Heat[19*7:]; !slices.Equal(week, []int{1, 0, 0, 2}) {
		t.Fatalf("Unexpected current week: %v", week)
	}
	if got.WeekWorks != 2 || got.Streak != 1 || got.Longest != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestStatsWidgetWritesWithoutHomeCard(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.until("reading stats snapshot written", func() bool {
		_, ok := readKind[widgetsnap.StatsData](w, widgetsnap.Stats)
		return ok && w.reloadedKind(widgetsnap.Stats)
	})
	s, _ := readKind[widgetsnap.StatsData](w, widgetsnap.Stats)
	sum := h.a.homeStatsSum(h.a.homePage)
	week := 0
	for _, n := range s.Data.Heat[19*7:] {
		week += n
	}
	if week != sum.WeekDone || s.Data.Streak != sum.Streak {
		t.Fatalf("Snapshot %+v does not match Home's %d chapters and %d-day streak", s.Data, sum.WeekDone, sum.Streak)
	}
	if sum.WeekDone > 0 && (s.Data.Top == nil || s.Data.Top.Title == "") {
		t.Fatalf("Unexpected top-read work: %+v", s.Data.Top)
	}
}

// notStartedWorks adds unread titles 6 and 12 to the fake library; all its defaults have been started.
func notStartedWorks(h *harness) {
	h.fake.Mangas = 12
	for _, id := range []int{6, 12} {
		m := apitest.FakeManga(id)
		m.LastReadAt, m.Unread = 0, 3
		h.fake.SetManga(id, m)
	}
}

func TestRandomWidgetPicksNotStartedWithRatings(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	notStartedWorks(h)
	fakePublicBangumi(t, h, nil)
	h.connect()
	h.until("random recommendations snapshot written", func() bool {
		s, ok := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
		return ok && len(s.Data.Items) > 0 && s.Data.Items[0].Bgm != nil && w.reloadedKind(widgetsnap.Random)
	})
	s, _ := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
	works := h.a.libraryWorks(h.a.offHome, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	want := home.Pick(works, randomPoolSize, "widget:"+h.a.now.Format(time.DateOnly), func(m *manga) int { return m.id })
	var got, ids []int
	for _, it := range s.Data.Items {
		got = append(got, it.Manga)
	}
	for _, m := range want {
		ids = append(ids, m.id)
	}
	if !slices.Equal(got, ids) || s.Data.Day != h.a.now.Format(time.DateOnly) {
		t.Fatalf("Candidate pool = %v (%s), want %v", got, s.Data.Day, ids)
	}
	for _, it := range s.Data.Items {
		m := h.a.mangaRef(it.Manga, "", "")
		if m.read > 0 || m.everRead || m.unread == 0 {
			t.Errorf("Candidate pool includes a started work or a work with no unread chapters: %+v", it)
		}
		if b := it.Bgm; b == nil || b.State != widgetsnap.BgmGuess || b.Score != 8.5 || b.Word == "" || b.Counts[8] != 10 {
			t.Errorf("Unexpected rating: %+v", it.Bgm)
		}
	}
	if s.Data.Items[0].Cover == "" {
		t.Errorf("Cover for the first work was not written: %+v", s.Data.Items[0])
	}
}

func TestRandomWidgetIgnoresSessionReveal(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	notStartedWorks(h)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(6)), "1")
	h.connect()
	ids := func() []int {
		s, _ := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
		var out []int
		for _, it := range s.Data.Items {
			out = append(out, it.Manga)
		}
		return out
	}
	h.until("random recommendations snapshot written", func() bool { return slices.Contains(ids(), 12) })
	if got := ids(); slices.Contains(got, 6) {
		t.Fatalf("Candidate pool includes work 6 with sensitive works hidden: %v", got)
	}
	act(func() { h.a.nsfwRevealed = true; h.a.syncHomeHide() })()
	if slices.ContainsFunc(h.a.randomPool(h.a.widgetInputs()), func(m *manga) bool { return m.id == 6 }) {
		t.Fatal("Candidate pool included work 6 after temporary reveal")
	}
}

func TestWidgetLinkOpensBangumiSheet(t *testing.T) {
	for _, c := range []struct {
		sheet string
		want  trackSheetKind
	}{{sheetBangumi, trackSheetBgmInfo}, {sheetBangumiMatch, trackSheetBgmSearch}} {
		t.Run(c.sheet, func(t *testing.T) {
			h := homeHarness(t)
			fakePublicBangumi(t, h, nil)
			h.connect()
			h.until("Home", h.homeLoaded)
			h.a.openURL(fmt.Sprintf("sukimi://manga?id=2&sheet=%s&acct=%s", c.sheet, linkAccount(h.a.account)))
			h.until("panel opened", func() bool { return h.a.trackSheet != nil && h.a.trackSheet.mangaID == 2 })
			if h.a.trackSheet.kind != c.want || h.a.shownDetail() == nil || h.a.shownDetail().m.id != 2 {
				t.Fatalf("Panel = %v, want %v", h.a.trackSheet.kind, c.want)
			}
		})
	}
}

func TestWidgetLinkFallsBackToBangumiMatch(t *testing.T) {
	h := homeHarness(t) // The default fake bgm.tv returns no match.
	h.connect()
	h.until("Home", h.homeLoaded)
	h.a.openURL("sukimi://manga?id=2&sheet=bangumi&acct=" + linkAccount(h.a.account))
	h.until("panel opened", func() bool { return h.a.trackSheet != nil })
	if h.a.trackSheet.kind != trackSheetBgmSearch {
		t.Fatalf("Opened %v when no subject was linked", h.a.trackSheet.kind)
	}
}

func TestRandomWidgetRatingsCountAsPendingWrite(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	notStartedWorks(h)
	gate := make(chan struct{})
	var hit atomic.Int32
	fakePublicBangumi(t, h, func(rw http.ResponseWriter, r *http.Request) {
		hit.Add(1)
		<-gate
		http.NotFound(rw, r)
	})
	released := false
	release := func() {
		if !released {
			released = true
			close(gate)
		}
	}
	t.Cleanup(release)
	h.connect()
	h.until("rating fetch begins and other widget snapshots are written", func() bool {
		_, c := w.read()
		_, u := w.readUpdates()
		_, s := readKind[widgetsnap.StatsData](w, widgetsnap.Stats)
		p := h.a.homePage
		return hit.Load() > 0 && c && u && s && !p.loading && !p.week.loading && !p.stats.loading
	})
	// Other snapshots may still be rewriting. Wait until only one is left, then give the remaining writes time to finish.
	h.until("other snapshots written", func() bool { return h.a.widgetWrites <= 1 })
	time.Sleep(300 * time.Millisecond)
	h.settle()
	if !h.a.widgetsPending() {
		t.Fatal("App quit without waiting for Random Recommendations while ratings were being fetched")
	}
	release()
	h.until("ratings fetched and snapshot written", func() bool {
		_, ok := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
		return ok && !h.a.widgetsPending()
	})
}

func TestRandomWidgetSkipsRewriteWhenRatingsUnchanged(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	notStartedWorks(h)
	fakePublicBangumi(t, h, nil)
	h.connect()
	h.until("random recommendations snapshot written", func() bool {
		s, ok := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
		return ok && len(s.Data.Items) > 0 && s.Data.Items[0].Bgm != nil && h.a.widgetWrites == 0
	})
	count := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(slices.DeleteFunc(slices.Clone(w.reloads), func(k string) bool { return k != string(widgetsnap.Random) }))
	}
	before := count()
	gen := h.a.randomGen
	// A Bangumi match loaded in Details recomputes candidate scores. If the score does not change, there should be no rewrite.
	act(func() { h.a.bangumiRev++ })()
	h.until("ratings refetch completed", func() bool { return h.a.randomGen > gen && h.a.widgetWrites == 0 })
	if n := count(); n != before {
		t.Fatalf("Unchanged ratings still caused a Random Recommendations rewrite: %d system reload requests", n-before)
	}
}

func TestRandomWidgetDropsWorkJustRead(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	notStartedWorks(h)
	fakePublicBangumi(t, h, nil)
	h.connect()
	has := func(id int) bool {
		s, _ := readKind[widgetsnap.RandomData](w, widgetsnap.Random)
		return slices.ContainsFunc(s.Data.Items, func(it widgetsnap.RandomItem) bool { return it.Manga == id })
	}
	h.until("work 6 in Random Recommendations", func() bool { return has(6) && h.a.widgetWrites == 0 })
	// Reading one page changes the library and marks Home stale. When Home reloads, write Continue Reading and remove the work from Random Picks.
	act(func() { h.a.saved(backend.Unread{Manga: 6, Count: 2}, nil, func(c *chapter) { c.lastPage = 1 }) })()
	h.until("work 6 removed from Random Recommendations after reading it", func() bool { return !has(6) && h.a.widgetWrites == 0 })
}

// WidgetKit's two .strings files bypass MyGO. Check each entry with the current single-line syntax.
// Numbered placeholders may be reordered; compare unnumbered placeholders in encounter order.
func TestWidgetCatalogFormats(t *testing.T) {
	line := regexp.MustCompile(`^"([^"]+)"\s*=\s*"(.*)";$`)
	arg := regexp.MustCompile(`%%|%([1-9][0-9]*\$)?([@d])`)
	read := func(lang string) map[string]string {
		t.Helper()
		data, err := os.ReadFile(repoPath("widgets", "Resources", lang+".lproj", "Localizable.strings"))
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]string)
		for i, s := range strings.Split(string(data), "\n") {
			s = strings.TrimSpace(s)
			if s == "" || strings.HasPrefix(s, "//") {
				continue
			}
			m := line.FindStringSubmatch(s)
			if m == nil || strings.TrimSpace(m[2]) == "" || strings.Contains(arg.ReplaceAllString(m[2], ""), "%") {
				t.Fatalf("%s line %d has an empty message or an unrecognized format: %s", lang, i+1, s)
			}
			// timeText splits on the literal %@; it does not recognize the equivalent %1$@.
			if m[1] == "status.staleLong" && (strings.Count(m[2], "%") != 1 || !strings.Contains(m[2], "%@")) {
				t.Fatalf("%s status.staleLong must contain exactly one %%@", lang)
			}
			if _, exists := out[m[1]]; exists {
				t.Fatalf("%s line %d redefines %s", lang, i+1, m[1])
			}
			var args []string
			for _, a := range arg.FindAllStringSubmatch(m[2], -1) {
				if a[0] == "%%" {
					continue
				}
				pos := a[1]
				if pos == "" {
					pos = strconv.Itoa(len(args)+1) + "$"
				}
				args = append(args, pos+a[2])
			}
			slices.Sort(args)
			out[m[1]] = strings.Join(args, ",")
		}
		return out
	}
	zh, en := read("zh-Hans"), read("en")
	if len(zh) == 0 || len(zh) != len(en) {
		t.Fatalf("Widget catalog sizes differ or are empty: Chinese %d, English %d", len(zh), len(en))
	}
	for key, want := range zh {
		if got, ok := en[key]; !ok || got != want {
			t.Errorf("English %s is missing or has the wrong format arguments: %q, want %q", key, got, want)
		}
	}
}
