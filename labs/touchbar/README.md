# Touch Bar Lab

在实体 Touch Bar 上验证原生控件、自定义渲染、材质、触摸手势、动态布局、性能和系统行为的实验程序，以及与 MyGo 的集成实验。不随应用打包，画面是能力验证用的测试图样，不是界面设计。

需要带 Touch Bar 的 MacBook Pro、macOS 14 或更高版本（玻璃材质需 26，`effectIsInteractive` 需 27）和 Xcode。

## 运行

系统设置里的触控栏显示方式是「展开的控制条」时，应用的内容不会显示。下面这条只给 Lab 的标识设置「App 控制」，不改全局设置，用完用 `off` 撤销（两者都会重启控制条）：

```bash
go run ./labs/touchbar -app-controls on
```

交互模式（左侧选实验，按右侧步骤在 Touch Bar 上操作，带状态变化的实验用右侧「下一步」逐步执行，事件记到 `build/touchbarlab/logs/`）：

```bash
go run ./labs/touchbar
```

自动轮播，逐个截取 Touch Bar、记录读数并按组拼图；过程中窗口会全屏、最小化和隐藏：

```bash
go run ./labs/touchbar -capture build/touchbarlab/capture
```

MyGo 集成实验：

```bash
go run ./labs/touchbar -mygo -capture build/touchbarlab/mygo-capture
```

`-only I,M6` 只跑 id 以这些前缀开头的实验（不适用于 `-mygo`）。截屏借用终端的屏幕录制授权。

`T` 组用私有 API 接管整条 Touch Bar（`presentSystemModalTouchBar`），在任何显示方式下都能出来，不需要 `-app-controls`。接管期间控制条按键不可用，退出 Lab 即归还。

## 代码

| 路径 | 内容 |
|---|---|
| `Sources/Lab.swift` | 实验的数据形状（`Scenario` / `Stage` / `Step`）、窗口、记录与自动模式 |
| `Sources/Surfaces.swift` | 可复用的底件：定宽画布、CADisplayLink 视图、Metal 视图、帧节拍统计 |
| `Sources/Takeover.swift` | 私有 API 接管的封装 `SystemModal` 与 `T` 组实验 |
| `Sources/Input.swift` | 原始触摸记录器 `TouchSurface`、分页轨道 `PageTrack`、原生滑块的松手探针 |
| 其余 `Sources/*.swift` | 每个文件一组实验 |
| `main.go`、`sheet.go` | 构建、驱动、截屏、系统进程占用、拼图 |
| `mygo/` | MyGo 窗口 + Swift 原生模块（`bridge/`），以及只用 Objective-C 运行时的对照路线 |

加一个实验：在对应文件的数组里添一个 `Scenario`，`build` 返回一套新的 `NSTouchBar`；需要多个状态时填 `steps`，需要读数时填 `measure`。

改了 `mygo/bridge/bridge.go` 的接口后：

```bash
go tool mygo generate ./labs/touchbar/mygo/bridge
```
