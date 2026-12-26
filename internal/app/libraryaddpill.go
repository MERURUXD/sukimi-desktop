package app

import (
	"math"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The "add to library" pill puts a book on a shelf. On a click its plus becomes a book held above the shelf, and once the
// server confirms, the book drops in, nudges its neighbors, and leans on them. The result stays readable for a moment
// before the pill gives its room back. A failed add turns the book into a plus again.

const (
	shelveLiftMin = 240 * time.Millisecond // A fast server still shows the book going up before it comes down.
	shelveFall    = 170 * time.Millisecond
	shelveSettle  = 1200 * time.Millisecond // The springs are at rest this long after the landing.
	shelveHold    = 1500 * time.Millisecond
	shelveLeave   = 300 * time.Millisecond
	shelveSwap    = 130 * time.Millisecond // Quick shelf buttons fade in where the result faded out, without a gap between.
	shelveFloat   = 5.0                    // How far above the shelf the book waits, on the icon's 24-unit grid. The icon's box clips anything higher.
)

var (
	shelveLiftSpring  = ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.15}}
	shelveWidthSpring = ui.Animation{Spring: kitSpringSettle}
	shelveLeaveSpring = ui.Animation{Spring: ui.SpringOptions{Duration: shelveLeave}}
)

type shelveStage uint8

const (
	shelveNone    shelveStage = iota
	shelveFalling             // The server confirmed the add; the book is on its way down.
	shelveLanded
	shelveLeaving
	shelveGone // Hidden for good, even while a slow library refresh has yet to list the entry.
)

// shelveState belongs to the detail so that a rebuilt pill continues from the same stage. The detail outlives its view:
// switching sections keeps it, so read the stage through shelveStage, which also knows what happened to the library since.
type shelveState struct {
	stage  shelveStage
	landAt time.Time
	// unlisted means the entry was not in the local library when the add succeeded. A refresh after query brings it.
	unlisted bool
	query    int
}

// shelveAdded starts the pill's landing after the server confirmed adding m. A detail out of sight skips to the end.
func (a *app) shelveAdded(m *manga) {
	d := a.detail
	if d == nil || d.m.id != m.id {
		return
	}
	d.shelve = shelveState{stage: shelveFalling, unlisted: a.libraryCard(m.id) == nil, query: a.libraryQuery}
	if a.shownDetail() != d {
		d.shelve.stage = shelveGone
	}
}

// shelveStage is the stage of the last add, or shelveNone once its entry is no longer in the library.
func (a *app) shelveStage(d *detail) shelveStage {
	st := d.shelve
	if st.stage == shelveNone || a.libraryCard(d.m.id) != nil || st.unlisted && a.libraryListed <= st.query {
		return st.stage
	}
	return shelveNone
}

// resumeShelve drops a result whose time ran out while the detail was out of sight, where no timer moves it on.
func (a *app) resumeShelve(d *detail, now time.Time) {
	if at := d.shelve.landAt; !at.IsZero() && !now.Before(at.Add(shelveHold)) {
		d.shelve.stage = shelveGone
	}
}

func (a *app) addPillShown(d *detail) bool {
	switch a.shelveStage(d) {
	case shelveNone:
		return a.libraryCard(d.m.id) == nil
	case shelveGone:
		return false
	}
	return true
}

// shelveSuccessor fades in a quick shelf button that takes the place of the pill's result.
func (a *app) shelveSuccessor(d *detail, b ui.Element) {
	if a.shelveStage(d) == shelveGone {
		b.Style(style.Enter(style.Opacity(0)), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 180 * time.Millisecond}}))
	}
}

// addPillBusy reports a pending add that the pill itself shows, rather than the same-title sheet.
func (a *app) addPillBusy(d *detail) bool {
	phase, adding := a.addingPhase(d.m)
	return adding && (phase == libraryAddChecking || phase == libraryAddSaving && !a.libraryAdd.sheet)
}

func (a *app) addPillLabel(d *detail, m locales.Messages) string {
	phase, _ := a.addingPhase(d.m)
	stage := a.shelveStage(d)
	switch {
	case stage == shelveFalling:
		return m.LibraryAdding()
	case stage >= shelveLanded:
		return m.LibraryAdded()
	case a.addPillBusy(d) && phase == libraryAddChecking:
		return m.LibraryCheckingAdd()
	case a.addPillBusy(d):
		return m.LibraryAdding()
	}
	return m.LibraryAddToLibrary()
}

// heroSideGrowth is how much wider the pill gets while it adds or shows the result. "Continue reading" gives that room.
func (a *app) heroSideGrowth(d *detail, m locales.Messages, lay heroActionLayout) float32 {
	if lay.addCompact || !a.addPillShown(d) {
		return 0
	}
	rest, widest := heroAddPillWidth(m.LibraryAddToLibrary()), float32(0)
	for _, label := range []string{m.LibraryCheckingAdd(), m.LibraryAdding(), m.LibraryAdded()} {
		widest = max(widest, heroAddPillWidth(label))
	}
	return max(widest-rest, 0)
}

func (a *app) addPill(d *detail, compact func() bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	messages := locales.In(c.Locale())
	busy := live(func() bool { return a.addPillBusy(d) })
	stage := live(func() shelveStage { return a.shelveStage(d) })
	label := live(func() string { return a.addPillLabel(d, messages) })
	isCompact := func() bool { return compact != nil && compact() }
	taken := func() bool { return busy() || stage() != shelveNone }

	lifted := func() float32 {
		if taken() {
			return 1
		}
		return 0
	}
	lift := ui.AnimateTo(lifted, shelveLiftSpring)
	replaced := func() bool { return len(a.quickShelves(shelfTargets{ids: []int{d.m.id}})) > 0 }
	var since time.Time // When the book last started to rise.
	ui.Watch(busy, func(on, _ bool) {
		if on {
			since = c.Now()
		}
	})
	ui.Effect(func() {
		var wait time.Duration
		next := stage()
		switch next {
		case shelveFalling:
			if d.shelve.landAt.IsZero() {
				now := c.Now()
				at := now
				if !ui.Untrack(c.Preferences).ReduceMotion {
					up := since
					if up.IsZero() { // The same-title sheet covered the pill while saving.
						up = now
					}
					if ready := up.Add(shelveLiftMin); ready.After(now) {
						at = ready
					}
					at = at.Add(shelveFall)
				}
				d.shelve.landAt = at
			}
			next, wait = shelveLanded, d.shelve.landAt.Sub(c.Now())
		case shelveLanded:
			next, wait = shelveLeaving, d.shelve.landAt.Add(shelveHold).Sub(c.Now())
		case shelveLeaving:
			next, wait = shelveGone, shelveLeave
			if replaced() {
				wait = shelveSwap
			}
			if ui.Untrack(c.Preferences).ReduceMotion {
				wait = 0
			}
		default:
			return
		}
		ui.OnCleanup(c.After(max(wait, 0), act(func() { d.shelve.stage = next })))
	})

	leave := ui.AnimateTo(func() float32 {
		if stage() >= shelveLeaving {
			return 1
		}
		return 0
	}, shelveLeaveSpring)
	slot := ui.Row().Style(style.NoShrink(true))
	var size ui.Reader[ui.Size]
	slot.Style(style.Dynamic(func() style.Attr {
		k := min(max(leave.Get(), 0), 1)
		if k == 0 || size == nil {
			return style.Of()
		}
		if replaced() { // Quick shelf buttons come in where the pill stood.
			return style.Opacity(max(1-1.8*k, 0))
		}
		// The gap after the pill closes along with it.
		return style.Of(style.Width(size.Get().Width*(1-k)), style.Margin(0, -8*k, 0, 0), style.Opacity(max(1-1.8*k, 0)))
	}))
	slot.Children(func() {
		b := ui.ButtonBase().Key("add-library").Label(label).Disabled(taken).DimDisabled(false).Style(
			style.Height(36), style.MinWidth(36), style.Gap(heroPillGap), style.Radius(18),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			style.Dynamic(func() style.Attr {
				if isCompact() {
					return style.Padding(0)
				}
				return style.Padding(0, addPillPadR, 0, addPillPadL)
			}),
		)
		size = b.Size()
		elasticButton(b)
		ui.Effect(func() {
			var tint style.Color
			if stage() >= shelveLanded {
				tint = heroOnTint(t)
			}
			glassFace(b, tint)
		})
		b.Tooltip(func() string {
			if isCompact() {
				return label()
			}
			return ""
		})
		hov := ui.NewSignal(false)
		b.OnHover(hov.Set)
		b.Children(func() {
			moving := func() bool { return taken() || lift.Get() > 0.01 }
			ui.Show(func() bool { return !moving() }, func() {
				animIcon(iconAddLibrary, addPillGlyph, iconAnimOpts{Hovered: hov.Get})
			})
			ui.Show(moving, func() {
				a.shelveGlyph(d, lift, busy)
			})
			ui.Show(func() bool { return !isCompact() }, func() {
				text := style.Of(style.FontSize(fontBody), style.FontWeight(500))
				width := ui.AnimateTo(func() float32 { return shapeText(label(), text, 0).Width }, shelveWidthSpring)
				ui.Row().Style(style.Width(width.Get), style.NoShrink(true), style.Overflow(style.Visible)).Children(func() {
					ui.Text(label).Style(text, style.SingleLine(true), style.NoShrink(true)).ContentTransition(ui.ContentTransition{Animation: shelveWidthSpring})
				})
			})
		})
		b.OnClick(act(func() { a.startLibraryAdd(d.m) }))
	})
}

// shelveIcon holds the library icon together with the plus of library-plus, so one drawing covers every pose between the
// two. Its fill layer is the new book alone, which takes the cover's color.
var shelveIcon = sync.OnceValue(func() *lineicon.Icon {
	lib, plus := lineicon.MustGet("library"), lineicon.MustGet("library-plus")
	ic := &lineicon.Icon{Name: "shelve", W: map[string]*lineicon.Snapshot{}}
	for w, s := range lib.W {
		snap := &lineicon.Snapshot{O: append([]lineicon.Layer(nil), s.O...)}
		for _, l := range plus.W[w].O {
			if l.Key == "plus" {
				snap.O = append(snap.O, l)
			}
		}
		for _, l := range s.F {
			if l.Key == "b3" {
				snap.F = append(snap.F, l)
			}
		}
		ic.W[w] = snap
	}
	return ic
})

// shelvePoses places the books and the plus. lift is how far the plus has become a book, sway the book's idle drift, and
// since the time after landing, negative while the book is still above the shelf.
func shelvePoses(lift, sway float64, since time.Duration) (ink, fill map[string]lineicon.Pose) {
	p := func(v float64) *float64 { return &v }
	k := max(0, min(lift, 1))
	up, lean, shove, tint := 1.0, 0.0, 0.0, 0.0
	if fall := float64(since+shelveFall) / float64(shelveFall); fall > 0 {
		up = 1 - math.Pow(min(fall, 1), 2)
	}
	if since >= 0 {
		s := since.Seconds()
		lean = 1 - lineicon.Settle(s, 2.4, 0.5)
		shove = -5.5 * lineicon.Impulse(s, 2.4, 0.4)
		tint = min(s/0.12, 1)
	}
	book := lineicon.Pose{
		// The icon draws the book leaning by 9.5 degrees. It arrives upright and tips over around its foot.
		R: p(9.5 * (1 - lean)), Y: p((-shelveFloat*k + sway*k) * up),
		S: p(0.4 + 0.6*k), A: p(min(k*1.6, 1)), Origin: &[2]float64{18.5, 20.5},
	}
	old := lineicon.Pose{R: p(shove), Origin: &[2]float64{3, 21}}
	ink = map[string]lineicon.Pose{
		"b1": old, "b2": old, "b3": book,
		"plus": {R: p(90 * k), S: p(1 - k), A: p(1 - k), Origin: &[2]float64{18.5, 13}},
	}
	filled := book
	filled.A = p(tint * *book.A)
	return ink, map[string]lineicon.Pose{"b3": filled}
}

// shelveGlyph draws the pill's icon from the click until the pill leaves.
func (a *app) shelveGlyph(d *detail, lift *ui.Animated, busy func() bool) {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		ui.Show(busy, func() { spinner().Style(style.Width(addPillGlyph), style.Height(addPillGlyph)) }, func() { a.shelveDrawing(d, nil) })
		return
	}
	a.shelveDrawing(d, lift)
}

func (a *app) shelveDrawing(d *detail, lift *ui.Animated) {
	var frames [2]*ui.Bitmap
	el := ui.Box().Style(style.Width(addPillGlyph), style.Height(addPillGlyph), style.NoShrink(true))
	ui.Effect(func() {
		epoch.Get()
		if lift != nil {
			lift.Get()
		}
		el.Repaint()
	})
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		k, sway, since := 1.0, 0.0, -time.Hour
		if at := d.shelve.landAt; !at.IsZero() && a.shelveStage(d) != shelveNone {
			since = p.Now().Sub(at)
		}
		still := lift == nil || kitPainterPrefs(p).ReduceMotion
		if still {
			since = max(since, shelveSettle)
		} else {
			k = float64(lift.Peek())
			sway = 0.5 * math.Sin(float64(p.Now().UnixMilli())/190)
			if since < shelveSettle {
				p.RepaintNext()
			}
		}
		accent, _ := coverAccent(d.m, p.Theme()) // The cover, and with it the color, can arrive after the pill was made.
		ink, fill := shelvePoses(k, sway, since)
		scale := max(p.Scale(), 1)
		w, h := max(1, int(math.Round(float64(r.W*scale)))), max(1, int(math.Round(float64(r.H*scale))))
		for i, part := range []struct {
			variant lineicon.Variant
			poses   map[string]lineicon.Pose
			color   style.Color
		}{{lineicon.VariantOutline, ink, p.Theme().Text}, {lineicon.VariantFill, fill, accent}} {
			svg, err := ui.ParseSVG(lineicon.RenderSVG(shelveIcon(), lineicon.RenderOptions{Variant: part.variant}, part.poses))
			if err != nil {
				continue
			}
			img := lineFrameImage(svg, w, h, part.color, p.Theme())
			if frames[i] == nil {
				frames[i] = ui.NewBitmap(img)
			} else {
				frames[i].Update(img)
			}
			p.ImageRegion(frames[i], ui.Rect{}, r, ui.ImageOptions{})
		}
	})
}
