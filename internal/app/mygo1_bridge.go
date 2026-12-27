package app

import "github.com/egoist/mygo/ui"

// Transitional bridge: bindings read plain fields through epoch. Call touch after changing those fields.
// Route handlers through act or act1 because the public API has no post-handler callback.
var epoch = ui.NewSignal(0)

// contentEpoch advances with epoch except when a handler only landed covers, which arrive dozens at a time while a page scrolls.
// Large structure reads it instead of epoch and leaves the cover-dependent parts inside to bind themselves through live.
var contentEpoch = ui.NewSignal(0)

func touch() {
	contentEpoch.Update(func(n int) int { return n + 1 })
	touchCovers()
}

// touchCovers follows a handler that changed nothing but cover images and the colors derived from them.
func touchCovers() { epoch.Update(func(n int) int { return n + 1 }) }

func live[T any](fn func() T) func() T { return func() T { epoch.Get(); return fn() } }

// tick advances the app clock before handling input. Without frames, the previous clock value can make event times and deadlines stale.
var tick = func() {}

func act(fn func()) func() { return func() { tick(); fn(); touch() } }

// actCovers is act for a handler that only lands covers.
func actCovers(fn func()) func() { return func() { tick(); fn(); touchCovers() } }

func act1[T any](fn func(T)) func(T) { return func(v T) { tick(); fn(v); touch() } }

// bridge binds a comparable field to a signal: touch propagates field changes to the signal, and user changes write back to the field.
// Use it for dialogs, overlays, inputs, radio selections, or sliders that expect a *ui.Signal[T].
func bridge[T comparable](p *T) *ui.Signal[T] {
	sig := ui.NewSignal(*p)
	ui.Watch(live(func() T { return *p }), func(v, _ T) { sig.Set(v) })
	ui.Watch(sig.Get, func(v, _ T) {
		if *p != v {
			*p = v
			touch()
		}
	})
	return sig
}

func bridgeBool(p *bool) *ui.Signal[bool] { return bridge(p) }

// bridgeOnChange registers a handler first so the user change writes back immediately.
// Normal bridge writeback waits until the input batch finishes. A later OnChange registered by the caller could read the old value;
// touching and rebuilding the control there could also discard the queued writeback entirely.
func bridgeOnChange[T comparable](el ui.Element, p *T, sig *ui.Signal[T]) {
	el.OnChange(func() {
		if v := sig.Peek(); *p != v {
			*p = v
			touch()
		}
	})
}

// latestView tells a view apart from the one it replaces. Keep it with the state that outlives both.
// Rebuilding a view in place, as themeScope does, mounts the new one before cleaning up the old one, whose cleanup would
// otherwise undo what the new one has just set up.
type latestView int

// onCleanup runs fn when the view being built goes away, unless a newer one has taken over by then.
func (v *latestView) onCleanup(fn func()) {
	*v++
	mine := *v
	ui.OnCleanup(func() {
		if *v == mine {
			fn()
		}
	})
}

// themeScope rebuilds body on appearance, accessibility preference, or Regular changes because text colors and effects are chosen during construction.
// That rebuild discards element state such as scroll position.
func themeScope(body func()) {
	type look struct {
		dark, contrast, motion, transparency, regular bool
	}
	c := ui.Current()
	ui.DynamicOn(live(func() look {
		_ = c.Preferences()
		p := kitPrefs()
		return look{c.Theme().Dark, p.HighContrast, p.ReduceMotion, p.ReduceTransparency, glassStyleNow == glassRegular}
	}), func(look) { body() })
}
