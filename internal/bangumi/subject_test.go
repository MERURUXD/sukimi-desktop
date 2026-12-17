package bangumi_test

import (
	"errors"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
)

func TestSubjectIDParsing(t *testing.T) {
	for _, input := range []string{"12", " 0012 ", "https://bgm.tv/subject/12", "http://bangumi.tv/subject/12/", "https://chii.in/subject/12?from=fictional#rating", "https://BGM.TV/subject/12"} {
		if id, err := bangumi.ParseSubjectID(input); err != nil || id != 12 {
			t.Errorf("Should parse the exact ID %q: %d %v", input, id, err)
		}
	}
	for _, input := range []string{"", "  ", "0", "-1", "+12", "1.2", "1e2", "１２", "9223372036854775808", "12abc", "bgm.tv/subject/12", "https://bgm.tv.evil.invalid/subject/12", "https://evil.invalid/subject/12", "https://bgm.tv/subject/12/extra", "https://bgm.tv/person/12", "https://bgm.tv/subject/0", "https://bgm.tv/subject/%31%32", "https://bgm.tv:443/subject/12", "https://user@bgm.tv/subject/12", "ftp://bgm.tv/subject/12"} {
		if _, err := bangumi.ParseSubjectID(input); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Errorf("Should reject %q: %v", input, err)
		}
	}
}

func TestBestMatchAndNames(t *testing.T) {
	novel := bangumi.Subject{ID: 1, Platform: "小说"}
	series := bangumi.Subject{ID: 2, Platform: "小说", Series: true}
	manga := bangumi.Subject{ID: 3, Platform: "漫画"}
	mangaSeries := bangumi.Subject{ID: 4, Platform: "漫画", Series: true}
	for _, tt := range []struct {
		results bangumi.SearchResult
		want    int64
	}{
		{nil, 0}, {bangumi.SearchResult{novel}, 0}, {bangumi.SearchResult{novel, series}, 2},
		{bangumi.SearchResult{novel, series, manga}, 3}, {bangumi.SearchResult{novel, series, manga, mangaSeries}, 4},
		{bangumi.SearchResult{mangaSeries, {ID: 5, Platform: "漫画", Series: true}}, 4},
	} {
		match, ok := tt.results.BestMatch()
		if match.ID != tt.want || ok != (tt.want > 0) {
			t.Errorf("Unexpected match order: %+v %t", match, ok)
		}
	}
	for _, name := range []string{"虚构漫画", "虛構漫畫"} {
		s := bangumi.Subject{Name: "架空の本", NameCN: name}
		if s.DisplayName() != name || s.Name != "架空の本" {
			t.Fatal("Simplified, traditional, or original titles were converted or overwritten")
		}
	}
}

func TestFreshnessBoundary(t *testing.T) {
	at := time.Unix(1700000000, 0)
	for _, tt := range []struct {
		at, now time.Time
		want    bool
	}{
		{at, at, true}, {at, at.Add(bangumi.SubjectTTL - time.Nanosecond), true},
		{at, at.Add(bangumi.SubjectTTL), false}, {at, at.Add(-time.Nanosecond), false},
		{time.Time{}, at, false}, {time.Unix(0, 0), at, false},
	} {
		if got := bangumi.IsFresh(tt.at, tt.now, bangumi.SubjectTTL); got != tt.want {
			t.Errorf("Unexpected freshness: %v %v %t", tt.at, tt.now, got)
		}
	}
}
