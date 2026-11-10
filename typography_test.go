package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTypographyRules 用语法树检查字号层级和分组标题规则：
//  1. 全应用只允许用 fontSmall / fontBody / fontTitle / fontHead / fontPage 五档字号常量
//     （仅图标首字块允许按尺寸比例 size * k 计算）。
//  2. 页面分组标题只留 sectionHead 一种实现（侧栏分组为 navGroup），不允许再出现旧的
//     feedDayHead / settingsGroup / groupHead 或手写「…分组」读屏标签。
func TestTypographyRules(t *testing.T) {
	allowedFonts := map[string]bool{
		"fontSmall": true,
		"fontBody":  true,
		"fontTitle": true,
		"fontHead":  true,
		"fontPage":  true,
	}
	legacyGroupFuncs := map[string]bool{
		"feedDayHead":   true,
		"settingsGroup": true,
		"groupHead":     true,
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	sectionHeadFound := false

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", name, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			fnName := fn.Name.Name
			if fnName == "sectionHead" {
				sectionHeadFound = true
			}
			if legacyGroupFuncs[fnName] {
				pos := fset.Position(fn.Pos())
				t.Errorf("%s:%d 存在已废弃的分组标题函数 %s，请统一使用 sectionHead", pos.Filename, pos.Line, fnName)
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "FontSize":
					if len(call.Args) != 1 {
						return true
					}
					arg := call.Args[0]
					if id, ok := arg.(*ast.Ident); ok && allowedFonts[id.Name] {
						return true
					}
					if bin, ok := arg.(*ast.BinaryExpr); ok && bin.Op == token.MUL {
						if id, ok := bin.X.(*ast.Ident); ok && id.Name == "size" {
							return true
						}
					}
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d FontSize 必须使用五档字号常量（fontSmall/fontBody/fontTitle/fontHead/fontPage），不能直写数值或非常量表达式", pos.Filename, pos.Line)
				case "Label":
					if len(call.Args) == 1 && hasGroupSuffix(call.Args[0]) && fnName != "sectionHead" && fnName != "navGroup" {
						pos := fset.Position(call.Pos())
						t.Errorf("%s:%d (%s) 手写了「…分组」标签，页面分组标题请统一使用 sectionHead", pos.Filename, pos.Line, fnName)
					}
				}
				return true
			})
		}
	}
	if !sectionHeadFound {
		t.Fatal("未找到统一分组标题函数 sectionHead")
	}
}

func hasGroupSuffix(expr ast.Expr) bool {
	bin, ok := expr.(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return false
	}
	lit, ok := bin.Y.(*ast.BasicLit)
	return ok && lit.Kind == token.STRING && lit.Value == `"分组"`
}

func TestTypographyVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := updatesHarness(t, 4)
	saveShot(t, h, "typography-updates.png")

	h.click("历史")
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading })
	saveShot(t, h, "typography-history.png")

	h.click("下载")
	h.until("下载队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	saveShot(t, h, "typography-downloads.png")

	h.click("浏览")
	h.until("图源列表", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	saveShot(t, h, "typography-browse.png")

	h.click("书库")
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	saveShot(t, h, "typography-detail.png")

	h.openSettings("通用")
	saveShot(t, h, "typography-settings.png")
}
