package main

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func pilotPage(body func()) func() {
	return func() {
		c := ui.Current()
		c.SetTheme(appTheme(false, false))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 40), s.Background(ui.Untrack(c.Theme).Background)).Children(func() {
			settingsColumn(body)
		})
	}
}

func pilotShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PILOT_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func pilotReports(t *testing.T, tt *ui.Tester) {
	t.Helper()
	t.Cleanup(tt.Close)
	for name, got := range map[string][]string{"Untracked": tt.Untracked(), "OwnedWrites": tt.OwnedWrites(), "StaticEffects": tt.StaticEffects()} {
		if len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestPilotAbout(t *testing.T) {
	m := locales.In("zh-CN")
	posts := make(chan func(), 8)
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { posts <- act(fn) })
	a.shell.checkUpdate = func(context.Context) (clientUpdate, error) {
		return clientUpdate{State: clientUpdateAvailable, Latest: "v9.9.9", Page: "https://example.invalid/release"}, nil
	}
	tt := ui.NewTester(pilotPage(a.aboutSettings), 760, 600)
	tt.SetLocale("zh-CN")
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v\n%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	want := func(text string, shown bool) {
		t.Helper()
		if tt.HasText(text) != shown {
			t.Fatalf("%q 应当显示=%v：%q", text, shown, tt.Texts())
		}
	}
	pilotShot(t, tt, "about")

	click(m.SettingsActionCheckUpdate())
	want(m.SettingsAboutUpdateChecking(), true)
	select {
	case fn := <-posts:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("检查更新没有回来")
	}
	tt.Frame()
	want(m.SettingsAboutUpdateAvailable("9.9.9"), true)
	want(m.SettingsAboutUpdateChecking(), false)
	click(m.SettingsActionDownload())
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.invalid/release" {
		t.Fatalf("打开的地址 %q", got)
	}

	click(m.SettingsAboutLicensesTitle())
	tt.Advance(500 * time.Millisecond)
	if !a.licensesOpen {
		t.Fatal("对话框没有打开")
	}
	pilotShot(t, tt, "about-licenses")
	click(m.SettingsAboutLicensesCloseAria())
	tt.Advance(500 * time.Millisecond)
	want(licenseParagraphs()[0], false)

	// Escape 经信号写回普通字段，之后还能再打开
	click(m.SettingsAboutLicensesTitle())
	tt.Advance(500 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	if a.licensesOpen {
		t.Fatal("Escape 后字段仍为打开")
	}
	click(m.SettingsAboutLicensesTitle())
	tt.Advance(500 * time.Millisecond)
	want(licenseParagraphs()[0], true)
	pilotReports(t, tt)
}

func TestPilotSwitch(t *testing.T) {
	m := locales.In("zh-CN")
	master, child := false, false
	sets := 0
	tt := ui.NewTester(pilotPage(func() {
		settingsSection("", "", func() {
			settingSwitch("主开关", "", live(func() bool { return master }), nil, func(v bool) { master = v; sets++ })
			settingSwitchWhy("child", "从属开关", "说明", live(func() bool { return child }), nil,
				live(func() string { return needsOn(m, master, "主开关") }), func(v bool) { child = v })
		})
	}), 640, 220)
	tt.Frame()
	box := func(name string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleSwitch, name)
		if !ok {
			t.Fatalf("找不到开关 %q", name)
		}
		return info.Bounds
	}
	settle := func() { tt.Advance(time.Second) }
	press := func(name string) { r := box(name); tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}); settle() }

	press("从属开关")
	if child {
		t.Fatal("从属开关在主开关关闭时应不可用")
	}
	pilotShot(t, tt, "switch-off")
	press("主开关")
	if !master || sets != 1 {
		t.Fatalf("点击后 master=%v sets=%d", master, sets)
	}
	press("从属开关")
	if !child {
		t.Fatal("主开关打开后从属开关应可用")
	}
	pilotShot(t, tt, "switch-on")

	r := box("主开关")
	at := func(fx float32) ui.Point { return ui.Point{X: r.X + r.W*fx, Y: r.Y + r.H/2} }
	drag := func(from float32, path ...float32) {
		tt.Press(at(from), 0)
		for _, x := range path {
			tt.MoveTo(at(x))
			tt.Frame()
		}
		tt.Release(at(path[len(path)-1]))
		settle()
	}
	for _, tc := range []struct {
		name string
		from float32
		path []float32
		want bool
	}{
		{"范围内拖到关", 0.8, []float32{0.5, 0.15}, false},
		{"范围内拖出去又拖回来", 0.2, []float32{0.9, 0.2}, false},
		{"范围内拖到开", 0.2, []float32{0.5, 0.85}, true},
		{"拖到范围外松手", 0.8, []float32{0.2, -0.6}, false},
		{"范围外拖到开", 0.2, []float32{0.8, 1.8}, true},
	} {
		drag(tc.from, tc.path...)
		if master != tc.want {
			t.Fatalf("%s：master=%v", tc.name, master)
		}
	}
	// 键盘与别处改值
	for range 4 {
		if info, _ := tt.AccessByRole(ui.RoleSwitch, "主开关"); info.Focused {
			break
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	tt.Key(0, ui.KeySpace)
	settle()
	if master {
		t.Fatal("空格没有拨动开关")
	}
	master = true
	touch()
	settle()
	if info, _ := tt.AccessByRole(ui.RoleSwitch, "主开关"); !info.Checked {
		t.Fatal("字段改动后开关没有跟上")
	}
	pilotReports(t, tt)
}

// 颜色在构建时读一次：不经 themeScope 的内容切到深色后仍是浅色底。
func TestPilotThemeScope(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		body := func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(kitTokens().Surface))
		}
		tt := ui.NewTester(func() {
			if scoped {
				themeScope(body)
			} else {
				body()
			}
		}, 40, 40)
		tt.Frame()
		light := tt.Image().RGBAAt(20, 20)
		tt.SetDark(true)
		tt.Frame()
		if changed := tt.Image().RGBAAt(20, 20) != light; changed != scoped {
			t.Fatalf("themeScope=%v 时颜色变化=%v", scoped, changed)
		}
	}
}
