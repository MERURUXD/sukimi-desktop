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
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

// config lives in the data directory's config.json. The backend.FileKeyring stores encrypted authentication tokens separately under tokens/, scoped by server.
type config struct {
	path string
	// problem is the path retained when startup cannot read or decode the config. About shows the renamed backup (config.json.bad-*) or the unchanged original if renaming failed.
	problem string
	Server  string `json:"server"`
	// Account identifies the last connected server and user. If the server is unreachable, see lastAccount for the identity used to look up offline copies.
	Account *backend.Account `json:"account,omitempty"`
	// LastRemote is the server address used before switching to embedded Shiki. It pre-fills the address field when switching servers again.
	LastRemote string `json:"lastRemote,omitempty"`
	Reading    string `json:"reading,omitempty"`
	PagedDir   string `json:"pagedDir,omitempty"` // Restore this page-turn direction when leaving long-strip mode.
	// These reader preferences use the corresponding web app values. An empty value selects the default.
	ReaderFit           string `json:"readerFit,omitempty"`
	ReaderBg            string `json:"readerBg,omitempty"`
	ReaderTap           string `json:"readerTap,omitempty"`
	ReaderPreload       int    `json:"readerPreload,omitempty"`
	DownloadAhead       int    `json:"downloadAhead,omitempty"`  // Chapters the server downloads ahead of the one being read.
	ReaderAutoNext      string `json:"readerAutoNext,omitempty"` // "off" disables automatic chapter advance.
	ReaderAwake         string `json:"readerAwake,omitempty"`    // "off" disables keeping the display awake.
	ReaderDouble        bool   `json:"readerDouble,omitempty"`   // Show facing pages side by side in paged mode.
	ReaderOffset        string `json:"readerOffset,omitempty"`   // Keep the first page alone in double-page mode; "off" disables this.
	ReaderStitch        bool   `json:"readerStitch,omitempty"`   // Experimental: detect split two-page spreads, keep them paired, and process them as one spread.
	ReaderGap           bool   `json:"readerGap,omitempty"`      // Leave gaps between pages in long-strip mode (continuous vertical reading in the web app).
	ReaderCrop          bool   `json:"readerCrop,omitempty"`
	ReaderSplit         bool   `json:"readerSplit,omitempty"`         // Split a wide spread into two views, shown in reading order.
	ReaderSwipeY        bool   `json:"readerSwipeVertical,omitempty"` // Allow a vertical two-finger swipe to turn pages in paged mode.
	BrowseTouchBar      string `json:"browseTouchBar,omitempty"`
	ReaderTouchBar      string `json:"readerTouchBar,omitempty"` // While reading: empty uses the entire Touch Bar, "shared" keeps the Control Strip, and "off" disables the reader controls.
	ReaderEnhance       string `json:"readerEnhance,omitempty"`
	ReaderSharpen       bool   `json:"readerSharpen,omitempty"`
	UpscaleModel        string `json:"upscaleModel,omitempty"`
	UpscaleCacheLimitMB int    `json:"upscaleCacheLimitMB,omitempty"`
	// Remember layout per work by default ("off" disables it). Per-device mode writes only desktop-scoped keys, reads them first, and falls back to shared keys.
	ReaderRemember  string `json:"readerRemember,omitempty"`
	ReaderPerDevice bool   `json:"readerPerDevice,omitempty"`
	// For the brightness filter, 0 means 100%.
	ReaderBright int    `json:"readerBright,omitempty"`
	ReaderWarm   int    `json:"readerWarm,omitempty"`
	ReaderGray   bool   `json:"readerGray,omitempty"`
	ReaderInvert bool   `json:"readerInvert,omitempty"`
	Appearance   string `json:"appearance,omitempty"`
	AppIcon      string `json:"appIcon,omitempty"`
	OnClose      string `json:"onClose,omitempty"` // Empty means the user has not yet been asked what closing a window should do.
	LibrarySort  string `json:"librarySort,omitempty"`
	FlowBackdrop string `json:"flowBackdrop,omitempty"`
	// Show the detail page overview strip and its four info sheets by default; "off" hides them.
	DetailInfoStrip string `json:"detailInfoStrip,omitempty"`
	ChapterNotice   string `json:"chapterNotice,omitempty"`
	// Show the macOS menu bar icon by default; "off" hides it.
	MenuBarIcon string `json:"menuBarIcon,omitempty"`
	// In-app update channel: "dev" or "off". Empty follows the build, so only Dev builds track Dev without asking.
	UpdateChannel string `json:"updateChannel,omitempty"`
	// "off" stops background update checks; manual checks in About still work.
	UpdateAutoCheck string `json:"updateAutoCheck,omitempty"`
	// Limit new-chapter notifications to works on the shelves of remindShelves, which is Favorites on servers without shelves. Off by default.
	NoticeFavorites bool  `json:"noticeFavorites,omitempty"` // New-chapter notification baseline: the latest chapter's fetch time in seconds on the server clock. Zero records a baseline without notifying on first connect.
	NoticeSince     int64 `json:"noticeSince,omitempty"`
	// Local-only timestamp in seconds and user ID recorded when the user last left.
	LeftAt   int64  `json:"leftAt,omitempty"`
	LeftUser int    `json:"leftUser,omitempty"`
	NSFWBlur string `json:"nsfwBlur,omitempty"`
	// Hide NSFW works on Home. Like the web app, this preference defaults to on and is stored locally.
	NSFWHide string `json:"nsfwHide,omitempty"`
	// On servers with shelves their options decide instead. This is what they were last.
	ShelfMemory *shelfMemory `json:"shelfMemory,omitempty"`
	// Both preferences are local-only and on by default, matching the web app. "off" disables either one.
	LaterAutoRemove string `json:"laterAutoRemove,omitempty"`
	FavoriteFirst   string `json:"favoriteFirst,omitempty"`
	ShelvesFolded   bool   `json:"shelvesFolded,omitempty"` // The shelves in the sidebar are folded away.
	SidebarFolded   bool   `json:"sidebarFolded,omitempty"` // The sidebar is folded to a rail of icons.
	// The shelves used last, offered first in the shelf menu. Local only.
	ShelfRecents  *shelfRecents `json:"shelfRecents,omitempty"`
	PinnedSources []string      `json:"pinnedSources,omitempty"`
	// Nil means no selection was saved, so use the default. An empty slice selects every language.
	SourceLangs   *[]string    `json:"sourceLangs,omitempty"`
	ExtLangs      *[]string    `json:"extLangs,omitempty"`
	ShikiLocation string       `json:"shikiLocation,omitempty"`
	ShikiDir      string       `json:"shikiDir,omitempty"`
	ImageDir      string       `json:"imageDir,omitempty"`
	UpscaleDir    string       `json:"upscaleDir,omitempty"`
	CoverLimitMB  int          `json:"coverLimitMB,omitempty"`
	PageLimitMB   int          `json:"pageLimitMB,omitempty"`
	StoragePlan   *storagePlan `json:"storagePlan,omitempty"`
	// A zero OfflineLimitGB uses the default cap; a zero OfflineExpireDays disables automatic expiry.
	OfflineDir        string `json:"offlineDir,omitempty"`
	OfflineLimitGB    int    `json:"offlineLimitGB,omitempty"`
	OfflineExpireDays int    `json:"offlineExpireDays,omitempty"`
	// Logout sets this flag until a session enters the main screen again. While set, a failed connection must not fall back to offline copies.
	OfflineLocked bool `json:"offlineLocked,omitempty"`
	// Round-trip the legacy tuning values for downgrades, but do not apply them to the renderer.
	GlassLight   *glassTuning `json:"glassLight,omitempty"`
	GlassDark    *glassTuning `json:"glassDark,omitempty"`
	GlassStyle   string       `json:"glassStyle,omitempty"`
	GlassReflect string       `json:"glassReflect,omitempty"` // Enable Liquid Glass environment reflections by default; "off" disables them.
	TopBlur      bool         `json:"topBlur,omitempty"`      // Blur content progressively as it scrolls under the top edge.
	// Normalize the layout on read to handle old and invalid values.
	Home home.Layout `json:"home,omitzero"`
	// WeekShelf is the shelf each account's week view sets apart, by homeShelfScope.
	WeekShelf map[string]string `json:"weekShelf,omitempty"`
	// SimilarWorks holds the AniList entries the user chose for manga whose title led to another work, by similarKey.
	SimilarWorks map[string]int64 `json:"similarWorks,omitempty"`
	// SimilarHidden lists AniList works that are not to be recommended again.
	SimilarHidden []int64 `json:"similarHidden,omitempty"`
}

// lastAccount returns the last connected account. An unresolved account, including legacy Suwayomi identified only by its server address, remains unknown.
func (c *config) lastAccount() backend.Account {
	switch {
	case c.Account == nil && c.Server != "":
		return backend.Account{Instance: backend.SuwayomiAt(c.Server)} // Only Suwayomi existed before configs recorded the account.
	case c.Account == nil:
		return backend.Account{}
	}
	a := *c.Account
	if a.Kind == backend.Shiki && a.User > 0 {
		a.Known = true // Old Shiki configs omit Known; a positive user ID implies a resolved account.
	}
	return a
}

// The first entry in an option list is its default.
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
	// Indexed by glassStyle.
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

// setReading saves the page-turn direction separately so long-strip mode cannot erase it.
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

func (c *config) detailInfoStrip() bool { return c == nil || c.DetailInfoStrip != "off" }

func (c *config) setDetailInfoStrip(on bool) {
	c.DetailInfoStrip = onOff(on)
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

// laterAutoRemove enables removing completed works from Read Later.
func (c *config) laterAutoRemove() bool { return c.LaterAutoRemove != "off" }

// favoriteFirst puts favorites first in the library without changing ordering within the Favorites tab.
func (c *config) favoriteFirst() bool { return c.FavoriteFirst != "off" }

// glassReflect enables reflections of the surrounding environment in the Liquid Glass sidebar unless set to "off".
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

// renameConfig preserves an unreadable config. Tests can replace it to simulate a rename failure.
var renameConfig = os.Rename

func loadConfig(dir string) *config {
	c := &config{path: filepath.Join(dir, "config.json")}
	sweepConfigTemps(c.path)
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return c
	}
	// Move an unreadable or invalid config aside before using defaults, so a later save does not overwrite it.
	// If renaming also fails, disable persistence for this run and leave the original untouched.
	if err != nil || json.Unmarshal(b, c) != nil {
		keep := fmt.Sprintf("%s.bad-%s", c.path, time.Now().Format("20060102-150405"))
		path := c.path
		if err := renameConfig(c.path, keep); err != nil {
			keep, path = c.path, ""
		}
		*c = config{path: path, problem: keep}
	} else if c.GlassStyle == "liquid" || c.GlassStyle == "mygo" {
		// Migrate only the removed presets. Persist the normalized value on the next regular save.
		c.GlassStyle = glassStyles[glassRegular].value
	}
	return c
}

func (c *config) save() error {
	if c.path == "" {
		return nil // With no writable config path, keep settings in memory only.
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Write, sync and close a temporary file in the same directory before renaming it. An interrupted or failed temporary write leaves the existing config untouched.
	f, err := os.CreateTemp(dir, filepath.Base(c.path)+configTmp+"*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = storage.SyncFile(f)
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

// configTmp marks temporary save files. An exit before the rename can leave one behind for cleanup at the next launch.
const configTmp = ".tmp-"

func sweepConfigTemps(path string) {
	left, _ := filepath.Glob(path + configTmp + "*")
	for _, p := range left {
		os.Remove(p)
	}
}
