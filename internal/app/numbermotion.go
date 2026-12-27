package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Numbers that change on screen move in one of two ways. A rating counts up from zero when it first appears, along with the chart below it.
// A number the user steps rolls only the digits that change, up for more and down for less.
// Both keep their state outside the view: the panels around them rebuild while a write is in flight, and MyGo's ContentTransition would be cut off there.
// At rest the ordinary text shows. While moving it stays in place, transparent, so layout, truncation, and screen readers always have the final value.

const (
	scoreRollAt  = distEnterDelay // Start and settle with the distribution bars.
	scoreRollDur = 700 * time.Millisecond

	digitRollDur  = 380 * time.Millisecond
	digitRollRise = 0.6 // Distance between two digits of a column, in line heights.
	digitRollRoom = 4   // How far moving digits may leave the line, in DIPs. Text above and below a large number sits this close.
	// A rebuild replaces a number within one frame. After a longer absence it is a new appearance and starts at rest.
	digitRollGap = 100 * time.Millisecond
)

// movingText is a text that paint draws until end. paint gets the text's final layout.
func movingText(text string, attr style.Attr, muted bool, mutedColor style.Color, end time.Time, width func(now time.Time) float32, paint func(p *ui.Painter, r ui.Rect, l *ui.TextLayout, ink style.Color)) ui.Element {
	c := ui.Current()
	el := ui.Text(text).Style(attr, style.SingleLine(true))
	if muted {
		col := style.Palette.TextMuted
		if mutedColor.A > 0 {
			col = mutedColor
		}
		el.Style(style.TextColor(col))
	}
	if !c.Now().Before(end) || ui.Untrack(c.Preferences).ReduceMotion {
		return el
	}
	attr = style.Of(style.Font(appFont), attr)
	moving, now := ui.NewSignal(true), ui.NewSignal(c.Now())
	el.Style(style.When(moving.Get, style.TextColor(style.Transparent)))
	if width != nil {
		el.Style(style.Dynamic(func() style.Attr {
			if !moving.Get() {
				return style.Of()
			}
			return style.Width(width(now.Get()))
		}))
	}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if !moving.Peek() {
			return
		}
		ink := p.Theme().Text
		if muted {
			ink = p.Theme().TextMuted
			if mutedColor.A > 0 {
				ink = mutedColor
			}
		}
		paint(p, r, p.ShapeText(text, attr, 0), ink)
	})
	ui.OnFrame(func(f ui.Frame) bool {
		on := f.Now.Before(end)
		now.Set(f.Now)
		moving.Set(on)
		el.Repaint()
		return on
	})
	return el
}

// scoreRoll remembers what a rating counts from. Its zero value counts up from zero once; a later score starts at the one on screen.
type scoreRoll struct {
	from, to float64
	at       time.Time
}

func (r *scoreRoll) show(score float64, now time.Time) {
	if r.at.IsZero() || score != r.to {
		r.from, r.to, r.at = r.value(now), score, now
	}
}

func (r *scoreRoll) end() time.Time { return r.at.Add(scoreRollAt + scoreRollDur) }

func (r *scoreRoll) value(now time.Time) float64 {
	if r.at.IsZero() {
		return 0
	}
	if !now.Before(r.end()) {
		return r.to
	}
	k := clamp01(float32(now.Sub(r.at)-scoreRollAt) / float32(scoreRollDur))
	return r.from + (r.to-r.from)*float64(statsEase(k))
}

func scoreText(score float64) string { return strconv.FormatFloat(score, 'f', 1, 64) }

// rollingScore shows a rating with one decimal, counting up to it.
func rollingScore(r *scoreRoll, score float64, attr style.Attr) ui.Element {
	r.show(score, ui.Current().Now())
	attr = style.Of(attr, style.FontFeatures("tnum"))
	return movingText(scoreText(score), attr, false, style.Color{}, r.end(), nil, func(p *ui.Painter, box ui.Rect, _ *ui.TextLayout, ink style.Color) {
		p.Text(p.ShapeText(scoreText(r.value(p.Now())), style.Of(style.Font(appFont), attr), 0), box.X, box.Y, ink)
	})
}

// value01 follows the count for a figure drawn beside the score, as a share of the final score.
func (r *scoreRoll) value01() func() float32 {
	c := ui.Current()
	if r.to <= 0 || !c.Now().Before(r.end()) || ui.Untrack(c.Preferences).ReduceMotion {
		return func() float32 { return 1 }
	}
	k := ui.NewSignal(float32(r.value(c.Now()) / r.to))
	ui.OnFrame(func(f ui.Frame) bool {
		k.Set(float32(r.value(f.Now) / r.to))
		return f.Now.Before(r.end())
	})
	return k.Get
}

// rollKey is the place of a part within a text: the index of its run, then for digits the power of ten, and -1 for the decimal point.
type rollKey struct{ run, place int }

// rollPart is one digit column or one run of plain text.
type rollPart struct {
	key      rollKey
	digit    bool
	lead     bool    // A leading place that opens or closes. Its zero is a blank.
	from, to float32 // Column position. Its remainder by ten is the digit shown; it never wraps, so rapid changes keep their direction.
	a0, a1   float32 // Presence, which scales both opacity and width.
	lit, old string  // Plain text, and the one it replaces.
	w, oldW  float32
}

type digitRoll struct {
	text    string
	parts   []rollPart
	at      time.Time
	resizes bool
	views   int
	gone    time.Time
}

func (r *digitRoll) end() time.Time { return r.at.Add(digitRollDur) }

func (r *digitRoll) ease(now time.Time) float32 {
	if r.at.IsZero() {
		return 1
	}
	return kitEaseOut(clamp01(float32(now.Sub(r.at)) / float32(digitRollDur)))
}

// rollRuns splits a text into plain runs and numbers.
func rollRuns(s string) (runs []string) {
	isNum := func(i int) bool {
		digit := func(i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }
		return digit(i) || s[i] == '.' && digit(i-1) && digit(i+1)
	}
	start := 0
	for i := 1; i <= len(s); i++ {
		if i == len(s) || isNum(i) != isNum(i-1) {
			runs = append(runs, s[start:i])
			start = i
		}
	}
	return runs
}

func rollNumber(run string) (float64, bool) {
	if run == "" || run[0] < '0' || run[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseFloat(run, 64)
	return n, err == nil
}

// rollParts lays out s at rest. measure gives a run's width within a line of digits.
func rollParts(s string, measure func(string) float32) (parts []rollPart) {
	for i, run := range rollRuns(s) {
		if _, ok := rollNumber(run); !ok {
			parts = append(parts, rollPart{key: rollKey{run: i}, a0: 1, a1: 1, lit: run, w: measure(run)})
			continue
		}
		whole, _, _ := strings.Cut(run, ".")
		for k, ch := range run {
			place := len(whole) - 1 - k // The point lands on rollPoint and decimals go on below it.
			part := rollPart{key: rollKey{i, place}, a0: 1, a1: 1}
			if ch == '.' {
				part.lit, part.w = ".", measure(".")
			} else {
				part.digit, part.w = true, measure("0")
				part.from = float32(ch - '0')
				part.to = part.from
			}
			parts = append(parts, part)
		}
	}
	return parts
}

// show moves to s from whatever is on screen at now. Texts without the same structure, or with the same numbers, change at once.
func (r *digitRoll) show(s string, now time.Time, measure func(string) float32, o rollOpts) {
	if s == r.text {
		return
	}
	was, next := rollRuns(r.text), rollRuns(s)
	old, k := r.parts, r.ease(now)
	r.text, r.parts, r.at, r.resizes = s, rollParts(s, measure), time.Time{}, false
	if len(was) != len(next) {
		return
	}
	dirs := make([]int, len(next))
	moves := false
	for i := range next {
		a, okA := rollNumber(was[i])
		b, okB := rollNumber(next[i])
		if okA != okB {
			return
		}
		switch {
		case b > a:
			dirs[i], moves = 1, true
		case b < a:
			dirs[i], moves = -1, true
		}
		if dirs[i] != 0 && (o.Up || o.Down) {
			dirs[i] = 1 - 2*b2i(o.Down)
		}
	}
	if !moves {
		return
	}
	r.at = now
	left := map[rollKey]rollPart{}
	for _, p := range old {
		p.from, p.a0 = rsLerp(p.from, p.to, k), rsLerp(p.a0, p.a1, k)
		left[p.key] = p
	}
	for i := range r.parts {
		p := &r.parts[i]
		dir := dirs[p.key.run]
		o, ok := left[p.key]
		delete(left, p.key)
		switch {
		case !ok:
			p.a0 = 0
			if p.digit {
				p.from, p.lead = p.to-float32(dir), p.key.place > 0
			}
		case p.digit:
			p.a0, p.from, p.lead = o.a0, o.from, o.lead && o.a0 < 1
			p.to = rollTarget(o.to, int(p.to), dir)
		default:
			p.a0 = o.a0
			if p.lit != o.lit {
				p.old, p.oldW = o.lit, o.w
			}
		}
	}
	// A place that goes away rolls to zero as it closes, still at its own position in the line.
	var merged []rollPart
	for _, p := range old {
		if o, ok := left[p.key]; ok && o.a0 > 0 {
			if o.digit {
				o.to, o.lead = rollTarget(o.to, 0, dirs[o.key.run]), o.key.place > 0
			}
			o.a1 = 0
			merged = append(merged, o)
		}
	}
	r.parts = mergeRollParts(r.parts, merged)
	r.resizes = math.Abs(float64(r.width(now)-r.width(r.end()))) > 0.5
}

// rollTarget moves a column from the whole position at to the next one showing digit, in direction dir, by less than a turn.
func rollTarget(at float32, digit, dir int) float32 {
	turn := func(n int) int { return ((n % 10) + 10) % 10 }
	pos := int(math.Round(float64(at)))
	if dir < 0 {
		return float32(pos - turn(pos-digit))
	}
	return float32(pos + turn(digit-pos))
}

// mergeRollParts puts both lists, each in reading order, into one.
func mergeRollParts(a, b []rollPart) []rollPart {
	before := func(x, y rollKey) bool { return x.run < y.run || x.run == y.run && x.place > y.place }
	out := make([]rollPart, 0, len(a)+len(b))
	for len(a) > 0 && len(b) > 0 {
		if before(b[0].key, a[0].key) {
			out, b = append(out, b[0]), b[1:]
		} else {
			out, a = append(out, a[0]), a[1:]
		}
	}
	return append(append(out, a...), b...)
}

func (p rollPart) widthAt(k float32) float32 {
	w := p.w
	if p.old != "" {
		w = rsLerp(p.oldW, p.w, k)
	}
	return w * rsLerp(p.a0, p.a1, k)
}

func (r *digitRoll) width(now time.Time) float32 {
	k, w := r.ease(now), float32(0)
	for _, p := range r.parts {
		w += p.widthAt(k)
	}
	return w
}

func (r *digitRoll) paint(p *ui.Painter, box ui.Rect, l *ui.TextLayout, ink style.Color, attr style.Attr, centered bool) {
	k := r.ease(p.Now())
	x := box.X
	if centered {
		x += (box.W - r.width(p.Now())) / 2
	}
	rise := l.Height * digitRollRise
	// Digits and Chinese come from different fonts, so parts share the line's baseline rather than a top edge.
	put := func(s string, x, dy, alpha float32) {
		if alpha > 0 {
			t := p.ShapeText(s, attr, 0)
			p.Text(t, x, box.Y+l.Lines[0].Baseline-t.Lines[0].Baseline+dy, fadeColor(ink, alpha))
		}
	}
	p.Clip(ui.Rect{X: box.X, Y: box.Y - digitRollRoom, W: box.W, H: box.H + 2*digitRollRoom}, 0, func() {
		for _, part := range r.parts {
			alpha := rsLerp(part.a0, part.a1, k)
			switch {
			case part.digit:
				pos := rsLerp(part.from, part.to, k)
				low := float32(math.Floor(float64(pos)))
				f := pos - low
				digit := func(n, dy, alpha float32) {
					if d := (int(n)%10 + 10) % 10; d != 0 || !part.lead {
						put(strconv.Itoa(d), x, dy, alpha)
					}
				}
				digit(low, -f*rise, alpha*(1-f))
				digit(low+1, (1-f)*rise, alpha*f)
			case part.old != "":
				put(part.old, x, 0, alpha*(1-k))
				put(part.lit, x, 0, alpha*k)
			default:
				put(part.lit, x, 0, alpha)
			}
			x += part.widthAt(k)
		}
	})
}

type rollOpts struct {
	Muted      bool
	MutedColor style.Color // Optional override when Muted is true (e.g. panelMuted on panelGlass).
	Centered   bool        // The text is centered in a box of its own width.
	Fixed      bool        // The layout decides the width, so the text does not ease it.
	Up, Down   bool        // Overrides the direction, for a text whose unit changes along with its number.
}

// rollMeasure measures runs between digits, which keeps the spaces that a run has at its ends.
func rollMeasure(attr style.Attr) func(string) float32 {
	pair := shapeText("00", attr, 0).Width
	return func(s string) float32 {
		if s == "0" {
			return pair / 2
		}
		return shapeText("0"+s+"0", attr, 0).Width - pair
	}
}

func (r *digitRoll) stale(now time.Time) bool { return r.views == 0 && now.Sub(r.gone) > digitRollGap }

// startFrom has a roll that shows nothing yet take over a number that was shown by other means.
func (r *digitRoll) startFrom(text string, attr style.Attr) {
	if now := ui.Current().Now(); r.stale(now) {
		*r = digitRoll{gone: now}
		r.show(text, now, rollMeasure(attr), rollOpts{})
	}
}

// rollingText shows text and rolls the digits that differ from what r showed last. r must outlive rebuilds of the view.
func rollingText(r *digitRoll, text string, attr style.Attr, o rollOpts) ui.Element {
	c := ui.Current()
	now := c.Now()
	if r.stale(now) {
		*r = digitRoll{}
	}
	r.views++
	ui.OnCleanup(func() {
		r.views--
		r.gone = c.Now()
	})
	attr = style.Of(attr, style.FontFeatures("tnum"))
	r.show(text, now, rollMeasure(attr), o)
	var width func(time.Time) float32
	if r.resizes && !o.Fixed {
		width = r.width
	}
	face := style.Of(style.Font(appFont), attr)
	return movingText(text, attr, o.Muted, o.MutedColor, r.end(), width, func(p *ui.Painter, box ui.Rect, l *ui.TextLayout, ink style.Color) {
		r.paint(p, box, l, ink, face, o.Centered)
	})
}
