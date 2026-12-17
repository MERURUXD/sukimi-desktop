package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/ui"
)

// 出错的姿态（书页合上、输入框描红）只留到用户改输入为止；再次提交又重新算。
// 开屏不抢焦点，书页从合拢开始；按 Tab 先到第一个输入框，书页这才展开。
func TestAuthOpensWithoutFocus(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Frame()
	if p := h.a.authBook.pose; p != bookIdle {
		t.Fatalf("开屏书页姿态 %v，应为合拢", p)
	}
	h.tt.Key(0, ui.KeyTab)
	h.until("Tab 到地址栏后书页展开", func() bool { return h.a.authBook.pose == bookFocus })
	typeKeys(h.tt, "abc")
	if h.a.server != "abc" {
		t.Fatalf("Tab 后输入落到 %q，应在地址栏", h.a.server)
	}
}

func TestAuthFailingClearsOnEdit(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// 首帧还量不到窗口高度：滚动区若按窗口算高，自动聚焦会把表单卷出窗口，按钮就点不到
	h.click(zh.AuthConnect())
	h.until("空地址的提示", func() bool { return h.a.authProblem != nil })
	if !h.a.authFailing() {
		t.Fatal("空地址提交后书页应摆出出错的姿态")
	}
	h.typeInto(zh.AuthServerAddress(), "abc")
	h.until("改了输入", func() bool { return !h.a.authFailing() })
	if h.a.authProblem == nil {
		t.Fatal("改输入不该清掉错误提示本身")
	}
	if h.a.server != "abc" {
		t.Fatalf("输入框里是 %q，应为 abc", h.a.server)
	}
	h.until("书页跟着收起出错的姿态", func() bool { return h.a.authBook.pose != bookFailed })
	h.a.server = ""
	h.click(zh.AuthConnect())
	h.until("再次提交后又是出错的姿态", h.a.authFailing)
}

// SUKIMI_AUTH_SHOTS 指定目录时，再截登录页（带右下角的语言菜单）、最窄窗口里的初始化页和宽窗口里的连接页。
func TestAuthLayoutShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_AUTH_SHOTS")
	if dir == "" {
		t.Skip("设置 SUKIMI_AUTH_SHOTS 输出截图")
	}
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.chosenLocale = func() string { return "" }
	h.a.shell.setLocale = func(string) {}
	h.a.dial = connect.NewDialer(t.TempDir())
	touch()
	save := func(name string) {
		h.tt.Advance(2 * time.Second)
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, "auth-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	h.tt.Resize(900, 600)
	h.a.screen = screenLogin
	touch()
	save("login")
	h.click(zh.SettingsPickerAria(zh.SettingsLanguage(), zh.SettingsLanguageSystem()))
	save("login-language")
	h.tt.Resize(860, 480)
	h.a.screen = screenSetup
	touch()
	save("setup-narrow")
	h.tt.Resize(1400, 900)
	h.a.screen = screenConnect
	touch()
	save("connect-wide")
}

// SUKIMI_AUTH_SHOTS 指定目录时，按静止、聚焦、连接中、失败四种姿态在浅色与深色下各截一张连接页（不透明画法）。
func TestAuthBookShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_AUTH_SHOTS")
	if dir == "" {
		t.Skip("设置 SUKIMI_AUTH_SHOTS 输出截图")
	}
	for _, dark := range []bool{false, true} {
		h := newHarness(t, "NONE", nil, "")
		h.a.dial = connect.NewDialer(t.TempDir()) // 正式运行有内置 Shiki 的数据目录，连接页才列出这一项
		touch()
		h.tt.Resize(900, 600)
		h.tt.SetDark(dark)
		h.tt.Advance(2 * time.Second)
		theme := map[bool]string{false: "light", true: "dark"}[dark]
		shot := func(name string) {
			h.tt.Advance(2 * time.Second)
			h.tt.Frame()
			f, err := os.Create(filepath.Join(dir, "auth-"+theme+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		h.tt.MoveTo(ui.Point{X: 700, Y: 120})
		shot("idle")
		h.click(zh.AuthServerAddress())
		shot("focus")
		h.a.busy = true
		touch()
		shot("busy")
		h.a.busy = false
		h.a.server = ""
		touch()
		h.tt.Frame()
		h.click(zh.AuthConnect())
		shot("failed")
	}
}
