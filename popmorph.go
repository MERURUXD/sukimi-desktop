package main

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// popSource 描述弹出变形的起点按钮外观：
// glass 为真时表示触发按钮本身是玻璃按钮，tint 为其选中染灰（如过滤/语言角标选中态）；
// glass 为假时表示触发按钮是普通/裸按钮（如阅读器顶栏图标或添加按钮），tint 为按钮底色。
type popSource struct {
	glass bool
	slide bool
	tint  s.Color
	glyph func()
}

type popParentState struct {
	closing bool
	reveal  float32
	blur    float32
	zoom    float32
	dx, dy  float32
	cardCX  float32
	cardCY  float32
}

var popMorphStack []popParentState

func runPopBody(st popParentState, body func()) {
	popMorphStack = append(popMorphStack, st)
	defer func() {
		popMorphStack = popMorphStack[:len(popMorphStack)-1]
	}()
	body()
}

// popMorph 统一接管弹出面板的玻璃表面、水滴融合形变、图标过渡、内容裁剪与外部关闭同步。
// panel 仅负责设置尺寸、AttachTo 定位、快捷键与无障碍标签。
func popMorph(anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, panel func(p ui.Element), body func()) {
	unported("popmorph.go:popMorph")
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

func centered(p ui.Point, w, h float32) ui.Rect {
	return ui.Rect{X: p.X - w/2, Y: p.Y - h/2, W: w, H: h}
}

// glyphRect 把按钮替身放到中心 p 处，但相对按钮的位移取整像素。
// 替身复刻按钮内容，文字按整像素落位；收起末尾水滴中心离按钮只差零点几像素时，
// 不取整的替身会落到相邻一行，交还按钮那一帧文字就会跳一像素。
func glyphRect(p ui.Point, anchor ui.Rect) ui.Rect {
	dx := float32(math.Round(float64(p.X - (anchor.X + anchor.W/2))))
	dy := float32(math.Round(float64(p.Y - (anchor.Y + anchor.H/2))))
	return ui.Rect{X: anchor.X + dx, Y: anchor.Y + dy, W: anchor.W, H: anchor.H}
}
