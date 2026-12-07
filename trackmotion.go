package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 详情页 Bangumi 评分块的动效：五颗星第一次出现时依次点亮，分布柱从底部长出；
// 之后分数或分布变了，都从当前位置平滑过渡，不重播进场。指针停在星上时预览点到那半颗的分数，
// 按下时那颗星缩一下、松开弹回。全部走 AnimateTo，ReduceMotion 时直接到位，只留颜色和透明度的淡变。

const (
	starSize = 26
	starGap  = 2
	// 星形笔画最左到 24 格视图框左缘约 2.3 格，星形左右对称
	starInset = starSize * 2.3 / 24
	// 箭头笔画右端在 24 格视图框的 15.9 格处
	chevronSize  = 14
	chevronInset = chevronSize * (24 - 15.9) / 24

	starPopFrom    = 0.55 // 点亮时实心星从这个比例弹到原大
	starEnterDelay = 120 * time.Millisecond
	starEnterStep  = 70 * time.Millisecond
	starMoveStep   = 45 * time.Millisecond

	starPressScale     = 0.86
	starPreviewOpacity = 0.55

	distH          = 44
	distMinH       = 4
	distEnterDelay = 60 * time.Millisecond
	distEnterStep  = 28 * time.Millisecond
	distEnterSince = time.Second // 分布图出现后这段时间内才错开进场，之后数据变了一起动
)

var (
	starFillMotion    = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond}}
	starHoverMotion   = ui.Animation{Spring: ui.SpringOptions{Duration: 160 * time.Millisecond}}
	starPopMotion     = webSpring(450*time.Millisecond, 0.4)
	starPressMotion   = webSpring(300*time.Millisecond, 0.45)
	starPreviewMotion = ui.Animation{Duration: 120 * time.Millisecond, NonMotion: true}
	distGrowMotion    = webSpring(500*time.Millisecond, 0.12)
	distTintMotion    = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}
)

type (
	starMotionKey  struct{}
	starFreshKey   struct{}
	starFillKey    struct{}
	starPopKey     struct{}
	starPressKey   struct{}
	starPreviewKey struct{}
	distBornKey    struct{}
	distFreshKey   struct{}
	distHeightKey  struct{}
	distTintKey    struct{}
)

// starMotion 记在星星那一行上：shown 是上次画的分数（含悬停预览），from 是最近一次变化前的分数
// （-1 表示还没变过）；quick 表示这次变化来自悬停，跟手不错开；pressed 是按住的那半颗星的分数。
type starMotion struct {
	shown, from int
	quick       bool
	previewed   bool
	pressed     int
}

// target 返回这一帧要画的分数：指针停在星上时是预览的分数，否则是记录里的分数。
// 进出预览和预览中移动都跟手，只有没在预览时分数变了（存好或退回）才从原处依次传开。
func (m *starMotion) target(score, preview int) int {
	v := score
	if preview > 0 {
		v = preview
	}
	if v != m.shown {
		m.quick = preview > 0 || m.previewed
		m.from, m.shown = m.shown, v
	}
	m.previewed = preview > 0
	return v
}

// starHoverValue 把星星行里的横坐标换成那半颗星的分数（1–10），星间空隙算前一颗的右半。
func starHoverValue(x float32) int {
	step := float32(starSize + starGap)
	i := min(max(int(x/step), 0), 4)
	if x-float32(i)*step < starSize/2 {
		return i*2 + 1
	}
	return i*2 + 2
}

// starFillFor 返回分数 score 下第 i 颗星的填充比例：0、0.5 或 1。
func starFillFor(score, i int) float32 {
	switch {
	case score >= (i+1)*2:
		return 1
	case score == i*2+1:
		return 0.5
	}
	return 0
}

// delay 决定第 i 颗星等多久再动：进场从左到右依次点亮；改分时从原来那颗星往两边传开，
// 加分就往右一颗颗亮起，减分就从右往回一颗颗熄灭；悬停预览不等。
func (m *starMotion) delay(i int) time.Duration {
	if m.from < 0 {
		return starEnterDelay + time.Duration(i)*starEnterStep
	}
	if m.quick {
		return 0
	}
	pivot := (m.from - 1) / 2 // 原分数落在第几颗星上；0 分时为 -1，在第一颗星左边
	if m.from == 0 {
		pivot = -1
	}
	d := i - pivot
	if d < 0 {
		d = -d
	}
	return time.Duration(d) * starMoveStep
}

// animate 返回第 i 颗星当前的填充比例和实心星的缩放。新出现的星从空开始，填充和弹出走同一个延迟。
func (m *starMotion) animate(star ui.Element, i int, fill float32) (float32, float32) {
	fresh := false
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	ui.Local(star, starFreshKey{}, func() bool { fresh = true; return true })
	if fresh {
		star.Jump(starFillKey{}, 0)
		star.Jump(starPopKey{}, starPopFrom)
	}
	delay := m.delay(i)
	fa, pa := starFillMotion, starPopMotion
	if m.quick {
		fa = starHoverMotion
	}
	fa.Delay, pa.Delay = delay, delay
	pop := float32(starPopFrom)
	if fill > 0 {
		pop = 1
	}
	return star.AnimateTo(starFillKey{}, fill, fa), star.AnimateTo(starPopKey{}, pop, pa)
}

// distBar 画分布图的第 i 根柱子：新出现时从 0 高度长出（进场窗口内从左到右错开），之后高度和颜色跟着数据过渡。
// 返回这一帧画出的高度。
func distBar(i int, h float32, tint s.Color, entering bool) float32 {
	bar := ui.Box().Style(s.Grow(1), s.Basis(0), s.Radius(4))
	fresh := false
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	ui.Local(bar, distFreshKey{}, func() bool { fresh = true; return true })
	if fresh {
		// TODO(mygo 1.0): animations keyed on an element are gone: Jump, Velocity and Settled are methods of the *ui.Animated made once (see docs/ui/migration.md#animation)
		bar.Jump(distHeightKey{}, 0)
	}
	grow := distGrowMotion
	if entering {
		grow.Delay = distEnterDelay + time.Duration(i)*distEnterStep
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	cur := max(0, bar.AnimateTo(distHeightKey{}, h, grow))
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): animations keyed on an element are gone: ui.AnimateColorTo(func() style.Color { … }, a) or ui.NewAnimatedColor, made once (see docs/ui/migration.md#animation)
	bar.Height(cur).Background(bar.AnimateColor(distTintKey{}, tint, distTintMotion))
	return cur
}
