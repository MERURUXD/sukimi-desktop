package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Convert milliseconds since the epoch for device-local midnight back to the date. Zero and invalid values remain unset.
func TestTrackDateIsTheLocalDay(t *testing.T) {
	shanghai := time.FixedZone("UTC+8", 8*3600)
	midnight := time.Date(2026, 3, 5, 0, 0, 0, 0, shanghai).UnixMilli()
	for ms, want := range map[string]string{
		fmt.Sprint(midnight): "2026-03-05",
		"0":                  "",
		"":                   "",
		"-1":                 "",
		"2026-03-05":         "",
	} {
		if got := trackDate(ms, shanghai); got != want {
			t.Errorf("trackDate(%q) = %q; want %q", ms, got, want)
		}
	}
	if got := trackDate(fmt.Sprint(midnight), time.UTC); got != "2026-03-04" {
		t.Errorf("changing the time zone still produced %q", got)
	}
}

// Preserve the remote entry ID beyond 53-bit precision, score, and capabilities in backend types.
func TestTrackingDomainMapping(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	f.SetTrackers([]apitest.Tracker{trackingTracker(1)})
	f.SetTracks([]apitest.Track{trackingRecord(11, 1, 1)})
	f.SetTrackSearch(1, "星图", []apitest.TrackSearch{trackingSearch()})
	s := librarySession(t, f)
	trackers, err := s.Trackers(ctx)
	if err != nil || len(trackers) != 1 {
		t.Fatalf("unexpected tracker list: %v, %v", trackers, err)
	}
	if tk := trackers[0]; !tk.LoggedIn || tk.TokenExpired || !tk.SupportsPrivate || !tk.SupportsDeletion || !tk.SupportsReadingDates ||
		len(tk.Scores) != 6 || len(tk.Statuses) != 2 || tk.Statuses[1] != (backend.TrackStatus{Value: 2, Name: "Completed"}) {
		t.Fatalf("unexpected tracker: %+v", tk)
	}
	tracks, err := s.Tracks(ctx, 1)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("unexpected link result: %v, %v", tracks, err)
	}
	want := trackDate("1700000000000", time.Local)
	if r := tracks[0]; r.ID != 11 || r.MangaID != 1 || r.TrackerID != 1 || r.RemoteID != "9007199254740993" || r.URL == "" ||
		r.Score != 2.5 || r.DisplayScore != "2.5" || r.StartDate != want || r.FinishDate != "" || !r.Private {
		t.Fatalf("unexpected link record: %+v", r)
	}
	results, err := s.SearchTracker(ctx, 1, "星图")
	if err != nil || len(results) != 1 || results[0].RemoteID != "9007199254740993" || results[0].TotalChapters != 10 || results[0].CoverURL != trackingSearch().CoverURL {
		t.Fatalf("unexpected search result: %+v, %v", results, err)
	}
	if ids, err := s.TrackedMangas(ctx, []int{1, 2}); err != nil || len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("unexpected linked manga result: %v, %v", ids, err)
	}
}

// stubServer returns the supplied data for one operation and rejects others.
func stubServer(t *testing.T, data map[string]string) *Session {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ OperationName string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if d, ok := data[req.OperationName]; ok {
			fmt.Fprintf(w, `{"data":%s}`, d)
			return
		}
		fmt.Fprint(w, `{"errors":[{"message":"unknown operation"}]}`)
	}))
	t.Cleanup(srv.Close)
	return NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

// A null result is not a successful zero value, and a write without its record is unconfirmed.
func TestTrackingNullIsUnconfirmed(t *testing.T) {
	ctx := context.Background()
	s := stubServer(t, map[string]string{
		"Trackers":        `{"trackers":null}`,
		"MangaTracks":     `{"manga":{"id":1,"trackRecords":{"nodes":null}}}`,
		"SearchTracker":   `{"searchTracker":{"trackSearches":null}}`,
		"TrackedMangaIds": `{"trackRecords":null}`,
		"MangasTracks":    `{"trackRecords":null}`,
		"BindTrack":       `{"bindTrack":{"trackRecord":null}}`,
		"UpdateTrack":     `{"updateTrack":{}}`,
		"FetchTrack":      `{"fetchTrack":null}`,
		"UnbindTrack":     `{"unbindTrack":{"trackRecord":{"id":99}}}`,
	})
	checks := map[string]error{}
	_, checks["Trackers"] = s.Trackers(ctx)
	_, checks["Tracks"] = s.Tracks(ctx, 1)
	_, checks["SearchTracker"] = s.SearchTracker(ctx, 1, "星")
	_, checks["TrackedMangas"] = s.TrackedMangas(ctx, []int{1})
	_, checks["TracksOf"] = s.TracksOf(ctx, []int{1})
	_, checks["BindTrack"] = s.BindTrack(ctx, 1, 1, "7", nil)
	_, checks["UpdateTrack"] = s.UpdateTrack(ctx, 11, backend.TrackPatch{})
	_, checks["RefreshTrack"] = s.RefreshTrack(ctx, 11)
	checks["UnbindTrack"] = s.UnbindTrack(ctx, 11, false)
	for name, err := range checks {
		if !errors.Is(err, backend.ErrIncomplete) {
			t.Errorf("%s：%v", name, err)
		}
	}
	gone := stubServer(t, map[string]string{"UnbindTrack": `{"unbindTrack":{"trackRecord":null}}`})
	if err := gone.UnbindTrack(ctx, 11, false); err != nil {
		t.Errorf("a reply that the record is already gone should count as a successful unlink: %v", err)
	}
}

// Confirm Mark Read only when each distinct requested chapter appears exactly once with the requested read flag.
func TestMarkChaptersNeedsEveryChapterBack(t *testing.T) {
	ctx := context.Background()
	chapter := func(id int, read bool) string {
		return fmt.Sprintf(`{"id":%d,"user":{"isRead":%t,"lastPageRead":0},"manga":{"id":1,"user":{"unreadCount":0}}}`, id, read)
	}
	for name, c := range map[string]struct {
		chapters string
		ok       bool
	}{
		"都回来了":    {chapter(1, true) + "," + chapter(2, true), true},
		"少一话":     {chapter(1, true), false},
		"多一话":     {chapter(1, true) + "," + chapter(2, true) + "," + chapter(3, true), false},
		"重复":      {chapter(1, true) + "," + chapter(1, true), false},
		"没标上":     {chapter(1, true) + "," + chapter(2, false), false},
		"payload": {"", false},
	} {
		data := `{"updateChapters":{"chapters":[` + c.chapters + `]}}`
		if name == "payload" {
			data = `{"updateChapters":null}`
		}
		s := stubServer(t, map[string]string{"MarkChapters": data})
		_, err := s.MarkChapters(ctx, []int{1, 2, 2}, true)
		if c.ok != (err == nil) || err != nil && !errors.Is(err, backend.ErrIncomplete) {
			t.Errorf("%s：%v", name, err)
		}
	}
	s := stubServer(t, map[string]string{"LibraryChapterStates": `{"chapters":{"nodes":null}}`})
	if _, err := s.ChaptersOf(ctx, []int{1}); !errors.Is(err, backend.ErrIncomplete) {
		t.Errorf("null chapter list did not return an error: %v", err)
	}
}
