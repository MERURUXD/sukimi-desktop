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

// eachCall 遍历应用包源文件（tests 为真时只看测试文件，否则只看非测试文件）里的每处调用，
// fnName 是调用所在的顶层函数（不在函数里时为空）。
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
			t.Fatalf("解析 %s 失败：%v", name, err)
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

// 只查确实接收可见文字的参数。不扫业务数据、错误、测试、实验室样例或 Key 等内部标识。
// 变量、拼接与格式化的内容仍需在审查时沿调用链判断。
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
			return // 品牌名和示例地址不翻译
		}
		t.Errorf("%s：直接显示了 %q，界面文案应来自消息目录", pos, s)
	})
}

// 包级 ui.ShapeText 不带主题字体，量出的是系统字体的宽高（分段控件文字因此偏下过）。
func TestShapeTextUsesAppFont(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "ShapeText" && fnName != "shapeText" {
			t.Errorf("%s 量文字用 shapeText，不用 ui.ShapeText", pos)
		}
	})
}

// mygo 的 Tester 共用包级状态（文字排版、窗口按钮），同一进程里并发跑会数据竞争；
// testall 靠多进程分片提速。
func TestRootTestsAreNotParallel(t *testing.T) {
	eachCall(t, true, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name == "Parallel" && len(call.Args) == 0 {
			t.Errorf("%s 应用包测试不能 t.Parallel()，要提速用 testall 分片", pos)
		}
	})
}

// 测试里切换着色器开关一律走 setForTest：直接赋值再在末尾复原，中途 Fatal 就漏掉了。
func TestShaderSwitchesRestore(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && (strings.HasSuffix(id.Name, "ShaderOnCPU") || id.Name == "glassTestClips") {
					t.Errorf("%s: 用 setForTest(t, &%s, …)", fset.Position(assign.Pos()), id.Name)
				}
			}
			return true
		})
	}
}

// 返回一律走 onBack：快捷键随系统不同，写死 Alt+← 在 macOS 的文本框里收不到。
func TestBackShortcutsUseOnBack(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "OnShortcut" || len(call.Args) != 3 {
			return
		}
		if key, ok := call.Args[1].(*ast.SelectorExpr); ok && key.Sel.Name == "KeyBack" && fnName != "onBack" {
			t.Errorf("%s: 返回用 onBack", pos)
		}
	})
}

// 开关一律走 toggle：ui.Switch 的滑块写死白色，暗色下开着时和近白的强调色糊在一起。
// 设置页的组、报错与载入一律走 settings_kit.go 的原语（settingsSection、settingsProblem、settingsLoading），
// 同一种状态在每一栏长得一样。规则见 design/settings.md。
func TestSettingsPagesUseKit(t *testing.T) {
	settingsFile := func(name string) bool {
		return strings.HasPrefix(name, "settings") || name == "suwayomirestore.go"
	}
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if !settingsFile(filepath.Base(pos.Filename)) {
			return
		}
		if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "sectionHead" || id.Name == "problemLine") {
			t.Errorf("%s: 设置页用 settingsSection / settingsProblem，不用 %s", pos, id.Name)
		}
		// 裸转圈只能放在行内（按钮旁、组标题旁）；占一组位置的载入用 settingsLoading
		if _, name := selectorCall(call); name == "Margin" {
			if inner, ok := call.Fun.(*ast.SelectorExpr).X.(*ast.CallExpr); ok {
				if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "spinner" {
					t.Errorf("%s: 设置页的载入占位用 settingsLoading", pos)
				}
			}
		}
	})
}

// 载入指示一律走 spinner（Kubai 的 loader 图标），全应用同一个样子；ui.Spinner 是 mygo 自带的十二辐条。
func TestSpinnersUseKubaiLoader(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "ui" && name == "Spinner" {
			t.Errorf("%s 直接用了 ui.Spinner，载入指示请用 spinner", pos)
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
			t.Errorf("%s 直接用了 ui.%s，开关请用 toggle", pos, name)
		}
	})
}

// 数值滑条一律走 slider：统一按应用材质风格呈现液态玻璃折射或放大镜片。
func TestSlidersUseSlider(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		pkg, name := selectorCall(call)
		if pkg != "ui" || name != "Slider" && name != "SliderBase" {
			return
		}
		if name == "Slider" || fnName != "slider" {
			t.Errorf("%s 直接用了 ui.%s，滑条请用 slider", pos, name)
		}
	})
}

// 文本输入一律走 kitTextInput，外观与高度统一；登录页是 48 高的大表单，单独设计。
func TestTextInputsUseKit(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		pkg, name := selectorCall(call)
		field := strings.HasPrefix(name, "TextInput") || strings.HasPrefix(name, "TextArea") ||
			name == "NumberInput" || name == "DecimalInput" || name == "DateInput"
		if pkg != "ui" || !field || fnName == "kitTextInput" && name == "TextInput" || filepath.Base(pos.Filename) == "auth.go" {
			return
		}
		t.Errorf("%s 直接用了 ui.%s，输入框请用 kitTextInput", pos, name)
	})
}

// 实底按钮一律套 solidFace（或用 kitButton 主按钮）：手写 Background(强调色) 没有悬停 / 按下反馈，
// 换成 AccentHover 在深色主题（#f5f5f5 → #fff）看不出。
func TestSolidButtonsUseSolidFace(t *testing.T) {
	eachCall(t, false, func(pos token.Position, _ string, call *ast.CallExpr) {
		if _, name := selectorCall(call); name != "Background" || len(call.Args) != 1 {
			return
		}
		arg := call.Args[0]
		if sel, ok := arg.(*ast.SelectorExpr); ok && sel.Sel.Name == "AccentHover" {
			t.Errorf("%s 手写了 AccentHover 悬停色，实底按钮请用 solidFace", pos)
			return
		}
		if solidFill(arg) && chainedFromButtonBase(call.Fun.(*ast.SelectorExpr).X) {
			t.Errorf("%s 按钮手写了实底色，请用 solidFace", pos)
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

// 应用标识与 slug 决定数据目录、单实例锁和安装位置，改了旧版的数据就找不到了。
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
		t.Errorf("mygo.json 的 slug / identifier 是 %q / %q，不能改", cfg.Slug, cfg.Identifier)
	}
}

// 界面文案的每个字都要在嵌入的字体里：Noto Sans SC 是按文案裁的子集，
// 新文案用了子集外的字就回退系统字体，同一行字形不一。缺字时重跑 scripts/subset_fonts.py。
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
		t.Fatalf("找不到消息目录：%v", err)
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
			t.Errorf("%s：%q (U+%04X) 不在嵌入字体里（%s），重跑 scripts/subset_fonts.py", p, r, r, strings.Join(keys, ", "))
		}
	}
}

// 服务端与本机副本的图片都可能异常地大：标准库整图解码只走 decodeImage，先查像素上限。
func TestImageDecodeGoesThroughLimit(t *testing.T) {
	eachCall(t, false, func(pos token.Position, fnName string, call *ast.CallExpr) {
		if pkg, name := selectorCall(call); pkg == "image" && name == "Decode" && fnName != "decodeImage" {
			t.Errorf("%s 直接调了 image.Decode，请用 decodeImage", pos)
		}
	})
}

// mygo 的整图解码（ui.DecodeBitmap 一族）同样只走先查像素上限的入口：decodePage 与 makeCover。
// 当函数值传出去（如交给 readCover）也算，所以查的是选择子而不只是调用。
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
			t.Fatalf("解析 %s 失败：%v", name, err)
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
					t.Errorf("%s 直接用了 ui.%s，请用 decodePage（先查像素上限）", fset.Position(sel.Pos()), sel.Sel.Name)
				}
				return true
			})
		}
	}
}

// 存下来稍后显示的错误要在显示时按当时的界面语言出字（catalogError），
// 存成本地化好的字符串会在切换语言后停在旧语言。
func TestStoredErrorsFollowLocale(t *testing.T) {
	// 阅读器开着时进不了设置，顶栏的书签提示切不了语言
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
			t.Fatalf("解析 %s 失败：%v", name, err)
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
						t.Errorf("%s：错误字段 %s 存成了 string，请用 catalogError", fset.Position(fn.Pos()), n)
					}
				}
			}
			return true
		})
	}
}
