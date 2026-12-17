package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
				if kv, ok := n.(*ast.KeyValueExpr); ok {
					key, ok := kv.Key.(*ast.Ident)
					if ok && key.Name == "fontSize" && !fontTierExpr(kv.Value, allowedFonts) {
						pos := fset.Position(kv.Pos())
						t.Errorf("%s:%d fontSize 字段只能是五档字号常量", pos.Filename, pos.Line)
					}
					return true
				}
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
					// 字号可以经局部变量或 .fontSize 转一道，只要源头仍是五档常量。
					if fontSizeArgOK(fn, call.Args[0], allowedFonts) {
						return true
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

// fontSizeArgOK 接受五档常量、size 的倍数、只被赋成这两类的局部变量，以及 .fontSize。
func fontSizeArgOK(fn *ast.FuncDecl, arg ast.Expr, allowed map[string]bool) bool {
	if fontTierExpr(arg, allowed) {
		return true
	}
	if sel, ok := arg.(*ast.SelectorExpr); ok && sel.Sel.Name == "fontSize" {
		return true
	}
	id, ok := arg.(*ast.Ident)
	if !ok || fn.Body == nil {
		return false
	}
	found := false
	good := true
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range as.Lhs {
			lid, ok := lhs.(*ast.Ident)
			if !ok || lid.Name != id.Name || i >= len(as.Rhs) {
				continue
			}
			found = true
			if !fontTierExpr(as.Rhs[i], allowed) {
				good = false
			}
		}
		return true
	})
	return found && good
}

func fontTierExpr(e ast.Expr, allowed map[string]bool) bool {
	switch v := e.(type) {
	case *ast.Ident:
		return allowed[v.Name]
	case *ast.CallExpr:
		id, ok := v.Fun.(*ast.Ident)
		return ok && id.Name == "float32" && len(v.Args) == 1 && fontTierExpr(v.Args[0], allowed)
	case *ast.BinaryExpr:
		if v.Op != token.MUL {
			return false
		}
		id, ok := v.X.(*ast.Ident)
		return ok && id.Name == "size"
	default:
		return false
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

	h.click(zh.NavHistory())
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading })
	saveShot(t, h, "typography-history.png")

	h.click(zh.NavDownloads())
	h.until("下载队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	saveShot(t, h, "typography-downloads.png")

	h.click(zh.NavBrowse())
	h.until("图源列表", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	saveShot(t, h, "typography-browse.png")

	h.click(zh.NavLibrary())
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	saveShot(t, h, "typography-detail.png")

	h.openSettings(zh.SettingsTabGeneral())
	saveShot(t, h, "typography-settings.png")
}
