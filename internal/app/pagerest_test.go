package app

import (
	"bytes"
	"go/ast"
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// restView shows one reader layout twice, with filters and without, inside a box that can be scaled as an animation around the
// reader would. Both views take the same input, so equal pixels mean that the filtered one skipped its filters.
type restView struct {
	t               *testing.T
	a, ref          *app
	tt, plain       *ui.Tester
	scale, refScale *ui.Signal[float32]
}

var restAt = ui.Point{X: 32, Y: 32}

func newRestView(t *testing.T, layout string) *restView {
	t.Helper()
	fullEnhance(t)
	w := map[string]int{"double": 4, "stitched": 4, "half": 16}[layout]
	if w == 0 {
		w = 8
	}
	lines := func(w int) *ui.Bitmap {
		img := image.NewRGBA(image.Rect(0, 0, w, 8))
		for y := range 8 {
			for x := range w {
				img.SetRGBA(x, y, color.RGBA{R: uint8(y%2) * 255, G: uint8(x%2) * 90, A: 255})
			}
		}
		return ui.NewBitmap(img)
	}
	page1, joined := lines(w), lines(8)
	view := func(mode string) (*app, *ui.Tester, *ui.Signal[float32]) {
		cfg := &config{ReaderEnhance: mode, ReaderSharpen: mode != enhanceOff, ReaderOffset: "off", ReaderSplit: layout == "half", ReaderStitch: layout == "stitched"}
		r := &reader{cfg: cfg, mode: "ltr", twoUp: layout == "double" || layout == "stitched", zoom: 1, stripWidth: 100, viewW: 64, viewH: 64,
			path: []step{{d: &detail{m: &manga{id: 1}}}}, pull: ui.NewSignal(float32(0))}
		for i := range 6 {
			r.pages = append(r.pages, page{num: i, total: 7, image: page1, upscaled: page1, aspect: float32(w) / 8, orig: float32(w) / 8})
		}
		if layout == "stitched" {
			r.seams, r.stitched = map[seamKey]seam.Result{}, map[stitchKey]*stitchedEntry{}
			for i := 0; i < 6; i += 2 {
				r.seams[seamKey{num: i}] = seam.Result{Match: true}
				r.stitched[stitchKey{num1: i, num2: i + 1}] = &stitchedEntry{image: joined, upscaled: joined, aspect: 1, w: 8, h: 8, seamFrac: 0.5}
			}
		}
		if layout == "strip" {
			r.mode = "strip"
		}
		a := &app{cfg: cfg, reader: r}
		scale := ui.NewSignal(float32(1))
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(64), style.Height(64), style.Origin(0.5, 0.5), style.Dynamic(func() style.Attr {
				return style.Pose(style.Transform{Scale: scale.Get()})
			})).Children(func() {
				if layout == "strip" {
					a.stripView()
				} else {
					a.pagedView(func() bool { return false })
				}
			})
		}, 64, 64)
		t.Cleanup(tt.Close)
		return a, tt, scale
	}
	v := &restView{t: t}
	v.a, v.tt, v.scale = view(enhanceAI)
	v.ref, v.plain, v.refScale = view(enhanceOff)
	if layout == "stitched" && v.a.reader.readyStitched(v.a.reader.spread()) == nil {
		t.Fatal("The spread is not stitched")
	}
	return v
}

func (v *restView) both(fn func(a *app, tt *ui.Tester)) {
	fn(v.a, v.tt)
	fn(v.ref, v.plain)
}

type restFrame struct {
	page, plain *image.RGBA
}

func (v *restView) snapshot() restFrame {
	return restFrame{v.tt.Image(), v.plain.Image()}
}

func (f restFrame) filtered() bool {
	return !bytes.Equal(f.page.Pix, f.plain.Pix)
}

func (v *restView) settle(when string) restFrame {
	v.t.Helper()
	v.both(func(_ *app, tt *ui.Tester) { tt.Advance(zoomGlideTime + swipeSettle); tt.Advance(2 * restDelay) })
	frame := v.snapshot()
	if !frame.filtered() {
		v.t.Fatalf("%s: the pages at rest are not filtered", when)
	}
	return frame
}

// Every way the pages move, in every layout. A new gesture or animation of the reader belongs in this table.
func TestMovingPagesAreNotFiltered(t *testing.T) {
	scroll := func(tt *ui.Tester, phase ui.ScrollPhase, dx, dy float32) {
		tt.SendScroll(restAt, ui.ScrollEvent{DX: dx, DY: dy, Precise: true, Phase: phase})
	}
	magnify := func(a *app, tt *ui.Tester) { tt.Pinch(restAt, 1.2) }
	type motion struct {
		name  string
		strip bool // It exists in the strip, too, or only there.
		paged bool
		// late motions show in the first frame that moves the pages; the filters stop from the next one.
		late   bool
		before func(a *app, tt *ui.Tester)
		step   func(v *restView, a *app, tt *ui.Tester, i int)
	}
	motions := []motion{
		{name: "pinch", paged: true, step: func(_ *restView, _ *app, tt *ui.Tester, _ int) { tt.Pinch(restAt, 1.05) }},
		{name: "wheel zoom", paged: true, step: func(_ *restView, _ *app, tt *ui.Tester, i int) {
			tt.SendScroll(restAt, ui.ScrollEvent{Mods: zoomMods(), DY: []float32{-1, -1, 1, -1}[i%4]})
		}},
		{name: "double click", paged: true, step: func(_ *restView, a *app, tt *ui.Tester, i int) {
			if i == 0 {
				act(func() { a.toggleZoom(32, 32, testerNow(tt)) })()
			}
			tt.Advance(20 * time.Millisecond)
		}},
		{name: "trackpad pan", paged: true, before: magnify, step: func(_ *restView, _ *app, tt *ui.Tester, i int) {
			if i == 0 {
				scroll(tt, ui.ScrollBegan, 0, 0)
			}
			scroll(tt, ui.ScrollMoved, 0.2, 0.3)
		}},
		{name: "wheel pan", paged: true, before: magnify, step: func(_ *restView, _ *app, tt *ui.Tester, _ int) { tt.Wheel(restAt, 0, 0.3, true, 0) }},
		{name: "drag", paged: true, before: magnify, step: func(_ *restView, _ *app, tt *ui.Tester, i int) {
			if i == 0 {
				tt.Press(restAt, 0)
			}
			tt.MoveTo(ui.Point{X: 32, Y: 31 - 0.5*float32(i)})
		}},
		{name: "swipe", paged: true, step: func(_ *restView, _ *app, tt *ui.Tester, i int) {
			if i == 0 {
				scroll(tt, ui.ScrollBegan, 0, 0)
				scroll(tt, ui.ScrollMoved, 9, 0)
			}
			scroll(tt, ui.ScrollMoved, 1.5, 0)
		}},
		{name: "resize", paged: true, strip: true, late: true, step: func(_ *restView, a *app, tt *ui.Tester, _ int) {
			act(func() { a.reader.viewW, a.reader.viewH = a.reader.viewW-1, a.reader.viewH-1 })()
			tt.Frame()
		}},
		{name: "strip scroll", strip: true, late: true, step: func(_ *restView, _ *app, tt *ui.Tester, _ int) { tt.Wheel(restAt, 0, 1.3, true, 0) }},
		{name: "strip width", strip: true, late: true, step: func(_ *restView, a *app, tt *ui.Tester, _ int) {
			act(func() { a.reader.stripWidth -= 2 })()
			tt.Frame()
		}},
		// Nothing in the reader knows of this one.
		{name: "animation around the reader", paged: true, strip: true, late: true, step: func(v *restView, _ *app, tt *ui.Tester, i int) {
			s := v.scale
			if tt == v.plain {
				s = v.refScale
			}
			s.Set(1 - 0.03*float32(i+1))
			tt.Frame()
		}},
	}
	for _, layout := range []string{"single", "double", "half", "stitched", "strip"} {
		for _, m := range motions {
			if layout == "strip" && !m.strip || layout != "strip" && !m.paged {
				continue
			}
			t.Run(layout+"/"+m.name, func(t *testing.T) {
				v := newRestView(t, layout)
				start := v.settle("opened")
				if m.before != nil {
					v.both(m.before)
					start = v.settle("prepared")
				}
				layers := v.tt.Stats().Layers
				var last restFrame
				for i := range 6 {
					v.both(func(a *app, tt *ui.Tester) { m.step(v, a, tt, i) })
					if m.late && i == 0 {
						layers = v.tt.Stats().Layers
						continue
					}
					last = v.snapshot()
					if last.filtered() {
						t.Fatalf("Step %d was filtered", i)
					}
				}
				if bytes.Equal(start.plain.Pix, last.plain.Pix) {
					t.Fatal("The pages did not move")
				}
				if n := v.tt.Stats().Layers - layers; n != 0 {
					t.Errorf("Moving rendered %d layers", n)
				}
				v.settle("stopped")
			})
		}
	}
}

// Menus and panels do not move the pages, so they must leave the filtered pages as they are.
func TestOverlaysReuseFilteredPages(t *testing.T) {
	for _, layout := range []string{"single", "double", "half", "stitched"} {
		t.Run(layout, func(t *testing.T) {
			v := newRestView(t, layout)
			before := v.settle("opened").page
			layers := v.tt.Stats().Layers
			if layers == 0 {
				t.Fatal("The resting pages are not kept in layers")
			}
			r := v.a.reader
			for _, o := range []struct {
				name        string
				open, close func()
			}{
				{"page menu", func() { v.a.menu = &popMenu{key: pageMenuKey{page: r.key(r.pages[0]), one: true}} }, func() { v.a.menu = nil }},
				{"settings", func() { r.pop = popSettings }, func() { r.pop = popNone }},
			} {
				act(o.open)()
				v.tt.Frame()
				act(o.close)()
				v.tt.Frame()
				if n := v.tt.Stats().Layers - layers; n != 0 {
					t.Errorf("%s rendered %d layers", o.name, n)
				}
				if !bytes.Equal(v.tt.Image().Pix, before.Pix) {
					t.Errorf("%s changed the pages", o.name)
				}
			}
		})
	}
}

// Turning a page is not a movement: the new page is sharp in its first frame.
func TestTurnedPageIsFilteredAtOnce(t *testing.T) {
	v := newRestView(t, "single")
	v.settle("opened")
	v.both(func(a *app, tt *ui.Tester) {
		act(func() { a.reader.index = 1 })()
		tt.Frame()
	})
	if !v.snapshot().filtered() {
		t.Error("The new page waited for its filters")
	}
	v.both(func(_ *app, tt *ui.Tester) { tt.Frame() })
	if !v.snapshot().filtered() {
		t.Error("The new page lost its filters")
	}
}

// The filters cost several milliseconds of the GPU each time a page is drawn. filterArt alone turns them on, only for pages at rest;
// a page drawn around it would bring back the stutter that TestMovingPagesAreNotFiltered cannot see.
func TestPageFiltersGoThroughRest(t *testing.T) {
	filters := []string{"lanczosShader", "casEffectShader", "enhanceCASEffect", "paintEnhancedImage"}
	fields := []string{"enhanced", "sharp", "cached"}
	for _, cf := range appGoFiles(t, false) {
		if !hasAnyNeedle(cf.src, append(slices.Clone(filters), "pageArt")) {
			continue
		}
		fset, f := cf.parse(t)
		for _, decl := range f.Decls {
			fn := ""
			if fd, ok := decl.(*ast.FuncDecl); ok {
				fn = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Ident:
					if cf.name != "enhance.go" && slices.Contains(filters, n.Name) {
						t.Errorf("%s uses %s; draw pages with filterArt and drawPageArt", fset.Position(n.Pos()), n.Name)
					}
				case *ast.AssignStmt:
					for _, l := range n.Lhs {
						if s, ok := l.(*ast.SelectorExpr); ok && fn != "filterArt" && slices.Contains(fields, s.Sel.Name) && usesPageArt(cf.name) {
							t.Errorf("%s sets pageArt.%s; only filterArt decides it", fset.Position(s.Pos()), s.Sel.Name)
						}
					}
				case *ast.CompositeLit:
					if id, ok := n.Type.(*ast.Ident); ok && id.Name == "pageArt" {
						for _, e := range n.Elts {
							if kv, ok := e.(*ast.KeyValueExpr); ok && slices.Contains(fields, kv.Key.(*ast.Ident).Name) {
								t.Errorf("%s sets a filter of pageArt; only filterArt decides it", fset.Position(kv.Pos()))
							}
						}
					}
				}
				return true
			})
		}
	}
}

func usesPageArt(file string) bool {
	return file == "enhance.go" || file == "stitch.go" || file == "reader.go"
}
