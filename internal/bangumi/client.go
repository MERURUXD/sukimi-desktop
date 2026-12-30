package bangumi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL   = "https://api.bgm.tv/v0"
	RequestTimeout   = 10 * time.Second
	MaxResponseBytes = 1 << 20
	userAgent        = "Sukimi-Desktop/0.1 (Bangumi public ratings)"
)

// HTTPError omits the response body so upstream content does not leak into logs.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("Bangumi returned HTTP status %d", e.StatusCode)
}
func (e *HTTPError) Is(target error) bool {
	return target == ErrRateLimited && e.StatusCode == http.StatusTooManyRequests
}

type RequestError struct {
	Reading bool
	cause   error
}

func (e *RequestError) Error() string {
	if e.Reading {
		return "failed to read the Bangumi response: " + e.cause.Error()
	}
	return "Bangumi request failed: " + e.cause.Error()
}

func (e *RequestError) Unwrap() error { return e.cause }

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
	return &Client{baseURL: strings.TrimRight(u.String(), "/"), http: h}, nil
}

// Search is read-only and limited to book subjects. Type 1 includes more than the "manga" platform.
func (c *Client) Search(ctx context.Context, keyword string) (SearchResult, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, ErrInvalidInput
	}
	payload := struct {
		Keyword string `json:"keyword"`
		Filter  struct {
			Type []int `json:"type"`
		} `json:"filter"`
	}{Keyword: keyword}
	payload.Filter.Type = []int{1}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var raw *struct {
		Data []rawSubject `json:"data"`
	}
	if err := c.request(ctx, http.MethodPost, "/search/subjects?limit=10", body, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, ErrInvalidResponse
	}
	results := make(SearchResult, 0, len(raw.Data))
	for _, item := range raw.Data {
		if item.ID <= 0 || item.Type != 1 {
			continue
		}
		subject, err := item.subject()
		if err != nil {
			return nil, err
		}
		results = append(results, subject)
	}
	return results, nil
}

// GetSubject returns a zero Rating and nil when a subject has no rating. A 404 yields ErrMissing and can also mean the public API cannot see it.
func (c *Client) GetSubject(ctx context.Context, id int64) (Subject, error) {
	if id <= 0 {
		return Subject{}, ErrInvalidInput
	}
	var raw *rawSubject
	if err := c.request(ctx, http.MethodGet, "/subjects/"+strconv.FormatInt(id, 10), nil, &raw); err != nil {
		if status, ok := err.(*HTTPError); ok && status.StatusCode == http.StatusNotFound {
			return Subject{}, ErrMissing
		}
		return Subject{}, err
	}
	if raw == nil || raw.ID != id || raw.Type != 1 {
		return Subject{}, ErrInvalidResponse
	}
	return raw.subject()
}

func (c *Client) request(ctx context.Context, method, path string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return &RequestError{cause: err}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &HTTPError{StatusCode: res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxResponseBytes+1))
	if err != nil {
		return &RequestError{Reading: true, cause: err}
	}
	if len(data) > MaxResponseBytes {
		return ErrResponseTooLarge
	}
	if err := json.Unmarshal(data, out); err != nil {
		return ErrInvalidResponse
	}
	return nil
}

type rawSubject struct {
	ID       int64  `json:"id"`
	Type     int    `json:"type"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
	Platform string `json:"platform"`
	Series   bool   `json:"series"`
	Rating   struct {
		Score float64        `json:"score"`
		Rank  int            `json:"rank"`
		Total int            `json:"total"`
		Count map[string]int `json:"count"`
	} `json:"rating"`
	Collection struct {
		Wish    int `json:"wish"`
		Doing   int `json:"doing"`
		Collect int `json:"collect"`
		OnHold  int `json:"on_hold"`
		Dropped int `json:"dropped"`
	} `json:"collection"`
	Tags []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"tags"`
	Infobox json.RawMessage `json:"infobox"`
}

// aliases reads the other titles from the infobox, which readers edit by hand: a value is a text or a list, and whatever
// else it holds is no reason to lose the subject.
func (r rawSubject) aliases() []string {
	var box []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(r.Infobox, &box) != nil {
		return nil
	}
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	for _, e := range box {
		if e.Key != "别名" {
			continue
		}
		var one string
		var many []struct {
			V string `json:"v"`
		}
		if json.Unmarshal(e.Value, &one) == nil {
			add(one)
		} else if json.Unmarshal(e.Value, &many) == nil {
			for _, v := range many {
				add(v.V)
			}
		}
	}
	return out
}

func (r rawSubject) subject() (Subject, error) {
	rating := Rating{Score: r.Rating.Score, Rank: r.Rating.Rank, Total: r.Rating.Total}
	if rating.Score < 0 || rating.Score > 10 || rating.Total < 0 || rating.Rank < 0 {
		return Subject{}, ErrInvalidResponse
	}
	for i := range rating.Counts {
		count := r.Rating.Count[strconv.Itoa(i+1)]
		if count < 0 {
			return Subject{}, ErrInvalidResponse
		}
		rating.Counts[i] = count
	}
	subject := Subject{ID: r.ID, Name: r.Name, NameCN: r.NameCN, Aliases: r.aliases(), Platform: r.Platform, Series: r.Series, Rating: rating,
		Collection: Collection{Wish: r.Collection.Wish, Doing: r.Collection.Doing, Collect: r.Collection.Collect, OnHold: r.Collection.OnHold, Dropped: r.Collection.Dropped}}
	// Match the website: take the first eight tags before dropping blank names so later tags cannot change the displayed order.
	for i, tag := range r.Tags {
		if i == 8 {
			break
		}
		if tag.Name != "" {
			subject.Tags = append(subject.Tags, Tag{Name: tag.Name, Count: tag.Count})
		}
	}
	return subject, nil
}
