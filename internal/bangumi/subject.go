// Package bangumi reads public Bangumi subjects without a Suwayomi session.
package bangumi

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrInvalidInput     = errors.New("invalid Bangumi input")
	ErrMissing          = errors.New("Bangumi subject is not publicly available")
	ErrInvalidResponse  = errors.New("invalid Bangumi response")
	ErrResponseTooLarge = errors.New("Bangumi response is too large")
	ErrRateLimited      = errors.New("Bangumi rate limit exceeded")
)

type Rating struct {
	Score float64
	// Rank zero means not ranked; it does not tell whether a rating exists.
	Rank  int
	Total int
	// Counts starts at a score of 1, matching the site's distribution.
	Counts [10]int
}

// HasScore follows the website by treating a positive score as rated.
func (r Rating) HasScore() bool { return r.Score > 0 }

type Subject struct {
	ID         int64
	Name       string
	NameCN     string
	Aliases    []string
	Platform   string
	Series     bool
	Rating     Rating
	Collection Collection
	Tags       []Tag
}

type Collection struct{ Wish, Doing, Collect, OnHold, Dropped int }
type Tag struct {
	Name  string
	Count int
}

// DisplayName preserves the original Simplified or Traditional spelling.
func (s Subject) DisplayName() string {
	if s.NameCN != "" {
		return s.NameCN
	}
	return s.Name
}

// SearchResult preserves response order and includes all book subjects, including novels, art books, and manga volumes.
type SearchResult []Subject

// BestMatch follows the website's priority: manga series, then manga, then series. Do not automatically match ordinary books.
func (r SearchResult) BestMatch() (Subject, bool) {
	for _, matches := range []func(Subject) bool{
		func(s Subject) bool { return s.Platform == "漫画" && s.Series },
		func(s Subject) bool { return s.Platform == "漫画" },
		func(s Subject) bool { return s.Series },
	} {
		for _, s := range r {
			if matches(s) {
				return s, true
			}
		}
	}
	return Subject{}, false
}

func ParseSubjectID(input string) (int64, error) {
	value := strings.TrimSpace(input)
	if u, err := url.Parse(value); err == nil && u.IsAbs() {
		if (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
			return 0, ErrInvalidInput
		}
		switch strings.ToLower(u.Host) {
		case "bgm.tv", "bangumi.tv", "chii.in":
		default:
			return 0, ErrInvalidInput
		}
		path := strings.TrimSuffix(u.EscapedPath(), "/")
		if !strings.HasPrefix(path, "/subject/") {
			return 0, ErrInvalidInput
		}
		value = strings.TrimPrefix(path, "/subject/")
	}
	if value == "" {
		return 0, ErrInvalidInput
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, ErrInvalidInput
		}
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrInvalidInput
	}
	return id, nil
}
