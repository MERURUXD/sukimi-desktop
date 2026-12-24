package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Even small error text needs WCAG AA 4.5:1 contrast on page and Home card backgrounds.
func TestErrTextContrast(t *testing.T) {
	for _, th := range []*ui.Theme{lightTheme, darkTheme} {
		for name, bg := range map[string]style.Color{"页面底色": th.Background, "首页卡片": homeCardColor(th)} {
			if r := contrast(errText(th), bg); r < 4.5 {
				t.Errorf("dark=%v: error text on %s has contrast %.2f, below 4.5", th.Dark, name, r)
			}
		}
	}
}

// Use errText for errors instead of the theme's Danger directly; Danger lacks contrast on light backgrounds.
func TestErrTextOnly(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if fn, ok := call.Fun.(*ast.SelectorExpr); !ok || fn.Sel.Name != "TextColor" {
				return true
			}
			if arg, ok := call.Args[0].(*ast.SelectorExpr); ok && arg.Sel.Name == "Danger" {
				t.Errorf("%s should use errText(t) for error text, not Danger directly", fset.Position(call.Pos()))
			}
			return true
		})
	}
}

func contrast(a, b style.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(c style.Color) float64 {
	ch := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

func TestLoadStateErrorAlertsAndFocus(t *testing.T) {
	cases := []struct {
		name  string
		msg   string
		build func(msg string)
	}{
		{"failBlock", "虚构载入失败", func(msg string) { failBlock(msg, func() {}) }},
		{"failBlockCentered", "虚构居中失败", func(msg string) { failBlockCentered(msg, func() {}) }},
		{"pageProblem", "虚构刷新失败", func(msg string) { pageProblem(msg, func() {}) }},
		{"problemLine", "虚构行内失败", func(msg string) { problemLine(msg, func() {}) }},
		{"cardProblem", "虚构卡片失败", func(msg string) {
			ui.Row().Children(func() { cardProblem(msg, "重试虚构卡片", func() {}) })
		}},
		{"settingsProblem", "虚构设置失败", func(msg string) { settingsProblem(msg, func() {}) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			show := ui.NewSignal(false)
			tt := ui.NewTester(func() {
				ui.Column().Children(func() {
					ui.Button("保持焦点按钮")
					ui.Show(show.Get, func() {
						tc.build(tc.msg)
					})
				})
			}, 480, 240)
			defer tt.Close()
			tt.Frame()
			tt.UseScreenReader()
			tt.Frame()
			_ = tt.Alerts()

			btn, ok := tt.AccessByRole(ui.RoleButton, "保持焦点按钮")
			if !ok {
				t.Fatal("focus anchor button not found")
			}
			tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
			tt.Frame()

			show.Set(true)
			tt.Frame()

			if _, ok := tt.AccessByRole(ui.RoleAlert, tc.msg); !ok {
				t.Errorf("%s: missing RoleAlert node named %q", tc.name, tc.msg)
			}
			if alerts := tt.Alerts(); !slices.Contains(alerts, tc.msg) {
				t.Errorf("%s: expected Alerts to contain %q, got %v", tc.name, tc.msg, alerts)
			}
			if cur, ok := tt.AccessByRole(ui.RoleButton, "保持焦点按钮"); !ok || !cur.Focused {
				t.Errorf("%s: mounting error moved focus away from anchor button", tc.name)
			}
		})
	}
}

func TestLoadStateEmptyStatusRoles(t *testing.T) {
	cases := []struct {
		name  string
		want  string
		build func()
	}{
		{"emptyBlockSingle", "虚构空态文案", func() { emptyBlock("虚构空态文案", "") }},
		{"emptyBlockWithHint", "虚构空态标题", func() { emptyBlock("虚构空态标题", "虚构空态补充说明") }},
		{"settingsNote", "虚构设置提示", func() { settingsNote("虚构设置提示") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				ui.Column().Children(tc.build)
			}, 480, 200)
			defer tt.Close()
			tt.Frame()

			if _, ok := tt.AccessByRole(ui.RoleStatus, tc.want); !ok {
				t.Errorf("%s: missing RoleStatus node named %q", tc.name, tc.want)
			}
		})
	}
}
