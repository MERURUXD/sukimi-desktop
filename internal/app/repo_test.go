package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 测试在本包目录里跑，仓库根的文件经 repoPath 取。
const repoRoot = "../.."

func repoPath(elem ...string) string {
	return filepath.Join(append([]string{repoRoot}, elem...)...)
}

// 截图目录与演示素材这类环境变量，相对路径按仓库根算；演示素材默认在仓库根。
func TestMain(m *testing.M) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		log.Fatal(err)
	}
	if os.Getenv("SUKIMI_DEMO_DATA") == "" {
		os.Setenv("SUKIMI_DEMO_DATA", filepath.Join(root, demoDataDir))
	}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "SUKIMI_") || value == "" || filepath.IsAbs(value) {
			continue
		}
		if strings.HasSuffix(name, "_SHOTS") || strings.HasSuffix(name, "_ARTIFACTS") || name == "SUKIMI_DEMO_DATA" {
			os.Setenv(name, filepath.Join(root, value))
		}
	}
	os.Exit(m.Run())
}
