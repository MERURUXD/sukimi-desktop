package app

import (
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
	sideSize := side.Size()
	sidebarGlassWhen(side, live(a.sideBare)).Children(func() {
		inSettings := live(func() bool { return a.section == sectionSettings })
		// The theme switch stays put while the lists slide. Beside the macOS window controls both lists share its row;
		// otherwise each list's top row keeps an empty slot for it and the switch floats over that slot.
		ui.Show(hasLights, func() { sideTopRow(nil, a.themeToggle) })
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
						a.nav(&a.settingsTab, "settings-nav", locales.In(c.Locale()).NavSettingsTabs(), func() float32 { return max(sideSize.Get().Height-head, 0) }, a.settingsNav)
					})
					return
				}
				ui.Column().Key("side-main").Style(style.Grow(1), enter).Children(func() {
					ui.Show(func() bool { return !hasLights() }, func() {
						sideTopRow(func() {
							a.sideInk(ui.Text("Sukimi")).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Height(32), style.PaddingTop(6))
						}, toggleSlot)
					})
					a.globalSearch()
					a.nav(&a.section, "main-nav", locales.In(c.Locale()).NavNavigation(), func() float32 { return max(sideSize.Get().Height-92, 0) }, a.navList)
				})
			})
		})
		ui.Show(func() bool { return !hasLights() }, func() {
			// Match sideFrame's 12 px top padding and sideTopRow's centering and right padding.
			ui.Box().Key("side-toggle").Style(
				style.Position(style.Absolute), style.Top(12+(32-toggleSize)/2), style.Right(10),
			).Children(a.themeToggle)
		})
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

// sideInk is glass ink for sidebar labels.
func (a *app) sideInk(label ui.Element) ui.Element {
	setGlassInkWhen(label, live(a.sideBare))
	return label
}

// sideFrame reduces top padding to align the first row with macOS window controls when visible; fullscreen hides them.
func sideFrame(key string) (side ui.Element, hasLights func() bool) {
	bar := ui.Current().TitleBar()
	hasLights = func() bool { return bar.Get().Left > 0 }
	side = ui.Column().Key(key).DragWindow().Style(
		style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge),
		style.Width(sideW), style.Radius(chromeR),
		style.PaddingTop(func() float32 {
			if hasLights() {
				return barH/2 - 16
			}
			return 12
		}),
	)
	return side, hasLights
}

// toggleSlot holds the theme switch's place in a sliding top row; the switch itself is drawn above the lists.
func toggleSlot() {
	ui.Box().Style(style.Width(toggleSize), style.Height(toggleSize), style.NoShrink(true))
}

// sideTopRow places head on the left and the theme switch on the right. Pass nil for head when macOS window controls occupy the left side.
func sideTopRow(head, toggle func()) {
	ui.Row().Style(style.Height(32), style.Padding(0, 10, 0, 18), style.Align(style.Center)).Children(func() {
		if head != nil {
			head()
		}
		ui.Spacer()
		toggle()
	})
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
	row.Role(ui.RoleSearch).Label(m.NavSearchAll()).Style(style.Margin(10, navInset-1, 4, navInset-1))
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

// A scrollable ui.Sidebar does not stretch an internal Spacer, so use container height as MinHeight to anchor the bottom row.
// Separate keys isolate main navigation and settings state.
func (a *app) nav(selected *string, key, label string, fallbackH func() float32, list func(*ui.Theme)) {
	c := ui.Current()
	t := navThemes[ui.Untrack(c.Theme)]
	if t == nil {
		t = navTheme(ui.Untrack(c.Theme))
	}
	sig := bridge(selected)
	box := ui.Themed(t).Key(key).Role(ui.RoleNavigation).Label(label).Style(style.Background(style.Transparent), style.Grow(1))
	boxSize := box.Size()
	box.Children(func() {
		// Focus is for keyboard access; draw the ring on the item rather than around the full sidebar.
		sb := ui.Sidebar(sig, func() {
			ui.Column().Style(
				style.MinHeight(func() style.Length {
					h := boxSize.Get().Height
					if h <= 0 && fallbackH != nil {
						h = fallbackH()
					}
					return style.Px(max(h-2*t.Space(2.5), 0))
				}),
				style.Gap(t.Space(0.5)),
			).Children(func() { list(t) })
		}).Label(label).FocusRing(false).Style(style.Grow(1), style.Padding(t.Space(2.5), navInset-1), style.Background(style.Transparent))
		sb.OnShortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
		if selected == &a.section {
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
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(8, 0, 0, 4)).Children(func() {
		srvHov := ui.NewSignal(false)
		srvBox := ui.Box().Key("nav-server").Style(
			style.Width(30), style.Height(30), style.Radius(15),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			style.Background(fillColor(t)),
		)
		srvBox.OnHover(srvHov.Set)
		srvBox.Children(func() {
			animIcon(iconServer, 15, iconAnimOpts{Hovered: srvHov.Get})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			a.sideInk(ui.Text(live(func() string { return serverHost(m, a.server) }))).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(live(func() style.Color {
					if a.live {
						return t.Success
					}
					return t.TextMuted
				})))
				a.sideInk(ui.Text(live(func() string {
					if a.live {
						return m.NavLiveOnline()
					}
					return m.NavLiveOffline()
				}))).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true))
			})
		})
		if !gear {
			return
		}
		gearHov := ui.NewSignal(false)
		on := live(func() bool { return a.section == sectionSettings })
		item := ui.SidebarItem(sectionSettings, nil, "").Label(m.NavSettings()).Tooltip(m.NavSettings()).Style(
			style.Width(32), style.Height(32), style.Padding(0, 0, 0, 8), style.Gap(0), style.Radius(16),
			style.Background(func() style.Color {
				if on() {
					return navSelected(t)
				}
				return style.Transparent
			}),
		)
		item.OnHover(gearHov.Set)
		ui.Effect(func() {
			if on() {
				item.Current(ui.CurrentPage)
			} else {
				item.Current(ui.CurrentNone)
			}
		})
		item.Children(func() {
			navGlyphLive(t, gearHov.Get, motionSettings, 8, (32-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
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

func (a *app) navList(t *ui.Theme) {
	c := ui.Current()
	m := locales.In(c.Locale())
	for _, n := range navItems {
		n := n
		switch n.section {
		case sectionHome:
			a.sideInk(navGroup(t, m.NavReadingGroup()))
		case sectionBrowse:
			a.sideInk(navGroup(t, m.NavDiscoverGroup()))
		}
		on := live(func() bool { return n.section == a.section })
		hov := ui.NewSignal(false)
		item := ui.SidebarItem(n.section, nil, n.label(m)).Style(
			style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap),
			style.Gap(navGlyphGap), style.Radius(itemR),
			style.Checked(style.Background(style.Transparent)),
		)
		item.OnHover(hov.Set)
		ui.Effect(func() {
			if on() {
				item.Current(ui.CurrentPage)
			} else {
				item.Current(ui.CurrentNone)
			}
		})
		item.OnClick(act(func() {
			if shown := a.shownDetail(); shown != nil && n.section == shown.host() {
				a.closeDetail()
			}
			a.section = n.section
		}))
		item.Children(func() {
			navGlyphLive(t, hov.Get, n.motion, 12, (34-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
			ui.Show(on, func() {
				rowSlide("主导航", navSelected(t), itemR)
			})
			if n.section == sectionUpdate {
				ui.Show(live(func() bool {
					if a.updates == nil {
						return false
					}
					k, _ := a.updates.unread()
					return k > 0
				}), func() {
					ui.Badge(live(func() string {
						if a.updates == nil {
							return ""
						}
						k, more := a.updates.unread()
						s := strconv.Itoa(k)
						if more {
							s += "+"
						}
						return s
					})).Label(live(func() string {
						if a.updates == nil {
							return ""
						}
						k, more := a.updates.unread()
						if more {
							return m.NavUnreadUpdatesMore(k)
						}
						return m.NavUnreadUpdates(k)
					}))
				})
			}
			if n.section == sectionDownload {
				ui.Show(live(func() bool { return a.downloads != nil && a.downloads.pending() > 0 }), func() {
					a.sideInk(ui.Text(live(func() string {
						if a.downloads == nil {
							return ""
						}
						return strconv.Itoa(a.downloads.pending())
					}))).Label(live(func() string {
						if a.downloads == nil {
							return ""
						}
						return m.NavPendingDownloads(a.downloads.pending())
					})).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"))
				})
			}
		})
	}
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
