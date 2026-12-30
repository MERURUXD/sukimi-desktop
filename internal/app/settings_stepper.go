package app

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stepSaveDelay collects a run of clicks into one write. A write that finds its section busy waits this long again.
const stepSaveDelay = 500 * time.Millisecond

type stepperOpts struct {
	key      string
	label    func() string // Names the group for screen readers, including the current value. May be nil.
	dec, inc func() string
	value    func() int // Nil draws a joined pair of buttons, for a number shown elsewhere.
	min, max int
	can      func(delta int) bool // Replaces the min and max check when set.
	off      func() bool          // May be nil.
	roll     *digitRoll
	step     func(delta int)
}

// stepper adjusts a small whole number within a short range. Use a number input for wide ranges and values with units.
func stepper(o stepperOpts) {
	c := ui.Current()
	tk := kitTokens()
	off := func() bool { return o.off != nil && o.off() }
	row := ui.Row().Key(o.key).Role(ui.RoleGroup)
	if o.label != nil {
		row.Label(o.label)
	}
	row.Style(
		style.MinHeight(32), style.Padding(2), style.Radius(radiusPill), style.Gap(2), style.Align(style.Center), style.NoShrink(true),
		style.Background(func() style.Color { return fillColor(c.Theme()) }),
	)
	if tk.HighContrast {
		row.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	pair := o.value == nil
	can := o.can
	if can == nil {
		can = func(delta int) bool {
			if delta < 0 {
				return o.value() > o.min
			}
			return o.value() < o.max
		}
	}
	row.Children(func() {
		var decBtn, incBtn ui.Element
		button := func(key string, label func() string, glyph string, icon *ui.SVG, delta int) ui.Element {
			b := ui.ButtonBase().Key(o.key+key).Label(label).Disabled(func() bool { return off() || !can(delta) }).Style(
				style.Width(28), style.Height(28), style.Radius(14),
				style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(rowHover)),
				style.Disabled(style.Opacity(0.4)),
			).OnClick(act(func() {
				self, other := incBtn, decBtn
				if delta < 0 {
					self, other = decBtn, incBtn
				}
				wasFocused := self.Valid() && ui.Untrack(self.Focused)
				focusVisible := wasFocused && ui.Untrack(self.FocusVisible)
				var before int
				if !pair {
					before = ui.Untrack(o.value)
				}
				o.step(delta)
				if !pair {
					if after := ui.Untrack(o.value); after != before {
						msg := strconv.Itoa(after)
						if o.label != nil {
							msg = ui.Untrack(o.label)
						}
						c.Announce(msg)
					}
				}
				if wasFocused && other.Valid() && !ui.Untrack(off) && !ui.Untrack(func() bool { return can(delta) }) && ui.Untrack(func() bool { return can(-delta) }) {
					other.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: focusVisible})
				}
			}))
			if pair {
				// Wider than the number form: these two are the whole control.
				b.Style(style.Width(40), style.Height(32), style.Radius(16))
				b.Tooltip(label())
			}
			b.Children(func() {
				if pair {
					ui.Icon(icon).Style(style.Width(16), style.Height(16))
					return
				}
				ui.Text(glyph).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
			return b
		}
		decBtn = button("-dec", o.dec, "−", iconMinus, -1)
		if pair {
			ui.Box().Style(style.Width(1), style.Height(16), style.Background(tk.Border), style.NoShrink(true))
		} else {
			ui.DynamicOn(o.value, func(n int) {
				rollingText(o.roll, strconv.Itoa(n), style.Of(style.FontSize(fontBody), style.FontWeight(700)), rollOpts{Centered: true, Fixed: true}).
					Style(style.MinWidth(24), style.Padding(0, 4), style.TextAlign(style.Center), style.Opacity(func() float32 {
						if off() {
							return 0.4
						}
						return 1
					}))
			})
		}
		incBtn = button("-inc", o.inc, "+", iconPlus, 1)
	})
}

// stepDraft is the number the user stepped to, shown until the server confirms it.
type stepDraft struct {
	want           int
	dirty, sending bool
	cancel         func()
	roll           digitRoll
}

type settingStepOpts struct {
	min, max int
	value    func() int
	off      func() bool
	// save starts one write and later calls done exactly once. It returns false, without calling done, while the section cannot take a write.
	save func(n int, done func(ok bool)) bool
}

// settingStepper is a row for a small whole number stored on the server. It stays usable during its own write, so rapid clicks are not lost:
// they add up and the last number is written once. A failed write drops the draft, leaving the value reread from the server.
func (a *app) settingStepper(key, label, hint string, o settingStepOpts) {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingSteps == nil {
		a.settingSteps = map[string]*stepDraft{}
	}
	d := a.settingSteps[key]
	if d == nil {
		d = &stepDraft{}
		a.settingSteps[key] = d
	}
	shown := func() int {
		if d.dirty {
			return d.want
		}
		return o.value()
	}
	var arm func()
	flush := act(func() {
		d.cancel = nil
		if a.settingSteps[key] != d || !d.dirty || d.sending {
			return // The session ended, or the write in flight sends the newer number when it returns.
		}
		if d.want == o.value() {
			d.dirty = false
			return
		}
		sent := d.want
		d.sending = o.save(sent, func(ok bool) {
			d.sending = false
			switch {
			case !ok:
				if d.cancel != nil {
					d.cancel()
					d.cancel = nil
				}
				d.dirty = false
			case d.want == sent:
				d.dirty = false
			case d.cancel == nil:
				arm()
			}
		})
		if !d.sending {
			if o.off != nil && o.off() {
				d.dirty = false // The server state became unknown; show what was last read.
				return
			}
			arm()
		}
	})
	arm = func() {
		if d.cancel != nil {
			d.cancel()
		}
		d.cancel = c.After(stepSaveDelay, flush)
	}
	var off func() bool
	if o.off != nil {
		off = live(o.off)
	}
	settingRowWith(label, hint, settingOpts{off: off}, func() {
		stepper(stepperOpts{
			key: "step-" + key, min: o.min, max: o.max, roll: &d.roll,
			label: live(func() string { return m.SettingsPickerAria(label, strconv.Itoa(shown())) }),
			dec:   func() string { return m.SettingsStepDown(label) },
			inc:   func() string { return m.SettingsStepUp(label) },
			value: live(shown), off: off,
			step: func(delta int) {
				d.want, d.dirty = min(max(shown()+delta, o.min), o.max), true
				arm()
			},
		})
	})
}
