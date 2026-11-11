package main

import (
	"os"
	"slices"
	"testing"
)

func prefsSheetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.openSourcePreferences("1")
	h.a.prefsOpen = true
	h.until("设置面板", func() bool { return h.tt.HasText("保留彩图") })
	return h
}

// clickPrefControl 点 name 那一项右边的控件（开关、勾选）；标题文字本身不能点。
func clickPrefControl(h *harness, name string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("没有 %q；界面文字 %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(500+280-20-24, r.Y+r.H/2)
	h.tt.Frame()
}

// typePref 点 name 下面的输入框再打字。
func typePref(h *harness, name, text string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("没有 %q；界面文字 %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(500, r.Y+r.H+10+18)
	h.tt.Frame()
	h.tt.Type(text)
}

func TestSourcePrefsSheetWritesEachKind(t *testing.T) {
	h := prefsSheetHarness(t)
	p := h.a.sourcePrefs
	if h.tt.HasText("隐藏项") {
		t.Fatal("不可见的设置项显示出来了")
	}
	clickPrefControl(h, "紧凑页码")
	h.until("开关", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "compact").value == sourcePreferenceBool(true)
	})
	h.click("中文")
	h.until("多选", func() bool {
		v, _ := sourcePreferenceFind(t, p, "languages").value.(sourcePreferenceMulti)
		return !p.writing && slices.Equal([]string(v), []string{"zh"})
	})
	h.click("图片质量：retired")
	h.until("菜单", func() bool { return len(h.a.menus) > 0 })
	h.click("标准")
	h.until("单选", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "quality").value == sourcePreferenceText("std")
	})
	typePref(h, "站点域名", "https://mirror.example.test")
	h.until("草稿", func() bool { return h.tt.HasText("撤销") })
	if sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("没点保存就写了文本设置")
	}
	h.click("保存")
	h.until("文本", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "domain").value == sourcePreferenceText("https://mirror.example.test")
	})
	if h.tt.HasText("撤销") || !h.tt.HasText("图源设置已保存") {
		t.Fatal("保存后草稿按钮没收起或没说已保存")
	}
}

func TestSourcePrefsSheetUndoDraft(t *testing.T) {
	h := prefsSheetHarness(t)
	typePref(h, "站点域名", "x")
	h.until("草稿", func() bool { return h.tt.HasText("撤销") })
	h.click("撤销")
	h.until("撤销", func() bool {
		return !h.tt.HasText("撤销") && sourcePreferenceFind(t, h.a.sourcePrefs, "domain").draft == ""
	})
}

func TestSourcePrefsSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := prefsSheetHarness(t)
	saveShot(t, h, "source-prefs.png")
	typePref(h, "站点域名", "https://mirror.example.test")
	h.until("草稿", func() bool { return h.tt.HasText("撤销") })
	saveShot(t, h, "source-prefs-draft.png")
}
