package app

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func feedFrames(m *fpsMeter, from time.Time, n int, every time.Duration) time.Time {
	t := from
	for range n {
		m.add(t)
		t = t.Add(every)
	}
	return t.Add(-every)
}

func TestFPSMeterRateAndDrops(t *testing.T) {
	const hz60 = time.Second / 60
	m := &fpsMeter{}
	last := feedFrames(m, time.Unix(1000, 0), 40, hz60)
	// One frame takes three refreshes: two are dropped.
	m.add(last.Add(3 * hz60))
	v := m.sample()
	if v.refresh != hz60 {
		t.Fatalf("refresh = %v, want %v", v.refresh, hz60)
	}
	if v.dropped != 2 {
		t.Fatalf("dropped = %d, want 2", v.dropped)
	}
	if v.worst != 3*hz60 {
		t.Fatalf("worst = %v, want %v", v.worst, 3*hz60)
	}
	// 40 frames over 42 refreshes.
	if want := 40 / (42 * hz60).Seconds(); v.fps < want-0.5 || v.fps > want+0.5 {
		t.Fatalf("fps = %.2f, want about %.2f", v.fps, want)
	}
}

func TestFPSMeterKeepsOnlyLastSecond(t *testing.T) {
	m := &fpsMeter{}
	last := feedFrames(m, time.Unix(1000, 0), 60, 20*time.Millisecond) // 50 FPS, slow
	feedFrames(m, last.Add(10*time.Millisecond), 120, 10*time.Millisecond)
	v := m.sample()
	if v.fps < 99 || v.fps > 101 {
		t.Fatalf("fps = %.2f, want 100 from the last second only", v.fps)
	}
	if v.worst != 10*time.Millisecond || v.dropped != 0 {
		t.Fatalf("worst = %v, dropped = %d; older slow frames leaked into the window", v.worst, v.dropped)
	}
	if len(v.bars) != fpsBars {
		t.Fatalf("bars = %d, want %d", len(v.bars), fpsBars)
	}
}

// A hidden or idle window pauses frames; that time is not a slow frame.
func TestFPSMeterRestartsAfterPause(t *testing.T) {
	m := &fpsMeter{}
	last := feedFrames(m, time.Unix(1000, 0), 30, 16*time.Millisecond)
	feedFrames(m, last.Add(2*time.Second), 10, 16*time.Millisecond)
	v := m.sample()
	if v.worst != 16*time.Millisecond || v.dropped != 0 || len(v.bars) != 9 {
		t.Fatalf("after a pause got worst %v, dropped %d, %d bars; want the count to start anew", v.worst, v.dropped, len(v.bars))
	}
}

func TestFPSHUDEnv(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "off": false, "1": true, "true": true, "on": true} {
		t.Setenv("SUKIMI_FPS", v)
		if got := fpsHUDEnabled(); got != want {
			t.Errorf("SUKIMI_FPS=%q: enabled = %v, want %v", v, got, want)
		}
	}
}

func fpsText(tt *ui.Tester) (string, bool) {
	for _, s := range tt.Texts() {
		if strings.HasSuffix(s, " FPS") {
			return s, true
		}
	}
	return "", false
}

func TestFPSOverlayShowsRate(t *testing.T) {
	for _, on := range []bool{false, true} {
		a := &app{fpsHUD: on}
		tt := ui.NewTester(func() {
			ui.Current().SetTheme(appTheme(false, false))
			a.fpsView()
		}, 720, 480)
		tt.Advance(1500 * time.Millisecond)
		got, ok := fpsText(tt)
		if !on {
			if ok {
				t.Fatalf("overlay shows %q without SUKIMI_FPS", got)
			}
			if tt.FrameRequested() {
				t.Fatal("window keeps drawing frames without SUKIMI_FPS")
			}
			tt.Close()
			continue
		}
		if !ok {
			t.Fatalf("overlay shows no rate; texts: %q", tt.Texts())
		}
		// The Tester draws a frame every 16 ms: 62.5 a second.
		n, err := strconv.Atoi(strings.TrimSuffix(got, " FPS"))
		if err != nil || n < 60 || n > 64 {
			t.Fatalf("overlay shows %q, want about 62 FPS", got)
		}
		tt.Close()
	}
}
