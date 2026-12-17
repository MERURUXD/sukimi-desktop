package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestConnectionScreenLanguageChangeKeepsAddress(t *testing.T) {
	h := newHarness(t, "", nil, "")
	h.a.server = "https://demo.invalid"
	chosen := "zh-Hans"
	h.a.shell.chosenLocale = func() string { return chosen }
	h.a.shell.setLocale = func(tag string) { chosen = tag }
	h.tt.SetLocale(chosen)
	if _, ok := h.tt.Find("连接服务端"); !ok {
		t.Fatal("连接页没有显示中文标题")
	}
	pickMenu(h, "界面语言：简体中文", "English")
	h.tt.SetLocale(chosen)
	if _, ok := h.tt.Find("Connect to your server"); !ok {
		t.Fatalf("连接页没有更新标题：%q", h.tt.Texts())
	}
	if h.a.server != "https://demo.invalid" {
		t.Fatalf("切换语言清空了服务端地址：%q", h.a.server)
	}
}

func TestLanguagePreferenceSelector(t *testing.T) {
	chosen := ""
	a := &app{shell: shell{
		chosenLocale: func() string { return chosen },
		setLocale:    func(tag string) { chosen = tag },
	}}
	tt := newTester(func() { a.languageSetting() })
	tt.SetLocale("zh-Hans")
	pick := func(button, item string) {
		t.Helper()
		if err := tt.Click(button); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(item); err != nil {
			t.Fatal(err)
		}
	}
	pick("界面语言：跟随系统", "English")
	if chosen != "en" {
		t.Fatalf("选择英文后保存了 %q", chosen)
	}
	tt.SetLocale("en")
	pick("Display language: English", "System default")
	if chosen != "" {
		t.Fatalf("选择跟随系统后保存了 %q", chosen)
	}
}

func TestLibraryLanguageSwitchUpdatesViewAndCounts(t *testing.T) {
	h := libraryUIHarness(t)
	if _, ok := h.tt.Find("书库"); !ok {
		t.Fatal("默认语言没有显示中文书库标题")
	}

	h.tt.SetLocale("en")
	for _, text := range []string{"Library", "Recently updated", "Filters", "Select"} {
		if _, ok := h.tt.Find(text); !ok {
			t.Fatalf("切到英文后没有显示 %q：%q", text, h.tt.Texts())
		}
	}

	h.tt.SetLocale("zh-Hans")
	if _, ok := h.tt.Find("书库"); !ok {
		t.Fatalf("切回中文后没有重建书库标题：%q", h.tt.Texts())
	}
}

func TestLibraryMessagesFormatCountsAndNames(t *testing.T) {
	zh, en := locales.In("zh-Hans"), locales.In("en")
	if got := zh.LibraryFavoriteUpdates(2); got != "离开期间 2 部特别关心有更新" {
		t.Fatalf("中文动态计数为 %q", got)
	}
	if got := en.LibraryFavoriteUpdates(1); got != "1 favorite manga was updated while you were away" {
		t.Fatalf("英文单数动态计数为 %q", got)
	}
	if got := en.LibraryFavoriteUpdates(2); got != "2 favorite manga were updated while you were away" {
		t.Fatalf("英文复数动态计数为 %q", got)
	}
	if got := en.LibraryCategoryTab(3, "Reading"); got != "Reading 3" {
		t.Fatalf("英文分类名或计数被改写：%q", got)
	}
}

func TestLibraryEnglishBulkBarKeepsExitReachable(t *testing.T) {
	h := libraryUIHarness(t)
	h.until("书库标记", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.NSFW) })
	h.tt.SetLocale("en")
	h.tt.Resize(float32(1536), float32(800))
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click("Exit selection")
	h.until("退出英文书库多选", func() bool { return !h.a.picking })
}

// Use English first, then leave the new Tester at its default. An English
// contributor can exercise the real sign-in flow without knowing the source
// copy, and the next ordinary test must not inherit English from this Tester.
func TestConnectAndSignInByLocale(t *testing.T) {
	for _, tc := range []struct{ name, tag, signIn, library string }{
		{"English", "en", "Sign in", "Library"},
		{"source", "", "登录", "书库"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "UI_LOGIN", nil, "")
			if tc.tag != "" {
				h.a.shell.locale = func() string { return tc.tag }
				h.tt.SetLocale(tc.tag)
			}
			m := locales.In(tc.tag)
			h.typeInto(m.AuthServerAddress(), h.url)
			h.click(m.AuthConnect())
			h.until("the sign-in form", func() bool {
				return h.a.screen == screenLogin && h.tt.HasExactText(tc.signIn)
			})
			h.typeInto(m.AuthUsername(), apitest.Username)
			h.typeInto(m.AuthPassword(), apitest.Password)
			h.tt.Key(0, ui.KeyEnter)
			h.until("the library after sign-in with the original fixture title", func() bool {
				return h.a.screen == screenMain && h.tt.HasExactText(tc.library) && h.tt.HasExactText("虚构作品 1")
			})
		})
	}
}
