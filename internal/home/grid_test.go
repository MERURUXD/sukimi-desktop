package home

import "testing"

func TestDropAt(t *testing.T) {
	of := func(id string) Span {
		if id == "F" || id == "G" {
			return Full
		}
		return Half
	}
	// At width 816, half-width cards are 398 wide, the right slot starts at 418, and the second row starts at 364.
	cases := []struct {
		name   string
		ids    []string
		id     string
		cx, cy float32
		want   int
	}{
		{"拖到最前", []string{"F", "a", "b"}, "a", 199, 172, 0},
		{"原地不动", []string{"F", "a", "b"}, "a", 199, 536, 1},
		{"拖到右格", []string{"F", "a", "b"}, "a", 617, 536, 2},
		{"补进整宽前留空的右格", []string{"a", "F", "b"}, "b", 617, 172, 1},
		// Inserting F between a and b or at the end lands in the second row. Choose the earlier position.
		{"整宽拖到第二行", []string{"F", "a", "b"}, "F", 408, 900, 1},
		{"一样近取靠前的", []string{"a", "b"}, "a", 408, 172, 0},
		{"不在列表里", []string{"a", "b"}, "x", 0, 0, -1},
	}
	for _, c := range cases {
		if got := DropAt(c.ids, c.id, of, 816, c.cx, c.cy); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	// When two half-width cards cannot fit side by side, stack one card per row.
	if got := DropAt([]string{"a", "b", "c"}, "a", of, 600, 300, 2*(CardH+CardGap)+CardH/2); got != 2 {
		t.Errorf("Drop on row 3 in a narrow window: got %d", got)
	}
}

// With two half-width cards followed by a full-width card, the two insertion choices give the same full-width center. Returning it to its original spot must not split the pair.
func TestDropAtTieKeepsHalfPair(t *testing.T) {
	span := func(id string) Span {
		if id == "F" {
			return Full
		}
		return Half
	}
	ids := []string{"a", "b", "F"}
	cells, _ := Place(ids, span, 816)
	f := cells[2]
	if got := DropAt(ids, "F", span, 816, f.X+f.W/2, f.Y+CardH/2); got != 2 {
		t.Errorf("A full-width card dropped in place landed at %d, want 2 (unchanged)", got)
	}
}

func TestSnapSpan(t *testing.T) {
	cases := []struct {
		w, full float32
		cur     Span
		want    Span
	}{
		{600, 816, Full, Half},
		{610, 816, Half, Full},
		{816, 816, Half, Full},
		{398, 816, Full, Half},
		// If half-width cards cannot sit side by side, both sizes render at the same width and dragging does not change it.
		{700, 700, Full, Full},
		{700, 700, Half, Half},
	}
	for _, c := range cases {
		if got := SnapSpan(c.w, c.full, c.cur); got != c.want {
			t.Errorf("Width %v / %v (original %v) snapped to %v, want %v", c.w, c.full, c.cur, got, c.want)
		}
	}
}
