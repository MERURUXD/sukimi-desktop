package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// fpsHUDEnabled reports whether SUKIMI_FPS asks for the frame rate overlay.
func fpsHUDEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUKIMI_FPS"))) {
	case "", "0", "false", "off", "no":
		return false
	}
	return true
}

const (
	// fpsWindow is the span the rate and worst frame are taken over.
	fpsWindow = time.Second
	// fpsGap restarts the count: a pause this long means the window was
	// hidden or idle, which says nothing about how fast it draws.
	fpsGap = 250 * time.Millisecond
	// fpsPublish is how often the overlay updates; reshaping its text every
	// frame would add to the work it measures.
	fpsPublish = 250 * time.Millisecond
	// fpsBars is how many recent frames the graph shows.
	fpsBars = 90
	// fpsRing holds a second of frames at 240 Hz.
	fpsRing = 256
)

// fpsMeter records frame times, as the display paces them, and sums up the
// last second.
type fpsMeter struct {
	at   [fpsRing]time.Time
	head int // index of the next write
	n    int // valid entries
}

// fpsSample is what the overlay shows.
type fpsSample struct {
	fps     float64
	worst   time.Duration
	refresh time.Duration // shortest interval seen: the display's refresh
	dropped int           // refreshes that passed without a frame
	bars    []time.Duration
}

func (m *fpsMeter) reset() { m.head, m.n = 0, 0 }

func (m *fpsMeter) last() (time.Time, bool) {
	if m.n == 0 {
		return time.Time{}, false
	}
	return m.at[(m.head+fpsRing-1)%fpsRing], true
}

// add records a frame shown at t.
func (m *fpsMeter) add(t time.Time) {
	if prev, ok := m.last(); ok && (t.Sub(prev) > fpsGap || t.Before(prev)) {
		m.reset()
	}
	m.at[m.head] = t
	m.head = (m.head + 1) % fpsRing
	m.n = min(m.n+1, fpsRing)
}

// sample sums up the frames of the last fpsWindow.
func (m *fpsMeter) sample() fpsSample {
	var out fpsSample
	if m.n == 0 {
		return out
	}
	at := func(i int) time.Time { return m.at[(m.head+fpsRing-m.n+i)%fpsRing] }
	// Intervals between consecutive frames, oldest first.
	var gaps []time.Duration
	for i := 1; i < m.n; i++ {
		gaps = append(gaps, at(i).Sub(at(i-1)))
	}
	if len(gaps) > fpsBars {
		out.bars = gaps[len(gaps)-fpsBars:]
	} else {
		out.bars = gaps
	}
	frames, span := 0, time.Duration(0)
	for i := len(gaps) - 1; i >= 0; i-- {
		if span+gaps[i] > fpsWindow {
			break
		}
		span += gaps[i]
		frames++
		out.worst = max(out.worst, gaps[i])
		if gaps[i] > 0 && (out.refresh == 0 || gaps[i] < out.refresh) {
			out.refresh = gaps[i]
		}
	}
	if span > 0 {
		out.fps = float64(frames) / span.Seconds()
	}
	if out.refresh > 0 {
		for _, g := range gaps[len(gaps)-frames:] {
			// Rounded, so jitter of a fraction of a refresh is not a drop.
			if k := int((g + out.refresh/2) / out.refresh); k > 1 {
				out.dropped += k - 1
			}
		}
	}
	return out
}

// fpsView shows the frame rate in the window's top right corner while
// SUKIMI_FPS is set. MyGo only draws when something changes, so the meter
// keeps a frame loop running: an idle window reads the display's rate, and
// slow frames show as a lower rate, a longer worst frame and drops. The
// panel is a solid fill, not glass, so it does not add backdrop sampling to
// the frames it measures. Its units are the same in every language.
func (a *app) fpsView() {
	if !a.fpsHUD {
		return
	}
	// A pointer, as signals hold comparable values; each sample is new.
	shown := ui.NewSignal(&fpsSample{})
	meter := &fpsMeter{}
	var published time.Time
	ui.OnFrame(func(f ui.Frame) bool {
		meter.add(f.Now)
		if f.Now.Sub(published) >= fpsPublish || f.Now.Before(published) {
			published = f.Now
			v := meter.sample()
			shown.Set(&v)
		}
		return true
	})
	ui.Overlay(func() {
		box := ui.Column().Key("fps-hud").IgnoreInput(true).Style(
			s.Position(s.Absolute), s.Top(dragH+8), s.Right(edge),
			s.Padding(8, 10), s.Gap(4), s.Radius(8),
			s.Background(s.RGBA(0, 0, 0, 0.72)),
		)
		box.Children(func() {
			ui.Text(func() string {
				v := shown.Get()
				return fmt.Sprintf("%.0f FPS", v.fps)
			}).Style(s.FontSize(fontTitle), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.RGB(255, 255, 255)))
			ui.Text(func() string {
				v := shown.Get()
				return fmt.Sprintf("max %.1f ms · %d dropped", float64(v.worst.Microseconds())/1000, v.dropped)
			}).Style(s.FontSize(fontSmall), s.FontFeatures("tnum"), s.TextColor(s.RGBA(255, 255, 255, 0.78)))
			graph := ui.Box().Style(s.Width(fpsBars*2), s.Height(28))
			ui.Effect(func() {
				shown.Get()
				graph.Repaint()
			})
			graph.Draw(func(p *ui.Painter, r ui.Rect) {
				paintFPSGraph(p, r, *shown.Peek())
			})
		})
	})
}

// fpsGraphCeil is the interval at the top of the graph: 30 FPS.
const fpsGraphCeil = 33 * time.Millisecond

// paintFPSGraph draws one bar per recent frame, its height its interval, a
// line at the display's refresh and long frames in red.
func paintFPSGraph(p *ui.Painter, r ui.Rect, v fpsSample) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	h := func(d time.Duration) float32 {
		return r.H * float32(min(d, fpsGraphCeil)) / float32(fpsGraphCeil)
	}
	w := r.W / fpsBars
	x := r.X + r.W - float32(len(v.bars))*w
	for _, d := range v.bars {
		col := s.RGBA(120, 220, 140, 0.9)
		if v.refresh > 0 && d > v.refresh*3/2 {
			col = s.RGBA(255, 96, 96, 0.95)
		}
		bh := max(h(d), 1)
		p.Fill(ui.Rect{X: x, Y: r.Y + r.H - bh, W: max(w-0.5, 0.5), H: bh}, col, 0)
		x += w
	}
	if v.refresh > 0 {
		y := r.Y + r.H - h(v.refresh)
		p.Line(r.X, y, r.X+r.W, y, 1, s.RGBA(255, 255, 255, 0.35))
	}
}
