package backend

import "context"

// ServerConfig 是服务端本身的设置（Shiki），所有用户共用，只有管理员能读写，
// 别的用户报 ErrForbidden。Conn 不一定实现，界面用类型断言取。
type ServerConfig interface {
	ServerSettings(ctx context.Context) (ServerSettings, error)
	// SetServerSettings 只发 p 里给了的项（服务端不认的项会整个请求被拒），返回改后的全部设置。
	SetServerSettings(ctx context.Context, p ServerSettingsPatch) (ServerSettings, error)
}

// ServerSettings 的取值范围由服务端判，界面只挡明显填错的。
type ServerSettings struct {
	// LibraryUpdateHours 是定时更新所有人书库的间隔，0 为不更新，否则至少 6。
	LibraryUpdateHours int
	// UpdateSourcesAtOnce 是更新书库时同时问的图源数，1–10。
	UpdateSourcesAtOnce int
	// DownloadsAtOnce 是同时下载的章数，1–10，同一图源一次一章。
	DownloadsAtOnce int
	// DownloadsMaxMiB 是已下载的总量上限，0 为不限，否则至少 64；调低不删已下载的。
	DownloadsMaxMiB int
	// ImageCacheMiB 是图片缓存上限，至少 64。
	ImageCacheMiB int
	// Proxy 是服务端所有出站请求走的代理，scheme://host:port，不带账号密码；空为直连。
	Proxy string
	// PluginFakeIP 放行 fake-ip 代理（Clash 等的 TUN / fake-ip 模式）给域名的假地址段 198.18.0.0/15；
	// 不放行时这类机器上所有图源都连不上。放行后由代理自己解析域名，插件可能借此连到本机或内网。
	PluginFakeIP bool
	// BackupHours 是服务端整份备份的间隔，0 为不备份；BackupKeep 是留几份。
	BackupHours, BackupKeep int
}

// ServerSettingsPatch 里为 nil 的项不改。
type ServerSettingsPatch struct {
	LibraryUpdateHours, UpdateSourcesAtOnce, DownloadsAtOnce *int
	DownloadsMaxMiB, ImageCacheMiB                           *int
	Proxy                                                    *string
	PluginFakeIP                                             *bool
	BackupHours, BackupKeep                                  *int
}
