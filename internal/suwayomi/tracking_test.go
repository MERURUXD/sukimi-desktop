package suwayomi

import (
	"context"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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
		t.Fatal("Tracking records included another manga")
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
		t.Fatalf("Incorrect default tracking state: %v", err)
	}
	if records := trackingRecords(t, s, 1); len(records) != 0 {
		t.Fatal("Default tracker already had linked records")
	}
	tracker := trackingTracker(7)
	tracker.IsTokenExpired = true
	f.SetTrackers([]apitest.Tracker{tracker})
	tracker.Scores[0], tracker.Statuses[0].Name = "外部修改", "外部修改"
	got, err := Trackers(ctx, s)
	if err != nil || len(got.Trackers.Nodes) != 1 {
		t.Fatalf("Fetching tracking sites failed: %v", err)
	}
	want := TrackerFields{
		Id: 7, Name: "虚构追踪", Icon: "/fake-tracker.svg", IsLoggedIn: true, IsTokenExpired: true,
		SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
		Scores:   []string{"", "0", "1", "2.5", "5", "喜欢"},
		Statuses: []TrackerFieldsStatusesTrackStatusType{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
	}
	if !reflect.DeepEqual(got.Trackers.Nodes[0].TrackerFields, want) {
		t.Fatal("Tracking metadata is incomplete or shares the caller's slice")
	}
	got.Trackers.Nodes[0].Scores[0] = "响应修改"
	again, err := Trackers(ctx, s)
	if err != nil || !reflect.DeepEqual(again.Trackers.Nodes[0].TrackerFields, want) {
		t.Fatal("The read request changed tracking state")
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
		t.Fatal("Record fields, large integers, or millisecond timestamps were not returned intact")
	}
	selected, err := TrackedMangaIds(ctx, s, []int{1, 1, 3})
	if err != nil || len(selected.TrackRecords.Nodes) != 1 || selected.TrackRecords.Nodes[0].Id != 11 || selected.TrackRecords.Nodes[0].MangaId != 1 {
		t.Fatalf("Incorrect filter for batch tracking: %v", err)
	}
	bound, err := s.TracksOf(ctx, []int{1, 3})
	if err != nil || len(bound) != 1 || bound[0].MangaID != 1 || bound[0].TrackerID != wantRecord.TrackerId || bound[0].RemoteID != wantRecord.RemoteId || bound[0].Title != wantRecord.Title {
		t.Fatalf("Incorrect bindings of several titles: %+v, %v", bound, err)
	}
	empty, err := TrackedMangaIds(ctx, s, []int{})
	if err != nil || len(empty.TrackRecords.Nodes) != 0 {
		t.Fatalf("An empty filter returned records: %v", err)
	}
	other := librarySession(t, apitest.New("NONE"))
	if len(trackingRecords(t, other, 1)) != 0 {
		t.Fatal("Tracking record leaked into another instance")
	}
	f.SetTrackers(nil)
	if got, err := Trackers(ctx, s); err != nil || len(got.Trackers.Nodes) != 0 {
		t.Fatal("Could not simulate a server without tracking sites")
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
		t.Fatal("Fixture catalog bypassed the server-side search cache")
	}
	if _, err := SearchTracker(ctx, s, 1, "其他词"); err != nil {
		t.Fatal(err)
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("Linking was allowed even though search did not return the target")
	}
	f.FailTracker(1, "SearchTracker", 1)
	if _, err := SearchTracker(ctx, s, 1, "星图"); err == nil {
		t.Fatal("Failed search did not report an error")
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("Failed search populated the cache used for linking")
	}
	got, err := SearchTracker(ctx, s, 1, "星图")
	if err != nil || len(got.SearchTracker.TrackSearches) != 1 {
		t.Fatalf("Search retry failed: %v", err)
	}
	wantSearch := TrackSearchFields{
		Id: 37, RemoteId: "9007199254740993", Title: "虚构星图", CoverUrl: "https://example.test/cover.png",
		Summary: "这部漫画是虚构的。", PublishingStatus: "连载中", PublishingType: "漫画", StartDate: "2024-01-02",
		TotalChapters: 10, TrackingUrl: "https://example.test/track/9007199254740993",
	}
	if got.SearchTracker.TrackSearches[0].TrackSearchFields != wantSearch {
		t.Fatal("Search result fields were lost or the fixture was not copied")
	}
	if _, err := BindTrack(ctx, s, 1, 2, search.RemoteID, nil); err == nil {
		t.Fatal("Another tracking site reused the search cache")
	}
	otherFake := apitest.New("NONE")
	otherFake.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	otherFake.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
	other := librarySession(t, otherFake)
	if _, err := BindTrack(ctx, other, 1, 1, search.RemoteID, nil); err == nil {
		t.Fatal("Another instance reused the login or search cache")
	}
	f.FailTracker(1, "BindTrack", 1)
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, trackingPtr(true)); err == nil || len(trackingRecords(t, s, 1)) != 0 {
		t.Fatal("Failed link changed the records")
	}
	bound, err := BindTrack(ctx, s, 1, 1, search.RemoteID, trackingPtr(true))
	if err != nil {
		t.Fatal(err)
	}
	record := bound.BindTrack.TrackRecord.TrackRecordFields
	if record.Id <= 0 || record.RemoteId != search.RemoteID || record.MangaId != 1 || record.TrackerId != 1 || record.Title != search.Title || record.RemoteUrl != search.TrackingURL || record.TotalChapters != 10 || !record.Private || record.StartDate != "0" || record.FinishDate != "0" {
		t.Fatal("Link did not return the correct record")
	}
	for range 3 {
		again, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil)
		if err != nil || again.BindTrack.TrackRecord.TrackRecordFields != record {
			t.Fatalf("Retrying the link changed existing records: %v", err)
		}
	}
	if len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("Repeated linking created duplicate records")
	}
	search.RemoteID = "9007199254740994"
	f.SetTrackSearch(1, "另一条", []apitest.TrackSearch{search})
	if _, err := SearchTracker(ctx, s, 1, "另一条"); err != nil {
		t.Fatal(err)
	}
	if _, err := BindTrack(ctx, s, 1, 1, search.RemoteID, nil); err == nil || len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("Linking one manga more than once on the same site was allowed or overwrote the existing record")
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
			t.Fatalf("Update failed: %v", err)
		}
		got := r.UpdateTrack.TrackRecord
		if got.Id != 21 || got.Status != 2 || got.Score != 5 || got.DisplayScore != "5" || got.LastChapterRead != 11.5 || got.StartDate != "1700000000001" || got.FinishDate != "1701000000000" || got.Private || got.RemoteId != record.RemoteID {
			t.Fatal("Updated fields were missing, progress was capped at the chapter total, or the record ID changed")
		}
	}
	before := trackingRecords(t, s, 1)
	fetched, err := FetchTrack(ctx, s, 21)
	if err != nil || fetched.FetchTrack.TrackRecord.TrackRecordFields != before[0] {
		t.Fatal("Update did not sync to the fake remote")
	}
	record.LastChapterRead, record.Score, record.DisplayScore = 7.5, 1, "1"
	record.Title = "远端改名"
	f.SetRemoteTrack(record)
	if !reflect.DeepEqual(trackingRecords(t, s, 1), before) {
		t.Fatal("Setting remote state directly changed the local record")
	}
	f.FailTrack(21, "FetchTrack", 1)
	if _, err := FetchTrack(ctx, s, 21); err == nil || !reflect.DeepEqual(trackingRecords(t, s, 1), before) {
		t.Fatal("Failed fetch changed local state")
	}
	fetched, err = FetchTrack(ctx, s, 21)
	if err != nil || fetched.FetchTrack.TrackRecord.LastChapterRead != 7.5 || fetched.FetchTrack.TrackRecord.Title != "远端改名" || fetched.FetchTrack.TrackRecord.DisplayScore != "1" {
		t.Fatalf("Did not fetch the latest remote state: %v", err)
	}
	if len(trackingRecords(t, s, 1)) != 1 {
		t.Fatal("Saving or fetching created duplicate records")
	}
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, ScoreString: trackingPtr("喜欢"), StartDate: trackingPtr("0")}); err != nil {
		t.Fatal("A valid nonnumeric score or clearing a date was rejected")
	}
	got := trackingRecords(t, s, 1)[0]
	if got.Score != 0 || got.DisplayScore != "喜欢" || got.StartDate != "0" || got.LastChapterRead != 7.5 {
		t.Fatal("Nonnumeric score was not preserved, or a partial update cleared other fields")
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
				t.Fatal("Invalid tracking input was accepted")
			}
			if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
				t.Fatal("Invalid input caused a partial write")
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
			t.Errorf("Unknown field %s was silently ignored", field)
		}
	}
	if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
		t.Fatal("An unknown field caused a partial write")
	}
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(0.0)}); err != nil {
		t.Fatal("A chapter count of zero was not accepted as valid")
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
				t.Fatal("Login state or capabilities affected access to public status")
			}
			_, searchErr := SearchTracker(ctx, s, 1, "星图")
			if mode != "缺少能力" && searchErr == nil || mode == "缺少能力" && searchErr != nil {
				t.Fatal("Search did not enforce authentication")
			}
			if _, err := BindTrack(ctx, s, 2, 1, "9007199254740993", trackingPtr(false)); err == nil {
				t.Fatal("Private linking was allowed while signed out or on a site without private tracking")
			}
			for _, input := range []UpdateTrackInput{
				{RecordId: 21, Private: trackingPtr(false)},
				{RecordId: 21, StartDate: trackingPtr("0")},
				{RecordId: 21, FinishDate: trackingPtr("0")},
			} {
				if _, err := UpdateTrack(ctx, s, input); err == nil {
					t.Fatal("Update was accepted while signed out or without the required capability")
				}
			}
			if _, err := UnbindTrack(ctx, s, 21, trackingPtr(true)); err == nil {
				t.Fatal("Remote deletion was allowed while signed out or without delete capability")
			}
			if mode != "缺少能力" {
				if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(2.0)}); err == nil {
					t.Fatal("Progress could be written while signed out")
				}
				if _, err := FetchTrack(ctx, s, 21); err == nil {
					t.Fatal("Remote state could be fetched while signed out")
				}
				if _, err := UnbindTrack(ctx, s, 21, nil); err == nil {
					t.Fatal("Unlinking was possible while signed out")
				}
			} else {
				if _, err := BindTrack(ctx, s, 2, 1, "9007199254740993", nil); err != nil {
					t.Fatal("A capability check blocked the operation even though privacy was not specified")
				}
			}
			if !reflect.DeepEqual(before, trackingRecords(t, s, 1)) {
				t.Fatal("Rejected operation changed the record")
			}
			if mode == "缺少能力" {
				if _, err := UnbindTrack(ctx, s, 21, nil); err != nil || len(trackingRecords(t, s, 1)) != 0 {
					t.Fatal("Local-only unlink incorrectly required remote delete capability")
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
				t.Fatal("Failed unlink changed the tracking record")
			}
			result, err := UnbindTrack(ctx, s, 21, &remove)
			if err != nil || result.UnbindTrack.TrackRecord == nil || result.UnbindTrack.TrackRecord.Id != 21 || len(trackingRecords(t, s, 1)) != 0 {
				t.Fatalf("Unlink did not return the deleted record: %v", err)
			}
			result, err = UnbindTrack(ctx, s, 21, &remove)
			if err != nil || result.UnbindTrack.TrackRecord != nil {
				t.Fatalf("Repeated unlink did not return a valid empty record: %v", err)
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
				t.Fatal("Unlinking with and without remote deletion had the same result")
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
		t.Fatal("Failure on one site blocked the other or the injected failure did not take effect")
	}
	got := trackingRecords(t, s, 1)
	if len(got) != 2 || got[0].LastChapterRead != 1.5 || got[1].LastChapterRead != 5 {
		t.Fatal("Partial failure did not preserve the respective states")
	}
	for _, id := range []int{21, 22} {
		if _, err := FetchTrack(ctx, s, id); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, trackingRecords(t, s, 1)) {
		t.Fatal("Failed write changed remote state")
	}
	f.SetFailWrites(true)
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 22, LastChapterRead: trackingPtr(6.0)}); err == nil || !reflect.DeepEqual(got, trackingRecords(t, s, 1)) {
		t.Fatal("Global failure changed tracking records")
	}
	f.SetFailWrites(false)
	if _, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: 21, LastChapterRead: trackingPtr(5.0)}); err != nil {
		t.Fatal("Could not retry after the failure")
	}
}

func TestChapterNumbersShareSyntheticChapterState(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.Chapters = 5
	s := librarySession(t, f)
	for index, number := range []float64{0, -1, 1.5, 2026} {
		f.SetTrackChapterNumber(apitest.ChapterID(1, index+1), number)
	}
	chapters := func(s *Session) []backend.ChapterOf {
		t.Helper()
		r, err := s.ChaptersOf(ctx, []int{1})
		if err != nil || len(r) == 0 {
			t.Fatalf("Chapter query failed: %v", err)
		}
		return r
	}
	for index, number := range []float64{0, -1, 1.5, 2026, 5} {
		chapter := chapters(s)[index]
		if chapter.ID != apitest.ChapterID(1, index+1) || chapter.Number != number || chapter.Read != (index == 0) {
			t.Fatal("Incorrect per-chapter numbers or default chapter state")
		}
	}
	if _, err := s.MarkChapters(ctx, []int{apitest.ChapterID(1, 3)}, true); err != nil {
		t.Fatal(err)
	}
	if r := chapters(s); !r[2].Read || r[2].Number != 1.5 {
		t.Fatal("Chapter numbers and mark-as-read did not use the same chapter state")
	}
	chapter := f.ChapterState(apitest.ChapterID(1, 1))
	chapter.Read = false
	f.SetChapter(chapter.ID, chapter)
	if chapters(s)[0].Read {
		t.Fatal("Fixture chapter states were ignored")
	}
	if other := chapters(librarySession(t, apitest.New("NONE"))); other[0].Number != 1 {
		t.Fatal("Chapter count override leaked into another instance")
	}
}

// Suwayomi keeps chapter numbers in single precision and widens them into tracking progress.
func TestReadsRestoreDecimalNumbers(t *testing.T) {
	ctx := context.Background()
	wide := float64(float32(63.2))
	f := apitest.New("NONE")
	s := librarySession(t, f)
	f.SetTrackers([]apitest.Tracker{trackingTracker(7)})
	record := trackingRecord(11, 7, 1)
	record.LastChapterRead = wide
	f.SetTracks([]apitest.Track{record})
	f.SetTrackChapterNumber(apitest.ChapterID(1, 1), wide)
	tracks, err := s.Tracks(ctx, 1)
	if err != nil || len(tracks) != 1 || tracks[0].LastChapterRead != 63.2 {
		t.Fatalf("Track progress: %+v, %v", tracks, err)
	}
	chapters, err := s.ChaptersOf(ctx, []int{1})
	if err != nil || len(chapters) == 0 || chapters[0].Number != 63.2 {
		t.Fatalf("Chapter numbers: %+v, %v", chapters, err)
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
		t.Fatal("Tracking site query did not return state after renewing authentication")
	}
	f.ExpireAll()
	if r, err := SearchTracker(ctx, s, 1, "星图"); err != nil || len(r.SearchTracker.TrackSearches) != 1 {
		t.Fatal("Search did not return results after renewing authentication")
	}
	f.ExpireAll()
	bound, err := BindTrack(ctx, s, 1, 1, "9007199254740993", nil)
	if err != nil || bound.BindTrack.TrackRecord.Id <= 0 {
		t.Fatal("Link did not return a record after renewing authentication")
	}
	id := bound.BindTrack.TrackRecord.Id
	f.ExpireAll()
	trackingRecords(t, s, 1)
	f.ExpireAll()
	if r, err := TrackedMangaIds(ctx, s, []int{1}); err != nil || len(r.TrackRecords.Nodes) != 1 {
		t.Fatal("Batch query did not return records after renewing authentication")
	}
	f.ExpireAll()
	updated, err := UpdateTrack(ctx, s, UpdateTrackInput{RecordId: id, LastChapterRead: trackingPtr(3.5)})
	if err != nil || updated.UpdateTrack.TrackRecord == nil || updated.UpdateTrack.TrackRecord.LastChapterRead != 3.5 {
		t.Fatal("Save did not return the updated value after renewing authentication")
	}
	f.ExpireAll()
	if r, err := FetchTrack(ctx, s, id); err != nil || r.FetchTrack.TrackRecord.LastChapterRead != 3.5 {
		t.Fatal("Fetch did not return the updated value after renewing authentication")
	}
	f.ExpireAll()
	if r, err := s.ChaptersOf(ctx, []int{1}); err != nil || len(r) != 2 {
		t.Fatal("Chapter query did not return data after renewing authentication")
	}
	f.ExpireAll()
	if r, err := UnbindTrack(ctx, s, id, nil); err != nil || r.UnbindTrack.TrackRecord == nil || r.UnbindTrack.TrackRecord.Id != id {
		t.Fatal("Unlink did not return deletion results after renewing authentication")
	}
	if f.Refreshes() != 9 || len(trackingRecords(t, s, 1)) != 0 {
		t.Fatal("Tracking requests did not renew authentication each time, or retries produced duplicate records")
	}
}
