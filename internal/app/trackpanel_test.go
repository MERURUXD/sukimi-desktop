package app

import (
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

var fakeTrackers = []apitest.Tracker{
	{ID: 1, Name: "Bangumi", IsLoggedIn: true, SupportsPrivateTracking: true, SupportsTrackDeletion: true,
		Scores:   []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}, {Name: "Dropped", Value: 3}}},
	{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: []string{"0", "5", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
	{ID: 3, Name: "MyAnimeList", IsTokenExpired: true},
}

// 需将窗口放宽到 1400x900 才能显示右侧追踪栏。
func trackPanelHarness(t *testing.T, trackers []apitest.Tracker) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(trackers)
	fakePublicBangumi(t, h, nil)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	return h
}

func TestTrackPanelGuessThenBindAndScore(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool {
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind())
	})
	if !h.tt.HasText("8.5") || !h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) {
		t.Fatalf("站内评分或其他网站那一行没出来；界面 %q", h.tt.Texts())
	}
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "中文星海"}})
	h.click(zh.TrackingConfirmAndBind())
	h.until("绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("绑定后还显示确认按钮")
	}
	h.click(zh.TrackingScore("8"))
	h.until("打分", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].Score == 8 && h.tt.HasText("8 · "+zh.TrackingRatingWord(8))
	})
}

func TestTrackPanelRejectGuessShowsManualSearch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	h.click(zh.TrackingWrongTitle())
	h.until("排除", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingManualSearch())
	})
	if h.tt.HasText(zh.TrackingConfirmAndBind()) || h.tt.HasText("8.5") {
		t.Fatal("排除后评分和确认按钮应当收起")
	}
	h.click(zh.TrackingBgmEntryAction(zh.TrackingManualSearch()))
	h.until("搜索面板", func() bool { return h.tt.HasText(zh.TrackingPickBgm()) && h.tt.HasText("中文星海") })
	h.click(zh.TrackingUseEntry())
	h.until("改回匹配", func() bool { return h.tt.HasText("中文星海") && !h.tt.HasText(zh.TrackingMatchRejected()) })
}

func TestTrackPanelAllTrackersSearchAndBindOther(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("其他网站", func() bool { return h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) })
	h.fake.SetTrackSearch(2, "虚构作品 1", []apitest.TrackSearch{{ID: 21, RemoteID: "21", Title: "Kakuu Sakuhin", TotalChapters: 3}})
	h.click(zh.TrackingOpenAll(zh.TrackingAlsoOn("AniList、MyAnimeList")))
	h.until("全部追踪", func() bool { return h.tt.HasText(zh.TrackingExpired()) })
	h.click(zh.SettingsTrackingStatus("AniList", zh.TrackingNotLinked()))
	h.until("搜索", func() bool { return h.tt.HasText(zh.TrackingSearchIn("AniList")) && h.tt.HasText("Kakuu Sakuhin") })
	h.click(zh.TrackingLink())
	h.until("绑定 AniList", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].TrackerID == 2
	})
}

func TestTrackPanelEditAndUnbind(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("读到 2", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 2 })
	h.click(zh.TrackingUnbind())
	h.until("确认", func() bool { return h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi")) })
	h.click(zh.TrackingDeleteRemote("Bangumi"))
	h.until("勾上", func() bool { return h.tt.HasText(zh.TrackingDetachDelete()) })
	h.click(zh.TrackingDetachDelete())
	h.until("解除", func() bool {
		return len(h.a.mangaTracking(1).records) == 0 && !h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi"))
	})
}

// 追踪网站不知道总话数时，本地图源的章节数只用来显示，不能挡住「+」：图源可能只收了后几话。
func TestTrackPanelIncrementPastSourceCount(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("读到 4", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 4 })
}

func TestTrackPanelNoLoginPointsToSettings(t *testing.T) {
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 1, Name: "Bangumi"}, {ID: 2, Name: "AniList"}})
	h.until("没登录", func() bool { return h.tt.HasText(zh.TrackingNotSignedIn()) })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("没登录 Bangumi 时不该给绑定按钮")
	}
	h.until("站内评分照常", func() bool { return h.tt.HasText("8.5") })
	h.click(zh.TrackingNotSignedInAria())
	h.until("设置", func() bool { return h.a.section == sectionSettings && h.a.settingsTab == "tracking" })
}

func fakeRichBangumi(t *testing.T, h *harness) {
	t.Helper()
	fakePublicBangumi(t, h, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `"type":1,"name":"Original","name_cn":"中文星海","platform":"漫画","series":true,"rating":{"score":7.2,"rank":4462,"total":29,"count":{"1":0,"2":0,"3":0,"4":0,"5":4,"6":8,"7":9,"8":10,"9":2,"10":3}},"collection":{"wish":42,"doing":35,"collect":68,"on_hold":6,"dropped":3},"tags":[{"name":"恋爱","count":18},{"name":"校园","count":14}]`
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = fmt.Fprintf(w, `{"data":[{"id":7,%s}]}`, body)
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/subjects/"), 10, 64)
		_, _ = fmt.Fprintf(w, `{"id":%d,%s}`, id, body)
	})
}

func TestTrackPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	// 1. 仅登录 Bangumi（最常见的纯 Bangumi 场景，带收藏分布与底部快捷栏）
	hOnly := newHarness(t, "NONE", nil, "")
	hOnly.fake.Chapters = 3
	hOnly.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, hOnly)
	hOnly.tt.Resize(float32(1400), float32(900))
	hOnly.connect()
	hOnly.until("书库", func() bool { return hOnly.tt.HasText("虚构作品 1") })
	hOnly.click("虚构作品 1")
	hOnly.until("详情", func() bool { return hOnly.a.detail != nil && !hOnly.a.detail.loading })
	hOnly.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 21, TotalChapters: 0, Score: 8, DisplayScore: "8"}})
	hOnly.a.loadMangaTracks(1)
	hOnly.until("纯 Bangumi 已绑定", func() bool { return hOnly.tt.HasText(zh.TrackingDetails()) && hOnly.tt.HasText("7.2") })
	saveShot(t, hOnly, "track-bgm-only-light.png")
	hOnly.tt.SetDark(true)
	saveShot(t, hOnly, "track-bgm-only-dark.png")
	hOnly.tt.SetDark(false)
	hOnly.tt.SetLocale("en")
	saveShot(t, hOnly, "track-bgm-only-en.png")

	// 2. 多追踪网站场景（未绑定猜到、已绑定、编辑面板、条目详情面板）
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers)
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	saveShot(t, h, "track-guess.png")
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	saveShot(t, h, "track-bound.png")
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	saveShot(t, h, "track-edit.png")
	h.click(zh.CommonDone())
	h.until("关编辑", func() bool { return h.a.trackSheet == nil })
	h.click(zh.TrackingBangumiDetails())
	h.until("条目详情", func() bool { return h.tt.HasText(zh.TrackingStatusPlan()) })
	saveShot(t, h, "track-bgm-info.png")
}

// 排除自动匹配后能撤销，回到按标题自动匹配的条目。
func TestTrackPanelRestoreAutoMatch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	if h.tt.HasText(zh.TrackingRestoreAutoMatch()) {
		t.Fatal("还是自动匹配时不该给「恢复自动匹配」")
	}
	h.click(zh.TrackingWrongTitle())
	h.until("排除", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
	h.click(zh.TrackingRestoreAutoMatch())
	h.until("回到自动匹配", func() bool {
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind()) && !h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
}

// 编辑追踪记录的面板里能从网站刷新这条记录。
func TestTrackPanelRefreshRecord(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingRefreshRecord()) })
	h.fake.SetRemoteTrack(apitest.Track{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3})
	h.click(zh.TrackingRefreshRecord())
	h.until("刷新后读到 2", func() bool {
		r := h.a.mangaTracking(1).records
		return h.fake.Requests("FetchTrack") == 1 && len(r) == 1 && r[0].LastChapterRead == 2
	})
}

// 侧栏里各行要贴着同一左右边：星星的笔画左端对齐侧栏左缘，「详细」「更多」箭头的笔画右端对齐侧栏右缘，
// 和撑满整行的分布图一样宽。星形和箭头图标四周都有留白，不扣掉就会往里缩几像素，所以按画出来的像素量。
func TestTrackPanelBangumiEdgesAlign(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	act(func() { h.a.loadMangaTracks(1) })()
	h.until("已绑定", func() bool {
		_, chart := h.tt.Find(zh.TrackingDistributionMine(9))
		return h.tt.HasText(zh.TrackingDetails()) && chart
	})
	h.settle()
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q；界面 %q", label, h.tt.Texts())
		}
		return r
	}
	aside := find(zh.TrackingBangumiAndTracking())
	chart := find(zh.TrackingDistributionMine(9))
	left, right := aside.X, aside.X+aside.W
	if math.Abs(float64(chart.X-left)) > 0.5 || math.Abs(float64(chart.X+chart.W-right)) > 0.5 {
		t.Fatalf("分布图应撑满侧栏：侧栏 %v，分布图 %v", aside, chart)
	}
	img := h.tt.Image()
	if x, ok := inkEdge(img, find(zh.TrackingMyScore()), left, -1); !ok || math.Abs(float64(x-left)) > 1.5 {
		t.Fatalf("星星笔画左端 %.1f 应对齐侧栏左缘 %.1f", x, left)
	}
	for _, label := range []string{zh.TrackingBgmEntry(), zh.TrackingBangumiDetails()} {
		b := find(label)
		b.W += 12 // 箭头的图标框伸出按钮右缘，往外多量一点
		if x, ok := inkEdge(img, b, right, 1); !ok || math.Abs(float64(x-right)) > 1.5 {
			t.Fatalf("%q 箭头笔画右端 %.1f 应对齐侧栏右缘 %.1f", label, x, right)
		}
	}
}

// inkEdge 在 r 的高度范围内找最靠外的一列有笔画的像素：dir 为 -1 找左端，1 找右端。
// 拿 edge 外侧 8px 处同一行的像素当背景，比它明显不同就算笔画。
func inkEdge(img *image.RGBA, r ui.Rect, edge float32, dir int) (float32, bool) {
	scale := float32(img.Bounds().Dx()) / 1400
	y0, y1 := int(r.Y*scale), int((r.Y+r.H)*scale)
	x0, x1 := int(r.X*scale), int((r.X+r.W)*scale)
	bgX := int((edge + float32(dir)*8) * scale)
	ink := func(x, y int) bool {
		a, b := img.RGBAAt(x, y), img.RGBAAt(bgX, y)
		d := max(absDiff(a.R, b.R), absDiff(a.G, b.G), absDiff(a.B, b.B))
		return d > 48
	}
	cols := []int{}
	for x := x0; x <= x1; x++ {
		cols = append(cols, x)
	}
	if dir > 0 {
		slices.Reverse(cols)
	}
	for _, x := range cols {
		for y := y0; y <= y1; y++ {
			if ink(x, y) {
				if dir > 0 {
					return float32(x+1) / scale, true
				}
				return float32(x) / scale, true
			}
		}
	}
	return 0, false
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestTrackPanelStarHoverAndPendingScore(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 7, DisplayScore: "7"}})
	h.a.loadMangaTracks(1)
	scoreText := func(n int) string { return strconv.Itoa(n) + " · " + zh.TrackingRatingWord(n) }
	h.until("已绑定", func() bool { return h.tt.HasText(scoreText(7)) })
	away := func() { h.tt.MoveTo(ui.Point{X: 4, Y: 4}); h.settle() }
	away()
	assertHalfScoreStar(t, h.tt)

	// 悬停预览：指到第四颗星的右半，标签跟着变成 8 分，记录不动
	r, ok := h.tt.Find(zh.TrackingScore("8"))
	if !ok {
		t.Fatal("找不到 8 分那半颗星")
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.settle()
	if !h.tt.HasText(scoreText(8)) || h.a.mangaTracking(1).records[0].Score != 7 {
		t.Fatalf("悬停应只预览 8 分；界面 %q", h.tt.Texts())
	}
	away()
	if !h.tt.HasText(scoreText(7)) {
		t.Fatalf("移开后应回到 7 分；界面 %q", h.tt.Texts())
	}

	// 点下去立刻显示新分数，不等服务端
	release := h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingScore("8"))
	away()
	if !h.tt.HasText(scoreText(8)) || h.a.mangaTracking(1).records[0].Score != 7 {
		t.Fatalf("改分还在路上时应先显示 8 分；界面 %q", h.tt.Texts())
	}
	release()
	h.until("存好", func() bool { return h.a.mangaTracking(1).records[0].Score == 8 && h.tt.HasText(scoreText(8)) })

	// 存失败退回原分
	release = h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingScore("4"))
	away()
	if !h.tt.HasText(scoreText(4)) {
		t.Fatalf("改分还在路上时应先显示 4 分；界面 %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(true)
	release()
	h.until("退回", func() bool { return len(h.a.mangaTracking(1).queue) == 0 && h.tt.HasText(scoreText(8)) })
	if h.a.mangaTracking(1).records[0].Score != 8 {
		t.Fatal("存失败时记录不该变")
	}
}

func assertHalfScoreStar(t *testing.T, tt *ui.Tester) {
	t.Helper()
	full, okFull := tt.Find(zh.TrackingScore("5"))
	half, okHalf := tt.Find(zh.TrackingScore("7"))
	if !okFull || !okHalf {
		t.Fatal("找不到 7 分和相邻整星的绘制区域")
	}
	img := tt.Image()
	pixel := func(v float32) int { return int(math.Round(float64(v))) }
	fullX, halfX, top := pixel(full.X), pixel(half.X), pixel(half.Y)
	halfWidth, height := pixel(half.W), pixel(half.H)
	accent := img.RGBAAt(fullX+halfWidth, top+height/2)
	isFilled := func(x, y int) bool {
		col := img.RGBAAt(x, y)
		return max(absDiff(col.R, accent.R), absDiff(col.G, accent.G), absDiff(col.B, accent.B)) <= 4
	}
	solid, mismatch := 0, 0
	for y := top; y < top+height; y++ {
		for x := 0; x < 2*halfWidth; x++ {
			want := x < halfWidth && isFilled(fullX+x, y)
			if want {
				solid++
			}
			if isFilled(halfX+x, y) != want {
				mismatch++
			}
		}
	}
	if solid == 0 || mismatch > 4 {
		t.Fatalf("半星填充应与整星左半重合，有 %d 个像素不同（整星左半有 %d 个实色像素）", mismatch, solid)
	}
}

// 侧栏和左边信息栏等高，最后一行压到底：「也追踪到…」那一行和「继续阅读」那排按钮中线对齐。
func TestTrackPanelAsideBottomMeetsActionRow(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	readLabel := zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话")
	center := func(label string) float32 {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q；界面 %q", label, h.tt.Texts())
		}
		return r.Y + r.H/2
	}
	footer := zh.TrackingOpenAll(zh.TrackingAlsoOn("AniList、MyAnimeList"))
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	h.settle()
	if d := center(footer) - center(readLabel); math.Abs(float64(d)) > 1 {
		t.Fatalf("未绑定时「也追踪到」一行和按钮行中线差 %.1fpx", d)
	}
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 6, DisplayScore: "6"}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	h.settle()
	if d := center(footer) - center(readLabel); math.Abs(float64(d)) > 1 {
		t.Fatalf("绑定后「也追踪到」一行和按钮行中线差 %.1fpx", d)
	}
}

func TestTrackProgressUnknownTotalNotMarkedDone(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	// 本地图源有 3 话，但追踪网站 TotalChapters == 0（总话数未知），已读 3 话不应显示「已全部读完」。
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 3, TotalChapters: 0}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑面板打开", func() bool { return h.tt.HasText(zh.TrackingTotalUnknown()) })
	if h.tt.HasText(zh.TrackingProgressDone()) {
		t.Fatalf("追踪总话数未知时不应按本地话数显示「已全部读完」：%q", h.tt.Texts())
	}
}

// 仅登录 Bangumi 且已绑定时：站内评分紧跟在我的评分下面不再出现断层空白，
// 底部快捷操作栏与左侧「继续阅读」按钮行中线对齐，且步进器支持乐观更新和失败退回。
func TestTrackPanelBangumiOnlyQuickBarAndTightRating(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, h)
	h.tt.Resize(float32(1400), float32(900))
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.fake.SetTracks([]apitest.Track{{
		ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海",
		Status: 1, LastChapterRead: 3, TotalChapters: 0, Score: 8, DisplayScore: "8",
	}})
	h.a.loadMangaTracks(1)
	h.until("纯 Bangumi 已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText("7.2") })
	h.settle()

	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q；界面 %q", label, h.tt.Texts())
		}
		return r
	}
	aside := find(zh.TrackingBangumiAndTracking())
	stars := find(zh.TrackingMyScore())
	site := find(zh.TrackingBangumiDetails())
	// 站内评分紧跟在星星下面，不再被 Spacer 推到底部拉开上百像素的空洞
	if gap := site.Y - (stars.Y + stars.H); gap > 36 {
		t.Fatalf("我的评分与站内评分间距 %.1fpx 过大（stars=%v, site=%v）", gap, stars, site)
	}
	// 收藏分布微条展示且整栏不超出 Hero 高度
	colLabel := zh.TrackingCollections() + " " + zh.TrackingCollectionsTotal("154")
	col := find(colLabel)
	if col.Y+col.H > aside.Y+aside.H+1 {
		t.Fatalf("收藏分布微条超出侧栏高度：col=%v, aside=%v", col, aside)
	}
	// 底部快捷栏与左侧「继续阅读」按钮行中线对齐
	readBtn := find(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	pushBtn := find(zh.TrackingPush())
	extBtn := find(zh.TrackingOpenBangumi())
	if d := (pushBtn.Y + pushBtn.H/2) - (readBtn.Y + readBtn.H/2); math.Abs(float64(d)) > 1 {
		t.Fatalf("底部快捷栏与左侧按钮行中线差 %.1fpx", d)
	}
	if math.Abs(float64((extBtn.X+extBtn.W)-(aside.X+aside.W))) > 1 {
		t.Fatalf("底部快捷栏右缘 %.1f 未对齐侧栏右缘 %.1f", extBtn.X+extBtn.W, aside.X+aside.W)
	}

	// 总话数未知时「+」不被本地 3 话限制，点下去先乐观显示 4 话，落盘后保留
	release := h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingIncrement())
	if !h.tt.HasText(zh.TrackingReadTo("4")) || !h.tt.HasText(zh.TrackingCounter("4")) {
		t.Fatalf("步进加一在请求途中应先乐观更新为 4 话；界面 %q", h.tt.Texts())
	}
	release()
	h.until("进度落盘", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].LastChapterRead == 4
	})

	// 写入失败时退回原话数
	release = h.fake.Hold("UpdateTrack")
	h.click(zh.TrackingDecrement())
	if !h.tt.HasText(zh.TrackingReadTo("3")) {
		t.Fatalf("步进减一在请求途中应先显示 3 话；界面 %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(true)
	release()
	h.until("失败退回 4 话", func() bool {
		return len(h.a.mangaTracking(1).queue) == 0 && h.tt.HasText(zh.TrackingReadTo("4"))
	})
}
