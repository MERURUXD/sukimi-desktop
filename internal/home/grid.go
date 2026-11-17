package home

// 小组件网格的尺寸：卡片一律等高，宽度跟窗口走（规则见 PLAN.md「小组件宽度」）。
const (
	CardH   = 344
	CardGap = 20
	HalfMin = 380
)

type Cell struct {
	ID      string
	X, Y, W float32
}

// HalfW 是 full 宽的内容区里半宽卡片的宽度；并排放不下（< HalfMin）时返回 full，半宽卡片各占一行。
func HalfW(full float32) float32 {
	if h := (full - CardGap) / 2; h >= HalfMin {
		return h
	}
	return full
}

// Place 按顺序排：整宽独占一行；半宽先占左格，下一张半宽补到右格；半宽后紧跟整宽时右格留空。
// 返回每张卡的位置和整个网格的高度。
func Place(ids []string, span func(string) Span, full float32) ([]Cell, float32) {
	half := HalfW(full)
	cells := make([]Cell, 0, len(ids))
	var y float32
	left := false // 当前行左格已有半宽卡片，右格空着
	for _, id := range ids {
		if span(id) == Half && half < full {
			if left {
				cells = append(cells, Cell{ID: id, X: half + CardGap, Y: y, W: half})
				left = false
				y += CardH + CardGap
				continue
			}
			cells = append(cells, Cell{ID: id, Y: y, W: half})
			left = true
			continue
		}
		if left {
			y += CardH + CardGap
			left = false
		}
		cells = append(cells, Cell{ID: id, Y: y, W: full})
		y += CardH + CardGap
	}
	if left {
		y += CardH + CardGap
	}
	if y > 0 {
		y -= CardGap
	}
	return cells, y
}
