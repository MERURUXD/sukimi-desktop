package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// config 是存在数据目录里的设置。令牌不在这里，单独加密存放（见 api.FileTokens）。
type config struct {
	path   string
	Server string `json:"server"`
}

func loadConfig(dir string) *config {
	c := &config{path: filepath.Join(dir, "config.json")}
	b, err := os.ReadFile(c.path)
	if err == nil {
		json.Unmarshal(b, c)
	}
	return c
}

func (c *config) save() error {
	if c.path == "" {
		return errors.New("没有数据目录")
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.path, b, 0o644)
}
