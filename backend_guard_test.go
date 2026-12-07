//go:build mygo1pending

package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 界面只认 internal/backend：具体后端的实现只有 internal/connect（认服务端、开会话）能直接用，
// 换后端、加后端时界面不用跟着改。测试不受限；演示模式起的虚构服务端（apitest）是另一个包，也不算。
func TestOnlyConnectImportsBackendImplementations(t *testing.T) {
	const module = "github.com/MERURUXD/sukimi-desktop/"
	impls := []string{module + "internal/suwayomi", module + "internal/shiki"}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		path = filepath.ToSlash(path)
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") || path == "build" || path == "docs" || path == "internal/connect" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			for _, impl := range impls {
				if p != impl {
					continue
				}
				if dir := strings.TrimPrefix(impl, module); !strings.HasPrefix(path, dir+"/") {
					t.Errorf("%s 直接用了 %s：界面改走 internal/backend，开会话走 internal/connect", path, dir)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
