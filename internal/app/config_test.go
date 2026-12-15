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
	a := newApp(c, &backend.MemoryTokens{}, func(func()) {})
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

// 打不开（不只是解不出）的配置同样改名留底，不能当没有配置、等下一次保存把它盖掉。
func TestUnopenableConfigKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	// 同名的是个目录：读它报错但不是「不存在」
	if err := os.MkdirAll(filepath.Join(path, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if c.problem == "" {
		t.Fatal("打不开的配置没有记下问题")
	}
	if fi, err := os.Stat(filepath.Join(c.problem, "inner")); err != nil || !fi.IsDir() {
		t.Fatalf("原来的东西没有改名留底：%v", err)
	}
	c.Server = "https://other.example.test"
	if err := c.save(); err != nil {
		t.Fatalf("留底后应能写出新配置：%v", err)
	}
	if _, err := os.Stat(filepath.Join(c.problem, "inner")); err != nil {
		t.Fatal("保存设置动了留底的原配置")
	}
}

// 读不出又改不了名时，这次只用内存里的设置，原文件不能被保存盖掉。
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
		t.Fatal("读不出的配置没有记下问题")
	}
	c.Reading = "ltr"
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != broken {
		t.Fatalf("改不了名的原配置被保存盖掉了：%q，%v", b, err)
	}
}

// 保存走临时文件再改名：成功后目录里不留临时文件，上次没改名完的残留在下次启动清掉。
func TestConfigSaveReplacesAtomically(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, "config.json"+configTmp+"123")
	if err := os.WriteFile(left, []byte(`{"reading":"str`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("上次留下的临时文件没清掉")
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
		t.Fatalf("保存后目录里是 %v", entries)
	}
	if got := loadConfig(dir); got.Reading != "rtl" {
		t.Fatalf("读回来是 %q", got.Reading)
	}
}

// 写盘失败时原配置不受影响，并在界面上提示这次没存上。
func TestConfigSaveFailureKeepsFileAndTellsUser(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	// 让改名的目标是个目录：改名必然失败
	h.a.cfg.path = t.TempDir()
	h.a.cfg.Reading = "strip"
	h.a.saveConfig()
	if h.failures() != 1 {
		t.Fatalf("写盘失败没有提示：%d 条", h.failures())
	}
	entries, _ := os.ReadDir(filepath.Dir(h.a.cfg.path))
	for _, e := range entries {
		if strings.Contains(e.Name(), configTmp) {
			t.Fatalf("失败后留下了临时文件 %s", e.Name())
		}
	}
}
