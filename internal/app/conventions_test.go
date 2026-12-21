package app

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/resources"
	"golang.org/x/image/font/sfnt"
)

// eachCall visits every call in app package source files: test files only when tests is true, otherwise non-test files only.
// fnName is the enclosing top-level function name, or empty outside a function.
func eachCall(t *testing.T, tests bool, fn func(pos token.Position, fnName string, call *ast.CallExpr)) {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") != tests {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			fnName := ""
			if fd, ok := decl.(*ast.FuncDecl); ok {
				fnName = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					fn(fset.Position(call.Pos()), fnName, call)
				}
				return true
			})
		}
	}
}

func selectorCall(call *ast.CallExpr) (pkg, name string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		pkg = id.Name
	}
	return pkg, sel.Sel.Name
}

// Check only arguments that receive visible text. Skip application data, errors, tests, lab examples, and internal identifiers such as keys.
// Review variables, concatenations, and formatted text along the call chain.
func TestVisibleTextUsesCatalog(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		file := filepath.Base(pos.Filename)
		if file == "lab.go" || strings.HasPrefix(file, "lab_") || len(call.Args) == 0 {
			return
		}
		pkg, name := selectorCall(call)
		switch name {
		case "Text", "Button", "Badge":
			if pkg != "ui" {
				return
			}
		case "Label", "Tooltip", "Placeholder":
		default:
			if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "glassText" {
				return
			}
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil || !strings.ContainsFunc(s, unicode.IsLetter) {
			return
		}
		switch s {
		case "Sukimi", "Bangumi", "https://suwayomi.example.com":
			return // Do not translate brand names or example addresses.
		}
		t.Errorf("%s displays %q directly; visible copy should come from the message catalog", pos, s)
	})
}

// Package-level ui.ShapeText lacks the theme font and measures the system font, which previously placed segment text too low.
func TestShapeTextUsesAppFont(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "ShapeText" && fnName != "shapeText" {
			t.Errorf("%s: measure text with shapeText instead of ui.ShapeText", pos)
		}
	})
}

// MyGO's Tester shares package state for text layout and window buttons, so running tests in parallel within one process races.
// testall speeds up the suite by sharding across processes.
func TestRootTestsAreNotParallel(t *testing.T) {
	eachCall(t, true, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name == "Parallel" && len(call.Args) == 0 {
			t.Errorf("%s: app tests cannot use t.Parallel(); use testall sharding for speed", pos)
		}
	})
}

// Use setForTest for shader switches. A direct assignment restored only at the end leaks on an earlier Fatal.
func TestShaderSwitchesRestore(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && (strings.HasSuffix(id.Name, "ShaderOnCPU") || id.Name == "glassTestClips") {
					t.Errorf("%s: use setForTest(t, &%s, …)", fset.Position(assign.Pos()), id.Name)
				}
			}
			return true
		})
	}
}

// Use onBack for Back. Shortcuts vary by OS; a macOS text field does not receive a hardcoded Alt+Left.
func TestBackShortcutsUseOnBack(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "OnShortcut" || len(call.Args) != 3 {
			return
		}
		if key, ok := call.Args[1].(*ast.SelectorExpr); ok && key.Sel.Name == "KeyBack" && fnName != "onBack" {
			t.Errorf("%s: handle back navigation with onBack", pos)
		}
	})
}

// Use toggle for switches. ui.Switch hardcodes a white thumb, which blends into the near-white active accent in dark mode.
// Use settings_kit.go primitives for settings groups, errors, and loading: settingsSection, settingsProblem, and settingsLoading.
// This keeps the same state looking consistent across settings panes. See design/settings.md.
func TestSettingsPagesUseKit(t *testing.T) {
	settingsFile := func(name string) bool {
		return strings.HasPrefix(name, "settings") || name == "suwayomirestore.go"
	}
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if !settingsFile(filepath.Base(pos.Filename)) {
			return
		}
		if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "sectionHead" || id.Name == "problemLine") {
			t.Errorf("%s: use settingsSection or settingsProblem in Settings, not %s", pos, id.Name)
		}
		// Use a bare spinner only inline, beside a button or group title. Use settingsLoading for a group-sized placeholder.
		if _, name := selectorCall(call); name == "Margin" {
			if inner, ok := call.Fun.(*ast.SelectorExpr).X.(*ast.CallExpr); ok {
				if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "spinner" {
					t.Errorf("%s: use settingsLoading as the loading placeholder in Settings", pos)
				}
			}
		}
	})
}

// Use spinner for consistent loading indicators (Kubai's loader icon); ui.Spinner is MyGO's built-in twelve-spoke spinner.
func TestSpinnersUseKubaiLoader(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "Spinner" {
			t.Errorf("%s uses ui.Spinner directly; use spinner for loading indicators", pos)
		}
	})
}

func TestSwitchesUseToggle(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		pkg, name := selectorCall(call)
		if pkg != "ui" || name != "Switch" && name != "SwitchBase" {
			return
		}
		if name == "Switch" || fnName != "toggle" {
			t.Errorf("%s uses ui.%s directly; use toggle for switches", pos, name)
		}
	})
}

// Use slider for numeric inputs so Liquid Glass refraction or the magnifying lens follows the app's material style.
func TestSlidersUseSlider(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		pkg, name := selectorCall(call)
		if pkg != "ui" || name != "Slider" && name != "SliderBase" {
			return
		}
		if name == "Slider" || fnName != "slider" {
			t.Errorf("%s uses ui.%s directly; use slider for sliders", pos, name)
		}
	})
}

// Use kitTextInput for consistent appearance and height. The sign-in page is separately designed as a large form with 48-unit controls.
func TestTextInputsUseKit(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		pkg, name := selectorCall(call)
		field := strings.HasPrefix(name, "TextInput") || strings.HasPrefix(name, "TextArea") ||
			name == "NumberInput" || name == "DecimalInput" || name == "DateInput"
		if pkg != "ui" || !field || fnName == "kitTextInput" && name == "TextInput" || filepath.Base(pos.Filename) == "auth.go" {
			return
		}
		t.Errorf("%s uses ui.%s directly; use kitTextInput for text fields", pos, name)
	})
}

// Use solidFace or a primary kitButton for solid buttons. A hand-written accent Background lacks hover and pressed feedback,
// and AccentHover is barely distinguishable in dark mode (#f5f5f5 to #fff).
func TestSolidButtonsUseSolidFace(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "Background" || len(call.Args) != 1 {
			return
		}
		arg := call.Args[0]
		if sel, ok := arg.(*ast.SelectorExpr); ok && sel.Sel.Name == "AccentHover" {
			t.Errorf("%s hard-codes the AccentHover color; use solidFace for solid buttons", pos)
			return
		}
		if solidFill(arg) && chainedFromButtonBase(call.Fun.(*ast.SelectorExpr).X) {
			t.Errorf("%s hard-codes a solid button background; use solidFace", pos)
		}
	})
}

func solidFill(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name == "accent"
	case *ast.SelectorExpr:
		return e.Sel.Name == "Accent" || e.Sel.Name == "AccentPressed" || e.Sel.Name == "Text"
	}
	return false
}

func chainedFromButtonBase(e ast.Expr) bool {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		if pkg, name := selectorCall(call); pkg == "ui" && name == "ButtonBase" {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		e = sel.X
	}
}

// The app ID and slug control the data directory, single-instance lock, and install location. Changing them can leave the app unable to find existing data after an upgrade.
func TestAppIdentityIsFixed(t *testing.T) {
	b, err := os.ReadFile(repoPath("mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct{ Slug, Identifier string }
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Slug != "sukimi" || cfg.Identifier != "io.github.meruruxd.sukimi" {
		t.Errorf("mygo.json slug / identifier are %q / %q and must not change", cfg.Slug, cfg.Identifier)
	}
}

// Every glyph used in UI copy must be in the embedded font. Noto Sans SC is subsetted to the copy,
// so new glyphs outside the subset fall back to the system font and can look inconsistent on the same line. Rerun scripts/subset_fonts.py if needed.
func TestLocaleTextIsInEmbeddedFonts(t *testing.T) {
	var fonts []*sfnt.Font
	for _, data := range [][]byte{resources.SpaceGrotesk, resources.NotoSansSC} {
		f, err := sfnt.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		fonts = append(fonts, f)
	}
	var buf sfnt.Buffer
	covered := func(r rune) bool {
		for _, f := range fonts {
			if i, err := f.GlyphIndex(&buf, r); err == nil && i != 0 {
				return true
			}
		}
		return false
	}
	paths, err := filepath.Glob(repoPath("locales", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("could not find the message catalog: %v", err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var catalog map[string]any
		if err := json.Unmarshal(b, &catalog); err != nil {
			t.Fatal(err)
		}
		missing := map[rune][]string{}
		for key, v := range catalog {
			s, ok := v.(string)
			if !ok || strings.HasPrefix(key, "@") {
				continue
			}
			for _, r := range s {
				if !unicode.IsSpace(r) && !unicode.IsControl(r) && !covered(r) {
					missing[r] = append(missing[r], key)
				}
			}
		}
		for r, keys := range missing {
			slices.Sort(keys)
			t.Errorf("%s: %q (U+%04X) is missing from the embedded font (%s); rerun scripts/subset_fonts.py", p, r, r, strings.Join(keys, ", "))
		}
	}
}

// Server and local images can both be unexpectedly large. Use decodeImage for standard-library full-image decoding to check the pixel limit first.
func TestImageDecodeGoesThroughLimit(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "image" && name == "Decode" && fnName != "decodeImage" {
			t.Errorf("%s calls image.Decode directly; use decodeImage", pos)
		}
	})
}

// Use decodePage and makeCover for MyGO full-image decoding (such as ui.DecodeBitmap); they check the pixel limit first.
// Passing a function as a value, for example to readCover, also counts. Check selectors, not just calls.
func TestBitmapDecodeGoesThroughLimit(t *testing.T) {
	allowed := map[string]bool{"decodePage": true, "makeCover": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			fnName := ""
			if fd, ok := decl.(*ast.FuncDecl); ok {
				fnName = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" && strings.HasPrefix(sel.Sel.Name, "Decode") && !allowed[fnName] {
					t.Errorf("%s uses ui.%s directly; use decodePage to enforce the pixel limit first", fset.Position(sel.Pos()), sel.Sel.Name)
				}
				return true
			})
		}
	}
}

// Localize retained errors and notices using the current UI language when they are shown (catalogError / actionMessage).
// Retaining an already localized string or capturing a.messages() before a.later would leave stale text after a language switch.
func TestStoredErrorsFollowLocale(t *testing.T) {
	allowed := map[string]bool{
		// Settings is inaccessible with the reader open, so the toolbar bookmark hint cannot be tested across a language switch there.
		"reader.bookmarkError": true,
		// Transient reader top-bar notices are out of scope for the current deferred-translation pass.
		"reader.notice": true,
		// Bangumi cache-init notice is out of scope for the current deferred-translation pass.
		"bangumiState.notice": true,
		// Persisted user preference ("off" / ""), not a localized UI string.
		"config.ChapterNotice": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, v := range storedLocaleFieldViolations(fset, f, allowed) {
			t.Error(v)
		}
		for _, v := range laterLocaleCaptureViolations(fset, f) {
			t.Error(v)
		}
	}

	t.Run("RejectsRegressions", func(t *testing.T) {
		src := `package app
type badStruct struct {
	notice string
	coverNotice string
	saveErr string
}
func (a *app) badLater() {
	m := a.messages()
	a.later(func() func() {
		return func() {
			a.fail(m.LibraryAddFailed(""))
		}
	})
}
func (a *app) goodShadowedLater() {
	m := a.messages()
	_ = m
	a.later(func() func() {
		return func() {
			m := a.messages()
			a.fail(m.LibraryAddFailed(""))
		}
	})
}
`
		checkSet := token.NewFileSet()
		f, err := parser.ParseFile(checkSet, "synthetic.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		fieldViolations := storedLocaleFieldViolations(checkSet, f, allowed)
		if len(fieldViolations) != 3 {
			t.Fatalf("expected 3 stored field violations, got %d: %v", len(fieldViolations), fieldViolations)
		}
		laterViolations := laterLocaleCaptureViolations(checkSet, f)
		if len(laterViolations) != 1 {
			t.Fatalf("expected 1 a.later locale capture violation, got %d: %v", len(laterViolations), laterViolations)
		}
	})
}

func storedLocaleFieldViolations(fset *token.FileSet, f *ast.File, allowed map[string]bool) []string {
	var violations []string
	var checkStruct func(structName string, st *ast.StructType)
	checkStruct = func(structName string, st *ast.StructType) {
		for _, field := range st.Fields.List {
			if nested, ok := field.Type.(*ast.StructType); ok {
				checkStruct(structName, nested)
				continue
			}
			id, ok := field.Type.(*ast.Ident)
			if !ok || id.Name != "string" {
				continue
			}
			for _, fn := range field.Names {
				n := fn.Name
				key := n
				if structName != "" {
					key = structName + "." + n
				}
				if allowed[key] || allowed[n] {
					continue
				}
				switch {
				case n == "err" || strings.HasSuffix(n, "Err") || strings.HasSuffix(n, "Error"):
					violations = append(violations, fmt.Sprintf("%s stores error field %s as a string; use catalogError", fset.Position(fn.Pos()), key))
				case n == "notice" || strings.HasSuffix(n, "Notice"):
					violations = append(violations, fmt.Sprintf("%s stores notice field %s as a string; use actionMessage", fset.Position(fn.Pos()), key))
				}
			}
		}
	}
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.TypeSpec:
			if st, ok := x.Type.(*ast.StructType); ok {
				checkStruct(x.Name.Name, st)
				return
			}
		case *ast.StructType:
			checkStruct("", x)
			return
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			switch child.(type) {
			case *ast.TypeSpec, *ast.StructType:
				walk(child)
				return false
			}
			return true
		})
	}
	walk(f)
	return violations
}

func isLocaleCatalogCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if sel.Sel.Name == "messages" && len(call.Args) == 0 {
		return true
	}
	if id, ok := sel.X.(*ast.Ident); ok && id.Name == "locales" && sel.Sel.Name == "In" {
		return true
	}
	return false
}

func laterLocaleCaptureViolations(fset *token.FileSet, f *ast.File) []string {
	var violations []string
	var walkBlock func(stmts []ast.Stmt, scopes []map[string]bool)

	activeLocaleVars := func(scopes []map[string]bool) map[string]bool {
		out := map[string]bool{}
		for _, sc := range scopes {
			for k, v := range sc {
				if v {
					out[k] = true
				} else {
					delete(out, k)
				}
			}
		}
		return out
	}

	bindParams := func(fl *ast.FieldList, sc map[string]bool) {
		if fl == nil {
			return
		}
		for _, field := range fl.List {
			for _, name := range field.Names {
				sc[name.Name] = false
			}
		}
	}

	var checkCallback func(n ast.Node, outer map[string]bool, localScopes []map[string]bool)
	isShadowed := func(name string, localScopes []map[string]bool) bool {
		for i := len(localScopes) - 1; i >= 0; i-- {
			if _, ok := localScopes[i][name]; ok {
				return true
			}
		}
		return false
	}
	checkCallback = func(n ast.Node, outer map[string]bool, localScopes []map[string]bool) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.BlockStmt:
			next := append(localScopes, map[string]bool{})
			for _, st := range x.List {
				checkCallback(st, outer, next)
			}
		case *ast.FuncLit:
			sc := map[string]bool{}
			bindParams(x.Type.Params, sc)
			bindParams(x.Type.Results, sc)
			next := append(localScopes, sc)
			checkCallback(x.Body, outer, next)
		case *ast.AssignStmt:
			for _, rhs := range x.Rhs {
				checkCallback(rhs, outer, localScopes)
			}
			if x.Tok == token.DEFINE {
				cur := localScopes[len(localScopes)-1]
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						cur[id.Name] = true
					}
				}
			} else {
				for _, lhs := range x.Lhs {
					checkCallback(lhs, outer, localScopes)
				}
			}
		case *ast.ValueSpec:
			for _, v := range x.Values {
				checkCallback(v, outer, localScopes)
			}
			cur := localScopes[len(localScopes)-1]
			for _, id := range x.Names {
				if id.Name != "_" {
					cur[id.Name] = true
				}
			}
		case *ast.RangeStmt:
			checkCallback(x.X, outer, localScopes)
			sc := map[string]bool{}
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
					sc[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
					sc[id.Name] = true
				}
			} else {
				checkCallback(x.Key, outer, localScopes)
				checkCallback(x.Value, outer, localScopes)
			}
			checkCallback(x.Body, outer, append(localScopes, sc))
		case *ast.IfStmt:
			sc := map[string]bool{}
			next := append(localScopes, sc)
			checkCallback(x.Init, outer, next)
			checkCallback(x.Cond, outer, next)
			checkCallback(x.Body, outer, next)
			checkCallback(x.Else, outer, next)
		case *ast.ForStmt:
			sc := map[string]bool{}
			next := append(localScopes, sc)
			checkCallback(x.Init, outer, next)
			checkCallback(x.Cond, outer, next)
			checkCallback(x.Post, outer, next)
			checkCallback(x.Body, outer, next)
		case *ast.SwitchStmt:
			sc := map[string]bool{}
			next := append(localScopes, sc)
			checkCallback(x.Init, outer, next)
			checkCallback(x.Tag, outer, next)
			checkCallback(x.Body, outer, next)
		case *ast.TypeSwitchStmt:
			sc := map[string]bool{}
			next := append(localScopes, sc)
			checkCallback(x.Init, outer, next)
			checkCallback(x.Assign, outer, next)
			checkCallback(x.Body, outer, next)
		case *ast.CaseClause:
			for _, e := range x.List {
				checkCallback(e, outer, localScopes)
			}
			next := append(localScopes, map[string]bool{})
			for _, st := range x.Body {
				checkCallback(st, outer, next)
			}
		case *ast.SelectorExpr:
			checkCallback(x.X, outer, localScopes)
		case *ast.KeyValueExpr:
			checkCallback(x.Value, outer, localScopes)
		case *ast.Ident:
			if outer[x.Name] && !isShadowed(x.Name, localScopes) {
				violations = append(violations, fmt.Sprintf("%s references locale catalog %q captured before a.later inside UI callback; call a.messages() on the UI thread instead", fset.Position(x.Pos()), x.Name))
			}
		default:
			ast.Inspect(n, func(child ast.Node) bool {
				if child == n {
					return true
				}
				checkCallback(child, outer, localScopes)
				return false
			})
		}
	}

	var checkLaterWork func(n ast.Node, outer map[string]bool)
	checkLaterWork = func(n ast.Node, outer map[string]bool) {
		if n == nil {
			return
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			switch x := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if len(x.Results) == 1 {
					if cb, ok := x.Results[0].(*ast.FuncLit); ok {
						sc := map[string]bool{}
						bindParams(cb.Type.Params, sc)
						bindParams(cb.Type.Results, sc)
						checkCallback(cb.Body, outer, []map[string]bool{sc})
					}
				}
				return false
			}
			return true
		})
	}

	var walkNode func(n ast.Node, scopes []map[string]bool)
	walkNode = func(n ast.Node, scopes []map[string]bool) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.BlockStmt:
			walkBlock(x.List, append(scopes, map[string]bool{}))
		case *ast.FuncLit:
			sc := map[string]bool{}
			bindParams(x.Type.Params, sc)
			bindParams(x.Type.Results, sc)
			walkBlock(x.Body.List, append(scopes, sc))
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "later" && len(x.Args) == 1 {
				if workFn, ok := x.Args[0].(*ast.FuncLit); ok {
					if outer := activeLocaleVars(scopes); len(outer) > 0 {
						checkLaterWork(workFn.Body, outer)
					}
				}
			}
			walkNode(x.Fun, scopes)
			for _, arg := range x.Args {
				walkNode(arg, scopes)
			}
		case *ast.AssignStmt:
			for _, rhs := range x.Rhs {
				walkNode(rhs, scopes)
			}
			cur := scopes[len(scopes)-1]
			for i, lhs := range x.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok || id.Name == "_" {
					continue
				}
				isCat := i < len(x.Rhs) && isLocaleCatalogCall(x.Rhs[i])
				if x.Tok == token.DEFINE {
					cur[id.Name] = isCat
				} else {
					updated := false
					for j := len(scopes) - 1; j >= 0; j-- {
						if _, exists := scopes[j][id.Name]; exists {
							scopes[j][id.Name] = isCat
							updated = true
							break
						}
					}
					if !updated {
						cur[id.Name] = isCat
					}
				}
			}
		case *ast.ValueSpec:
			for _, v := range x.Values {
				walkNode(v, scopes)
			}
			cur := scopes[len(scopes)-1]
			for i, id := range x.Names {
				if id.Name == "_" {
					continue
				}
				cur[id.Name] = i < len(x.Values) && isLocaleCatalogCall(x.Values[i])
			}
		case *ast.IfStmt:
			next := append(scopes, map[string]bool{})
			walkNode(x.Init, next)
			walkNode(x.Cond, next)
			walkNode(x.Body, next)
			walkNode(x.Else, next)
		case *ast.ForStmt:
			next := append(scopes, map[string]bool{})
			walkNode(x.Init, next)
			walkNode(x.Cond, next)
			walkNode(x.Post, next)
			walkNode(x.Body, next)
		case *ast.RangeStmt:
			walkNode(x.X, scopes)
			sc := map[string]bool{}
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
					sc[id.Name] = false
				}
				if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
					sc[id.Name] = false
				}
			}
			walkNode(x.Body, append(scopes, sc))
		case *ast.SwitchStmt:
			next := append(scopes, map[string]bool{})
			walkNode(x.Init, next)
			walkNode(x.Tag, next)
			walkNode(x.Body, next)
		case *ast.TypeSwitchStmt:
			next := append(scopes, map[string]bool{})
			walkNode(x.Init, next)
			walkNode(x.Assign, next)
			walkNode(x.Body, next)
		case *ast.CaseClause:
			for _, e := range x.List {
				walkNode(e, scopes)
			}
			walkBlock(x.Body, append(scopes, map[string]bool{}))
		default:
			ast.Inspect(n, func(child ast.Node) bool {
				if child == n {
					return true
				}
				walkNode(child, scopes)
				return false
			})
		}
	}
	walkBlock = func(stmts []ast.Stmt, scopes []map[string]bool) {
		for _, st := range stmts {
			walkNode(st, scopes)
		}
	}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		sc := map[string]bool{}
		bindParams(fd.Recv, sc)
		bindParams(fd.Type.Params, sc)
		bindParams(fd.Type.Results, sc)
		walkBlock(fd.Body.List, []map[string]bool{sc})
	}
	return violations
}

// TestRotatedElementsDoNotClip keeps clips off rotated elements. The
// renderer moves the mask of a plain clip as a list scrolls, but rasterizes
// a rotated clip's mask again every frame it moves: the fanned covers of the
// updates page clipped so, and scrolling the page fell to about 30 fps. A
// rotated element rounds what it holds instead (an image's own Radius).
func TestRotatedElementsDoNotClip(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "Style" {
			return
		}
		var rotates, clips bool
		for _, arg := range call.Args {
			c, ok := arg.(*ast.CallExpr)
			if !ok {
				continue
			}
			switch pkg, name := selectorCall(c); {
			case pkg == "style" && name == "Rotate":
				rotates = true
			case pkg == "style" && name == "Overflow" && len(c.Args) == 1:
				if sel, ok := c.Args[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "Clip" {
					clips = true
				}
			}
		}
		if rotates && clips {
			t.Errorf("%s: a rotated element clips; its mask is rasterized again every frame it moves", pos)
		}
	})
}
