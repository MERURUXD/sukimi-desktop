package main

import (
	"regexp"
	"strconv"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 全应用统一的载入指示：Kubai Line 的 loader（八根刻线依次点亮）。
// 刻线的几何与逐根透明度都取自 lineicon 的 loader 数据与 variable 动效，这里直接用 Painter 描边，
// 不逐帧光栅化位图：载入态常常同屏多枚、持续很久。直接用 ui.Spinner 由 conventions_test 拦下。

// spinnerTick 是 loader 的一根刻线，坐标在 24×24 网格上。
type spinnerTick struct {
	key            string
	x0, y0, x1, y1 float32
}

var (
	spinnerOnce   sync.Once
	spinnerTicks  []spinnerTick
	spinnerMotion *lineicon.Motion
	spinnerNum    = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

// spinnerStill 是减少动画时定格的时刻：落在追逐中段，刻线深浅错落，仍读得出方向。
const spinnerStill = 600

func loadSpinner() {
	spinnerOnce.Do(func() {
		ic := lineicon.MustGet("loader")
		for _, l := range ic.SnapshotFor(lineicon.DefaultStroke).O {
			n := spinnerNum.FindAllString(l.D, -1)
			if len(n) != 4 {
				panic("spinner: loader 刻线不是单段直线：" + l.D)
			}
			var v [4]float32
			for i, s := range n {
				f, _ := strconv.ParseFloat(s, 32)
				v[i] = float32(f)
			}
			spinnerTicks = append(spinnerTicks, spinnerTick{l.Key, v[0], v[1], v[2], v[3]})
		}
		spinnerMotion = lineicon.NewMotion(ic, lineicon.DefaultStroke, lineicon.VariantOutline)
	})
}

// spinner 画一枚载入指示，默认与正文同高、取主题次要文字色；尺寸、边距与读屏名称照常链式设置。
func spinner() ui.Element {
	return spinnerColored(style.Color{})
}

// spinnerColored 同 spinner，但按 col 着色（如按钮实底上的载入）；零值取次要文字色。
func spinnerColored(col style.Color) ui.Element {
	c := ui.Current()
	loadSpinner()
	if col.A == 0 {
		col = ui.Untrack(c.Theme).TextMuted
	}
	size := ui.Untrack(c.Theme).FontSize * 1.25
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Role(ui.RoleProgress).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		// 减少动态效果可以在指示已经画出来之后才打开，按这一帧的偏好定格。
		reduce := kitPainterPrefs(p).ReduceMotion
		var poses map[string]lineicon.Pose
		if reduce {
			poses = spinnerMotion.Evaluate(spinnerStill, false)
		} else {
			poses = spinnerMotion.Evaluate(float64(p.Now().UnixMilli()), false)
			p.AnimationFrameRate(30)
		}
		k := r.W / 24
		for _, t := range spinnerTicks {
			a := float32(1)
			if pose, ok := poses[t.key]; ok && pose.A != nil {
				a = float32(*pose.A)
			}
			var path ui.Path
			path.MoveTo(r.X+t.x0*k, r.Y+t.y0*k).LineTo(r.X+t.x1*k, r.Y+t.y1*k)
			p.StrokePath(&path, lineicon.DefaultStroke*k, col.Alpha(a))
		}
	})
}
