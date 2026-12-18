package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Rename an unreadable config to preserve it and start with defaults. Later saves must not overwrite the preserved file.
func TestBrokenConfigKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const broken = `{"reading":"strip",` // Truncated JSON.
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if c.Reading != "" || c.Server != "" {
		t.Fatalf("An unreadable config should not leave partially loaded values: reading=%q server=%q", c.Reading, c.Server)
	}
	if c.problem == "" {
		t.Fatal("The unreadable config was not reported, so users cannot tell that the original was preserved")
	}
	b, err := os.ReadFile(c.problem)
	if err != nil || string(b) != broken {
		t.Fatalf("The original file was not renamed and preserved: %q, %v", b, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("The broken file is still at its original path, where the next save will overwrite it")
	}
	a := newApp(c, &backend.MemoryTokens{}, func(func()) {})
	a.cfg.Server = "https://other.example.test"
	a.saveConfig() // The user changes only one setting.
	if b, err := os.ReadFile(c.problem); err != nil || string(b) != broken {
		t.Fatalf("Saving settings changed the preserved broken config: %q, %v", b, err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("Saving settings did not write a new config:", err)
	}
	var kept config
	if err := json.Unmarshal(saved, &kept); err != nil || kept.Server != "https://other.example.test" {
		t.Fatalf("New config is incorrect: %q, %v", saved, err)
	}
}

// Even if the config cannot be opened rather than decoded, rename it for safekeeping. Do not treat it as absent and let the next save overwrite it.
func TestUnopenableConfigKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	// A directory with the same name causes a read error other than not-exist.
	if err := os.MkdirAll(filepath.Join(path, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if c.problem == "" {
		t.Fatal("The config that could not be opened was not reported")
	}
	if fi, err := os.Stat(filepath.Join(c.problem, "inner")); err != nil || !fi.IsDir() {
		t.Fatalf("The original was not renamed and preserved: %v", err)
	}
	c.Server = "https://other.example.test"
	if err := c.save(); err != nil {
		t.Fatalf("A new config should be writable after preserving the original: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.problem, "inner")); err != nil {
		t.Fatal("Saving settings changed the preserved config")
	}
}

// If the config cannot be read or renamed, use in-memory settings for this run only and do not overwrite the original.
func TestBrokenConfigNotOverwrittenWhenRenameFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const broken = `{"reading":"strip",`
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	renameConfig = func(string, string) error { return errors.New("文件被占用") }
	t.Cleanup(func() { renameConfig = os.Rename })
	c := loadConfig(dir)
	if c.problem == "" {
		t.Fatal("The unreadable config was not reported")
	}
	c.Reading = "ltr"
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != broken {
		t.Fatalf("Saving overwrote the original config that could not be renamed: %q, %v", b, err)
	}
}

// Save by writing a temporary file then renaming it. Success leaves no temp file, and startup removes leftovers from interrupted renames.
func TestConfigSaveReplacesAtomically(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, "config.json"+configTmp+"123")
	if err := os.WriteFile(left, []byte(`{"reading":"str`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("A temporary file from the previous save was not removed")
	}
	c.Reading = "strip"
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	c.Reading = "rtl"
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("Directory contents after saving: %v", entries)
	}
	if got := loadConfig(dir); got.Reading != "rtl" {
		t.Fatalf("Read back %q", got.Reading)
	}
}

// A disk write failure leaves the original config intact and tells the user the save failed.
func TestConfigSaveFailureKeepsFileAndTellsUser(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	// Use a directory as the rename target to force failure.
	h.a.cfg.path = t.TempDir()
	h.a.cfg.Reading = "strip"
	h.a.saveConfig()
	if h.failures() != 1 {
		t.Fatalf("Disk write failure was not reported: %d notices", h.failures())
	}
	entries, _ := os.ReadDir(filepath.Dir(h.a.cfg.path))
	for _, e := range entries {
		if strings.Contains(e.Name(), configTmp) {
			t.Fatalf("Failed write left temporary file %s", e.Name())
		}
	}
}
