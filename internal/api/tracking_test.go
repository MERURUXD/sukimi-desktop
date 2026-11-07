package api

import (
	"context"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

func trackingPtr[T any](value T) *T { return &value }

func trackingTracker(id int) apitest.Tracker {
	return apitest.Tracker{
		ID: id, Name: "虚构追踪", Icon: "/fake-tracker.svg", IsLoggedIn: true,
		SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
		Scores:   []string{"", "0", "1", "2.5", "5", "喜欢"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
	}
}

func trackingRecord(id, tracker, manga int) apitest.Track {
	return apitest.Track{
		ID: id, TrackerID: tracker, MangaID: manga, RemoteID: "9007199254740993",
		RemoteURL: "https://example.test/track/9007199254740993", Title: "虚构星图",
		Status: 1, LastChapterRead: 1.5, TotalChapters: 10, Score: 2.5, DisplayScore: "2.5",
		StartDate: "1700000000000", FinishDate: "0", Private: true,
	}
}

func trackingSearch() apitest.TrackSearch {
	return apitest.TrackSearch{
		ID: 37, RemoteID: "9007199254740993", Title: "虚构星图", CoverURL: "https://example.test/cover.png",
		Summary: "这部漫画是虚构的。", PublishingStatus: "连载中", PublishingType: "漫画",
		StartDate: "2024-01-02", TotalChapters: 10, TrackingURL: "https://example.test/track/9007199254740993",
	}
}

func trackingRecords(t *testing.T, s *Session, mangaID int) []TrackRecordFields {
	t.Helper()
	r, err := MangaTracks(context.Background(), s, mangaID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Manga.Id != mangaID {
		t.Fatal("追踪记录返回了其他漫画")
	}
	out := []TrackRecordFields{}
	for _, record := range r.Manga.TrackRecords.Nodes {
		out = append(out, record.TrackRecordFields)
	}
	return out
}

func TestTrackingReadStateAndFixtureIsolation(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	initial, err := Trackers(ctx, s)
	if err != nil || len(initial.Trackers.Nodes) != 1 || initial.Trackers.Nodes[0].IsLoggedIn || initial.Trackers.Nodes[0].IsTokenExpired {
		t.Fatalf("默认追踪状态不正确：%v", err)
	}
	if records := trackingRecords(t, s, 1); len(records) != 0 {
		t.Fatal("默认追踪器已有绑定")
	}
	tracker := trackingTracker(7)
	tracker.IsTokenExpired = true
	f.SetTrackers([]apitest.Tracker{tracker})
	tracker.Scores[0], tracker.Statuses[0].Name = "外部修改", "外部修改"
	got, err := Trackers(ctx, s)
	if err != nil || len(got.Trackers.Nodes) != 1 {
		t.Fatalf("查询追踪网站失败：%v", err)
	}
	want := TrackerFields{
		Id: 7, Name: "虚构追踪", Icon: "/fake-tracker.svg", IsLoggedIn: true, IsTokenExpired: true,
		SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
		Scores:   []string{"", "0", "1", "2.5", "5", "喜欢"},
		Statuses: []TrackerFieldsStatusesTrackStatusType{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
	}
	if !reflect.DeepEqual(got.Trackers.Nodes[0].TrackerFields, want) {
		t.Fatal("追踪元数据不完整或引用了调用者的切片")
	}
	got.Trackers.Nodes[0].Scores[0] = "响应修改"
	again, err := Trackers(ctx, s)
	if err != nil || !reflect.DeepEqual(again.Trackers.Nodes[0].TrackerFields, want) {
		t.Fatal("查询改变了追踪状态")
	}
	records := []apitest.Track{trackingRecord(11, 7, 1), trackingRecord(12, 7, 2)}
	f.SetTracks(records)
	records[0].Title = "外部修改"
	wantRecord := TrackRecordFields{
		Id: 11, TrackerId: 7, MangaId: 1, RemoteId: "9007199254740993",
		RemoteUrl: "https://example.test/track/9007199254740993", Title: "虚构星图", Status: 1,
		LastChapterRead: 1.5, TotalChapters: 10, Score: 2.5, DisplayScore: "2.5",
		StartDate: "1700000000000", FinishDate: "0", Private: true,
	}
	if got := trackingRecords(t, s, 1); len(got) != 1 || got[0] != wantRecord {
		t.Fatal("记录字段、长整数或毫秒日期没有完整返回")
	}
	selected, err := TrackedMangaIds(ctx, s, []int{1, 1, 3})
	if err != nil || len(selected.TrackRecords.Nodes) != 1 || selected.TrackRecords.Nodes[0].Id != 11 || selected.TrackRecords.Nodes[0].MangaId != 1 {
		t.Fatalf("批量追踪筛选错误：%v", err)
	}
	empty, err := TrackedMangaIds(ctx, s, []int{})
	if err != nil || len(empty.TrackRecords.Nodes) != 0 {
		t.Fatalf("空筛选返回了记录：%v", err)
	}
	other := librarySession(t, apitest.New("NONE"))
	if len(trackingRecords(t, other, 1)) != 0 {
		t.Fatal("记录污染了另一实例")
	}
	f.SetTrackers(nil)
	if got, err := Trackers(ctx, s); err != nil || len(got.Trackers.Nodes) != 0 {
		t.Fatal("无法模拟没有追踪网站的服务端")
	}
}

func TestTrackingSearchCacheBindAndRetry(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1), trackingTracker(2)})
	search := trackingSearch()
	results := []apitest.TrackSearch{search}
	f.SetTrackSearch(1, "星图", results)
	results[0].Title = "外部修改"
	s := librarySession(t, f)
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("预置目录绕过了服务端搜索缓存")
	}
	if _, err := SearchTracker(ctx, s, 1, "其他词"); err != nil {
		t.Fatal(err)
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("没有命中目标的搜索也允许绑定")
	}
	f.FailTracker(1, "SearchTracker", 1)
	if _, err := SearchTracker(ctx, s, 1, "星图"); err == nil {
		t.Fatal("搜索失败没有报错")
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("失败搜索写入了绑定缓存")
	}
	got, err := SearchTracker(ctx, s, 1, "星图")
	if err != nil || len(got.SearchTracker.TrackSearches) != 1 {
		t.Fatalf("搜索重试失败：%v", err)
	}
	wantSearch := TrackSearchFields{
		Id: 37, RemoteId: "9007199254740993", Title: "虚构星图", CoverUrl: "https://example.test/cover.png",
		Summary: "这部漫画是虚构的。", PublishingStatus: "连载中", PublishingType: "漫画", StartDate: "2024-01-02",
		TotalChapters: 10, TrackingUrl: "https://example.test/track/9007199254740993",
	}
	if got.SearchTracker.TrackSearches[0].TrackSearchFields != wantSearch {
		t.Fatal("搜索结果字段丢失或 fixture 没有复制")
	}
	if _, err := BindTrack(ctx, s, 1, 2, search.RemoteID, nil); err == nil {
		t.Fatal("其他网站借用了搜索缓存")
	}
	otherFake := apitest.New("NONE")
	otherFake.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	otherFake.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
	other := librarySession(t, otherFake)
	if _, err := BindTrack(ctx, other, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("另一实例借用了登录或搜索缓存")
	}
	f.FailTracker(1, "BindTrack", 1)
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, trackingPtr(true)); err == nil || len(trackingRecords(t, s, 1)) != 0 {
		t.Fatal("绑定失败改变了记录")
	}
	bound, err := BindTrack(ctx, s, 1, 1, search.RemoteID, trackingPtr(true))
	if err != nil {
		t.Fatal(err)
	}
	record := bound.BindTrack.TrackRecord.TrackRecordFields
	if record.Id <= 0 || record.RemoteId != search.RemoteID || record.MangaId != 1 || record.TrackerId != 1 || record.Title != search.Title || record.RemoteUrl != search.TrackingURL || record.TotalChapters != 10 || !record.Private || record.StartDate != "0" || record.FinishDate != "0" {
		t.Fatal("绑定没有正确返回记录")
	}
	for range 3 {
		again, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil)
		if err != nil || again.BindTrack.TrackRecord.TrackRecordFields != record {
			t.Fatalf("绑定重试改变了已有记录：%v", err)
		}
	}
	if len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("重复绑定生成了重复记录")
	}
	search.RemoteID = "9007199254740994"
	f.SetTrackSearch(1, "另一条", []apitest.TrackSearch{search})
	if _, err := SearchTracker(ctx, s, 1, "另一条"); err != nil {
		t.Fatal(err)
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil || len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("同一漫画网站允许多条绑定或覆盖了旧记录")
	}
}

func TestTrackingUpdateFetchAndLocalRemoteSeparation(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	record := trackingRecord(21, 1, 1)
	f.SetTracks([]apitest.Track{record})
	s := librarySession(t, f)
	input := UpdateTrackInput{
		RecordId: 21, Status: trackingPtr(2), ScoreString: trackingPtr("5"), LastChapterRead: trackingPtr(11.5),
		StartDate: trackingPtr("1700000000001"), FinishDate: trackingPtr("1701000000000"), Private: trackingPtr(false),
		ClientMutationId: trackingPtr("虚构变更"),
	}
	for range 2 {
		r, err := UpdateTrack(ctx, s, input)
		if err != nil || r.UpdateTrack.TrackRecord == nil {
			t.Fatalf("更新失败：%v", err)
		}
		got := r.UpdateTrack.TrackRecord
		if got.Id != 21 || got.Status != 2 || got.Score != 5 || got.DisplayScore != "5" || got.LastChapterRead != 11.5 || got.StartDate != "1700000000001" || got.FinishDate != "1701000000000" || got.Private || got.RemoteId != record.RemoteID {
			t.Fatal("更新字段缺失、话数被总数截断或记录编号改变")
		}
	}
	before := trackingRecords(t, s, 1)
	fetched, err := FetchTrack(ctx, s, 21)
	if err != nil || fetched.FetchTrack.TrackRecord.TrackRecordFields != before[0] {
		t.Fatal("更新没有同步到假远端")
	}
	record.LastChapterRead, record.Score, record.DisplayScore = 7.5, 1, "1"
	record.Title = "远端改名"
	f.SetRemoteTrack(record)
	if !reflect.DeepEqual(trackingRecords(t, s, 1), before) {
		t.Fatal("设置远端直接改变了本地记录")
	}
	f.FailTrack(21, "FetchTrack", 1)
	if _, err := FetchTrack(ctx, s, 21); err == nil || !reflect.DeepEqual(trackingRecords(t, s, 1), before) {
		t.Fatal("拉取失败改变了本地")
	}
	fetched, err = FetchTrack(ctx, s, 21)
	if err != nil || fetched.FetchTrack.TrackRecord.LastChapterRead != 7.5 || fetched.FetchTrack.TrackRecord.Title != "远端改名" || fetched.FetchTrack.TrackRecord.DisplayScore != "1" {
		t.Fatalf("没有拉取最新远端状态：%v", err)
	}
	if len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("保存或拉取生成了重复记录")
	}
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, ScoreString: trackingPtr("喜欢"), StartDate: trackingPtr("0")}); err != nil {
		t.Fatal("合法非数字评分或清除日期被拒绝")
	}
	got := trackingRecords(t, s, 1)[0]
	if got.Score != 0 || got.DisplayScore != "喜欢" || got.StartDate != "0" || got.LastChapterRead != 7.5 {
		t.Fatal("非数字评分没有保留，或部分更新清空了其他字段")
	}
}

func TestTrackingRejectsInvalidInputsWithoutChanges(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	f.SetTracks([]apitest.Track{trackingRecord(21, 1, 1)})
	s := librarySession(t, f)
	before := trackingRecords(t, s, 1)
	cases := []struct {
		name  string
		input UpdateTrackInput
	}{
		{"负话数", UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(-0.5)}},
		{"非有限话数", UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(math.Inf(1))}},
		{"非数字话数", UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(math.NaN())}},
		{"未知状态", UpdateTrackInput{RecordId: 21, Status: trackingPtr(99), Private: trackingPtr(false)}},
		{"未知评分", UpdateTrackInput{RecordId: 21, ScoreString: trackingPtr("999")}},
		{"负日期", UpdateTrackInput{RecordId: 21, StartDate: trackingPtr("-1")}},
		{"非整数日期", UpdateTrackInput{RecordId: 21, FinishDate: trackingPtr("1.5")}},
		{"溢出日期", UpdateTrackInput{RecordId: 21, FinishDate: trackingPtr("9223372036854775808")}},
		{"未知记录", UpdateTrackInput{RecordId: 999, Private: trackingPtr(false)}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := UpdateTrack(ctx, s, test.input); err == nil {
				t.Fatal("非法追踪输入被接受")
			}
			if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
				t.Fatal("非法输入造成了部分写入")
			}
		})
	}
	for _, field := range []string{"score", "totalChapters", "remoteId", "unknown"} {
		req := &graphql.Request{
			OpName: "UpdateTrack", Query: `mutation UpdateTrack($input: UpdateTrackInput!) { updateTrack(input: $input) { trackRecord { id } } }`,
			Variables: map[string]any{"input": map[string]any{"recordId": 21, "private": false, field: 3}},
		}
		var data map[string]any
		if err := s.MakeRequest(ctx, req, &graphql.Response{Data: &data}); err == nil {
			t.Errorf("未定义字段 %s 被静默忽略", field)
		}
	}
	if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
		t.Fatal("未定义字段造成了部分写入")
	}
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(0.0)}); err != nil {
		t.Fatal("零话数不是合法值")
	}
}

func TestTrackingCapabilitiesAndAuthenticationAreEnforced(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"未登录", "已过期", "缺少能力"} {
		t.Run(mode, func(t *testing.T) {
			f := apitest.New("NONE")
			tracker := trackingTracker(1)
			switch mode {
			case "未登录":
				tracker.IsLoggedIn = false
			case "已过期":
				tracker.IsTokenExpired = true
			case "缺少能力":
				tracker.SupportsPrivateTracking, tracker.SupportsReadingDates, tracker.SupportsTrackDeletion = false, false, false
			}
			f.SetTrackers([]apitest.Tracker{tracker})
			f.SetTracks([]apitest.Track{trackingRecord(21, 1, 1)})
			f.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
			s := librarySession(t, f)
			before := trackingRecords(t, s, 1)
			if _, err := Trackers(ctx, s); err != nil {
				t.Fatal("登录或能力影响了公开状态读取")
			}
			_, searchErr := SearchTracker(ctx, s, 1, "星图")
			if mode != "缺少能力" && searchErr == nil || mode == "缺少能力" && searchErr != nil {
				t.Fatal("搜索没有遵守登录边界")
			}
			if _, err := BindTrack(ctx, s, 2, 1, "9007199254740993", trackingPtr(false)); err == nil {
				t.Fatal("未登录或不支持私密的网站允许了带私密设置的绑定")
			}
			for _, input := range []UpdateTrackInput{
				{RecordId: 21, Private: trackingPtr(false)},
				{RecordId: 21, StartDate: trackingPtr("0")},
				{RecordId: 21, FinishDate: trackingPtr("0")},
			} {
				if _, err := UpdateTrack(ctx, s, input); err == nil {
					t.Fatal("未登录或能力不符的更新被接受")
				}
			}
			if _, err := UnbindTrack(ctx, s, 21, trackingPtr(true)); err == nil {
				t.Fatal("未登录或无删除能力仍能删除远端")
			}
			if mode != "缺少能力" {
				if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(2.0)}); err == nil {
					t.Fatal("未登录仍能写进度")
				}
				if _, err := FetchTrack(ctx, s, 21); err == nil {
					t.Fatal("未登录仍能拉取远端")
				}
				if _, err := UnbindTrack(ctx, s, 21, nil); err == nil {
					t.Fatal("未登录仍能解绑")
				}
			} else {
				if _, err := BindTrack(ctx, s, 2, 1, "9007199254740993", nil); err != nil {
					t.Fatal("未指定私密也被能力限制阻断")
				}
			}
			if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
				t.Fatal("被拒绝的操作改变了记录")
			}
			if mode == "缺少能力" {
				if _, err := UnbindTrack(ctx, s, 21, nil); err != nil || len(trackingRecords(t, s, 1)) != 0 {
					t.Fatal("仅解除本地绑定错误地要求了远端删除能力")
				}
			}
		})
	}
}

func TestTrackingUnbindKeepsOrDeletesRemoteAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "保留远端", true: "删除远端"}[remove], func(t *testing.T) {
			f := apitest.New("NONE")
			f.SetTrackers([]apitest.Tracker{trackingTracker(1)})
			record := trackingRecord(21, 1, 1)
			f.SetTracks([]apitest.Track{record})
			f.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
			s := librarySession(t, f)
			before := trackingRecords(t, s, 1)
			f.FailTrack(21, "UnbindTrack", 1)
			if _, err := UnbindTrack(ctx, s, 21, &remove); err == nil || !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
				t.Fatal("解绑失败改变了记录")
			}
			result, err := UnbindTrack(ctx, s, 21, &remove)
			if err != nil || result.UnbindTrack.TrackRecord == nil || result.UnbindTrack.TrackRecord.Id != 21 || len(trackingRecords(t, s, 1)) != 0 {
				t.Fatalf("解绑没有返回已删除记录：%v", err)
			}
			result, err = UnbindTrack(ctx, s, 21, &remove)
			if err != nil || result.UnbindTrack.TrackRecord != nil {
				t.Fatalf("重复解绑没有返回合法空记录：%v", err)
			}
			if _, err := SearchTracker(ctx, s, 1, "星图"); err != nil {
				t.Fatal(err)
			}
			rebound, err := BindTrack(ctx, s, 1, 1, record.RemoteID, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantProgress := 1.5
			if remove {
				wantProgress = 0
			}
			if rebound.BindTrack.TrackRecord.LastChapterRead != wantProgress {
				t.Fatal("远端删除与保留的结果相同")
			}
		})
	}
}

func TestTrackingPartialFailurePreservesFailedRecordAndRemote(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1), trackingTracker(2)})
	f.SetTracks([]apitest.Track{trackingRecord(21, 1, 1), trackingRecord(22, 2, 1)})
	s := librarySession(t, f)
	f.FailTracker(1, "UpdateTrack", 1)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for index, id := range []int{21, 22} {
		wg.Go(func() {
			_, errs[index] = UpdateTrack(ctx, s, UpdateTrackInput{RecordId: id, LastChapterRead: trackingPtr(5.0)})
		})
	}
	wg.Wait()
	if errs[0] == nil || errs[1] != nil {
		t.Fatal("一个网站失败阻断了另一个网站，或失败注入没有生效")
	}
	got := trackingRecords(t, s, 1)
	if len(got) != 2 || got[0].LastChapterRead != 1.5 || got[1].LastChapterRead != 5 {
		t.Fatal("部分失败没有保留各自状态")
	}
	for _, id := range []int{21, 22} {
		if _, err := FetchTrack(ctx, s, id); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, trackingRecords(t, s, 1)) {
		t.Fatal("失败写入修改了远端状态")
	}
	f.SetFailWrites(true)
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 22, LastChapterRead: trackingPtr(6.0)}); err == nil || !reflect.DeepEqual(got, trackingRecords(t, s, 1)) {
		t.Fatal("全局失败改变了记录")
	}
	f.SetFailWrites(false)
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(5.0)}); err != nil {
		t.Fatal("失败后无法重试")
	}
}

func TestTrackingChaptersShareSyntheticChapterState(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.Chapters = 5
	s := librarySession(t, f)
	for index, number := range []float64{0, -1, 1.5, 2026} {
		f.SetTrackChapterNumber(apitest.ChapterID(1, index+1), number)
	}
	r, err := TrackingChapters(ctx, s, 1)
	if err != nil || len(r.Chapters.Nodes) != 5 {
		t.Fatalf("查询同步章节失败：%v", err)
	}
	for index, number := range []float64{0, -1, 1.5, 2026, 5} {
		chapter := r.Chapters.Nodes[index]
		if chapter.Id != apitest.ChapterID(1, index+1) || chapter.ChapterNumber != number || chapter.User.IsRead != (index == 0) {
			t.Fatal("独立话数或默认章节状态错误")
		}
	}
	if _, err := MarkChapters(ctx, s, []int{apitest.ChapterID(1, 3)}, true, nil); err != nil {
		t.Fatal(err)
	}
	r, err = TrackingChapters(ctx, s, 1)
	if err != nil || !r.Chapters.Nodes[2].User.IsRead || r.Chapters.Nodes[2].ChapterNumber != 1.5 {
		t.Fatal("追踪章节没有共享标记已读状态")
	}
	chapter := f.ChapterState(apitest.ChapterID(1, 1))
	chapter.Read = false
	f.SetChapter(chapter.ID, chapter)
	r, err = TrackingChapters(ctx, s, 1)
	if err != nil || r.Chapters.Nodes[0].User.IsRead {
		t.Fatal("追踪章节没有使用 fixture 章节状态")
	}
	other, err := TrackingChapters(ctx, librarySession(t, apitest.New("NONE")), 1)
	if err != nil || other.Chapters.Nodes[0].ChapterNumber != 1 {
		t.Fatal("话数覆盖污染了另一实例")
	}
}

func TestTrackingRequestsRenewAuthenticationAndReturnResults(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("UI_LOGIN")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	f.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	if r, err := Trackers(ctx, s); err != nil || len(r.Trackers.Nodes) != 1 {
		t.Fatal("查询网站续期后未返回状态")
	}
	f.ExpireAll()
	if r, err := SearchTracker(ctx, s, 1, "星图"); err != nil || len(r.SearchTracker.TrackSearches) != 1 {
		t.Fatal("搜索续期后未返回结果")
	}
	f.ExpireAll()
	bound, err := BindTrack(ctx, s, 1, 1, "9007199254740993", nil)
	if err != nil || bound.BindTrack.TrackRecord.Id <= 0 {
		t.Fatal("绑定续期后未返回记录")
	}
	id := bound.BindTrack.TrackRecord.Id
	f.ExpireAll()
	trackingRecords(t, s, 1)
	f.ExpireAll()
	if r, err := TrackedMangaIds(ctx, s, []int{1}); err != nil || len(r.TrackRecords.Nodes) != 1 {
		t.Fatal("批量查询续期后未返回记录")
	}
	f.ExpireAll()
	updated, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: id, LastChapterRead: trackingPtr(3.5)})
	if err != nil || updated.UpdateTrack.TrackRecord == nil || updated.UpdateTrack.TrackRecord.LastChapterRead != 3.5 {
		t.Fatal("保存续期后未返回新值")
	}
	f.ExpireAll()
	if r, err := FetchTrack(ctx, s, id); err != nil || r.FetchTrack.TrackRecord.LastChapterRead != 3.5 {
		t.Fatal("拉取续期后未返回新值")
	}
	f.ExpireAll()
	if r, err := TrackingChapters(ctx, s, 1); err != nil || len(r.Chapters.Nodes) != 2 {
		t.Fatal("章节查询续期后未返回数据")
	}
	f.ExpireAll()
	if r, err := UnbindTrack(ctx, s, id, nil); err != nil || r.UnbindTrack.TrackRecord == nil || r.UnbindTrack.TrackRecord.Id != id {
		t.Fatal("解绑续期后未返回删除结果")
	}
	if f.Refreshes() != 9 || len(trackingRecords(t, s, 1)) != 0 {
		t.Fatal("追踪请求没有逐次续期或重试产生了重复记录")
	}
}
