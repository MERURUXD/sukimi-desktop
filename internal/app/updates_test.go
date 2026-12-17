package app

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func init() { pollEvery = 20 * time.Millisecond }

// 假数据：第 1 话为入库时抓取，第 4、5 话为今天，第 2、3 话为昨天。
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
	for _, d := range u.build(testerNow(h.tt), h.a.updateFavorites(), h.a.updateWorks()) {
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
	// 话名短时直接列出；全部未读不再补「N 话未读」，读过一部分才补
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

// 特别关心排在同级（未读 / 已读）最前，未读优先于已读，标题前带星标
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

	// 今天把特别关心（作品 1）也全部标为已读后，未读的普通作品（作品 2）应排在它前面，它仍排在已读普通作品（作品 3）前面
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
	h := updatesHarness(t, 40) // 共 200 条，剔除入库时抓取的 40 条后余 160 条
	u := h.a.updates
	h.until("fetch completion", func() bool {
		u.list.ScrollToEnd()
		return !u.more && !u.loading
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

// 推送载荷解不开时只记日志（载荷截断到 200 字节），不能当成「没在检查」把轮次结束掉；
// 同一连接上随后能解开的推送照常算数。
func TestUpdatesMalformedPushLoggedAndKeptRunning(t *testing.T) {
	var logged syncBuffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			serveMalformedPush(t, w, r)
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
	// 订阅一连上就推了畸形的第一条：日志要记下原因（类型对不上），载荷只留前 200 字节；
	// 检查还在进行说明它没被当成轮次结束
	h.until("malformed push event logged", func() bool { return strings.Contains(logged.String(), "更新状态推送解不开") })
	s := logged.String()
	for _, line := range strings.Split(s, "\n") {
		if rest, ok := strings.CutPrefix(line, "更新状态推送解不开："); ok && (!strings.Contains(rest, "cannot unmarshal") || strings.Contains(rest, pushMarker[380:])) {
			t.Fatalf("Malformed push log should include the reason and only the first 200 payload bytes: %q", line)
		}
	}
	if h.a.job == nil || !h.a.job.running {
		t.Fatal("An undecodable push event changed the update check state")
	}
	h.until("checks completed", func() bool { return !h.a.job.running })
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

// pushMarker 填进畸形推送的 isRunning 字段，让载荷长过日志截断的 200 字节：帧仍是合法 JSON，
// 只是 isRunning 是字符串，解到结构体时才报类型不匹配。
var pushMarker = strings.Repeat("MARK", 100)

// serveMalformedPush 按 graphql-transport-ws 完成握手，收到订阅请求后连推两条：
// 第一条 data 比 200 字节还长且解不开，第二条能解开（3 部检查完）。出错只记下让断言在主 goroutine 里做。
func serveMalformedPush(t *testing.T, w http.ResponseWriter, r *http.Request) {
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Errorf("Connection upgrade failed: %v", err)
		return
	}
	defer conn.Close()
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: graphql-transport-ws\r\n\r\n",
		base64.StdEncoding.EncodeToString(sum[:]))
	send := func(payload string) error {
		frame := []byte{0x81}
		switch n := len(payload); {
		case n < 126:
			frame = append(frame, byte(n))
		case n < 1<<16:
			frame = append(frame, 126, byte(n>>8), byte(n))
		}
		_, err := conn.Write(append(frame, payload...))
		return err
	}
	if send(`{"type":"connection_ack"}`) != nil {
		return
	}
	// 客户端发 subscribe 的那一帧带掩码：两字节头 + 四字节掩码
	var head [2]byte
	if _, err := io.ReadFull(rw, head[:]); err != nil {
		return
	}
	bad := `{"id":"1","type":"next","payload":{"data":{"libraryUpdateStatusChanged":{"jobsInfo":{"isRunning":"` +
		pushMarker + `","finishedJobs":1,"totalJobs":3}}}}}`
	good := `{"id":"1","type":"next","payload":{"data":{"libraryUpdateStatusChanged":{"jobsInfo":{"isRunning":false,"finishedJobs":3,"totalJobs":3}}}}}`
	if send(bad) != nil {
		return
	}
	send(good)
	select {
	case <-r.Context().Done():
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
	// 假服务端没有推送，靠轮询知道检查完了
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
	u.err = func(locales.Messages) string { return "更新载入失败：虚构的错误" } // 假服务端不支持仅让翻页失败，直接注入错误状态
	h.until("scroll to bottom", func() bool {
		u.list.ScrollToEnd()
		r, ok := h.tt.Find(zh.CommonRetry())
		return ok && r.Y > 0 && r.Y+r.H < 700
	})
	if !h.tt.HasText("更新载入失败：虚构的错误") {
		t.Error("Missing failure reason at the bottom")
	}
}

// 假服务端固定每部每天两话，此处直接替换列表以构造多话场景。
func (h *harness) setUpdates(rows ...update) {
	u := h.a.updates
	act(func() {
		u.rows, u.more = rows, false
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
		rows = append(rows, update{apitest.ChapterID(1, k), 1, "第 " + itoa(k) + " 话", "虚构作品 1", "虚构图源", "", "", at, k == 2, false})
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
	h.setUpdates(update{apitest.ChapterID(1, 4), 1, "第 4 话", "虚构作品 1", "虚构图源", "", "", testerNow(h.tt).Unix() - 60, false, false})
	if !h.tt.HasText("第 4 话") || h.tt.HasText(zh.UpdatesGroupSummary("第 4 话", 1)) {
		t.Fatalf("The single chapter was not shown directly; visible text: %q", h.tt.Texts())
	}
	if !slices.ContainsFunc(h.tt.Texts(), func(s string) bool {
		return s == "虚构图源 · "+time.Unix(testerNow(h.tt).Unix()-60, 0).Format("15:04")
	}) {
		t.Errorf("The third row is missing the source and time; visible text: %q", h.tt.Texts())
	}
	h.click("虚构作品 1")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 4 话") })
}

func TestUpdatesCoverOpensDetailAndFliesBack(t *testing.T) {
	heavyTest(t)
	h := updatesHarness(t, 3)
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // 测试默认减少动画，这里要看封面飞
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

// 行尾照网页版：点标已读、下载都不进阅读器；下载排队时显示进度，下完（离开队列）后变成已下载
func TestUpdatesRowMarkAndDownload(t *testing.T) {
	h := updatesHarness(t, 1)
	h.fake.Queue = []apitest.Download{}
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

// 下完后还留在队列里（FINISHED）或离开队列都算下完
func TestUpdatesDownloadFinished(t *testing.T) {
	heavyTest(t)
	// 队列里没有在下的时候按空闲间隔轮询
	was := downloadsIdlePoll
	downloadsIdlePoll = 20 * time.Millisecond
	t.Cleanup(func() { downloadsIdlePoll = was })
	for _, stay := range []bool{true, false} {
		h := updatesHarness(t, 1)
		h.fake.Queue = []apitest.Download{}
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

// 入队后还没看到队列就下完离开了，也要查到已下载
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

// 断线重连会让任务先当结束、再当开始，每次都起一条轮询；旧链要让位，请求量不随重连次数涨。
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
	// 重连前派出的请求回来、旧链各自的下一步到点，都要先过去，旧链才停得下
	h.runFor(5 * pollEvery)
	// 一条轮询链同一时刻最多一个 UpdateStatus 在路上：扣住服务端的回答，扣住的请求数就是还在跑的链数。
	// 不按真实时间窗口比次数：每次轮询都走一趟请求，机器忙闲能让同样时长里的次数差好几倍
	release := h.fake.Hold("UpdateStatus")
	t.Cleanup(release)
	h.until("poll request reached the server", func() bool { waiting, _ := h.fake.Held("UpdateStatus"); return waiting > 0 })
	h.runFor(5 * pollEvery)
	if waiting, _ := h.fake.Held("UpdateStatus"); waiting != 1 {
		t.Errorf("After 3 reconnects, %d polls were running at once", waiting)
	}
}

// 更新页开着时别处改了书库：标记陈旧后当场重取，不等离开再回来。
func TestUpdatesReloadsWhileShownAfterChange(t *testing.T) {
	h := updatesHarness(t, 3)
	reqs := h.fake.Requests("UpdatesFeed")
	h.post(func() {
		h.a.changes.Change = backend.Change{Manga: []int{1}}
		h.a.applyChanges()
	})
	h.until("updates refetched", func() bool { return h.fake.Requests("UpdatesFeed") > reqs && !h.a.updates.loading })
}

// 更新页开着过零点：「今天」的分组改称「昨天」，不等重开页面。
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
	// 今天：虚构作品 2 有未读（带圆点），虚构作品 3 全读过（无圆点）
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

// 多来源作品的组里，两个来源都只写了「第 N 话」的同一话在摘要里只写一次；带副标题、同一来源、号不同的都照列。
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
		{[]int{1, 3}, "第11话、第 11 话 归港"}, // 带副标题不认
		{[]int{1, 4}, "第11话、第11话"},      // 同一来源的两话不合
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
