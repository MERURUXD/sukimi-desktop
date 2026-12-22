package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// opsAt counts the last frame's fills and rounded clips that cover r. Ops keep their place before a lift moves them by a few units.
func opsAt(tt *ui.Tester, r ui.Rect) (fills, clips int) {
	const opFill, opPushClip = 0, 4
	ops := reflect.ValueOf(tt).Elem().FieldByName("h").Elem().FieldByName("last").Elem().FieldByName("Ops")
	near := func(op reflect.Value, name string, want float32) bool {
		d := float32(op.FieldByName("Rect").FieldByName(name).Float()) - want
		return -4 < d && d < 4
	}
	for i := range ops.Len() {
		op := ops.Index(i)
		if !near(op, "X", r.X) || !near(op, "Y", r.Y) || !near(op, "W", r.W) || !near(op, "H", r.H) {
			continue
		}
		switch op.FieldByName("Kind").Uint() {
		case opFill:
			if op.FieldByName("Color").FieldByName("A").Uint() > 0 {
				fills++
			}
		case opPushClip:
			clips++
		}
	}
	return fills, clips
}

func alphaPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 30, 40))
	for y := range 40 {
		for x := range 30 {
			img.SetNRGBA(x, y, color.NRGBA{200, 40, 40, 128})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A wall of covers fills most of the window, so a settled cover must not also paint a placeholder under itself or clip itself.
func TestSettledCoversPaintOnce(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("covers", h.coversLoaded)
	settle := func() {
		for range 4 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
	}
	settle()
	m := h.a.visible[0]
	h.until("shelves", func() bool { return h.a.nsfwCoverState(m) == nsfwCoverClear })
	settle()
	check := func(state string, fills, clips int) {
		t.Helper()
		if f, c := opsAt(h.tt, h.a.coverMoves.tiles[m.id].Bounds()); f != fills || c != clips {
			t.Errorf("%s: cover has %d fills and %d clips under it, want %d and %d", state, f, c, fills, clips)
		}
	}
	check("settled", 0, 0)

	h.tt.MoveTo(h.a.coverMoves.tiles[m.id].Bounds().Center())
	settle()
	check("lifted", 0, 1)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	settle()
	check("at rest again", 0, 0)

	c, err := makeCover(alphaPNG(t), 120)
	if err != nil {
		t.Fatal(err)
	}
	h.a.replaceCover(m, c.bmp, c.size)
	h.a.noteOpaque(c)
	touch()
	settle()
	check("translucent", 1, 1)
}
