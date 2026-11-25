package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// 读不出的配置改名留底、按默认值跑，之后的保存不能盖掉它。
func TestBrokenConfigKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	const broken = `{"reading":"strip",` // 截断的 JSON
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if c.Reading != "" || c.Server != "" {
		t.Fatalf("读不出的配置不该留下半个值：reading=%q server=%q", c.Reading, c.Server)
	}
	if c.problem == "" {
		t.Fatal("读不出的配置没有记下问题，用户看不到原文件还在")
	}
	b, err := os.ReadFile(c.problem)
	if err != nil || string(b) != broken {
		t.Fatalf("原文件没有改名留底：%q，%v", b, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("坏文件还留在原位置，下一次保存会把它盖掉")
	}
	a := newApp(c, &api.MemoryTokens{}, func(func()) {})
	a.cfg.Server = "https://other.example.test"
	a.saveConfig() // 用户只改了一个设置
	if b, err := os.ReadFile(c.problem); err != nil || string(b) != broken {
		t.Fatalf("保存设置改动了留底的坏配置：%q，%v", b, err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("保存设置没有写出新配置：", err)
	}
	var kept config
	if err := json.Unmarshal(saved, &kept); err != nil || kept.Server != "https://other.example.test" {
		t.Fatalf("新配置不对：%q，%v", saved, err)
	}
}
