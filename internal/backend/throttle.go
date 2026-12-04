package backend

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 图源站点限流时插件只抛一句文字（如 copymanga 的「Request was throttled. Expected available in 56 seconds.」），
// 服务端把它当作 ErrUpstream 原样转回，只能按措辞认。
var (
	throttleWords = []string{"throttl", "rate limit", "too many requests", "http 429", "http error 429"}
	throttleAfter = regexp.MustCompile(`(?i)(?:available in|retry after|try again in) (\d+) ?s`)
)

// Throttled 判断 err 是不是被限流（服务端自己忙，或图源站点限流）；after 是对方说的还要等多久，没说为 0。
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
