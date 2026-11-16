package home

import "slices"

// Span 由模块自身决定，不提供给用户调整。
type Span int

const (
	Half Span = iota
	Full
)

type Layout struct {
	Order  []string `json:"order,omitempty"`
	Hidden []string `json:"hidden,omitempty"`
}

// Normalize 将缺失模块插入其默认前驱之后（与网页版 normalizeHomeOrder 放到最前不同），使新模块落回默认位置；
// def.Hidden 中尚未出现在 Order 里的模块（首次、旧配置或重置）会一并隐藏，用户曾恢复的不再隐藏。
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

// Pack 在两列时采用 CSS grid row-dense 方式填充半宽模块。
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

func (l Layout) Visible() []string {
	var out []string
	for _, id := range l.Order {
		if !slices.Contains(l.Hidden, id) {
			out = append(out, id)
		}
	}
	return out
}

// 保存布局时固定将可见模块排在前面、隐藏模块按隐藏顺序排在后面。
func stored(visible, hidden []string) Layout {
	return Layout{Order: slices.Concat(visible, hidden), Hidden: hidden}
}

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

func Hide(l Layout, def Layout, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Order, id) || slices.Contains(l.Hidden, id) {
		return stored(l.Visible(), l.Hidden)
	}
	return stored(slices.DeleteFunc(l.Visible(), func(x string) bool { return x == id }), append(l.Hidden, id))
}

// Restore 将恢复的模块放在可见列表末尾，使它紧邻操作位置上方出现，不跳回中间。
func Restore(l Layout, def Layout, id string) Layout {
	l = Normalize(l, def)
	if !slices.Contains(l.Hidden, id) {
		return stored(l.Visible(), l.Hidden)
	}
	hidden := slices.DeleteFunc(slices.Clone(l.Hidden), func(x string) bool { return x == id })
	return stored(append(l.Visible(), id), hidden)
}
