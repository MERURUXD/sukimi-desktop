// Package anilist reads public manga entries and their community recommendations from AniList. It never signs in.
package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultBaseURL   = "https://graphql.anilist.co"
	RequestTimeout   = 15 * time.Second
	MaxResponseBytes = 2 << 20
	userAgent        = "Sukimi-Desktop/0.1 (AniList recommendations)"

	// tagRank is the share of AniList voters, in percent, from which a tag describes the work rather than a detail of it.
	tagRank = 60
	maxTags = 12
)

var (
	ErrInvalidInput    = errors.New("invalid AniList request")
	ErrMissing         = errors.New("AniList has no such entry")
	ErrRateLimited     = errors.New("AniList request limit reached")
	ErrInvalidResponse = errors.New("invalid AniList response")
	ErrTooLarge        = errors.New("AniList response is too large")
)

// HTTPError omits the response body so upstream content does not leak into logs.
type HTTPError struct{ StatusCode int }

func (e *HTTPError) Error() string {
	return fmt.Sprintf("AniList returned HTTP status %d", e.StatusCode)
}

func (e *HTTPError) Is(target error) bool {
	return target == ErrRateLimited && e.StatusCode == http.StatusTooManyRequests
}

// Status is the publication status of a work. An unknown value is empty.
type Status string

const (
	Releasing Status = "RELEASING"
	Finished  Status = "FINISHED"
	Hiatus    Status = "HIATUS"
	Cancelled Status = "CANCELLED"
	Upcoming  Status = "NOT_YET_RELEASED"
)

// Media is one manga entry. Zero numbers mean that AniList does not know the value.
type Media struct {
	ID, MALID int64
	Native    string
	Romaji    string
	English   string
	Synonyms  []string
	Authors   []string
	Status    Status
	Chapters  int
	Score     int // Percent.
	Year      int
	Adult     bool
	URL       string
	Cover     string
	Summary   string   // Plain text.
	Tags      []string // Genres first, then the tags that fit best. AniList's English names.
}

// Titles lists every known title without repeats, the original first.
func (m Media) Titles() []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range append([]string{m.Native, m.Romaji, m.English}, m.Synonyms...) {
		if t = strings.TrimSpace(t); t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// Similar holds what AniList relates to one work.
type Similar struct {
	Media           Media
	Recommendations []Media // Most votes first.
	Series          []Media // Sequels, prequels, side stories, and spin-offs.
}

type Client struct {
	baseURL string
	http    http.Client
}

// NewClient copies the supplied client, disables the CookieJar, and stops redirects to avoid leaking sessions between services.
// The caller must ensure that a custom Transport does not inject credentials.
func NewClient(baseURL string, client *http.Client) (*Client, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, ErrInvalidInput
	}
	var h http.Client
	if client != nil {
		h = *client
	}
	h.Jar = nil
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if h.Timeout <= 0 || h.Timeout > RequestTimeout {
		h.Timeout = RequestTimeout
	}
	return &Client{baseURL: u.String(), http: h}, nil
}

const mediaFields = `fragment F on Media {
id idMal type format status(version: 2) chapters averageScore isAdult siteUrl genres synonyms
title { romaji english native } startDate { year } description(asHtml: false) coverImage { extraLarge large }
tags { name rank isGeneralSpoiler isMediaSpoiler }
staff(perPage: 4, sort: RELEVANCE) { edges { role node { name { full native } } } } }`

const similarQuery = `query($id: Int, $mal: Int) { Media(id: $id, idMal: $mal, type: MANGA) { ...F
relations { edges { relationType(version: 2) node { ...F } } }
recommendations(sort: RATING_DESC, perPage: 25) { nodes { rating mediaRecommendation { ...F } } } } }
` + mediaFields

const searchQuery = `query($q: String) { Page(perPage: 10) { media(search: $q, type: MANGA, format_not_in: [NOVEL], sort: SEARCH_MATCH) { ...F } } }
` + mediaFields

// Similar reads a work by its AniList ID.
func (c *Client) Similar(ctx context.Context, id int64) (Similar, error) {
	return c.similar(ctx, map[string]any{"id": id}, id)
}

// SimilarMAL reads a work by its MyAnimeList ID.
func (c *Client) SimilarMAL(ctx context.Context, id int64) (Similar, error) {
	return c.similar(ctx, map[string]any{"mal": id}, id)
}

func (c *Client) similar(ctx context.Context, vars map[string]any, id int64) (Similar, error) {
	if id <= 0 {
		return Similar{}, ErrInvalidInput
	}
	var data struct {
		Media *struct {
			rawMedia
			Relations struct {
				Edges []struct {
					RelationType string    `json:"relationType"`
					Node         *rawMedia `json:"node"`
				} `json:"edges"`
			} `json:"relations"`
			Recommendations struct {
				Nodes []struct {
					Rating int       `json:"rating"`
					Media  *rawMedia `json:"mediaRecommendation"`
				} `json:"nodes"`
			} `json:"recommendations"`
		} `json:"Media"`
	}
	if err := c.request(ctx, similarQuery, vars, &data); err != nil {
		return Similar{}, err
	}
	if data.Media == nil {
		return Similar{}, ErrMissing
	}
	out := Similar{Media: data.Media.media()}
	if out.Media.ID <= 0 {
		return Similar{}, ErrInvalidResponse
	}
	seen := map[int64]bool{out.Media.ID: true}
	add := func(list []Media, r *rawMedia) []Media {
		if r == nil || r.Type != "MANGA" || r.Format == "NOVEL" || r.ID <= 0 || seen[r.ID] {
			return list
		}
		seen[r.ID] = true
		return append(list, r.media())
	}
	for _, e := range data.Media.Relations.Edges {
		switch e.RelationType {
		case "PREQUEL", "SEQUEL", "PARENT", "SIDE_STORY", "SPIN_OFF", "ALTERNATIVE":
			out.Series = add(out.Series, e.Node)
		}
	}
	for _, n := range data.Media.Recommendations.Nodes {
		if n.Rating >= 0 { // Voters disagree with a negative one.
			out.Recommendations = add(out.Recommendations, n.Media)
		}
	}
	return out, nil
}

// Search lists manga by title, best match first.
func (c *Client) Search(ctx context.Context, title string) ([]Media, error) {
	if title = strings.TrimSpace(title); title == "" {
		return nil, ErrInvalidInput
	}
	var data struct {
		Page *struct {
			Media []rawMedia `json:"media"`
		} `json:"Page"`
	}
	if err := c.request(ctx, searchQuery, map[string]any{"q": title}, &data); err != nil {
		return nil, err
	}
	if data.Page == nil {
		return nil, ErrInvalidResponse
	}
	var out []Media
	for _, r := range data.Page.Media {
		if r.ID > 0 {
			out = append(out, r.media())
		}
	}
	return out, nil
}

func (c *Client) request(ctx context.Context, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("AniList request failed: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrMissing // The answer to an ID or title that does not exist.
	default:
		return &HTTPError{StatusCode: res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("failed to read the AniList response: %w", err)
	}
	if len(data) > MaxResponseBytes {
		return ErrTooLarge
	}
	var reply struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Status int `json:"status"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return ErrInvalidResponse
	}
	for _, e := range reply.Errors {
		if e.Status == http.StatusNotFound {
			return ErrMissing
		}
		return &HTTPError{StatusCode: e.Status}
	}
	if len(reply.Data) == 0 || json.Unmarshal(reply.Data, out) != nil {
		return ErrInvalidResponse
	}
	return nil
}

type rawMedia struct {
	ID       int64    `json:"id"`
	IDMal    int64    `json:"idMal"`
	Type     string   `json:"type"`
	Format   string   `json:"format"`
	Status   string   `json:"status"`
	Chapters int      `json:"chapters"`
	Score    int      `json:"averageScore"`
	Adult    bool     `json:"isAdult"`
	SiteURL  string   `json:"siteUrl"`
	Genres   []string `json:"genres"`
	Synonyms []string `json:"synonyms"`
	Title    struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
		Native  string `json:"native"`
	} `json:"title"`
	StartDate struct {
		Year int `json:"year"`
	} `json:"startDate"`
	Description string `json:"description"`
	Cover       struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	Tags []struct {
		Name           string `json:"name"`
		Rank           int    `json:"rank"`
		GeneralSpoiler bool   `json:"isGeneralSpoiler"`
		MediaSpoiler   bool   `json:"isMediaSpoiler"`
	} `json:"tags"`
	Staff struct {
		Edges []struct {
			Role string `json:"role"`
			Node struct {
				Name struct {
					Full   string `json:"full"`
					Native string `json:"native"`
				} `json:"name"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"staff"`
}

func (r rawMedia) media() Media {
	m := Media{
		ID: r.ID, MALID: r.IDMal, Native: strings.TrimSpace(r.Title.Native), Romaji: strings.TrimSpace(r.Title.Romaji),
		English: strings.TrimSpace(r.Title.English), Synonyms: r.Synonyms, Chapters: max(r.Chapters, 0), Score: min(max(r.Score, 0), 100),
		Year: max(r.StartDate.Year, 0), Adult: r.Adult, Summary: plainText(r.Description),
	}
	switch s := Status(r.Status); s {
	case Releasing, Finished, Hiatus, Cancelled, Upcoming:
		m.Status = s
	}
	if u, err := url.Parse(r.SiteURL); err == nil && u.Scheme == "https" && (u.Host == "anilist.co" || strings.HasSuffix(u.Host, ".anilist.co")) {
		m.URL = r.SiteURL
	}
	if m.Cover = r.Cover.ExtraLarge; m.Cover == "" {
		m.Cover = r.Cover.Large
	}
	seen := map[string]bool{}
	tag := func(name string) {
		if name != "" && !seen[name] && len(m.Tags) < maxTags {
			seen[name] = true
			m.Tags = append(m.Tags, name)
		}
	}
	for _, g := range r.Genres {
		tag(g)
	}
	for _, t := range r.Tags { // Highest rank first.
		if t.Rank >= tagRank && !t.GeneralSpoiler && !t.MediaSpoiler {
			tag(t.Name)
		}
	}
	names := map[string]bool{}
	for _, e := range r.Staff.Edges {
		// "Story & Art", "Story", "Art", "Original Creator". Assistants, letterers, and translators carry other roles.
		role, _, _ := strings.Cut(e.Role, " (")
		switch role {
		case "Story & Art", "Story", "Art", "Original Creator", "Original Story":
		default:
			continue
		}
		name := e.Node.Name.Native
		if name == "" {
			name = e.Node.Name.Full
		}
		if name = strings.TrimSpace(name); name != "" && !names[name] {
			names[name] = true
			m.Authors = append(m.Authors, name)
		}
	}
	return m
}
