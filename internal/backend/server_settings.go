package backend

import "context"

// ServerConfig is shared Shiki server configuration. Only administrators can read or write it;
// other users get ErrForbidden. It is an optional Conn capability.
type ServerConfig interface {
	ServerSettings(ctx context.Context) (ServerSettings, error)
	// SetServerSettings sends only fields set in p and returns the resulting complete settings. An unsupported field rejects the entire request.
	SetServerSettings(ctx context.Context, p ServerSettingsPatch) (ServerSettings, error)
}

// The server validates ServerSettings ranges. The UI only filters clearly invalid input.
type ServerSettings struct {
	// LibraryUpdateHours is the interval for updating all users' libraries: zero disables it, otherwise at least six hours.
	LibraryUpdateHours int
	// UpdateSourcesAtOnce is the number of sources fetched concurrently during a library update, from 1 to 10.
	UpdateSourcesAtOnce int
	// DownloadsAtOnce is the number of concurrent chapter downloads, from 1 to 10, limited to one per source.
	DownloadsAtOnce int
	// DownloadsMaxMiB caps stored downloads: zero is unlimited, otherwise at least 64 MiB. Lowering it does not delete existing downloads.
	DownloadsMaxMiB int
	// ImageCacheMiB caps the image cache and is at least 64 MiB.
	ImageCacheMiB int
	// Proxy applies to all outbound server requests. Use scheme://host:port without credentials; empty connects directly.
	Proxy string
	// PluginFakeIP allows the synthetic 198.18.0.0/15 addresses supplied by a fake-IP proxy, such as in Clash TUN mode.
	// Such setups need this for sources to connect. Enabling it delegates DNS resolution to the proxy and may expose loopback or private networks to plugins.
	PluginFakeIP bool
	// BackupHours is the full-server backup interval; zero disables backups. BackupKeep is the retention count.
	BackupHours, BackupKeep int
}

// Nil fields in ServerSettingsPatch are unchanged.
type ServerSettingsPatch struct {
	LibraryUpdateHours, UpdateSourcesAtOnce, DownloadsAtOnce *int
	DownloadsMaxMiB, ImageCacheMiB                           *int
	Proxy                                                    *string
	PluginFakeIP                                             *bool
	BackupHours, BackupKeep                                  *int
}
