package home

import (
	"encoding"
	"slices"
)

// Span 是小组件的宽度档。每个模块有默认档，用户可在编辑首页里改，改过的存在 Layout.Size。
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

// Default 是模块的出厂设置：顺序、默认藏起的和各自的默认宽度。
type Default struct {
	Order  []string
	Hidden []string
	Span   map[string]Span
}

// Normalize 将缺失模块插入其默认前驱之后（与网页版 normalizeHomeOrder 放到最前不同），使新模块落回默认位置；
// def.Hidden 中尚未出现在 Order 里的模块（首次、旧配置或重置）会一并隐藏，用户曾恢复的不再隐藏。
// 宽度和样式只留认识的模块，宽度与默认相同的去掉，免得以后改默认值时旧配置把它钉住。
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

// SpanOf 只对 Normalize 过的布局有意义。
func (l Layout) SpanOf(def Default, id string) Span {
	if s, ok := l.Size[id]; ok {
		return s
	}
	return def.Span[id]
}

// 保存布局时固定将可见模块排在前面、隐藏模块按隐藏顺序排在后面。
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

// MoveTo 把可见模块挪到可见顺序里的第 at 位，越界的夹到两头。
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

// Restore 将恢复的模块放在可见列表末尾（同「添加小组件」加在最后）。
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
