package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// config 是存在数据目录里的设置。令牌不在这里，单独加密存放（见 api.FileTokens）。
// 各个选项存成字符串，空值表示还没选过、用默认。
type config struct {
	path        string
	Server      string `json:"server"`
	Reading     string `json:"reading,omitempty"`     // 阅读方式，见 readingModes
	PagedDir    string `json:"pagedDir,omitempty"`    // 上次分页用的方向（rtl / ltr）：从长条点回「分页」时用
	Appearance  string `json:"appearance,omitempty"`  // 外观，见 appearances
	OnClose     string `json:"onClose,omitempty"`     // 关闭窗口时，见 closeActions；空表示还没问过
	LibrarySort string `json:"librarySort,omitempty"` // 书库排序，如 "title:asc"，见 parseSort
}

// option 是设置里的一个选项：存进配置的值和界面上的名字。第一个是默认。
type option struct{ value, label string }

var (
	readingModes = []option{{"rtl", "右到左"}, {"ltr", "左到右"}, {"strip", "长条"}}
	appearances  = []option{{"system", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}}
	closeActions = []option{{"tray", "缩到托盘"}, {"quit", "退出"}}
)

// pick 返回 value 在 opts 里的位置，没有就是默认的 0。
func pick(opts []option, value string) int {
	return max(0, slices.IndexFunc(opts, func(o option) bool { return o.value == value }))
}

func labels(opts []option) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.label
	}
	return out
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
