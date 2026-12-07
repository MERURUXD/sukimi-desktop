package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 读写由 download_settings.go 串行处理，一次仅写一组并以服务端读回为准。
func (a *app) downloadSettingsView() {
	unported("settings_downloads.go:app.downloadSettingsView")
}

// 源格式和目标格式，取值照 download_settings.go 的 prepareDownloadRules。
var (
	convSources = []string{"image/png", "image/jpeg", "image/webp", "image/avif", "image/heif", "image/gif", "default"}
	convTargets = []string{"image/jpeg", "image/png", "image/webp"}
)

// conversionRules：任一改动都会整份提交；服务端规则带超时、请求头等高级选项时只看不改，免得抹掉。
func (a *app) conversionRules(key string, list backend.DownloadConversionList, off bool, save func([]backend.DownloadConversion)) {
	unported("settings_downloads.go:app.conversionRules")
}
