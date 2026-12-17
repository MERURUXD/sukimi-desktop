# Agent 工作指南

本文件适用于在 Sukimi Desktop 仓库中进行开发、修复、重构、测试、文档维护、代码审查及 Issue 创建与维护的 AI Agent，不限定工具或运行环境。以当前代码和配置为事实来源，不要仅凭文件名或旧记录推断行为。即使仅通过 GitHub API 或连接器操作 Issue，也应先读取目标仓库默认分支的本文件。

## 项目概览

Sukimi Desktop 是配合 Suwayomi Server 或 Shiki 使用的漫画桌面客户端，用 Go 和 [MyGo](https://github.com/egoist/mygo) 的原生界面编写，不嵌网页。

- 平台：Windows 与 macOS，macOS 支持尚未完成。刷新令牌加密后存文件：Windows 用 DPAPI（`internal/backend/dpapi_windows.go`），macOS 用登录钥匙串里的密钥（`internal/backend/keychain_darwin.go`，测试进程只用内存密钥），其他系统返回 `errors.ErrUnsupported`。新代码不要假定只有 Windows。
- 环境：Go 版本以 `go.mod` 为准；MyGo 与 genqlient 通过 `go.mod` 的 `tool` 指令以 `go tool` 调用，不需要另装。
- 根目录的 `main.go`：只是启动入口，不放应用代码。
- `internal/app/`（`package app`）：启动流程、窗口、各页面与面板、动效和设置，每个功能一组 `xxx.go` 与 `xxx_test.go`。下文只写文件名的应用层代码与检查都在这里。
- `internal/backend/`：与后端无关的接口、领域类型与令牌存储，界面只认它；`internal/connect/` 认出服务端并开会话，界面这一侧只有它能碰具体后端实现（`backend_guard_test.go` 守着）。
- `internal/suwayomi/`：Suwayomi GraphQL 客户端（genqlient 生成）、登录与续期、实时推送；`internal/suwayomi/apitest/` 是测试和演示共用的虚构服务端。
- `internal/shiki/`：Shiki 的实现（REST 与事件流，也能以内置模式在进程内运行 Shiki）；测试连进程内的真 Shiki 并导入虚构数据。
- `internal/` 其余子包：首页、迁移、离线副本、阅读进度、标记、Bangumi 追踪等独立逻辑；`internal/tools/` 是开发工具（`testall`、`fetchschema`）。
- `labs/touchbar/`：macOS Touch Bar 的能力实验程序与 MyGo 集成实验，不随应用打包，用法见其中的 `README.md`。
- `locales/`：`zh-Hans.json`（源语言）与 `en.json`，`catalog_gen.go` 由 MyGo 生成。
- `resources/`：图标、字体、第三方许可证，嵌入声明在 `resources/resources.go`；`scripts/`：Windows 下的打包、量测与许可证维护脚本。
- `mygo.json`：应用名、标识符、版本号和打包配置。
- `design/`：长期设计规范。设置页按 [design/settings.md](design/settings.md)：各栏只用 `internal/app/settings_kit.go` 的分组、行与状态原语，新设置先按规范找归属与控件。

## 开发约定

- 回复与任务交付说明使用用户指定的语言；未指定时遵循当前对话语言。代码注释遵循相邻代码的语言和既有风格（本仓库以简体中文为主），标识符沿用项目已有命名。Issue、提交与 PR 的格式见下文“Issue 编写与维护”和“提交与 PR”。
- 界面文案通过 `locales/` 的消息目录维护，同时更新 `zh-Hans.json` 与 `en.json`，不要在代码里写死某一种语言。
- 修改 `internal/suwayomi/` 下的 `*.graphql` 操作后，运行 `go generate ./internal/suwayomi` 重新生成 `generated.go`；改动消息目录后运行 `go tool mygo generate`。不要手动编辑生成文件。只有确需同步服务端 schema 时才运行 `go run ./internal/tools/fetchschema -url <服务端地址>`。
- 优先复用已有组件、动效和状态。修改保持聚焦，不为顺手“清理”扩大范围；重构时保留可观察行为。
- 修复问题要找到根因，不加临时补丁、延时或特殊分支；修 bug 时补一条在旧实现上失败的回归测试。
- 界面测试基于 MyGo 的 `ui.Tester`，在 CPU 上光栅化。耗时长的测试在开头调用 `heavyTest(t)`，快速层会跳过它们（`testall -quick` 会列出该标的）。测试要隔离并清理协程、定时器和临时目录，不要为了让测试通过而削弱原有有效断言。
- **动效预览**：新增、修改或修复可见动效时，用虚构数据录制最终实现，按正常速度展示触发前、过渡和落定后的画面。双向动效需展示两个方向。优先用 MyGo 的 `ui.Tester` 驱动实际交互并逐帧导出，编码为 MP4。交付前检查成片，在回复中附上视频并注明离屏渲染或原生窗口录制。视频放在仓库外，不进 Git。
- 能机械检查的约定写成测试或静态检查（见 `conventions_test.go`、`typography_test.go`、`overlayidentity_test.go`），不只写在文档里。
- 改动依赖后用 `go run ./internal/tools/licenses` 更新 `resources/third-party-licenses.txt`（`-check` 只检查）。

## 数据、安全与环境边界

- 不要索取、复制、提交或输出真实登录密码、令牌、服务端地址、个人路径或书库数据。开发和测试使用 `apitest` 的虚构服务端。
- `SUKIMI_DEMO=1` 启动本地虚构服务端演示，使用临时数据目录，不连真实服务端，也不读写真实配置和令牌；`SUKIMI_DEMO_DATA` 可指定演示素材目录，素材不进 Git（`/demo-data/`）。
- 配置、刷新令牌、离线副本和阅读进度是重点数据边界。写盘保持原子替换，读不出的文件留底而不是覆盖；换服务端或会话重置时不要让旧会话的数据留在界面或缓存里。

## 常用命令

```sh
go run ./internal/tools/testall          # 全套测试，同时跑 gofmt、go vet、mygo vet 与消息目录检查
go run ./internal/tools/testall -quick   # 快速层：跳过 heavyTest 标出的重测试
go run ./internal/tools/testall -run X   # 只跑应用包名字匹配的测试（静态检查照跑）
go run ./internal/tools/testall -race    # 竞态检测，需要 gcc 在 PATH 里
SUKIMI_DEMO=1 go run .                   # 虚构数据演示
```

界面测试在 `internal/app`，直接用 `go test` 时写 `go test ./internal/app -run X`；截图目录这类相对路径的环境变量按仓库根算。

改动后至少跑相关测试（`-run` 或 `-quick`）；涉及公共逻辑、并发、数据写盘或依赖时跑全套和 `-race`。testall 的静态检查任一不过即失败，不必另跑。仓库的 CI 不跑测试，验证全靠本地运行。环境无法执行某项检查时说明原因，不要声称已通过。

## 工作流程

- 开工前先读本文件，运行 `git status --short` 看清工作区，只改任务需要的文件。
- `AGENTS.override.md`、`CLAUDE.md`、`.claude/`、`.agents/`、`docs/` 等是各人的本地配置与留档，已在 `.gitignore` 中，不得强制加入 Git，也不要在仓库文件里引用其中的内容。
- `.gitattributes` 强制 LF，新文件不要带 CR。
- 交付时把已验证和未验证的内容分开列出，未验证的写明原因。

## Issue 编写与维护

创建或实质性修改 Issue 前，先读取本文件，并检查已有相关开放 Issue；同一根因或需求优先补充现有 Issue，不重复建单。仅整理格式时保留原有需求、证据、优先级、已完成勾选项与讨论记录。

- **标题**：沿用 `type(scope): 中文概述`，前缀用英文，描述用简体中文。按实际工作类型选择 `fix`（缺陷）、`feat`（功能）、`perf`（性能）、`refactor`（重构）、`test`（测试）、`design` / `refine` / `enhancement`（设计与体验优化）等；scope 沿用仓库已有功能名。标题要独立可读，例如 `fix(reader): 修复双页裁边后的高度不一致`。
- **正文**：使用 Markdown 二级标题，按以下顺序编写；不适用的可选章节直接省略，不留空标题。已有明确优先级时，在正文开头标注（例如 `**优先级：** P1`），不自行提高优先级或添加未经确认的优先级。
  - `## 背景`（必需）：说明用户可见的问题、需求或目标；缺陷写复现条件、实际表现与预期表现（已知时）。
  - `## 初步定位`（可选）：列已核实的源码位置、触发条件及证据，明确区分已确认事实与待验证假设；不编造根因或实测结果。
  - `## 范围与要求`（必需）：明确要解决什么、适用场景和保留的行为；复杂任务用三级标题拆分阶段或模块。未确定实现时只给候选方向，不把猜测写成硬性方案，不借机扩大重构范围。
  - `## 验收标准`（必需）：使用 `- [ ]` 清单，逐项列出可观察、可复现或可测试的结果，覆盖相关平台、状态与回归场景；长期追踪项保留已有 `- [x]` 进度，不把未验证工作标记为完成。
  - `## 关联与约束`（可选）：关联 Issue / PR、仓库内源码链接、提交基线、截图或测试证据，以及明确的依赖、非目标和验证限制。
- **审查类 Issue**：按可独立解决的问题或共同根因归并；审查发现未经真实交互验证时明确标注待复验，区分源码、离屏截图与原生窗口证据，不用 Linux/离屏结果替代 macOS/Windows 实机验证。不得直接把审查流水账、代理内部任务记录或未经整理的结论当作 Issue 正文。
- **公开可读性**：只写理解和解决问题所需的信息；不要引用仓库外不可访问的审查文档、聊天记录、私人路径、真实账号数据或凭据。补充复现和分析时归入相应章节，避免堆叠重复的更新日志；不擅自关闭 Issue、修改标签或抹去已有进度。
- **提交前检查**：标题含类型和作用域、必需章节齐全、验收清单可执行、证据与假设已区分、范围和已有优先级未被改变。保持正文简洁，不为满足格式而编造信息。

## 提交与 PR

- **提交信息**：Conventional Commits，`type(scope)` 用英文，描述用简体中文，例如 `fix(reader): 书签出错不再让顶栏一直不收起`；正文用中文说明为什么改、改了什么。一个提交只做一件事。scope 沿用已有的功能名（如 `reader`、`library`、`home`、`offline`、`tags`、`settings`）。
- **通过 PR 合入**：所有改动都从分支开 PR 合入 `main`，不直接推送到 `main`。一个 PR 只做一件事，本地检查通过后再请求审查。
- **高风险改动**：配置与令牌存储、离线副本的移动与清理、阅读进度与标签写入、迁移、会话切换、MyGo 或其他依赖的次版本及以上升级、打包配置。这类 PR 要补足测试，并在 Merge Danger 里写清楚影响；拿不准时按高风险处理。
- **PR 标题**：Conventional Commits 前缀加中文概述，例如 `fix(offline): 清扫残骸不再误删用户文件，写入改为原子换名`。
- **PR 正文**（中文，三节）：
  - `## Summary`：先用一个 `diff` 代码块列出改了哪些文件、各改了什么，再用一两段话说明改动和原因。
  - `## Evidence`：验证结果（命令、测试数量、实测数据）；没验证的单独写 `**未验证：**`。
  - `## Merge Danger`：`**Door:**` 写 `two-way`（可轻易回退）或 `one-way`（配置或数据格式、写盘行为一旦放出难以收回）；`**Blast Radius:**` 写合并后影响到谁、影响什么。
- **只写仓库里的事**：PR 标题、正文和提交信息要让任何读仓库的人都看得懂：写改了什么、为什么改、怎么验证的，原因用代码和仓库里的事实说明。不要提仓库外的讨论、评审或审计文档及其条目编号、聊天记录、任务或某人的请求，也不要列其他项目的内部文件。
- **合并**：由维护者 squash merge，合并提交标题与 PR 标题一致，所以 PR 标题要能直接当提交标题用。
- **代码审查意见**（人工或自动审查）：逐条核实，按根因归并，确认实际影响后再修复，在对应讨论里说明不采纳的理由。

## Code Review Rules

- 只报告本次改动引入或加重、值得在合并前修复的问题。说明触发条件、从入口到故障的代码路径，以及用户会遇到的后果。核对现有保护和回退逻辑，能从代码证明即可。
- 优先检查常用操作受阻、结果错误、界面明显卡顿和兼容性回归。即使触发概率低，仍须报告有明确路径的数据丢失、写错账号、隐私泄露或安全风险。
- 不为纯偏好、无实际影响的极端输入、缺少现实负载依据的性能猜测或例行检查提醒开线程。测试问题须说明会漏掉哪种实际回归，或给出可复现的失败条件。
- 同一根因只开一个线程，列出受影响的场景。复审先核对最新代码和已有讨论，重点检查修复是否有效、是否引入新回归。已修复或已有明确取舍的问题，仅在有新证据时重提。

## 发布

发布由维护者进行，普通 PR 不涉及：

- 版本号同时写在 `mygo.json` 和 `internal/app/settings.go` 的 `appVersion`，两者由测试保证一致。普通 PR 不改版本号、不推标签。
- Windows 和 macOS 发布版均用 `go run ./internal/tools/release` 打包（额外参数原样转给 `mygo build`）。Windows 构建带 `mygo_nowebview` 标签。Apple Silicon 在 Mac 上运行 `go run ./internal/tools/release -platform darwin/arm64`，将超分运行时随 `.app` 和 `.dmg` 一起打包。未指定 macOS 签名身份时使用 ad hoc 签名。产物都在 `build/`。客户端从本仓库的最新 GitHub Release 检查更新，所以发布 Release 会直接到达用户。
- 滚动 Dev Build 由 `.github/workflows/dev-build.yml` 打：main 每次更新或在 Actions 页手动运行时，在 GitHub 的 Windows 与 macOS 机器上用同一个 release 工具打包（未签名）；在 main 上的运行发到预发布 Release `dev` 并把 `dev` 标签移到该提交，其他分支只留运行的 Artifacts。预发布不会被客户端当成更新，正式发布不受影响；不要手动改这个标签和 Release。

## 审查与交付

- 无论开发还是审查，都优先关注可实际触发的功能回归、数据丢失或损坏、会话之间的数据混用、隐私泄露、崩溃与构建失败。
- 审查意见应指出具体文件、触发条件和用户可见后果，按影响程度排序；区分已证实的问题、合理风险和单纯的风格建议。
- 动画与交互改动要检查中途打断和窗口缩放后的状态。
