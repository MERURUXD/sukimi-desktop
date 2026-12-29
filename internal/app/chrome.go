package app

import (
	"runtime"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	edge     = 12
	sideW    = 216
	sideRoom = edge + sideW // With the sidebar open, as pageLeft. Pages follow app.sideRoom and app.pageLeft.
	pageLeft = sideRoom + 24
	barH     = 44 // Shared height of top-level floating bars, aligned with the window controls.
	barBtn   = 36
	barPad   = (barH - barBtn) / 2 // Inset for concentric corner radii.
	ctrlH    = barBtn              // Match the inner buttons' height so the sticky controls can fit in the top bar.
	ctrlR    = ctrlH / 2
	capsW    = 3*barBtn + 2*barPad
	dragH    = edge + barH
	chromeR  = 20
	navInset = 8 // Distance from navigation items to the sidebar edge, including the glass's transparent 1 DIP border.
	itemR    = chromeR - navInset
	capsR    = barH / 2
)

// capsRoom reserves space for the top-right window-control pill. macOS only needs the margin.
func capsRoom() float32 {
	if macUI {
		return 14
	}
	return 14 + capsW + 12
}

// capsRoom returns the right inset for top-bar elements, collapsing to the outer margin when fullscreen hides custom window controls.
func (a *app) capsRoom() float32 {
	if a.isFullScreen() {
		return 14
	}
	return capsRoom()
}

// Match MyGo navigation shortcuts: ⌘[ on macOS (Option+Left moves by words in text inputs) and Alt+Left elsewhere.
var backMods, backKey, backKeyName = func() (ui.Modifiers, ui.Key, string) {
	if runtime.GOOS == "darwin" {
		return ui.Super, ui.KeyBracketLeft, "⌘["
	}
	return ui.Alt, ui.KeyLeft, "Alt+←"
}()

// onBack registers the mouse Back button and keyboard shortcut at window scope.
func onBack(fn func()) {
	cb := act(fn)
	ui.Shortcut(0, ui.KeyBack, cb)
	ui.Shortcut(backMods, backKey, cb)
}

// navGlass leaves shadows off because they would not follow a morphing popup; the shader draws the rim light.
// A transparent 1 DIP border preserves layout. This wraps containers such as menus, floating bars, and pills,
// not interactive controls. Autofocusing the container does not draw a focus ring; the child controls still do.
func navGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassClear)
}

// Dense text popups need a diffused backdrop even when narrow, so underlying content does not show through the text.
func panelGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassPanel)
}

func navGlassFor(e ui.Element, role glassRole) ui.Element {
	return glassContainer(e, liquid{role: role})
}

func glassContainer(e ui.Element, g liquid) ui.Element {
	return e.Material(g).Style(s.BorderWidth(1), s.BorderColor(s.Transparent)).FocusRing(false)
}

// formGlass is panelGlass for a large form, whose fields have to read over anything behind it.
func formGlass(e ui.Element) ui.Element {
	return glassContainer(e, liquid{role: glassPanel, form: true})
}

// formVeil is how much of the panel color covers what a form panel's glass shows. Zero leaves it as other panels;
// the levels under comparison are 0, 0.3, 0.55 and 0.8.
var formVeil float32

// formVeilColor is the cover at the current strength, in the color of the solid fallback.
func formVeilColor(t *ui.Theme) s.Color {
	if formVeil <= 0 {
		return s.Color{}
	}
	return homeCardColor(t).Alpha(formVeil)
}

// sidebarGlass uses navGlass and layers on external reflections when enabled.
func sidebarGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassAmbient)
}

// sidebarGlassWhen is sidebarGlass for a panel with only the page background behind it while bare reports true.
// Its reflection still reads what lies beside it.
func sidebarGlassWhen(e ui.Element, bare func() bool) ui.Element {
	c := ui.Current()
	return sidebarGlass(e).MaterialFunc(func() ui.Material {
		g, page := liquid{role: glassAmbient}, c.Theme().Background
		if bare() {
			g.ground = page
		}
		return g
	})
}

// The drag strip overlays content. Interactive controls inside the top dragH, such as Back in Details, must paint after windowChrome.
func (a *app) windowChrome() {
	a.dragStrip()
	a.windowButtons()
}

func (a *app) dragStrip() {
	ui.Show(live(func() bool { return !a.isFullScreen() }), func() {
		ui.Box().Key("dragStrip").DragWindow().Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(live(a.capsRoom)),
			s.Height(live(func() s.Length {
				// The library's title row starts under the strip and has controls. Scrolled away, its floating bar drags the window.
				library := a.section == sectionLib && a.shownDetail() == nil && a.hasShelfItems() && !a.shelfStuck()
				// So does that of the history.
				h := a.history
				history := a.section == sectionHistory && a.shownDetail() == nil && h != nil && !h.bar.stuck(&h.list)
				if library || history || a.section == sectionSettings && a.settingsPage != "" {
					return s.Px(shelfTop)
				}
				return s.Px(dragH)
			})),
		)
	})
}

// MaximizeButton preserves the native Windows 11 Snap Layouts hover affordance.
func (a *app) windowButtons() {
	a.windowButtonsWith(nil)
}

func (a *app) windowButtonsWith(setup func(ui.Element)) {
	// Tests can toggle macUI or fullscreen after the view mounts. Subscribe to epoch so touch updates the custom controls.
	ui.Show(live(func() bool { return !macUI && !a.isFullScreen() }), func() {
		caps := a.windowButtonCaps(ui.Current())
		if setup != nil && caps.Valid() {
			setup(caps)
		}
	})
}

func (a *app) windowButtonCaps(c *ui.Context) ui.Element {
	m := locales.In(c.Locale())
	// The transparent border counts toward size. Reduce padding by one unit to keep the pill at barH by capsW.
	caps := ui.Row().Key("windowButtons").Style(s.Position(s.Absolute), s.Top(edge), s.Right(14), s.Padding(barPad-1), s.Radius(capsR))
	return navGlass(caps).Children(func() {
		button := func(label string, icon *ui.SVG, do func()) ui.Element {
			hov := ui.NewSignal(false)
			b := ui.ButtonBase().Label(label).Tooltip(label).Style(
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.Background(rowHover)),
			)
			b.OnHover(hov.Set)
			b.OnClick(act(func() { run(do) }))
			return b.Children(func() {
				animIcon(icon, 14, iconAnimOpts{Hovered: hov.Get})
			})
		}
		button(m.ChromeMinimize(), iconMinimize, a.shell.minimize)
		maxHov := ui.NewSignal(false)
		maxLabel := live(func() string {
			if a.shell.maximized != nil && a.shell.maximized() {
				return m.ChromeRestore()
			}
			return m.ChromeMaximize()
		})
		maxBtn := ui.ButtonBase().Label(maxLabel).Tooltip(maxLabel).MaximizeButton().Style(
			s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(rowHover)),
		)
		maxBtn.OnHover(maxHov.Set)
		maxBtn.OnClick(act(func() { run(a.shell.toggleMaximize) }))
		maxBtn.Children(func() {
			ui.Show(live(func() bool { return a.shell.maximized != nil && a.shell.maximized() }), func() {
				animIcon(iconRestore, 14, iconAnimOpts{Hovered: maxHov.Get})
			})
			ui.Show(live(func() bool { return a.shell.maximized == nil || !a.shell.maximized() }), func() {
				animIcon(iconMaximize, 14, iconAnimOpts{Hovered: maxHov.Get})
			})
		})

		closeHov := ui.NewSignal(false)
		closeBtn := ui.ButtonBase().Label(m.ChromeClose()).Tooltip(m.ChromeClose()).Style(
			s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(s.Hex("#c42b1c")), s.TextColor(s.Hex("#ffffff"))),
		)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.OnClick(act(func() { run(a.shell.close) }))
		closeBtn.Children(func() {
			ui.Show(closeHov.Get, func() {
				animIcon(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get, Color: s.Hex("#ffffff")})
			})
			ui.Show(func() bool { return !closeHov.Get() }, func() {
				animIcon(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get})
			})
		})
	})
}
