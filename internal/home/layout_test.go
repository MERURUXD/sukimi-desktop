package home

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestLayoutEdits(t *testing.T) {
	def := Default{Order: []string{"a", "b", "c", "d"}}
	cases := []struct {
		name string
		got  Layout
		want Layout
	}{
		{"往后挪", Move(Layout{}, def, "a", 1), Layout{Order: []string{"b", "a", "c", "d"}}},
		{"往前挪", Move(Layout{}, def, "c", -1), Layout{Order: []string{"a", "c", "b", "d"}}},
		{"头一个不能往前", Move(Layout{}, def, "a", -1), Layout{Order: []string{"a", "b", "c", "d"}}},
		{"最后一个不能往后", Move(Layout{}, def, "d", 1), Layout{Order: []string{"a", "b", "c", "d"}}},
		// With a hidden flag but no saved order, b does not occupy a slot. Swap a and c and save b after them.
		{"跳过藏着的", Move(Layout{Hidden: []string{"b"}}, def, "a", 1),
			Layout{Order: []string{"c", "a", "d", "b"}, Hidden: []string{"b"}}},
		{"藏着的不动", Move(Layout{Hidden: []string{"b"}}, def, "b", 1),
			Layout{Order: []string{"a", "c", "d", "b"}, Hidden: []string{"b"}}},
		{"拖到指定位置", MoveTo(Layout{}, def, "d", 1), Layout{Order: []string{"a", "d", "b", "c"}}},
		{"拖出界夹到头", MoveTo(Layout{}, def, "b", -3), Layout{Order: []string{"b", "a", "c", "d"}}},
		{"藏起排到最后", Hide(Layout{Hidden: []string{"d"}}, def, "a"),
			Layout{Order: []string{"b", "c", "d", "a"}, Hidden: []string{"d", "a"}}},
		{"不认识的不藏", Hide(Layout{}, def, "x"), Layout{Order: []string{"a", "b", "c", "d"}}},
		{"加回接在没藏的最后", Restore(Layout{Hidden: []string{"a", "c"}}, def, "a"),
			Layout{Order: []string{"b", "d", "a", "c"}, Hidden: []string{"c"}}},
		{"没藏的不用加回", Restore(Layout{Order: []string{"b", "a", "c", "d"}}, def, "a"),
			Layout{Order: []string{"b", "a", "c", "d"}}},
		{"挪动保留宽度和样式", Move(Layout{Size: map[string]Span{"a": Full}, Style: map[string]string{"a": "ticket"}}, def, "a", 1),
			Layout{Order: []string{"b", "a", "c", "d"}, Size: map[string]Span{"a": Full}, Style: map[string]string{"a": "ticket"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: got %+v; want %+v", c.name, c.got, c.want)
		}
	}
}

func TestLayoutSpan(t *testing.T) {
	def := Default{Order: []string{"a", "b"}, Span: map[string]Span{"a": Full}}
	l := SetSpan(Layout{}, def, "a", Half)
	if l.SpanOf(def, "a") != Half || l.SpanOf(def, "b") != Half {
		t.Fatalf("Layout after setting half width: %+v", l)
	}
	if back := SetSpan(l, def, "a", Full); back.Size != nil {
		t.Errorf("Restoring the default width should remove the saved override: %+v", back.Size)
	}
	if x := SetSpan(Layout{}, def, "x", Full); x.Size != nil {
		t.Errorf("Width should not be recorded for an unknown module: %+v", x.Size)
	}
	// The old config has no width field. A newly added Continue Reading module goes first according to its default predecessor.
	old := Normalize(Layout{Order: []string{"b"}}, Default{Order: []string{"continue", "b"}})
	if !reflect.DeepEqual(old.Order, []string{"continue", "b"}) {
		t.Errorf("Old config with new modules added: %v", old.Order)
	}
	b, err := json.Marshal(SetStyle(l, def, "a", "ticket"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"order":["a","b"],"size":{"a":"half"},"style":{"a":"ticket"}}`; string(b) != want {
		t.Errorf("Saved %s, want %s", b, want)
	}
	var round Layout
	if err := json.Unmarshal(b, &round); err != nil || round.Size["a"] != Half || round.Style["a"] != "ticket" {
		t.Errorf("Loaded %+v %v", round, err)
	}
}

func TestPlace(t *testing.T) {
	span := map[string]Span{"F": Full, "G": Full}
	of := func(id string) Span { return span[id] }
	at := func(cells []Cell) map[string][3]float32 {
		m := map[string][3]float32{}
		for _, c := range cells {
			m[c.ID] = [3]float32{c.X, c.Y, c.W}
		}
		return m
	}
	const row = CardH + CardGap
	// At the default 1100 window width, content is 816 wide and half-width cards are 398.
	cells, h := Place([]string{"F", "a", "b", "c", "G", "d"}, of, 816)
	want := map[string][3]float32{
		"F": {0, 0, 816}, "a": {0, row, 398}, "b": {418, row, 398},
		"c": {0, 2 * row, 398}, // The next full-width card starts a new row, leaving the right slot empty.
		"G": {0, 3 * row, 816}, "d": {0, 4 * row, 398},
	}
	if got := at(cells); !reflect.DeepEqual(got, want) {
		t.Errorf("Layout at width 816 is %v, want %v", got, want)
	}
	if h != 5*row-CardGap {
		t.Errorf("Grid height: %v", h)
	}
	// At the 860 minimum window width, the 576 content width yields a 278 half slot, below 380. Each card occupies a full row.
	cells, h = Place([]string{"a", "b"}, of, 576)
	if got := at(cells); !reflect.DeepEqual(got, map[string][3]float32{"a": {0, 0, 576}, "b": {0, row, 576}}) {
		t.Errorf("Layout at width 576: %v", got)
	}
	if h != 2*row-CardGap {
		t.Errorf("Grid height: %v", h)
	}
	if HalfW(1156) != 568 || HalfW(780) != 380 || HalfW(779) != 779 {
		t.Errorf("Half width: %v %v %v", HalfW(1156), HalfW(780), HalfW(779))
	}
	if _, h := Place(nil, of, 816); h != 0 {
		t.Errorf("Grid height with no cards: %v", h)
	}
}
