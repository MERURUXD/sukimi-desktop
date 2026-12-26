package app

import (
	"strings"
	"time"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The sidebar folds to a rail of its icons, and the page takes the room. The icons keep their order and spacing, and
// close up where a group's heading was: a short line in its place still tells the groups apart.

const (
	railW       = 56
	sidePageGap = pageLeft - sideRoom // Between the sidebar and the page.
	railDot     = 7
	railGroupH  = 12 // What a group's heading takes in the rail, with its line in the middle.
	railLineW   = 18
)

// sideFold moves the sidebar, and the page beside it, between open and folded.
var sideFold = ui.Animation{Duration: 560 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}

// sideOpen reports whether the sidebar shows its text. Settings needs its list
// of tabs, and the search field room to type in, whatever the user chose.
func (a *app) sideOpen() bool {
	return !a.cfg.SidebarFolded || a.section == sectionSettings || a.sidePeek
}

// startSidePose is called where the window's view is built, above every screen.
func (a *app) startSidePose() {
	a.sidePose = ui.AnimateTo(live(func() float32 { return boolF(a.sideOpen()) }), sideFold)
}

// sideK is 1 with the sidebar open and 0 with it folded.
func (a *app) sideK() float32 {
	if a.sidePose == nil {
		return boolF(a.sideOpen())
	}
	return a.sidePose.Get()
}

// sideInk is the opacity of the sidebar's text: it goes before the edge reaches it and comes once there is room.
func (a *app) sideInk() float32 { return clamp01((a.sideK() - 0.4) / 0.6) }

// railInk is the opacity of what only the rail shows.
func (a *app) railInk() float32 { return clamp01(1 - a.sideK()/0.5) }

// sideTextShown keeps controls that have no place in the rail until they have faded.
func (a *app) sideTextShown() bool { return a.sideOpen() || a.sideInk() > 0 }

func (a *app) sideWidth() float32 { return lerp(railW, sideW, a.sideK()) }

// sideRowW is given to rows, whose text would otherwise keep them wider than the rail.
func (a *app) sideRowW() float32 { return a.sideWidth() - 2*navInset }

// sideRoom is what the sidebar takes of the window from the left, and pageLeft where a page's content starts.
func (a *app) sideRoom() float32 { return edge + a.sideWidth() }
func (a *app) pageLeft() float32 { return a.sideRoom() + sidePageGap }

func noSide() float32 { return 0 }

// pagePad is the padding or margin of a page's content, which starts more to the right of pageLeft.
func (a *app) pagePad(top, right, bottom, more float32) func() style.Edges {
	return func() style.Edges { return style.Pad(top, right, bottom, a.pageLeft()+more) }
}

// sideFoldKey is the system's shortcut for a sidebar on macOS, and the usual one elsewhere.
func sideFoldKey() (ui.Modifiers, ui.Key, string) {
	if macUI {
		return ui.Ctrl | ui.Super, ui.KeyS, "⌃⌘S"
	}
	return ui.Ctrl, ui.KeyB, "Ctrl+B"
}

func (a *app) toggleSidebar() {
	if a.section == sectionSettings {
		return
	}
	if a.sidePeek { // Open only for the search field.
		a.sidePeek = false
	} else {
		a.cfg.SidebarFolded = !a.cfg.SidebarFolded
		a.saveConfig()
	}
	// The rail hides the search field, which must not go on taking keys.
	if !a.sideOpen() && a.sideTyping != nil && a.sideTyping() && a.mainNav.Valid() {
		a.mainNav.Focus()
	}
}

// sideFoldButton stays in the top row and only slides sideways. Settings leaves it out, and the theme switch beside it does not move.
func (a *app) sideFoldButton(top func() float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	open := live(a.sideOpen)
	name := func() string {
		if open() {
			return m.NavSidebarFold()
		}
		return m.NavSidebarUnfold()
	}
	b := ui.ButtonBase().Key("side-fold").Label(name).Expanded(open).
		Tooltip(func() string { _, _, key := sideFoldKey(); return m.NavSidebarShortcut(name(), key) }).
		TooltipPlacement(railTip).Style(
		style.Position(style.Absolute), style.Top(top),
		style.Right(func() float32 { return lerp((railW-2-toggleSize)/2, sideTopPad+toggleSize+4, a.sideK()) }), // Less the glass's border.
		style.Width(toggleSize), style.Height(toggleSize), style.Radius(toggleSize/2),
		style.Align(style.Center), style.Justify(style.Center),
		style.Hover(style.Background(rowHover)),
	)
	b.OnHover(hov.Set)
	b.OnClick(act(a.toggleSidebar))
	b.Children(func() { animIcon(iconSidebar, navGlyphSize, iconAnimOpts{Hovered: hov.Get}) })
}

// railTip puts a rail's tooltips beside it, off the icons above and below.
var railTip = ui.Placement{Side: ui.SideRight, Align: style.Center, Offset: 10}

// railGroup holds a group's heading, which gives way to a line in the rail.
func (a *app) railGroup(head func() ui.Element) {
	box := ui.Column().Style(style.NoShrink(true), style.Justify(style.Center)) // The text fades out where the line comes in.
	box.Children(func() {
		e := head()
		e.Style(style.NoShrink(true))
		size := e.Size()
		box.Style(style.Dynamic(func() style.Attr {
			k := a.sideK()
			if k >= 1 { // The heading's own height, which depends on the font.
				return style.Of()
			}
			return style.Height(lerp(railGroupH, size.Get().Height, k))
		}))
		ui.Row().IgnoreInput(true).AccessHidden(true).Style(
			style.Position(style.Absolute), style.Left(12+(navGlyphSize-float32(railLineW))/2), style.Top(0), style.Bottom(0), // On the icons' axis.
			style.Align(style.Center), style.Opacity(a.railInk),
		).Children(func() {
			ui.Box().Style(style.Width(railLineW), style.Height(1), style.Background(func() style.Color {
				tk := kitTokens()
				if tk.HighContrast {
					return tk.InkSecondary
				}
				return tk.InkSecondary.Alpha(0.45)
			}))
		})
	})
}

// The corner of a navigation icon, for its dot.
const (
	railDotX = 12 + navGlyphSize - 3
	railDotY = (navRowH-navGlyphSize)/2 - 3
)

// railDotAt marks a rail icon that has something to report.
func (a *app) railDotAt(x, y float32, fill func() style.Color) {
	ui.Box().IgnoreInput(true).AccessHidden(true).Style(
		style.Position(style.Absolute), style.Left(x), style.Top(y),
		style.Width(railDot), style.Height(railDot), style.Radius(float32(railDot)/2),
		style.Background(fill), style.Opacity(a.railInk),
	)
}

func (a *app) railInitial(t *ui.Theme, name string) {
	const size = 20
	ui.Box().IgnoreInput(true).AccessHidden(true).Style(
		style.Position(style.Absolute), style.Left(12+(navGlyphSize-size)/2), style.Top((navRowH-size)/2),
		style.Width(size), style.Height(size), style.Radius(6), style.Background(fillColor(t)),
		style.Align(style.Center), style.Justify(style.Center), style.Opacity(a.railInk),
	).Children(func() {
		ui.Text(shelfInitial(name)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(t.Text), style.SingleLine(true))
	})
}

// shelfInitial stands for a shelf in the rail when it has no icon of its own: the default one is the library's too.
func shelfInitial(name string) string {
	name = strings.TrimSpace(name)
	for i, r := range name {
		// Keep what belongs to the first character, as an emoji's joiners and variation selectors.
		if i == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == '\u200d' || strings.HasSuffix(name[:i], "\u200d") || r >= 0x1f3fb && r <= 0x1f3ff {
			continue
		}
		return strings.ToUpper(name[:i])
	}
	return strings.ToUpper(name)
}

// windowLightsAlpha is how much of the macOS window buttons shows. They leave with the sidebar's text, and are back
// wherever the sidebar is not, and in full screen, where the system slides them in with the menu bar.
func (a *app) windowLightsAlpha() float32 {
	if a.screen != screenMain || a.isFullScreen() {
		return 1
	}
	return a.sideInk()
}

func (a *app) syncWindowLights() {
	if a.shell.windowLights != nil {
		a.shell.windowLights(a.windowLightsAlpha())
	}
}
