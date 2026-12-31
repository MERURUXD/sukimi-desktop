package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	shelfPreviewWait = 180 * time.Millisecond // Typing a number asks once.
	shelfPreviewLate = 600 * time.Millisecond // Then the last answer is shown as out of date.

	shelfPreviewW   = 57
	shelfPreviewH   = float32(shelfPreviewW) * 4 / 3
	shelfPreviewR   = 8
	shelfPreviewGap = 8
	shelfPreviewRow = 8  // Covers across the dialog.
	shelfPreviewMax = 48 // Covers drawn once unfolded.

	// Beside the conditions, where the window has room for it.
	shelfPaneW    = 360
	shelfPaneCols = 3
	shelfPaneGap  = 12
	shelfPanePad  = 16
	shelfPaneMinH = 360
	shelfPaneTile = float32(shelfPaneW-2*shelfPanePad-(shelfPaneCols-1)*shelfPaneGap) / shelfPaneCols
	shelfPaneMin  = float32(shelfEditorW+shelfPaneW) / 0.92 // A sheet takes at most this share of the window.
)

var (
	shelfPreviewMove = ui.Transition{Animation: ui.Animation{Duration: 300 * time.Millisecond, Ease: kitEaseOut}, Position: true, Opacity: true, Pose: true, ExitDuration: 140 * time.Millisecond}
	shelfPreviewDim  = ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: kitEaseOut}, Opacity: true}
	shelfPaneGrow    = ui.Animation{Duration: 300 * time.Millisecond, Ease: kitEaseOut}
)

// shelfPreview is what the server last said the edited conditions would hold.
type shelfPreview struct {
	known               bool
	count               int
	unknown             int
	covers              []*manga
	undecided           []*manga
	deviceFailed        bool
	unverifiedDownloads bool
	rules               map[int]shelfRulePreview // By row.
	open                bool                     // The user asked to see the covers.
	all                 bool                     // More than one row of covers is unfolded.
	late                bool

	// Only the answer to the latest question counts.
	seq  int
	key  string // What the preview answers, or failed to.
	drop func()
	view *int // The view that asks. A rebuilt one starts before the old one goes.
}

type shelfRulePreview struct {
	backend.SmartShelfRulePreview
	field string // An answer about another field says nothing.
}

// stop gives up on the question under way.
func (p *shelfPreview) stop() {
	p.seq++
	if p.drop != nil {
		p.drop()
		p.drop = nil
	}
}

func (p *shelfPreview) clear() {
	p.stop()
	p.known, p.count, p.unknown, p.covers, p.rules, p.late, p.key = false, 0, 0, nil, nil, false, ""
	p.undecided, p.deviceFailed, p.unverifiedDownloads = nil, false, false
}

// Device changes retire both in-flight requests and displayed results.
// A preview of an ordinary rule may keep its answer across a store swap.
func (a *app) clearDeviceShelfPreview() {
	if e := a.shelfEditor; e != nil && e.open {
		if _, rules := e.previewed(); shelves.HasDownloadDependentRule(rules) {
			e.preview.clear()
		}
	}
}

// previewed returns the conditions to ask about: those that are filled in.
func (e *shelfEditor) previewed() (rows []*shelfRuleRow, rules []backend.SmartShelfRule) {
	for _, r := range e.rules {
		if v, ok := r.value(); ok || !r.known() {
			rows, rules = append(rows, r), append(rules, v)
		}
	}
	return rows, rules
}

// shelfPreviewKey changes whenever the preview has to be asked for again.
func (a *app) shelfPreviewKey(e *shelfEditor) string {
	rows, rules := e.previewed()
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.id
	}
	var rev, read, store uint64
	if a.smartShelves != nil {
		rev = a.smartShelves.rev
		if shelves.HasDownloadDependentRule(rules) {
			read, store = a.smartShelves.readSeq, a.smartShelves.storeRev
		}
	}
	return fmt.Sprintf("%d %d %d %d %s %v %#v", rev, read, store, e.id, e.match, ids, rules)
}

// askShelfPreview asks for a preview of the conditions once they rest.
func (a *app) askShelfPreview(e *shelfEditor, after func(time.Duration, func()) func()) {
	p := &e.preview
	if !e.open {
		p.stop() // The preview stays while the dialog closes.
		return
	}
	_, rules := e.previewed()
	device := a.deviceForShelfRules(rules)
	if len(rules) == 0 || a.smartShelves == nil || !a.smartShelves.previews || device.problem(device.count()) != nil {
		p.clear()
		return
	}
	p.stop()
	if p.key == a.shelfPreviewKey(e) && (p.known || device.count() == 0) {
		p.late = false // Changed back, or the dialog was drawn anew.
		return
	}
	p.deviceFailed = false
	seq := p.seq
	send := after(shelfPreviewWait, func() {
		if seq == p.seq {
			a.sendShelfPreview(e)
		}
	})
	late := after(shelfPreviewLate, func() {
		if p.known && p.drop != nil {
			p.late = true
		}
	})
	p.drop = func() { send(); late() }
}

func (a *app) sendShelfPreview(e *shelfEditor) {
	server, ok := a.conn.(backend.SmartShelfPreviews)
	rows, rules := e.previewed()
	if !ok || len(rules) == 0 || a.smartShelves == nil || !a.smartShelves.previews {
		return
	}
	p := &e.preview
	device := a.deviceForShelfRules(rules)
	p.deviceFailed = false
	p.seq++
	seq, id, match, timers, key := p.seq, e.id, e.match, p.drop, a.shelfPreviewKey(e)
	ctx, cancel := context.WithCancel(a.sessionCtx)
	p.drop = func() {
		cancel()
		if timers != nil {
			timers()
		}
	}
	a.later(func() func() {
		got, err := device.preview(ctx, server, id, match, rules)
		return func() {
			if a.shelfEditor != e || seq != p.seq {
				return
			}
			if key != a.shelfPreviewKey(e) {
				p.stop()
				return
			}
			p.clear()
			p.key = key
			if err != nil || len(got.Rules) != len(rows) {
				p.deviceFailed = device.count() > 0
				return
			}
			a.showShelfPreview(p, got.Matched, got.Unknown)
			p.unverifiedDownloads = len(got.UnverifiedDownloads) > 0
			p.rules = make(map[int]shelfRulePreview, len(rows))
			for i, r := range rows {
				p.rules[r.id] = shelfRulePreview{got.Rules[i], rules[i].Field}
			}
		}
	})
}

func (a *app) showShelfPreview(p *shelfPreview, matched, unknown []int) {
	p.known, p.late = true, false
	p.count, p.unknown = len(matched), len(unknown)
	books := a.libraryShelfManga()
	byID := func(ids []int) []*manga {
		if len(ids) == 0 {
			return nil
		}
		on := make(map[int]bool, len(ids))
		for _, id := range ids {
			on[id] = true
		}
		return keepManga(books, func(m *manga) bool { return on[m.id] })
	}
	p.covers, p.undecided = byID(matched), byID(unknown)
}

// shown returns the covers to draw below the conditions and how many more there are.
func (p *shelfPreview) shown() ([]*manga, int) {
	if p.all {
		return p.upTo(shelfPreviewMax)
	}
	return p.upTo(shelfPreviewRow)
}

func (p *shelfPreview) upTo(n int) ([]*manga, int) {
	if p.count > n {
		n-- // The rest takes a place.
	}
	covers := p.covers[:min(n, len(p.covers))]
	return covers, p.count - len(covers)
}

// deadEnd returns the condition whose removal would bring back the most works
// when none are left.
func (e *shelfEditor) deadEnd() (*shelfRuleRow, int) {
	var worst *shelfRuleRow
	most := 0
	if e.preview.known && e.preview.count == 0 {
		for _, r := range e.rules {
			if got, ok := e.preview.rules[r.id]; ok && got.Without > most {
				worst, most = r, got.Without
			}
		}
	}
	return worst, most
}

// shelfRuleCount is the number of works that meet r alone. With one condition
// the total says it already.
func (e *shelfEditor) shelfRuleCount(m locales.Messages, r *shelfRuleRow) string {
	got, ok := e.preview.rules[r.id]
	if _, complete := r.value(); !ok || !complete || got.Missing || got.field != r.rule.Field || len(e.rules) < 2 {
		return ""
	}
	return m.ShelfPreviewWorks(got.Matched)
}

type shelfPreviewNote struct {
	text string
	row  *shelfRuleRow // The condition the button removes.
	drop string
}

func (a *app) shelfPreviewNote(m locales.Messages, e *shelfEditor) shelfPreviewNote {
	p := &e.preview
	switch r, n := e.deadEnd(); {
	case !p.known:
		return shelfPreviewNote{}
	case p.count > 0:
		return shelfPreviewNote{text: m.ShelfPreviewTotal(p.count)}
	case r != nil:
		return shelfPreviewNote{text: m.ShelfPreviewNone(), row: r, drop: m.ShelfPreviewDrop(a.shelfRuleText(m, *r), n)}
	}
	return shelfPreviewNote{text: m.ShelfPreviewNone()}
}

// shelfPane is the preview beside the conditions. The sheet widens by as much as
// the pane shows, so both follow one animation.
type shelfPane struct {
	fits  func() bool // The window has room for it.
	shown func() bool
	part  *ui.Animated
}

func newShelfPane(e *shelfEditor) *shelfPane {
	size, reduce := ui.Current().Size(), kitPrefs().ReduceMotion
	s := &shelfPane{fits: func() bool { return size.Get().Width >= shelfPaneMin }}
	wanted := live(func() bool { return e.preview.open && e.preview.known })
	s.shown = func() bool { return wanted() && s.fits() }
	s.part = ui.NewAnimated(boolF(ui.Untrack(s.shown)), shelfPaneGrow)
	ui.Watch(s.shown, func(on, _ bool) {
		if reduce {
			s.part.Jump(boolF(on))
			return
		}
		s.part.Set(boolF(on))
	})
	return s
}

func (s *shelfPane) width() float32 { return shelfPaneW * clamp01(s.part.Get()) }

func (a *app) shelfPaneView(m locales.Messages, e *shelfEditor, s *shelfPane) {
	p := &e.preview
	ui.Box().IgnoreInput(func() bool { return !s.shown() }).Style(style.Width(s.width), style.NoShrink(true), style.Overflow(style.Clip)).Children(func() {
		ui.Show(func() bool { return s.shown() || s.part.Get() > 0.002 }, func() {
			// Laid out at full width from the start, so the covers do not reflow as the sheet widens.
			ui.ScrollView().Label(m.ShelfPreviewShow()).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(shelfPaneW), style.Padding(2, shelfPanePad),
				style.Opacity(func() float32 { return clamp01(s.part.Get()) }),
			).Children(func() {
				ui.Show(live(func() bool { return p.known && p.count == 0 && p.unknown == 0 }), func() {
					ui.Text(m.ShelfPreviewNone()).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkMuted), style.Padding(6, 0))
				})
				ui.Column().Style(style.Opacity(p.dim()), ui.Animate(&shelfPreviewDim)).Children(func() {
					a.shelfPreviewCovers(m, p, true)
					a.shelfPreviewUnknown(m, e)
				})
			})
		})
	})
}

// dim fades an answer that is out of date.
func (p *shelfPreview) dim() func() float32 {
	return live(func() float32 {
		if p.late {
			return 0.45
		}
		return 1
	})
}

// shelfPreviewView shows how many works the conditions pick, as they are
// changed, and their covers when asked for and the pane does not fit.
func (a *app) shelfPreviewView(m locales.Messages, e *shelfEditor, pane *shelfPane, off func() bool) {
	c := ui.Current()
	p := &e.preview
	after := func(d time.Duration, fn func()) func() { return c.After(d, act(fn)) }
	// Also runs for the first key, once the view is up.
	ui.Watch(live(func() string { return a.shelfPreviewKey(e) }), func(_, _ string) {
		a.askShelfPreview(e, after)
		touch()
	})
	view := new(int)
	p.view = view
	ui.OnCleanup(func() {
		if p.view == view {
			p.stop()
		}
	})
	ui.DynamicOn(live(func() string {
		_, rules := e.previewed()
		device := a.deviceForShelfRules(rules)
		if problem := device.problem(device.count()); problem != nil {
			return problem(m)
		}
		return ""
	}), func(problem string) {
		if problem != "" {
			problemLine(problem, nil)
		}
	})
	ui.Show(live(func() bool { return p.deviceFailed }), func() {
		problemLine(m.ShelfDeviceFailed(), act(func() { a.sendShelfPreview(e) }))
	})
	shelfFold(live(func() bool { return p.known }), func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinHeight(shelfWordH)).Children(func() {
			ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Align(style.Center), style.Wrap(true), style.Gap(12), style.Opacity(p.dim()), ui.Animate(&shelfPreviewDim)).Children(func() {
				ui.DynamicOn(live(func() shelfPreviewNote { return a.shelfPreviewNote(m, e) }), func(n shelfPreviewNote) {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0), style.Shrink(1)).Children(func() {
						ui.Text(n.text).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.NoShrink(true))
						if n.row != nil {
							kitButton(n.drop, kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Shrink: true, Tooltip: n.drop, DisabledFn: off}).
								Key("shelf-preview-drop").OnClick(act(func() { e.removeRule(n.row) }))
						}
					})
				})
				ui.Show(live(func() bool { return p.unknown > 0 }), func() {
					ui.Text(live(func() string { return m.ShelfPreviewUnknown(p.unknown) })).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"))
				})
			})
			// Apart from the count, so it keeps the focus while the count changes.
			ui.Show(live(func() bool { return p.open || p.count > 0 || p.unknown > 0 }), func() {
				kitButton("", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Text: live(func() string {
					if p.open {
						return m.ShelfPreviewHide()
					}
					return m.ShelfPreviewShow()
				})}).Key("shelf-preview-toggle").Expanded(live(func() bool { return p.open })).Style(style.NoShrink(true)).
					OnClick(act(func() { p.open = !p.open }))
			})
		})
		open := live(func() bool { return p.open })
		shelfFold(func() bool { return open() && !pane.fits() }, func() {
			// Kept, at some height, while empty: the last covers fade out as the dialog closes up.
			ui.Column().Style(style.Overflow(style.Clip), style.Padding(6, 0, 0, 0), ui.Animate(&shelfFoldGrow)).Children(func() {
				ui.Column().Style(style.Opacity(p.dim()), ui.Animate(&shelfPreviewDim)).Children(func() {
					a.shelfPreviewCovers(m, p, false)
					a.shelfPreviewUnknown(m, e)
				})
			})
		})
	})
}

func (a *app) shelfPreviewUnknown(m locales.Messages, e *shelfEditor) {
	p := &e.preview
	ui.Show(live(func() bool { return p.unknown > 0 }), func() {
		ui.Column().Style(style.Gap(6), style.Padding(12, 0, 0, 0)).Children(func() {
			ui.Text(live(func() string {
				if p.unverifiedDownloads {
					return m.ShelfDownloadsUnverified()
				}
				var fields []string
				for _, row := range e.rules {
					if r := p.rules[row.id]; r.Unknown > 0 {
						name := m.ShelfRuleField(shelfRuleField(r.field))
						if !slices.Contains(fields, name) {
							fields = append(fields, name)
						}
					}
				}
				if len(fields) == 0 {
					return m.ShelfPreviewUnknownWhy()
				}
				return m.ShelfPreviewUnknownFields(strings.Join(fields, m.BrowseListSeparator()))
			})).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkSecondary))
			ui.Text(live(func() string {
				var titles []string
				for _, mg := range p.undecided {
					if !a.nsfwBlurred(mg) && !a.homeHidden(mg) {
						titles = append(titles, mg.title)
					}
				}
				return strings.Join(titles, m.BrowseListSeparator())
			})).Style(style.FontSize(fontBody))
		})
	})
}

// shelfPreviewCovers draws the covers, with their titles in the pane.
func (a *app) shelfPreviewCovers(m locales.Messages, p *shelfPreview, pane bool) {
	tk := kitTokens()
	w, h, gap, list := float32(shelfPreviewW), shelfPreviewH, float32(shelfPreviewGap), p.shown
	if pane {
		w, h, gap = shelfPaneTile, shelfPaneTile*4/3, shelfPaneGap
		list = func() ([]*manga, int) { return p.upTo(shelfPreviewMax) }
	}
	ui.Row().Role(ui.RoleList).Style(style.Wrap(true), style.Gap(gap), style.MinHeight(1)).Children(func() {
		ui.For(live(func() []*manga { covers, _ := list(); return slices.Clone(covers) }), func(mg *manga) int { return mg.id }, func(mg *manga) {
			tile := ui.Column().Role(ui.RoleListItem).Label(mg.title).Tooltip(mg.title).Style(style.Width(w), style.Gap(6),
				style.Enter(style.Opacity(0), style.Scale(coverSmall)), style.Exit(style.Opacity(0), style.Scale(coverSmall)), ui.Animate(&shelfPreviewMove))
			tile.Children(func() {
				box := ui.Box().Style(style.Height(h), style.Radius(shelfPreviewR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
				box.Children(func() { a.coverArt(box, mg, false) })
				if pane {
					ui.Text(mg.title).AccessHidden(true).Style(style.FontSize(fontSmall), style.SingleLine(true))
				}
			})
		})
		more := live(func() int { _, n := list(); return n })
		ui.DynamicOn(live(func() bool { return more() > 0 }), func(some bool) {
			if !some {
				return
			}
			text := live(func() string { return m.ShelfPreviewMore(more()) })
			b := ui.ButtonBase().Key("shelf-preview-more").Label(live(func() string { return m.ShelfPreviewMoreAria(more()) })).Disabled(live(func() bool { return pane || p.all })).Style(
				style.Width(w), style.Height(h), style.Radius(shelfPreviewR), style.Align(style.Center), style.Justify(style.Center),
				style.Background(tk.SurfaceSubtle), style.Hover(style.Background(tk.SurfaceHover)), style.Enter(style.Opacity(0)), ui.Animate(&shelfPreviewMove))
			if tk.HighContrast {
				b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
			b.OnClick(act(func() { p.all = true }))
			b.Children(func() {
				ui.Text(text).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"), style.SingleLine(true))
			})
		})
	})
}
