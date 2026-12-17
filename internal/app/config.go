package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// config 保存在数据目录的 config.json；认证令牌按服务端分槽加密存在 tokens/ 下（backend.FileKeyring）。
type config struct {
	path string
	// problem 是本次启动读不出、已改名留底的原配置路径（config.json.bad-*），显示在设置「关于」里
	problem string
	Server  string `json:"server"`
	// Account 是上次在 Server 上连上的服务端与账号，连不上时按它找离线副本；见 lastAccount
	Account *backend.Account `json:"account,omitempty"`
	// LastRemote 是换去内置 Shiki 之前连的服务端地址，「切换服务端」时填回地址框
	LastRemote string `json:"lastRemote,omitempty"`
	Reading    string `json:"reading,omitempty"`
	PagedDir   string `json:"pagedDir,omitempty"` // 从长条切回分页时恢复的方向
	// 阅读器偏好，取值与网页版同名项一致；空为默认
	ReaderFit           string `json:"readerFit,omitempty"`
	ReaderBg            string `json:"readerBg,omitempty"`
	ReaderTap           string `json:"readerTap,omitempty"`
	ReaderPreload       int    `json:"readerPreload,omitempty"`
	ReaderAutoNext      string `json:"readerAutoNext,omitempty"` // "off" 为关
	ReaderAwake         string `json:"readerAwake,omitempty"`    // "off" 为关
	ReaderDouble        bool   `json:"readerDouble,omitempty"`   // 分页时两页并排
	ReaderOffset        string `json:"readerOffset,omitempty"`   // 双页时首页单独，"off" 为关
	ReaderGap           bool   `json:"readerGap,omitempty"`      // 长条页间留缝（网页版「纵向连续」）
	ReaderCrop          bool   `json:"readerCrop,omitempty"`
	ReaderSplit         bool   `json:"readerSplit,omitempty"`         // 跨页大图拆成两半，按阅读方向分两次显示
	ReaderSwipeY        bool   `json:"readerSwipeVertical,omitempty"` // 分页时两指上下滑动也翻页
	BrowseTouchBar      string `json:"browseTouchBar,omitempty"`
	ReaderTouchBar      string `json:"readerTouchBar,omitempty"` // 阅读时 Touch Bar：空为占用整条，"shared" 与控制条并存，"off" 关
	ReaderEnhance       string `json:"readerEnhance,omitempty"`
	ReaderSharpen       bool   `json:"readerSharpen,omitempty"`
	UpscaleModel        string `json:"upscaleModel,omitempty"`
	UpscaleCacheLimitMB int    `json:"upscaleCacheLimitMB,omitempty"`
	// 按作品记住阅读方式（默认开，"off" 为关）；PerDevice 时只写、优先读电脑自己的键
	ReaderRemember  string `json:"readerRemember,omitempty"`
	ReaderPerDevice bool   `json:"readerPerDevice,omitempty"`
	// 滤镜：亮度 0 表示 100%
	ReaderBright  int    `json:"readerBright,omitempty"`
	ReaderWarm    int    `json:"readerWarm,omitempty"`
	ReaderGray    bool   `json:"readerGray,omitempty"`
	ReaderInvert  bool   `json:"readerInvert,omitempty"`
	Appearance    string `json:"appearance,omitempty"`
	AppIcon       string `json:"appIcon,omitempty"`
	OnClose       string `json:"onClose,omitempty"` // 空表示尚未询问
	LibrarySort   string `json:"librarySort,omitempty"`
	FlowBackdrop  string `json:"flowBackdrop,omitempty"`
	ChapterNotice string `json:"chapterNotice,omitempty"`
	// macOS 菜单栏图标："off" 为不显示，默认显示
	MenuBarIcon string `json:"menuBarIcon,omitempty"`
	// 新章节提醒只发特别关心的作品，默认关（全部都提醒）
	NoticeFavorites bool `json:"noticeFavorites,omitempty"`
	// 新章节提醒基线：最新一话抓取时间（秒，服务端时钟）；0 表示头一次连接只记不提醒
	NoticeSince int64 `json:"noticeSince,omitempty"`
	// 上次离开时的本机时间戳（秒）与账号 ID，仅存本机
	LeftAt   int64  `json:"leftAt,omitempty"`
	LeftUser int    `json:"leftUser,omitempty"`
	NSFWBlur string `json:"nsfwBlur,omitempty"`
	// 首页不显示 NSFW 作品，同网页版默认开、只存本机
	NSFWHide string `json:"nsfwHide,omitempty"`
	// 同网页版只存本机，"off" 为关，默认开
	LaterAutoRemove string   `json:"laterAutoRemove,omitempty"`
	FavoriteFirst   string   `json:"favoriteFirst,omitempty"`
	PinnedSources   []string `json:"pinnedSources,omitempty"`
	// nil 表示没选过、用默认；空切片表示全部语言
	SourceLangs   *[]string    `json:"sourceLangs,omitempty"`
	ExtLangs      *[]string    `json:"extLangs,omitempty"`
	ShikiLocation string       `json:"shikiLocation,omitempty"`
	ShikiDir      string       `json:"shikiDir,omitempty"`
	ImageDir      string       `json:"imageDir,omitempty"`
	UpscaleDir    string       `json:"upscaleDir,omitempty"`
	CoverLimitMB  int          `json:"coverLimitMB,omitempty"`
	PageLimitMB   int          `json:"pageLimitMB,omitempty"`
	StoragePlan   *storagePlan `json:"storagePlan,omitempty"`
	// OfflineLimitGB 为 0 时用默认上限；OfflineExpireDays 为 0 时不自动清理
	OfflineDir        string `json:"offlineDir,omitempty"`
	OfflineLimitGB    int    `json:"offlineLimitGB,omitempty"`
	OfflineExpireDays int    `json:"offlineExpireDays,omitempty"`
	// 退出登录后为真，再登录上才清掉：这期间连不上服务端也不给看本机存的
	OfflineLocked bool `json:"offlineLocked,omitempty"`
	// 旧调参仅随配置往返，降级时仍可恢复，不再应用到渲染器。
	GlassLight   *glassTuning `json:"glassLight,omitempty"`
	GlassDark    *glassTuning `json:"glassDark,omitempty"`
	GlassStyle   string       `json:"glassStyle,omitempty"`
	GlassReflect string       `json:"glassReflect,omitempty"` // 液态玻璃外部环境反射，默认开，"off" 为关
	// 读取时经 home.Normalize 兼容旧值与坏值
	Home home.Layout `json:"home,omitzero"`
}

// lastAccount 是上次连上的账号。没查到账号的（换了服务端还没查到、升级前只按地址认的 Suwayomi）不算查到。
func (c *config) lastAccount() backend.Account {
	switch {
	case c.Account == nil && c.Server != "":
		return backend.Account{Instance: backend.SuwayomiAt(c.Server)} // 更旧的配置没有这项：那时只有 Suwayomi
	case c.Account == nil:
		return backend.Account{}
	}
	a := *c.Account
	if a.Kind == backend.Shiki && a.User > 0 {
		a.Known = true // 旧配置里 Shiki 的账号没记 known，账号号从 1 起，有就是查到了
	}
	return a
}

// 首项为默认值。
type option struct{ value, label string }

const (
	appIconCoral = "coral"
	appIconDev   = "dev"
)

var (
	readingModes = []option{{value: "rtl"}, {value: "ltr"}, {value: "strip"}}
	appearances  = []option{{value: "system"}, {value: "light"}, {value: "dark"}}
	appIcons     = []option{{value: appIconCoral}, {value: appIconDev}}
	closeActions = []option{{value: "tray"}, {value: "quit"}}
	// 下标即 glassStyle
	glassStyles = []option{glassRegular: {value: "regular"}, glassFrost: {value: "frost"}, glassSolid: {value: "solid"}}
)

func (c *config) appIcon() string {
	switch c.AppIcon {
	case appIconCoral, appIconDev:
		return c.AppIcon
	}
	return buildIcon
}

func (c *config) reading() string {
	return readingModes[pick(readingModes, c.Reading)].value
}

func (c *config) glassStyle() glassStyle {
	return glassStyle(pick(glassStyles, c.GlassStyle))
}

func (c *config) pagedDir() string {
	if m := c.reading(); m != "strip" {
		return m
	}
	if c.PagedDir == "ltr" {
		return "ltr"
	}
	return "rtl"
}

// 另存分页方向，避免切到长条后丢失原有翻页方向。
func (c *config) setReading(mode string) {
	c.PagedDir = c.pagedDir()
	if mode != "strip" {
		c.PagedDir = mode
	}
	c.Reading = mode
}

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

func (c *config) menuBarIcon() bool { return c.MenuBarIcon != "off" }

func (c *config) setMenuBarIcon(on bool) {
	if on {
		c.MenuBarIcon = ""
	} else {
		c.MenuBarIcon = "off"
	}
}

func (c *config) nsfwBlur() bool { return c.NSFWBlur != "off" }

func (c *config) nsfwHide() bool { return c.NSFWHide != "off" }

func (c *config) setNSFWBlur(on bool) {
	if on {
		c.NSFWBlur = ""
	} else {
		c.NSFWBlur = "off"
	}
}

// laterAutoRemove：读完的作品自动移出稍后再看。
func (c *config) laterAutoRemove() bool { return c.LaterAutoRemove != "off" }

// favoriteFirst：书库里特别关心排在最前（特别关心标签内不受影响）。
func (c *config) favoriteFirst() bool { return c.FavoriteFirst != "off" }

// glassReflect：液态玻璃侧栏外部环境反射，默认开，"off" 为关。
func (c *config) glassReflect() bool { return c.GlassReflect != "off" }

func onOff(on bool) string {
	if on {
		return ""
	}
	return "off"
}

const offlineDefaultGB = 5

func (c *config) offlineLimit() int64 {
	gb := c.OfflineLimitGB
	if gb <= 0 {
		gb = offlineDefaultGB
	}
	return int64(gb) << 30
}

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

// renameConfig 是把读不出的配置改名留底用的，测试里换成会失败的实现。
var renameConfig = os.Rename

func loadConfig(dir string) *config {
	c := &config{path: filepath.Join(dir, "config.json")}
	sweepConfigTemps(c.path)
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return c
	}
	// 读不出（打不开或解不出）时改名留底再按默认值跑：当空配置用的话，下一次保存就把原文件盖掉了。
	// 改名也不成时这次不落盘，原文件原样留着
	if err != nil || json.Unmarshal(b, c) != nil {
		keep := fmt.Sprintf("%s.bad-%s", c.path, time.Now().Format("20060102-150405"))
		path := c.path
		if err := renameConfig(c.path, keep); err != nil {
			keep, path = c.path, ""
		}
		*c = config{path: path, problem: keep}
	} else if c.GlassStyle == "liquid" || c.GlassStyle == "mygo" {
		// 只迁移已移除的预设，下一次正常保存时落盘。
		c.GlassStyle = glassStyles[glassRegular].value
	}
	return c
}

func (c *config) save() error {
	if c.path == "" {
		return nil // 演示或找不到数据目录：设置只留在内存里
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 先写同目录的临时文件再改名替换：写到一半断电、磁盘满时原配置不受影响
	f, err := os.CreateTemp(dir, filepath.Base(c.path)+configTmp+"*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), c.path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// configTmp 是保存时临时文件名的中缀；进程在改名前被结束会留下它，下次启动清掉。
const configTmp = ".tmp-"

func sweepConfigTemps(path string) {
	left, _ := filepath.Glob(path + configTmp + "*")
	for _, p := range left {
		os.Remove(p)
	}
}
