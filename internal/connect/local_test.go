package connect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	shikiserver "github.com/MERURUXD/shiki"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Embedded Shiki starts without sign-in and the local account can write. Closing also stops a live event stream; reopening keeps the same data.
func TestLocalShikiStartsStopsAndKeepsData(t *testing.T) {
	ctx := t.Context()
	d := NewDialer(t.TempDir())
	t.Cleanup(func() { d.StopLocal(context.Background()) })
	connect := func() backend.Conn {
		t.Helper()
		info, err := d.Probe(ctx, LocalAddr)
		if err != nil || info.Instance.Kind != backend.Shiki || info.Auth != backend.AuthNone {
			t.Fatalf("Embedded Shiki detection: %+v, %v", info, err)
		}
		c := d.Open(LocalAddr, info, &backend.MemoryTokens{}, nil)
		if err := c.Restore(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := connect()
	if _, err := c.CreateCategory(ctx, "追更", false); err != nil {
		t.Fatal(err)
	}

	watch, stop := context.WithCancel(ctx)
	defer stop()
	live := make(chan bool, 8)
	go c.Watch(watch, backend.Watcher{Live: func(up bool) { live <- up }, Job: func(backend.UpdateJob) {}})
	if !<-live {
		t.Fatal("Event stream did not connect")
	}
	bound, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := d.StopLocal(bound); err != nil {
		t.Fatalf("Stopping embedded Shiki: %v", err)
	}
	if <-live {
		t.Fatal("Event stream stayed connected after shutdown")
	}
	if _, err := c.Categories(ctx); err == nil {
		t.Fatal("Requests were still possible after shutdown")
	}

	cats, err := connect().Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(cats, func(c backend.CategoryDetail) bool { return c.Name == "追更" }) {
		t.Fatalf("Unexpected categories after restart: %+v", cats)
	}
}

func TestLocalShikiNeedsDataDirectory(t *testing.T) {
	_, err := NewDialer("").Probe(t.Context(), LocalAddr)
	var le *LocalError
	if !errors.As(err, &le) || !errors.Is(err, ErrNoLocal) {
		t.Fatalf("err = %v", err)
	}
}

// If another Shiki instance owns the data directory, report an actionable startup error.
func TestLocalShikiDataDirInUse(t *testing.T) {
	dir := t.TempDir()
	first := NewDialer(dir)
	t.Cleanup(func() { first.StopLocal(context.Background()) })
	if _, err := first.Probe(t.Context(), LocalAddr); err != nil {
		t.Fatal(err)
	}
	_, err := NewDialer(dir).Probe(t.Context(), LocalAddr)
	var le *LocalError
	if !errors.As(err, &le) || le.Kind != LocalInUse {
		t.Fatalf("err = %v", err)
	}
}

// Classify wrapped Shiki startup errors. An interrupted restore identifies the original data and where it needs to go back.
func TestLocalErrorKinds(t *testing.T) {
	interrupted := &shikiserver.InterruptedRestoreError{DataDir: `C:\虚构\Shiki`, Aside: `C:\虚构\Shiki.aside-1`}
	for _, tc := range []struct {
		err  error
		want LocalKind
	}{
		{fmt.Errorf("open: %w", shikiserver.ErrDataDirInUse), LocalInUse},
		{fmt.Errorf("store: %w", shikiserver.ErrDataTooNew), LocalTooNew},
		{fmt.Errorf("store: %w", shikiserver.ErrNotShikiData), LocalNotShiki},
		{fmt.Errorf("start: %w", interrupted), LocalRestoreInterrupted},
		{errors.New("磁盘满了"), LocalOther},
	} {
		if got := localError(tc.err); got.Kind != tc.want || !errors.Is(got, tc.err) {
			t.Errorf("%v: kind %v, want %v", tc.err, got.Kind, tc.want)
		}
	}
	if le := localError(interrupted); le.Aside != interrupted.Aside || le.Dir != interrupted.DataDir {
		t.Fatalf("Unexpected interrupted restore result: %+v", le)
	}
}
