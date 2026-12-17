package home

import "testing"

func TestDropAt(t *testing.T) {
	of := func(id string) Span {
		if id == "F" || id == "G" {
			return Full
		}
		return Half
	}
	// 816 宽：半宽 398，右格从 418 起，第二行从 364 起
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
		// F 插在 a、b 之间和插到最后都落在第二行，取靠前的
		{"整宽拖到第二行", []string{"F", "a", "b"}, "F", 408, 900, 1},
		{"一样近取靠前的", []string{"a", "b"}, "a", 408, 172, 0},
		{"不在列表里", []string{"a", "b"}, "x", 0, 0, -1},
	}
	for _, c := range cases {
		if got := DropAt(c.ids, c.id, of, 816, c.cx, c.cy); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	// 窄得半宽不能并排时一张一行，按纵向排
	if got := DropAt([]string{"a", "b", "c"}, "a", of, 600, 300, 2*(CardH+CardGap)+CardH/2); got != 2 {
		t.Errorf("Drop on row 3 in a narrow window: got %d", got)
	}
}

// 两个半宽后跟整宽：插在这对中间和插在它们后面，整宽卡的中心一样，按原位放回不能拆开这一对。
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
		// 半宽并排不下，两档一样宽：拖了也不变
		{700, 700, Full, Full},
		{700, 700, Half, Half},
	}
	for _, c := range cases {
		if got := SnapSpan(c.w, c.full, c.cur); got != c.want {
			t.Errorf("Width %v / %v (original %v) snapped to %v, want %v", c.w, c.full, c.cur, got, c.want)
		}
	}
}
