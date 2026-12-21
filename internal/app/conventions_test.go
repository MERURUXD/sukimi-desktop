package app

import (
	"encoding/json"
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
	settingsKitPrimitive := func(name string) bool {
		switch name {
		case "settingsSection", "settingsBusySection", "settingsLiveSection",
			"settingsLoading", "settingsProblem", "settingsListTile",
			"settingsNote", "settingsLink", "settingsLinkLive",
			"settingsForm", "settingsTile", "settingRow", "settingRowLive",
			"settingLine", "settingSwitch", "settingPick", "settingText",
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

	fset := token.NewFileSet()
	for _, name := range scanned {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", name, err)
		}
		for _, msg := range checkSettingsFile(fset, f) {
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
		errs := checkSettingsFile(fset, f)
		if len(errs) != 2 {
			t.Fatalf("expected 2 empty-title busy errors, got %d: %v", len(errs), errs)
		}
	})

	t.Run("rejects settingsProblem after section form", func(t *testing.T) {
		const src = `package app
func bad(msg string, show bool) {
	settingsBusySection("Title", "", func() bool { return false }, func() {
		settingsForm(func() {})
		ui.DynamicOn(func() string { return msg }, func(s string) {
			if s != "" {
				settingsProblem(s, nil)
			}
		})
	})
	settingsSection("Title", "", func() {
		settingsTile().Children(func() {})
		settingsProblem(msg, nil)
	})
}
func ok(msg string) {
	settingsBusySection("Title", "", func() bool { return false }, func() {
		ui.DynamicOn(func() string { return msg }, func(s string) {
			if s != "" {
				settingsProblem(s, nil)
			}
		})
		settingsForm(func() {})
	})
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_problem_order.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		errs := checkSettingsFile(fset, f)
		if len(errs) != 2 {
			t.Fatalf("expected 2 problem-after-form errors, got %d: %v", len(errs), errs)
		}
	})

	t.Run("rejects multiple unconditional settingsSolidButton in one section", func(t *testing.T) {
		const src = `package app
func bad(do func()) {
	settingsSection("Title", "", func() {
		settingsTile().Children(func() {
			settingsSolidButton("a", "A", false, do)
		})
		settingsTile().Children(func() {
			settingsSolidButtonLive("b", func() string { return "B" }, func() bool { return false }, do)
		})
	})
}
func ok(cond bool, do func()) {
	settingsSection("Title", "", func() {
		settingsTile().Children(func() {
			if cond {
				settingsSolidButton("a", "A", false, do)
			} else {
				settingsSolidButton("b", "B", false, do)
			}
		})
		ui.Show(func() bool { return cond }, func() {
			settingsSolidButton("c", "C", false, do)
		})
	})
}
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic_solid_buttons.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		errs := checkSettingsFile(fset, f)
		if len(errs) != 1 {
			t.Fatalf("expected 1 multiple-solid-button error, got %d: %v", len(errs), errs)
		}
	})
}

func checkSettingsFile(fset *token.FileSet, f *ast.File) []string {
	var errs []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		pos := fset.Position(call.Pos())
		if msg := checkSettingsKitCall(pos, call); msg != "" {
			errs = append(errs, msg)
		}
		if body := settingsSectionBody(call); body != nil {
			errs = append(errs, checkSettingsSectionBody(fset, pos, body)...)
		}
		return true
	})
	return errs
}

func settingsSectionBody(call *ast.CallExpr) *ast.BlockStmt {
	id, ok := call.Fun.(*ast.Ident)
	if !ok || len(call.Args) == 0 {
		return nil
	}
	switch id.Name {
	case "settingsSection", "settingsBusySection", "settingsLiveSection", "section":
	default:
		return nil
	}
	fn, ok := call.Args[len(call.Args)-1].(*ast.FuncLit)
	if !ok {
		return nil
	}
	return fn.Body
}

func checkSettingsSectionBody(fset *token.FileSet, sectionPos token.Position, body *ast.BlockStmt) []string {
	var errs []string
	seenForm := false
	for _, stmt := range body.List {
		if seenForm {
			if probPos, ok := firstProblemCallPos(stmt); ok {
				errs = append(errs, fset.Position(probPos).String()+": settingsProblem must appear at the start of the section, not after an inline form")
			}
		}
		if stmtHasSectionForm(stmt) {
			seenForm = true
		}
	}
	if buttons := unconditionalSolidButtons(body.List); len(buttons) > 1 {
		errs = append(errs, sectionPos.String()+": section unconditionally declares multiple settingsSolidButton calls (at "+fset.Position(buttons[0]).String()+" and "+fset.Position(buttons[1]).String()+")")
	}
	return errs
}

func stmtHasSectionForm(stmt ast.Stmt) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok {
			if id.Name == "settingsForm" || id.Name == "settingsTile" || strings.HasSuffix(id.Name, "Form") {
				found = true
				return false
			}
		}
		if _, name := selectorCall(call); strings.HasSuffix(name, "Form") {
			found = true
			return false
		}
		return true
	})
	return found
}

func firstProblemCallPos(stmt ast.Stmt) (token.Pos, bool) {
	var pos token.Pos
	ast.Inspect(stmt, func(n ast.Node) bool {
		if pos.IsValid() {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "settingsProblem" || id.Name == "saveProblem") {
			pos = call.Pos()
			return false
		}
		return true
	})
	return pos, pos.IsValid()
}

func unconditionalSolidButtons(stmts []ast.Stmt) []token.Pos {
	var out []token.Pos
	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.ExprStmt:
			out = append(out, unconditionalSolidButtonsInExpr(s.X)...)
		case *ast.BlockStmt:
			out = append(out, unconditionalSolidButtons(s.List)...)
		}
	}
	return out
}

func unconditionalSolidButtonsInExpr(expr ast.Expr) []token.Pos {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return nil
	}
	if id, ok := call.Fun.(*ast.Ident); ok {
		switch id.Name {
		case "settingsSolidButton", "settingsSolidButtonLive":
			return []token.Pos{call.Pos()}
		case "settingsShow":
			return nil
		}
	}
	if pkg, name := selectorCall(call); pkg == "ui" && name == "Show" {
		return nil
	}
	var out []token.Pos
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		out = append(out, unconditionalSolidButtonsInExpr(sel.X)...)
	}
	for _, arg := range call.Args {
		if fn, ok := arg.(*ast.FuncLit); ok {
			out = append(out, unconditionalSolidButtons(fn.Body.List)...)
		}
	}
	return out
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

// Localize retained errors using the current UI language when they are shown (catalogError).
// Retaining an already localized string would leave it in the previous language after a language switch.
func TestStoredErrorsFollowLocale(t *testing.T) {
	// Settings is inaccessible with the reader open, so the toolbar bookmark hint cannot be tested across a language switch there.
	allowed := map[string]bool{"bookmarkError": true}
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
		ast.Inspect(f, func(n ast.Node) bool {
			st, ok := n.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				if id, ok := field.Type.(*ast.Ident); !ok || id.Name != "string" {
					continue
				}
				for _, fn := range field.Names {
					n := fn.Name
					if !allowed[n] && (n == "err" || strings.HasSuffix(n, "Err") || strings.HasSuffix(n, "Error")) {
						t.Errorf("%s stores error field %s as a string; use catalogError", fset.Position(fn.Pos()), n)
					}
				}
			}
			return true
		})
	}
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
