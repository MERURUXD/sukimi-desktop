package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	elasticEdge = 4 // Room kept between a pulled element and the window edge.
	// Half of a pull stretches the element and the rest carries it along: the pulled side moves the whole way, the far one half as far.
	elasticStretch = 0.5
)

var (
	elasticSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.35}}
	elasticFollow = ui.Animation{Spring: ui.SpringOptions{Duration: 130 * time.Millisecond}}
)

// elasticPose swells an element while it is held and stretches it after a pointer pulled past its edges. It only poses the
// element; layout stays at rest.
type elasticPose struct {
	swell    float32 // Total growth of the longer side, in DIP,
	swellMax float32 // and as a share of it, so a short element's text does not grow too much.
	pullMax  float32
	reveal   func() float32 // Scales the whole pose when set.

	c          *ui.Context
	el         ui.Element
	lift, x, y *ui.Animated
}

func (ep *elasticPose) attach(el ui.Element) {
	ep.c, ep.el = ui.Current(), el
	ep.lift = ui.NewAnimated(0, elasticSpring)
	ep.x, ep.y = ui.NewAnimated(0, elasticSpring), ui.NewAnimated(0, elasticSpring)
	el.Style(ui.LivePose(ep.pose))
}

func (ep *elasticPose) pose() s.Transform {
	lift, x, y := ep.lift.Get(), ep.x.Get(), ep.y.Get()
	if ep.reveal != nil {
		k := ep.reveal()
		lift, x, y = lift*k, x*k, y*k
	}
	if lift == 0 && x == 0 && y == 0 {
		return s.Transform{}
	}
	b := ep.el.LayoutBounds()
	if b.W <= 0 || b.H <= 0 {
		return s.Transform{}
	}
	grow := 1 + lift*ep.growth(b)
	return s.Transform{
		X: x * (1 - elasticStretch/2), Y: y * (1 - elasticStretch/2),
		ScaleX: grow * (1 + elasticStretch*max(x, -x)/b.W),
		ScaleY: grow * (1 + elasticStretch*max(y, -y)/b.H),
	}
}

func (ep *elasticPose) growth(b ui.Rect) float32 { return min(ep.swellMax, ep.swell/max(b.W, b.H)) }

func (ep *elasticPose) settle() {
	ep.lift.Set(0)
	ep.x.Set(0)
	ep.y.Set(0)
}

// pull stretches the element by how far at lies outside its resting box, never past the window edge.
func (ep *elasticPose) pull(at ui.Point) {
	b, win := ep.el.LayoutBounds(), ep.c.Size().Peek()
	limit := min(ep.pullMax, 0.2*min(b.W, b.H))
	along := func(p, lo, size, end float32) float32 {
		half := size * ep.growth(b) / 2
		switch {
		case p < lo:
			return rubberband(p-lo, min(limit, lo-half-elasticEdge))
		case p > lo+size:
			return rubberband(p-lo-size, min(limit, end-lo-size-half-elasticEdge))
		}
		return 0
	}
	ep.x.Animate(along(at.X, b.X, b.W, win.Width), elasticFollow)
	ep.y.Animate(along(at.Y, b.Y, b.H, win.Height), elasticFollow)
}

const (
	buttonSwell    = 6
	buttonSwellMax = 0.14
	buttonPullMax  = 12
	buttonHover    = 0.5 // Share of the held swelling under a resting pointer.
	// A quick click still swells this long before it springs back, or it would show nothing.
	buttonTapRise = 130 * time.Millisecond
)

// buttonPress gives a glass button the held menu's feel.
type buttonPress struct {
	elasticPose
	down, hears bool
	over        bool
	finger      bool
	pins        int // Panels attached to the button follow where it shows, so it rests while one is open.
	at          time.Time
	seq         int
}

var buttonPresses = map[ui.Element]*buttonPress{}

// elasticButton wires b once, as it is built. It takes over b.OnPress.
func elasticButton(b ui.Element) {
	if buttonPresses[b] != nil {
		return
	}
	bp := &buttonPress{elasticPose: elasticPose{swell: buttonSwell, swellMax: buttonSwellMax, pullMax: buttonPullMax}}
	bp.attach(b)
	buttonPresses[b] = bp
	ui.OnCleanup(func() { delete(buttonPresses, b) })
	b.ObserveInput(func(e ui.InputEvent) {
		if e.Kind == ui.InputPointerDown {
			bp.finger = e.Pointer == ui.PointerTouch
		}
	})
	// OnPointer cannot be taken off again, and would keep a finger from scrolling the page by a round button for good.
	b.DragAxis(s.Horizontal)
	b.OnPress(bp.press)
}

func (bp *buttonPress) press(down bool) {
	if !down {
		if bp.down {
			bp.release()
		}
		return
	}
	if bp.pins > 0 || kitPrefs().ReduceMotion {
		return
	}
	bp.down, bp.at = true, bp.c.Now()
	bp.seq++
	bp.lift.Set(1)
	if !bp.hears && !bp.finger {
		// An element with OnPointer is pressed at once as a finger lands to scroll, so add it only for a mouse or pen.
		bp.hears = true
		bp.el.OnPointer(func(e ui.PointerEvent) {
			if bp.down && e.Kind == ui.PointerMove && e.Pointer != ui.PointerTouch {
				bp.pull(e.Window)
			}
		})
	}
}

// hover follows the pointer over the button. The material reports it, as callers set their own OnHover.
func (bp *buttonPress) hover(over bool) {
	if bp.over == over {
		return
	}
	bp.over = over
	// A press and its short rise after a click settle by themselves.
	if !bp.down && bp.c.Now().Sub(bp.at) >= buttonTapRise {
		bp.settle()
	}
}

// settle returns the button to rest, which is a little swollen under the pointer.
func (bp *buttonPress) settle() {
	bp.elasticPose.settle()
	if bp.over && !bp.finger && bp.pins == 0 && !kitPrefs().ReduceMotion {
		bp.lift.Set(buttonHover)
	}
}

func (bp *buttonPress) release() {
	bp.down = false
	bp.x.Set(0)
	bp.y.Set(0)
	left := buttonTapRise - bp.c.Now().Sub(bp.at)
	if left <= 0 {
		bp.settle()
		return
	}
	seq := bp.seq
	bp.c.After(left, func() {
		if bp.seq == seq {
			bp.settle()
		}
	})
}

// pinButton holds b at rest until the returned function runs.
func pinButton(b ui.Element) func() {
	bp := buttonPresses[b]
	if bp == nil {
		return func() {}
	}
	bp.pins++
	bp.seq++
	bp.down = false
	bp.lift.Jump(0)
	bp.x.Jump(0)
	bp.y.Jump(0)
	return func() {
		bp.pins--
		if bp.over {
			bp.c.Post(func() {
				if bp.pins == 0 && !bp.down && bp.el.Valid() {
					bp.settle()
				}
			})
		}
	}
}
