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
		t.Fatalf("clicking Continue Reading did not open the widget editor; visible text: %q", h.tt.Texts())
	}
	label := zh.HomeStyleRegularName()
	desc := homeStyleDescription(locales.In("zh-Hans"), contStyles[0].id)
	if !h.tt.HasExactText(label) || h.tt.HasExactText(desc) {
		t.Errorf("the preview makes a second line of explanation below the style name unnecessary: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed(joinDot(label, desc)); !ok {
		t.Error("style description was not retained for screen readers")
	}

	h.click(zh.HomeNextStyle())
	h.settle()
	if got := h.a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("unexpected style after advancing: %q", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Style["continue"] != "ticket" {
		t.Errorf("style was not saved to the file: %+v", b.Home)
	}
	if !h.tt.HasText(zh.HomeStyleTicketName()) {
		t.Errorf("switching styles did not change the name to the ticket style: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyLeft)
	h.settle()
	if got := h.a.cfg.Home.Style; got != nil {
		t.Errorf("pressing Left to return to the default style kept the saved style %v", got)
	}

	h.click(zh.HomeWidthHalf())
	h.settle()
	if h.a.homeSpan("continue") != home.Half {
		t.Errorf("unexpected value after selecting half width: %v", h.a.homeSpan("continue"))
	}
	h.click(zh.HomeWidthFull())
	h.settle()
	if h.a.homeSpan("continue") != home.Full || h.a.cfg.Home.Size != nil {
		t.Errorf("unexpected value after returning to full width: %+v", h.a.cfg.Home)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.sheetOpen() {
		t.Error("Esc did not close the panel")
	}
	if !h.a.homePage.editing {
		t.Error("closing the panel with Esc also exited edit mode")
	}
}

// 平时右键也能打开；没有样式可选的模块菜单里没有这一项。完成和点外面都能关。
func TestHomeSheetFromMenuAndClosing(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) })
	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	if !h.sheetOpen() {
		t.Fatal("the Edit Widget action in the context menu did not open the panel")
	}
	h.click(zh.HomeFinishWidget())
	h.settle()
	if h.sheetOpen() {
		t.Fatal("clicking Done did not close the panel")
	}
	if h.a.homePage.editing {
		t.Error("closing a panel opened outside edit mode entered edit mode")
	}

	x, y := h.cardCenter(zh.HomeModuleWeek())
	h.tt.RightClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if _, ok := h.tt.AccessNamed(zh.HomeEditWidget()); ok {
		t.Error("This Week has no style choices, so its menu should not offer Edit Widget")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()

	h.rowMenu(zh.HomeModuleContinue(), zh.HomeEditWidget())
	h.settle()
	h.tt.ClickAt(ui.Point{X: 4, Y: 4})
	h.settle()
	if h.sheetOpen() {
		t.Error("clicking outside the panel did not close it")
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
		t.Error("dragging the card opened the widget editor")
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
			t.Errorf("%q at %v (found %v) extends past the 860×480 window", label, r, ok)
		}
	}
}

// 配置里存了不认识的样式（旧版本或手改的）就按默认画。
func TestHomeStyleUnknownFallsBack(t *testing.T) {
	h := homeEditHarness(t)
	h.a.cfg.Home.Style = map[string]string{"continue": "bogus"}
	if got := h.a.homeStyleOf("continue", contStyles); got != "" {
		t.Errorf("unknown style resolved to %q; want the default", got)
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
	// Shrink from homeEditHarness's tall 1280x3200 window to 1000x700 once the modal sheet is open.
	h.tt.Resize(1000, 700)
	h.settle()

	check := func(theme, state string) {
		t.Helper()
		img := h.tt.Image()
		luma := func(x, y float32) int {
			r, g, b, _ := img.At(int(x), int(y)).RGBA()
			return int((299*r + 587*g + 114*b) / 1000 >> 8)
		}
		for _, label := range []string{zh.HomeWidthHalf(), zh.HomeWidthFull()} {
			r, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("could not find %q", label)
			}
			// Inner top-left is the background fill; the first preview cell sits just left of center.
			back, mark := luma(r.X+8, r.Y+r.H/2), luma(r.X+r.W/2-12, r.Y+20)
			if d := max(back-mark, mark-back); d < 60 {
				t.Errorf("%s%s: %q preview differs from the background by only %d (background %d, preview %d)", theme, state, label, d, back, mark)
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
			t.Fatalf("%s: could not find the Continue Reading card", name)
		}
		onCard, ok := h.tt.Find(title)
		if !ok {
			t.Fatalf("%s: the card is missing %q", name, title)
		}
		h.tt.ClickAt(ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2})
		h.settle()
		if !h.sheetOpen() {
			t.Fatalf("%s: the widget editor did not open", name)
		}
		prev, _ := h.tt.Find(zh.HomePrevStyle())
		next, _ := h.tt.Find(zh.HomeNextStyle())
		got, _ := h.tt.Find(title)
		sc := homeSheetFit(win, card.W)
		pw, ph := card.W*sc, card.H*sc
		if room := next.X - (prev.X + prev.W); pw > room+0.5 {
			t.Errorf("%s: preview width is %.1f, but the arrows are only %.1f apart", name, pw, room)
		}
		left, top := (prev.X+prev.W+next.X)/2-pw/2, prev.Y+prev.H/2-ph/2
		want := ui.Rect{X: left + (onCard.X-card.X)*sc, Y: top + (onCard.Y-card.Y)*sc, W: onCard.W * sc, H: onCard.H * sc}
		if d := max(abs(got.X-want.X), abs(got.Y-want.Y), abs(got.W-want.W), abs(got.H-want.H)); d > 1 {
			t.Errorf("%s: %q is at %v in the preview; scaling the card position %v by %.3f and centering it should place it at %v", name, title, got, card, sc, want)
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
			t.Errorf("%s: the hovered Done button is %v; want %v, the accent softened toward the canvas", theme.name, got, [3]uint8{want.R, want.G, want.B})
		}
		h.tt.Hover(zh.HomeModuleContinue())
		h.settle()
	}
}
