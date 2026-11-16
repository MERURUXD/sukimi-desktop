package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// config 是存在数据目录里的设置。令牌不在这里，单独加密存放（见 api.FileTokens）。
// 各个选项存成字符串，空值表示还没选过、用默认。
type config struct {
	path         string
	Server       string `json:"server"`
	Reading      string `json:"reading,omitempty"`      // 阅读方式，见 readingModes
	PagedDir     string `json:"pagedDir,omitempty"`     // 上次分页用的方向（rtl / ltr）：从长条点回「分页」时用
	Appearance   string `json:"appearance,omitempty"`   // 外观，见 appearances
	OnClose      string `json:"onClose,omitempty"`      // 关闭窗口时，见 closeActions；空表示还没问过
	LibrarySort  string `json:"librarySort,omitempty"`  // 书库排序，如 "title:asc"，见 parseSort
	FlowBackdrop string `json:"flowBackdrop,omitempty"` // 详情页流动背景，"off" 为关，默认开
	// 新章节提醒，"off" 为关，默认开
	ChapterNotice string `json:"chapterNotice,omitempty"`
	// 新章节提醒的基线：提醒到的最新一话的抓取时间（秒，同 fetchedAt，是服务端的钟）。
	// 0 表示这台服务端还没记过，头一次只记不提醒
	NoticeSince int64 `json:"noticeSince,omitempty"`
	// 上次离开（窗口藏起、最小化、退出）的时间（秒，本机的钟）和当时的账号，
	// 回来时提示离开期间更新了的特别关心，见 favorite.go；只是本机的便利，同网页版存在浏览器里
	LeftAt   int64 `json:"leftAt,omitempty"`
	LeftUser int   `json:"leftUser,omitempty"`
	// 书库、更新、历史、浏览里模糊 NSFW 封面，"off" 为关，默认开；同网页版只存在本机
	NSFWBlur string `json:"nsfwBlur,omitempty"`
	// 浏览页固定在顶上的图源 id，只存本机
	PinnedSources []string `json:"pinnedSources,omitempty"`
	// 浏览页图源、扩展的语言筛选，存的是 langGroup 的结果；nil 是没选过（用默认），空是全部语言
	SourceLangs *[]string `json:"sourceLangs,omitempty"`
	ExtLangs    *[]string `json:"extLangs,omitempty"`
	// 离线阅读：保存位置（空着用默认，见 main.go）、占用上限（GB，0 用默认）、读完几天后删本机副本（0 不删）
	OfflineDir        string `json:"offlineDir,omitempty"`
	OfflineLimitGB    int    `json:"offlineLimitGB,omitempty"`
	OfflineExpireDays int    `json:"offlineExpireDays,omitempty"`
	// 退出登录后为真，再登录上才清掉：这期间连不上服务端也不给看本机存的
	OfflineLocked bool `json:"offlineLocked,omitempty"`
	// 设置 › 外观里调过的玻璃参数，没调过的主题是 nil，用默认（glassDefaults）
	GlassLight *glassTuning `json:"glassLight,omitempty"`
	GlassDark  *glassTuning `json:"glassDark,omitempty"`
	// 首页模块的顺序和藏起来的，空着用默认；读的时候过一遍 home.Normalize，坏值、旧值也排得出
	Home home.Layout `json:"home,omitzero"`
}

// option 是设置里的一个选项：存进配置的值和界面上的名字。第一个是默认。
type option struct{ value, label string }

var (
	readingModes = []option{{"rtl", "右到左"}, {"ltr", "左到右"}, {"strip", "长条"}}
	appearances  = []option{{"system", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}}
	closeActions = []option{{"tray", "缩到托盘"}, {"quit", "退出"}}
)

// reading 是现在的阅读方式；没选过或认不出的按默认。
func (c *config) reading() string {
	return readingModes[pick(readingModes, c.Reading)].value
}

// pagedDir 是分页的方向：分页时就是现在的，长条时是上次分页用的，没有就是默认的右到左。
func (c *config) pagedDir() string {
	if m := c.reading(); m != "strip" {
		return m
	}
	if c.PagedDir == "ltr" {
		return "ltr"
	}
	return "rtl"
}

// setReading 换阅读方式。分页的方向另记一份，从长条换回分页时还是原来的方向。
// 阅读器顶栏和设置页都走这里。
func (c *config) setReading(mode string) {
	c.PagedDir = c.pagedDir()
	if mode != "strip" {
		c.PagedDir = mode
	}
	c.Reading = mode
}

// flowBackdrop 是详情页背景是否缓慢流动；没选过时默认开。
func (c *config) flowBackdrop() bool {
	return c.FlowBackdrop != "off"
}

func (c *config) setFlowBackdrop(on bool) {
	if on {
		c.FlowBackdrop = ""
	} else {
		c.FlowBackdrop = "off"
	}
}

// chapterNotice 是新章节提醒开没开；没选过时默认开。
func (c *config) chapterNotice() bool {
	return c.ChapterNotice != "off"
}

func (c *config) setChapterNotice(on bool) {
	if on {
		c.ChapterNotice = ""
	} else {
		c.ChapterNotice = "off"
	}
}

// nsfwBlur 是列表里模糊不模糊 NSFW 封面；没选过时默认开。
func (c *config) nsfwBlur() bool { return c.NSFWBlur != "off" }

func (c *config) setNSFWBlur(on bool) {
	if on {
		c.NSFWBlur = ""
	} else {
		c.NSFWBlur = "off"
	}
}

const offlineDefaultGB = 5

// offlineLimit 是本机离线副本的占用上限（字节）；没设过是 5 GB。
func (c *config) offlineLimit() int64 {
	gb := c.OfflineLimitGB
	if gb <= 0 {
		gb = offlineDefaultGB
	}
	return int64(gb) << 30
}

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
