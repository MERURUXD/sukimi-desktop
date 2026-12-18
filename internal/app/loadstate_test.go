package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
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
