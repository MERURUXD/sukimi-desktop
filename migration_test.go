//go:build mygo1pending

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func migrationHarness(t *testing.T) *harness {
	t.Helper()
	h := isolatedLibraryHarness(t)
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(4, target)
	return h
}

func readyMigration(t *testing.T, h *harness, from, to int) *migrationState {
	t.Helper()
	m := h.a.prepareMigration(from, to)
	if m == nil {
		t.Fatal("没有开始预览")
	}
	h.until("迁移预览", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationReady {
		t.Fatal(m.message)
	}
	return m
}

func finishMigration(t *testing.T, h *harness, m *migrationState, options migrationOptions) {
	t.Helper()
	h.a.confirmMigration(m, options)
	if m.phase != migrationRunning {
		t.Fatal("没有开始迁移：", m.message)
	}
	// 迁移收尾会顺带同步追踪进度，等它走完；不然紧接着再迁移会被「正在同步追踪」挡下
	h.until("迁移执行结束", func() bool { return !h.a.migrationActive() && !h.a.trackingPending() })
}

func migrationWrites(h *harness) []int {
	var counts []int
	for _, op := range []string{"AddLibraryManga", "SetLibraryCategories", "SetGlobalMeta", "SetGlobalMetas", "BindTrack", "MarkChapters", "SetBookmarks", "DeleteDownloads", "RemoveLibraryMangas", "DeleteGlobalMetas"} {
		counts = append(counts, h.fake.Requests(op))
	}
	return counts
}

func migrationChapter(h *harness, id int, n float64, read, bookmarked bool) {
	c := h.fake.ChapterState(id)
	c.Read, c.Bookmarked, c.LastPage = read, bookmarked, 2
	h.fake.SetChapter(id, c)
	h.fake.SetTrackChapterNumber(id, n)
}

func TestMigrationPreviewAndMove(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "默认", Default: true}, {ID: 1, Name: "虚构书架", Meta: map[string]string{"sukimi.shelf": "1"}}, {ID: 2, Name: "目标已有分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5001, false, false)
	migrationChapter(h, 4002, 99, true, true)
	// 目标留一话没读：读完的作品会被自动移出稍后再看，那就核对不了迁来的标记
	h.fake.Chapters = 3
	migrationChapter(h, 4003, 100, false, false)
	h.fake.SetDownloaded(1001, true)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.m.1", "1")
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.4", "2000")
	h.fake.SetGlobalMeta("sukimi.tags.1.1", `{"add":["旧标签"],"hide":[]}`)
	h.fake.SetGlobalMeta("sukimi.tags.1.4", `{"add":["已有标签"],"hide":[]}`)
	before := migrationWrites(h)
	m := readyMigration(t, h, 1, 4)
	p := m.preview
	if !p.later || !p.favorite || !slices.Contains(p.chapters.Read, 4001) || !slices.Contains(p.chapters.Bookmarked, 4001) || !slices.Contains(p.downloaded, 1001) {
		t.Fatal("预览没显示可迁移的标记、章节或下载")
	}
	h.a.cancelMigration()
	h.a.confirmMigration(m, defaultMigrationOptions())
	if !slices.Equal(before, migrationWrites(h)) || h.a.mangaByID(4) != nil {
		t.Fatal("预览或取消写入了书库")
	}
	m = readyMigration(t, h, 1, 4)
	opts := defaultMigrationOptions()
	opts.categories, opts.tracks = false, false
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || m.refreshError != nil {
		t.Fatal(m.message, m.refreshError)
	}
	got := h.a.mangaByID(4)
	if h.a.mangaByID(1) != nil || got == nil || !slices.Contains(got.categories, 1) || !slices.Contains(got.categories, 2) {
		t.Fatal("书库没显示新作品及其原有分类和迁来的书架")
	}
	if c := h.fake.ChapterState(4001); !c.Read || !c.Bookmarked || c.LastPage != 2 {
		t.Fatal("没有只迁移已读与书签")
	}
	if c := h.fake.ChapterState(4002); !c.Read || !c.Bookmarked {
		t.Fatal("目标已有的进度或书签被抹掉")
	}
	for key, want := range map[string]string{"sukimi.nsfw.1.m.4": "1", "sukimi.later.1.4": "1000", "sukimi.favorite.1.4": "2000", "sukimi.tags.1.4": `{"add":["已有标签","旧标签"],"hide":[]}`} {
		if got, ok := h.fake.GlobalMeta(key); !ok || got != want {
			t.Fatalf("目标标记没有正确合并：%s", key)
		}
	}
	for _, key := range []string{"sukimi.later.1.1", "sukimi.favorite.1.1", "sukimi.tags.1.1"} {
		if _, ok := h.fake.GlobalMeta(key); ok {
			t.Fatalf("移出后没有清理已迁移的旧标记：%s", key)
		}
	}
	if h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("默认迁移删除了旧下载")
	}
}

func TestMigrationKeepOldPreservesDownloadAndMarks(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetDownloaded(1001, true)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	m := readyMigration(t, h, 1, 4)
	opts := migrationOptions{keepOld: true, deleteDownloads: true, later: true}
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || h.a.mangaByID(1) == nil || h.a.mangaByID(4) == nil || h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("保留旧作品时没有只复制：", m.message)
	}
	for _, key := range []string{"sukimi.later.1.1", "sukimi.later.1.4"} {
		if got, ok := h.fake.GlobalMeta(key); !ok || got != "1000" {
			t.Fatal("保留旧作品时未保留双方的稍后看")
		}
	}
}

func TestMigrationFailureKeepsOldAndRetryUsesCurrentState(t *testing.T) {
	h := migrationHarness(t)
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	h.fake.SetDownloaded(1001, true)
	h.fake.FailDownload("DeleteDownloads", 1)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STOPPED","queue":[]}}}`)
		}
		return body
	})
	opts := defaultMigrationOptions()
	opts.tracks, opts.deleteDownloads = false, true
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, opts)
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationDeleteDownloads()) || h.a.mangaByID(1) == nil || h.a.mangaByID(4) == nil {
		t.Fatal("中途失败没保留旧作品或没显示已完成的入库：", m.message)
	}
	if c := h.fake.ChapterState(4001); !c.Read || !c.Bookmarked {
		t.Fatal("已完成的章节状态丢失")
	}
	waitTracking(h)
	read, bookmarks := h.fake.Requests("MarkChapters"), h.fake.Requests("SetBookmarks")
	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, m.options)
	if m.phase != migrationDone || h.a.mangaByID(1) != nil || h.fake.Requests("DeleteDownloads") != 2 || h.fake.Requests("AddLibraryManga") != 1 ||
		h.fake.Requests("MarkChapters") != read || h.fake.Requests("SetBookmarks") != bookmarks {
		t.Fatal("重试没有从当前状态继续：", m.message)
	}
}

func TestMigrationRefreshDoesNotReplayWrites(t *testing.T) {
	h := migrationHarness(t)
	var breakReads atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "RemoveLibraryMangas" {
			breakReads.Store(true)
		}
		if (op == "Library" || op == "MigrationManga") && breakReads.Load() {
			return []byte(`{"errors":[{"message":"暂时不能读回"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{})
	if m.phase != migrationDone || m.refreshError == nil {
		t.Fatal("写入成功与结果读回失败没有区分：", m.message)
	}
	before := migrationWrites(h)
	breakReads.Store(false)
	h.a.refreshMigration(m)
	h.until("迁移结果重读", func() bool { return !h.a.migrationActive() })
	if m.refreshError != nil || m.phase != migrationDone || !slices.Equal(before, migrationWrites(h)) || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("重读没恢复缓存，或重放了写入：", m.refreshError)
	}
}

func TestMigrationRefreshRecoversUnconfirmedProgress(t *testing.T) {
	h := migrationHarness(t)
	migrationChapter(h, 1001, 1.5, true, false)
	migrationChapter(h, 4001, 1.5, false, false)
	var breakReads atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "MarkChapters" {
			breakReads.Store(true)
		}
		if breakReads.Load() && slices.Contains([]string{"MarkChapters", "Library", "MigrationManga"}, op) {
			return []byte(`{"errors":[{"message":"响应暂时不可用"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{read: true})
	if m.phase != migrationFailed || m.refreshError == nil || h.a.progressSnapshot() != 0 || h.a.mangaByID(1) == nil {
		t.Fatal("已读未获确认时应保留旧作并等待读回")
	}
	before := migrationWrites(h)
	breakReads.Store(false)
	h.a.refreshMigration(m)
	h.until("重读已写入的进度", func() bool { return !h.a.migrationActive() })
	if m.refreshError != nil || h.a.progressChanges.mangas[4].revision == 0 || !slices.Equal(before, migrationWrites(h)) || h.fake.Requests("TrackedMangaIds") != 0 {
		t.Fatal("重读未恢复已确认的本地进度，或触发了写入")
	}
}

func TestMigrationCleanupResponseLossRetriesWithoutReplay(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 1, Name: "旧分类"}, {ID: 2, Name: "目标分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	h.fake.SetDownloaded(1001, true)
	track := fakeTrack(11, 1, 1)
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1)})
	h.fake.SetTracks([]apitest.Track{track})
	h.fake.SetTrackSearch(1, track.Title, []apitest.TrackSearch{{ID: 7, RemoteID: track.RemoteID, Title: track.Title}})
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STOPPED","queue":[]}}}`)
		}
		if op == "DeleteGlobalMetas" {
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	opts := migrationOptions{read: true, bookmarks: true, categories: true, tracks: true, later: true, deleteDownloads: true}
	finishMigration(t, h, m, opts)
	if m.phase != migrationFailed || h.a.mangaByID(1) != nil || h.fake.Requests("RemoveLibraryMangas") != 1 || h.fake.Requests("DeleteGlobalMetas") != 1 {
		t.Fatal("清理回包丢失后没有保留可重试的失败状态：", m.message)
	}
	before := migrationWrites(h)
	m = readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, opts)
	if m.phase != migrationDone || h.a.mangaByID(1) != nil || !slices.Equal(before, migrationWrites(h)) {
		t.Fatal("清理重试重复发送了分类、追踪、章节、下载或书库写入")
	}
}

func TestMigrationRemovalFailureDoesNotEnableCleanupRetry(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &request)
		w.Header().Set("Content-Type", "application/json")
		if request.OperationName == "RemoveLibraryMangas" {
			_, _ = io.WriteString(w, `{"errors":[{"message":"虚构移出失败"}]}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, h.store, nil)
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{later: true})
	if m.phase != migrationFailed || h.a.mangaByID(1) == nil {
		t.Fatal("移出失败后旧作品没有保留：", m.message)
	}
	if value, ok := h.fake.GlobalMeta("sukimi.later.1.1"); !ok || value != "1000" {
		t.Fatal("移出失败后旧作品的稍后看标记丢失")
	}
	manual := suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	if _, err := suwayomi.RemoveLibraryMangas(context.Background(), manual, []int{1}); err != nil {
		t.Fatal(err)
	}
	m = h.a.prepareMigration(1, 4)
	h.until("移出前失败后手动移出", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationErrorOriginalMissing()) || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("移出前失败后手动移出旧作不应进入清理重试：", m.message)
	}
}

func TestMigrationDoesNotDeleteDownloadsDuringOldDownload(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetDownloaded(1001, true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Downloads" {
			return []byte(`{"data":{"downloadStatus":{"state":"STARTED","queue":[{"manga":{"id":1},"state":"DOWNLOADING"}]}}}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{deleteDownloads: true})
	if m.phase != migrationFailed || !strings.Contains(m.message.String(), zh.MigrationErrorOriginalDownloading()) || h.fake.Requests("DeleteDownloads") != 0 || h.a.mangaByID(1) == nil {
		t.Fatal("旧作品的下载正在进行时未保留旧作品和下载：", m.message)
	}
}

func TestMigrationDefersExitUntilWritesFinish(t *testing.T) {
	h := migrationHarness(t)
	m := readyMigration(t, h, 1, 4)
	ready, release := gateDownloadResponse(t, h, "AddLibraryManga")
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	quits := 0
	h.a.shell.quit = func() { quits++ }
	h.a.confirmMigration(m, migrationOptions{})
	waitGatedResponse(t, ready)
	if h.a.readyToQuit() {
		t.Fatal("迁移正在进行时放行了退出")
	}
	h.a.finishQuit()
	if quits != 0 {
		t.Fatal("退出时限截断了迁移")
	}
	close(release)
	h.until("迁移完成后退出", func() bool { return quits == 1 })
	if m.phase != migrationDone || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("退出前没有完成换源")
	}
}

func TestMigrationRejectsSameSourceBeforeFetch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetManga(4, apitest.FakeManga(4))
	m := h.a.prepareMigration(1, 4)
	h.until("同图源被拒绝", func() bool { return m.phase != migrationLoading })
	if m.phase != migrationFailed || h.fake.Requests("MigrationTarget") != 0 {
		t.Fatal("不应抓取同一图源的目标", m.message)
	}
}

func TestMigrationWorksAfterOriginalSourceIsUninstalled(t *testing.T) {
	h := migrationHarness(t)
	old := apitest.FakeManga(1)
	old.Source = 99
	h.fake.SetManga(1, old)
	h.a.searchMigration(&manga{id: 1, title: old.Title}, old.Title, false)
	search := h.a.migrationSearch
	h.until("已卸载图源的候选搜索", func() bool { return !search.srcState.loading })
	if search.srcState.err != nil || len(search.hits) == 0 {
		t.Fatal("原图源卸载后没能搜索其他图源：", search.srcState.err)
	}
	h.a.cancelMigrationSearch()
	m := readyMigration(t, h, 1, 4)
	finishMigration(t, h, m, migrationOptions{})
	if m.phase != migrationDone || h.a.mangaByID(4) == nil || h.a.mangaByID(1) != nil {
		t.Fatal("原图源卸载后没能迁移：", m.message)
	}
}

func TestMigrationTracksPreserveExistingAndReportSkippedBinding(t *testing.T) {
	h := migrationHarness(t)
	two, three := fakeTracker(2), fakeTracker(3)
	three.Name = "另一个虚构追踪"
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1), two, three})
	copyTrack := fakeTrack(12, 2, 1)
	copyTrack.Private = true
	existing := fakeTrack(41, 1, 4)
	existing.RemoteID = "7"
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), copyTrack, fakeTrack(13, 3, 1), existing})
	h.fake.SetTrackSearch(2, copyTrack.Title, []apitest.TrackSearch{{ID: 7, RemoteID: copyTrack.RemoteID, Title: copyTrack.Title}})
	m := readyMigration(t, h, 1, 4)
	if m.preview.tracks != 2 {
		t.Fatal("预览应排除目标已绑定的网站")
	}
	finishMigration(t, h, m, migrationOptions{tracks: true})
	if m.phase != migrationDone || len(m.warnings) != 1 || !strings.Contains(m.warnings[0].String(), three.Name) {
		t.Fatal("部分追踪失败没有提示，或阻止了其他迁移：", m.message, m.warnings)
	}
	r, err := suwayomi.MangaTracks(context.Background(), h.a.gql(), 4)
	if err != nil {
		t.Fatal(err)
	}
	records := map[int]suwayomi.TrackRecordFields{}
	for _, row := range r.Manga.TrackRecords.Nodes {
		records[row.TrackerId] = row.TrackRecordFields
	}
	if records[1].RemoteId != existing.RemoteID || records[2].RemoteId != copyTrack.RemoteID || !records[2].Private || len(records) != 2 {
		t.Fatal("追踪关联覆盖了已有目标，或没有保留复制项的隐私设置")
	}
	if old := readServerTrack(t, h, 1, 13); old.RemoteId == "" {
		t.Fatal("没有保留失败网站的旧关联")
	}
}

// 读不到追踪网站列表时不能只报含糊的「关联失败」：要如实写「旧关联保留」，
// 且不能带着读不到的网站去发绑定。预览阶段要能正常读到网站，所以只让执行阶段的
// Trackers 查询失败。
func TestMigrationUnreadableTrackerListKeepsOldTracks(t *testing.T) {
	h := migrationHarness(t)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Default: true}, {ID: 1, Name: "旧分类"}, {ID: 2, Name: "目标分类"}})
	migrationChapter(h, 1001, 1.5, true, true)
	migrationChapter(h, 4001, 1.5, false, false)
	track := fakeTrack(11, 1, 1)
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1)})
	h.fake.SetTracks([]apitest.Track{track})
	var failTrackers atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Trackers" && failTrackers.Load() {
			return []byte(`{"errors":[{"message":"追踪网站读取失败（测试）"}],"data":null}`)
		}
		return body
	})
	m := readyMigration(t, h, 1, 4)
	failTrackers.Store(true)
	finishMigration(t, h, m, migrationOptions{tracks: true})

	if m.phase != migrationDone {
		t.Fatal("读不到追踪网站列表不该让整次迁移失败：", m.message)
	}
	var skipped bool
	for _, w := range m.warnings {
		if strings.Contains(w.String(), zh.MigrationTrackingSkipped()) {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("读不到追踪关联时要如实写「旧关联保留」，实际提示：%v", m.warnings)
	}
	if n := h.fake.Requests("BindTrack"); n != 0 {
		t.Fatalf("读不到追踪网站时不该发绑定，实际发了 %d 次", n)
	}
	if old := readServerTrack(t, h, 1, 11); old.RemoteId == "" {
		t.Fatal("读不到追踪网站时旧关联被删掉了")
	}
}

// 目标作品上还没有的追踪网站要算进可复制的关联。
func TestMigrationPreviewCountsTracksForNewTargetSites(t *testing.T) {
	h := migrationHarness(t)
	two, three := fakeTracker(2), fakeTracker(3)
	two.Name = "虚构追踪"
	three.Name = "另一个虚构追踪"
	h.fake.SetTrackers([]apitest.Tracker{fakeTracker(1), two, three})
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1), fakeTrack(12, 2, 1), fakeTrack(13, 3, 1)})
	m := readyMigration(t, h, 1, 4)
	if m.preview.tracks == 0 {
		t.Fatalf("旧书上的关联属于目标站上还没有的网站，预览却认为没有可复制的：%d", m.preview.tracks)
	}
}
