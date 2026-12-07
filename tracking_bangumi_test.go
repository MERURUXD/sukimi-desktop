//go:build mygo1pending

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func fakePublicBangumi(t *testing.T, h *harness, handler func(http.ResponseWriter, *http.Request)) *atomic.Int32 {
	t.Helper()
	count := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if handler != nil {
			handler(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = io.WriteString(w, `{"data":[{"id":7,"type":1,"name":"Original","name_cn":"中文星海","platform":"漫画","series":true,"rating":{"score":8.5,"total":10,"count":{"9":10}}}]}`)
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/subjects/"), 10, 64)
		_, _ = fmt.Fprintf(w, `{"id":%d,"type":1,"name":"Original","name_cn":"中文星海","platform":"漫画","series":true,"rating":{"score":8.5,"total":10,"count":{"9":10}}}`, id)
	}))
	t.Cleanup(srv.Close)
	client, err := bangumi.NewClient(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	h.a.bangumiClient = client
	return count
}

func waitBangumi(h *harness, mangaID int) {
	h.t.Helper()
	h.until("公开评分动作完成", func() bool {
		m := h.a.bangumiData().mangas[mangaID]
		return m != nil && !m.loading && !m.running && len(m.queue) == 0
	})
}

func TestTrackingBangumiOnlyExplicitLoadAndSharedStore(t *testing.T) {
	h := trackingHarness(t)
	count := fakePublicBangumi(t, h, nil)
	if h.a.bangumiStore != nil || count.Load() != 0 {
		t.Fatal("显式请求前启动公开查询")
	}
	h.a.loadBangumi(1, "虚构星海", false)
	waitBangumi(h, 1)
	m := h.a.bangumi.mangas[1]
	if m.view.Subject == nil || m.view.Subject.ID != 7 || m.view.Subject.Rating.Score != 8.5 || count.Load() != 1 {
		t.Fatal("没有读取评分或重复取详情")
	}
	store := h.a.bangumiStore
	h.a.resetSession()
	if h.a.bangumiStore != store || h.a.bangumi != nil {
		t.Fatal("换会话没有保留唯一公开Store并清视图")
	}
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.loadBangumi(1, "虚构星海", false)
	waitBangumi(h, 1)
	if count.Load() != 1 || h.a.bangumi.mangas[1].view.Subject.ID != 7 {
		t.Fatal("缓存没有复用")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(h.a.cfg.path), "bangumi.json")); err != nil {
		t.Fatal("临时目录未保存评分缓存", err)
	}
}

func TestTrackingBangumiManualSelectionIsFIFOIncludingPersistedMatch(t *testing.T) {
	h := trackingHarness(t)
	fakePublicBangumi(t, h, nil)
	// 书库载入后作品标记也查一次账号，等它查完再数，只数匹配发出的
	h.until("作品标记查到账号", func() bool { return h.a.marks.user != nil })
	before := h.fake.Requests("CurrentUser")
	ready, release := gateDownloadResponse(t, h, "CurrentUser")
	h.a.setBangumiMatch(1, 7)
	waitGatedResponse(t, ready)
	h.a.setBangumiMatch(1, 8)
	if h.fake.Requests("CurrentUser") != before+1 {
		t.Fatal("第二次匹配绕过FIFO")
	}
	close(release)
	waitBangumi(h, 1)
	if got := h.a.bangumi.mangas[1].view; got.Subject == nil || got.Subject.ID != 8 || got.Match.SubjectID != 8 {
		t.Fatalf("后选条目被覆写：%+v", got)
	}
	client, _ := bangumi.NewClient("", nil)
	store, err := bangumi.NewStore(client, bangumi.StoreOptions{Path: filepath.Join(filepath.Dir(h.a.cfg.path), "bangumi.json")})
	if err != nil {
		t.Fatal(err)
	}
	serverID, _ := bangumiServerID(backend.SuwayomiAt(h.a.cfg.Server))
	key := bangumi.MatchKey{ServerID: serverID, AccountID: "1", MangaID: 1}
	if got := store.View(key); got.Match == nil || got.Match.SubjectID != 8 {
		t.Fatalf("持久化仍指向旧匹配：%+v", got)
	}
}

func TestTrackingBangumiBoundSubjectWinsOverManualNoMatchAndExpiredLogin(t *testing.T) {
	h := trackingHarness(t)
	count := fakePublicBangumi(t, h, nil)
	h.a.setBangumiMatch(1, 0)
	waitBangumi(h, 1)
	tracker := fakeTracker(1)
	tracker.Name = "Bangumi"
	tracker.IsLoggedIn = false
	tracker.IsTokenExpired = true
	h.fake.SetTrackers([]apitest.Tracker{tracker})
	bound := fakeTrack(11, 1, 1)
	bound.RemoteID = "8"
	h.fake.SetTracks([]apitest.Track{bound})
	h.a.loadTrackers()
	h.a.loadMangaTracks(1)
	h.until("已绑定Bangumi记录", func() bool { return !h.a.tracking.loading && !h.a.mangaTracking(1).loading })
	h.a.loadBangumi(1, "不要标题搜索", false)
	waitBangumi(h, 1)
	if got := h.a.bangumi.mangas[1].view.Subject; got == nil || got.ID != 8 || count.Load() != 1 {
		t.Fatal("未优先读取绑定条目公开评分")
	}
	if h.fake.Requests("SearchTracker") != 0 || h.fake.Requests("BindTrack") != 0 {
		t.Fatal("公开评分写了追踪服务")
	}
}

func TestTrackingBangumiBindingCannotUseOldSubjectWhileChangingMatch(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetTracks(nil)
	h.a.loadMangaTracks(1)
	h.until("清空追踪绑定", func() bool { return !h.a.mangaTracking(1).loading })
	fakePublicBangumi(t, h, nil)
	h.a.setBangumiMatch(1, 7)
	waitBangumi(h, 1)
	ready, release := gateDownloadResponse(t, h, "CurrentUser")
	h.a.setBangumiMatch(1, 8)
	waitGatedResponse(t, ready)
	h.a.bindBangumiTrack(1, 1)
	if h.a.trackingPending() {
		t.Fatal("切换匹配中仍绑定了旧公开条目")
	}
	close(release)
	waitBangumi(h, 1)
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 8, RemoteID: "8", Title: "中文星海"}})
	h.a.bindBangumiTrack(1, 1)
	waitTracking(h)
	records := h.a.mangaTracking(1).records
	if len(records) != 1 || records[0].RemoteID != "8" || h.fake.Requests("SearchTracker") != 2 {
		t.Fatalf("公开绑定没有用原名/中文名搜索：%+v", records)
	}
}

func TestTrackingBangumiSessionCancelsOldQueuedSelectionAndScopesAccount(t *testing.T) {
	h := trackingHarness(t)
	fakePublicBangumi(t, h, nil)
	ready, release := gateDownloadResponse(t, h, "CurrentUser")
	h.a.setBangumiMatch(1, 7)
	waitGatedResponse(t, ready)
	h.a.setBangumiMatch(1, 8)
	store := h.a.bangumiStore
	h.a.resetSession()
	close(release)
	trackingResponses(t, h, func(op string, data []byte) []byte {
		if op == "CurrentUser" {
			return []byte(`{"data":{"user":{"id":2}}}`)
		}
		return data
	})
	h.a.setBangumiMatch(1, 9)
	waitBangumi(h, 1)
	if h.a.bangumiStore != store || h.a.bangumi.mangas[1].view.Subject.ID != 9 {
		t.Fatal("旧会话污染新匹配")
	}
	serverID, _ := bangumiServerID(backend.SuwayomiAt(h.a.cfg.Server))
	if got := store.View(bangumi.MatchKey{ServerID: serverID, AccountID: "2", MangaID: 1}); got.Match == nil || got.Match.SubjectID != 9 {
		t.Fatal("匹配没有按账号隔离")
	}
	if got := store.View(bangumi.MatchKey{ServerID: h.url, AccountID: "1", MangaID: 1}); got.Match != nil {
		t.Fatal("取消的旧会话仍写了匹配")
	}
}

func TestTrackingBangumiCorruptCacheUsesMemoryWithoutOverwritingFile(t *testing.T) {
	h := trackingHarness(t)
	fakePublicBangumi(t, h, nil)
	path := filepath.Join(filepath.Dir(h.a.cfg.path), "bangumi.json")
	if err := os.WriteFile(path, []byte("损坏的旧匹配"), 0600); err != nil {
		t.Fatal(err)
	}
	h.a.loadBangumi(1, "虚构星海", false)
	waitBangumi(h, 1)
	data, _ := os.ReadFile(path)
	if string(data) != "损坏的旧匹配" || h.a.bangumi.notice == "" || h.a.bangumi.mangas[1].view.Subject == nil {
		t.Fatal("没有报告损坏或覆写了旧文件")
	}
}

func TestTrackingBangumiServerIdentityDropsCredentials(t *testing.T) {
	got, err := bangumiServerID(backend.SuwayomiAt("https://person:private@EXAMPLE.invalid/base/?credential=private#private"))
	if err != nil || got != "https://example.invalid/base" {
		t.Fatalf("不安全的服务端缓存标识：%q %v", got, err)
	}
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	defer a.stop()
	store, err := a.publicBangumiStore()
	if err != nil || store == nil {
		t.Fatal("空配置内存Store创建失败", err)
	}
}

func TestTrackingMalformedInnerRecordsAreNotSuccessful(t *testing.T) {
	for _, op := range []string{"UpdateTrack", "FetchTrack", "BindTrack"} {
		t.Run(op, func(t *testing.T) {
			h := trackingHarness(t)
			h.fake.SetTrackSearch(1, "星", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "虚构星海"}})
			trackingResponses(t, h, func(operation string, data []byte) []byte {
				if operation != op {
					return data
				}
				field := map[string]string{"UpdateTrack": "updateTrack", "FetchTrack": "fetchTrack", "BindTrack": "bindTrack"}[op]
				return []byte(`{"data":{"` + field + `":{"trackRecord":null}}}`)
			})
			switch op {
			case "UpdateTrack":
				h.a.updateTrack(1, 11, trackPatch{status: new(2)})
			case "FetchTrack":
				h.a.fetchTrack(1, 11)
			case "BindTrack":
				h.a.bindTrack(1, 1, "7", []string{"星"}, nil)
			}
			waitTracking(h)
			if h.a.mangaTracking(1).result.message == "" || h.fake.Requests(op) != 1 {
				t.Fatal("空记录当成功或重放了写入")
			}
		})
	}
}

// bgm.tv 时常出错：评分过期后刷新失败，照旧显示旧分且不报错，绑定与自动匹配两条路都一样。
func TestTrackingBangumiExpiredRatingSurvivesRefreshFailure(t *testing.T) {
	for _, bound := range []bool{true, false} {
		t.Run(map[bool]string{true: "绑定", false: "自动匹配"}[bound], func(t *testing.T) {
			h := trackingHarness(t)
			var fail atomic.Bool
			count := fakePublicBangumi(t, h, func(w http.ResponseWriter, r *http.Request) {
				if fail.Load() {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					_, _ = io.Copy(io.Discard, r.Body)
					_, _ = io.WriteString(w, `{"data":[{"id":7,"type":1,"name":"Original","platform":"漫画","series":true,"rating":{"score":8.5,"total":10}}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"id":7,"type":1,"name":"Original","platform":"漫画","series":true,"rating":{"score":8.5,"total":10}}`)
			})
			var now atomic.Int64
			now.Store(time.Unix(1700000000, 0).UnixNano())
			store, err := bangumi.NewStore(h.a.bangumiClient, bangumi.StoreOptions{Now: func() time.Time { return time.Unix(0, now.Load()) }})
			if err != nil {
				t.Fatal(err)
			}
			h.a.bangumiStore = store
			load := func() {
				if bound {
					h.a.loadBangumiSubject(1, 7, false)
				} else {
					h.a.loadBangumi(1, "虚构星海", false)
				}
				waitBangumi(h, 1)
			}
			load()
			if v := h.a.trackView(1).subject; v == nil || v.Rating.Score != 8.5 {
				t.Fatal("首次没有取到评分")
			}
			before := count.Load()
			now.Add(int64(bangumi.SubjectTTL))
			fail.Store(true)
			h.a.bangumi = nil // 相当于重开程序：界面上还没有评分，只有本地缓存
			load()
			if count.Load() == before {
				t.Fatal("过期后没有刷新")
			}
			if v := h.a.trackView(1).subject; v == nil || v.Rating.Score != 8.5 {
				t.Fatal("刷新失败时丢了旧评分")
			}
			if msg := h.a.publicMessage(1); msg != "" {
				t.Fatalf("有旧评分仍报错：%q", msg)
			}
		})
	}
}
