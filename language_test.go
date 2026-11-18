package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestConnectionScreenLanguageChangeKeepsAddress(t *testing.T) {
	h := newHarness(t, "", nil, "")
	h.a.server = "https://demo.invalid"
	h.tt.SetLocale("zh-Hans")
	if _, ok := h.tt.Find("连接服务端"); !ok {
		t.Fatal("连接页没有显示中文标题")
	}
	h.tt.SetLocale("en")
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
	tt := newTester(func(c *ui.Context) { a.languageSetting(c) })
	tt.SetLocale("zh-Hans")
	if err := tt.Click("English"); err != nil {
		t.Fatal(err)
	}
	if chosen != "en" {
		t.Fatalf("选择英文后保存了 %q", chosen)
	}
	tt.SetLocale("en")
	if err := tt.Click("System default"); err != nil {
		t.Fatal(err)
	}
	if chosen != "" {
		t.Fatalf("选择跟随系统后保存了 %q", chosen)
	}
}
