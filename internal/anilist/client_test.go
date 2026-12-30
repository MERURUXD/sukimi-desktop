package anilist

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

const similarBody = `{"data":{"Media":{"id":1,"idMal":11,"type":"MANGA","format":"MANGA","status":"RELEASING","averageScore":87,
"title":{"romaji":"Kakuu","english":null,"native":" 架空の星海 "},"synonyms":["虚构星海","Kakuu"],"genres":["Drama"],
"siteUrl":"https://anilist.co/manga/1","coverImage":{"extraLarge":null,"large":"https://img.example/1.jpg"},
"description":"First.<br><br>\nSecond &amp; third. ~!The end!~<br>\n(Source: Someone)<br><i>Notes:<br>- Prize</i>",
"tags":[{"name":"Travel","rank":90},{"name":"Drama","rank":80},{"name":"Twist","rank":88,"isMediaSpoiler":true},{"name":"Rare","rank":20}],
"staff":{"edges":[{"role":"Story & Art","node":{"name":{"full":"A B","native":"甲乙"}}},{"role":"Assistant","node":{"name":{"full":"C D"}}}]},
"relations":{"edges":[
 {"relationType":"ADAPTATION","node":{"id":2,"type":"ANIME","format":"TV"}},
 {"relationType":"SIDE_STORY","node":{"id":3,"type":"MANGA","format":"NOVEL"}},
 {"relationType":"SEQUEL","node":{"id":4,"type":"MANGA","format":"MANGA"}},
 {"relationType":"CHARACTER","node":{"id":5,"type":"MANGA","format":"MANGA"}}]},
"recommendations":{"nodes":[
 {"rating":9,"mediaRecommendation":{"id":6,"type":"MANGA","format":"MANGA","isAdult":true}},
 {"rating":8,"mediaRecommendation":null},
 {"rating":7,"mediaRecommendation":{"id":4,"type":"MANGA","format":"MANGA"}},
 {"rating":6,"mediaRecommendation":{"id":6,"type":"MANGA","format":"MANGA"}},
 {"rating":0,"mediaRecommendation":{"id":7,"type":"MANGA","format":"ONE_SHOT","siteUrl":"https://example.com/x"}},
 {"rating":-2,"mediaRecommendation":{"id":8,"type":"MANGA","format":"MANGA"}}]}}}}`

func ids(ms []Media) (out []int64) {
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestSimilar(t *testing.T) {
	var vars map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Variables map[string]any }
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Errorf("unexpected request %s %v", r.Method, r.Header)
		}
		vars = req.Variables
		_, _ = io.WriteString(w, similarBody)
	})
	got, err := c.Similar(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Media
	if m.Native != "架空の星海" || m.Status != Releasing || m.Score != 87 || m.MALID != 11 || m.Cover != "https://img.example/1.jpg" || m.URL == "" {
		t.Errorf("media = %+v", m)
	}
	if want := []string{"架空の星海", "Kakuu", "虚构星海"}; !slices.Equal(m.Titles(), want) {
		t.Errorf("titles = %q, want %q", m.Titles(), want)
	}
	if want := []string{"Drama", "Travel"}; !slices.Equal(m.Tags, want) {
		t.Errorf("tags = %q, want %q without spoilers, repeats, and weak tags", m.Tags, want)
	}
	if !slices.Equal(m.Authors, []string{"甲乙"}) {
		t.Errorf("authors = %q", m.Authors)
	}
	if m.Summary != "First.\nSecond & third." {
		t.Errorf("summary = %q", m.Summary)
	}
	if !slices.Equal(ids(got.Series), []int64{4}) || !slices.Equal(ids(got.Recommendations), []int64{6, 7}) {
		t.Errorf("series = %v, recommendations = %v", ids(got.Series), ids(got.Recommendations))
	}
	if !got.Recommendations[0].Adult || got.Recommendations[1].URL != "" {
		t.Errorf("recommendations = %+v", got.Recommendations)
	}
	if len(vars) != 1 || vars["id"] != 1.0 {
		t.Errorf("variables = %v", vars)
	}
	if _, err := c.SimilarMAL(context.Background(), 11); err != nil || len(vars) != 1 || vars["mal"] != 11.0 {
		t.Errorf("variables = %v, err %v", vars, err)
	}
}

func TestSearch(t *testing.T) {
	c := serve(t, reply(200, `{"data":{"Page":{"media":[{"id":3},{"id":0},{"id":2}]}}}`))
	if got, err := c.Search(context.Background(), " a "); err != nil || !slices.Equal(ids(got), []int64{3, 2}) {
		t.Errorf("got %v, %v", ids(got), err)
	}
	if _, err := c.Search(context.Background(), "  "); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("blank title: %v", err)
	}
}

func TestFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"missing", 404, `{"errors":[{"status":404}],"data":{"Media":null}}`, ErrMissing},
		{"missing in a 200", 200, `{"errors":[{"status":404}],"data":{"Media":null}}`, ErrMissing},
		{"null media", 200, `{"data":{"Media":null}}`, ErrMissing},
		{"rate limit", 429, `secret`, ErrRateLimited},
		{"not JSON", 200, `<html>`, ErrInvalidResponse},
		{"no data", 200, `{}`, ErrInvalidResponse},
		{"no ID", 200, `{"data":{"Media":{}}}`, ErrInvalidResponse},
		{"too large", 200, strings.Repeat(" ", MaxResponseBytes+1), ErrTooLarge},
	} {
		_, err := serve(t, reply(tc.status, tc.body)).Similar(context.Background(), 1)
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	var httpErr *HTTPError
	if _, err := serve(t, reply(500, "")).Similar(context.Background(), 1); !errors.As(err, &httpErr) || httpErr.StatusCode != 500 {
		t.Errorf("server error: %v", err)
	}
	if _, err := serve(t, reply(200, similarBody)).Similar(context.Background(), 0); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("zero ID: %v", err)
	}
	for _, bad := range []string{"ftp://x", "https://u:p@x", "https://x/?a=1", "x"} {
		if _, err := NewClient(bad, nil); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("NewClient(%q) = %v", bad, err)
		}
	}
}

// AniList must never see a login that the caller's client carries for another service.
func TestRedirectsAreNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect") }))
	defer other.Close()
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) })
	if _, err := c.Similar(context.Background(), 1); err == nil {
		t.Error("a redirect counted as an answer")
	}
}
