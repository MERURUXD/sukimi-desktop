package home

import "slices"

// Span 是模块在宽窗口两列时占半宽还是整宽，由模块自己定，不给用户调。
type Span int

const (
	Half Span = iota
	Full
)

// Layout 是用户排的模块顺序和藏起来的模块，存在本机配置里。
type Layout struct {
	Order  []string `json:"order,omitempty"`
	Hidden []string `json:"hidden,omitempty"`
}

// Normalize 让坏值、旧值也排得出：不认识的、重复的 id 去掉，缺的放回默认位置，
// 接在默认顺序里排它前面、又已经在的那个后面，前面都没有就放最前。后加的模块（如这一周）
// 这样在存过顺序的人那里也出现在该在的地方，而不是补到最后（网页版 normalizeHomeOrder 把它们放最前）。
// def 是默认布局：Order 是全部模块的默认顺序，Hidden 是默认藏起的。默认藏起的模块只要存下的顺序里还没有它
// （没存过、上一版还没有它、刚恢复默认），就一并藏起；用户加回过的已在顺序里，不再藏。
func Normalize(l Layout, def Layout) Layout {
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
	return Layout{Order: order, Hidden: hidden}
}

// Pack 把要显示的模块按顺序排成一行行：一列时一个一行；两列时整宽的独占一行，
// 半宽的放进最早还空着一格的那行（CSS 网格的 row dense），后面的半宽能补前面的空位。
func Pack(ids []string, span func(string) Span, cols int) [][]string {
	var rows [][]string
	for _, id := range ids {
		if cols >= 2 && span(id) == Half {
			if i := slices.IndexFunc(rows, func(r []string) bool { return len(r) == 1 && span(r[0]) == Half }); i >= 0 {
				rows[i] = append(rows[i], id)
				continue
			}
		}
		rows = append(rows, []string{id})
	}
	return rows
}

// 编辑首页的几步都从 Normalize 之后的布局算起，存回去时顺序一律是没藏的在前、藏起的在后（同设计稿），
// 藏起的之间按藏起的先后。

// Visible 是没藏起来的模块，按顺序。
func (l Layout) Visible() []string {
	var out []string
	for _, id := range l.Order {
		if !slices.Contains(l.Hidden, id) {
			out = append(out, id)
		}
	}
	return out
}

func stored(visible, hidden []string) Layout {
	return Layout{Order: slices.Concat(visible, hidden), Hidden: hidden}
}

// Move 把 id 和没藏起来的里前一个（d < 0）或后一个（d > 0）对调；已经在头上、尾上，或藏着、不认识的不动。
func Move(l Layout, def Layout, id string, d int) Layout {
	l = Normalize(l, def)
	v := l.Visible()
	i := slices.Index(v, id)
	j := i + 1
	if d < 0 {
		j = i - 1
	}
	if i >= 0 && j >= 0 && j < len(v) {
		v[i], v[j] = v[j], v[i]
	}
	return stored(v, l.Hidden)
}

// Hide 藏起 id，排在藏起来的最后。
func Hide(l Layout, def Layout, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Order, id) || slices.Contains(l.Hidden, id) {
		return stored(l.Visible(), l.Hidden)
	}
	return stored(slices.DeleteFunc(l.Visible(), func(x string) bool { return x == id }), append(l.Hidden, id))
}

// Restore 把藏起来的 id 加回来，接在没藏的最后：加回的那块出现在页面最底下，就在点它的地方上面，
// 不会跳回中间某处让人找（同设计稿）。
func Restore(l Layout, def Layout, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Hidden, id) {
		return stored(l.Visible(), l.Hidden)
	}
	hidden := slices.DeleteFunc(slices.Clone(l.Hidden), func(x string) bool { return x == id })
	return stored(append(l.Visible(), id), hidden)
}
