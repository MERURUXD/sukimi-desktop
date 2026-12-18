package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Certificate-signed builds use Hardened Runtime; embedded wazero needs the JIT entitlement to run compiled Shiki plugins.
func TestAppMayRunCompiledPluginCode(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MacOS struct {
			Entitlements string `json:"entitlements"`
		} `json:"macos"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MacOS.Entitlements == "" {
		t.Fatal("mygo.json is missing macos.entitlements")
	}
	plist, err := os.ReadFile(filepath.Join(root, cfg.MacOS.Entitlements))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`<key>com\.apple\.security\.cs\.allow-unsigned-executable-memory</key>\s*<true/>`).Match(plist) {
		t.Errorf("%s is missing allow-unsigned-executable-memory", cfg.MacOS.Entitlements)
	}
}
