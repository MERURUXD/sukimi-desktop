package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 侧栏图标的动效：指针移上去或选中时，各图标播一段贴合含义的短动作，播完回到原样。
// 图标按图层拆开（同一 24×24 画布），只让该动的部分动，比如指南针只转指针、时钟只拨指针。
// 静止时不带任何变换，和不加动效时逐像素相同。

const (
	navGlyphSize = 16 // 和 SidebarItem 自带图标一样大
	navGlyphGap  = 12
)

type navMove int

const (
	moveStill navMove = iota
	moveSpin          // 图层绕自身中心转 v 度
	moveSwing         // 图层绕 navMotion.pivot 转 v 度
	moveRise          // 图层上下移 v 个 DIP（负为上）
	moveDrop          // 下落淡出，再从上方落回：v 为位移，离原位越远越淡
)

type navLayer struct {
	svg  *ui.SVG // nil 为整个 whole
	move navMove
}

type navMotion struct {
	whole  *ui.SVG // 完整图标，静止时整张画，和自带图标一致（拆开的图层叠画时交叠处会略深）
	layers []navLayer
	frames []ui.Keyframe // 一次动作，首帧为 0；At 递增
	// turn 是一次动作转过的角度，末帧落在 turn 上；period 是图形旋转对称的周期，
	// 角度按它取模，转完一圈（或一个齿）就和原样重合，静止时变换归零。
	turn, period float32
	pivot        [2]float32 // moveSwing 的支点，占图标框的比例
	dropOff      float32    // moveDrop 的最远位移，用来算淡出
}

// 每层都是 whole 拆出来的一部分，叠起来和 whole 一致。
var (
	motionHome = &navMotion{
		whole:  lucide(`<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`),
		layers: []navLayer{{nil, moveRise}},
		// 轻跳两下
		frames: []ui.Keyframe{kf(0, 0, nil), kf(140, -2.5, ui.EaseOut), kf(280, 0, ui.EaseIn), kf(360, -0.8, ui.EaseOut), kf(440, 0, ui.EaseIn)},
	}
	motionLibrary = &navMotion{
		whole: lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/><path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`),
		layers: []navLayer{
			{lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/>`), moveStill},
			{lucide(`<path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`), moveSwing},
		},
		// 斜靠的那本绕书脚立起来一点，再靠回去
		pivot:  [2]float32{18.5 / 24, 20.5 / 24},
		frames: []ui.Keyframe{kf(0, 0, nil), kf(160, 12, ui.EaseOut), kf(320, -4, ui.EaseInOut), kf(440, 0, ui.EaseInOut)},
	}
	motionUpdates = &navMotion{
		whole:  lucide(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`),
		layers: []navLayer{{nil, moveSwing}},
		// 铃铛绕顶端摇几下，幅度渐小
		pivot:  [2]float32{0.5, 2.5 / 24},
		frames: []ui.Keyframe{kf(0, 0, nil), kf(100, 14, ui.EaseOut), kf(220, -10, ui.EaseInOut), kf(340, 6, ui.EaseInOut), kf(450, -3, ui.EaseInOut), kf(560, 0, ui.EaseInOut)},
	}
	motionHistory = &navMotion{
		whole: lucide(`<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/>`),
		layers: []navLayer{
			{lucide(`<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/>`), moveStill},
			{lucide(`<path d="M12 7v5l3 2"/>`), moveSpin},
		},
		// 指针逆时针拨回一圈
		turn: -360, period: 360,
		frames: []ui.Keyframe{kf(0, 0, nil), kf(650, -360, ui.EaseInOut)},
	}
	motionBrowse = &navMotion{
		whole: lucide(`<circle cx="12" cy="12" r="9"/><path d="m15.5 8.5-2 5-5 2 2-5z"/>`),
		layers: []navLayer{
			{lucide(`<circle cx="12" cy="12" r="9"/>`), moveStill},
			{lucide(`<path d="m15.5 8.5-2 5-5 2 2-5z"/>`), moveSpin},
		},
		// 指针晃几下找准方向
		period: 360,
		frames: []ui.Keyframe{kf(0, 0, nil), kf(200, 70, ui.EaseOut), kf(380, -30, ui.EaseInOut), kf(520, 12, ui.EaseInOut), kf(640, 0, ui.EaseInOut)},
	}
	motionDownloads = &navMotion{
		whole: lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`),
		layers: []navLayer{
			{lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/>`), moveDrop},
			{lucide(`<path d="M5 20h14"/>`), moveStill},
		},
		// 箭头落下去，再从上面落回原位
		dropOff: 4,
		frames:  []ui.Keyframe{kf(0, 0, nil), kf(160, 4, ui.EaseIn), kf(161, -4, nil), kf(380, 0, ui.EaseOut)},
	}
	// 齿轮六齿，转过两齿多一点再退回，按 60° 取模
	motionSettings = &navMotion{
		whole:  iconSettings,
		layers: []navLayer{{nil, moveSpin}},
		turn:   120, period: 60,
		frames: []ui.Keyframe{kf(0, 0, nil), kf(420, 135, ui.EaseOut), kf(600, 120, ui.EaseInOut)},
	}
)

func kf(ms int, v float32, ease ui.Easing) ui.Keyframe {
	return ui.Keyframe{At: time.Duration(ms) * time.Millisecond, Value: v, Ease: ease}
}

type navGlyphState struct {
	hovered, on bool
	run         uint64
}

type navGlyphKey struct{}
type navGlyphPlay struct{}

// navGlyph 在 SidebarItem 的 Children 里画动效图标，取代它自带的图标（建项时传 nil）。
// 图标绝对定位在 (x, y)，不占行内位置，所以项里的文字和角标不跟着动；
// on 为该项是否选中，focused 为侧栏是否有焦点，两者决定图标颜色，和自带图标一致。
func navGlyph(c *ui.Context, t *ui.Theme, item ui.Element, m *navMotion, x, y float32, on, focused bool) {
	st := ui.Local(item, navGlyphKey{}, func() navGlyphState { return navGlyphState{hovered: item.Hovered(), on: on} })
	box := ui.Box(c.Key("nav-glyph")).Absolute().Left(x).Top(y).Size(navGlyphSize, navGlyphSize)
	hovered := item.Hovered()
	// 指针移上去就播；选中（含方向键换栏）时只在没在播时补一次，免得点击接着悬停再播一遍
	if !c.Preferences().ReduceMotion && (hovered && !st.hovered || on && !st.on && (st.run == 0 || box.Settled(navGlyphPlay{}))) {
		st.run++
	}
	st.hovered, st.on = hovered, on
	v := float32(0)
	if st.run > 0 {
		v = box.Keyframes(navGlyphPlay{}, m.sequence(st.run), ui.KeyframeOptions{Run: st.run})
	}
	col := navGlyphColor(c, t, on && focused)
	box.Children(func() {
		if m.still(v) {
			ui.Icon(c, m.whole).Absolute().Left(0).Top(0).Size(navGlyphSize, navGlyphSize).TextColor(col)
			return
		}
		for _, l := range m.layers {
			svg := l.svg
			if svg == nil {
				svg = m.whole
			}
			ic := ui.Icon(c, svg).Absolute().Left(0).Top(0).Size(navGlyphSize, navGlyphSize).TextColor(col)
			m.pose(ic, l.move, v)
		}
	})
}

// sequence 是第 run 次的关键帧：会转圈的动作每次从上一次的终点接着转，
// 所以连播时不会因停在终点而原地不动。
func (m *navMotion) sequence(run uint64) []ui.Keyframe {
	base := m.turn * float32(run-1)
	f := make([]ui.Keyframe, len(m.frames))
	for i, k := range m.frames {
		f[i] = ui.Keyframe{At: k.At, Value: base + k.Value, Ease: k.Ease}
	}
	return f
}

// angle 把动作值按旋转周期取模，转满一圈（或一个齿）记为 0。
func (m *navMotion) angle(v float32) float32 {
	if m.period > 0 {
		v = float32(math.Mod(float64(v), float64(m.period)))
	}
	return v
}

// still 报告动作值是否落在原样上：此时整张画 whole，不加任何变换，静止态落在整像素上。
func (m *navMotion) still(v float32) bool { return m.angle(v) == 0 }

// pose 按动作值摆好图层。
func (m *navMotion) pose(ic ui.Element, move navMove, v float32) {
	v = m.angle(v)
	switch move {
	case moveSpin:
		ic.Rotate(v)
	case moveSwing:
		ic.TransformOrigin(m.pivot[0], m.pivot[1]).Transform(ui.Rotation(v))
	case moveRise:
		ic.Translate(0, v)
	case moveDrop:
		ic.Translate(0, v).Opacity(max(0, 1-abs32(v)/m.dropOff))
	}
}

func abs32(v float32) float32 { return float32(math.Abs(float64(v))) }

// navGlyphColor 照 mygo SidebarItem 自带图标取色：选中且侧栏有焦点时用 AccentText，
// 否则用强调色，窗口不在前台时淡成 InactiveAccent（主题没设时照 mygo 的算法推出来）。
func navGlyphColor(c *ui.Context, t *ui.Theme, chosenFocused bool) ui.Color {
	if chosenFocused {
		return t.AccentText
	}
	if t.InactiveAccent == t.Accent || c.WindowActive() {
		return t.Accent
	}
	if t.InactiveAccent != ui.Transparent {
		return t.InactiveAccent
	}
	far := ui.RGB(0, 0, 0)
	if l := 0.2126*float32(t.AccentText.R) + 0.7152*float32(t.AccentText.G) + 0.0722*float32(t.AccentText.B) + 0.5; uint8(l) <= 127 {
		far = ui.RGB(255, 255, 255)
	}
	return t.AccentText.Mix(far, 0.55)
}
