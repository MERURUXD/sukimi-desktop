package app

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) homeLayout() home.Layout { return home.Normalize(a.cfg.Home, a.homeDefaults()) }

func (a *app) setHomeLayout(l home.Layout) {
	// Shelves start hidden, so only those on Home need a place.
	gone := func(id string) bool {
		return strings.HasPrefix(id, homeShelfPrefix) && slices.Contains(l.Hidden, id)
	}
	l.Order = slices.DeleteFunc(slices.Clone(l.Order), gone)
	l.Hidden = slices.DeleteFunc(slices.Clone(l.Hidden), func(id string) bool { return strings.HasPrefix(id, homeShelfPrefix) })
	a.cfg.Home = l
	a.saveConfig()
	touch()
}

// Dismiss the calendar tray so it cannot cover card editing controls.
func (p *homePage) toggleHomeEdit() {
	p.editing, p.adding, p.sheet = !p.editing, false, ""
	p.week.closeTray()
}

func (p *homePage) startHomeEdit() {
	if !p.editing {
		p.toggleHomeEdit()
	}
}

// Animate cards into their new slots on reorder or resize; jump directly with reduced motion.
var homeSlide = webSpring(420*time.Millisecond, 0.12)

func (a *app) homeTitle() {
	c := ui.Current()
	m := locales.In(c.Locale())
	row := ui.Row().Style(style.Height(ctrlH), style.Margin(0, 0, homeTitleGap, 0), style.Align(style.Center))
	row.Children(func() {
		ui.Text(m.HomeHome()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
	})
}

// homeEditButton follows the last visible card so the editing entry stays at the end of the page.
func (p *homePage) homeEditButton() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Justify(style.Center), style.Margin(homeEditGap, 0, 0, 0)).Children(func() {
		ui.Show(live(func() bool { return !p.editing }), func() {
			onPage(func() {
				glassButton(ui.ButtonBase().Key("homeEdit").Label(m.HomeEdit()).Style(style.Height(ctrlH), style.Padding(0, 16), style.Radius(ctrlR)), ui.Untrack(c.Theme), false).
					Children(func() { ui.Text(m.HomeEdit()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
					OnClick(act(p.toggleHomeEdit))
			})
		})
	})
}

// homeBar renders the edit toolbar and the panels it opens. Pin the toolbar to the bottom of the window, independently of the entry button:
// The Done action must stay reachable as empty modules appear or dragging scrolls the page.
func (a *app) homeBar() {
	c := ui.Current()
	ui.Show(live(func() bool { return a.homePage != nil }), func() {
		p := a.homePage
		if p == nil {
			return
		}
		m := locales.In(c.Locale())
		ui.Show(live(func() bool { return p.editing }), func() {
			a.raiseFloor(homeBarBottom + barH)
			// Center the toolbar within the content area without intercepting input on its wrapper.
			ui.Row().Key("homeBar").PassThrough(true).Style(
				style.Position(style.Absolute), style.Left(a.sideRoom), style.Right(0), style.Bottom(homeBarBottom),
				style.Justify(style.Center),
			).Children(func() {
				bar := ui.Row().Style(style.Height(barH), style.Padding(barPad-1), style.Gap(6), style.Align(style.Center), style.Radius(barH/2))
				navGlass(bar).Children(func() {
					add := ui.ButtonBase().Key("homeAdd").Label(m.HomeAddWidget()).Style(
						style.Height(barBtn), style.Padding(0, 16, 0, 12), style.Gap(6), style.Radius(barBtn/2),
						style.Align(style.Center), style.Hover(style.Background(rowHover)),
					)
					addHov := ui.NewSignal(false)
					add.OnHover(addHov.Set)
					add.Children(func() {
						animIcon(iconPlus, 14, iconAnimOpts{Hovered: addHov.Get})
						ui.Text(m.HomeAddWidget()).Style(style.FontSize(fontBody), style.SingleLine(true))
					}).OnClick(act(func() { p.adding = !p.adding }))
					solidFace(ui.ButtonBase().Key("homeDone").Label(m.HomeFinishEditing()).Style(style.Height(barBtn), style.Padding(0, 18), style.Radius(barBtn/2)), style.Palette.Accent, barBtn/2).
						Children(func() {
							ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText), style.SingleLine(true))
						}).
						OnClick(act(p.toggleHomeEdit))
				})
			})
		})
		a.homeAddPanel(p)
		a.homeSheet(p)
	})
}

const (
	homeBarBottom = 20
	homeEditGap   = 24
)

// List hidden widgets; add restored widgets to the end of the layout.
func (a *app) homeAddPanel(p *homePage) {
	c := ui.Current()
	winSize := c.Size()
	ui.Show(live(func() bool { return p.editing }), func() {
		m := locales.In(c.Locale())
		close := act(func() { p.adding = false })
		bottom := float32(homeBarBottom + barH + 8)
		openSheet(&p.adding, sheetSpec{
			key:    "homeAddDim",
			label:  m.HomeAddWidget(),
			padX:   12,
			padY:   16,
			gap:    8,
			radius: sheetR,
			header: sheetHeaderSpec{
				title:      m.HomeAddWidget(),
				closeKey:   "homeAddClose",
				closeLabel: m.CommonClose(),
			},
			onClose: close,
			setup: func(_ ui.Element, panel ui.Element) {
				panel.Key("homeAddPanel").Style(
					style.Position(style.Absolute), style.Bottom(bottom),
					style.Left(func() float32 {
						w := winSize.Get().Width
						pw := min(float32(homeAddW), max(w-2*edge, 220))
						centered := a.sideRoom() + max((w-a.sideRoom()-pw)/2, 0)
						return max(float32(edge), min(centered, w-pw-edge))
					}),
					style.Width(func() float32 {
						if w := winSize.Get().Width; w > 0 {
							return min(float32(homeAddW), max(w-2*edge, 220))
						}
						return homeAddW
					}),
					style.Origin(0.5, 1),
					style.MaxHeight(func() float32 {
						if winH := winSize.Get().Height; winH > 0 {
							return max(winH-bottom-edge, 160)
						}
						return 480
					}),
				)
			},
			body: func() {
				// The empty state and the rows share one list. Cover arrivals
				// don't change a shelf's name, membership or unread count.
				adds := ui.NewMemoFunc(func() []homeAdd {
					contentEpoch.Get()
					return a.homeAdds()
				}, slices.Equal[[]homeAdd])
				ui.Show(func() bool { return len(adds.Get()) == 0 }, func() {
					ui.Text(m.HomeAllWidgetsAdded()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.Padding(8))
				})
				ui.Show(func() bool { return len(adds.Get()) > 0 }, func() {
					ui.ScrollView().Key("homeAddList").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12)).Children(func() {
						ui.DynamicOnFunc(adds.Get, func(list []homeAdd) {
							for i, x := range list {
								if x.shelf && i > 0 && !list[i-1].shelf {
									ui.Text(m.ShelfTabs()).Key("shelves").Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(kitTokens().InkSecondary), style.Padding(12, 8, 4, 8), style.SingleLine(true))
								}
								ui.Row().Key("add:"+x.id).Style(style.Padding(8), style.Gap(12), style.Align(style.Center)).Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(x.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
										ui.Text(x.hint).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true), style.MinWidth(0))
									})
									tk := kitTokens()
									add := ui.ButtonBase().Key("add").Label(m.HomeAddWidgetTitle(x.title)).Style(style.Width(28), style.Height(28), style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
									stateFill(add, tk.SurfaceSubtle, tk.SurfaceSelected, tk.SurfacePressed)
									addHov := ui.NewSignal(false)
									add.OnHover(addHov.Set)
									add.Children(func() {
										animIcon(iconPlus, 12, iconAnimOpts{Hovered: addHov.Get})
									}).
										OnClick(act(func() { a.setHomeLayout(home.Restore(a.cfg.Home, a.homeDefaults(), x.id)) }))
								})
							}
						}, slices.Equal[[]homeAdd])
					})
				})
			},
			footerTop: 6,
			leftFooter: []sheetAction{
				{
					key:   "homeReset",
					label: m.HomeResetLayout(),
					kind:  sheetActionSecondary,
					onClick: act(func() {
						a.resetHomeLayout()
						p.adding = false
					}),
				},
			},
		})
	})
}

const homeAddW = 360 // Use the same corner and padding metrics as menus.

// Motion past homeSlop starts a drag in edit mode; outside edit mode, homeHoldFor lifts the card.
const (
	homeSlop      = 5
	homeHoldFor   = 450 * time.Millisecond
	homeBeat      = 150 * time.Millisecond // Time between jiggle direction changes.
	homeJiggle    = 0.6                    // Travel approximates the edge swing of a half-width card rotated by 0.3 degrees.
	homeLiftScale = 1.03
	homeLiftFade  = 0.06
)

var (
	homeLift     = webSpring(200*time.Millisecond, 0.12)
	homeSlotMove = webSpring(300*time.Millisecond, 0.12)
	homeWobble   = ui.Animation{Duration: homeBeat, Ease: ui.EaseInOut}
)

type homeGesture int

const (
	homeIdle   homeGesture = iota
	homeArmed              // Pressed: wait for a hold outside edit mode or movement past homeSlop in edit mode.
	homeLifted             // Card is lifted and follows the pointer.
	homeSpent              // Wait for release after an early move or Escape cancels the press.
	homeSizing             // Dragging the lower-right width handle.
)

// homeDrag tracks one card or handle gesture. Pointer positions are relative to the grid, and press offsets to the card.
type homeDrag struct {
	gesture    homeGesture
	id         string
	since      time.Time
	x0, y0     float32 // Press position in the grid.
	px, py     float32 // Current pointer position in the grid.
	offX, offY float32 // Press offset from the card's top-left corner.
	w0         float32 // Width at the start of a resize.
	moved      bool    // Release after a drag commits the snapped width rather than acting as a click.
	at         int     // Drop index for a lifted card (see home.DropAt).
	front      string  // Keep the last released card above its neighbors while it settles.
}

func (d *homeDrag) width(full float32) float32 {
	return min(max(d.w0+d.px-d.x0, home.HalfW(full)), full)
}

func (d *homeDrag) end() { *d = homeDrag{front: d.front} }

// homeFrame holds the grid layout for the current gesture state.
type homeFrame struct {
	cards []homeCard
	h     float32
	full  float32
	dealt bool // The cards go to these places with the sidebar.
}

// homeGrid keeps each module's card mounted to preserve the drag, hold timer, focus, and displacement animation.
// Layout changes update style bindings; only card contents are rebuilt.
func (a *app) homeGrid(p *homePage, width func() float32) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	d := &p.drag
	// Skip a relayout when measured width matches the first frame's window-based estimate, avoiding a second build of card contents.
	fullW := ui.NewMemo(width)
	// Covers land in bursts while Home scrolls. They change neither the layout nor the cards' data, and a new frame rebuilds every card.
	frame := ui.NewMemoFunc(func() *homeFrame {
		contentEpoch.Get()
		full := fullW.Get()
		p.full = full
		cards, h, dealt := a.homeCards(p, full)
		if d.gesture == homeSizing && !p.editing {
			// Cancel pending width changes when edit mode ends so a later pointer release cannot commit them.
			d.end()
		}
		p.shown = p.shown[:0]
		for _, k := range cards {
			p.shown = append(p.shown, k.mod.id)
		}
		cards, h = a.homeLive(d, cards, h, full)
		return &homeFrame{cards, h, full, dealt}
	}, func(x, y *homeFrame) bool { return x == y })
	ids := ui.NewMemoFunc(func() []string {
		var out []string
		for _, k := range frame.Get().cards {
			out = append(out, k.mod.id)
		}
		return out
	}, slices.Equal[[]string])
	// Use small diagonal translation instead of the design's 0.3-degree rotation: rotating rounded cover clips makes D3D11
	// regenerate their CPU masks every frame (2.1 to 10.0 ms per frame at 1280 by 2000 with all cards visible).
	beat := ui.NewSignal(0)
	var stop func()
	halt := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	var tick func()
	tick = func() {
		// Align beats to the clock, not to the time edit mode was entered.
		n := c.Now().UnixNano()
		k := n / int64(homeBeat)
		beat.Set(int(k%2) + 1)
		stop = c.After(time.Duration((k+1)*int64(homeBeat)-n), tick)
	}
	jiggling := func() bool { epoch.Get(); return p.editing && !c.Preferences().ReduceMotion }
	ui.Watch(jiggling, func(on, _ bool) {
		halt()
		if on {
			tick()
		} else {
			beat.Set(0)
		}
	})
	if ui.Untrack(jiggling) {
		tick()
	}
	ui.OnCleanup(halt)

	grid := ui.Box().Key("homeGrid").Style(
		style.Width(style.Fill), style.Height(func() float32 { return frame.Get().h }),
		style.Dynamic(func() style.Attr {
			if frame.Get(); a.sideMoving() {
				return style.Of() // Besides, a card does not glide within a box that is changing size on its own.
			}
			return ui.Animate(&ui.Transition{Animation: homeSlide, Height: true})
		}),
	)
	grid.Children(func() {
		lifted := func() (homeCard, bool) {
			f := frame.Get()
			if d.gesture == homeLifted {
				for _, k := range f.cards {
					if k.mod.id == d.id {
						return k, true
					}
				}
			}
			return homeCard{}, false
		}
		ui.Show(func() bool { _, ok := lifted(); return ok }, func() {
			last := ui.Untrack(func() homeCard { k, _ := lifted(); return k })
			cell := func() home.Cell {
				if k, ok := lifted(); ok {
					last = k
				}
				return last.cell
			}
			ui.Box().Key("homeSlot").Style(
				style.Position(style.Absolute),
				style.Left(func() float32 { return cell().X }), style.Top(func() float32 { return cell().Y }),
				style.Width(func() float32 { return cell().W }), style.Height(home.CardH), style.Radius(chromeR),
				style.Background(homeSlotColor(t)),
				ui.Animate(&ui.Transition{Animation: homeSlotMove, Position: true, Size: true}),
			)
		})
		ui.For(ids, func(id string) string { return id }, func(id string) {
			a.homeCardView(p, d, grid, frame, beat, id)
		})
	})
}

func homeSlotColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.06)
	}
	return style.RGBA(0, 0, 0, 0.05)
}

// homeLive previews the drop slot for a lifted card or the span that a resize would snap to on release.
func (a *app) homeLive(d *homeDrag, cards []homeCard, h, full float32) ([]homeCard, float32) {
	if d.gesture != homeLifted && d.gesture != homeSizing {
		return cards, h
	}
	ids := make([]string, len(cards))
	byID := map[string]homeCard{}
	for i, k := range cards {
		ids[i] = k.mod.id
		byID[k.mod.id] = k
	}
	me, ok := byID[d.id]
	if !ok {
		d.end()
		return cards, h
	}
	l, def := a.homeLayout(), a.homeDefaults()
	span := func(id string) home.Span { return l.SpanOf(def, id) }
	if d.gesture == homeLifted {
		d.at = home.DropAt(ids, d.id, span, full, d.px-d.offX+me.cell.W/2, d.py-d.offY+home.CardH/2)
		ids = slices.Insert(slices.DeleteFunc(ids, func(id string) bool { return id == d.id }), d.at, d.id)
	} else {
		snap := home.SnapSpan(d.width(full), full, span(d.id))
		span = func(id string) home.Span {
			if id == d.id {
				return snap
			}
			return l.SpanOf(def, id)
		}
	}
	cells, h := home.Place(ids, span, full)
	out := make([]homeCard, len(cells))
	for i, cell := range cells {
		k := byID[cell.ID]
		k.cell = cell
		out[i] = k
	}
	return out, h
}

// homeBlockAt rebuilds the body for the live width during resize.
func (a *app) homeBlockAt(p *homePage, k homeCard, w float32) homeBlock {
	if k.empty {
		return k.block
	}
	if !k.mod.bare {
		w -= 2 * homeCardPad
	}
	if b, ok := k.mod.block(a, p, max(w, 0)); ok {
		return b
	}
	return k.block
}

func (a *app) homeCardView(p *homePage, d *homeDrag, grid ui.Element, frame *ui.Memo[*homeFrame], beat *ui.Signal[int], id string) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	m, _ := a.homeModule(id)
	// A card animating out is no longer in the current layout; retain its last frame.
	var last homeCard
	var at, n int
	cur := func() homeCard {
		f := frame.Get()
		for i, k := range f.cards {
			if k.mod.id == id {
				last, at, n = k, i, len(f.cards)
			}
		}
		return last
	}
	lifted := func() bool { cur(); return d.gesture == homeLifted && d.id == id }
	sizing := func() bool { cur(); return d.gesture == homeSizing && d.id == id }
	width := func() float32 {
		if sizing() {
			return d.width(frame.Get().full)
		}
		return cur().cell.W
	}
	innerW := func() float32 {
		w := width()
		if !cur().mod.bare {
			w -= 2 * homeCardPad
		}
		return max(w, 0)
	}
	targetW := func() float32 {
		if sizing() {
			return innerW()
		}
		return cur().innerW
	}
	if p.cardW == nil {
		p.cardW = map[string]*homeCardW{}
	}
	wRef := &homeCardW{live: innerW, target: targetW, form: func() homeForm { return cur().form }}
	p.cardW[id] = wRef
	ui.OnCleanup(func() {
		if p.cardW[id] == wRef {
			delete(p.cardW, id)
		}
	})
	key := "card:" + id
	card := ui.Column().Key(key).Role(ui.RoleGroup).Focusable().Style(
		style.Position(style.Absolute), style.Height(home.CardH), style.Radius(chromeR),
		style.Left(func() float32 {
			if lifted() {
				return d.px - d.offX
			}
			return cur().cell.X
		}),
		style.Top(func() float32 {
			if lifted() {
				return d.py - d.offY
			}
			return cur().cell.Y
		}),
		style.Width(width),
		style.Dynamic(func() style.Attr {
			// Adjacent cards jiggle in opposite phases.
			j := float32(0)
			if b := beat.Get(); b != 0 {
				j = homeJiggle
				if (b+at)%2 == 1 {
					j = -homeJiggle
				}
			}
			switch {
			case lifted():
				// Drag movement follows the pointer without a position transition.
				return style.Of(style.Pose(style.Transform{Scale: homeLiftScale}), style.Opacity(1-homeLiftFade),
					ui.Animate(&ui.Transition{Animation: homeLift, Pose: true, Opacity: true}))
			case sizing():
				return style.Of()
			}
			if a.sideMoving() && !p.editing {
				if frame.Get().dealt {
					return ui.Animate(&ui.Transition{Animation: sideFold, Position: true, Width: true})
				}
				return style.Of() // The page's width changes with each frame, and a spring would trail behind the sidebar.
			}
			motion := homeSlide
			if b := beat.Get(); b != 0 {
				motion = homeWobble
			}
			return style.Of(style.Pose(style.Transform{X: j, Y: -j}),
				ui.Animate(&ui.Transition{Animation: motion, Position: true, Width: true, Pose: true, Opacity: true}))
		}),
		style.ZIndex(func() int {
			cur()
			switch {
			case lifted():
				return 3
			case sizing() || p.editing && d.front == id:
				return 2
			case p.week.raises(c, id):
				// Raise the sibling card so its tray can extend over the cards below it.
				return 1
			}
			return 0
		}),
		style.Cursor(func() style.CursorShape {
			cur()
			switch {
			case lifted():
				return style.CursorGrabbing
			case p.editing:
				return style.CursorGrab
			}
			return style.CursorDefault
		}),
		style.When(func() bool { return !cur().mod.bare },
			style.Padding(homeCardPad), style.Gap(homeHeadGap), kitSolidSurface()),
		// Laid out for the room it ends up with, a card may be wider than it shows.
		style.When(func() bool {
			cur()
			return a.sidePose != nil && a.sidePose.Get() != boolF(a.sideOpen()) && p.folds(id)
		},
			style.Overflow(style.Clip)),
	)
	a.homeHold(p, d, grid, card, m)
	items := func() []menuItem {
		k := cur()
		return a.homeCardMenu(p, k.mod, at, n)
	}
	// A shelf can change its name without changing its ID. Update the labels
	// together while keeping the card and its edit controls mounted.
	var shelfTitle *ui.Memo[string]
	if id == homeLaterID || strings.HasPrefix(id, homeShelfPrefix) {
		shelfTitle = ui.NewMemo(func() string { return cur().mod.name(msgs) })
		card.Label(shelfTitle)
		a.rowMenu(card, key, func() string { return msgs.HomeModuleActionsQuoted(shelfTitle.Get()) }, items)
	} else {
		title := m.name(msgs)
		card.Label(title)
		a.rowMenu(card, key, msgs.HomeModuleActionsQuoted(title), items)
	}
	card.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != moveMods() || k.Key != ui.KeyLeft && k.Key != ui.KeyRight {
			return false
		}
		step := 1
		if k.Key == ui.KeyLeft {
			step = -1
		}
		a.homeMove(id, step)
		return true
	})
	card.Children(func() {
		face := func() {
			k := cur()
			if sizing() {
				k.block = a.homeBlockAt(p, k, width())
			}
			// Disable card content input in edit mode so any press on the card can begin a drag.
			homeCardFace(k.mod, k.block, p.editing)
		}
		// The last layer goes at once, unless it fades out. Which it is shows only as it goes.
		var leaving *ui.Transition
		ui.DynamicOn(live(func() homeForm {
			form := cur().form
			if leaving != nil && a.sideMoving() && p.folds(id) && (form.fades || !p.folding[id]) {
				leaving.ExitDuration = 0
			}
			return form
		}), func(homeForm) {
			pad := float32(homeCardPad)
			if ui.Untrack(cur).mod.bare {
				pad = 0
			}
			// Out of the flow, so that one form can go as the next comes.
			layer := ui.Column().Style(style.Position(style.Absolute), style.Left(pad), style.Top(pad), style.Right(pad), style.Bottom(pad), style.Gap(homeHeadGap))
			if leaving != nil && leaving.ExitDuration == 0 {
				layer.Style(style.Enter(style.Opacity(0)))
			}
			leaving = &ui.Transition{Animation: contSwapAnim, Opacity: true, ExitDuration: -1}
			layer.Style(style.Exit(style.Opacity(0)), ui.Animate(leaving))
			layer.Children(func() {
				ui.DynamicOn(live(func() string {
					k := cur()
					if sizing() {
						return strconv.Itoa(int(width()))
					}
					return homeCardKey(p, k, c.Locale())
				}), func(string) {
					// Rebuild on the card's key, or the current integer width while resizing. Do not track layout reads inside.
					ui.Untrack(func() bool { face(); return true })
				})
			})
		})
		// Keep the handle mounted during a press; only rebuild its chrome when visibility or span changes.
		ui.DynamicOn(func() home.Span {
			if cur(); !p.editing || lifted() {
				return -1
			}
			return a.homeSpan(id)
		}, func(span home.Span) {
			if span >= 0 {
				a.homeEditChrome(d, grid, m, frame, shelfTitle)
			}
		})
	})
}

// homeCardFrame supplies shared padding and a solid fill; bare cards such as Continue Reading draw their own background.
func homeCardFrame(card ui.Element, m homeModule, _ *ui.Theme) {
	if !m.bare {
		card.Style(style.Padding(homeCardPad), style.Gap(homeHeadGap), kitSolidSurface())
	}
}

// homeCardFace renders the header and body, both ignoring pointer input when inert.
func homeCardFace(m homeModule, b homeBlock, inert bool) {
	c := ui.Current()
	if !m.bare {
		msgs := locales.In(c.Locale())
		action := b.action
		if action != nil {
			action = func() { onFlat(homeCardColor(ui.Untrack(c.Theme)), b.action) }
		}
		sectionHead(m.name(msgs), b.meta, action).Style(style.MinHeight(ctrlH), style.NoShrink(true)).IgnoreInput(inert)
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).IgnoreInput(inert).Children(func() {
		if b.body != nil {
			b.body()
		}
	})
}

// homeHold lifts a card after a long press outside edit mode, or after movement past homeSlop in edit mode.
// Release commits the drop; pointer cancellation or Escape returns the card to its original slot.
func (a *app) homeHold(p *homePage, d *homeDrag, grid, card ui.Element, m homeModule) {
	id := m.id
	c := ui.Current()
	var cancelHold func()
	clearHold := func() {
		if cancelHold != nil {
			cancelHold()
			cancelHold = nil
		}
	}
	ui.OnCleanup(clearHold)
	card.OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 || d.gesture != homeIdle {
				return
			}
			g := grid.Bounds()
			gx, gy := e.Window.X-g.X, e.Window.Y-g.Y
			*d = homeDrag{gesture: homeArmed, id: id, since: c.Now(), x0: gx, y0: gy, px: gx, py: gy, offX: e.X, offY: e.Y, front: d.front}
			if !p.editing {
				clearHold()
				cancelHold = c.After(homeHoldFor, act(func() {
					cancelHold = nil
					if d.gesture == homeArmed && d.id == id {
						p.startHomeEdit()
						d.gesture = homeLifted
					}
				}))
			}
		case ui.PointerMove:
			if d.id != id || d.gesture == homeIdle || d.gesture == homeSizing {
				return
			}
			g := grid.Bounds()
			d.px, d.py = e.Window.X-g.X, e.Window.Y-g.Y
			switch d.gesture {
			case homeArmed:
				far := math.Hypot(float64(d.px-d.x0), float64(d.py-d.y0)) > homeSlop
				if far {
					clearHold()
					if p.editing {
						d.gesture = homeLifted
						touch()
					} else {
						d.gesture = homeSpent
					}
				}
			case homeLifted:
				touch()
			}
		case ui.PointerRelease, ui.PointerCancel:
			clearHold()
			if d.id != id || d.gesture == homeIdle || d.gesture == homeSizing {
				return
			}
			canceled := e.Kind == ui.PointerCancel
			if d.gesture == homeLifted && !canceled {
				a.moveHome(id, d.at)
			}
			// An undragged click in edit mode opens the widget editor when the module offers multiple styles.
			if d.gesture == homeArmed && p.editing && !canceled && len(m.styles) > 1 {
				p.openSheet(id)
			}
			if d.gesture == homeLifted || d.gesture == homeSpent {
				d.front = id
			}
			d.end()
			touch()
		}
	})
}

// homeMove uses the adjacent visible card, not the next layout slot, because empty cards are hidden outside edit mode.
func (a *app) homeMove(id string, d int) {
	shown := a.homePage.shown
	i := slices.Index(shown, id)
	if i < 0 || i+d < 0 || i+d >= len(shown) {
		return
	}
	a.moveHome(id, i+d)
}

// homeStyleOf falls back to the default if the saved style is no longer in the module's style list.
func (a *app) homeStyleOf(id string, styles []homeStyle) string {
	s := a.cfg.Home.Style[id] // Read the raw config: homeLayout normalizes against the module registry, whose initialization depends on this function.
	if slices.ContainsFunc(styles, func(x homeStyle) bool { return x.id == s }) {
		return s
	}
	return ""
}

func (a *app) homeSpan(id string) home.Span { return a.homeLayout().SpanOf(a.homeDefaults(), id) }

func (a *app) toggleHomeSpan(id string) {
	s := home.Full
	if a.homeSpan(id) == home.Full {
		s = home.Half
	}
	a.setHomeLayout(home.SetSpan(a.cfg.Home, a.homeDefaults(), id, s))
}

func (a *app) homeCardMenu(p *homePage, m homeModule, i, n int) []menuItem {
	msgs := a.messages()
	def := a.homeDefaults()
	size := msgs.HomeMakeFull()
	if a.homeSpan(m.id) == home.Full {
		size = msgs.HomeMakeHalf()
	}
	var items []menuItem
	if len(m.styles) > 1 {
		items = append(items, menuItem{label: msgs.HomeEditWidget(), icon: iconPencil, do: func() { p.openSheet(m.id) }})
	}
	items = append(items, menuItem{label: size, icon: iconLabGrid, do: func() { a.toggleHomeSpan(m.id) }})
	if i > 0 {
		items = append(items, menuItem{label: msgs.HomeMoveEarlier(), icon: iconArrowUp, do: func() { a.homeMove(m.id, -1) }})
	}
	if i < n-1 {
		items = append(items, menuItem{label: msgs.HomeMoveLater(), icon: iconArrowDown, do: func() { a.homeMove(m.id, 1) }})
	}
	if !p.editing {
		items = append(items, menuItem{label: msgs.HomeEdit(), icon: iconSettings2, do: p.toggleHomeEdit})
	}
	return append(items, menuItem{separator: true},
		menuItem{label: msgs.HomeRemoveFromHome(), icon: iconTrash, danger: true, do: func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) }})
}

const (
	homeRemoveD  = 26
	homeRemoveAt = -9
	homeHandleD  = 40
)

// Edit controls overlay the card contents: remove in the top left and resize in the bottom right.
func (a *app) homeEditChrome(d *homeDrag, grid ui.Element, m homeModule, frame *ui.Memo[*homeFrame], shelfTitle *ui.Memo[string]) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	def := a.homeDefaults()
	rm := ui.ButtonBase().Key("homeRemove").Tooltip(msgs.HomeRemoveFromHome()).
		Style(style.Position(style.Absolute), style.Left(homeRemoveAt), style.Top(homeRemoveAt), style.Width(homeRemoveD), style.Height(homeRemoveD),
			style.Radius(homeRemoveD/2), style.Align(style.Center), style.Justify(style.Center), style.ZIndex(2))
	removeHov := ui.NewSignal(false)
	rm.OnHover(removeHov.Set)
	navGlass(rm).Children(func() { animIcon(iconMinus, 12, iconAnimOpts{Hovered: removeHov.Get}) }).
		OnClick(act(func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) }))
	span := a.homeSpan(m.id)
	next := msgs.HomeWidthFull()
	if span == home.Full {
		next = msgs.HomeWidthHalf()
	}
	ink, glow := style.RGBA(17, 17, 17, 0.82), style.RGBA(255, 255, 255, 0.9)
	if t.Dark {
		ink, glow = style.RGBA(255, 255, 255, 0.9), style.RGBA(0, 0, 0, 0.5)
	}
	handle := ui.ButtonBase().Key("homeResize").Tooltip(msgs.HomeResizeTooltip(next)).
		Style(style.Position(style.Absolute), style.Right(0), style.Bottom(0), style.Width(homeHandleD), style.Height(homeHandleD), style.ZIndex(2), style.Cursor(style.CursorResizeEW)).
		Children(func() {
			for _, g := range iconResizeGlow {
				ui.Icon(g).Style(style.Width(homeHandleD), style.Height(homeHandleD), style.TextColor(glow), style.Position(style.Absolute), style.Left(0), style.Top(0))
			}
			ui.Icon(iconResizeHandle).Style(style.Width(homeHandleD), style.Height(homeHandleD), style.TextColor(ink), style.Position(style.Absolute), style.Left(0), style.Top(0))
		})
	if shelfTitle != nil {
		rm.Label(func() string { return msgs.HomeRemoveModule(shelfTitle.Get()) })
		handle.Label(func() string { return msgs.HomeResizeModule(shelfTitle.Get(), next) })
	} else {
		title := m.name(msgs)
		rm.Label(msgs.HomeRemoveModule(title))
		handle.Label(msgs.HomeResizeModule(title, next))
	}
	handle.OnShortcut(0, ui.KeyLeft, act(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Half)) }))
	handle.OnShortcut(0, ui.KeyRight, act(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Full)) }))
	// While dragging, show the span that would be committed on release beside the handle.
	ui.Show(live(func() bool { return d.gesture == homeSizing && d.id == m.id }), func() {
		chip := ui.Box().Key("homeSnap").Style(
			style.Position(style.Absolute), style.Right(homeSnapRight), style.Bottom(homeSnapBottom), style.Height(homeSnapH),
			style.Padding(0, 10), style.Radius(homeSnapH/2), style.Align(style.Center), style.Justify(style.Center), style.ZIndex(2), style.Origin(1, 0.5),
		).AccessHidden(true)
		navGlass(chip).Children(func() {
			ui.Text(live(func() string {
				full := ui.Untrack(frame.Get).full
				if home.SnapSpan(d.width(full), full, span) == home.Full {
					return msgs.HomeWidthFull()
				}
				return msgs.HomeWidthHalf()
			})).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
		})
		popIn(chip, homeSnapFrom, 0, menuExit)
	})
	// The handle follows the card's bottom-right corner; pointer coordinates stay relative to the grid.
	handle.OnPointer(func(e ui.PointerEvent) {
		full := ui.Untrack(frame.Get).full
		g := grid.Bounds()
		px, py := e.Window.X-g.X, e.Window.Y-g.Y
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 || d.gesture != homeIdle {
				return
			}
			w0 := float32(0)
			for _, k := range ui.Untrack(frame.Get).cards {
				if k.mod.id == m.id {
					w0 = k.cell.W
				}
			}
			*d = homeDrag{gesture: homeSizing, id: m.id, x0: px, y0: py, px: px, py: py, w0: w0, front: d.front}
		case ui.PointerMove:
			if d.gesture != homeSizing || d.id != m.id {
				return
			}
			d.px, d.py = px, py
			if math.Abs(float64(d.px-d.x0)) > homeSlop {
				d.moved = true
			}
			touch()
		case ui.PointerRelease, ui.PointerCancel:
			if d.gesture != homeSizing || d.id != m.id {
				return
			}
			if e.Kind != ui.PointerCancel {
				if d.moved {
					to := home.SnapSpan(d.width(full), full, span)
					a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, to))
				} else {
					a.toggleHomeSpan(m.id)
				}
			}
			d.front = m.id
			d.end()
			touch()
		}
	})
}

const (
	homeSnapRight  = homeHandleD + 4
	homeSnapBottom = 10
	homeSnapH      = 26
	homeSnapFrom   = 0.8
)

func homeEmptyBlock(m homeModule) homeBlock {
	// Its texts follow the title and the locale, which homeCardKey covers.
	return homeBlock{sig: func() string { return "empty" }, body: func() {
		c := ui.Current()
		msgs := locales.In(c.Locale())
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(msgs.HomeNoContent()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(m.emptyHint(msgs)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	}}
}

var (
	// Follow the card's rounded bottom-right corner within a 40-unit square.
	iconResizeHandle = resizeArc(4.5, 1)
	// Use a wider translucent stroke instead of a blur filter so the handle stays visible on light and dark surfaces.
	iconResizeGlow = []*ui.SVG{resizeArc(10.5, 0.3), resizeArc(7.5, 0.5)}
)

func resizeArc(width, opacity float64) *ui.SVG {
	return ui.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="%g" stroke-opacity="%g" stroke-linecap="round"><path d="M33 13 V20 A13 13 0 0 1 20 33 H13"/></svg>`, width, opacity))
}

// resetHomeLayout restores the default arrangement and offers the previous one back until Home changes again.
func (a *app) resetHomeLayout() {
	old := a.cfg.Home
	a.setHomeLayout(home.Layout{})
	reset := a.cfg.Home
	m := a.messages()
	a.sayAction(m.HomeLayoutReset(), m.SettingsUndo(), undoLife, func() {
		if reflect.DeepEqual(a.cfg.Home, reset) {
			a.setHomeLayout(old)
		}
	})
}
