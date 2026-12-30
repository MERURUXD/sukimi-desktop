# 设置页设计规范

[English overview](overview.en.md)

沿用[全局设计规范](foundations.md)。新增设置依次确定归属、交互方式和保存范围。复用[行组原语](../internal/app/settings_kit.go)和[设置控件](../internal/app/settings_controls.go)，不要逐栏手写容器、组标题或状态样式。

## 放在哪里

按用户任务选 [settingsTabs](../internal/app/settings.go)。例如，服务端保存的阅读偏好仍放「阅读」。本机、当前账号或所有用户共用的范围写在组说明，单项例外写在行内。优先复用现有组，「关于」独立置底。

| 内容 | 入口 | 返回 |
|---|---|---|
| 与当前行有关的短表单或删除确认 | 原行就地展开，每组同时一处 | Esc 取消，完成后收起 |
| 快捷键、长清单、低频高级设置 | `settingsLink` 进入 `settingsPages` 登记的二级页 | 标题注明返回分栏，先退二级页再离开设置 |
| 恢复备份、整源迁移等独立流程 | 面板或对话框，复用设置行时包 `settingsBare` | 关闭后回到触发处 |

不再嵌套第三级。分栏上限 12，单栏约 7 组或 25 行时评估拆分，按任务完整性决定。返回设置保留本次运行上次所选分栏，外部入口直达指定栏。

## 选行与控件

用 `settingsSection` 分组。标题不重复首行，紧接同主题的组可省标题。普通行用 `settingRow`，键帽、进度等自定义左侧内容用 `settingLine`。说明性文本保持克制：

- **直接省略**：重复标题、常识或对操作无明显影响的补充，不再保留副标题小字。
- **常驻行内 / 组内**：动态值与状态（如选定书架名、缓存已用量、恢复进度）、简短输入约束（如「0 表示关闭」「至少 64 MB」）、删除确认风险、报错、空状态，以及多账号共用/只读作用域 `sharedNote`。
- **收进 `ⓘ` 说明浮层**：低频但需要查证的边界、例外、作用域介绍或动态遗漏明细，用 `settingTip`（`staticTip` / `liveTip`）挂在行标签或组标题旁，点击展开 `panelGlass` 浮层，同一时间只开一个，Esc 或点外部收起。含动态提醒项时可传入 `alert` 回调，以警示色图标和小圆点提示。勿在 `ⓘ` 触发按钮上附加 `.Tooltip`。

| 数据或动作 | 做法 |
|---|---|
| 立即生效的二选一 | `settingSwitchKey`，需解释不可用原因时用 `settingSwitchWhy`。名称写开启后的效果，如「读完自动进下一话」 |
| 几选一 | `settingPick`，右侧显示当前值与箭头。分段控件留给视图和筛选 |
| 连续量、小整数、带单位的值 | 分别用 `percentSlider`、步进器、数字输入。保留当前值与单位。范围在 20 以内的整数用步进器，不用下拉列出数字，存到服务端的用 `settingStepper`，连点合并成一次写入 |
| 文本或数字草稿 | `settingText`。注明留空或 0 的含义，按项提供默认值，不跨本机、账号和服务端一键重置 |
| 列表管理 | `settingsListTile`，悬停和键盘焦点都能发现行内操作。组末新增用 `settingsForm` |
| 打开另一处 | 整行用 `settingsLink`，右侧可带当前值。避免另加「查看」按钮。新建要打开面板时也整行可点，行尾用加号 |
| 打开文件夹 | 整行用 `settingsFolderLink`，行尾是带箭头的文件夹图标，和打开子页的 `›` 区分。一行只放一个操作，已有更改或清理时不再加打开文件夹 |
| 提交或确认 | 每组至多一个提交主按钮 `settingsSolidButton`。难撤销的共用改动先说明影响并确认 |
| 次要动作 | 卡片是实底的，里面的按钮不用玻璃。取消、重试、清理、登录、新建和添加用填充按钮 `settingsQuietButton`，文字随状态变化时用 `settingsQuietButtonLive` 固定宽度。更改、退出、刷新、撤销、检查、安装这类低频动作用无底色的 `settingsTextButton`，排在行尾时用 `settingsTextButtonEnd` 对齐文字右缘 |
| 删除 | 确认按钮用 `btnDanger`，由 `onConfirmClick` 忽略刚出现时的重复点击。确认行会随刷新重建时传 `AskedAt`，从发起确认时计时 |

## 区分不可用、等待和失败

- **缺少能力**　省略不支持的组，整栏不可用时隐藏入口。**暂时不可用**的少量从属项放在主项下，用 `settingsSub` 缩进并说明原因。主项关闭后整块都无意义时可收起。整组只读只解释一次。
- **首次载入**　用 `settingsLoading` 占位，失败换成带重试的 `settingsProblem`。无数据或只读说明用 `settingsNote`。刷新失败保留仍可用的内容。
- **即时设置**　开关、下拉、滑块按控件交互提交，不加整页「应用」。**输入草稿**显示撤销与保存，回车可提交。步进器先显示新值，停下后写入，失败时回到服务端的值。校验失败保留输入并就地报错，服务端更新只能覆盖未编辑的值。
- **保存中**　按一次保存涉及的数据范围标忙，用 `settingsBusySection` 显示进度。失败在该组开头用 `settingsProblem` 说明。多个视觉组共用一次保存时，只在有标题的组反馈。
- **写入结果不确定**　超时也可能已写成功。Shiki 的[账号设置](../internal/app/settings_account.go)与[服务端设置](../internal/app/settings_server.go)失败后重读现状，保留未保存的草稿，不提供重发旧值的按钮。只有能安全重复的操作才提供重试。
- **离开后完成**　仍属当前会话的后台操作用 `say` / `fail`，不要重复已就地展示的结果。

## 布局与验收

实底行组让宽窗中的名称与控件易于对应。组外大圆角，行间露出画布，常态无描边和阴影，高对比度加细边。具体尺寸以行组原语为准。

- **宽窄窗口**　内容列随窗口铺满。行容器向两侧悬出，文字与页面标题对齐。名称和说明允许换行，空间不足时控件移到下一行。检查英文长文案、单位与放大文字。系统文字缩放支持不能仅凭窗口缩放推断。
- **键盘和读屏**　侧栏用方向键、Home、End 切栏，链接行回车进入。Esc、鼠标后退键和平台返回键逐层退出。组标题读出分组，下拉读出名称和当前值，报错读出完整信息。macOS 的 `⌘,` 在阅读器打开阅读设置面板，主界面打开设置页，见[平台入口](../internal/app/platform.go)。
- **可读性**　说明文字 `TextMuted` 在实际行底色上按 4.5:1 目标检查。不可用样式只用于确实不能操作的项，不能靠降低对比度表达只读原因。

检查原语与宽窄布局。需要离屏图时再运行第二条，输出目录放在仓库外。

```sh
go run ./internal/tools/testall -run '^(TestSettingsPagesUseKit|TestSettingsColumnWidthAndAlignment)$'
SUKIMI_SETTINGS_SHOTS=/tmp/sukimi-settings SUKIMI_SETTINGS_TABS=read SUKIMI_SETTINGS_WIDTHS=860,1800 SUKIMI_SETTINGS_LOCALE=en go run ./internal/tools/testall -run '^TestSettingsShots$'
```

[截图测试](../internal/app/settings_shots_test.go)支持用 `SUKIMI_SETTINGS_AUTH=UI_LOGIN` 查看虚构账号相关行。截图用于检查排版，另测保存、重试和草稿保留。
