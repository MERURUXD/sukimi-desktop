package home

import (
	"encoding"
	"slices"
)

// Span is a Home widget's width tier. Each widget has a default, and overrides made in Home edit mode are stored in Layout.Size.
type Span int

const (
	Half Span = iota
	Full
)

var (
	_ encoding.TextMarshaler   = Span(0)
	_ encoding.TextUnmarshaler = (*Span)(nil)
)

func (s Span) MarshalText() ([]byte, error) {
	if s == Full {
		return []byte("full"), nil
	}
	return []byte("half"), nil
}

func (s *Span) UnmarshalText(b []byte) error {
	*s = Half
	if string(b) == "full" {
		*s = Full
	}
	return nil
}

type Layout struct {
	Order  []string          `json:"order,omitempty"`
	Hidden []string          `json:"hidden,omitempty"`
	Size   map[string]Span   `json:"size,omitempty"`
	Style  map[string]string `json:"style,omitempty"`
}

// Default defines the factory layout: widget order, which widgets start hidden, and each widget's default width.
type Default struct {
	Order  []string
	Hidden []string
	Span   map[string]Span
}

// Normalize inserts missing widgets after their predecessors in the default order, unlike the web app's normalizeHomeOrder, which puts them first.
// Widgets in def.Hidden that are absent from Order (first run, older settings, or reset) start hidden; restored widgets aren't automatically hidden again.
// Keep widths and styles only for known widgets. Drop widths that match the defaults so saved settings won't override future defaults.
func Normalize(l Layout, def Default) Layout {
	ids := def.Order
	known := func(list []string) []string {
		var out []string
		for _, id := range list {
			if slices.Contains(ids, id) && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out
	}
	order := known(l.Order)
	hidden := known(l.Hidden)
	for _, id := range def.Hidden {
		if !slices.Contains(order, id) && !slices.Contains(hidden, id) {
			hidden = append(hidden, id)
		}
	}
	for i, id := range ids {
		if slices.Contains(order, id) {
			continue
		}
		at := 0
		for _, before := range slices.Backward(ids[:i]) {
			if j := slices.Index(order, before); j >= 0 {
				at = j + 1
				break
			}
		}
		order = slices.Insert(order, at, id)
	}
	out := Layout{Order: order, Hidden: hidden}
	for id, s := range l.Size {
		if slices.Contains(ids, id) && s != def.Span[id] {
			if out.Size == nil {
				out.Size = map[string]Span{}
			}
			out.Size[id] = s
		}
	}
	for id, s := range l.Style {
		if slices.Contains(ids, id) && s != "" {
			if out.Style == nil {
				out.Style = map[string]string{}
			}
			out.Style[id] = s
		}
	}
	return out
}

func (l Layout) Visible() []string {
	var out []string
	for _, id := range l.Order {
		if !slices.Contains(l.Hidden, id) {
			out = append(out, id)
		}
	}
	return out
}

// SpanOf assumes the layout has already been processed by Normalize.
func (l Layout) SpanOf(def Default, id string) Span {
	if s, ok := l.Size[id]; ok {
		return s
	}
	return def.Span[id]
}

// Save visible widgets first, then append the hidden list in its existing order.
func (l Layout) stored(visible, hidden []string) Layout {
	l.Order, l.Hidden = slices.Concat(visible, hidden), hidden
	return l
}

func Move(l Layout, def Default, id string, d int) Layout {
	l = Normalize(l, def)
	v := l.Visible()
	i := slices.Index(v, id)
	if i < 0 {
		return l.stored(v, l.Hidden)
	}
	return MoveTo(l, def, id, i+d)
}

// MoveTo moves a visible widget to index at in the visible list, clamping out-of-range indices to the nearest end.
func MoveTo(l Layout, def Default, id string, at int) Layout {
	l = Normalize(l, def)
	v := l.Visible()
	i := slices.Index(v, id)
	if i < 0 {
		return l.stored(v, l.Hidden)
	}
	v = slices.Delete(v, i, i+1)
	at = min(max(at, 0), len(v))
	return l.stored(slices.Insert(v, at, id), l.Hidden)
}

func Hide(l Layout, def Default, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Order, id) || slices.Contains(l.Hidden, id) {
		return l.stored(l.Visible(), l.Hidden)
	}
	return l.stored(slices.DeleteFunc(l.Visible(), func(x string) bool { return x == id }), append(l.Hidden, id))
}

// Restore appends a module to the visible list, like the Add Widget action.
func Restore(l Layout, def Default, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Hidden, id) {
		return l.stored(l.Visible(), l.Hidden)
	}
	hidden := slices.DeleteFunc(slices.Clone(l.Hidden), func(x string) bool { return x == id })
	return l.stored(append(l.Visible(), id), hidden)
}

func SetSpan(l Layout, def Default, id string, s Span) Layout {
	l = Normalize(l, def)
	if !slices.Contains(def.Order, id) {
		return l
	}
	size := map[string]Span{}
	for k, v := range l.Size {
		size[k] = v
	}
	size[id] = s
	l.Size = size
	return Normalize(l, def)
}

func SetStyle(l Layout, def Default, id, style string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(def.Order, id) {
		return l
	}
	m := map[string]string{}
	for k, v := range l.Style {
		m[k] = v
	}
	m[id] = style
	l.Style = m
	return Normalize(l, def)
}
