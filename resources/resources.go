// Package resources holds assets embedded in the executable. go:embed cannot refer to parent directories,
// so put the declarations next to their assets. MyGo excludes Go sources when it copies this directory.
package resources

import _ "embed"

// Embed the font in the executable; mygo.json excludes the TTF from the copied resources.
// scripts/subset_fonts.py extracts common Noto Sans SC characters. Glyphs not included fall back to the system fonts.
var (
	//go:embed fonts/spacegrotesk/SpaceGrotesk.ttf
	SpaceGrotesk []byte
	//go:embed fonts/notosanssc/NotoSansSC.ttf
	NotoSansSC []byte
)

// Application icon colour variants.
var (
	//go:embed icon.png
	Icon []byte
	//go:embed icon-dev.png
	IconDev []byte
	//go:embed icons/menu.png
	MenuTemplate []byte
	//go:embed icons/tray.png
	Tray []byte
	//go:embed icons/tray-dev.png
	TrayDev []byte
)

// ThirdPartyLicenses 由 go run ./internal/tools/licenses 生成。
//
//go:embed third-party-licenses.txt
var ThirdPartyLicenses string
