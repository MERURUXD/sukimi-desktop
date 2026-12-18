package backend

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A source plugin can express rate limiting only as text, for example Copymanga's 「Request was throttled. Expected available in 56 seconds.」.
// The server passes it through as ErrUpstream, so classify it by the message.
var (
	throttleWords = []string{"throttl", "rate limit", "too many requests", "http 429", "http error 429"}
	throttleAfter = regexp.MustCompile(`(?i)(?:available in|retry after|try again in) (\d+) ?s`)
)

// Throttled recognizes both server and source rate limits. after is the reported wait, or zero if unspecified.
func Throttled(err error) (after time.Duration, ok bool) {
	if err == nil {
		return 0, false
	}
	text := err.Error()
	if server := (*ServerError)(nil); errors.As(err, &server) {
		text = server.Detail + " " + text
	}
	lower := strings.ToLower(text)
	if !errors.Is(err, ErrServerBusy) && !slices.ContainsFunc(throttleWords, func(w string) bool { return strings.Contains(lower, w) }) {
		return 0, false
	}
	if m := throttleAfter.FindStringSubmatch(text); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			after = time.Duration(n) * time.Second
		}
	}
	return after, true
}
