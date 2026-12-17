package app

import (
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (h *harness) sheetOpen() bool {
	_, ok := h.tt.AccessNamed(zh.HomeEditWidgetDialog(zh.HomeModuleContinue()))
	return ok
}

// 编辑模式里点一下继续阅读打开面板：左右翻样式、选大小都直接存进布局，Esc 关面板但不退出编辑。
func TestHomeSheetFlipsStyleAndSize(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if !h.sheetOpen() {
		t.Fatalf("点继续阅读没打开编辑小组件面板；界面文字 %q", h.tt.Texts())
	}
	label := zh.HomeStyleRegularName()
	desc := homeStyleDescription(locales.In("zh-Hans"), contStyles[0].id)
	if !h.tt.HasExactText(label) || h.tt.HasExactText(desc) {
		t.Errorf("已有预览，样式名不需要再跟一行说明：%q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed(joinDot(label, desc)); !ok {
		t.Error("读屏未保留样式说明")
	}

	h.click(zh.HomeNextStyle())
	h.settle()
	if got := h.a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("翻到下一个样式后是 %q", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Style["continue"] != "ticket" {
		t.Errorf("样式没存进文件：%+v", b.Home)
	}
	if !h.tt.HasText(zh.HomeStyleTicketName()) {
		t.Errorf("翻过去没换成票据的名字：%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyLeft)
	h.settle()
	if got := h.a.cfg.Home.Style; got != nil {
		t.Errorf("← 翻回常规后还存着样式 %v", got)
	}

	h.click(zh.HomeWidthHalf())
	h.settle()
	if h.a.homeSpan("continue") != home.Half {
		t.Errorf("选半宽后是 %v", h.a.homeSpan("continue"))
	}
	h.click(zh.HomeWidthFull())
	h.settle()
	if h.a.homeSpan("continue") != home.Full || h.a.cfg.Home.Size != nil {
		t.Errorf("选回整宽后 %+v", h.a.cfg.Home)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.sheetOpen() {
		t.Error("Esc 没关面板")
	}
	if !h.a.homePage.editing {
		t.Error("Esc 关面板时把编辑也退出了")
	}
}

// 平时右键也能打开；没有样式可选的模块菜单里没有这一项。完成和点外面都能关。
func TestHomeSheetFromMenuAndClosing(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) })
	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	if !h.sheetOpen() {
		t.Fatal("右键「编辑小组件…」没打开面板")
	}
	h.click(zh.HomeFinishWidget())
	h.settle()
	if h.sheetOpen() {
		t.Fatal("点完成没关面板")
	}
	if h.a.homePage.editing {
		t.Error("平时打开的面板关掉后进了编辑模式")
	}

	x, y := h.cardCenter(zh.HomeModuleWeek())
	h.tt.RightClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if _, ok := h.tt.AccessNamed(zh.HomeEditWidget()); ok {
		t.Error("这一周没有样式可选，菜单里不该有编辑小组件")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()

	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	h.tt.ClickAt(ui.Point{X: 4, Y: 4})
	h.settle()
	if h.sheetOpen() {
		t.Error("点面板外面没关")
	}
}

// 拖卡片换位不算点一下，不打开面板。
func TestHomeSheetNotOpenedByDrag(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.drag(x, y, x, y+400)
	h.tt.Release(ui.Point{X: x, Y: y + 400})
	h.settle()
	if h.sheetOpen() {
		t.Error("拖完卡片打开了编辑小组件面板")
	}
}

// 最小窗口里面板缩小预览，不伸出窗口，完成按钮点得到。
func TestHomeSheetFitsSmallWindow(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.tt.Resize(float32(860), float32(480))
	h.settle()
	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	for _, label := range []string{zh.HomeFinishWidget(), zh.HomeWidthFull(), zh.HomeNextStyle()} {
		r, ok := h.tt.Find(label)
		if !ok || r.Y < 0 || r.Y+r.H > 480 || r.X < 0 || r.X+r.W > 860 {
			t.Errorf("%q 在 %v（找到 %v），伸出了 860×480 的窗口", label, r, ok)
		}
	}
}

// 配置里存了不认识的样式（旧版本或手改的）就按默认画。
func TestHomeStyleUnknownFallsBack(t *testing.T) {
	h := homeEditHarness(t)
	h.a.cfg.Home.Style = map[string]string{"continue": "bogus"}
	if got := h.a.homeStyleOf("continue", contStyles); got != "" {
		t.Errorf("不认识的样式得到 %q，想要默认", got)
	}
}

// #160：选中的大小格要和面板一样可读。mygo 的 Selected 自带强调色底，会盖掉应用给的底色，
// 格子里的图和字（同为正文色）就糊成一块。
func TestHomeSheetPickedSizeReadable(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()

	luma := func(x, y float32) int {
		r, g, b, _ := h.tt.Image().At(int(x), int(y)).RGBA()
		return int((299*r + 587*g + 114*b) / 1000 >> 8)
	}
	check := func(theme, state string) {
		t.Helper()
		for _, label := range []string{zh.HomeWidthHalf(), zh.HomeWidthFull()} {
			r, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("找不到 %q", label)
			}
			// 左上角内侧是底色，示意图的第一格在中线偏左
			back, mark := luma(r.X+8, r.Y+r.H/2), luma(r.X+r.W/2-12, r.Y+20)
			if d := max(back-mark, mark-back); d < 60 {
				t.Errorf("%s%s：%q 的示意图和底色只差 %d（底 %d、图 %d）", theme, state, label, d, back, mark)
			}
		}
	}
	for _, theme := range []struct {
		name string
		t    *ui.Theme
	}{{"浅色", lightTheme}, {"深色", darkTheme}} {
		h.tt.SetDark(theme.t.Dark)
		h.settle()
		check(theme.name, "")
		for _, label := range []string{zh.HomeWidthHalf(), zh.HomeWidthFull()} {
			if err := h.tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			h.settle()
			check(theme.name, "悬浮")
		}
		if err := h.tt.Hover(zh.HomeFinishWidget()); err != nil {
			t.Fatal(err)
		}
	}
}

// 预览是首页上那张卡片整张等比缩小、居中放在两个箭头之间：卡片上的字在预览里的位置和大小
// 按同一比例换算。缩放原点曾被 Pose 复位成中心，卡片往右下偏、右边和底边被裁掉。
func TestHomeSheetPreviewShowsWholeCard(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	const title = "虚构作品 1"
	check := func(name string, win ui.Size) {
		t.Helper()
		h.tt.Resize(win.Width, win.Height)
		h.settle()
		card, ok := h.tt.Find(zh.HomeModuleContinue())
		if !ok {
			t.Fatalf("%s：找不到继续阅读卡片", name)
		}
		onCard, ok := h.tt.Find(title)
		if !ok {
			t.Fatalf("%s：卡片上没有 %q", name, title)
		}
		h.tt.ClickAt(ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2})
		h.settle()
		if !h.sheetOpen() {
			t.Fatalf("%s：没打开编辑小组件面板", name)
		}
		prev, _ := h.tt.Find(zh.HomePrevStyle())
		next, _ := h.tt.Find(zh.HomeNextStyle())
		got, _ := h.tt.Find(title)
		sc := homeSheetFit(win, card.W)
		pw, ph := card.W*sc, card.H*sc
		if room := next.X - (prev.X + prev.W); pw > room+0.5 {
			t.Errorf("%s：预览宽 %.1f，两个箭头之间只有 %.1f", name, pw, room)
		}
		left, top := (prev.X+prev.W+next.X)/2-pw/2, prev.Y+prev.H/2-ph/2
		want := ui.Rect{X: left + (onCard.X-card.X)*sc, Y: top + (onCard.Y-card.Y)*sc, W: onCard.W * sc, H: onCard.H * sc}
		if d := max(abs(got.X-want.X), abs(got.Y-want.Y), abs(got.W-want.W), abs(got.H-want.H)); d > 1 {
			t.Errorf("%s：预览里的 %q 在 %v，按卡片 %v 等比缩 %.3f 居中应在 %v", name, title, got, card, sc, want)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
	}
	check("整宽", ui.Size{Width: 1280, Height: 1600})
	check("整宽窄矮窗口", ui.Size{Width: 860, Height: 480})
	h.a.toggleHomeSpan("continue")
	check("半宽", ui.Size{Width: 1280, Height: 1600})
	check("半宽窄矮窗口", ui.Size{Width: 860, Height: 480})
}

// 「完成」用主题的强调色作底，悬停时要往画布色淡一点，不能变成一块黑：
// 主题令牌没解析就拿去混色，会被当成黑色。
func TestHomeSheetDoneHoverKeepsAccent(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	for _, theme := range []struct {
		name string
		t    *ui.Theme
	}{{"浅色", lightTheme}, {"深色", darkTheme}} {
		h.tt.SetDark(theme.t.Dark)
		h.settle()
		if err := h.tt.Hover(zh.HomeFinishWidget()); err != nil {
			t.Fatal(err)
		}
		h.settle()
		r, _ := h.tt.Find(zh.HomeFinishWidget())
		// 左侧留白处，避开文字和顶沿高光
		cr, cg, cb, _ := h.tt.Image().At(int(r.X+10), int(r.Y+r.H/2)).RGBA()
		want := primaryStateColor(theme.t.Resolve(mygostyle.Palette.Accent), kitTokensFor(theme.t, false).Canvas, 1, 0)
		got := [3]int{int(cr >> 8), int(cg >> 8), int(cb >> 8)}
		if d := max(abs(float32(got[0]-int(want.R))), abs(float32(got[1]-int(want.G))), abs(float32(got[2]-int(want.B)))); d > 12 {
			t.Errorf("%s：悬停的「完成」是 %v，想要强调色往画布淡一点的 %v", theme.name, got, [3]uint8{want.R, want.G, want.B})
		}
		h.tt.Hover(zh.HomeModuleContinue())
		h.settle()
	}
}
