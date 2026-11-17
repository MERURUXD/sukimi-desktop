package home

import (
	"math"
	"slices"
)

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

// DropAt 给拖着的卡片 id 找落点：把它试插到其余卡片的每个位置，按 Place 排好后
// 取它的格子中心离 (cx, cy) 最近的那个，返回在其余卡片里的插入位置（即 MoveTo 的 at）。
// 一样近时取离原位近的（半宽一对后跟整宽，插在这对中间和后面中心相同，原位放回不能拆开它们），
// 再一样取靠前的。id 不在 ids 里时返回 -1。
func DropAt(ids []string, id string, span func(string) Span, full, cx, cy float32) int {
	i := slices.Index(ids, id)
	if i < 0 {
		return -1
	}
	rest := slices.Delete(slices.Clone(ids), i, i+1)
	best, far := 0, float32(math.Inf(1))
	for at := range len(rest) + 1 {
		cells, _ := Place(slices.Insert(slices.Clone(rest), at, id), span, full)
		c := cells[at]
		dx, dy := c.X+c.W/2-cx, c.Y+CardH/2-cy
		d := dx*dx + dy*dy
		if d < far-0.5 || d <= far+0.5 && abs(at-i) < abs(best-i) {
			best, far = at, min(d, far)
		}
	}
	return best
}

// SnapSpan 是拖把手拖到宽 w 时松手会吸到的那档：过了半宽和整宽的中线就是整宽。
// 窗口窄得半宽不能并排时两档一样宽，保持 cur。
func SnapSpan(w, full float32, cur Span) Span {
	half := HalfW(full)
	if half >= full {
		return cur
	}
	if w > (half+full)/2 {
		return Full
	}
	return Half
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
