package backend

import (
	"context"
	"time"
)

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

// ServerBackups reports the server's own full backups and repairs the plugins that stop them. It is an optional Conn capability for administrators.
type ServerBackups interface {
	// ServerBackupFailure returns why the last backup failed, or nil when none has failed since the last good one or the server cannot tell.
	ServerBackupFailure(ctx context.Context) (*BackupFailure, error)
	// RepairExtension fetches a damaged plugin's file again from its repository. The server takes only the installed bytes or a newer version.
	RepairExtension(ctx context.Context, id string) error
}

// BackupFailure is a full server backup that was not made.
type BackupFailure struct {
	At time.Time
	// Damaged lists the plugins whose files were missing or damaged then. It is empty when something else went wrong.
	Damaged []DamagedExtension
}

type DamagedExtension struct {
	ID, Name string
	// FromFile means the plugin was installed from a file, so only that file repairs it (see ExtensionUploads).
	FromFile bool
}
