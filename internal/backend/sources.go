package backend

import "context"

type ContentRating string

const (
	Safe  ContentRating = "safe"
	Mixed ContentRating = "mixed"
	Adult ContentRating = "adult"
)

// Source 是一个可浏览的图源。Icon 是服务端路径，经 Conn.Fetch 取。
type Source struct {
	Unavailable bool          `json:"unavailable,omitempty"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Lang        string        `json:"lang,omitempty"`
	Icon        string        `json:"icon,omitempty"`
	Rating      ContentRating `json:"rating,omitempty"`
	Latest      bool          `json:"latest,omitempty"` // 有「最新」列表
	// Extension、Version 是提供它的扩展名与版本。
	Extension string `json:"extension,omitempty"`
	Version   string `json:"version,omitempty"`
}

// Extension 是装上的或可装的扩展（Shiki 叫插件）。ID 由实现定，界面只拿它当不透明的键。
type Extension struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Lang      string        `json:"lang,omitempty"`
	Version   string        `json:"version,omitempty"`
	Icon      string        `json:"icon,omitempty"`
	Installed bool          `json:"installed,omitempty"`
	Update    bool          `json:"update,omitempty"` // 装上的有新版本
	Rating    ContentRating `json:"rating,omitempty"`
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
	// Fingerprint 是固定下来的签名公钥指纹（Shiki），别的服务端为空。
	Fingerprint string
}

// SignedStores 是按固定公钥验签的扩展仓库（Shiki）。Conn 不一定实现，界面用类型断言取。
type SignedStores interface {
	// StoreKeyOptional 报告加仓库时能否不给公钥、由服务端从仓库取来固定。
	StoreKeyOptional(ctx context.Context) (bool, error)
	// RefreshExtensionStore 重取仓库列表；公钥变了报 StoreKeyChangedError，固定的公钥不动。
	RefreshExtensionStore(ctx context.Context, id string) error
	// TrustStoreKey 把固定的公钥换成 change 里的新公钥，只在管理员确认后调用。
	TrustStoreKey(ctx context.Context, change StoreKeyChange) error
}

// StoreKeyChange 是一个仓库改用了别的密钥签名。
type StoreKeyChange struct {
	Store                        string // 仓库 ID
	PublicKey, Fingerprint       string // 固定着的
	NewPublicKey, NewFingerprint string // 仓库现在公布的
}

// StoreKeyChangedError：刷新、安装或更新时发现仓库公钥变了。
type StoreKeyChangedError struct {
	Change StoreKeyChange
	Err    error
}

func (e *StoreKeyChangedError) Error() string { return e.Err.Error() }
func (e *StoreKeyChangedError) Unwrap() error { return e.Err }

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
	// Login 是登录图源网站账号的表单（只有 text 与 secret，Value 是默认值），图源不能登录时为空。
	// 登录换回的凭据存成这个图源的 secret 设置。
	Login []Setting
}

// SourceLogins 让图源登录它网站的账号（Shiki）。Conn 不一定实现，界面用类型断言取。
// 表单的值（含密码）只随这一次请求发出，实现不保存、不写进错误信息。
type SourceLogins interface {
	// LoginSource 用填好的表单登录，按字段键给值，返回登录后的全部设置。
	LoginSource(ctx context.Context, source string, values map[string]string) ([]Setting, error)
	// ClearSourceSecret 清掉一项 secret 设置（id 同 SetSourceSetting），返回清后的全部设置。
	// 登录换回的凭据存在 secret 设置里，清掉那一项即退出登录；服务端不说是哪一项，由用户选。
	ClearSourceSecret(ctx context.Context, source, id string) ([]Setting, error)
}

// ExtensionUploads 用本地的插件文件安装或更新扩展（Shiki）。Conn 不一定实现，界面用类型断言取。
// 文件不经仓库，没有仓库签名可验；从仓库装的插件不能被它替换。
type ExtensionUploads interface {
	// UploadExtension 返回装上的扩展 ID 与版本。
	UploadExtension(ctx context.Context, module []byte) (id, version string, err error)
}

// Roles 说当前账号是不是管理员（Shiki）。Conn 不一定实现，没实现的服务端不分角色，界面按管理员给。
// 只有管理员能管扩展与仓库、改图源设置、删下载；会话恢复或登录后即可用。
type Roles interface {
	Admin() bool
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
