package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests run from the package directory. Use repoPath for files under the repository root.
const repoRoot = "../.."

func repoPath(elem ...string) string {
	return filepath.Join(append([]string{repoRoot}, elem...)...)
}

// Resolve relative screenshot and demo asset environment paths from the repository root. The demo asset directory defaults to that root.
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
