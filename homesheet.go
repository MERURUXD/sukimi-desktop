package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 编辑小组件面板：卡片按真实宽度排好再缩小当预览，左右翻样式、下面选大小，改动直接存进布局，
// 首页上的卡片跟着变。
const (
	homeSheetW        = 720
	homeSheetPad      = 20
	homeSheetGap      = 16
	homeSheetArrow    = 32
	homeSheetArrowGap = 12
	homeSheetSizeW    = 120
	homeSheetSizeH    = 64
	homeSheetSizeR    = 16
	homeSheetDotH     = 8
	homeSheetDotW     = 8
	homeSheetDotOn    = 20
	// 预览以外的高度：标题行、样式名和说明、圆点、大小两格，加上它们之间的间距
	homeSheetChrome   = ctrlH + 3*homeSheetGap + 64 + homeSheetSizeH + homeSheetPad + 24
	homeSheetMinScale = 0.3
)

type (
	homeSheetScale struct{}
	homeSheetWidth struct{}
)

func (p *homePage) openSheet(id string) {
	p.sheet, p.adding = id, false
	p.week.closeTray()
}

func (a *app) homeSheet(p *homePage) {
	unported("homesheet.go:app.homeSheet")
}

// 预览按卡片真实宽度 w 排版，整块缩放 s；不接指针，只看。
func (a *app) homeSheetPreview(p *homePage, m homeModule, w, s float32) {
	unported("homesheet.go:app.homeSheetPreview")
}

func (a *app) homeSheetArrow(key, label string, icon *ui.SVG, on bool, do func()) {
	unported("homesheet.go:app.homeSheetArrow")
}

func (a *app) homeSheetSize(m homeModule, span home.Span, label string, on bool) {
	unported("homesheet.go:app.homeSheetSize")
}
