package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 详情页 Bangumi 评分块的动效：五颗星第一次出现时依次点亮，分布柱从底部长出；
// 之后分数或分布变了，都从当前位置平滑过渡，不重播进场。全部走 AnimateTo，
// ReduceMotion 时直接到位，只留柱子颜色的淡变。

const (
	starSize = 26
	// 星形笔画最左到 24 格视图框左缘约 2.3 格，星形左右对称
	starInset = starSize * 2.3 / 24
	// 箭头笔画右端在 24 格视图框的 15.9 格处
	chevronSize  = 14
	chevronInset = chevronSize * (24 - 15.9) / 24

	starPopFrom    = 0.55 // 点亮时实心星从这个比例弹到原大
	starEnterDelay = 120 * time.Millisecond
	starEnterStep  = 70 * time.Millisecond
	starMoveStep   = 45 * time.Millisecond

	distH          = 44
	distMinH       = 4
	distEnterDelay = 60 * time.Millisecond
	distEnterStep  = 28 * time.Millisecond
	distEnterSince = time.Second // 分布图出现后这段时间内才错开进场，之后数据变了一起动
)

var (
	starFillMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond}}
	starPopMotion  = webSpring(450*time.Millisecond, 0.4)
	distGrowMotion = webSpring(500*time.Millisecond, 0.12)
	distTintMotion = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}
)

type (
	starMotionKey struct{}
	starFreshKey  struct{}
	starFillKey   struct{}
	starPopKey    struct{}
	distBornKey   struct{}
	distFreshKey  struct{}
	distHeightKey struct{}
	distTintKey   struct{}
)

// starMotion 记在星星那一行上：shown 是上次画的分数，from 是最近一次变化前的分数（-1 表示还没变过）。
type starMotion struct{ shown, from int }

// delay 决定第 i 颗星等多久再动：进场从左到右依次点亮；改分时从原来那颗星往两边传开，
// 加分就往右一颗颗亮起，减分就从右往回一颗颗熄灭。
func (m *starMotion) delay(i int) time.Duration {
	if m.from < 0 {
		return starEnterDelay + time.Duration(i)*starEnterStep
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
func (m *starMotion) animate(c *ui.Context, star ui.Element, i int, fill float32) (float32, float32) {
	fresh := false
	ui.Local(star, starFreshKey{}, func() bool { fresh = true; return true })
	if fresh {
		star.Jump(starFillKey{}, 0)
		star.Jump(starPopKey{}, starPopFrom)
	}
	delay := m.delay(i)
	fa, pa := starFillMotion, starPopMotion
	fa.Delay, pa.Delay = delay, delay
	pop := float32(starPopFrom)
	if fill > 0 {
		pop = 1
	}
	return star.AnimateTo(starFillKey{}, fill, fa), star.AnimateTo(starPopKey{}, pop, pa)
}

// distBar 画分布图的第 i 根柱子：新出现时从 0 高度长出（进场窗口内从左到右错开），之后高度和颜色跟着数据过渡。
// 返回这一帧画出的高度。
func distBar(c *ui.Context, i int, h float32, tint ui.Color, entering bool) float32 {
	bar := ui.Box(c).Grow(1).Basis(0).Radius(4)
	fresh := false
	ui.Local(bar, distFreshKey{}, func() bool { fresh = true; return true })
	if fresh {
		bar.Jump(distHeightKey{}, 0)
	}
	grow := distGrowMotion
	if entering {
		grow.Delay = distEnterDelay + time.Duration(i)*distEnterStep
	}
	cur := max(0, bar.AnimateTo(distHeightKey{}, h, grow))
	bar.Height(cur).Background(bar.AnimateColor(distTintKey{}, tint, distTintMotion))
	return cur
}
