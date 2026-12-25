package app

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// gaugeStay is how long the readout stays after the last pinch or modifier-wheel step; neither reports its end.
const gaugeStay = 900 * time.Millisecond

// gaugeRetry is the pause after which pushing against the limit counts as another try. A pinch reports many steps a second,
// so answering each of them would keep restarting the bump.
const gaugeRetry = 200 * time.Millisecond

const (
	gaugeH   = 32
	gaugeGap = 8 // Between the readout and a notice above it.
)

// zoomGauge drives the brief readout of the paged zoom or the strip width while the user changes it.
type zoomGauge struct {
	seq   uint64 // Increments on each step so the readout restarts its timer.
	on    bool
	limit bool // The last step pushed against the smallest or largest value.
}

func (r *reader) noteGauge(before, after float64) {
	r.gauge = zoomGauge{seq: r.gauge.seq + 1, on: true, limit: before == after}
}

func (r *reader) gaugeShown() bool { return r.gauge.on && r.end == nil }

// gaugeRoom is the extra height notices leave for the readout, which sits where they normally do.
// It is not part of bottomFloor because the readout itself is placed on that floor.
func (a *app) gaugeRoom() float32 {
	if a.screen == screenReader && a.reader != nil && a.reader.gaugeShown() {
		return gaugeH + gaugeGap
	}
	return 0
}

// gaugeView shows the current value above the bottom bar. Changes made elsewhere, such as the settings slider or a double-click, do not show it.
func (a *app) gaugeView(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	bump := ui.NewAnimated(1, ui.Snappy)
	var last time.Time
	var limited bool
	ui.Watch(live(func() uint64 { return r.gauge.seq }), func(_, _ uint64) {
		now := c.Now()
		if r.gauge.limit && (!limited || now.Sub(last) >= gaugeRetry) {
			bump.Play([]ui.Keyframe{{Value: 1}, {Value: 1.12, At: 90 * time.Millisecond}, {Value: 1, At: 260 * time.Millisecond}})
		}
		last, limited = now, r.gauge.limit
		stop()
		cancel = c.After(gaugeStay, act(func() {
			cancel = nil
			r.gauge.on, r.gauge.limit = false, false
		}))
	})
	ui.OnCleanup(stop)

	ui.Show(live(r.gaugeShown), func() {
		ui.Row().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Justify(style.Center),
			style.Bottom(func() float32 { return max(a.bottomFloor(), 8) + 12 }),
			style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
			ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}),
		).IgnoreInput(true).AccessHidden(true).Children(func() {
			navGlass(ui.Box()).Style(
				style.Height(gaugeH), style.Padding(0, 14), style.Radius(gaugeH/2), style.Align(style.Center), style.Justify(style.Center),
				ui.LivePose(ui.AnimatedPose{Scale: bump}),
			).Children(func() {
				ui.Text(live(func() string {
					if r.mode == "strip" {
						return m.ReaderWidthPercent(int(math.Round(r.stripWidth)))
					}
					return m.ReaderZoomPercent(int(math.Round(float64(r.zoom) * 100)))
				})).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
			})
		})
	})
}
