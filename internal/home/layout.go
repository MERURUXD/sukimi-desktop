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

// Normalize 让坏值、旧值也排得出：不认识的、重复的 id 去掉，缺的按默认顺序补在后面，
// 不至于丢模块（网页版 normalizeHomeOrder）。ids 是全部模块的默认顺序。
func Normalize(l Layout, ids []string) Layout {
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
	for _, id := range ids {
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	return Layout{Order: order, Hidden: known(l.Hidden)}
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
