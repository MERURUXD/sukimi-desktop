// requalify 把标识符从一个包改到另一个包，供数据层重构的机械改名用：
//
//	go run ./internal/tools/requalify -from api -to backend -names ErrNoToken,ServerInfo [-unqualified] 文件...
//
// 默认改写 from.Name 形式的引用；-unqualified 用于 from 包自身的文件，把裸的 Name 改成 to.Name。
// 只改 Go 语法树里的标识符（不碰字符串与注释），按需增删 import，最后 gofmt。
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"log"
	"os"
	"slices"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

const module = "github.com/MERURUXD/sukimi-desktop/internal/"

func main() {
	from := flag.String("from", "", "source package path relative to internal/")
	to := flag.String("to", "", "destination package path relative to internal/")
	names := flag.String("names", "", "comma-separated identifiers")
	unqualified := flag.Bool("unqualified", false, "rewrite unqualified identifiers in files belonging to the source package")
	flag.Parse()
	want := map[string]bool{}
	for _, n := range strings.Split(*names, ",") {
		if n = strings.TrimSpace(n); n != "" {
			want[n] = true
		}
	}
	if *from == "" || *to == "" || len(want) == 0 || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	for _, path := range flag.Args() {
		if err := rewrite(path, *from, *to, want, *unqualified); err != nil {
			log.Fatalf("%s: %v", path, err)
		}
	}
}

func rewrite(path, from, to string, want map[string]bool, unqualified bool) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	fromName, toName := last(from), last(to)
	changed := false
	if unqualified {
		// 只改引用：声明处的名字（顶层 type/func/var）由人删掉或保留
		declared := map[*ast.Ident]bool{}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					declared[d.Name] = true
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						declared[s.Name] = true
					case *ast.ValueSpec:
						for _, n := range s.Names {
							declared[n] = true
						}
					}
				}
			}
		}
		astutil.Apply(f, func(c *astutil.Cursor) bool {
			id, ok := c.Node().(*ast.Ident)
			if !ok || !want[id.Name] || declared[id] {
				return true
			}
			// 跳过 x.Name 里的 Name、结构体字段名与复合字面量的键
			if sel, ok := c.Parent().(*ast.SelectorExpr); ok && sel.Sel == id {
				return true
			}
			if fld, ok := c.Parent().(*ast.Field); ok && slices.Contains(fld.Names, id) {
				return true
			}
			if kv, ok := c.Parent().(*ast.KeyValueExpr); ok && kv.Key == id {
				return true
			}
			if fd, ok := c.Parent().(*ast.FuncDecl); ok && fd.Name == id {
				return true
			}
			c.Replace(&ast.SelectorExpr{X: ast.NewIdent(toName), Sel: ast.NewIdent(id.Name)})
			changed = true
			return true
		}, nil)
	} else {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == fromName && x.Obj == nil && want[sel.Sel.Name] {
				x.Name = toName
				changed = true
			}
			return true
		})
	}
	if !changed {
		return nil
	}
	astutil.AddImport(fset, f, module+to)
	if !uses(f, fromName) {
		astutil.DeleteImport(fset, f, module+from)
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return err
	}
	out, err := format.Source(buf.Bytes())
	if err != nil {
		return fmt.Errorf("gofmt: %w", err)
	}
	return os.WriteFile(path, out, 0o644)
}

func uses(f *ast.File, pkg string) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == pkg && x.Obj == nil {
				found = true
			}
		}
		return !found
	})
	return found
}

func last(p string) string {
	parts := strings.Split(p, "/")
	return parts[len(parts)-1]
}
