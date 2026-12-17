package backend

import (
	"errors"
	"testing"
	"time"
)

func TestThrottled(t *testing.T) {
	upstream := func(detail string) error {
		return &ServerError{Kind: ErrUpstream, Detail: detail, Err: errors.New("upstream: " + detail)}
	}
	for _, c := range []struct {
		name  string
		err   error
		ok    bool
		after time.Duration
	}{
		{"图源限流带等待", upstream("plugin copymanga: Request was throttled. Expected available in 56 seconds."), true, 56 * time.Second},
		{"图源 429", upstream("plugin x: HTTP error 429"), true, 0},
		{"服务端忙", &ServerError{Kind: ErrServerBusy, Err: errors.New("busy")}, true, 0},
		{"Suwayomi 原文", errors.New("Too Many Requests, retry after 30s"), true, 30 * time.Second},
		{"别的图源错", upstream("plugin x: HTTP error 404"), false, 0},
		{"空", nil, false, 0},
	} {
		after, ok := Throttled(c.err)
		if ok != c.ok || after != c.after {
			t.Errorf("%s: got %v %v, want %v %v", c.name, after, ok, c.after, c.ok)
		}
	}
}
