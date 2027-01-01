package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"
)

func init() { pollEvery = 20 * time.Millisecond }

// Fixture: chapter 1 is fetched at library addition, chapters 4 and 5 today, and chapters 2 and 3 yesterday.
func updatesHarness(t *testing.T, mangas int) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = mangas, 5, 3
	h.fake.Now = testerNow(h.tt)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == mangas })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	return h
}

func (h *harness) shown() []string {
	u := h.a.updates
	var out []string
	for _, d := range u.build(testerNow(h.tt), h.a.updateFavorites(), h.a.updateWorks(u.rows)) {
		out = append(out, feedDayLabel(locales.In(""), d.date, testerNow(h.tt), false))
		for _, g := range d.groups {
			out = append(out, "m"+itoa(u.rows[g[0]].manga)+"x"+itoa(len(g)))
		}
	}
	return out
}

func TestUpdatesGroupedByDayAndManga(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	for _, k := range []int{4, 5} {
		c := apitest.FakeChapters(3, 5)[k-1]
		c.Read = true
		h.fake.SetChapter(c.ID, c)
	}
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && len(h.a.updates.rows) > 0 })
	want := []string{zh.FormatToday(), "m2x2", "m1x2", "m3x2", zh.FormatYesterday(), "m3x2", "m2x2", "m1x2"}
	if got := h.shown(); !slices.Equal(got, want) {
		t.Errorf("list: got %q, want %q", got, want)
	}
	if h.tt.HasText("第 1 话") {
		t.Error("Chapter 1 was listed even though it was fetched with the initial library addition")
	}
	// List short chapter names directly. Add an unread count only when some, not all, chapters are unread.
	if !h.tt.HasText("第 5 话、第 4 话") || !h.tt.HasText(joinDot("第 3 话、第 2 话", zh.UpdatesGroupUnread(1))) {
		t.Errorf("No group summary; visible text: %q", h.tt.Texts())
	}
	if h.tt.HasText(joinDot("第 5 话、第 4 话", zh.UpdatesGroupUnread(2))) {
		t.Error("An unread count was shown even though every chapter was unread")
	}
	if _, ok := h.tt.Find(zh.UpdatesNestedLabel("虚构作品 2", "第 4 话", zh.UpdatesUnread())); ok {
		t.Error("Individual chapters were listed while the group was collapsed")
	}
	h.click("虚构作品 2")
	h.tt.Advance(time.Second)
	for _, l := range []string{
		zh.UpdatesNestedLabel("虚构作品 2", "第 4 话", zh.UpdatesUnread()),
		zh.UpdatesNestedLabel("虚构作品 2", "第 5 话", zh.UpdatesUnread()),
	} {
		if _, ok := h.tt.Find(l); !ok {
			t.Errorf("Missing %s after expanding the group", l)
		}
	}
	if _, ok := h.tt.Find(zh.UpdatesNestedLabel("虚构作品 3", "第 5 话", zh.UpdatesRead())); ok {
		t.Error("Other groups expanded too")
	}
	h.click("虚构作品 2")
	h.tt.Advance(time.Second)
	if _, ok := h.tt.Find(zh.UpdatesNestedLabel("虚构作品 2", "第 4 话", zh.UpdatesUnread())); ok {
		t.Error("Clicking again did not collapse the group")
	}
}

// Unread groups sort first. Within each tier, favorites sort first and have a star before the title.
func TestUpdatesFavoritesFirstWithMark(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	for _, k := range []int{4, 5} {
		c := apitest.FakeChapters(3, 5)[k-1]
		c.Read = true
		h.fake.SetChapter(c.ID, c)
	}
	h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.Favorite) })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && len(h.a.updates.rows) > 0 })
	want := []string{zh.FormatToday(), "m1x2", "m2x2", "m3x2", zh.FormatYesterday(), "m1x2", "m3x2", "m2x2"}
	if got := h.shown(); !slices.Equal(got, want) {
		t.Errorf("list: got %q, want %q", got, want)
	}
	if _, ok := h.tt.Find(zh.LibraryFavoriteBadge()); !ok {
		t.Errorf("No Favorites star; visible text: %q", h.tt.Texts())
	}

	// After reading all of work 1's chapters for today, unread non-favorite work 2 precedes it, but read non-favorite work 3 still follows it.
	for _, k := range []int{4, 5} {
		c := h.fake.ChapterState(apitest.ChapterID(1, k))
		c.Read = true
		h.fake.SetChapter(c.ID, c)
	}
	h.a.updates.rev++
	for i := range h.a.updates.rows {
		if h.a.updates.rows[i].manga == 1 && (h.a.updates.rows[i].name == "第 4 话" || h.a.updates.rows[i].name == "第 5 话") {
			h.a.updates.rows[i].read = true
		}
	}
	wantAfterRead := []string{zh.FormatToday(), "m2x2", "m1x2", "m3x2", zh.FormatYesterday(), "m1x2", "m3x2", "m2x2"}
	if got := h.shown(); !slices.Equal(got, wantAfterRead) {
		t.Errorf("List after reading all favorites: got %q, want %q", got, wantAfterRead)
	}
}

func TestUpdatesLoadMoreWithoutDuplicates(t *testing.T) {
	h := updatesHarness(t, 40) // The server returns 200 rows; filtering the 40 initial library fetches leaves 160.
	u := h.a.updates
	h.until("fetch completion", func() bool {
		u.list.ScrollToEnd()
		return !u.hasMore() && !u.loading
	})
	seen := map[int]bool{}
	for _, r := range u.rows {
		if seen[r.id] {
			t.Fatalf("Chapter %d appeared twice", r.id)
		}
		seen[r.id] = true
	}
	if len(u.rows) != 160 {
		t.Errorf("Fetched %d chapters, want 160", len(u.rows))
	}
	if n := h.fake.Requests("UpdatesFeed"); n != 4 {
		t.Errorf("Fetched %d pages, want 4", n)
	}
}

func TestUpdatesStalePageDropped(t *testing.T) {
	h := updatesHarness(t, 40)
	u := h.a.updates
	h.fake.SetMoreDelay(100 * time.Millisecond)
	h.a.loadUpdates(u, true, updatesPage)
	h.a.loadUpdates(u, false, updatesPage)
	h.until("refetch completed", func() bool { return !u.loading })
	time.Sleep(200 * time.Millisecond)
	h.drain("processing completed", func() bool { return true })
	if u.raw != updatesPage {
		t.Errorf("A stale next page was appended after refetching: server supplied %d entries, want %d", u.raw, updatesPage)
	}
}

func (h *harness) expandGroup(title string) {
	h.t.Helper()
	h.click(title)
	h.tt.Advance(time.Second)
}

func TestReadFromUpdatesReturnsToUpdates(t *testing.T) {
	h := updatesHarness(t, 3)
	h.expandGroup("虚构作品 1")
	h.click(zh.UpdatesNestedLabel("虚构作品 1", "第 5 话", zh.UpdatesUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 5 话") })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Updates", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.UpdatesCheck()) })
	if h.a.detail != nil {
		t.Error("Returning from the reader to Updates left a details page in the library")
	}
	h.until("mark as read", func() bool {
		for _, r := range h.a.updates.rows {
			if r.id == apitest.ChapterID(1, 5) {
				return r.read
			}
		}
		return false
	})
	if m := h.a.mangaByID(1); m.unread != 3 {
		t.Errorf("Unread chapters for title 1 in the library: got %d, want 3", m.unread)
	}
}

// An undecodable push logs at most 200 payload characters without ending the running check.
// A subsequent valid push on the same connection must still be handled.
func TestUpdatesMalformedPushLoggedAndKeptRunning(t *testing.T) {
	var logged syncBuffer
	oldLog := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(oldLog) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // Stop the hijacked connection even if an assertion fails.
	allowBad, badProcessed, allowGood := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var sockets atomic.Int32
	socketErr := make(chan error, 1)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.fake.CheckTime = time.Hour // Polling must not complete the round; the valid push must do it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			if sockets.Add(1) != 1 {
				http.Error(w, "Only the first subscription may deliver events", http.StatusConflict)
				return
			}
			if err := serveMalformedPush(ctx, w, r, allowBad, badProcessed, allowGood); err != nil && ctx.Err() == nil {
				socketErr <- err
			}
			return
		}
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.until("check started", func() bool {
		if h.a.job == nil || !h.a.job.running {
			if r, ok := h.tt.Find(zh.UpdatesCheck()); ok {
				h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			}
			h.tt.Frame()
		}
		return h.a.job != nil && h.a.job.running
	})
	// Send the malformed event only after the check starts. Locate its line by the
	// synthetic payload, independent of timestamps and the diagnostic wording.
	close(allowBad)
	var reason, payload string
	h.until("malformed push event logged", func() bool {
		for _, line := range strings.Split(logged.String(), "\n") {
			if before, after, ok := strings.Cut(line, malformedPushPrefix); ok {
				reason, payload = before, malformedPushPrefix+after
				return true
			}
		}
		return false
	})
	if !strings.Contains(reason, "cannot unmarshal string") || !strings.Contains(reason, "type bool") {
		t.Fatalf("Malformed push log did not preserve the JSON type error: %q", reason)
	}
	// fmt's string precision counts Unicode code points, not UTF-8 bytes.
	want := string([]rune(malformedPushData)[:200])
	if payload != want {
		t.Fatalf("Logged payload = %q, want exactly its first 200 Unicode characters: %q", payload, want)
	}
	// The client's protocol pong proves it has finished handling the bad event
	// and is still reading from the original subscription.
	h.until("original subscription processes bad push", func() bool {
		select {
		case err := <-socketErr:
			t.Fatalf("Original subscription failed: %v", err)
		case <-badProcessed:
			return true
		default:
		}
		return false
	})
	if h.a.job == nil || !h.a.job.running {
		t.Fatal("An undecodable push event changed the update check state")
	}
	close(allowGood)
	h.until("valid push completes all three checks", func() bool {
		return h.a.job != nil && !h.a.job.running && h.a.job.done == 3 && h.a.job.total == 3
	})
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// An otherwise valid JSON push whose long, multibyte isRunning string cannot decode as a bool.
const malformedPushPrefix = `{"libraryUpdateStatusChanged":{"jobsInfo":{"isRunning":"`

var malformedPushData = malformedPushPrefix + strings.Repeat("章", 400) + `","finishedJobs":1,"totalJobs":3}}}`

// serveMalformedPush sends both gated events on one verified graphql-transport-ws subscription.
func serveMalformedPush(ctx context.Context, w http.ResponseWriter, r *http.Request, allowBad <-chan struct{}, badProcessed chan<- struct{}, allowGood <-chan struct{}) error {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != "graphql-transport-ws" {
		return fmt.Errorf("unexpected WebSocket subprotocol: %q", conn.Subprotocol())
	}
	type message struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Payload struct {
			Query string `json:"query"`
		} `json:"payload"`
	}
	read := func(want string) (message, error) {
		var m message
		kind, payload, err := conn.Read(ctx)
		if err != nil {
			return m, err
		}
		if kind != websocket.MessageText {
			return m, fmt.Errorf("expected text WebSocket frame, got %v", kind)
		}
		if err := json.Unmarshal(payload, &m); err != nil {
			return m, err
		}
		if m.Type != want {
			return m, fmt.Errorf("expected %s message, got %q", want, m.Type)
		}
		return m, nil
	}
	send := func(body string) error { return conn.Write(ctx, websocket.MessageText, []byte(body)) }
	if _, err := read("connection_init"); err != nil {
		return err
	}
	if err := send(`{"type":"connection_ack"}`); err != nil {
		return err
	}
	sub, err := read("subscribe")
	if err != nil {
		return err
	}
	if sub.ID != "1" || sub.Payload.Query != suwayomi.LibraryUpdateStatus_Operation {
		return fmt.Errorf("unexpected library-update subscription (id %q)", sub.ID)
	}
	select {
	case <-allowBad:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := send(`{"id":"1","type":"next","payload":{"data":` + malformedPushData + `}}`); err != nil {
		return err
	}
	if err := send(`{"type":"ping"}`); err != nil {
		return err
	}
	if _, err := read("pong"); err != nil {
		return err
	}
	close(badProcessed)
	select {
	case <-allowGood:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := send(`{"id":"1","type":"next","payload":{"data":{"libraryUpdateStatusChanged":{"jobsInfo":{"isRunning":false,"finishedJobs":3,"totalJobs":3}}}}}`); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

// An idle status requested before the check but answered during its start must not hide that the check is running.
func TestCheckUpdatesOutlastsEarlierIdleStatus(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		t.Run(fmt.Sprintf("reconnect=%t", reconnect), func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.CheckTime = time.Hour
			held := func(op string) func() bool {
				return func() bool { n, _ := h.fake.Held(op); return n == 1 }
			}
			var releaseStatus func()
			if reconnect {
				h.connect()
				h.until("first status", func() bool { return h.a.job != nil })
				releaseStatus = h.fake.Hold("UpdateStatus")
				h.a.catchUp()
			} else {
				releaseStatus = h.fake.Hold("UpdateStatus")
				h.connect()
			}
			defer releaseStatus()
			h.until("status requested", held("UpdateStatus"))
			h.click(zh.NavUpdates())
			h.until("updates list", func() bool { return !h.a.updates.loading && h.tt.HasText(zh.UpdatesCheck()) })
			releaseStart := h.fake.Hold("UpdateLibrary")
			defer releaseStart()
			h.click(zh.UpdatesCheck())
			h.until("check requested", held("UpdateLibrary"))
			releaseStatus()
			h.until("idle status handled", func() bool { return h.a.inflight.Load() == 1 })
			releaseStart()
			h.drain("check reply", func() bool { return !h.a.updateStarting })
			if h.a.job == nil || !h.a.job.running {
				t.Fatalf("the server started a check, but the app shows %+v", h.a.job)
			}
		})
	}
}

func TestCheckUpdatesRefreshesWithoutRefetchingCovers(t *testing.T) {
	h := updatesHarness(t, 3)
	h.until("cover", func() bool {
		for _, m := range h.a.mangas {
			if m.image == nil {
				return false
			}
		}
		return true
	})
	images, feeds, libs := h.fake.ImageRequests(), h.fake.Requests("UpdatesFeed"), h.fake.Requests("Library")
	revision := h.a.libraryRev
	h.click(zh.UpdatesCheck())
	h.until("check started", func() bool { return h.tt.HasText(zh.UpdatesCheckProgress(0, 3)) })
	// The fake server does not push updates, so the client learns completion by polling.
	h.until("checks completed", func() bool {
		return h.a.job != nil && !h.a.job.running && h.fake.Requests("UpdatesFeed") > feeds &&
			h.fake.Requests("Library") > libs && h.a.libraryRev > revision && !h.a.updates.loading
	})
	h.until("check time", func() bool {
		return h.tt.HasText(zh.UpdatesLastCheck(zh.FormatJustNow())) && h.tt.HasText(zh.NavLiveOffline())
	})
	time.Sleep(50 * time.Millisecond)
	h.drain("view", func() bool { return true })
	if n := h.fake.ImageRequests(); n != images {
		t.Errorf("Reloading the library downloaded %d covers again", n-images)
	}
	for _, m := range h.a.mangas {
		if m.image == nil {
			t.Errorf("The cover for %s was not reused", m.title)
		}
	}
}

func TestUpdatesSkipPastNewlyAddedSeries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Added, h.fake.AddedChapters = 3, 70
	h.fake.Now = testerNow(h.tt)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("later updates", func() bool { return h.tt.HasText("虚构作品 1") })
	for _, r := range h.a.updates.rows {
		if r.manga == 3 {
			t.Fatalf("Chapter %d was listed even though it was fetched when the title was added", r.id)
		}
	}
}

func TestUpdatesBarSticksAndStaysClickable(t *testing.T) {
	h := updatesHarness(t, 10)
	h.tt.Resize(float32(1280), float32(800))
	feeds := h.fake.Requests("UpdateLibrary")
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 600, false, 0)
	h.tt.Advance(time.Second)
	u := h.a.updates
	h.until("sticky header", func() bool { return u.bar.stuck(&u.list) })
	if r, ok := h.tt.Find(zh.UpdatesCheck()); !ok || r.Y > dragH {
		t.Fatalf("After becoming sticky, Check for updates is at %+v; it should be within %d of the top", r, dragH)
	}
	h.click(zh.UpdatesCheck())
	h.until("check started", func() bool { return h.fake.Requests("UpdateLibrary") > feeds && h.tt.HasText(zh.UpdatesChecking()) })
}

func TestUpdatesContextMenuOpensDetail(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.UpdatesViewDetails())
	h.until("detail page", func() bool {
		return h.a.shownDetail() != nil && h.a.detail.m.id == 2 && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates()))
	})
}

func TestUpdatesLoadMoreFailureShownAtBottom(t *testing.T) {
	h := updatesHarness(t, 40)
	u := h.a.updates
	u.err = func(locales.Messages) string { return "更新载入失败：虚构的错误" } // Inject the error because the fake server cannot fail only pagination.
	u.errNext = true
	h.until("scroll to bottom", func() bool {
		u.list.ScrollToEnd()
		r, ok := h.tt.Find(zh.CommonRetry())
		return ok && r.Y > 0 && r.Y+r.H < 700
	})
	if !h.tt.HasText("更新载入失败：虚构的错误") {
		t.Error("Missing failure reason at the bottom")
	}
}

// The fake server has two chapters per work per day. Replace the list directly to exercise a longer group.
func (h *harness) setUpdates(rows ...update) {
	u := h.a.updates
	act(func() {
		u.rows, u.next = rows, ""
		u.rev++
	})()
	h.tt.Frame()
}

func TestUpdatesManyChaptersExpand(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 8, 3
	h.fake.Now = testerNow(h.tt)
	act(func() { h.a.cfg.Reading = "ltr" })()
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 1 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	at := testerNow(h.tt).Unix() - 60
	var rows []update
	for k := 8; k >= 2; k-- {
		rows = append(rows, update{apitest.ChapterID(1, k), 1, "第 " + itoa(k) + " 话", "虚构作品 1", "虚构图源", "", "", at, k == 2, false, 0})
	}
	h.setUpdates(rows...)
	if !h.tt.HasText(joinDot(zh.UpdatesGroupSummary("第 8 话", 7), zh.UpdatesGroupUnread(6))) || !h.tt.HasText("7") {
		t.Fatalf("Incorrect group summary or chapter count; visible text: %q", h.tt.Texts())
	}
	h.expandGroup("虚构作品 1")
	for k := 2; k <= 8; k++ {
		state := zh.UpdatesUnread()
		if k == 2 {
			state = zh.UpdatesRead()
		}
		if _, ok := h.tt.Find(zh.UpdatesNestedLabel("虚构作品 1", "第 "+itoa(k)+" 话", state)); !ok {
			t.Errorf("Chapter %d was missing after expanding the group", k)
		}
	}
	h.click(zh.UpdatesNestedLabel("虚构作品 1", "第 8 话", zh.UpdatesUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 8 话") })
}

func TestUpdatesSingleChapterReadsDirectly(t *testing.T) {
	h := updatesHarness(t, 1)
	at := testerNow(h.tt).Unix() - 60 // Read once: the test clock follows real time and may cross a minute before the check.
	h.setUpdates(update{apitest.ChapterID(1, 4), 1, "第 4 话", "虚构作品 1", "虚构图源", "", "", at, false, false, 0})
	if !h.tt.HasText("第 4 话") || h.tt.HasText(zh.UpdatesGroupSummary("第 4 话", 1)) {
		t.Fatalf("The single chapter was not shown directly; visible text: %q", h.tt.Texts())
	}
	if !slices.ContainsFunc(h.tt.Texts(), func(s string) bool {
		return s == "虚构图源 · "+time.Unix(at, 0).Format("15:04")
	}) {
		t.Errorf("The third row is missing the source and time; visible text: %q", h.tt.Texts())
	}
	h.click("虚构作品 1")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 4 话") })
}

func TestUpdatesCoverOpensDetailAndFliesBack(t *testing.T) {
	heavyTest(t)
	h := updatesHarness(t, 3)
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // Disable reduced motion, the test default, to verify the cover flight.
	h.click(zh.FeedDetailsFor("虚构作品 2"))
	h.tt.Frame()
	if f := h.a.flight; f == nil || !f.toDetail || f.m.id != 2 || f.from.W != feedCoverW {
		t.Fatalf("The cover did not animate into the details page: %+v", f)
	}
	h.until("detail page", func() bool {
		return h.a.shownDetail() != nil && h.a.detail.m.id == 2 && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates()))
	})
	if h.a.screen == screenReader {
		t.Fatal("Clicking the cover opened the reader")
	}
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.section != sectionUpdate || h.a.detail != nil {
		t.Fatalf("Did not return to Updates: %v", h.a.section)
	}
	f := h.a.flight
	if f == nil || f.toDetail || f.section != sectionUpdate || f.to.W != feedCoverW {
		t.Fatalf("The cover did not animate back to its original cell: %+v", f)
	}
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.a.flight != nil {
		t.Error("The cover remained after its flight finished")
	}
}

func TestUpdatesNarrowWindowOneColumn(t *testing.T) {
	h := updatesHarness(t, 3)
	cols := func() int {
		n := 0
		for _, ln := range h.a.updates.lines {
			if ln.from >= 0 {
				n = max(n, ln.to-ln.from)
			}
		}
		return n
	}
	h.tt.Resize(float32(1280), float32(800))
	h.until("two columns", func() bool { return cols() == 2 })
	h.tt.Resize(float32(860), float32(700))
	h.until("one column", func() bool { return cols() == 1 })
	h.tt.Resize(float32(2000), float32(1000))
	h.until("three columns on a large screen", func() bool { return cols() == 3 })
}

func TestFeedCols(t *testing.T) {
	for w, want := range map[float32]int{576: 1, 816: 2, 1300: 3, 1764: 3, 2300: 3} {
		if got := feedColsFor(w); got != want {
			t.Errorf("content width %v: got %d columns, want %d", w, got, want)
		}
		if n := feedColsFor(w); n > 1 && (w-float32(n-1)*feedGapX)/float32(n) < feedCellMin {
			t.Errorf("content width %v with %d columns makes each cell narrower than %d", w, n, feedCellMin)
		}
	}
}

// Match the web client: neither marking nor downloading opens the reader. A queued download shows progress and becomes downloaded after it leaves the queue.
func TestUpdatesRowMarkAndDownload(t *testing.T) {
	h := updatesHarness(t, 1)
	h.fake.SetQueue(nil)
	h.expandGroup("虚构作品 1")
	id := apitest.ChapterID(1, 5)
	row := func() update {
		for _, r := range h.a.updates.rows {
			if r.id == id {
				return r
			}
		}
		t.Fatalf("Chapter 5 was missing from Updates")
		return update{}
	}
	read := row().read
	mark, undo := zh.UpdatesMarkLabel("虚构作品 1", "第 5 话", zh.UpdatesMarkRead()), zh.UpdatesMarkLabel("虚构作品 1", "第 5 话", zh.UpdatesMarkUnread())
	if read {
		mark, undo = undo, mark
	}
	h.click(mark)
	h.until("read state written to the server", func() bool { return h.fake.ChapterState(id).Read != read && row().read != read })
	if h.a.reader != nil {
		t.Fatal("Clicking the row's Mark as read action opened the reader")
	}
	if _, ok := h.tt.Find(undo); !ok {
		t.Errorf("After marking, the button did not change to %s; visible text: %q", undo, h.tt.Texts())
	}

	h.click(zh.UpdatesEnqueueLabel("虚构作品 1", "第 5 话"))
	h.until("chapter queued for download", func() bool { return h.tt.HasText(zh.UpdatesQueued()) })
	if h.a.reader != nil {
		t.Fatal("Clicking Download opened the reader")
	}
	h.fake.FinishDownload(id, false)
	h.until("Downloaded status after the download finishes", func() bool {
		h.tt.Advance(50 * time.Millisecond)
		_, ok := h.tt.Find(zh.UpdatesDownloaded())
		return row().downloaded && ok
	})
}

// A download counts as complete whether it stays in the queue as FINISHED or leaves it.
func TestUpdatesDownloadFinished(t *testing.T) {
	heavyTest(t)
	// Use the idle polling interval when the queue has no active downloads.
	was := downloadsIdlePoll
	downloadsIdlePoll = 20 * time.Millisecond
	t.Cleanup(func() { downloadsIdlePoll = was })
	for _, stay := range []bool{true, false} {
		h := updatesHarness(t, 1)
		h.fake.SetQueue(nil)
		h.expandGroup("虚构作品 1")
		id := apitest.ChapterID(1, 4)
		h.click(zh.UpdatesEnqueueLabel("虚构作品 1", "第 4 话"))
		h.until("chapter queued for download", func() bool { return h.tt.HasText(zh.UpdatesQueued()) })
		h.fake.FinishDownload(id, stay)
		h.until("Downloaded status after the download finishes", func() bool {
			h.tt.Advance(50 * time.Millisecond)
			for _, r := range h.a.updates.rows {
				if r.id == id {
					_, ok := h.tt.Find(zh.UpdatesDownloaded())
					return r.downloaded && ok
				}
			}
			return false
		})
		if h.tt.HasText(zh.UpdatesQueued()) {
			t.Errorf("stay=%v: the finished download is still shown as queued", stay)
		}
	}
}

// Detect a completed download even if it entered and left the queue before the client observed it.
func TestUpdatesDownloadFinishedBeforeQueueSeen(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 5, 3
	h.fake.Now = testerNow(h.tt)
	h.fake.Queue = []apitest.Download{}
	id := apitest.ChapterID(1, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		h.fake.ServeHTTP(w, r)
		if req.OperationName == "EnqueueDownloads" {
			h.fake.FinishDownload(id, false)
		}
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 1 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.expandGroup("虚构作品 1")
	h.click(zh.UpdatesEnqueueLabel("虚构作品 1", "第 4 话"))
	h.until("Downloaded status even without a visible queue entry", func() bool {
		h.tt.Advance(50 * time.Millisecond)
		for _, r := range h.a.updates.rows {
			if r.id == id {
				return r.downloaded
			}
		}
		return false
	})
}

func TestMangaByIDIndexFollowsLibraryChanges(t *testing.T) {
	a := &app{}
	m1, m2, m3 := &manga{id: 1}, &manga{id: 2}, &manga{id: 3}
	a.mangas = []*manga{m1, m2}
	if a.mangaByID(2) != m2 || a.mangaByID(3) != nil {
		t.Fatal("The initial lookup was incorrect")
	}
	a.mangas = append(a.mangas, m3)
	if a.mangaByID(3) != m3 {
		t.Fatal("Lookup failed after appending an entry")
	}
	a.mangas = slices.DeleteFunc(a.mangas, func(m *manga) bool { return m.id == 1 })
	if a.mangaByID(1) != nil || a.mangaByID(3) != m3 {
		t.Fatal("The index did not update after deletion")
	}
	a.mangas[0], a.mangas[1] = a.mangas[1], a.mangas[0]
	if a.mangaByID(2) != m2 || a.mangaByID(3) != m3 {
		t.Fatal("The index did not update after an in-place reorder")
	}
	a.mangas = []*manga{m1}
	if a.mangaByID(1) != m1 || a.mangaByID(2) != nil {
		t.Fatal("The index did not update after replacing the entire list")
	}
}

func TestUpdatesLanguageChangeKeepsExpandedGroup(t *testing.T) {
	h := updatesHarness(t, 1)
	at := testerNow(h.tt).Unix()
	h.setUpdates(
		update{id: 8101, manga: 1, name: "Chapter 2", title: "Example manga", fetched: at},
		update{id: 8102, manga: 1, name: "Chapter 1", title: "Example manga", fetched: at},
	)
	h.expandGroup("Example manga")
	h.tt.SetLocale("en")
	if h.a.section != sectionUpdate || !h.tt.HasText("Today") {
		t.Fatalf("Switching languages did not leave the view on the English Updates page: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find("Example manga, Chapter 1, Unread"); !ok {
		t.Fatalf("The expanded group was not preserved after switching languages: %q", h.tt.Texts())
	}
}

// Reconnects can first report completion and then restart the check. Each restart must replace the old polling chain rather than add another.
func TestUpdatePollingDoesNotMultiplyPerReconnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.CheckTime = 2, time.Hour
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 2 })
	h.post(h.a.checkUpdates)
	h.until("check started", func() bool { return h.a.job != nil && h.a.job.running })
	for range 3 {
		h.post(func() {
			h.a.jobChanged(updateJob{})
			h.a.jobChanged(updateJob{running: true, total: 2})
		})
	}
	// Allow outstanding requests and the next timer tick of each superseded chain to pass before measuring.
	h.runFor(5 * pollEvery)
	// A chain has at most one UpdateStatus request in flight. Hold server replies to count active chains.
	// Counting requests in a real-time window is unreliable: each poll makes a round trip, so machine load changes the count.
	release := h.fake.Hold("UpdateStatus")
	t.Cleanup(release)
	h.until("poll request reached the server", func() bool { waiting, _ := h.fake.Held("UpdateStatus"); return waiting > 0 })
	h.runFor(5 * pollEvery)
	if waiting, _ := h.fake.Held("UpdateStatus"); waiting != 1 {
		t.Errorf("After 3 reconnects, %d polls were running at once", waiting)
	}
}

// A library change while Updates is open should reload the stale feed without leaving and reopening it.
func TestUpdatesReloadsWhileShownAfterChange(t *testing.T) {
	h := updatesHarness(t, 3)
	reqs := h.fake.Requests("UpdatesFeed")
	h.post(func() {
		h.a.changes.Change = backend.Change{Manga: []int{1}}
		h.a.applyChanges()
	})
	h.until("updates refetched", func() bool { return h.fake.Requests("UpdatesFeed") > reqs && !h.a.updates.loading })
}

// If Updates stays open past midnight, the 「今天」 group should become 「昨天」 without reopening the page.
func TestUpdatesDayLabelsTurnAtMidnight(t *testing.T) {
	heavyTest(t)
	h := updatesHarness(t, 3)
	h.settle()
	if !h.hasTextLike(zh.FormatToday(), "") {
		t.Fatalf("Today was missing at the start; UI text: %q", h.tt.Texts())
	}
	now := testerNow(h.tt)
	h.tt.Advance(localDay(now).AddDate(0, 0, 1).Sub(now) + time.Minute)
	h.tt.Frame()
	if h.hasTextLike(zh.FormatToday(), "") || !h.hasTextLike(zh.FormatYesterday(), "") {
		t.Fatalf("The date did not change after midnight; UI text: %q", h.tt.Texts())
	}
}

func TestUpdatesTitleAlignedWithOrWithoutDot(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	for _, k := range []int{4, 5} {
		c := apitest.FakeChapters(3, 5)[k-1]
		c.Read = true
		h.fake.SetChapter(c.ID, c)
	}
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && len(h.a.updates.rows) > 0 })
	h.settle()
	// Today, 「虚构作品 2」 has unread chapters and a dot, while 「虚构作品 3」 is fully read and has no dot.
	for _, title := range []string{"虚构作品 2", "虚构作品 3"} {
		name, ok := h.tt.Find(title)
		cover, ok2 := h.tt.Find(zh.FeedDetailsFor(title))
		if !ok || !ok2 {
			t.Fatalf("Could not find the title or cover for %s", title)
		}
		if gap := name.X - (cover.X + cover.W); gap < feedGutter-0.5 || gap > feedGutter+0.5 {
			t.Errorf("Title spacing for %s: got %v from the cover, want %v; the unread dot should not move the title", title, gap, feedGutter)
		}
	}
}

func TestGroupSummaryListsShortNamesOnly(t *testing.T) {
	u := &updates{}
	for _, n := range []string{"第 9 话", "第 8 话", "第 7 话", "第 6 话", "番外 · 浮空城里那个很长很长很长的副标题"} {
		u.rows = append(u.rows, update{name: n})
	}
	cases := []struct {
		g      []int
		unread int
		want   string
	}{
		{[]int{0, 1}, 2, "第 9 话、第 8 话"},
		{[]int{0, 1, 2}, 1, joinDot("第 9 话、第 8 话、第 7 话", zh.UpdatesGroupUnread(1))},
		{[]int{0, 1, 2, 3}, 4, zh.UpdatesGroupSummary("第 9 话", 4)},
		{[]int{4, 0}, 0, zh.UpdatesGroupSummary("番外 · 浮空城里那个很长很长很长的副标题", 2)},
	}
	for _, c := range cases {
		if got := groupSummary(zh, u, c.g, c.unread); got != c.want {
			t.Errorf("groupSummary(%v, %d) = %q, want %q", c.g, c.unread, got, c.want)
		}
	}
}

// The summary collapses plain matching numbers across sources (for example 「第 N 话」), but keeps subtitles, same-source entries, and different numbers separate.
func TestGroupSummaryMergesSameChapterAcrossSources(t *testing.T) {
	u := &updates{rows: []update{
		{manga: 2, name: "第 12 话", title: "潮汐 重制"},
		{manga: 1, name: "第11话", title: "潮汐"},
		{manga: 2, name: "第 11 话", title: "潮汐 重制"},
		{manga: 2, name: "第 11 话 归港", title: "潮汐 重制"},
		{manga: 1, name: "第11话", title: "潮汐"},
	}}
	cases := []struct {
		g    []int
		want string
	}{
		{[]int{0, 1, 2}, "第 12 话、第11话"},
		{[]int{1, 3}, "第11话、第 11 话 归港"}, // A subtitle prevents deduplication.
		{[]int{1, 4}, "第11话、第11话"},      // Two chapters from the same source stay separate.
	}
	for _, c := range cases {
		if got := groupSummary(zh, u, c.g, 0); got != c.want {
			t.Errorf("groupSummary(%v) = %q, want %q", c.g, got, c.want)
		}
	}
}

func TestUpdatesExpandedCondensesSummaryAndNoDupLive(t *testing.T) {
	h := updatesHarness(t, 1)
	// Collapsed group shows chapter summary "第 5 话、第 4 话"
	if !h.tt.HasText("第 5 话、第 4 话") {
		t.Fatalf("collapsed group missing chapter summary: %v", h.tt.Texts())
	}
	// Header should not duplicate live offline text (only sidebar has it)
	checkBtn, ok := h.tt.Find(zh.UpdatesCheck())
	if !ok {
		t.Fatal("missing UpdatesCheck button")
	}
	if liveBox, ok := h.tt.Find(zh.NavLiveOffline()); ok && liveBox.X > checkBtn.X-900 && liveBox.Y < checkBtn.Y+checkBtn.H+10 {
		if liveBox.X > 260 {
			t.Errorf("updates header should not duplicate NavLiveOffline: %+v", liveBox)
		}
	}
	// Click the group trigger containing 第 5 话、第 4 话
	h.click("第 5 话、第 4 话")
	h.until("expanded", func() bool {
		return !h.tt.HasText("第 5 话、第 4 话") && h.tt.HasText(zh.UpdatesChapterCount(2))
	})
}

// An unrelated touch, as a cover arriving or the download queue polled while
// the page shows, leaves the rows in view as they are: remaking them all on
// each one made scrolling this page stutter.
func TestUpdatesRowsKeptOnUnrelatedTouch(t *testing.T) {
	h := updatesHarness(t, 40)
	h.tt.Resize(float32(1280), float32(800))
	h.tt.Advance(time.Second)
	before := h.tt.Stats()
	touch()
	h.tt.Frame()
	got := h.tt.Stats()
	if made, shaped := got.Made-before.Made, got.Shaped-before.Shaped; made != 0 || shaped != 0 {
		t.Errorf("A touch with nothing changed made %d nodes and shaped %d texts on the updates page, want none", made, shaped)
	}
}

func TestUpdatesSingleRowKeyboardAndNestedActions(t *testing.T) {
	// Two chapters per work: chapter 1 is filtered as the initial library fetch, leaving a single update row (chapter 2) per work.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 3
	h.fake.Now = testerNow(h.tt)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 2 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })

	u := h.a.updates
	singleRowLabel := func() (string, update) {
		t.Helper()
		now := testerNow(h.tt)
		_, days := h.a.updateDays(u)
		for _, d := range days {
			for _, g := range d.groups {
				if len(g) == 1 && u.rows[g[0]].manga == 1 {
					ch := u.rows[g[0]]
					state := zh.UpdatesUnread()
					if ch.read {
						state = zh.UpdatesRead()
					}
					day := feedDayLabel(zh, d.date, now, false)
					at := time.Unix(ch.fetched, 0).In(now.Location()).Format("15:04")
					return zh.UpdatesEntryLabel(ch.title, ch.name, state, day, at), ch
				}
			}
		}
		t.Fatalf("missing single update row for work 1: %+v", u.rows)
		return "", update{}
	}
	rowLabel, ch := singleRowLabel()

	info, ok := h.tt.AccessByRole(ui.RoleListItem, rowLabel)
	if !ok {
		t.Fatalf("single update row missing RoleListItem with label %q", rowLabel)
	}

	tabTo := func(role ui.AccessRole, label string) ui.AccessInfo {
		t.Helper()
		var seen []string
		for range 80 {
			h.tt.Key(0, ui.KeyTab)
			for _, a := range h.tt.AccessAll() {
				if a.Focused {
					seen = append(seen, fmt.Sprintf("%d:%q", a.Role, a.Name))
					if a.Role == role && a.Name == label {
						return a
					}
				}
			}
		}
		t.Fatalf("Tab never reached %v %q; focused=%v", role, label, seen)
		return ui.AccessInfo{}
	}

	// Tab reaches the row and Enter opens the chapter once without double activation.
	info = tabTo(ui.RoleListItem, rowLabel)
	if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("focused update row has empty bounds: %+v", info.Bounds)
	}
	pagesBefore := h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader opened via Enter", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(ch.title, ch.name))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Enter on update row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to Updates", func() bool { return h.a.screen == screenMain && h.a.section == sectionUpdate && !h.a.updates.loading })

	// Space activates on key release (not key press) and opens the chapter once without double activation.
	rowLabel, ch = singleRowLabel()
	tabTo(ui.RoleListItem, rowLabel)
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.KeyPress(0, ui.KeySpace)
	h.tt.Frame()
	if h.a.screen == screenReader {
		t.Fatal("Space keydown opened the reader before key release")
	}
	h.tt.KeyRelease(0, ui.KeySpace)
	h.tt.Frame()
	h.until("reader opened via Space", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(ch.title, ch.name))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Space on update row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to Updates", func() bool { return h.a.screen == screenMain && h.a.section == sectionUpdate && !h.a.updates.loading })

	// The rows reload on return, which would swallow a key pressed before it.
	h.until("rows reloaded", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()

	// Nested secondary action (mark read/unread) must not trigger the row's primary reader action.
	rowLabel, ch = singleRowLabel()
	wantRead := !ch.read
	tip := zh.UpdatesMarkRead()
	if ch.read {
		tip = zh.UpdatesMarkUnread()
	}
	markLabel := zh.UpdatesMarkLabel(ch.title, ch.name, tip)
	tabTo(ui.RoleButton, markLabel)
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeyEnter)
	// The answer rebuilds the row, which would swallow a key pressed before it.
	h.until("chapter mark toggled", func() bool {
		return h.fake.ChapterState(ch.id).Read == wantRead && h.a.inflight.Load() == 0
	})
	h.settle()
	if h.a.screen != screenMain || h.a.reader != nil || h.fake.Requests("ChapterPages") != pagesBefore {
		t.Errorf("activating nested mark button also triggered primary row action: screen=%v reader=%v pages=%d", h.a.screen, h.a.reader, h.fake.Requests("ChapterPages")-pagesBefore)
	}

	// Nested cover button opens details without triggering the row's primary reader action.
	coverLabel := zh.FeedDetailsFor(ch.title)
	tabTo(ui.RoleButton, coverLabel)
	h.tt.Key(0, ui.KeySpace)
	h.until("detail opened from nested cover", func() bool { return h.a.detail != nil && h.a.detail.m.id == ch.manga })
	if h.a.screen != screenMain || h.a.reader != nil {
		t.Errorf("activating nested cover button also opened the reader: screen=%v reader=%v", h.a.screen, h.a.reader)
	}
}
