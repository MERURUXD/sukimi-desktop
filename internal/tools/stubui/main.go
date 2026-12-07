// stubui 把根包里编译不过的函数体换成占位，让 mygo 1.0 的迁移能一页一页地做。
//
// 反复类型检查：出错位置落在某个函数体里就整体换成占位，直到没有这样的错误；落在函数体外的
// （类型声明、签名、包级变量）原样列出，由人改。可重复运行，占位过的函数不会再出错。
// 原函数体从版本历史取回。
//
//	go run ./internal/tools/stubui          # 改非测试文件
//	go run ./internal/tools/stubui -list    # 列出当前占位的函数
//	go run ./internal/tools/stubui -imports a.go b.go    # 只整理这些文件的导入与格式
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/imports"
)

type span struct {
	start, end int
	name       string
}

func main() {
	list := flag.Bool("list", false, "列出占位的函数")
	fix := flag.Bool("imports", false, "整理参数里各文件的导入与格式")
	flag.Parse()
	if *fix {
		for _, file := range flag.Args() {
			src, err := os.ReadFile(file)
			if err != nil {
				log.Fatal(err)
			}
			tidy(file, src)
		}
		return
	}
	if *list {
		listStubs()
		return
	}
	total := 0
	for round := 1; ; round++ {
		stubbed, outside := stubOnce()
		total += stubbed
		fmt.Printf("第 %d 轮：占位 %d 个函数，函数体外错误 %d 条\n", round, stubbed, len(outside))
		if stubbed == 0 {
			for _, line := range outside {
				fmt.Println(line)
			}
			fmt.Printf("共占位 %d 个函数\n", total)
			if len(outside) > 0 {
				os.Exit(1)
			}
			return
		}
	}
}

func stubOnce() (int, []string) {
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedImports | packages.NeedDeps,
	}, ".")
	if err != nil {
		log.Fatal(err)
	}
	byFile := map[string]map[span]bool{}
	var outside []string
	for _, e := range pkgs[0].Errors {
		file, offset, ok := position(e.Pos)
		if !ok {
			outside = append(outside, e.Error())
			continue
		}
		if strings.Contains(e.Msg, "imported and not used") {
			continue // 随下面的整理一起去掉
		}
		s, ok := enclosingBody(file, offset)
		if !ok {
			outside = append(outside, e.Error())
			continue
		}
		if byFile[file] == nil {
			byFile[file] = map[span]bool{}
		}
		byFile[file][s] = true
	}
	n := 0
	for file, set := range byFile {
		src, err := os.ReadFile(file)
		if err != nil {
			log.Fatal(err)
		}
		spans := make([]span, 0, len(set))
		for s := range set {
			spans = append(spans, s)
		}
		slices.SortFunc(spans, func(a, b span) int { return b.start - a.start })
		for _, s := range spans {
			src = slices.Concat(src[:s.start], []byte(body(file, src, s)), src[s.end:])
			n++
		}
		tidy(file, src)
	}
	// 只剩未用导入的文件不在 byFile 里
	if n == 0 {
		for _, e := range pkgs[0].Errors {
			if file, _, ok := position(e.Pos); ok && strings.Contains(e.Msg, "imported and not used") {
				src, err := os.ReadFile(file)
				if err != nil {
					log.Fatal(err)
				}
				tidy(file, src)
			}
		}
	}
	return n, outside
}

func tidy(file string, src []byte) {
	out, err := imports.Process(file, src, &imports.Options{Comments: true, TabIndent: true, TabWidth: 8})
	if err != nil {
		log.Fatalf("%s: %v", file, err)
	}
	if err := os.WriteFile(file, out, 0o644); err != nil {
		log.Fatal(err)
	}
}

// body 返回占位函数体。有返回值的用 panic 收尾，免得编造零值悄悄走下去。
func body(file string, src []byte, s span) string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, 0)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil && fset.Position(fn.Body.Lbrace).Offset == s.start {
			if fn.Type.Results != nil {
				return fmt.Sprintf("{\n\tpanic(unported(%q))\n}", s.name)
			}
			break
		}
	}
	return fmt.Sprintf("{\n\tunported(%q)\n}", s.name)
}

func enclosingBody(file string, offset int) (span, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start, end := fset.Position(fn.Body.Lbrace).Offset, fset.Position(fn.Body.Rbrace).Offset+1
		if offset >= start && offset < end {
			name := filepath.Base(file) + ":" + fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				t := fn.Recv.List[0].Type
				if p, ok := t.(*ast.StarExpr); ok {
					t = p.X
				}
				if id, ok := t.(*ast.Ident); ok {
					name = filepath.Base(file) + ":" + id.Name + "." + fn.Name.Name
				}
			}
			return span{start, end, name}, true
		}
	}
	return span{}, false
}

// position 把 "file:line:col" 换成字节偏移。
func position(pos string) (string, int, bool) {
	parts := strings.Split(pos, ":")
	if len(parts) < 3 {
		return "", 0, false
	}
	line, err1 := strconv.Atoi(parts[len(parts)-2])
	col, err2 := strconv.Atoi(parts[len(parts)-1])
	file := strings.Join(parts[:len(parts)-2], ":")
	src, err3 := os.ReadFile(file)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, false
	}
	offset := 0
	for l := 1; l < line; l++ {
		i := strings.IndexByte(string(src[offset:]), '\n')
		if i < 0 {
			return "", 0, false
		}
		offset += i + 1
	}
	return file, offset + col - 1, true
}

func listStubs() {
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			log.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "unported" && len(call.Args) == 1 {
					if lit, ok := call.Args[0].(*ast.BasicLit); ok {
						name, _ := strconv.Unquote(lit.Value)
						fmt.Println(name)
					}
				}
			}
			return true
		})
	}
}
