package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 统一的 Kubai Line 动态图标绘制器：
// - 静止态直接走 p.Icon / p.Image，复用 MyGo 纹理图集，零额外开销，与原生 ui.Icon 逐像素一致；
// - 触发动效（悬停、选中切换、聚焦或手动重播）后在 Draw 回调中通过 p.AnimationFrame() 驱动，
//   动画期间不触发布局与视图树重建；每帧按当前设备像素倍率光栅化到复用的 *ui.Bitmap（零纹理泄漏）；
// - 播放完毕自动释放临时位图并精准回落静止态；开启 ReduceMotion 时立刻停止并归位。

type iconAnimKey struct{}

type iconAnimState struct {
	init    bool
	hovered bool
	active  bool
	playSeq uint64

	running  bool
	stopping bool
	startAt  time.Time
	stopAtMS float64

	// 仅在动画播放期间持有，结束后置 nil 释放。
	bmp *ui.Bitmap
}

// iconAnimOpts 配置动态图标的触发源、外观与参数。
type iconAnimOpts struct {
	Hovered  bool             // 宿主悬停态（由调用方直接传入 b.Hovered()，避免结构体持有 ui.Element）
	Active   bool             // 选中/激活态：从未激活切到激活时补播一次（如方向键切栏、菜单高亮）
	PlaySeq  uint64           // 外部主动重播序号（递增即触发重播，用于 Lab 一键演示与点击重播）
	Color    style.Color      // 图标墨色；零值时取当前主题 Text 色
	Bg       style.Color      // 双色/填充变体混色用的底色；零值时取当前主题 Canvas/Background 色
	Opacity  float32          // 额外透明度（0 表示 1.0）
	Disabled bool             // 禁用时不响应悬停动效
	Stroke   float64          // 线宽（0 表示默认 2.0）
	Variant  lineicon.Variant // 变体（空值跟随注册表默认变体）
}

// animIcon 在当前布局中画出一个带 Kubai Line 悬停动效的图标。
// 若传入的 *ui.SVG 未在 Kubai Line 注册表中登记，则平滑回退到普通 ui.Icon。
func animIcon(icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	panic(unported("iconmotion.go:animIcon"))
}

// animLineIcon 直接按 *lineicon.Icon、线宽与变体绘制动态图标（供 Lab 图标页自定义参数预览）。
func animLineIcon(ic *lineicon.Icon, size float32, stroke float64, variant lineicon.Variant, opts iconAnimOpts) ui.Element {
	panic(unported("iconmotion.go:animLineIcon"))
}
