package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/coder/websocket"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestWatchDecodeErrorOmitsRawPayload(t *testing.T) {
	const (
		fictionalToken = "FICTIONAL_WS_TOKEN_987654"
		injectionLine  = "FAKE_LOG_INJECTION_LINE"
		validEvent     = `{"libraryUpdateStatusChanged":{"jobsInfo":{"isRunning":true,"finishedJobs":3,"totalJobs":10}}}`
	)

	malformedWithToken := fmt.Sprintf(
		`{"libraryUpdateStatusChanged":"https://example.invalid/api?token=%s\n%s"}`,
		fictionalToken, injectionLine,
	)
	oversizedPayload := fmt.Sprintf(
		`{"libraryUpdateStatusChanged":"%s%s"}`,
		strings.Repeat("x", 4096), fictionalToken,
	)

	tests := []struct {
		name      string
		badFrame  wsMessage
		wantBytes int
	}{
		{
			name:      "type mismatch with fictional token and newline",
			badFrame:  next(malformedWithToken),
			wantBytes: len(malformedWithToken),
		},
		{
			name:      "empty data payload",
			badFrame:  wsMessage{ID: "1", Type: "next", Payload: json.RawMessage(`{}`)},
			wantBytes: 0,
		},
		{
			name:      "oversized malformed payload",
			badFrame:  next(oversizedPayload),
			wantBytes: len(oversizedPayload),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf lockedBuffer
			origOut := log.Default().Writer()
			log.Default().SetOutput(&logBuf)
			t.Cleanup(func() {
				log.Default().SetOutput(origOut)
			})

			ws := &fakeWS{t: t}
			ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
				ackAndSubscribe(t, read, send)
				send(tc.badFrame)
				send(next(validEvent))
				read()
			}
			srv := httptest.NewServer(ws)
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			t.Cleanup(cancel)

			jobs := make(chan backend.UpdateJob, 1)
			done := make(chan struct{})
			sess := NewSession(srv.URL, backend.AuthNone, nil, nil)
			go func() {
				defer close(done)
				sess.Watch(ctx, backend.Watcher{
					Live: func(bool) {},
					Job: func(job backend.UpdateJob) {
						select {
						case jobs <- job:
						default:
						}
					},
				})
			}()

			var got backend.UpdateJob
			select {
			case got = <-jobs:
			case <-ctx.Done():
				t.Fatalf("Timed out waiting for subsequent valid UpdateJob after malformed frame")
			}

			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("Timed out waiting for Watch to stop after cancel")
			}

			wantJob := backend.UpdateJob{Running: true, Done: 3, Total: 10}
			if got != wantJob {
				t.Errorf("Subsequent valid job = %+v, want %+v", got, wantJob)
			}

			out := logBuf.String()
			if !strings.Contains(out, "Could not decode the library update event") {
				t.Errorf("Expected decode error log message, got %q", out)
			}
			wantSize := fmt.Sprintf("(%d bytes)", tc.wantBytes)
			if !strings.Contains(out, wantSize) {
				t.Errorf("Expected payload size %q in log output, got %q", wantSize, out)
			}
			for _, forbidden := range []string{fictionalToken, "example.invalid", injectionLine, "payload "} {
				if strings.Contains(out, forbidden) {
					t.Errorf("Log output must not contain %q, got %q", forbidden, out)
				}
			}
		})
	}
}
