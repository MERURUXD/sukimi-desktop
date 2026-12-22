# Sukimi Desktop 贡献指南

For an English contribution guide, see [CONTRIBUTING.md](CONTRIBUTING.md). For UI and Settings, see the [English design overview](design/overview.en.md).

Windows 与 macOS 原生漫画客户端，使用 Go 和 MyGo，不嵌网页。工具与依赖版本见 `go.mod`。本地先跑 `git status --short`，只改任务涉及的文件。以当前源码、配置与测试核对行为。按用户指定语言或对话语言沟通。

## 按任务阅读

- **界面开发或审查**　读[全局设计规范](design/foundations.md)，涉及设置再读[设置页规范](design/settings.md)。应用代码和测试在 `internal/app/`，平台差异见 `platform.go`，根目录 `main.go` 只负责启动。
- **后端**　界面依赖 `internal/backend/` 接口，按能力显示功能。`internal/connect/` 识别服务端并创建会话，具体实现见 `internal/suwayomi/` 和 `internal/shiki/`。
- **仅维护 Issue**　通过 API 操作也先读默认分支的本指南，遵守数据边界和下方 Issue 约定。

## 数据边界

- 只用虚构数据。测试用 `internal/suwayomi/apitest` 或进程内 Shiki。不写真实服务端、不触发外部抓取。`SUKIMI_DEMO=1 go run .` 使用临时数据，`SUKIMI_DEMO_DATA` 可指定素材目录，素材不提交。
- 不索取、代填或保存密码。令牌和 Cookie 不进日志、快照或提交。请求日志只记操作名、耗时和结果。不在公开内容中暴露真实服务端地址、个人路径或书库数据。
- 刷新令牌沿用平台加密存储。配置、令牌、离线副本和进度写盘时原子替换，读失败保留原件。会话切换或重置时隔离旧数据、缓存与异步结果。
- 被忽略的本机配置、决策和审计资料不得强制加入 Git。公开文档、Issue 和 PR 不依赖仓库外的私人资料。

## 开发与验证

修复根因，补能在旧实现上失败的回归测试。重构保持可观察行为。易反复出错的约定写成检查。注释沿用相邻风格，只解释非显然的约束和取舍。文本用 LF。

| 改动 | 同步操作，勿手改生成文件 |
|---|---|
| GraphQL 操作 | `go generate ./internal/suwayomi`，仅同步 schema 时用 `internal/tools/fetchschema` |
| 界面文案 | 更新 `locales/zh-Hans.json` 和 `locales/en.json`，运行 `go tool mygo generate` |
| 依赖 | `go run ./internal/tools/licenses` |

改动后至少跑相关测试。统一运行 `go run ./internal/tools/testall`，含 gofmt、go vet、MyGo vet 和消息目录检查。不要依赖 CI 代跑。交付时列明验证结果和未验证项及原因。

| 时机 | 参数 |
|---|---|
| 定向开发 | `-run X` 仅匹配应用包顶层测试 |
| 推送审查修复前 | 至少 `-quick`，跳过重测试 |
| 开 PR 前，或审查修复涉及动画、玻璃、首页编辑、周视图、封面飞行 | 无参数跑全套 |
| 公共逻辑、共享状态、并发、持久化或依赖变更 | 全套之外加跑 `-race`，需 C 编译器，默认跳过重测试，按需用 `-race -race-heavy` |

MyGo Tester 共用进程状态，界面测试不用 `t.Parallel()`。清理测试协程、定时器和临时目录。按快速层报告标记 `heavyTest(t)`，不削弱断言。界面测试用 `ui.NewTester`，操作和断言用 `zh.Xxx(...)`，虚构数据与措辞测试除外。可见动效须交付[预览视频](design/foundations.md#验收与交付)。

## Issue

先查开放 Issue，同一根因优先补原单。保留原需求、证据、讨论和勾选进度，不擅改标签或关闭。已有优先级放正文开头，不自行定级。标题同提交格式。正文按以下顺序写，省略不适用的可选节。

1. `## 背景` 写目标，缺陷写复现条件、实际与预期。
2. `## 初步定位`（可选）区分证据与假设，注明源码、离屏或真机验证。
3. `## 范围与要求` 列边界、保留行为，候选方案不写成硬性要求。
4. `## 验收标准` 用 `- [ ]` 列可验证结果，覆盖相关平台、状态和回归场景。
5. `## 关联与约束`（可选）列关联项、依赖和验证限制。

## 提交与审查

- 每次提交和每个 PR 聚焦一件事。标题遵循 Conventional Commits，用英文 `type(scope)` 加中文概述，如 `fix(reader): 修复双页裁边后高度不一致`，破坏性变更标 `!`。正文用中文，内容自足，不引用本机资料。
- 贡献者从分支向 main 提 PR，不直推 main。验证通过后默认 Ready for Review，尚未完成或明确要求时用 Draft。由维护者 squash 合并并沿用 PR 标题。
- PR 用 `## Summary` 先放 diff 代码块列文件与改动，再说明原因。`## Evidence` 列命令、结果和**未验证**项及原因。`## Merge Danger` 用 **Door**（two-way / one-way）说明可逆性，用 **Blast Radius** 说明影响范围。
- 改动布局、视觉、交互或共享控件的 PR 须在 `## Evidence` 附可直接查看的 **Before / After** 截图，纯文案改动列出前后文字，可能影响排版时再附截图。按[验收与交付](design/foundations.md#验收与交付)核对现有设计。缺少应附的对照时保留 Draft，审查通过前补齐。
- 配置与数据格式、数据写入与迁移、离线副本移动与清理、鉴权与会话、依赖次版本及以上升级、打包配置按高风险处理，补测试并说明风险。

## Code Review Rules

- 开 PR 后审查实际差异。只为本次引入或加重、值得合并前修复的问题开线程。按影响列出位置、触发路径和后果，核对已有保护与回退。即使少见，也要报告有明确路径的数据损坏、跨账号写入、隐私或安全风险。
- 检查功能、兼容性、崩溃、构建和明显卡顿。性能判断要有现实负载依据。测试问题说明会漏掉的回归或可复现的失败条件。不为纯风格偏好、无实际影响的假设或例行提醒开线程。
- 同一根因合并为一个线程。复审对照最新提交和已有讨论，检查修复及新增回归。已修复或有明确取舍的问题仅凭新证据重提。
- 逐条核实意见，检查相关调用链，在讨论中解释不采纳的理由。连续两轮出现同类问题时重评设计。需要重大重构或风险不明时，暂停自动修复与合并并说明。

## 打包

普通 PR 不改版本、不推标签、不发布。维护者发布时同步 `mygo.json` 和 `internal/app/settings.go` 的 `appVersion`。在目标平台用 `go run ./internal/tools/release` 加 `-platform windows/amd64` 或 `-platform darwin/arm64`，产物在 `build/`。[Dev Build](.github/workflows/dev-build.yml) 管理滚动预发布与 `dev` 标签，不手动修改。
