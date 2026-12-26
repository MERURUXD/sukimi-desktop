package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The title reaches the top long before the reading action does. Move the
// original list elements first, then let the pinned row take over before
// the virtual list can recycle the header. No animation clock on scroll.
const (
	detailDockStart = 24
	detailDockEnd   = 116
	detailReadEnd   = 240
	dockCoverW      = 27
	dockCoverH      = 36
)

func (d *detail) dockProgress() float32 {
	y := d.list.state().Y()
	if ui.Current().Preferences().ReduceMotion {
		return boolF(y > detailReadEnd)
	}
	return clamp01((y - detailDockStart) / (detailDockEnd - detailDockStart))
}

func (d *detail) dockExpansion() float32 {
	if ui.Current().Preferences().ReduceMotion {
		return d.dockProgress()
	}
	return clamp01((d.list.state().Y() - detailDockEnd) / (detailReadEnd - detailDockEnd))
}

func (a *app) dockHero(d *detail, el ui.Element, title bool) {
	docked := func() bool { return d.dockProgress() == 1 }
	el.AccessHidden(docked).IgnoreInput(docked).Style(
		style.When(docked, style.Opacity(0)),
		style.Origin(0, 0),
		ui.LivePose(func() style.Transform {
			k := d.dockProgress()
			if k == 0 || k == 1 {
				return style.Transform{}
			}
			b := el.LayoutBounds()
			x := float32(a.pageLeft() - 10 + barPad + barBtn + 10)
			y := float32(edge + barPad)
			scale := float32(dockCoverW) / float32(coverW)
			if title {
				x += dockCoverW + 10
				scale = float32(fontBody) / float32(fontPage)
				y = edge + (barH-b.H*scale)/2
			}
			// Hold the top edge on screen while the rest of the page scrolls.
			return style.Transform{X: (x - b.X) * k, Y: lerp(max(b.Y, y), y, k) - b.Y, Scale: lerp(1, scale, k)}
		}))
}

func (d *detail) returnCover() ui.Rect {
	if d.dockCover.Valid() {
		return d.dockCover.Bounds()
	}
	return d.heroEl.Bounds()
}

func (d *detail) dockGlassProgress() float32 {
	return clamp01(d.dockExpansion() * 2)
}

func (d *detail) dockReadProgress() float32 {
	return clamp01(d.dockExpansion()*2 - 1)
}
