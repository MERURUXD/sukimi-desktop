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
			t.Fatalf("could not parse %s: %v", name, err)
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
				t.Errorf("%s:%d uses deprecated group heading helper %s; use sectionHead instead", pos.Filename, pos.Line, fnName)
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if kv, ok := n.(*ast.KeyValueExpr); ok {
					key, ok := kv.Key.(*ast.Ident)
					if ok && key.Name == "fontSize" && !fontTierExpr(kv.Value, allowedFonts) {
						pos := fset.Position(kv.Pos())
						t.Errorf("%s:%d: fontSize must use one of the five type scale constants", pos.Filename, pos.Line)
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
					// A size can pass through a local variable or .fontSize as long as it comes from the five size constants.
					if fontSizeArgOK(fn, call.Args[0], allowedFonts) {
						return true
					}
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: FontSize must use fontSmall, fontBody, fontTitle, fontHead, or fontPage, not a literal or nonconstant expression", pos.Filename, pos.Line)
				case "Label":
					if len(call.Args) == 1 && hasGroupSuffix(call.Args[0]) && fnName != "sectionHead" && fnName != "navGroup" {
						pos := fset.Position(call.Pos())
						t.Errorf("%s:%d (%s) constructs a group label manually; use sectionHead for page section headings", pos.Filename, pos.Line, fnName)
					}
				}
				return true
			})
		}
	}
	if !sectionHeadFound {
		t.Fatal("Could not find the shared sectionHead helper")
	}
}

// fontSizeArgOK accepts the five size constants, multiples of size, local variables assigned only those forms, and .fontSize.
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
		t.Skip("run only when exporting UI screenshots")
	}
	h := updatesHarness(t, 4)
	saveShot(t, h, "typography-updates.png")

	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading })
	saveShot(t, h, "typography-history.png")

	h.click(zh.NavDownloads())
	h.until("download queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	saveShot(t, h, "typography-downloads.png")

	h.click(zh.NavBrowse())
	h.until("source list", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	saveShot(t, h, "typography-browse.png")

	h.click(zh.NavLibrary())
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	saveShot(t, h, "typography-detail.png")

	h.openSettings(zh.SettingsTabGeneral())
	saveShot(t, h, "typography-settings.png")
}
