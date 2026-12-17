package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestAppIconAssets(t *testing.T) {
	for _, native := range []string{appIconCoral, appIconDev} {
		setForTest(t, &buildIcon, native)
		for _, old := range []string{"", "sakura", "paper", "ink", "unknown"} {
			id := (&config{AppIcon: old}).appIcon()
			if id != native || windowIconFor(id) != nil {
				t.Fatalf("%q 未恢复构建默认图标 %q", old, native)
			}
		}
		for _, opt := range appIcons {
			id := opt.value
			if id != native && !bytes.Equal(windowIconFor(id), appIconRaw(id)) {
				t.Fatalf("切换到 %s 未使用对应图标", id)
			}
			img, err := png.DecodeConfig(bytes.NewReader(appIconRaw(id)))
			if err != nil || img.Width != 1024 || img.Height != 1024 {
				t.Fatalf("%s 母图 %v %v", id, img, err)
			}
			if w, h := appIconPreview(id).Size(); w != 128 || h != 128 {
				t.Fatal("预览尺寸异常")
			}
		}
	}
}

func TestTrayIcons(t *testing.T) {
	for _, mac := range []bool{true, false} {
		setForTest(t, &macUI, mac)
		a, b := trayOptions(appIconCoral), trayOptions(appIconDev)
		if a.IconIsTemplate != mac || b.IconIsTemplate != mac || bytes.Equal(a.Icon, b.Icon) != mac {
			t.Fatalf("托盘图标与平台不匹配 mac=%t", mac)
		}
		for _, raw := range [][]byte{a.Icon, b.Icon} {
			im, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			n := 32
			if mac {
				n = 36
			}
			if im.Bounds().Dx() != n || im.Bounds().Dy() != n {
				t.Fatal(im.Bounds())
			}
			if !mac {
				continue
			}
			// 中部扫描线应当穿过三片分离的书页，不能退化为整块底板。
			runs := 0
			inside := false
			for y := range n {
				for x := range n {
					r, g, b, a := im.At(x, y).RGBA()
					if r|g|b != 0 {
						t.Fatal("菜单栏模板含有颜色")
					}
					if y == n/2 {
						if a >= 32768 && !inside {
							runs++
						}
						inside = a >= 32768
					}
				}
			}
			if runs != 3 {
				t.Fatalf("模板中部只有 %d 个色块", runs)
			}
		}
	}
}

func TestSettingsAppIconSwitch(t *testing.T) {
	setForTest(t, &buildIcon, appIconCoral)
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

	for _, label := range []string{zh.SettingsAppIconCoral(), zh.SettingsAppIconDev()} {
		if !h.tt.HasText(label) {
			t.Fatalf("缺少图标选项 %q，界面文字：%q", label, h.tt.Texts())
		}
	}
	if info, ok := h.tt.AccessNamed(zh.SettingsAppIconCoral()); !ok || !info.Checked {
		t.Fatalf("默认图标应已选中：ok=%v info=%+v", ok, info)
	}

	if err := h.tt.Hover(zh.SettingsAppIconCoral()); err != nil {
		t.Fatal(err)
	}
	h.tt.Advance(time.Second)
	var labels int
	for _, s := range h.tt.Texts() {
		if s == zh.SettingsAppIconCoral() {
			labels++
		}
	}
	if labels != 1 {
		t.Errorf("图标名称和悬停提示重复：%q", h.tt.Texts())
	}

	h.click(zh.SettingsAppIconDev())
	if !slices.Equal(calls, []string{appIconDev}) || h.a.cfg.AppIcon != appIconDev {
		t.Fatalf("切到蓝紫后状态不对：calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}
	if info, ok := h.tt.AccessNamed(zh.SettingsAppIconDev()); !ok || !info.Checked {
		t.Fatalf("蓝紫应为选中状态：ok=%v info=%+v", ok, info)
	}

	raw, err := os.ReadFile(h.a.cfg.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved config
	if err := json.Unmarshal(raw, &saved); err != nil || saved.AppIcon != appIconDev {
		t.Fatalf("配置持久化不对：%q，%v", raw, err)
	}

	// 重复点击当前已选图标不重复触发切换回调
	h.click(zh.SettingsAppIconDev())
	if !slices.Equal(calls, []string{appIconDev}) {
		t.Fatalf("重复点击当前图标仍触发切换：calls=%v", calls)
	}

	h.click(zh.SettingsAppIconCoral())
	if !slices.Equal(calls, []string{appIconDev, appIconCoral}) || h.a.cfg.AppIcon != "" {
		t.Fatalf("恢复默认后状态不对：calls=%v cfg=%q", calls, h.a.cfg.AppIcon)
	}

	// 切换语言后选项标签跟随更新
	en := locales.In("en")
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, label := range []string{en.SettingsAppIcon(), en.SettingsAppIconCoral(), en.SettingsAppIconDev()} {
		if !h.tt.HasText(label) {
			t.Fatalf("切英文后缺少文案 %q，界面文字：%q", label, h.tt.Texts())
		}
	}

	// 运行时设置失败时弹出提示，且不改动配置
	nextErr = errors.New("图标失败")
	h.click(en.SettingsAppIconDev())
	wantErr := en.SettingsAppIconFailed("图标失败")
	h.until("图标失败提示", func() bool { return h.shownText(wantErr) != "" })
	if h.a.cfg.AppIcon != "" {
		t.Fatalf("切换失败后不应改动配置：cfg=%q", h.a.cfg.AppIcon)
	}
}
