package app

import (
	"fmt"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The reader panel's scope switch, per-row override marks and footer. The
// Reading and Image tabs edit this work or the global defaults; Controls is
// always global.

// canPerWork reports whether this session can keep per-work settings: it needs a resolved account.
func (a *app) canPerWork() bool { return a.prefs != nil && a.account.Key() != "" }

func (a *app) readerTitle() string {
	r := a.reader
	if r.home != nil && r.home.title != "" {
		return r.home.title
	}
	return r.d.title
}

const (
	readerTabControls   = 2
	readerScopeHintMinH = 480 // Below this panel height the scope's explanation is left out.
)

// readerScopeBar sits under the tabs and is secondary to them. Controls has no scope, so it is left out there.
func (a *app) readerScopeBar() {
	if !a.canPerWork() {
		return
	}
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	ui.Show(live(func() bool { return a.readerTab != readerTabControls }), func() {
		ui.Column().Style(style.Gap(4)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(m.ReaderScopeApply()).Style(style.FontSize(fontSmall), style.Grow(1), style.MinWidth(0),
					style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
				ui.DynamicOn(live(func() int { return len(a.overrideNames()) }), func(n int) {
					work := m.ReaderScopeWork()
					if n > 0 {
						work = m.ReaderScopeWorkCount(n)
					}
					capsuleTabsWith(&a.readerScope, capsuleTabsOpts{Size: sizeSM, TrailingCount: true}, work, m.ReaderScopeGlobal()).
						Label(m.ReaderScope()).Style(style.NoShrink(true))
				})
			})
			// Short windows give the line to the settings.
			ui.Show(live(func() bool { return r.viewH-dockFloor-8-edge >= readerScopeHintMinH }), func() {
				ui.DynamicOn(live(func() string {
					if a.readerScope == scopeWork {
						return m.ReaderScopeWorkHint(a.readerTitle())
					}
					return m.ReaderScopeGlobalHint()
				}), panelHint)
			})
		})
	})
}

func (a *app) prefSwitch(name, label string, on func() bool, set func(bool)) func() ui.Element {
	return a.prefLine([]string{name}, label, func() func() ui.Element {
		el := toggle(on, set).Label(label)
		return func() ui.Element { return el }
	})
}

func (a *app) prefPick(names []string, key, label string, getOpts func() []option, value func() string, set func(string)) func() ui.Element {
	return a.prefLine(names, label, func() func() ui.Element {
		el := a.pickButtonAtLive(key, label, func() string {
			opts := getOpts()
			return opts[pick(opts, value())].label
		}, nil, style.AnchorTopEnd, func() []menuChoice {
			opts := getOpts()
			cur := pick(opts, value())
			items := make([]menuChoice, len(opts))
			for i, o := range opts {
				o := o
				items[i] = menuChoice{label: o.label, checkable: true, on: i == cur, do: func() { set(o.value) }}
			}
			return items
		})
		return func() ui.Element { return el }
	})
}

// prefLine draws an overridable row. In the work scope an overridden row
// gets a dot and a button that restores the global value; in the global
// scope it notes that this work keeps its own value. Rows with an empty
// label put the control first.
func (a *app) prefLine(names []string, label string, control func() func() ui.Element) func() ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	type mark struct{ work, over bool }
	state := live(func() mark {
		return mark{a.readerScope == scopeWork, a.canPerWork() && a.prefsOverridden(names...)}
	})
	var focusTarget func() ui.Element
	var restoreBtn ui.Element
	ui.Column().Key("pref-" + names[0]).Style(style.Gap(2)).Children(func() {
		ui.Row().Style(style.MinHeight(36), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Show(live(func() bool { s := state(); return s.work && s.over }), func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true),
						style.Background(func() style.Color { return kitTokens().Accent }))
				})
				if label != "" {
					ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0))
				} else {
					focusTarget = control()
				}
			})
			if label != "" {
				focusTarget = control()
			}
			ui.Show(live(func() bool { s := state(); return s.work && s.over }), func() {
				tip := m.ReaderPrefRestore(prefValueText(m, a.cfg, names))
				restore := kitIconButton(tip, iconHistory, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Tooltip: tip}).Key("restore")
				restoreBtn = restore
				restore.OnClick(act(func() {
					hadFocus := restore.Focused()
					a.restorePrefs(names...)
					if hadFocus && focusTarget != nil {
						if target := focusTarget(); target.Valid() {
							target.Focus(ui.FocusOptions{PreventScroll: true})
						}
					}
				}))
			})
		})
		ui.Show(live(func() bool { s := state(); return !s.work && s.over }), func() {
			ui.DynamicOn(live(func() string { return m.ReaderPrefKept(prefValueText(m, a.rc(), names)) }), panelHint)
		})
	})
	return func() ui.Element {
		if restoreBtn.Valid() {
			return restoreBtn
		}
		if focusTarget != nil {
			return focusTarget()
		}
		return ui.Element{}
	}
}

// prefSliderLine draws an overridable slider in a compact two-row layout so the
// label, percentage readout, and per-work restore button stay on one line above
// a full-width slider within readerPanelW.
func (a *app) prefSliderLine(names []string, label string, readout func(), control func() ui.Element) func() ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	type mark struct{ work, over bool }
	state := live(func() mark {
		return mark{a.readerScope == scopeWork, a.canPerWork() && a.prefsOverridden(names...)}
	})
	var sliderEl ui.Element
	var restoreBtn ui.Element
	ui.Column().Key("pref-" + names[0]).Style(style.Gap(2)).Children(func() {
		ui.Row().Style(style.MinHeight(30), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Show(live(func() bool { s := state(); return s.work && s.over }), func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true),
						style.Background(func() style.Color { return kitTokens().Accent }))
				})
				ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			})
			if readout != nil {
				readout()
			}
			ui.Show(live(func() bool { s := state(); return s.work && s.over }), func() {
				tip := m.ReaderPrefRestore(prefValueText(m, a.cfg, names))
				restore := kitIconButton(tip, iconHistory, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Tooltip: tip}).Key("restore")
				restoreBtn = restore
				restore.OnClick(act(func() {
					hadFocus := restore.Focused()
					a.restorePrefs(names...)
					if hadFocus && sliderEl.Valid() {
						sliderEl.Focus(ui.FocusOptions{PreventScroll: true})
					}
				}))
			})
		})
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			sliderEl = control()
		})
		ui.Show(live(func() bool { s := state(); return !s.work && s.over }), func() {
			ui.DynamicOn(live(func() string { return m.ReaderPrefKept(prefValueText(m, a.rc(), names)) }), panelHint)
		})
	})
	return func() ui.Element {
		if restoreBtn.Valid() {
			return restoreBtn
		}
		return sliderEl
	}
}

// readerScopeFoot summarizes this work's overrides and offers the bulk actions.
func (a *app) readerScopeFoot() func() ui.Element {
	if !a.canPerWork() {
		return nil
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	type foot struct {
		work, confirm, controls bool
		n                       int
		done                    string
	}
	var lastBtn ui.Element
	ui.DynamicOn(live(func() foot {
		return foot{a.readerScope == scopeWork, a.prefsConfirm, a.readerTab == readerTabControls, len(a.overrideNames()), a.prefsDone}
	}), func(f foot) {
		lastBtn = ui.Element{}
		if f.controls {
			return
		}
		ui.Column().Style(style.Gap(6), style.Padding(4, 0, 0)).Children(func() {
			switch {
			case f.work && f.confirm && f.n > 0:
				panelHint(m.ReaderApplyGlobalConfirm(a.overrideList(m), f.n))
				ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
					kitButton(m.ReaderCancel(), kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Key("apply-cancel").OnClick(act(func() { a.prefsConfirm = false }))
					lastBtn = onConfirmClick(kitButton(m.ReaderApplyGlobal(), kitButtonOpts{Variant: btnPrimary, Size: sizeSM}).Key("apply-confirm"), act(a.applyPrefsGlobally))
				})
			case f.work:
				text := m.ReaderWorkFollowsGlobal()
				switch {
				case f.done != "":
					text = prefsDoneText(m, f.done)
				case f.n > 0:
					text = m.ReaderWorkOverrides(f.n)
				}
				panelHint(text)
				if f.n > 0 {
					ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
						kitButton(m.ReaderRestoreAll(), kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Key("restore-all").OnClick(act(a.restoreAllPrefs))
						lastBtn = kitButton(m.ReaderApplyGlobal(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).Key("apply-global").OnClick(act(func() { a.prefsConfirm = true }))
					})
				} else if f.done == prefsRestored && a.canUndoRestore() {
					ui.Row().Style(style.Justify(style.End)).Children(func() {
						lastBtn = onConfirmClick(kitButton(m.SettingsUndo(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).Key("restore-undo"), act(a.undoRestorePrefs))
					})
				}
			default:
				text := m.ReaderGlobalSettingsHint()
				switch {
				case f.done != "":
					text = prefsDoneText(m, f.done)
				case f.n > 0:
					text = m.ReaderGlobalKeepsWork(a.readerTitle(), f.n)
				}
				panelHint(text)
			}
		})
	})
	return func() ui.Element { return lastBtn }
}

func prefsDoneText(m locales.Messages, done string) string {
	if done == prefsApplied {
		return m.ReaderPrefsApplied()
	}
	return m.ReaderPrefsRestored()
}

// overrideList names this work's overrides with their values, for the confirmation.
func (a *app) overrideList(m locales.Messages) string {
	var parts []string
	for _, n := range a.overrideNames() {
		parts = append(parts, m.ReaderPrefItem(prefName(m, n), prefValueText(m, a.rc(), []string{n})))
	}
	return strings.Join(parts, m.ReaderPrefSeparator())
}

func prefName(m locales.Messages, name string) string {
	switch name {
	case "dir":
		return m.ReaderPageDirection()
	case "strip":
		return m.SettingsReadingMode()
	case "double":
		return m.ReaderDoublePage()
	case "gap":
		return m.ReaderGap()
	case "offset":
		return m.ReaderOffsetFirst()
	case "stitch":
		return m.ReaderStitchSpreads()
	case "fit":
		return m.ReaderFitGroup()
	case "enhance":
		return m.ReaderEnhance()
	case "sharpen":
		return m.ReaderEnhanceSharpen()
	case "crop":
		return m.ReaderAutoCrop()
	case "split":
		return m.ReaderSplitWidePages()
	case "bright":
		return m.ReaderBrightness()
	case "warm":
		return m.ReaderWarmth()
	case "gray":
		return m.ReaderGrayscale()
	case "invert":
		return m.ReaderInvert()
	case "bg":
		return m.ReaderBackground()
	}
	return name
}

// prefValueText shows the value of the first named field under c.
func prefValueText(m locales.Messages, c *config, names []string) string {
	name := names[0]
	v := prefFieldNamed(name).get(c)
	label := func(opts []option) string { return opts[pick(opts, v)].label }
	switch name {
	case "dir":
		return label(readerDirectionOptions(m))
	case "strip":
		if v == prefOn {
			return m.ReaderStrip()
		}
		return m.ReaderPaged()
	case "fit":
		return label(readerFitOptions(m))
	case "enhance":
		return readerEnhanceOption(m, v).label
	case "bg":
		return label(readerBgOptions(m))
	case "bright", "warm":
		return fmt.Sprintf("%s%%", v)
	}
	if v == prefOn {
		return m.ReaderOn()
	}
	return m.ReaderOff()
}
