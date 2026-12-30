package app

import (
	_ "embed"
	"image"
	"strconv"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	xdraw "golang.org/x/image/draw"
)

// Cover badges are glass over a picture the app already has. Reading the backdrop would split the GPU pass at every badge
// of a scrolling grid (see onFlat), so their shader samples a small blurred copy of the cover instead.

//go:embed coverglass.kage
var coverGlassSource string

var (
	coverGlassShader = shader.MustCompile(coverGlassSource)
	coverGlassValues = sync.Pool{New: func() any { return coverGlassShader.NewValues() }}
	coverGlassCover  = coverGlassShader.Uniform("Cover")
	coverGlassOrigin = coverGlassShader.Uniform("Origin")
	coverGlassMix    = coverGlassShader.Uniform("Mix")
	coverGlassSolid  = coverGlassShader.Uniform("Solid")
)

// The badge keeps one dark look in both themes, as the cover under it does not follow the theme either.
var (
	coverBadgeSolid = style.RGB(44, 44, 48)
	coverBadgeInk   = style.Hex("#ffffff")
)

const (
	coverBadgeH     = 22
	coverBadgeInset = 8
	coverFrostW     = 24 // One pixel is about 7 DIP of a tile, so the copy needs only a light blur of its own.
)

// coverFrost makes the blurred copy of a cover. Call it off the UI thread.
func coverFrost(img image.Image) *ui.Bitmap {
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	w := coverFrostW
	h := min(max(1, (w*b.Dy()+b.Dx()/2)/b.Dx()), 4*coverFrostW)
	out, tmp := image.NewRGBA(image.Rect(0, 0, w, h)), image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, b, xdraw.Src, nil)
	// Two passes of a 1-2-1 kernel each way, about one pixel of deviation.
	for range 2 {
		blur121(tmp, out, 1, 0)
		blur121(out, tmp, 0, 1)
	}
	return ui.NewBitmap(out)
}

func blur121(dst, src *image.RGBA, dx, dy int) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	for y := range h {
		for x := range w {
			a := src.PixOffset(max(x-dx, 0), max(y-dy, 0))
			m := src.PixOffset(x, y)
			b := src.PixOffset(min(x+dx, w-1), min(y+dy, h-1))
			for i := range 4 {
				dst.Pix[m+i] = uint8((int(src.Pix[a+i]) + 2*int(src.Pix[m+i]) + int(src.Pix[b+i]) + 2) / 4)
			}
		}
	}
}

// badgeGlass is the material of one badge. right and bottom tell which edges of the cover it is inset from.
type badgeGlass struct {
	cover         ui.Element
	frost         *ui.Bitmap
	mix           *ui.Animated
	right, bottom bool
}

func (g *badgeGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	prefs := kitPainterPrefs(p)
	size := g.cover.LayoutBounds()
	mix := clamp01(g.mix.Peek())
	if g.frost == nil || mix <= 0 || size.W <= 0 || size.H <= 0 || glassStyleNow == glassFrost || glassStyleNow == glassSolid ||
		prefs.HighContrast || prefs.ReduceTransparency || !p.Accelerated() && !glassShaderOnCPU {
		p.FillRadii(box, radii, coverBadgeSolid)
		if prefs.HighContrast {
			p.Border(box, coverBadgeInk, 1, radii[0])
		}
		return
	}
	// Take the place from the insets: the cover's own position moves with scrolling, lifting and flights.
	x, y := float32(coverBadgeInset), float32(coverBadgeInset)
	if g.right {
		x = size.W - box.W - coverBadgeInset
	}
	if g.bottom {
		y = size.H - box.H - coverBadgeInset
	}
	v := coverGlassValues.Get().(*shader.Values)
	s := coverBadgeSolid
	v.Vec2(coverGlassCover, size.W, size.H).Vec2(coverGlassOrigin, x, y).Float(coverGlassMix, mix).
		Vec4(coverGlassSolid, float32(s.R)/255, float32(s.G)/255, float32(s.B)/255, 1)
	coverGlassShader.Draw(p, box, shader.Options{Values: v, Images: [4]*ui.Bitmap{g.frost}})
	coverGlassValues.Put(v)
}

// badgeCover is what the badges on one cover share. frost returns nil while the glass must not show the picture.
type badgeCover struct {
	el    ui.Element
	frost func() *ui.Bitmap
}

// badgesOn gives m's badges the cover drawn in el. show reports a hover that reveals a blurred cover, as for coverArtGrid.
func (a *app) badgesOn(el ui.Element, m *manga, show func() bool) badgeCover {
	return badgeCover{el, live(func() *ui.Bitmap {
		u := a.covers[m.image]
		if u == nil {
			return nil
		}
		if s := a.nsfwCoverState(m); s == nsfwCoverPending || s == nsfwCoverBlur && (show == nil || !show()) {
			return nil // The copy is sharper than the blurred cover.
		}
		return u.frost
	})}
}

// face places b in a corner of the cover and makes it glass.
func (bc badgeCover) face(b ui.Element, right, bottom bool) ui.Element {
	b.Style(style.Position(style.Absolute), style.Align(style.Center), style.Justify(style.Center), style.TextColor(coverBadgeInk))
	if right {
		b.Style(style.Right(coverBadgeInset))
	} else {
		b.Style(style.Left(coverBadgeInset))
	}
	if bottom {
		b.Style(style.Bottom(coverBadgeInset))
	} else {
		b.Style(style.Top(coverBadgeInset))
	}
	g := &badgeGlass{cover: bc.el, frost: ui.Untrack(bc.frost), right: right, bottom: bottom}
	g.mix = ui.NewAnimated(float32(b2i(g.frost != nil)), ui.Animation{Duration: coverFadeIn, Ease: ui.EaseOut})
	b.Material(g)
	ui.Watch(bc.frost, func(f, _ *ui.Bitmap) {
		if f == nil || kitPrefs().ReduceMotion {
			g.mix.Jump(float32(b2i(f != nil)))
		} else {
			g.mix.Set(1)
		}
		g.frost = f
		b.Repaint()
	})
	size := bc.el.Size()
	ui.Effect(func() {
		size.Get()
		g.mix.Get()
		b.Repaint()
	})
	return b
}

// mark is the text badge at the cover's top left. A nonempty tip adds a tooltip.
func (bc badgeCover) mark(text, tip string, icon *ui.SVG) ui.Element {
	badge := bc.face(ui.Row().Style(style.Height(coverBadgeH), style.Padding(0, 8), style.Gap(4), style.Radius(coverBadgeH/2)), false, false)
	if tip != "" {
		badge.Tooltip(tip)
	}
	badge.Children(func() {
		ui.Icon(icon).Style(style.Width(11), style.Height(11))
		ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(coverBadgeInk))
	})
	return badge
}

// count is a number at the cover's top left. Screen readers get it from the label of the row or card.
func (bc badgeCover) count(text string) ui.Element {
	return bc.face(ui.Row().AccessHidden(true).IgnoreInput(true).Style(style.Height(coverBadgeH), style.Padding(0, 8), style.Radius(coverBadgeH/2)), false, false).Children(func() {
		ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.TextColor(coverBadgeInk))
	})
}

// state is a single state icon capsule at the cover's bottom left with a localized label and tooltip.
func (bc badgeCover) state(label string, icon *ui.SVG) ui.Element {
	return bc.face(ui.Row().Style(style.Height(coverBadgeH), style.Padding(0, 5), style.Radius(coverBadgeH/2)), false, true).Children(func() {
		ui.Box().Label(label).Tooltip(label).Children(func() {
			ui.Icon(icon).Style(style.Width(12), style.Height(12))
		})
	})
}

// states is the capsule at the cover's bottom left that gathers a library tile's states. It is absent while there are none.
func (bc badgeCover) states(m locales.Messages, fav, downloaded func() bool, sources int) {
	ui.Show(func() bool { return fav() || downloaded() || sources > 1 }, func() {
		lone := func() bool { return sources <= 1 && fav() != downloaded() }
		bc.face(ui.Row().Style(
			style.Height(coverBadgeH), style.Padding(0, 8), style.Gap(6), style.Radius(coverBadgeH/2),
			style.When(lone, style.Padding(0, 5)), // A single icon makes a circle.
		), false, true).Children(func() {
			icon := func(label string, icon *ui.SVG) {
				ui.Box().Label(label).Tooltip(label).Children(func() { ui.Icon(icon).Style(style.Width(12), style.Height(12)) })
			}
			ui.Show(fav, func() { icon(m.LibraryFavoriteBadge(), iconFavorite) })
			ui.Show(downloaded, func() { icon(m.LibraryDownloadedBadge(), iconDownloaded) })
			if sources > 1 {
				label := m.LibraryWorkSources(sources)
				ui.Row().Label(label).Tooltip(label).Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					ui.Icon(iconVersions).Style(style.Width(12), style.Height(12))
					// The label already includes the count; do not announce the number a second time.
					ui.Text(strconv.Itoa(sources)).AccessHidden(true).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(coverBadgeInk))
				})
			}
		})
	})
}
