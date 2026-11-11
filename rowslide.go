package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 菜单、侧栏这类一列项里，高亮或选中的底色换一项时从上一项滑过去，而不是这边消失那边亮起。
// 底色是项里的一块绝对定位的底（压在项里的字和图标下面），同一组的底共用一个 Match：
// 换到另一项时新的那块从旧的位置、旧的颜色过来。没有上一块（刚打开、指针刚移进来）时就地出现。
var rowSlideAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}

// rowSlideMark 是一组底色的身份：group 用这一组自己的值（菜单的指针、侧栏的名字），两组不串。
type rowSlideMark struct{ group any }

// rowSlide 在当前这一项里铺一块 fill 色、圆角 r 的底，代替这一项的 Background。
// 在项的 Children 里调用；减少动画时直接换。
func rowSlide(c *ui.Context, group any, fill ui.Color, r float32) {
	b := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(-1).Radius(r).Background(fill)
	if !c.Preferences().ReduceMotion {
		b.Transition(ui.ElementTransition{Match: rowSlideMark{group}, Animation: &rowSlideAnim})
	}
}
