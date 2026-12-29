package backend

import "context"

type ContentRating string

const (
	Safe  ContentRating = "safe"
	Mixed ContentRating = "mixed"
	Adult ContentRating = "adult"
)

// Source is a browsable manga source. Icon is a server-relative path retrieved with Conn.Fetch.
type Source struct {
	Unavailable bool          `json:"unavailable,omitempty"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Lang        string        `json:"lang,omitempty"`
	Icon        string        `json:"icon,omitempty"`
	Rating      ContentRating `json:"rating,omitempty"`
	Latest      bool          `json:"latest,omitempty"` // Has a latest-updates listing.
	Local       bool          `json:"local,omitempty"`  // Local comics source indexed from disk.
	// Extension and Version describe the provider; Version may be unavailable.
	Extension string `json:"extension,omitempty"`
	Version   string `json:"version,omitempty"`
}

// Extension is installed or available to install (Shiki calls it a plugin). The backend defines ID; the UI treats it as an opaque key.
type Extension struct {
	// Origin is the live repository selected for installation. Cached rows are display-only.
	Origin    ExtensionOrigin `json:"-"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Lang      string          `json:"lang,omitempty"`
	Version   string          `json:"version,omitempty"`
	Icon      string          `json:"icon,omitempty"`
	Installed bool            `json:"installed,omitempty"`
	Update    bool            `json:"update,omitempty"` // The backend reports an update for this installed extension.
	Rating    ContentRating   `json:"rating,omitempty"`
}

type ExtensionOrigin struct {
	RepoID         int64
	URL, PublicKey string
}

type ExtensionAction string

const (
	InstallExtension   ExtensionAction = "install"
	UpdateExtension    ExtensionAction = "update"
	UninstallExtension ExtensionAction = "uninstall"
)

// Store is an extension repository. Its backend-defined ID is used when removing it.
type Store struct {
	ID, URL, Name string
	Badge         string
	Legacy        bool
	// Fingerprint identifies Shiki's pinned signing public key. Other backends leave it empty.
	Fingerprint string
}

// SignedStores is an optional Conn interface for Shiki extension repositories verified against pinned public keys. The UI checks for it with a type assertion.
type SignedStores interface {
	// StoreKeyOptional reports whether the server can fetch and pin the repository key when adding a store without an explicit key.
	StoreKeyOptional(ctx context.Context) (bool, error)
	// RefreshExtensionStore reloads the repository listing. A key change returns StoreKeyChangedError and leaves the pinned key unchanged.
	RefreshExtensionStore(ctx context.Context, id string) error
	// TrustStoreKey requests a key rotation from change.PublicKey to change.NewPublicKey. Call it only after administrator confirmation.
	TrustStoreKey(ctx context.Context, change StoreKeyChange) error
}

// StoreKeyChange describes a repository that now advertises a different signing key.
type StoreKeyChange struct {
	Store                        string // Repository ID.
	PublicKey, Fingerprint       string // Currently pinned.
	NewPublicKey, NewFingerprint string // Currently advertised by the repository.
}

// StoreKeyChangedError reports a repository key change detected during refresh, installation, or update.
type StoreKeyChangedError struct {
	Change StoreKeyChange
	Err    error
}

func (e *StoreKeyChangedError) Error() string { return e.Err.Error() }
func (e *StoreKeyChangedError) Unwrap() error { return e.Err }

// Setting describes a source setting and its current value, or its default if unset. Values are always strings:
//
//   - toggle: "true" or "false"
//   - text: arbitrary text
//   - select: one Option.Value, possibly an old value no longer in Options after a source update
//   - multi: a JSON array of Option.Value strings, such as ["zh","en"]
//   - secret: a credential (such as an API key) that the server does not return. Value is always empty; Set reports whether the server has stored it.
//
// Preserve unknown types for read-only display. Keep all setting values out of snapshots, logs, and error messages; they may contain credentials.
type Setting struct {
	ID      string // Opaque handle used when writing this setting.
	Key     string // Server-supplied setting key; may be empty.
	Type    string
	Name    string
	Summary string
	Options []Option
	Value   string
	Set     bool // Meaningful only for secret settings.
	Hidden  bool
	// Disabled settings are read-only.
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

// SourceSettings contains all settings for a source, in server order.
type SourceSettings struct {
	Name     string // Source name.
	Settings []Setting
	// Login is the form for signing in to the source's website. It has only text and secret fields; Value holds the default. An empty form indicates that sign-in is unavailable.
	// Credentials obtained from sign-in are stored as secret settings for this source.
	Login []Setting
}

// SourceLogins is an optional Conn interface for signing in to a source's website (Shiki). The UI checks for it with a type assertion.
// Submit form values, including passwords, only with that request. The implementation must not retain them or include them in errors.
type SourceLogins interface {
	// LoginSource signs in with the submitted form values keyed by field and returns all settings after sign-in.
	LoginSource(ctx context.Context, source string, values map[string]string) ([]Setting, error)
	// ClearSourceSecret clears one secret setting by ID, as in SetSourceSetting, and returns all settings afterward.
	// Clearing the secret that holds the sign-in credential removes the stored login. The server does not identify that setting; the user selects it.
	ClearSourceSecret(ctx context.Context, source, id string) ([]Setting, error)
}

// ExtensionUploads is an optional Conn interface for installing or updating extensions from local plugin files (Shiki). The UI checks for it with a type assertion.
// Local files have no repository signature to verify and cannot replace plugins installed from a repository.
type ExtensionUploads interface {
	// UploadExtension returns the ID and version of the installed extension.
	UploadExtension(ctx context.Context, module []byte) (id, version string, err error)
}

// Roles is an optional Conn interface that reports whether the current account is an administrator (Shiki). If it is absent, the UI treats the account as an administrator.
// Only administrators can manage extensions and repositories, change source settings, or delete downloads. The role is available after session restoration or sign-in.
type Roles interface {
	Admin() bool
}

// Extensions covers source listings, extensions, extension repositories, and source settings.
// An incomplete result, such as a missing list or an unconfirmed write, returns ErrIncomplete.
type Extensions interface {
	Sources(ctx context.Context) ([]Source, error)
	// Extensions lists installed and available extensions, excluding obsolete entries that are not installed.
	Extensions(ctx context.Context) ([]Extension, error)
	ChangeExtension(ctx context.Context, target Extension, action ExtensionAction) error
	// UpdateExtensions updates several extensions. An error may follow a partial update, so reload the listing afterward.
	UpdateExtensions(ctx context.Context, ids []string) error

	ExtensionStores(ctx context.Context) ([]Store, error)
	// AddExtensionStore returns the added repository. Shiki uses publicKey to verify plugin signatures; Suwayomi does not use it.
	AddExtensionStore(ctx context.Context, url, publicKey string) (Store, error)
	RemoveExtensionStore(ctx context.Context, id string) error

	SourceSettings(ctx context.Context, source string) (SourceSettings, error)
	// SetSourceSetting writes one value and returns the resulting settings; visibility and options can change. A failed reread does not mean the write failed.
	SetSourceSetting(ctx context.Context, source, id, value string) ([]Setting, error)
}
