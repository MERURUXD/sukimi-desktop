# Sukimi Desktop 贡献指南

面向贡献者及协助贡献的代理，适用于开发、审查和 Issue 维护。在本地先运行 `git status --short`，只改任务相关内容。注释遵循相邻代码的语言和风格。仅通过 API 操作 Issue 时，先读默认分支的本指南。按用户指定语言或当前对话语言沟通。

## 代码与数据边界

- Windows 和 macOS 原生客户端，使用 Go 与 MyGo，不嵌网页。版本和工具以 `go.mod` 为准。根目录 `main.go` 只负责启动，界面与测试在 `internal/app/`，平台差异优先查 `platform.go`。
- 界面依赖 `internal/backend/` 的接口。由 `internal/connect/` 识别服务端、创建会话，具体实现放在 `internal/suwayomi/` 和 `internal/shiki/`。按后端能力显示功能。
- 开发和测试只用虚构数据，使用 `internal/suwayomi/apitest` 或导入虚构数据的进程内 Shiki。不要写真实服务端或触发外部抓取。`SUKIMI_DEMO=1 go run .` 用临时数据演示，素材目录可用 `SUKIMI_DEMO_DATA` 指定，不提交素材。
- 不索取、代填或保存登录密码。令牌和 Cookie 不进日志、快照或提交，请求日志只记操作名、耗时和结果。不公开真实地址、个人路径或书库数据。
- 刷新令牌使用平台加密存储（Windows DPAPI、macOS 钥匙串密钥）。配置、令牌、离线副本和进度写盘时原子替换，读失败保留原件。切换或重置会话时隔离旧数据、缓存和异步结果。
- 本机配置和留档不强制加入 Git，提交内容不依赖本机文件。文本使用 LF。

## 开发与验证

- 修复根因，补能在旧实现上失败的回归测试。重构保持可观察行为。注释只解释非显然的约束与取舍。反复出错的约定优先用测试或静态检查守住。
- 修改 GraphQL 操作后运行 `go generate ./internal/suwayomi`。界面文案同步更新 `locales/zh-Hans.json` 和 `locales/en.json`，运行 `go tool mygo generate`。不手改生成文件。仅在确需同步 schema 时使用 `internal/tools/fetchschema`。依赖变更后运行 `go run ./internal/tools/licenses` 更新许可证。
- 用 `go run ./internal/tools/testall` 验证，同时检查 gofmt、go vet、MyGo vet 与消息目录。不要依赖 CI 代跑测试。报告实际运行的检查、结果及未验证项和原因。

| 时机 | testall 参数 |
|---|---|
| 开发中定向验证 | `-run X` 只匹配应用包顶层测试，跳过其他包 |
| 推送审查修复前 | 至少 `-quick`，跳过标有 `heavyTest(t)` 的重测试 |
| 开 PR 前，或审查修复涉及动画、玻璃、首页编辑、周视图、封面飞行 | 无参数跑全套 |
| 公共逻辑、共享状态、并发、持久化或依赖变更 | 全套之外另跑 `-race`，需要可用的 C 编译器。默认跳过重测试，排查时用 `-race -race-heavy` |

界面测试用 MyGo `ui.NewTester`，查找、点击及断言文案用 `zh.Xxx(...)`，虚构数据和措辞测试除外。隔离并清理协程、定时器和临时目录。按快速层报告标记慢测试，不削弱断言。

## 界面设计

修改界面前先读[全局设计规范](design/foundations.md)。设置页另读[设置页规范](design/settings.md)，使用 `settings_kit.go` 原语，二级页登记到 `settingsPages`。

- `ui.Overlay` 根元素显式定键，前层关闭不能让后层丢状态。只在确定紧接着创建元素时调用 `c.Key`。
- 改交互或动效时检查中途打断和窗口缩放。改可见动效还要用虚构数据录制最终实现，正常速度展示触发前、过渡和落定，双向动效录两个方向。优先用 MyGo Tester 驱动并逐帧导出 MP4。检查成片，交付时附视频并注明离屏或原生录制，视频放仓库外。

## Issue

先查开放 Issue，同一根因优先补充原单。标题用英文 `type(scope)` 加中文概述，如 `fix(reader): 修复双页裁边后高度不一致`。已有优先级放正文开头，不自行定级。正文按以下顺序写，省略不适用的可选节。

1. `## 背景` 写目标，缺陷写已知复现条件、实际与预期表现。
2. `## 初步定位`（可选）列源码和证据，区分事实与假设。
3. `## 范围与要求` 明确场景、边界与需保留的行为，候选方案不写成硬性要求。
4. `## 验收标准` 用 `- [ ]` 列可验证的结果，覆盖相关平台、状态与回归场景。
5. `## 关联与约束`（可选）列关联 Issue、PR、依赖和验证限制。

保留原需求、证据、讨论和已完成勾选项，不擅改标签或关闭。审查发现按共同根因归并，区分源码、离屏和真机证据。只写读者可理解、可复核的信息。

## 提交、审查与发布

- 每次提交和每个 PR 聚焦一件事。标题用 Conventional Commits，英文 `type(scope)` 加简体中文描述，破坏性变更标 `!`。提交正文用中文说明原因与改动。
- 贡献者从分支向 main 提 PR，不直接推送 main。验证通过后默认 Ready for Review，尚未完成或明确要求时用 Draft。由维护者负责合并与发布。合并采用 squash，标题沿用 PR 标题。
- PR 正文用中文，信息自足。`## Summary` 先用 diff 代码块列文件与改动，再说明原因。`## Evidence` 列命令、结果和**未验证**项。`## Merge Danger` 用 **Door**（two-way / one-way）说明可逆性，用 **Blast Radius** 说明影响范围。
- 数据写入与迁移、离线清理、鉴权和会话、依赖次版本以上升级、打包配置按高风险处理，补测试并说明风险。
- 开 PR 后审查实际差异。优先检查数据损坏、跨会话混用、隐私、崩溃、构建失败和功能回归。按影响列出位置、触发条件与后果。逐条核实意见，按根因检查调用链，性能结论要有实际负载下的测量。在对应讨论解释不采纳的理由。连续两轮出现同类问题时重新评估设计，涉及重大重构或风险不明时暂停自动修复并说明。
- 普通 PR 不改版本、不推标签。发布时同步 `mygo.json` 和 `internal/app/settings.go` 的 `appVersion`。打包用 `go run ./internal/tools/release`，在对应平台指定 `-platform windows/amd64` 或 `-platform darwin/arm64`，产物在 `build/`。Windows 带 `mygo_nowebview`，macOS 未指定签名身份时用临时签名。
- [Dev Build](.github/workflows/dev-build.yml) 在 main 更新或手动触发时构建，仅在 main 上更新滚动预发布 `dev` 和同名标签，不手动改动。客户端检查最新正式 Release，预发布不会推送给用户。
