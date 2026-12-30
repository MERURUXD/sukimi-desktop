package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// titleSearchConn answers tracker searches from a table. An error stands for a failed request.
type titleSearchConn struct {
	backend.Conn
	mu      sync.Mutex
	replies map[string]any // []string of remote IDs, or an error
	asked   []string
}

func (c *titleSearchConn) SearchTracker(ctx context.Context, _ int, query string) ([]backend.TrackSearchResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, query)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch r := c.replies[query].(type) {
	case error:
		return nil, r
	case []string:
		out := []backend.TrackSearchResult{}
		for _, id := range r {
			out = append(out, backend.TrackSearchResult{RemoteID: id, Title: "Entry " + id})
		}
		return out, nil
	}
	return []backend.TrackSearchResult{}, nil
}

func subjectJSON(id int, name, cn string) string {
	return fmt.Sprintf(`{"id":%d,"type":1,"name":%q,"name_cn":%q,"platform":"漫画","series":true}`, id, name, cn)
}

func TestTrackerSearchAddsOriginalTitle(t *testing.T) {
	failed := errors.New("tracker unavailable")
	for _, tc := range []struct {
		name, query string
		subjects    []string
		down        bool
		replies     map[string]any
		want        []string // remoteID=term
		original    string
		fails       bool
		lookups     int32
	}{
		{name: "exact title first and merged", query: "虚构星海", lookups: 1,
			subjects: []string{subjectJSON(1, "架空の星海 続編", "虚构星海 续篇"), subjectJSON(2, "架空の星海", "虛構星海")},
			replies:  map[string]any{"虚构星海": []string{"9", "7"}, "架空の星海": []string{"7", "8"}},
			want:     []string{"7=架空の星海", "8=架空の星海", "9=虚构星海"}, original: "架空の星海"},
		{name: "sequel named with a symbol", query: "虚构星海", lookups: 1,
			subjects: []string{subjectJSON(1, "架空の星海≡", "虚构星海≡"), subjectJSON(2, "架空の星海", "虚构星海")},
			replies:  map[string]any{"架空の星海": []string{"7"}}, want: []string{"7=架空の星海"}, original: "架空の星海"},
		{name: "punctuation ignored", query: "虚构星海", lookups: 1, subjects: []string{subjectJSON(2, "【架空の星海】", "【虚构星海】")},
			replies: map[string]any{"【架空の星海】": []string{"7"}}, want: []string{"7=【架空の星海】"}, original: "【架空の星海】"},
		{name: "uncertain match goes last", query: "虚构星海", lookups: 1,
			subjects: []string{subjectJSON(3, "別の作品", "别的作品")},
			replies:  map[string]any{"虚构星海": []string{"9"}, "別の作品": []string{"8"}},
			want:     []string{"9=虚构星海", "8=別の作品"}, original: "別の作品"},
		{name: "Bangumi down", query: "虚构星海", down: true, lookups: 1,
			replies: map[string]any{"虚构星海": []string{"9"}}, want: []string{"9=虚构星海"}},
		{name: "original search fails", query: "虚构星海", lookups: 1, subjects: []string{subjectJSON(2, "架空の星海", "虚构星海")},
			replies: map[string]any{"虚构星海": []string{"9"}, "架空の星海": failed}, want: []string{"9=虚构星海"}},
		{name: "direct search fails", query: "虚构星海", lookups: 1, subjects: []string{subjectJSON(2, "架空の星海", "虚构星海")},
			replies: map[string]any{"虚构星海": failed, "架空の星海": []string{"7"}}, want: []string{"7=架空の星海"}, original: "架空の星海"},
		{name: "both fail", query: "虚构星海", lookups: 1, subjects: []string{subjectJSON(2, "架空の星海", "虚构星海")},
			replies: map[string]any{"虚构星海": failed, "架空の星海": failed}, fails: true},
		{name: "same characters in another form", query: "虚构乐园", lookups: 1, subjects: []string{subjectJSON(2, "虚構楽園", "虚构乐园")},
			replies: map[string]any{"虚構楽園": []string{"7"}}, want: []string{"7=虚構楽園"}, original: "虚構楽園"},
		{name: "Chinese original", query: "虚构星海", lookups: 1, subjects: []string{subjectJSON(2, "虚构星海", "虚构星海")},
			replies: map[string]any{"虚构星海": []string{"9"}}, want: []string{"9=虚构星海"}},
		{name: "kana query", query: "架空の星海", replies: map[string]any{"架空の星海": []string{"7"}}, want: []string{"7=架空の星海"}},
		{name: "Latin query", query: "Kakuu", replies: map[string]any{"Kakuu": []string{"7"}}, want: []string{"7=Kakuu"}},
		{name: "ID query", query: "id:7", replies: map[string]any{"id:7": []string{"7"}}, want: []string{"7=id:7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := trackingHarness(t)
			count := fakePublicBangumi(t, h, func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Keyword string }
				if json.NewDecoder(r.Body).Decode(&req) != nil || req.Keyword != tc.query {
					t.Errorf("Bangumi was asked for %q", req.Keyword)
				}
				if tc.down {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_, _ = io.WriteString(w, `{"data":[`+strings.Join(tc.subjects, ",")+`]}`)
			})
			conn := &titleSearchConn{Conn: h.a.conn, replies: tc.replies}
			h.a.conn = conn
			h.a.searchTracker(1, 1, tc.query)
			st := h.a.mangaTracking(1).searches[1]
			h.until("search finished", func() bool { return !st.loading })
			var got []string
			for _, item := range st.items {
				got = append(got, item.RemoteID+"="+st.terms[item.RemoteID])
			}
			if !slices.Equal(got, tc.want) || st.original != tc.original || (st.message != nil) != tc.fails {
				t.Fatalf("got %v, original %q, failed %v; want %v, %q, %v", got, st.original, st.message != nil, tc.want, tc.original, tc.fails)
			}
			if count.Load() != tc.lookups {
				t.Fatalf("Bangumi requests = %d, want %d", count.Load(), tc.lookups)
			}
		})
	}
}

// The linked entry names the default title only; a query the user typed is looked up by itself.
func TestTrackerSearchUsesLinkedBangumiEntryForDefaultTitle(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "70", Title: "中文星海", Status: 1}})
	h.a.reloadMangaTracks(1)
	h.until("linked", func() bool { return h.a.boundBangumi(1) == 70 })
	// The details page loads the linked entry by itself and saves it. Let it finish, then drop that cache along with its store.
	h.until("linked entry loaded", func() bool { m := h.a.mangaBangumi(1); return m.loaded && !m.running && h.a.inflight.Load() == 0 })
	if err := os.Remove(filepath.Join(filepath.Dir(h.a.cfg.path), "bangumi.json")); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var paths []string
	fakePublicBangumi(t, h, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+r.URL.Path)
		mu.Unlock()
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"data":[`+subjectJSON(71, "別の原題", "另一部")+`]}`)
			return
		}
		_, _ = io.WriteString(w, subjectJSON(70, "架空の原題", "完全不同的译名"))
	})
	h.a.bangumiStore = nil
	title := h.a.detail.m.title
	conn := &titleSearchConn{Conn: h.a.conn, replies: map[string]any{title: []string{"9"}, "架空の原題": []string{"7"}, "別の原題": []string{"8"}}}
	h.a.conn = conn
	h.a.searchTracker(1, 2, title)
	st := h.a.mangaTracking(1).searches[2]
	h.until("default title", func() bool { return !st.loading })
	if len(st.items) != 2 || st.items[0].RemoteID != "7" || st.original != "架空の原題" {
		t.Fatalf("linked entry's title was not used: %+v", st.trackHits)
	}
	h.a.searchTracker(1, 2, "另一部")
	h.until("typed query", func() bool { return !st.loading })
	if len(st.items) != 1 || st.items[0].RemoteID != "8" || st.original != "別の原題" {
		t.Fatalf("typed query was replaced: %+v", st.trackHits)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"GET/subjects/70", "POST/search/subjects"}; !slices.Equal(paths, want) {
		t.Fatalf("Bangumi requests %v, want %v", paths, want)
	}
}

func TestTrackerSearchDoesNotWaitForStalledBangumi(t *testing.T) {
	h := trackingHarness(t)
	old := originalLookupTimeout
	originalLookupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { originalLookupTimeout = old })
	fakePublicBangumi(t, h, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	h.a.conn = &titleSearchConn{Conn: h.a.conn, replies: map[string]any{"虚构星海": []string{"9"}}}
	h.a.searchTracker(1, 1, "虚构星海")
	st := h.a.mangaTracking(1).searches[1]
	h.until("direct results shown", func() bool { return !st.loading })
	if st.message != nil || len(st.items) != 1 || st.original != "" {
		t.Fatalf("stalled lookup spoiled the results: %+v", st.trackHits)
	}
}

func openOriginalSearch(t *testing.T) *harness {
	t.Helper()
	h := trackPanelHarness(t, fakeTrackers)
	h.until("suggested entry found", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	h.fake.SetTrackSearch(2, "Original", []apitest.TrackSearch{
		{ID: 21, RemoteID: "21", Title: "Kakuu no Hoshi", PublishingType: "MANGA", StartDate: "2020-08-18", TotalChapters: 3},
		{ID: 22, RemoteID: "22", Title: "Kakuu no Hoshi: Gaiden", PublishingType: "MANGA", StartDate: "2023-12-18"}})
	h.post(act(func() { h.a.openTrackerSearch(h.a.detail, 2) }))
	h.until("search finished", func() bool {
		st := h.a.mangaTracking(1).searches[2]
		return st != nil && st.loaded && !st.loading && h.tt.HasText(zh.TrackingSearchIn("AniList"))
	})
	return h
}

// Binding searches again before writing, so it has to repeat the query that found the entry.
func TestTrackPanelBindsEntryFoundByOriginalTitle(t *testing.T) {
	h := openOriginalSearch(t)
	h.until("entry and notice", func() bool {
		return h.tt.HasText("Kakuu no Hoshi") && h.tt.HasText(zh.TrackingSearchedOriginal("Original"))
	})
	h.click(zh.TrackingLink())
	h.until("AniList linked", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].TrackerID == 2 && r[0].RemoteID == "21"
	})
}

func TestTrackerOriginalSearchVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := openOriginalSearch(t)
	h.tt.Advance(time.Second)
	saveShot(t, h, "track-search-original-light.png")
	h.tt.SetDark(true)
	saveShot(t, h, "track-search-original-dark.png")
	h.tt.SetDark(false)
	h.tt.SetLocale("en")
	saveShot(t, h, "track-search-original-en.png")
	h.tt.Resize(860, 480)
	h.tt.Advance(time.Second)
	saveShot(t, h, "track-search-original-min-en.png")
}
