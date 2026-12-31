package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/resources"
	"golang.org/x/image/font/sfnt"
)

type cachedGoFile struct {
	name string
	src  []byte
	once sync.Once
	fset *token.FileSet
	file *ast.File
	err  error
}

func (f *cachedGoFile) parse(t *testing.T) (*token.FileSet, *ast.File) {
	t.Helper()
	f.once.Do(func() {
		f.fset = token.NewFileSet()
		f.file, f.err = parser.ParseFile(f.fset, f.name, f.src, 0)
	})
	if f.err != nil {
		t.Fatalf("could not parse %s: %v", f.name, f.err)
	}
	return f.fset, f.file
}

var (
	appSrcFilesOnce  sync.Once
	appSrcFiles      []*cachedGoFile
	appSrcFilesErr   error
	appTestFilesOnce sync.Once
	appTestFiles     []*cachedGoFile
	appTestFilesErr  error
)

// appGoFiles returns cached raw sources (and lazily parsed ASTs) for non-test
// or test Go files in internal/app.
func appGoFiles(t *testing.T, tests bool) []*cachedGoFile {
	t.Helper()
	load := func(once *sync.Once, dst *[]*cachedGoFile, dstErr *error) []*cachedGoFile {
		once.Do(func() {
			files, err := filepath.Glob("*.go")
			if err != nil {
				*dstErr = err
				return
			}
			var out []*cachedGoFile
			for _, name := range files {
				if strings.HasSuffix(name, "_test.go") != tests {
					continue
				}
				src, err := os.ReadFile(name)
				if err != nil {
					*dstErr = err
					return
				}
				out = append(out, &cachedGoFile{name: name, src: src})
			}
			*dst = out
		})
		if *dstErr != nil {
			t.Fatal(*dstErr)
		}
		return *dst
	}
	if tests {
		return load(&appTestFilesOnce, &appTestFiles, &appTestFilesErr)
	}
	return load(&appSrcFilesOnce, &appSrcFiles, &appSrcFilesErr)
}

func hasAnyNeedle(src []byte, needles []string) bool {
	if len(needles) == 0 {
		return true
	}
	for _, s := range needles {
		if bytes.Contains(src, []byte(s)) {
			return true
		}
	}
	return false
}

// eachCall visits every call in app package source files: test files only when tests is true, otherwise non-test files only.
// fnName is the enclosing top-level function name, or empty outside a function.
func eachCall(t *testing.T, tests bool, fn func(pos token.Position, fnName string, call *ast.CallExpr)) {
	t.Helper()
	eachCallMatching(t, tests, nil, fn)
}

// eachCallMatching skips parsing files whose raw bytes contain none of needles.
func eachCallMatching(t *testing.T, tests bool, needles []string, fn func(pos token.Position, fnName string, call *ast.CallExpr)) {
	t.Helper()
	for _, cf := range appGoFiles(t, tests) {
		if !hasAnyNeedle(cf.src, needles) {
			continue
		}
		fset, f := cf.parse(t)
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
	eachCallMatching(t, false, []string{"Text", "Button", "Badge", "Label", "Tooltip", "Placeholder", "glassText"}, func(pos token.Position, _ string, call *ast.CallExpr) {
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
			return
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

// The page's TextMuted is too faint on glass. Text there uses glassMuted on clear bars and panelMuted on panels.
func TestGlassAvoidsPageMutedInk(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || path == "lab.go" || strings.HasPrefix(path, "lab_") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		onGlass := func(n ast.Node) (found bool) {
			ast.Inspect(n, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					id, _ := call.Fun.(*ast.Ident)
					found = found || id != nil && (id.Name == "navGlass" || id.Name == "panelGlass")
				}
				return !found
			})
			return found
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var body ast.Node
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Children" && onGlass(sel.X) {
				body = call
			} else if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "openDialog" && onGlass(call) {
				body = call
			}
			if body == nil {
				return true
			}
			ast.Inspect(body, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "TextMuted" {
					t.Errorf("%s: use glassMuted or panelMuted on glass instead of the page's TextMuted", fset.Position(sel.Pos()))
				}
				return true
			})
			return false
		})
	}
}

// Package-level ui.ShapeText lacks the theme font and measures the system font, which previously placed segment text too low.
func TestShapeTextUsesAppFont(t *testing.T) {
	eachCallMatching(t, false, []string{"ShapeText"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "ShapeText" && fnName != "shapeText" {
			t.Errorf("%s: measure text with shapeText instead of ui.ShapeText", pos)
		}
	})
}

// MyGO's Tester shares package state for text layout and window buttons, so running tests in parallel within one process races.
// testall speeds up the suite by sharding across processes.
func TestRootTestsAreNotParallel(t *testing.T) {
	eachCallMatching(t, true, []string{"Parallel"}, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name == "Parallel" && len(call.Args) == 0 {
			t.Errorf("%s: app tests cannot use t.Parallel(); use testall sharding for speed", pos)
		}
	})
}

// Use setForTest for shader switches. A direct assignment restored only at the end leaks on an earlier Fatal.
func TestShaderSwitchesRestore(t *testing.T) {
	for _, cf := range appGoFiles(t, true) {
		if !hasAnyNeedle(cf.src, []string{"ShaderOnCPU", "glassTestClips"}) {
			continue
		}
		fset, f := cf.parse(t)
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

// later already drops its apply callback after a session change, so a generation check inside it is dead code.
// Cleanup placed behind such a check never runs. Work that must finish after a reset uses its own goroutine and post.
func TestLaterCallbacksSkipSessionChecks(t *testing.T) {
	eachCallMatching(t, false, []string{".later("}, func(_ token.Position, fnName string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "later" {
			return
		}
		for _, arg := range call.Args {
			ast.Inspect(arg, func(n ast.Node) bool {
				if inner, ok := n.(*ast.CallExpr); ok {
					if _, name := selectorCall(inner); name == "post" {
						return false
					}
				}
				cmp, ok := n.(*ast.BinaryExpr)
				if !ok || cmp.Op != token.NEQ && cmp.Op != token.EQL {
					return true
				}
				for _, side := range []ast.Expr{cmp.X, cmp.Y} {
					if types.ExprString(side) == "a.gen" {
						t.Errorf("%s: a.later already checks the session; drop %s", fnName, types.ExprString(cmp))
					}
				}
				return true
			})
		}
	})
}

// Use onBack for Back. Shortcuts vary by OS; a macOS text field does not receive a hardcoded Alt+Left.
func TestBackShortcutsUseOnBack(t *testing.T) {
	eachCallMatching(t, false, []string{"KeyBack"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "OnShortcut" || len(call.Args) != 3 {
			return
		}
		if key, ok := call.Args[1].(*ast.SelectorExpr); ok && key.Sel.Name == "KeyBack" && fnName != "onBack" {
			t.Errorf("%s: handle back navigation with onBack", pos)
		}
	})
}

// Settings cards are opaque, so their buttons are not glass: glass there refracts nothing, and its weight follows the chosen material.
// Use settingsQuietButton, settingsTextButton, toolButton, or settingsLink. See design/settings.md.
func TestSettingsCardsAvoidGlassButtons(t *testing.T) {
	// These files belong to Settings but are not named after it. tags.go also holds the tag editor of a manga, which is a panel.
	others := map[string]bool{"tags.go": true, "shelfeditor.go": true, "batchmigrationview.go": true, "trackerlogin.go": true,
		"readermetaclear.go": true, "pagecache.go": true, "serverbackups.go": true, "suwayomirestore.go": true}
	seen := 0
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		file := filepath.Base(pos.Filename)
		if !strings.HasPrefix(file, "settings") && !others[file] || file == "tags.go" && fnName == "tagSheet" {
			return
		}
		seen++
		id, ok := call.Fun.(*ast.Ident)
		if !ok {
			return
		}
		switch id.Name {
		case "softButton", "softButtonLive", "iconPill":
			t.Errorf("%s: %s puts a glass button on a settings card", pos, id.Name)
		case "kitButton", "kitIconButton":
			opts, ok := call.Args[len(call.Args)-1].(*ast.CompositeLit)
			if !ok {
				return
			}
			variant := "btnGlass" // The zero value.
			for _, e := range opts.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "Variant" {
					variant = types.ExprString(kv.Value)
				}
			}
			if variant == "btnGlass" {
				t.Errorf("%s: %s puts a glass button on a settings card", pos, id.Name)
			}
		}
	})
	if seen == 0 {
		t.Fatal("no settings code was checked")
	}
}

// Glass panels and form sheets are already the single glass layer, so buttons inside them must not add another glass layer.
// Use quietButton, textButton, sheetIconButton, or kitButton with a non-glass variant, and panelFailBlock for failures.
// See design/foundations.md.
func TestGlassPanelsAvoidGlassButtons(t *testing.T) {
	excluded := func(name string) bool {
		switch name {
		case "chrome.go", "popmorph.go", "sheetskeleton.go", "kit_surfaces.go", "lab.go":
			return true
		}
		return strings.HasPrefix(name, "lab_")
	}

	panelFiles := map[string]bool{
		"readerpanel.go": true,
		"readerscope.go": true,
	}
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		name := filepath.Base(pos.Filename)
		if excluded(name) {
			return
		}
		if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "panelGlass" || id.Name == "formGlass") {
			panelFiles[name] = true
		}
	})

	seen := 0
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		file := filepath.Base(pos.Filename)
		inScope := panelFiles[file] ||
			(file == "tags.go" && fnName == "tagSheet") ||
			(file == "settings_controls.go" && (fnName == "pickButton" || fnName == "pickButtonAt" || fnName == "pickButtonAtLive"))
		if !inScope {
			return
		}
		seen++
		id, ok := call.Fun.(*ast.Ident)
		if !ok {
			return
		}
		switch id.Name {
		case "glassButton", "softButton", "softButtonLive", "iconPill", "failBlock", "failBlockCentered":
			t.Errorf("%s: %s puts a glass button inside a glass panel (%s)", pos, id.Name, fnName)
		case "kitButton", "kitIconButton":
			opts, ok := call.Args[len(call.Args)-1].(*ast.CompositeLit)
			if !ok {
				return
			}
			variant := "btnGlass" // The zero value.
			for _, e := range opts.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "Variant" {
					variant = types.ExprString(kv.Value)
				}
			}
			if variant == "btnGlass" {
				t.Errorf("%s: %s puts a glass button inside a glass panel (%s)", pos, id.Name, fnName)
			}
		}
	})
	if seen == 0 {
		t.Fatal("no glass panel code was checked")
	}
}

// Use toggle for switches. ui.Switch hardcodes a white thumb, which blends into the near-white active accent in dark mode.
// Use settings_kit.go primitives for settings groups, errors, and loading: settingsSection, settingsProblem, and settingsLoading.
// This keeps the same state looking consistent across settings panes. See design/settings.md.
func TestSettingsPagesUseKit(t *testing.T) {
	settingsKitPrimitive := func(name string) bool {
		switch name {
		case "settingsSection", "settingsSectionTip", "settingsBusySection", "settingsBusySectionTip", "settingsLiveSection", "settingsLiveSectionWith",
			"settingsLoading", "settingsProblem", "settingsListTile",
			"settingsNote", "settingsLink", "settingsLinkLive",
			"settingsForm", "settingsTile", "settingRow", "settingRowLive", "settingRowLiveWith",
			"settingLine", "settingSwitch", "settingSwitchTip", "settingPick", "settingPickTip", "settingText",
			"settingsConfirmRow", "settingsConfirmActions":
			return true
		}
		return false
	}
	excluded := func(name string) bool {
		return name == "lab.go" || strings.HasPrefix(name, "lab_") || name == "batchmigrationview.go"
	}

	settingsFiles := map[string]bool{}
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		name := filepath.Base(pos.Filename)
		if excluded(name) {
			return
		}
		if strings.HasPrefix(name, "settings") || name == "suwayomirestore.go" {
			settingsFiles[name] = true
			return
		}
		if id, ok := call.Fun.(*ast.Ident); ok && settingsKitPrimitive(id.Name) {
			settingsFiles[name] = true
		}
	})

	scanned := make([]string, 0, len(settingsFiles))
	for name := range settingsFiles {
		scanned = append(scanned, name)
	}
	slices.Sort(scanned)
	t.Logf("checked settings kit files: %v", scanned)

	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if !settingsFiles[filepath.Base(pos.Filename)] {
			return
		}
		if msg := checkSettingsKitCall(pos, call); msg != "" {
			t.Error(msg)
		}
	})

	for _, cf := range appGoFiles(t, false) {
		if !settingsFiles[filepath.Base(cf.name)] {
			continue
		}
		fset, file := cf.parse(t)
		for _, msg := range checkSettingsMutedText(fset, file) {
			t.Error(msg)
		}
	}

	t.Run("rejects empty title with busy callback", func(t *testing.T) {
		const src = `package app
func bad(busy func() bool, body func()) {
	settingsBusySection("", "", busy, body)
	settingsLiveSection("", nil, busy, body)
}
func ok(title string, busy func() bool, body func()) {
	settingsBusySection("", "", nil, body)
	settingsBusySection(title, "", busy, body)
	settingsLiveSection(title, nil, busy, body)
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_settings.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		var errs []string
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if msg := checkSettingsKitCall(fset.Position(call.Pos()), call); msg != "" {
					errs = append(errs, msg)
				}
			}
			return true
		})
		if len(errs) != 2 {
			t.Fatalf("expected 2 empty-title busy errors, got %d: %v", len(errs), errs)
		}
	})

	t.Run("rejects direct TextMuted outside mutedTextColor", func(t *testing.T) {
		const src = `package app
func mutedTextColor(tk uiTokens) style.Color {
	if tk.HighContrast {
		return tk.InkMuted
	}
	return style.Palette.TextMuted
}
func bad(t *ui.Theme) {
	_ = style.Palette.TextMuted
	_ = s.Palette.TextMuted
	_ = t.TextMuted
}
func ok(tk uiTokens) {
	_ = mutedTextColor(tk)
	_ = mutedTextStyle(tk)
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_settings_muted.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		errs := checkSettingsMutedText(fset, f)
		if len(errs) != 3 {
			t.Fatalf("expected 3 direct TextMuted errors, got %d: %v", len(errs), errs)
		}
	})

	t.Run("rejects bare layout containers in settings section", func(t *testing.T) {
		const src = `package app
func bad(cond func() bool) {
	settingsSection("", "", func() {
		ui.Column().Style(style.Gap(12)).Children(func() {})
	})
	settingsBusySection("Title", "", nil, func() {
		ui.Row().Children(func() {})
	})
	settingsLiveSection("Title", nil, nil, func() {
		if cond() {
			col := ui.Column()
			_ = col
		}
	})
	settingsSectionTip("Title", nil, func() {
		settingsShow(cond, func() {
			ui.Column().Children(func() {})
		})
	})
	settingsBusySectionTip("Title", nil, nil, func() {
		ui.Show(cond, func() {
			ui.Row().Children(func() {})
		})
	})
	settingsLiveSectionWith("Title", nil, nil, nil, func() {
		ui.Column().Key("k").Style(style.Gap(8)).Children(func() {})
	})
}
func ok(cond func() bool) {
	settingsSection("", "", func() {
		settingsTile().Style(style.Gap(12)).Children(func() {
			ui.Column().Children(func() {})
			ui.Row().Children(func() {})
		})
		ui.Column().Key("k").Children(func() {
			settingRow("Keyed", "", nil)
		})
		settingsShow(cond, func() {
			settingsTile().Children(func() {
				ui.Row().Children(func() {})
			})
		})
		ui.Show(cond, func() {
			settingRow("Label", "", func() {
				ui.Row().Children(func() {})
			})
		})
	})
	settingsBare(func() {
		ui.Column().Children(func() {})
		settingRow("Bare", "", nil)
	})
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_settings_bare.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		var errs []string
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if msg := checkSettingsKitCall(fset.Position(call.Pos()), call); msg != "" {
					errs = append(errs, msg)
				}
			}
			return true
		})
		if len(errs) != 6 {
			t.Fatalf("expected 6 bare section container errors, got %d: %v", len(errs), errs)
		}
	})
}

// checkSettingsMutedText forbids direct .TextMuted selector accesses in Settings files outside mutedTextColor.
func checkSettingsMutedText(fset *token.FileSet, file *ast.File) []string {
	var errs []string
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "mutedTextColor" {
			continue
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "TextMuted" {
				errs = append(errs, fmt.Sprintf("%s: use mutedTextColor(tk) or mutedTextStyle(tk) in Settings instead of direct .TextMuted", fset.Position(sel.Pos())))
			}
			return true
		})
	}
	return errs
}

func checkSettingsKitCall(pos token.Position, call *ast.CallExpr) string {
	if id, ok := call.Fun.(*ast.Ident); ok {
		if id.Name == "sectionHead" || id.Name == "problemLine" {
			return pos.String() + ": use settingsSection or settingsProblem in Settings, not " + id.Name
		}
		if (id.Name == "settingsBusySection" || id.Name == "settingsLiveSection") && len(call.Args) >= 3 {
			if isEmptyStringLit(call.Args[0]) && !isNilIdent(call.Args[2]) {
				return pos.String() + ": " + id.Name + " with a non-nil busy callback requires a non-empty title"
			}
		}
		if body := settingsSectionBody(call); body != nil {
			if bare := findBareSectionContainer(body.Body.List); bare != "" {
				return pos.String() + ": " + id.Name + " places bare " + bare + " at top level; wrap it in settingsTile or a settings row primitive"
			}
		}
	}
	// Use a bare spinner only inline, beside a button or group title. Use settingsLoading for a group-sized placeholder.
	if _, name := selectorCall(call); name == "Margin" {
		if inner, ok := call.Fun.(*ast.SelectorExpr).X.(*ast.CallExpr); ok {
			if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "spinner" {
				return pos.String() + ": use settingsLoading as the loading placeholder in Settings"
			}
		}
	}
	return ""
}

func isEmptyStringLit(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, err := strconv.Unquote(lit.Value)
	return err == nil && s == ""
}

func isNilIdent(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "nil"
}

func settingsSectionBody(call *ast.CallExpr) *ast.FuncLit {
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return nil
	}
	var bodyIdx int
	switch id.Name {
	case "settingsSection", "settingsSectionTip":
		bodyIdx = 2
	case "settingsBusySection", "settingsBusySectionTip", "settingsLiveSection":
		bodyIdx = 3
	case "settingsLiveSectionWith":
		bodyIdx = 4
	default:
		return nil
	}
	if len(call.Args) <= bodyIdx {
		return nil
	}
	fn, _ := call.Args[bodyIdx].(*ast.FuncLit)
	return fn
}

func findBareSectionContainer(stmts []ast.Stmt) string {
	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.ExprStmt:
			if name := bareLayoutExpr(s.X); name != "" {
				return name
			}
			if call, ok := s.X.(*ast.CallExpr); ok {
				if inner := transparentSectionWrapperBody(call); inner != nil {
					if name := findBareSectionContainer(inner.Body.List); name != "" {
						return name
					}
				}
			}
		case *ast.AssignStmt:
			for _, rhs := range s.Rhs {
				if name := bareLayoutExpr(rhs); name != "" {
					return name
				}
			}
		case *ast.DeclStmt:
			if gd, ok := s.Decl.(*ast.GenDecl); ok {
				for _, spec := range gd.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, val := range vs.Values {
							if name := bareLayoutExpr(val); name != "" {
								return name
							}
						}
					}
				}
			}
		case *ast.BlockStmt:
			if name := findBareSectionContainer(s.List); name != "" {
				return name
			}
		case *ast.IfStmt:
			if name := findBareSectionContainer(s.Body.List); name != "" {
				return name
			}
			if s.Else != nil {
				if name := findBareSectionContainer([]ast.Stmt{s.Else}); name != "" {
					return name
				}
			}
		case *ast.ForStmt:
			if name := findBareSectionContainer(s.Body.List); name != "" {
				return name
			}
		case *ast.RangeStmt:
			if name := findBareSectionContainer(s.Body.List); name != "" {
				return name
			}
		case *ast.SwitchStmt:
			if name := findBareSectionContainer(s.Body.List); name != "" {
				return name
			}
		case *ast.TypeSwitchStmt:
			if name := findBareSectionContainer(s.Body.List); name != "" {
				return name
			}
		case *ast.CaseClause:
			if name := findBareSectionContainer(s.Body); name != "" {
				return name
			}
		}
	}
	return ""
}

// bareLayoutExpr reports a bare ui.Column or ui.Row call chain at the top level of a settings section.
// A pure keyed reconciliation wrapper like ui.Column().Key(k).Children(func() { settingRow(...) })
// with no Style calls is allowed as long as its children do not themselves place bare layout/text directly.
func bareLayoutExpr(expr ast.Expr) string {
	var hasKey, hasStyle bool
	var childrenBody *ast.FuncLit
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok {
			return ""
		}
		if pkg, name := selectorCall(call); pkg == "ui" && (name == "Column" || name == "Row") {
			if hasKey && !hasStyle && childrenBody != nil {
				return findBareSectionContainer(childrenBody.Body.List)
			}
			return "ui." + name
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		switch sel.Sel.Name {
		case "Key":
			hasKey = true
		case "Style":
			hasStyle = true
		case "Children":
			if len(call.Args) == 1 {
				childrenBody, _ = call.Args[0].(*ast.FuncLit)
			}
		}
		cur = sel.X
	}
}

func transparentSectionWrapperBody(call *ast.CallExpr) *ast.FuncLit {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		switch fun.Name {
		case "settingsShow", "settingsDynamicOn":
			if len(call.Args) >= 2 {
				fn, _ := call.Args[1].(*ast.FuncLit)
				return fn
			}
		case "settingsSub":
			if len(call.Args) >= 1 {
				fn, _ := call.Args[0].(*ast.FuncLit)
				return fn
			}
		}
	case *ast.SelectorExpr:
		if pkg, name := selectorCall(call); pkg == "ui" {
			switch name {
			case "Show", "DynamicOn":
				if len(call.Args) >= 2 {
					fn, _ := call.Args[1].(*ast.FuncLit)
					return fn
				}
			case "Dynamic":
				if len(call.Args) >= 1 {
					fn, _ := call.Args[0].(*ast.FuncLit)
					return fn
				}
			}
		}
	}
	return nil
}

// Use spinner for consistent loading indicators (Kubai's loader icon); ui.Spinner is MyGO's built-in twelve-spoke spinner.
func TestSpinnersUseKubaiLoader(t *testing.T) {
	eachCallMatching(t, false, []string{"Spinner"}, func(pos token.Position, _ string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "Spinner" {
			t.Errorf("%s uses ui.Spinner directly; use spinner for loading indicators", pos)
		}
	})
}

func TestSwitchesUseToggle(t *testing.T) {
	eachCallMatching(t, false, []string{"Switch"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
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
	eachCallMatching(t, false, []string{"Slider"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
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
	eachCallMatching(t, false, []string{"TextInput", "TextArea", "NumberInput", "DecimalInput", "DateInput"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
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
	eachCallMatching(t, false, []string{"Background"}, func(pos token.Position, _ string, call *ast.CallExpr) {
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
	eachCallMatching(t, false, []string{"Decode"}, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "image" && name == "Decode" && fnName != "decodeImage" {
			t.Errorf("%s calls image.Decode directly; use decodeImage", pos)
		}
	})
}

// Use decodePage, decodePageScaled and makeCover for MyGO full-image decoding (such as ui.DecodeBitmap); they check the pixel limit first.
// Passing a function as a value, for example to readCover, also counts. Check selectors, not just calls.
func TestBitmapDecodeGoesThroughLimit(t *testing.T) {
	allowed := map[string]bool{"decodePage": true, "decodePageScaled": true, "makeCover": true}
	for _, cf := range appGoFiles(t, false) {
		if !hasAnyNeedle(cf.src, []string{"Decode"}) {
			continue
		}
		fset, f := cf.parse(t)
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
		// Persisted user preference ("off" / ""), not a localized UI string.
		"config.ChapterNotice": true,
	}
	files := appGoFiles(t, false)
	parsed := make([]*ast.File, 0, len(files))
	var fsets []*token.FileSet
	for _, cf := range files {
		fset, f := cf.parse(t)
		fsets = append(fsets, fset)
		parsed = append(parsed, f)
	}
	asyncFuncs := asyncWrapperFuncs(parsed)
	for i, f := range parsed {
		for _, v := range storedLocaleFieldViolations(fsets[i], f, allowed) {
			t.Error(v)
		}
		for _, v := range laterLocaleCaptureViolations(fsets[i], f, asyncFuncs) {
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
type asyncOpts struct {
	unsure func()
}
func (a *app) clearCovers(done func(error)) {
	a.later(func() func() {
		return func() { done(nil) }
	})
}
func (a *app) resumeWork(o *asyncOpts) {
	a.clearCovers(func(error) {
		o.unsure()
	})
}
func (a *app) syncRun(fn func()) {
	fn()
}
func (a *app) sameName(fn func()) {
	a.later(func() func() {
		return func() { fn() }
	})
}
func sameName(fn func()) {
	fn()
}
func (a *app) badLater() {
	m := a.messages()
	a.later(func() func() {
		return func() {
			a.fail(m.LibraryAddFailed(""))
		}
	})
}
func (a *app) badHelperReturnLater() {
	m := a.messages()
	a.later(func() func() {
		return helper(m.ReaderPageFetchFailed(1, ""))
	})
}
func (a coverActions) badFieldCaptureLater() {
	m := a.messages
	a.later(func() func() {
		return a.notice(m.LibraryCoverSaved())
	})
}
func (a *app) badAsyncCallbackCapture() {
	m := a.messages()
	a.clearCovers(func(err error) {
		a.fail(storageError(m, err))
	})
}
func (a *app) badAsyncStructCallbackCapture() {
	m := a.messages()
	a.resumeWork(&asyncOpts{
		unsure: func() { a.say(m.WorkResumeUnsure()) },
	})
}
func (a *app) goodAsyncCallbackReeval() {
	m := a.messages()
	_ = m
	a.clearCovers(func(err error) {
		a.fail(storageError(a.messages(), err))
	})
	a.resumeWork(&asyncOpts{
		unsure: func() { a.say(a.messages().WorkResumeUnsure()) },
	})
}
func (a *app) badSameNameMethodCapture() {
	m := a.messages()
	a.sameName(func() {
		_ = m.LibraryAddFailed("")
	})
}
func (a *app) goodSameNameFuncCapture() {
	m := a.messages()
	sameName(func() {
		_ = m.LibraryAddFailed("")
	})
}
func (a *app) goodSyncClosureCapture() {
	m := a.messages()
	a.syncRun(func() {
		_ = m.LibraryAddFailed("")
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
func (a *app) goodShadowedActionMessageLater() {
	m := a.messages()
	_ = m
	a.later(func() func() {
		return helper(func(m locales.Messages) string {
			return m.ReaderPageSaved()
		})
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
		synthAsync := asyncWrapperFuncs([]*ast.File{f})
		laterViolations := laterLocaleCaptureViolations(checkSet, f, synthAsync)
		if len(laterViolations) != 6 {
			t.Fatalf("expected 6 async locale capture violations, got %d: %v", len(laterViolations), laterViolations)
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

func isLocaleCatalogExpr(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if sel.Sel.Name == "messages" && len(e.Args) == 0 {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == "locales" && sel.Sel.Name == "In"
	case *ast.SelectorExpr:
		return e.Sel.Name == "messages"
	}
	return false
}

func isLocaleCatalogType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "locales" && sel.Sel.Name == "Messages"
}

func walkScoped(n ast.Node, scopes []map[string]bool, trackCatalog bool, visit func(ast.Node, []map[string]bool) bool) {
	if n == nil || !visit(n, scopes) {
		return
	}
	bindParams := func(fl *ast.FieldList, sc map[string]bool) {
		if fl == nil {
			return
		}
		for _, field := range fl.List {
			isCat := trackCatalog && isLocaleCatalogType(field.Type)
			for _, name := range field.Names {
				if name.Name != "_" {
					sc[name.Name] = isCat
				}
			}
		}
	}
	switch x := n.(type) {
	case *ast.FuncDecl:
		if x.Body == nil {
			return
		}
		sc := map[string]bool{}
		bindParams(x.Recv, sc)
		bindParams(x.Type.Params, sc)
		bindParams(x.Type.Results, sc)
		next := append(scopes, sc)
		for _, st := range x.Body.List {
			walkScoped(st, next, trackCatalog, visit)
		}
	case *ast.FuncLit:
		sc := map[string]bool{}
		bindParams(x.Type.Params, sc)
		bindParams(x.Type.Results, sc)
		next := append(scopes, sc)
		for _, st := range x.Body.List {
			walkScoped(st, next, trackCatalog, visit)
		}
	case *ast.BlockStmt:
		next := append(scopes, map[string]bool{})
		for _, st := range x.List {
			walkScoped(st, next, trackCatalog, visit)
		}
	case *ast.IfStmt:
		next := append(scopes, map[string]bool{})
		walkScoped(x.Init, next, trackCatalog, visit)
		walkScoped(x.Cond, next, trackCatalog, visit)
		walkScoped(x.Body, next, trackCatalog, visit)
		walkScoped(x.Else, next, trackCatalog, visit)
	case *ast.ForStmt:
		next := append(scopes, map[string]bool{})
		walkScoped(x.Init, next, trackCatalog, visit)
		walkScoped(x.Cond, next, trackCatalog, visit)
		walkScoped(x.Post, next, trackCatalog, visit)
		walkScoped(x.Body, next, trackCatalog, visit)
	case *ast.RangeStmt:
		walkScoped(x.X, scopes, trackCatalog, visit)
		sc := map[string]bool{}
		if x.Tok == token.DEFINE {
			for _, lhs := range []ast.Expr{x.Key, x.Value} {
				if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
					sc[id.Name] = false
				}
			}
		} else {
			walkScoped(x.Key, scopes, trackCatalog, visit)
			walkScoped(x.Value, scopes, trackCatalog, visit)
		}
		walkScoped(x.Body, append(scopes, sc), trackCatalog, visit)
	case *ast.SwitchStmt:
		next := append(scopes, map[string]bool{})
		walkScoped(x.Init, next, trackCatalog, visit)
		walkScoped(x.Tag, next, trackCatalog, visit)
		walkScoped(x.Body, next, trackCatalog, visit)
	case *ast.TypeSwitchStmt:
		next := append(scopes, map[string]bool{})
		walkScoped(x.Init, next, trackCatalog, visit)
		walkScoped(x.Assign, next, trackCatalog, visit)
		walkScoped(x.Body, next, trackCatalog, visit)
	case *ast.CaseClause:
		for _, e := range x.List {
			walkScoped(e, scopes, trackCatalog, visit)
		}
		next := append(scopes, map[string]bool{})
		for _, st := range x.Body {
			walkScoped(st, next, trackCatalog, visit)
		}
	case *ast.AssignStmt:
		for _, rhs := range x.Rhs {
			walkScoped(rhs, scopes, trackCatalog, visit)
		}
		cur := scopes[len(scopes)-1]
		for i, lhs := range x.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok {
				walkScoped(lhs, scopes, trackCatalog, visit)
				continue
			}
			if id.Name == "_" {
				continue
			}
			isCat := trackCatalog && i < len(x.Rhs) && isLocaleCatalogExpr(x.Rhs[i])
			if x.Tok == token.DEFINE {
				cur[id.Name] = isCat
			} else if trackCatalog {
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
			} else {
				walkScoped(lhs, scopes, trackCatalog, visit)
			}
		}
	case *ast.ValueSpec:
		for _, v := range x.Values {
			walkScoped(v, scopes, trackCatalog, visit)
		}
		cur := scopes[len(scopes)-1]
		for i, id := range x.Names {
			if id.Name != "_" {
				cur[id.Name] = trackCatalog && i < len(x.Values) && isLocaleCatalogExpr(x.Values[i])
			}
		}
	case *ast.SelectorExpr:
		walkScoped(x.X, scopes, trackCatalog, visit)
	case *ast.KeyValueExpr:
		walkScoped(x.Value, scopes, trackCatalog, visit)
	default:
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walkScoped(child, scopes, trackCatalog, visit)
			return false
		})
	}
}

func activeLocaleVars(scopes []map[string]bool) map[string]bool {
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

func isActiveLocaleVar(scopes []map[string]bool, name string) bool {
	for i := len(scopes) - 1; i >= 0; i-- {
		if v, ok := scopes[i][name]; ok {
			return v
		}
	}
	return false
}

type asyncFuncKey struct {
	method bool
	name   string
}

func asyncCallKey(call *ast.CallExpr) (asyncFuncKey, bool) {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return asyncFuncKey{method: false, name: fn.Name}, true
	case *ast.SelectorExpr:
		return asyncFuncKey{method: true, name: fn.Sel.Name}, true
	}
	return asyncFuncKey{}, false
}

// asyncWrapperFuncs discovers top-level functions and methods that schedule asynchronous work
// (directly or transitively calling later/bangumiLater) so callbacks passed to them can be checked
// for stale outer locales.Messages captures without flagging synchronous closures.
func asyncWrapperFuncs(files []*ast.File) map[asyncFuncKey]bool {
	directCalls := map[asyncFuncKey][]asyncFuncKey{}
	hasCallbackParam := map[asyncFuncKey]bool{}
	structHasFunc := map[string]bool{}

	for _, f := range files {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					continue
				}
				for _, field := range st.Fields.List {
					if _, ok := field.Type.(*ast.FuncType); ok {
						structHasFunc[ts.Name.Name] = true
						break
					}
				}
			}
		}
	}

	isCallbackType := func(expr ast.Expr) bool {
		if _, ok := expr.(*ast.FuncType); ok {
			return true
		}
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
		}
		if id, ok := expr.(*ast.Ident); ok && structHasFunc[id.Name] {
			return true
		}
		return false
	}

	for _, f := range files {
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			key := asyncFuncKey{method: fd.Recv != nil, name: fd.Name.Name}
			if fd.Type.Params != nil {
				for _, field := range fd.Type.Params.List {
					if isCallbackType(field.Type) {
						hasCallbackParam[key] = true
						break
					}
				}
			}
			var calls []asyncFuncKey
			var walkBody func(n ast.Node)
			walkBody = func(n ast.Node) {
				if n == nil {
					return
				}
				if _, ok := n.(*ast.FuncLit); ok {
					return
				}
				if _, ok := n.(*ast.GoStmt); ok {
					calls = append(calls, asyncFuncKey{method: true, name: "later"})
					return
				}
				if c, ok := n.(*ast.CallExpr); ok {
					if ck, ok := asyncCallKey(c); ok {
						calls = append(calls, ck)
					}
				}
				ast.Inspect(n, func(child ast.Node) bool {
					if child == n {
						return true
					}
					walkBody(child)
					return false
				})
			}
			walkBody(fd.Body)
			directCalls[key] = append(directCalls[key], calls...)
		}
	}

	async := map[asyncFuncKey]bool{
		{method: true, name: "later"}:        true,
		{method: true, name: "bangumiLater"}: true,
	}
	for {
		changed := false
		for key, calls := range directCalls {
			if async[key] {
				continue
			}
			for _, ck := range calls {
				if async[ck] {
					async[key] = true
					changed = true
					break
				}
			}
		}
		if !changed {
			break
		}
	}

	out := map[asyncFuncKey]bool{}
	for key := range async {
		if key.name != "later" && key.name != "bangumiLater" && hasCallbackParam[key] {
			out[key] = true
		}
	}
	return out
}

func laterLocaleCaptureViolations(fset *token.FileSet, f *ast.File, asyncFuncs map[asyncFuncKey]bool) []string {
	var violations []string
	checkReturnExpr := func(expr ast.Expr, scopes []map[string]bool) {
		walkScoped(expr, scopes, false, func(n ast.Node, sc []map[string]bool) bool {
			if id, ok := n.(*ast.Ident); ok && isActiveLocaleVar(sc, id.Name) {
				violations = append(violations, fmt.Sprintf("%s references locale catalog %q captured before a.later in returned UI callback/result; evaluate a.messages() on the UI thread instead", fset.Position(id.Pos()), id.Name))
			}
			return true
		})
	}
	checkAsyncCallback := func(callee string, fn *ast.FuncLit, outer map[string]bool) {
		walkScoped(fn, []map[string]bool{outer}, false, func(n ast.Node, sc []map[string]bool) bool {
			if id, ok := n.(*ast.Ident); ok && isActiveLocaleVar(sc, id.Name) {
				violations = append(violations, fmt.Sprintf("%s references locale catalog %q captured before async call %s; evaluate a.messages() when the callback runs instead", fset.Position(id.Pos()), id.Name, callee))
			}
			return true
		})
	}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		walkScoped(fd, nil, true, func(n ast.Node, scopes []map[string]bool) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			key, ok := asyncCallKey(call)
			if !ok {
				return true
			}
			outer := activeLocaleVars(scopes)
			if len(outer) == 0 {
				return true
			}
			if key.method && (key.name == "later" || key.name == "bangumiLater") && len(call.Args) == 1 {
				workFn, ok := call.Args[0].(*ast.FuncLit)
				if !ok {
					return true
				}
				walkScoped(workFn.Body, []map[string]bool{outer}, false, func(wn ast.Node, wsc []map[string]bool) bool {
					switch x := wn.(type) {
					case *ast.FuncLit:
						return false
					case *ast.ReturnStmt:
						for _, res := range x.Results {
							checkReturnExpr(res, wsc)
						}
						return false
					}
					return true
				})
				return true
			}
			if asyncFuncs[key] {
				for _, arg := range call.Args {
					ast.Inspect(arg, func(an ast.Node) bool {
						if fn, ok := an.(*ast.FuncLit); ok {
							checkAsyncCallback(key.name, fn, outer)
							return false
						}
						return true
					})
				}
			}
			return true
		})
	}
	return violations
}

// TestRotatedElementsDoNotClip keeps clips off rotated elements. The
// renderer moves the mask of a plain clip as a list scrolls, but rasterizes
// a rotated clip's mask again every frame it moves: the fanned covers of the
// updates page clipped so, and scrolling the page fell to about 30 fps. A
// rotated element rounds what it holds instead (an image's own Radius).
func TestRotatedElementsDoNotClip(t *testing.T) {
	eachCallMatching(t, false, []string{"Rotate"}, func(pos token.Position, _ string, call *ast.CallExpr) {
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

// settingsSub and settingsBare propagate nesting and bare-row state via package-level counters during synchronous builds.
// Direct ui.DynamicOn, ui.Show, or ui.Dynamic calls inside their closures lose that context on later rebuilds; use settingsDynamicOn or settingsShow instead.
func TestSettingsSubAndBarePreserveDynamicContext(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "lab.go" || strings.HasPrefix(name, "lab_") || name == "settings_kit.go" {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, msg := range checkSettingsDynamicContext(fset, f) {
			t.Error(msg)
		}
	}

	t.Run("rejects raw ui dynamic calls inside settingsSub and settingsBare", func(t *testing.T) {
		const src = `package app
import "github.com/egoist/mygo/ui"
func bad(cond func() bool, read func() int, body func()) {
	settingsSub(func() {
		ui.DynamicOn(read, func(int) { body() })
		ui.Show(cond, body)
		ui.Dynamic(body)
	})
	settingsBare(func() {
		ui.DynamicOn[int](read, func(int) { body() })
		ui.Show(cond, body)
		ui.Dynamic(body)
	})
}
func ok(cond func() bool, read func() int, body func()) {
	ui.DynamicOn(read, func(int) { body() })
	ui.Show(cond, body)
	ui.Dynamic(body)
	settingsSub(func() {
		settingsDynamicOn(read, func(int) { body() })
		settingsShow(cond, body)
	})
	settingsBare(func() {
		settingsDynamicOn(read, func(int) { body() })
		settingsShow(cond, body)
	})
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_settings_dynamic.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		errs := checkSettingsDynamicContext(fset, f)
		if len(errs) != 6 {
			t.Fatalf("expected 6 dynamic-context errors, got %d: %v", len(errs), errs)
		}
	})
}

func checkSettingsDynamicContext(fset *token.FileSet, f *ast.File) []string {
	var errs []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || (id.Name != "settingsSub" && id.Name != "settingsBare") {
			return true
		}
		for _, arg := range call.Args {
			ast.Inspect(arg, func(inner ast.Node) bool {
				ic, ok := inner.(*ast.CallExpr)
				if !ok {
					return true
				}
				pkg, name := unwrapSelectorCall(ic)
				if pkg != "ui" {
					return true
				}
				switch name {
				case "DynamicOn", "Dynamic":
					errs = append(errs, fmt.Sprintf("%s: use settingsDynamicOn instead of ui.%s inside %s so nesting and bare-row context are preserved across rebuilds", fset.Position(ic.Pos()), name, id.Name))
				case "Show":
					errs = append(errs, fmt.Sprintf("%s: use settingsShow instead of ui.Show inside %s so nesting and bare-row context are preserved across rebuilds", fset.Position(ic.Pos()), id.Name))
				}
				return true
			})
		}
		return false
	})
	return errs
}

func unwrapSelectorCall(call *ast.CallExpr) (pkg, name string) {
	fun := call.Fun
	switch x := fun.(type) {
	case *ast.IndexExpr:
		fun = x.X
	case *ast.IndexListExpr:
		fun = x.X
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		pkg = id.Name
	}
	return pkg, sel.Sel.Name
}
