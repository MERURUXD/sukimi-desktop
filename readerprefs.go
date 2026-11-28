package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const (
	enhanceOff     = "off"
	enhanceLanczos = "lanczos"
	enhanceSharpen = "sharpen"
	enhanceAuto    = "auto"
	enhanceAIBW    = "ai_bw"
	enhanceAIColor = "ai_color"

	upscaleCacheLimitDefaultMB = 1024
)

// 阅读器偏好，选项值与网页版 features/reader/settings.ts 一致，首项为默认。
var (
	readerFits = []option{{value: "screen"}, {value: "width"}, {value: "height"}, {value: "original"}}
	// 网页版没有「跟随外观」，桌面端保留原来随深浅色的底色作默认
	readerBgs      = []option{{value: "auto"}, {value: "black"}, {value: "gray"}, {value: "white"}}
	readerTaps     = []option{{value: "auto"}, {value: "lr"}, {value: "tb"}, {value: "off"}}
	readerEnhances = []option{
		{value: enhanceOff},
		{value: enhanceLanczos},
		{value: enhanceAuto},
		{value: enhanceAIBW},
		{value: enhanceAIColor},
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
	return mode == enhanceAuto || mode == enhanceAIBW || mode == enhanceAIColor
}

func readerEnhanceOption(m locales.Messages, mode string) option {
	switch mode {
	case enhanceLanczos:
		return option{mode, m.ReaderEnhanceLanczos()}
	case enhanceAuto:
		return option{mode, m.ReaderEnhanceAuto()}
	case enhanceAIBW:
		return option{mode, m.ReaderEnhanceAIBW()}
	case enhanceAIColor:
		return option{mode, m.ReaderEnhanceAIColor()}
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

// readerEnhanceOptionsFor 根据已安装插件情况返回可选画面增强模式；
// 未安装任何超分引擎时隐藏强增强项，但若当前已选中某个模式仍保留该项以便切换。
func readerEnhanceOptionsFor(m locales.Messages, installed map[upscale.EngineID]bool, current string) []option {
	opts := []option{
		readerEnhanceOption(m, enhanceOff),
		readerEnhanceOption(m, enhanceLanczos),
	}
	hasAI := installed[upscale.EngineWaifu2x] || installed[upscale.EngineRealCUGAN]
	if hasAI {
		opts = append(opts,
			readerEnhanceOption(m, enhanceAuto),
			readerEnhanceOption(m, enhanceAIBW),
			readerEnhanceOption(m, enhanceAIColor),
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
	if c.ReaderEnhance == enhanceSharpen {
		return enhanceLanczos
	}
	return readerEnhances[pick(readerEnhances, c.ReaderEnhance)].value
}

func (c *config) readerSharpen() bool {
	return c.ReaderSharpen || c.ReaderEnhance == enhanceSharpen
}

func (c *config) upscaleModel(raw string) upscale.ModelID {
	if raw == "" {
		return ""
	}
	if m, ok := upscale.LookupModel(upscale.ModelID(raw)); ok {
		return m.ID
	}
	return ""
}

func (c *config) upscaleModelBW() upscale.ModelID {
	return c.upscaleModel(c.UpscaleModelBW)
}

func (c *config) upscaleModelColor() upscale.ModelID {
	return c.upscaleModel(c.UpscaleModelColor)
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

// 长条无缝时不裁边，免得条漫接缝错开（同网页版 Webtoon 模式）
// look 是页面处理设置；seamless 为无缝长条，不裁边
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

// 点击分区：自动时分页左右分、长条上下分。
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

// 背景上的文字色：选了黑、深灰时浅色外观下也用浅字，白底时用深字。
func readerInk(t *ui.Theme, bg string) (ink, muted ui.Color) {
	dark := t.Dark
	switch bg {
	case "black", "gray":
		dark = true
	case "white":
		dark = false
	}
	if dark {
		return ui.RGBA(255, 255, 255, 0.92), ui.RGBA(255, 255, 255, 0.6)
	}
	return ui.RGBA(0, 0, 0, 0.88), ui.RGBA(0, 0, 0, 0.55)
}

func readerBackground(t *ui.Theme, bg string) ui.Color {
	switch bg {
	case "black":
		return ui.Hex("#000000")
	case "gray":
		return ui.Hex("#232427")
	case "white":
		return ui.Hex("#EDECE7")
	}
	if t.Dark {
		return ui.Hex("#0B0B0C")
	}
	return ui.Hex("#ECECEE")
}
