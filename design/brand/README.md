# Sukimi 品牌图标

| 资源 | 用途 |
| --- | --- |
| `source/*.svg`、`source/slate.png`、`studio.json` | 三片书页的原始轮廓、底板和两套 Cycles 材质。59 为珊瑚，67 为蓝紫。 |
| `resources/icon.png`、`resources/icon-dev.png` | 仓库根目录下的 1024 px 母图。供 Windows 打包、应用内预览、运行时切换和 macOS 无法编译图标目录时回退。 |
| `Default.icon`、`Dev.icon` | Icon Composer 文档。各自的 `Assets/Pages.png` 也是独立透明底品牌标志。 |
| `menu.svg`、`symbol.png`、`resources/icons/menu.png` | 简化单色符号与 36 px 菜单栏模板。mygo 将模板设为 18 pt，交给 AppKit 着色。 |
| `resources/icons/tray*.png` | Windows 32 px 托盘，使用简化轮廓与浅色外沿。 |

## 重新导出

在仓库根目录执行。需要 Blender 5.3、Python 3、NumPy 和 Pillow。日常打包使用已导出的资源，不依赖 Blender。

```sh
blender -b --factory-startup --python-exit-code 1 -P design/brand/fold.py
blender -b --factory-startup --python-exit-code 1 -P design/brand/matte.py
python3 design/brand/export.py
```

单独修改菜单栏时，运行 `python3 design/brand/export.py --menu-only` 即可导出单色符号与模板，无需 Blender。

第一步重新渲染两张母图，保留现有母图时可跳过。第二步用相同的正交相机和网格输出透明遮罩。第三步移除底板在轮廓边缘的混色，重建两个 Icon Composer 文档和小尺寸资源。三片之间的透色已由 Cycles 渲染，因此把书页保留为一组，系统提供独立底板。菜单栏沿用平面标志的长弧线，在 `menu.svg` 的 18 点坐标系中收窄首页、拉开页缝。每页使用一条绝对坐标的 M、C、Z 路径。Windows 彩色托盘在 `export.py` 单独保留较厚的轮廓。

## 构建与验证

- 常规发布走 `go run ./internal/tools/release`。macOS 使用 Xcode 26 的 actool 编译 Assets.car 与兼容 ICNS。没有可用的编译器时，mygo 从相应母图生成 ICNS。
- Windows 由 mygo 将 16、24、32、48、64、128、256 px 图像写入 EXE 和 NSIS 安装、卸载图标。开始菜单和桌面快捷方式指向 EXE。
- `mygo dev` 自动读取同名的 -dev PNG。滚动开发构建在一次性检出目录运行 `scripts/dev-icons.cjs` 改写打包配置，并通过 MYGO_LDFLAGS 设置运行时默认值。该脚本会修改 mygo.json，请勿在日常工作区执行。
- 对比包内 CFBundleIconName、AppIcon.icns 和 Assets.car，确认两套配色和签名。在 Windows 核对 EXE 的 RT_GROUP_ICON 与 RT_ICON，并实测不同 DPI 的托盘。切换外观设置时，菜单栏应保持同一个模板。
