package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	enhanceOff     = "off"
	enhanceLanczos = "lanczos"
	enhanceSharpen = "sharpen"
	enhanceAuto    = "auto"
	enhanceAI      = "ai"

	upscaleCacheLimitDefaultMB = 1024
)

// Reader preference values use the web app's features/reader/settings.ts conventions; the first option is the default.
var (
	readerFits = []option{{value: "screen"}, {value: "width"}, {value: "height"}, {value: "original"}}
	// The web app lacks Follow Appearance. Desktop keeps its theme-dependent background as the default.
	readerBgs      = []option{{value: "auto"}, {value: "black"}, {value: "gray"}, {value: "white"}}
	readerTaps     = []option{{value: "auto"}, {value: "lr"}, {value: "tb"}, {value: "off"}}
	readerEnhances = []option{
		{value: enhanceOff},
		{value: enhanceLanczos},
		{value: enhanceAuto},
		{value: enhanceAI},
	}
)

func readerFitOptions(m locales.Messages) []option {
	return []option{
		{"screen", m.ReaderFitScreen()},
		{"width", m.ReaderFitWidth()},
		{"height", m.ReaderFitHeight()},
		{"original", m.ReaderFitOriginal()},
	}
}

func readerBgOptions(m locales.Messages) []option {
	return []option{
		{"auto", m.ReaderBackgroundAuto()},
		{"black", m.ReaderBackgroundBlack()},
		{"gray", m.ReaderBackgroundGray()},
		{"white", m.ReaderBackgroundWhite()},
	}
}

func readerTapOptions(m locales.Messages) []option {
	return []option{
		{"auto", m.ReaderTapAutomatic()},
		{"lr", m.ReaderTapHorizontal()},
		{"tb", m.ReaderTapVertical()},
		{"off", m.ReaderTapOff()},
	}
}

func readerDirectionOptions(m locales.Messages) []option {
	return []option{
		{"rtl", m.ReaderDirectionRTL()},
		{"ltr", m.ReaderDirectionLTR()},
	}
}

func isAIEnhance(mode string) bool {
	return mode == enhanceAuto || mode == enhanceAI
}

func readerEnhanceOption(m locales.Messages, mode string) option {
	switch mode {
	case enhanceLanczos:
		return option{mode, m.ReaderEnhanceLanczos()}
	case enhanceAuto:
		return option{mode, m.ReaderEnhanceAuto()}
	case enhanceAI:
		return option{mode, m.ReaderEnhanceAI()}
	default:
		return option{enhanceOff, m.ReaderEnhanceOff()}
	}
}

func readerEnhanceOptions(m locales.Messages) []option {
	opts := make([]option, 0, len(readerEnhances))
	for _, o := range readerEnhances {
		opts = append(opts, readerEnhanceOption(m, o.value))
	}
	return opts
}

// readerEnhanceOptionsFor chooses enhancement options based on installed plugins.
// Hide AI enhancements when the base engine is absent, except for an active option so it can still be changed.
func readerEnhanceOptionsFor(m locales.Messages, installed map[upscale.EngineID]bool, current string) []option {
	opts := []option{
		readerEnhanceOption(m, enhanceOff),
		readerEnhanceOption(m, enhanceLanczos),
	}
	hasAI := upscale.HasInstalled(installed)
	if hasAI {
		opts = append(opts,
			readerEnhanceOption(m, enhanceAuto),
			readerEnhanceOption(m, enhanceAI),
		)
		return opts
	}
	if isAIEnhance(current) {
		opts = append(opts, readerEnhanceOption(m, current))
	}
	return opts
}

const (
	preloadDefault = 3
	preloadMin     = 1
	preloadMax     = 10
)

func (c *config) readerFit() string { return readerFits[pick(readerFits, c.ReaderFit)].value }
func (c *config) readerBg() string  { return readerBgs[pick(readerBgs, c.ReaderBg)].value }
func (c *config) readerTap() string { return readerTaps[pick(readerTaps, c.ReaderTap)].value }
func (c *config) readerEnhance() string {
	switch c.ReaderEnhance {
	case enhanceSharpen:
		return enhanceLanczos
	case "ai_bw", "ai_color":
		return enhanceAI
	}
	return readerEnhances[pick(readerEnhances, c.ReaderEnhance)].value
}

func (c *config) readerSharpen() bool {
	return c.ReaderSharpen || c.ReaderEnhance == enhanceSharpen
}

func (c *config) upscaleModel() upscale.ModelID {
	if c.UpscaleModel == "" {
		return upscale.ModelWaifu2xV3Art
	}
	if m, ok := upscale.LookupModel(upscale.ModelID(c.UpscaleModel)); ok {
		return m.ID
	}
	return upscale.ModelWaifu2xV3Art
}

func (c *config) upscaleCacheLimit() int64 {
	if c.UpscaleCacheLimitMB <= 0 {
		return upscale.DefaultCacheLimit
	}
	return int64(c.UpscaleCacheLimitMB) << 20
}

func (c *config) readerPreload() int {
	if c.ReaderPreload == 0 {
		return preloadDefault
	}
	return min(preloadMax, max(preloadMin, c.ReaderPreload))
}

func (c *config) offsetFirst() bool { return c.ReaderOffset != "off" }

func (c *config) bright() int {
	if c.ReaderBright == 0 {
		return 100
	}
	return min(100, max(30, c.ReaderBright))
}

// Do not crop seamless strips: cropped edges can misalign Webtoon panel joins.
// look supplies page processing settings; seamless disables edge cropping for seamless strip mode.
func (c *config) look(seamless bool) pageLook {
	return pageLook{
		crop:   c.ReaderCrop && !seamless,
		bright: c.bright(), warm: min(60, max(0, c.ReaderWarm)),
		gray: c.ReaderGray, invert: c.ReaderInvert,
	}
}

func (c *config) autoNext() bool      { return c.ReaderAutoNext != "off" }
func (c *config) keepAwake() bool     { return c.ReaderAwake != "off" }
func (c *config) setAutoNext(v bool)  { c.ReaderAutoNext = onOff(v) }
func (c *config) setKeepAwake(v bool) { c.ReaderAwake = onOff(v) }
func (c *config) swipeVertical() bool { return c.ReaderSwipeY }

// Automatic tap zones split paged screens left/right and strip screens top/bottom.
func (c *config) tapZones(strip bool) string {
	switch z := c.readerTap(); {
	case z != "auto":
		return z
	case strip:
		return "tb"
	}
	return "lr"
}

func pairs(opts []option) [][2]string {
	out := make([][2]string, len(opts))
	for i, o := range opts {
		out[i] = [2]string{o.value, o.label}
	}
	return out
}

func cycleOption(opts []option, cur string) string {
	return opts[(pick(opts, cur)+1)%len(opts)].value
}

// Derive text contrast from the reading background. Black or dark gray uses light text even in light appearance; white uses dark text.
func readerInk(t *ui.Theme, bg string) (ink, muted s.Color) {
	if readerDark(t, bg) {
		return s.RGBA(255, 255, 255, 0.92), s.RGBA(255, 255, 255, 0.6)
	}
	return s.RGBA(0, 0, 0, 0.88), s.RGBA(0, 0, 0, 0.55)
}

// readerDark is true for black or gray, false for white, and otherwise follows the theme.
func readerDark(t *ui.Theme, bg string) bool {
	switch bg {
	case "black", "gray":
		return true
	case "white":
		return false
	}
	return t.Dark
}

func readerBackground(t *ui.Theme, bg string) s.Color {
	switch bg {
	case "black":
		return s.Hex("#000000")
	case "gray":
		return s.Hex("#232427")
	case "white":
		return s.Hex("#EDECE7")
	}
	if t.Dark {
		return s.Hex("#0B0B0C")
	}
	return s.Hex("#ECECEE")
}

// readerTheme derives the app theme matching the reading background polarity.
func readerTheme(t *ui.Theme, bg string, highContrast bool) *ui.Theme {
	return appTheme(readerDark(t, bg), highContrast)
}

type readerThemeKey struct {
	dark         bool
	highContrast bool
}

// readerThemed scopes body to the theme matching the effective reading background polarity,
// rebuilding when the background polarity or high-contrast preference changes.
func (a *app) readerThemed(attrs []s.Attr, body func()) {
	c := ui.Current()
	ui.DynamicOn(live(func() readerThemeKey {
		hc := c.Preferences().HighContrast || (kitPrefsPreview.Active && kitPrefsPreview.HighContrast)
		return readerThemeKey{dark: readerDark(c.Theme(), a.rc().readerBg()), highContrast: hc}
	}), func(k readerThemeKey) {
		rt := readerTheme(ui.Untrack(c.Theme), a.rc().readerBg(), k.highContrast)
		el := ui.Themed(rt).Style(s.Background(s.Transparent))
		if len(attrs) > 0 {
			el.Style(attrs...)
		}
		el.Children(body)
	})
}
