package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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
)

var (
	shelfPreviewMove = ui.Transition{Animation: ui.Animation{Duration: 300 * time.Millisecond, Ease: kitEaseOut}, Position: true, Opacity: true, Pose: true, ExitDuration: 140 * time.Millisecond}
	shelfPreviewDim  = ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: kitEaseOut}, Opacity: true}
)

// shelfPreview is what the server last said the edited conditions would hold.
type shelfPreview struct {
	known   bool
	count   int
	unknown int
	covers  []*manga
	rules   map[int]shelfRulePreview // By row.
	all     bool                     // More than one row of covers is unfolded.
	late    bool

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
	rev := uint64(0)
	if a.smartShelves != nil {
		rev = a.smartShelves.rev
	}
	return fmt.Sprintf("%d %d %s %v %#v", rev, e.id, e.match, ids, rules)
}

// askShelfPreview asks for a preview of the conditions once they rest.
func (a *app) askShelfPreview(e *shelfEditor, after func(time.Duration, func()) func()) {
	p := &e.preview
	if !e.open {
		p.stop() // The preview stays while the dialog closes.
		return
	}
	if _, rules := e.previewed(); len(rules) == 0 || a.smartShelves == nil || !a.smartShelves.previews {
		p.clear()
		return
	}
	p.stop()
	if p.key == a.shelfPreviewKey(e) {
		p.late = false // Changed back, or the dialog was drawn anew.
		return
	}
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
		got, err := server.PreviewSmartShelf(ctx, id, match, rules)
		return func() {
			if a.shelfEditor != e || seq != p.seq {
				return
			}
			p.clear() // An old answer would be wrong, and the shelf can be saved without one.
			p.key = key
			if err != nil || len(got.Rules) != len(rows) {
				return
			}
			a.showShelfPreview(p, got.Matched, got.Unknown)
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
	on := make(map[int]bool, len(matched))
	for _, id := range matched {
		on[id] = true
	}
	p.covers = keepManga(a.libraryShelfManga(), func(m *manga) bool { return on[m.id] })
}

// shown returns the covers to draw and how many more there are.
func (p *shelfPreview) shown() ([]*manga, int) {
	n := shelfPreviewRow
	if p.all {
		n = shelfPreviewMax
	}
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
	case p.unknown > 0:
		return shelfPreviewNote{text: m.ShelfPreviewUnknown(p.unknown)}
	}
	return shelfPreviewNote{text: m.ShelfPreviewNone()}
}

// shelfPreviewView shows the works the conditions pick, as they are changed.
func (a *app) shelfPreviewView(m locales.Messages, e *shelfEditor, off func() bool) {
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
	dim := live(func() float32 {
		if p.late {
			return 0.45
		}
		return 1
	})
	shelfFold(live(func() bool { return p.known }), func() {
		ui.Column().Style(style.Opacity(dim), ui.Animate(&shelfPreviewDim)).Children(func() {
			ui.DynamicOn(live(func() shelfPreviewNote { return a.shelfPreviewNote(m, e) }), func(n shelfPreviewNote) {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinHeight(shelfWordH)).Children(func() {
					ui.Text(n.text).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.NoShrink(true))
					if n.row != nil {
						kitButton(n.drop, kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Shrink: true, Tooltip: n.drop, DisabledFn: off}).
							Key("shelf-preview-drop").OnClick(act(func() { e.removeRule(n.row) }))
					}
				})
			})
			// Kept, at some height, while empty: the last covers fade out as the dialog closes up.
			ui.Column().Style(style.Overflow(style.Clip), ui.Animate(&shelfFoldGrow)).Children(func() { a.shelfPreviewCovers(m, p) })
		})
	})
}

func (a *app) shelfPreviewCovers(m locales.Messages, p *shelfPreview) {
	tk := kitTokens()
	ui.Row().Role(ui.RoleList).Style(style.Wrap(true), style.Gap(shelfPreviewGap), style.MinHeight(1)).Children(func() {
		ui.For(live(func() []*manga { list, _ := p.shown(); return slices.Clone(list) }), func(w *manga) int { return w.id }, func(w *manga) {
			box := ui.Box().Role(ui.RoleListItem).Label(w.title).Tooltip(w.title).Style(
				style.Width(shelfPreviewW), style.Height(shelfPreviewH), style.Radius(shelfPreviewR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
				style.Enter(style.Opacity(0), style.Scale(coverSmall)), style.Exit(style.Opacity(0), style.Scale(coverSmall)), ui.Animate(&shelfPreviewMove))
			box.Children(func() { a.coverArt(box, w, false) })
		})
		more := live(func() int { _, n := p.shown(); return n })
		ui.DynamicOn(live(func() bool { return more() > 0 }), func(some bool) {
			if !some {
				return
			}
			text := live(func() string { return m.ShelfPreviewMore(more()) })
			b := ui.ButtonBase().Key("shelf-preview-more").Label(live(func() string { return m.ShelfPreviewMoreAria(more()) })).Disabled(live(func() bool { return p.all })).Style(
				style.Width(shelfPreviewW), style.Height(shelfPreviewH), style.Radius(shelfPreviewR), style.Align(style.Center), style.Justify(style.Center),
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
