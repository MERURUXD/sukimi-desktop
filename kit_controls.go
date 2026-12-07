package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// kitButtonVariant 定义全应用统一的按钮层级。
type kitButtonVariant uint8

const (
	btnGlass     kitButtonVariant = iota // 液态玻璃胶囊（默认主交互样式）
	btnPrimary                           // 高对比实底主操作（支持封面取色或单色强调）
	btnSecondary                         // 轻柔半透明填充，适合次要动作与表单内嵌
	btnGhost                             // 透明底，悬停浮现柔光胶囊（工具栏图标、轻动作）
	btnDanger                            // 语义危险操作（确认删除、断开等）
	btnLink                              // 行内文字操作，带克制悬停反馈
)

type kitButtonOpts struct {
	Variant   kitButtonVariant
	Size      kitSize
	Icon      *ui.SVG // 前置图标
	TrailIcon *ui.SVG // 后置图标（如展开箭头）
	On        bool    // 选中/激活态（液态玻璃加选中染灰，Secondary/Ghost 加选中底）
	Loading   bool    // 加载态：显示旋转指示器并自动禁用点击
	Disabled  bool
	Tooltip   string
	Label     string  // 无障碍标签，留空时默认取按钮可见文案
	Accent    s.Color // btnPrimary 自定义实底色（如封面取色）；零值取主题强调色
	OnAccent  s.Color // btnPrimary 自定义文字色；零值取主题反色
}

type (
	kitHoverKey struct{}
	kitPressKey struct{}
	kitCheckKey struct{}
)

func kitButton(text string, opts kitButtonOpts) ui.Element {
	panic(unported("kit_controls.go:kitButton"))
}

// primaryStateColor 让实底按钮悬停、按下时都往画布色靠：黑按钮提亮、白按钮压暗、封面色按钮变淡，
// 任何底色都看得出变化（往黑或往白混在单色强调色上会看不出来）。
func primaryStateColor(bg, canvas s.Color, hover, press float32) s.Color {
	return bg.Mix(canvas, 0.12*hover+0.10*press)
}

// primaryFace 是实底主按钮的整套状态外观：底色随悬停、按下往画布色靠，按下按 squeeze 微缩，浅色主题画顶沿高光。
func primaryFace(b ui.Element, tk uiTokens, reduceMotion bool, bg s.Color, radius, hover, press, squeeze float32) {
	unported("kit_controls.go:primaryFace")
}

// solidFace 让业务里手写的实底按钮（封面色「开始阅读」、面板的「完成」「应用」等）与 kitButton 主按钮反馈一致。
// 须在 Disabled 之后调用：禁用时 Hovered / Pressed 恒为假，只上底色。
func solidFace(b ui.Element, bg s.Color, radius float32) ui.Element {
	panic(unported("kit_controls.go:solidFace"))
}

// kitIconButton 是圆角对称的图标按钮，支持玻璃、幽灵、次级、实底四种材质，用于工具栏与行内操作。
func kitIconButton(label string, icon *ui.SVG, opts kitButtonOpts) ui.Element {
	panic(unported("kit_controls.go:kitIconButton"))
}

// kitInputOpts 配置统一胶囊文本输入框。
type kitInputOpts struct {
	Placeholder string
	Label       string
	Size        kitSize
	Width       float32
	Icon        *ui.SVG
	Unit        string
	Clearable   bool
	Search      bool    // 搜索框：放大镜图标、可清除、Esc 清空，清除按钮用「清除搜索」
	OnClear     func()  // 清除时另做的事（如撤销搜索结果）；留空则只清空文字
	Fill        s.Color // 静止底色；留空用 SurfaceSubtle（侧栏当前分区的搜索框用选中色）
	Invalid     bool
	Disabled    bool
	Password    bool
}

// kitTextInput 是全应用唯一的文本输入框：无描边的填充胶囊（与搜索框同形），悬停加深、聚焦提亮并描边。
// 与 32 高按钮同排（设置行、面板里的「保存」「取消」）用 sizeSM，工具栏搜索与独立字段用默认 36。
// 返回外框与输入元素：外框管尺寸与位置，输入元素管 Bind、OnSubmit、AutoFocus 等行为。
func kitTextInput(value *string, opts kitInputOpts) (row ui.Element, input ui.Element) {
	panic(unported("kit_controls.go:kitTextInput"))
}

// kitRadioRow 是全应用统一的单选行，支持 rowSlide 共享底色滑入与弹簧内点动效。
func kitRadioRow[T comparable](key string, group *T, value T, label, hint string, off bool) ui.Element {
	panic(unported("kit_controls.go:kitRadioRow"))
}

// kitCheckRow 是升级版勾选框行：6 DIP 柔和圆角方框（与 12 DIP 行圆角同心协调）、
// 弹簧勾选缩放入场、平滑悬停/按下柔光底，并保持与 checkRow 一致的调用语义。
func kitCheckRow(key, label, hint string, on, off bool, extra func()) ui.Element {
	panic(unported("kit_controls.go:kitCheckRow"))
}
