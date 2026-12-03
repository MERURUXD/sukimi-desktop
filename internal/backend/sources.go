package backend

import "context"

// Source 是一个可浏览的图源。Icon 是服务端路径，经 Conn.Fetch 取。
type Source struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Lang   string `json:"lang,omitempty"`
	Icon   string `json:"icon,omitempty"`
	NSFW   bool   `json:"nsfw,omitempty"`
	Latest bool   `json:"latest,omitempty"` // 有「最新」列表
	// Extension、Version 是提供它的扩展名与版本。
	Extension string `json:"extension,omitempty"`
	Version   string `json:"version,omitempty"`
}

// Extension 是装上的或可装的扩展（Shiki 叫插件）。ID 由实现定，界面只拿它当不透明的键。
type Extension struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Lang      string `json:"lang,omitempty"`
	Version   string `json:"version,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Installed bool   `json:"installed,omitempty"`
	Update    bool   `json:"update,omitempty"` // 装上的有新版本
	NSFW      bool   `json:"nsfw,omitempty"`
}

type ExtensionAction string

const (
	InstallExtension   ExtensionAction = "install"
	UpdateExtension    ExtensionAction = "update"
	UninstallExtension ExtensionAction = "uninstall"
)

// Store 是扩展仓库。ID 由实现定，删仓库时用。
type Store struct {
	ID, URL, Name string
	Badge         string
	Legacy        bool
}

// Setting 是图源的一项设置与它的当前值（没设过时是默认值）。值一律是字符串：
//
//   - toggle："true" 或 "false"
//   - text：任意文字
//   - select：一个 Option.Value；可能是图源更新后已经不在 Options 里的旧值
//   - multi：Option.Value 的 JSON 数组，如 ["zh","en"]
//   - secret：凭据（API key 等），服务端不回传，Value 总是空，Set 说服务端是否存着
//
// 别的类型原样给出，界面只显示不让改。值可能是凭据：不进快照、日志与错误信息。
type Setting struct {
	ID      string // 写回时用的不透明句柄
	Key     string // 服务端给的设置键，可能为空
	Type    string
	Name    string
	Summary string
	Options []Option
	Value   string
	Set     bool // 只对 secret 有意义
	Hidden  bool
	// Disabled 的设置只读。
	Disabled                   bool
	DialogTitle, DialogMessage string
}

const (
	SettingToggle = "toggle"
	SettingText   = "text"
	SettingSelect = "select"
	SettingMulti  = "multi"
	SettingSecret = "secret"
)

// SourceSettings 是一个图源的全部设置，按服务端的顺序。
type SourceSettings struct {
	Name     string // 图源名
	Settings []Setting
}

// Extensions 是图源列表、扩展、扩展仓库与图源设置。
// 结果对不上请求（列表缺失、写入没有确认）时返回 ErrIncomplete。
type Extensions interface {
	Sources(ctx context.Context) ([]Source, error)
	// Extensions 列出装上的与可装的扩展；已经失效又没装的不列。
	Extensions(ctx context.Context) ([]Extension, error)
	ChangeExtension(ctx context.Context, id string, action ExtensionAction) error
	// UpdateExtensions 一次更新几个扩展；也可能只更新了一部分就报错，之后要重读列表。
	UpdateExtensions(ctx context.Context, ids []string) error

	ExtensionStores(ctx context.Context) ([]Store, error)
	// AddExtensionStore 返回加上的仓库。publicKey 是 Shiki 校验插件签名用的，Suwayomi 不用。
	AddExtensionStore(ctx context.Context, url, publicKey string) (Store, error)
	RemoveExtensionStore(ctx context.Context, id string) error

	SourceSettings(ctx context.Context, source string) (SourceSettings, error)
	// SetSourceSetting 写一项设置，返回写后的全部设置（别的设置的可见性、选项可能随之变）。
	SetSourceSetting(ctx context.Context, source, id, value string) ([]Setting, error)
}
