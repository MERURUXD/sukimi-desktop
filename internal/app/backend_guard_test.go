package app

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The UI depends only on internal/backend. Only internal/connect may use concrete backends directly for detection and session setup,
// so adding or replacing a backend does not require UI changes. Tests and the demo's separate fake server package (apitest) are exempt.
func TestOnlyConnectImportsBackendImplementations(t *testing.T) {
	const module = "github.com/MERURUXD/sukimi-desktop/"
	impls := []string{module + "internal/suwayomi", module + "internal/shiki"}
	err := fs.WalkDir(os.DirFS(repoRoot), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") || path == "build" || path == "docs" || path == "internal/connect" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), repoPath(path), nil, parser.ImportsOnly)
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
					t.Errorf("%s imports %s directly: use internal/backend for the UI and internal/connect to open a session", path, dir)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Production files must never call storage.SetSkipFileSyncForTest; only tests may skip fsync barriers.
func TestProductionCodeDoesNotSkipFileSync(t *testing.T) {
	err := fs.WalkDir(os.DirFS(repoRoot), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") || path == "build" || path == "docs" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || path == "internal/storage/sync.go" {
			return nil
		}
		src, err := os.ReadFile(repoPath(path))
		if err != nil {
			return err
		}
		if bytes.Contains(src, []byte("SetSkipFileSyncForTest")) {
			t.Errorf("%s references SetSkipFileSyncForTest outside tests", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
