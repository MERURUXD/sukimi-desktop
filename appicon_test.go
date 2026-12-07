//go:build mygo1pending

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestAppIconAssets(t *testing.T) {
	var trays [][]byte
	for _, opt := range appIcons {
		b, err := trayIconFor(opt.value)
		if err != nil {
			t.Fatalf("trayIconFor(%q) 失败：%v", opt.value, err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("解码 %q 托盘图标失败：%v", opt.value, err)
		}
		if s := img.Bounds().Size(); s.X != 32 || s.Y != 32 {
			t.Fatalf("%q 托盘图标尺寸 %v，应为 32×32", opt.value, s)
		}
		if _, _, _, a := img.At(16, 16).RGBA(); a == 0 {
			t.Fatalf("%q 托盘图标中心透明", opt.value)
		}
		trays = append(trays, b)

		bmp := appIconPreview(opt.value)
		if bmp == nil {
			t.Fatalf("appIconPreview(%q) 为空", opt.value)
		}
		if w, h := bmp.Size(); w != 128 || h != 128 {
			t.Fatalf("%q 预览位图尺寸 %d×%d，应为 128×128", opt.value, w, h)
		}
	}
	if bytes.Equal(trays[0], trays[1]) || bytes.Equal(trays[0], trays[2]) || bytes.Equal(trays[1], trays[2]) {
		t.Fatal("三套托盘图标像素完全相同")
	}

	if got := windowIconFor(""); got != nil {
		t.Fatal("空图标标识应返回 nil 以使用默认应用图标")
	}
	if got := windowIconFor(appIconSakura); got != nil {
		t.Fatal("默认图标应返回 nil 以使用 exe 内置多尺寸图标")
	}
	for _, id := range []string{appIconInk, appIconPaper} {
		raw := windowIconFor(id)
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("解码 %q 窗口图标失败：%v", id, err)
		}
		if s := img.Bounds().Size(); s.X != 256 || s.Y != 256 {
			t.Fatalf("%q 窗口图标尺寸 %v，应为 256×256", id, s)
		}
	}

	if got := (&config{}).appIcon(); got != appIconSakura {
		t.Fatalf("空配置默认图标为 %q，应为 %q", got, appIconSakura)
	}
	if got := (&config{AppIcon: "unknown"}).appIcon(); got != appIconSakura {
		t.Fatalf("未知图标配置回退为 %q，应为 %q", got, appIconSakura)
	}
}

func TestSettingsAppIconSwitch(t *testing.T) {
	h := libraryUIHarness(t)
	var calls []string
	var nextErr error
	h.a.shell.setAppIcon = func(id string) error {
		if nextErr != nil {
			return nextErr
		}
		calls = append(calls, id)
		return nil
	}

	h.openSettings(zh.SettingsTabLook())
	h.until("应用图标", func() bool { return h.tt.HasText(zh.SettingsAppIcon()) })

	for _, label := range []string{zh.SettingsAppIconSakura(), zh.SettingsAppIconInk(), zh.SettingsAppIconPaper()} {
		if !h.tt.HasText(label) {
			t.Fatalf("缺少图标选项 %q，界面文字：%q", label, h.tt.Texts())
		}
	}
	if info, ok := h.tt.Access(zh.SettingsAppIconSakura()); !ok || !info.Checked {
		t.Fatalf("默认图标应已选中：ok=%v info=%+v", ok, info)
	}

	h.click(zh.SettingsAppIconInk())
	if !slices.Equal(calls, []string{appIconInk}) || h.a.cfg.AppIcon != appIconInk {
		t.Fatalf("切到墨纸后状态不对：calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}
	if info, ok := h.tt.Access(zh.SettingsAppIconInk()); !ok || !info.Checked {
		t.Fatalf("墨纸应为选中状态：ok=%v info=%+v", ok, info)
	}

	raw, err := os.ReadFile(h.a.cfg.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved config
	if err := json.Unmarshal(raw, &saved); err != nil || saved.AppIcon != appIconInk {
		t.Fatalf("配置持久化不对：%q，%v", raw, err)
	}

	// 重复点击当前已选图标不重复触发切换回调
	h.click(zh.SettingsAppIconInk())
	if !slices.Equal(calls, []string{appIconInk}) {
		t.Fatalf("重复点击当前图标仍触发切换：calls=%v", calls)
	}

	h.click(zh.SettingsAppIconPaper())
	if !slices.Equal(calls, []string{appIconInk, appIconPaper}) || h.a.cfg.AppIcon != appIconPaper {
		t.Fatalf("切到宣纸后状态不对：calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}

	// 切换语言后选项标签跟随更新
	en := locales.In("en")
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, label := range []string{en.SettingsAppIcon(), en.SettingsAppIconSakura(), en.SettingsAppIconInk(), en.SettingsAppIconPaper()} {
		if !h.tt.HasText(label) {
			t.Fatalf("切英文后缺少文案 %q，界面文字：%q", label, h.tt.Texts())
		}
	}

	// 运行时设置失败时弹出提示，且不改动配置
	nextErr = errors.New("图标失败")
	h.click(en.SettingsAppIconSakura())
	wantErr := en.SettingsAppIconFailed("图标失败")
	h.until("图标失败提示", func() bool { return h.shownText(wantErr) != "" })
	if h.a.cfg.AppIcon != appIconPaper {
		t.Fatalf("切换失败后不应改动配置：cfg=%q", h.a.cfg.AppIcon)
	}
}
