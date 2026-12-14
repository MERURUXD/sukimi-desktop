// Package resources 是嵌进可执行文件的资源。go:embed 不能引用上级目录，所以嵌入声明放在资源旁边；
// mygo 打包复制本目录时不带 Go 文件。
package resources

import _ "embed"

// 字体随可执行文件嵌入（mygo.json 的 resourcesExclude 不再把 ttf 复制到旁边）。
// Noto Sans SC 是 scripts/subset_fonts.py 裁出的常用字子集，缺的字回退到系统字体。
var (
	//go:embed fonts/spacegrotesk/SpaceGrotesk.ttf
	SpaceGrotesk []byte
	//go:embed fonts/notosanssc/NotoSansSC.ttf
	NotoSansSC []byte
)

// 应用图标的几种配色。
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
