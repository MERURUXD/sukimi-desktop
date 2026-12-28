package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type navItem struct {
	section string
	label   func(locales.Messages) string
	motion  *navMotion
}

var navItems = []navItem{
	{sectionHome, locales.Messages.NavHome, motionHome},
	{sectionLib, locales.Messages.NavLibrary, motionLibrary},
	{sectionUpdate, locales.Messages.NavUpdates, motionUpdates},
	{sectionHistory, locales.Messages.NavHistory, motionHistory},
	{sectionStats, locales.Messages.NavStats, motionStats},
	{sectionBrowse, locales.Messages.NavBrowse, motionBrowse},
	{sectionDownload, locales.Messages.NavDownloads, motionDownloads},
}

// Use a translucent selection fill over varied glass backdrops; opaque light gray lacks contrast on dark glass.
func navSelected(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.16))
}

// Override AccentText with body ink for MyGo's focused sidebar selection, which uses a light accent fill in dark mode.
var navThemes = map[*ui.Theme]*ui.Theme{
	lightTheme: navTheme(lightTheme), darkTheme: navTheme(darkTheme),
	lightThemeHC: navTheme(lightThemeHC), darkThemeHC: navTheme(darkThemeHC),
}

func navTheme(t *ui.Theme) *ui.Theme {
	n := *t
	n.AccentText = t.Text
	// Let cover-derived color pass through the sidebar's hover fill.
	n.SurfaceHover = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.13, 0.08))
	return &n
}

// Keep this key stable when detail backdrops and flying covers mount or unmount.
func (a *app) sidebar() {
	c := ui.Current()
	side, hasLights := sideFrame("sidebar")
	side.Style(style.Width(a.sideWidth))
	sideSize := side.Size()
	side.OnHover(func(in bool) {
		if a.sideHover != nil {
			a.sideHover(in)
		}
	})
	sidebarGlassWhen(side, live(a.sideBare)).Children(func() {
		inSettings := live(func() bool { return a.section == sectionSettings })
		// The theme switch and the fold button stay put while the lists slide. Beside the macOS window controls both
		// lists share their row; otherwise each list's top row keeps an empty slot and the buttons float over it.
		ui.Show(hasLights, func() { sideTopRow(nil, toggleSlot) })
		var from sideFrom
		ui.Column().Key("side-pane").Style(style.Grow(1), style.Overflow(style.ClipX)).Children(func() {
			ui.DynamicOn(inSettings, func(on bool) {
				enter := sideEnter(from.next(on), on)
				if on {
					ui.Column().Key("side-settings").Style(style.Grow(1), enter).Children(func() {
						a.settingsHead(!ui.Untrack(hasLights))
						head := float32(46)
						if ui.Untrack(hasLights) {
							head += 32
						}
						a.nav(bridge(&a.settingsTab), "settings-nav", locales.In(c.Locale()).NavSettingsTabs(), func() float32 { return max(sideSize.Get().Height-head, 0) }, func(t *ui.Theme, _ *ui.Signal[string]) { a.settingsNav(t) })
					})
					return
				}
				ui.Column().Key("side-main").Style(style.Grow(1), enter).Children(func() {
					ui.Show(func() bool { return !hasLights() }, func() {
						sideTopRow(func() {
							ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Height(32), style.PaddingTop(6), style.SingleLine(true), style.Opacity(a.sideInk))
						}, toggleSlot)
					})
					a.globalSearch()
					a.nav(a.navSignal(c), mainNavKey, locales.In(c.Locale()).NavNavigation(), func() float32 { return max(sideSize.Get().Height-92, 0) }, a.navList)
				})
			})
		})
		// Match sideFrame's top padding and sideTopRow's centering and right padding.
		top := func() float32 { return sideTop(hasLights()) + (32-toggleSize)/2 }
		foldable := func() bool { return !inSettings() }
		ui.Show(live(a.sideTextShown), func() {
			ui.Box().Key("side-toggle").Style(
				style.Position(style.Absolute), style.Top(top), style.Right(sideTopPad),
				style.Opacity(a.sideInk),
			).IgnoreInput(func() bool { return !live(a.sideOpen)() }).Children(a.themeToggle)
		})
		ui.Show(foldable, func() { a.sideFoldButton(top) })
	})
}

// sideBare reports whether nothing but the page background can lie behind the sidebar.
func (a *app) sideBare() bool {
	if a.stripsUnder.Get() > 0 {
		return false
	}
	if a.section == sectionHome && a.homePage != nil && a.homePage.editing {
		return false // Cards can be dragged under it.
	}
	return a.shownDetail() == nil // A detail page washes it with the cover.
}

// sideFrame reduces top padding to align the first row with macOS window controls when visible; fullscreen hides them.
func sideFrame(key string) (side ui.Element, hasLights func() bool) {
	bar := ui.Current().TitleBar()
	hasLights = func() bool { return bar.Get().Left > 0 }
	side = ui.Column().Key(key).DragWindow().Style(
		style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge),
		style.Width(sideW), style.Radius(chromeR),
		style.PaddingTop(func() float32 { return sideTop(hasLights()) }),
	)
	return side, hasLights
}

const sideTopPad = 10 // Right of the sidebar's top row.

func sideTop(lights bool) float32 {
	if lights {
		return barH/2 - 16
	}
	return 12
}

// toggleSlot holds the theme switch's place in a sliding top row; the switch itself is drawn above the lists.
func toggleSlot() {
	ui.Box().Style(style.Width(toggleSize), style.Height(toggleSize), style.NoShrink(true))
}

// sideTopRow places head on the left and the theme switch on the right. Pass nil for head when macOS window controls occupy the left side.
func sideTopRow(head, toggle func()) {
	ui.Row().Style(style.Height(32), style.Padding(0, sideTopPad, 0, 18), style.Align(style.Center)).Children(func() {
		if head != nil {
			head()
		}
		ui.Spacer()
		toggle()
	})
}

// peekToSearch opens a folded sidebar while its search field is in use. It folds again once the field has lost the focus
// and the pointer is gone, so that nothing moves under a click.
func (a *app) peekToSearch(row ui.Element, in *ui.TextInputElement) {
	var over bool
	settle := func() {
		if peek := a.cfg.SidebarFolded && (in.Focused() || over && a.sidePeek); peek != a.sidePeek {
			a.sidePeek = peek
			touch()
		}
	}
	row.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress && e.Button == 0 && !a.sideOpen() {
			in.Focus() // The rail shows only the field's icon.
		}
	})
	ui.Watch(in.Focused, func(_, _ bool) { settle() })
	a.sideHover = func(on bool) { over = on; settle() }
	a.sideTyping = in.Focused
	a.sideSearch.onCleanup(func() { a.sidePeek, a.sideHover, a.sideTyping = false, nil, nil })
}

func (a *app) globalSearch() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	o := kitInputOpts{
		Search:      true,
		Size:        sizeSM,
		Label:       m.NavSearchAll(),
		Placeholder: m.NavSearch(),
		OnClear:     a.clearSearch,
		FillFn: live(func() style.Color {
			if a.section == sectionSearch {
				return navSelected(t)
			}
			return style.Color{}
		}),
	}
	row, in := kitTextInput(&a.searchInput, o)
	row.Role(ui.RoleSearch).Label(m.NavSearchAll()).Style(style.Margin(10, navInset-1, 4, navInset-1), style.Overflow(style.ClipX))
	row.Tooltip(live(func() string {
		if a.sideOpen() {
			return ""
		}
		return m.NavSearchAll()
	})).TooltipPlacement(railTip)
	in.Style(style.Opacity(a.sideInk))
	a.peekToSearch(row, in)
	in.OnSubmit(act(a.startSearch))
	if a.barSearch != nil {
		ui.Watch(a.barSearch.Get, func(want, _ bool) {
			if want {
				a.barSearch.Set(false)
				in.Focus()
			}
		})
	}
}

const mainNavKey = "main-nav"

// navSignal follows the main sidebar's selection, a section or a shelf. The keyboard and clicks change it through openNav.
func (a *app) navSignal(c *ui.Context) *ui.Signal[string] {
	id := live(func() string { return a.navID(c) })
	sig := ui.NewSignal(ui.Untrack(id))
	ui.Watch(id, func(v, _ string) { sig.Set(v) })
	return sig
}

// sideShelfKey lets Tab stop at the buttons of the shelves' heading. A sidebar is one stop and would skip them.
func (a *app) sideShelfKey(sb ui.Element, k ui.KeyEvent) bool {
	stops := []ui.Element{sb}
	for _, b := range []ui.Element{a.sideShelf.fold, a.sideShelf.more} {
		if b.Valid() {
			stops = append(stops, b)
		}
	}
	at := slices.IndexFunc(stops, ui.Element.Focused)
	switch {
	case at < 0:
		return false
	case k.Key != ui.KeyTab || k.Mods&^ui.Shift != 0:
		return at > 0 && slices.Contains([]ui.Key{ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd}, k.Key) // Not the sidebar's selection.
	case k.Mods&ui.Shift != 0:
		at--
	default:
		at++
	}
	if at < 0 || at >= len(stops) {
		return false
	}
	stops[at].Focus(ui.FocusOptions{FocusVisible: true})
	return true
}

// A scrollable ui.Sidebar does not stretch an internal Spacer, so use container height as MinHeight to anchor the bottom row.
// Separate keys isolate main navigation and settings state.
func (a *app) nav(sig *ui.Signal[string], key, label string, fallbackH func() float32, list func(*ui.Theme, *ui.Signal[string])) {
	c := ui.Current()
	t := navThemes[ui.Untrack(c.Theme)]
	if t == nil {
		t = navTheme(ui.Untrack(c.Theme))
	}
	box := ui.Themed(t).Key(key).Role(ui.RoleNavigation).Label(label).Style(style.Background(style.Transparent), style.Grow(1))
	boxSize := box.Size()
	box.Children(func() {
		// Focus is for keyboard access; draw the ring on the item rather than around the full sidebar.
		sb := ui.Sidebar(sig, func() {
			height := func() style.Length {
				h := boxSize.Get().Height
				if h <= 0 && fallbackH != nil {
					h = fallbackH()
				}
				return style.Px(max(h-2*t.Space(2.5), 0))
			}
			col := ui.Column().Style(style.MinHeight(height), style.Gap(t.Space(0.5)))
			if key == mainNavKey {
				// The shelves scroll by themselves, between the sections and the server.
				col.Style(style.Dynamic(func() style.Attr {
					if head, _ := a.sideShelves(c); head {
						return style.MaxHeight(height())
					}
					return style.Of()
				}))
			}
			col.Children(func() { list(t, sig) })
		}).Label(label).FocusRing(false).Style(style.Grow(1), style.Padding(t.Space(2.5), navInset-1), style.Background(style.Transparent))
		sb.OnShortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
		if key == mainNavKey {
			sb.OnChange(act(func() {
				a.openNav(c, sig.Peek())
				sig.Set(a.navID(c))
			}))
			sb.OnKey(func(k ui.KeyEvent) bool { return a.sideShelfKey(sb, k) })
			sb.Ref(&a.mainNav)
			if a.navFocused {
				a.navFocused = false
				sb.AutoFocus()
			}
		}
	})
}

// Use SidebarItem for Settings so arrow-key navigation includes it.
func (a *app) serverStatus(t *ui.Theme, gear bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	online := func() string {
		if a.live {
			return m.NavLiveOnline()
		}
		return m.NavLiveOffline()
	}
	light := live(func() style.Color {
		if a.live {
			return t.Success
		}
		return t.TextMuted
	})
	row := ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(8, 0, 0, 4))
	if gear {
		row.Style(style.Width(a.sideRowW), style.PaddingRight(func() float32 { return min(32+10, a.sideRowW()-4) }))
	}
	row.Children(func() {
		srvHov := ui.NewSignal(false)
		srvBox := ui.Box().Key("nav-server").Style(
			style.Width(30), style.Height(30), style.Radius(15),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			style.Background(fillColor(t)), style.Opacity(a.sideInk),
		)
		srvBox.OnHover(srvHov.Set)
		srvBox.Children(func() {
			animIcon(iconServer, 15, iconAnimOpts{Hovered: srvHov.Get})
		})
		// Open, a long name ends in an ellipsis. Folding, the lines keep their height as they are cut (see navList).
		cut := func() bool { return gear && a.sideK() < 1 }
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1), style.Overflow(style.ClipX), style.Opacity(a.sideInk)).Children(func() {
			ui.Text(live(func() string { return serverHost(m, a.server) })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.NoWrap(cut))
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(light))
				ui.Text(live(online)).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true), style.NoWrap(cut))
			})
		})
		if !gear {
			return
		}
		gearHov := ui.NewSignal(false)
		on := live(func() bool { return a.section == sectionSettings })
		// It slides from the end of the row to the middle of the rail.
		ui.Row().PassThrough(true).Style(
			style.Position(style.Absolute), style.Top(8), style.Bottom(0), style.Align(style.Center),
			style.Right(func() float32 { return lerp((railW-2*navInset-32)/2, 0, a.sideK()) }),
		).Children(func() {
			item := ui.SidebarItem(sectionSettings, nil, "").Label(m.NavSettings()).Tooltip(live(func() string {
				if a.sideOpen() {
					return m.NavSettings()
				}
				return m.NavRailTip(m.NavSettings(), online())
			})).TooltipPlacement(railTip).Style(
				style.Width(32), style.Height(32), style.Padding(0, 0, 0, 8), style.Gap(0), style.Radius(16),
				style.Background(func() style.Color {
					if on() {
						return navSelected(t)
					}
					return style.Transparent
				}),
			)
			item.OnHover(gearHov.Set)
			item.Children(func() {
				navGlyphLive(t, gearHov.Get, motionSettings, 8, (32-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
				a.railDotAt(32-railDot-1, 32-railDot-1, light)
			})
		})
	})
}

// serverHost drops the protocol from the user-facing server address and labels the embedded server as local.
func serverHost(m locales.Messages, addr string) string {
	if addr == connect.LocalAddr {
		return m.ServerLocal()
	}
	return strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
}

func (a *app) navList(t *ui.Theme, sel *ui.Signal[string]) {
	c := ui.Current()
	m := locales.In(c.Locale())
	unread := func() string {
		if a.updates == nil {
			return ""
		}
		switch k, more := a.updatesUnread(a.updates); {
		case more:
			return m.NavUnreadUpdatesMore(k)
		case k > 0:
			return m.NavUnreadUpdates(k)
		}
		return ""
	}
	pending := func() string {
		if a.downloads == nil || a.downloads.pending() == 0 {
			return ""
		}
		return m.NavPendingDownloads(a.downloads.pending())
	}
	news := map[string]func() string{sectionUpdate: unread, sectionDownload: pending}
	dot := func() style.Color { return t.Text }
	for _, n := range navItems {
		n := n
		switch n.section {
		case sectionHome:
			// NoWrap keeps the line height as the rail cuts the text. MyGo sizes a SingleLine text by the glyphs still
			// showing, so losing a taller fallback font would make the entries below jump.
			a.railGroup(func() ui.Element {
				return navGroup(t, m.NavReadingGroup()).Style(style.NoWrap(true), style.Opacity(a.sideInk))
			})
		case sectionBrowse:
			a.railGroup(func() ui.Element {
				return navGroup(t, m.NavDiscoverGroup()).Style(style.NoWrap(true), style.Opacity(a.sideInk))
			})
		}
		a.navRow(c, t, sel, navRowOpts{id: n.section, label: n.label(m), more: news[n.section], motion: n.motion, body: func() {
			if n.section == sectionUpdate {
				ui.Show(live(func() bool {
					if a.updates == nil {
						return false
					}
					k, _ := a.updatesUnread(a.updates)
					return k > 0
				}), func() {
					ui.Badge(live(func() string {
						if a.updates == nil {
							return ""
						}
						k, more := a.updatesUnread(a.updates)
						s := strconv.Itoa(k)
						if more {
							s += "+"
						}
						return s
					})).Label(live(unread)).Style(style.Opacity(a.sideInk))
					a.railDotAt(railDotX, railDotY, dot)
				})
			}
			if n.section == sectionDownload {
				ui.Show(live(func() bool { return a.downloads != nil && a.downloads.pending() > 0 }), func() {
					ui.Text(live(func() string {
						if a.downloads == nil {
							return ""
						}
						return strconv.Itoa(a.downloads.pending())
					})).Label(live(pending)).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"), style.Opacity(a.sideInk))
					a.railDotAt(railDotX, railDotY, dot)
				})
			}
		}})
	}
	a.sideShelfGroup(t, sel)
	ui.Spacer()
	a.serverStatus(t, true)
}

// Add a group suffix to accessibility labels to distinguish headings from sidebar items such as Server in Settings.
func navGroup(t *ui.Theme, s string) ui.Element {
	c := ui.Current()
	return ui.Text(s).Role(ui.RoleHeading).Level(2).Label(locales.In(c.Locale()).CommonSectionGroup(s)).Style(
		style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(kitTokens().InkSecondary),
		style.Padding(10, 12, 4, 12),
	)
}
