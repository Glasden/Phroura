# ADR-0090 补齐 agy 的 Chat：提示框内嵌与作答、模型与模式、中断与排队回显、上下文与额度、原生子代理与产物卡片、回退与上一轮

- 状态：已采纳（S33 已实测通过，见 `spikes/33-agy-chat/README.md`；第 7 条 `/rewind` 的判定和接入方式已被 ADR-0106 取代；第 5 条子代理的编号、状态和工作流的读法已被 ADR-0110 修订；第 2 条 Orchestrator 角色的小块和"应用"按钮已被 ADR-0113 取代；第 1 条的"桌面内嵌终端"在认得出的框上已被 ADR-0124 取代）
- 日期：2026-11-21

## 背景

ADR-0061、0062、0063、0065 把 agy（Antigravity CLI）接进了 Phroura：进程与 presence 锁识别、`PreInvocation` + `Stop` 两个 hook、读屏自述状态、可选的 `statusLine` 包装、基于 `transcript_full.jsonl` 的 Chat 读取、第一条消息之前的空 Chat、发送与用户图片附件、委派。

日常把 agy 当主力 Chat 用时，和 Claude Code、Codex、OpenCode 相比还留着十处断层：

1. **提示框不能在 Chat 里答**：遇到权限框（`Requesting permission for:`）或 `ask_question` 提问框（`Question N/M:`）时，桌面端只显示一行"正在等待你处理"、没有内嵌终端提示框；手机端没有 `form`、`chat.keys` 和 `chat.fill`，完全答不了。
2. **不能换模型，也看不出当前模式**：预设编辑器已有 `agent.models`（ADR-0073），但 Chat 里没有模型与思考强度选择器，不拦 `/model`；用户在终端按 `Shift+Tab` 切到 `plan` 模式后，从 Chat 发出的话会被 agy 改写成 `/plan <原文>`，界面上却没有任何提示。
3. **运行中不能打断、不能排队发送，中断没有痕迹**：未声明 `ChatInterrupt`，运行中右下角没有停止按钮；agy 原生支持运行中继续发消息排队，Chat 却锁死发送；终端里按 `Esc` 打断的回合在记录里只留 `USER_INPUT`，看起来像丢了回复。
4. **首条消息与排队消息有空白期**：新开的 agy 从空 Chat 发出第一条消息后，到 `transcript_full.jsonl` 建出之间有 1～2 秒列表空白（ADR-0062 §4）；运行中排队的文字同样要等上一轮结束才进记录。
5. **底栏缺分支与上下文圆环、状态条缺额度、未开状态栏缺等待通知**：`ChatRecord` 返回的 `ChatMeta` 恒为空，输入框下方没有可点开 Git 面板的分支按钮；没有实现 `ChatContext` 和 `StatuslineWindow`，右下角没有上下文圆环；`statusLine` 输入里已有 `quota`，底部状态条却没有 agy 的额度条；未启用 `statusLine` 包装时，桌面靠读屏发现的等批准/提问不发系统通知。
6. **原生子代理和工作流不可见**：agy 重度使用 `invoke_subagent` 和 `run_workflow`，目前在 Chat 里只是普通工具调用加一条 `wake` 通知，没有状态行、Markdown/大纲结果卡（ADR-0044、0046），也不进右栏"子代理"面板和标签条胶囊（ADR-0067）。
7. **产物文档（Artifacts）没卡片，正文链接点不开**：agy 频繁在 `brain/<id>/` 下用带 `ArtifactMetadata` 的 `write_file`/`edit_file` 写计划书和报告，并在回复里输出 `[plan.md](file:///...)` 与 `[label](conversation://<uuid>)`。目前既没有产物卡片，`classifyLink` 还把 `file://` 和 `conversation://` 当作未知 scheme 直接丢弃。
8. **工具读到的图片不显示**：`GENERIC.media` 里的 `logs/media/step_N_media_0.png` 在 `ChatImage` 里固定回 `not_found`。
9. **变更卡片不支持"上一轮"**：点最新变更卡片只能看工作区相对 HEAD 的改动，没有单回合前后对比（ADR-0040）。
10. **`/rewind` 残留旧步骤**：`/rewind` 后 agy 不删 JSONL 旧行，而是复用更小的 `step_index` 往后追加，被回退的步骤一直留在 Chat 里。

流式半成品文字只存在于 `conversations/<id>.db` 的 WAL 里（S25），长期维护无 schema 的 protobuf 字段漂移与 WAL 并发读得不偿失，明确不做；其余十项全部补齐。S33（`spikes/33-agy-chat/`，agy 1.5.14）实测了全部交互与落盘细节。

## 决定

### 1. 提示框：桌面内嵌终端，手机经 `form`、`chat.keys`、`chat.fill` 作答

- agy 声明 `ChatPrompt`、`ChatKeys`、`ChatFill`。
- **定位（`LocateStatePrompt` / `LocatePrompt`）**：沿用 ADR-0061 §4 的等待判定——光标隐藏，屏幕最后一条整行宽 `─` 线下方首条非空行以 `Requesting permission for:` 或 `Question N/M:` 开头时提示框打开。
  - `first`：取这条整行宽 `─` 线；若紧贴它上面一行是粗体的类目头（`Command`、`Question` 等），把类目头一并算进 `first`。
  - `last`：取到框底部的按键说明行（含 `Navigate`、`Select`、`Submit`、`Skip` 的那一行）为止，**排除最底下一行状态栏**。S33 实测框体在 60 秒内零重绘，排除末行后即便用户自己的 `statusLine` 带时钟也不会弄坏令牌（ADR-0050 A2）。
  - 桌面端原样走 `chatPrompt`（ADR-0023、0050 §5）：裁剪真实终端视图内嵌在输入框上方，保留 500 ms 防误触护栏。
- **结构化 `form` 与 `chat.keys`**：
  - **权限框**：解析编号项（`> 1. ...`、`  2. ...`）。**凡含 `Persist to settings.json`（或写配置文件永久放行，即第 3 项）的选项一律不放进 `form.options`，也不生成按键**（守 ADR-0061 §7 和不变量 4）。其余项的按键就是对应的单个数字键（`1`、`2`、`4`，agy 权限框按数字键立即生效，不补 `Enter`），取消键为 `Escape`。已按过 `Tab` 处于补充说明编辑态时不给 `form`。
  - **提问框（`ask_question`）**：
    - 单选：解析编号项；末项 `Write-in...` 不列进 `options`，改为产出 `form.input`（`kind: "answer"`，`submit: true`）。普通选项按其数字键（第 10 项起用方向键加 `Enter`），跳过键为 `Escape`。
    - 多选：所有普通项都带 `[ ]` 或 `[x]` 时判为多选，解析 `checked`；切换键为数字键（前 9 项）或方向键移过去按 `Space`；`next` 在光标停在 `Write-in...` 上时为 `["Up", "Enter"]`（此时直接按 `Enter` 会打开编辑栏而不提交），其余位置为 `["Enter"]`（S33 实测：普通项上按 `Enter` 直接提交本题并翻到下一题，最后一题按 `Enter` 提交全部）；末项 `Write-in...` 同样产出 `form.input`（`kind: "answer"`，`submit: true`）。已进入 `Your answer:` 编辑态时不给 `form`。
- **填框自带输入栏（`chat.fill`）**：
  - S33 实测确认两类框都有自带输入栏，且填完按一次 `Enter` 即提交：
    1. **提问框 `Write-in...`（单选与多选相同，`kind: "answer"`，`submit: true`）**：单选前 9 项按对应数字键（多选或第 10 项起用 `Down` 加 `Enter`）打开 `Your answer:` → 轮询确认出现 `Your answer:` 且下一行有反显假光标（`\x1b[7m`）且为空 → `paste-buffer -p -r -d` 括号粘贴 → 核对文字与反显光标 → 按 `Enter` 提交（多选下已勾选的 `[x]` 项与粘贴文字一并提交并自动进下一题或结束）。
    2. **权限框拒绝附言（`kind: "deny"`，`submit: true`）**：底栏有 `tab Amend` 时，用 `Up`/`Down` 移到 `No, cancel` 那一项按 `Tab` → 轮询确认该项变为 `No, and tell Antigravity CLI what to do differently` 且下一行 `    > ` 后有反显假光标 → `paste-buffer -p -r -d` 粘贴 → 核对回显 → 按 `Enter` 提交（命令被拒绝，附言立即作为用户指令送达模型）。`Yes` 的 `Tab` 附言不做，同 ADR-0083。

### 2. 模型与思考强度选择器（普通单模型 + `Orchestrator` 双角色）及 TUI 模式指示

- agy 声明 `ChatModel`、`ChatModelCatalog`、`ChatModelLive`（实现 `liveChatPicker`），有记录的会话与第一条消息之前的空会话走同一套 `chat.models` / `chat.model`，桌面和手机共用；输入框里的 `/model`、`/effort` 拦截为打开选择器（ADR-0024）。`ChatEfforts` 设为 `low`、`medium`、`high`、`xhigh`、`max`。
- **目录结构与 `Orchestrator` 合并**：
  - 复用 ADR-0073 的 `agy models` 解析（只执行 `PATH` 或 `~/.local/bin/agy` 中与窗格前台 `agy` 进程 `/proc/<pid>/exe` 同一文件的二进制，限时 15 秒；`serve` 按配置根 + 二进制文件身份内存缓存非空目录 10 分钟，`currentOnly` 只读屏幕与配置文件不跑命令）。列表超过 8 项时两端自动带搜索框（ADR-0081）。
  - `agy models` 里的三条 `gemini-pro-orchestrator*` 在 Chat 目录中合并为单一的 **`orchestrator`（显示名 `Orchestrator`）** 项，同时在 `ChatModelsResult` 带出可选的 `orchestrator: {planners, executors}` 两组候选（每项为带 `efforts` 的 `ChatModelOption`：初始按目录里的旗舰规划系列 `Orchestrator (<X>)` + `claude-opus*` 与执行系列 `*-hydrogen` + `claude-sonnet*` 派生并包含当前已配项，打开过一次面板后缓存面板实测列表，读取目录时绝不向终端发键）。
  - 桌面与手机选择器中：选普通单模型时底部显示单条强度选择并直接提交；选 **`Orchestrator`** 时底部切换为 **Planner（模型 + 强度）** 和 **Executor（模型 + 强度）** 两行控件加确认按钮（`ChatModelSelection` 与 `ChatModelParams` 增加可选的 `planner`、`executor` 子字段）。
- **两套切换路径（均在窗格锁内执行）**：
  1. **普通单模型**：S33 实测 `/model <完整id>`（带强度为 `<id>-<effort>`，单档/无档为 `<id>`）原生静默直切（约 0.2 秒），不弹面板也不出补全层；回车后轮询底栏确认生效（最多 2 秒）。
  2. **`Orchestrator`（Planner + Executor 四格联选）**：S33 实测单行 `/model` 无法修改 `orchestrator` 双角色，改由锁内面板驱动（全程约 0.8～1.0 秒）：确认空闲空输入框 → 发 `/model` 回车等 `Switch Model` → `send-keys -l Orchestrator` 定位 `> Orchestrator` → 用 `Left`/`Right` 扫 `1 of M` 对准 `▸ Planner ◂ [<Planner名>] ▸` → `Tab` 用 `Left`/`Right` 对准 Planner 强度 → `Tab` 扫 `1 of K` 对准 `▸ Executor ◂ [<Executor名>] ▸` → `Tab` 对准 Executor 强度 → 全部核对无误后按 `Enter`，重读底栏与 `settings.json` 确认；**任何一步屏幕核对不上，立即连发两次 `Escape`（第一次清搜索框、第二次关面板）无损退回主界面并报未换成，绝不盲按回车**。
- **当前值的多源读取（防记录冲掉协调者状态）与 `agyStatuslineBar` 修复**：
  1. **屏幕底栏与 `statusLine` 优先识别协调者**：内置底栏形如 `[<mode> · ]Orchestrator · <Planner名称> · <Planner强度>`，`statusLine` 的 `model.display_name` 以 `Orchestrator` 开头。任一命中时当前模型即为 `id: "orchestrator"`，再只读 `~/.gemini/antigravity-cli/settings.json`（常规文件、不跟符号链接、≤256 KiB）的 `orchestrator.{planner, executor}`（缺省为 `Gemini 4 Neon (XHigh)` + `Gemini 4 Hydrogen (XHigh)`）补全 `planner` 与 `executor` 两个子字段。
  2. **记录不冲掉协调者**：S33 实测协调者模式下 `transcript_full.jsonl` 的 `<USER_SETTINGS_CHANGE>` 和 `PLANNER_RESPONSE.model` 只写 Planner 的单模型名（如 `gemini-4-carbon-medium`）。当会话已知处于 `orchestrator` 时，记录里的单模型只可核对 Planner，**不把会话的 `id: "orchestrator"` 覆盖回普通单模型**；仅在普通单模型模式下按记录顺序覆盖。
  3. **修 `agyStatuslineBar`**：S33 发现 `Orchestrator` 与 `GPT-OSS 120B (Medium)` 在 `statusLine` 中没有 `effort` 字段，现有代码返回空行。改为：`model.display_name` 为 `Orchestrator...` 时顺手读 `settings.json` 的 `orchestrator.planner` 打出和内置底栏一致的 `[<mode> · ]Orchestrator · <Planner> · <强度>`；其余无 `effort` 的型号打出 `[<mode> · ]<display_name>`。
  4. **胶囊展示**：处于 `Orchestrator` 时，输入框模型按钮显示 `Orchestrator · <Planner名称>`（桌面悬停或点开选择器看完整的 Planner + Executor）。
- **TUI 模式（`cycle_mode`）显示**：
  - 来源：空输入框里的有色占位提示（`Auto mode:`、`Plan mode:`、`Accept-edits mode:`，不受自定义 `statusLine` 影响）以及底栏/`statusLine` 的 `cycle_mode`（`auto`、`plan`、`accept-edits`，空为 `default`；注意 agy 不传 `--mode` 启动时默认是 `auto`）。
  - 快照与 `chat.models` 带上可选的只读 `mode`。处于 `plan`（或非默认模式）时，桌面和手机在模型胶囊旁显示中性色只读标签（不用窑红）；`plan` 模式下空输入框占位提示写明"按计划模式发给 Antigravity"，提醒用户这句话会被当作 `/plan` 提交。不从 Chat 发 `Shift+Tab` 切模式。

### 3. 运行中打断（`ChatInterrupt`）、运行中排队发送与本地回显

- **运行中打断**：S33 实测确认 agy 在 `running` 态下发单个 `Escape` 立即中断当前回合并保留输入框里未提交的草稿；未信任目录框按 `Escape` 直接以 0 退出且不写信任。agy 声明 `ChatInterrupt`（同时把 ADR-0065 委派 `stop` 的 `TUIKey` 设为 `"Escape"`，`TUIConfirm` 仍保留待委派侧核验或暂只开 `ChatInterrupt`）。`chat.ready`（`interrupt: true`）和 `chat.interrupt` 要求前台是 agy 且屏幕认出 `running`（有盲文转圈行、光标可见、无等待框）才发 `Escape`。
- **中断后的回合提示**：agy 被 `Escape` 打断时不写记录行。终端看到某个有起始用户消息、尚无最终回复的最后回合从 `running` 回到 `idle` 且没有 `turnEnd` 时，在该回合末尾画一条客户端侧的"已中断"提示（样式同 `ChatNoticeInterrupted`）；后续有新记录行进来或重订时按真实记录重算。
- **运行中排队发送**：
  - `AgentSpec` 新增 `ChatSendWhileRunning`（只有 agy 声明）：会话状态为 `running`（非 `waiting`）时，输入框有可发内容则允许发送（桌面端发送按钮与停止按钮并存或输入框回车直发，空框时只显示停止按钮，500 ms 防误触照旧）。
  - `chat.ready` 和 `chat.send` 对 `ChatSendWhileRunning` 放宽 `running` 拦截：只要光标可见、输入框本身为空 `>`（仅放宽 `EmptyChatComposer` 里的 `agySpinner` 否决项）、上方无待发附件草稿，就照常粘贴并回车；回车后不等离开 `idle`，消息进入 agy 的 `▸` 队列（上一轮结束后 agy 会把排队的几条合并进下一条 `USER_INPUT`）。
  - **不设 `ChatClear`**：S33 实测未达折叠阈值的多行草稿无法用 `Ctrl+U` 跨行清干净，维持草稿拦截，提示回终端处理（`/rewind` 退回输入框的草稿同样受此保护，不会被误清）。
- **本地乐观回显**：从还没有记录的空 Chat 发出第一条消息、或在 `running` 期间发出排队消息，发送调用成功返回后，客户端在列表末尾暂挂带"发送中 / 已排队"弱标记的待落盘用户气泡；一旦 `chat.rows` 推来新的 `USER_INPUT` 行、切换会话或重订，立即清掉暂挂气泡。

### 4. 底栏分支（`ChatMeta`）、上下文圆环（`ChatContext`）、额度条（`Usage`）与等待通知

- **底栏目录与 Git 分支**：agy 记录本身不含 `cwd` 和分支。`serve` 的 Chat 订阅在 `reset` 和新行到达时，若适配器没从记录行给出 `ChatMeta`，则按会话当前工作目录（窗格里 agy 进程的 cwd 或会话索引的工作区）用受控只读 git 查一次 `HEAD` 分支（按目录加 `.git/HEAD` 状态缓存），填入 `chat.rows` 的 `meta`，点亮输入框左下角的目录和分支按钮。
- **上下文圆环（ADR-0038）**：
  - agy 实现 `chatContextReader`：取最后一个 `CHECKPOINT` 之后最后一条 `PLANNER_RESPONSE` 的 `input_tokens + cache_read_tokens + output_tokens` 作为 `context.used`（S33 实测该和值与 `statusLine` 的 `current_usage` 完全相等，与含工具声明开销的 `total_input_tokens` 在 1M 窗口下相差不到 0.4%）；遇到 `CHECKPOINT` 产出的 `compacted` 行时清零。
  - agy 声明 `StatuslineWindow: true`：`phroura statusline agy` 读取 `context_window.context_window_size`（如 Gemini `1048576`、Claude `1000000`、GPT-OSS `131072`）随 `agent.model` 的 `window` 上报。未开状态栏时只显示已用 token 数，悬停说明可在设置页启用状态栏获取窗口大小；不画压缩阈值刻度。
- **状态条额度（ADR-0043）**：
  - agy 声明 `Usage: true`（`UsageRecords: false`）。`phroura statusline agy` 从输入读取 `quota` 对象（S33 实测含 `gemini-5h`、`gemini-weekly` 以及第三方模型的 `3p-5h`、`3p-weekly`；主窗口取 `gemini-5h` 300 分钟与 `gemini-weekly` 10080 分钟，`used` 取 `(1 - remaining_fraction) * 100`，重置时刻取 `reset_time`），**绝不解析 `email`、`plan_tier` 等账号字段**（不变量 3），按 ADR-0043 的同窗口单调合并规则写入 `~/.phroura/run/usage/agy-<配置根摘要>`，底部状态条经 `usage.read` 自动显示。
- **未启用 `statusLine` 时的桌面等待通知**：对没有等待类 hook 的 agent（agy），桌面 `applySelf` 在**已知会话发生状态转移**（`had && prev.kind == kind && prev.state != StateWaiting && state == StateWaiting`）时触发一次"等待你处理"的系统通知；首次连接收到的首份快照（`!had`）仍保持静默，与手机端相邻快照做差一致。

### 5. 原生子代理与工作流（`ChatAgents`、右栏子代理面板）

- agy 实现 `chatAgentsReader` 和 `chatSubagentReader`，接入 ADR-0044、0046、0060、0067 的全部界面：过程段里的子代理行与工作流卡片、返回时的 Markdown / JSON 大纲结果卡、窗格标签条胶囊、右栏"子代理"面板及面板内的只读记录浏览。
- **原生子代理（`invoke_subagent`）**：
  - S33 实测父对话在 `brain/<parent>/.system_generated/subagents/<child-id>.json` 写入元数据（含 `conversationId`、`subagentDescriptor.{typeName, role}`、`spawnStepIndex`）。结合该目录与主记录的 `invoke_subagent` 调用（补 `Model` 参数），`toolId` 直接取 `"s" + spawnStepIndex`。
  - 子记录路径为同一配置根下的 `brain/<child-id>/.system_generated/logs/transcript_full.jsonl`；`AgentSpec` 放行同一配置根下非主会话记录（首行为 `SYSTEM_MESSAGE` 或 `finish` 工作流代理记录）的只读 `chat.subscribe`。嵌套子代理由子对话自己的 `.system_generated/subagents/` 给出 `parent`。
  - 状态按子记录末尾与主会话进程判定（因 `.system_generated/subagents/*.json` 的 `state` 恒保持 `SUBAGENT_STATE_ALIVE` 等待后续消息）：子记录最后一步是 `ERROR_MESSAGE` 为 `failed`；最后一步是不带 `tool_calls` 的 `PLANNER_RESPONSE` 为 `done`；否则主会话 `agy` 进程仍在为 `running`，不在为 `interrupted`。`startedAt`、`endedAt` 取子记录首尾行的 `created_at`。
  - 主记录里 `sender=<child-id>` 的 `SYSTEM_MESSAGE` 行升级为带 `ref: <child-id>` 和 `task`（正文即子代理发回的消息）的通知，按 ADR-0046 渲染成可折叠、点头部在右栏打开子记录的 Markdown 结果卡。
- **工作流（`run_workflow`）**：
  - S33 实测每次 `run_workflow` 对应步骤下标 `N`（`run` 取 `"s<N>"`，名称取参数 `Description`）：后台运行时实时日志写在 `brain/<parent>/.system_generated/tasks/task-<N>.log`，完成后汇总在 `.system_generated/steps/<N>/output.txt`（及 `GENERIC` / `task-<N>` 通知）。
  - 解析日志里的 `- [phase] <阶段名>` 与 `- [agent:<type>] <Role>: <状态> (<agent-uuid>)` 行填出 `Phases` 和 `ChatWorkflowAgent`（每个工作流代理对应 `brain/<agent-uuid>/.../transcript_full.jsonl`，在面板和卡片里同样可点开只读浏览！），`File` 指向 `steps/<N>/output.txt`（运行中指向 `tasks/task-<N>.log`），`Output:` 段作为结果卡正文。

### 6. 产物文档（Artifacts）卡片与 `file://`、`conversation://` 链接

- **打通两类链接（`internal/app/links.go` 与手机端同步）**：
  - `file://` URI（空 host 或 `localhost`）：百分号解码成服务器绝对路径，提取可选的 `#L<行>` 或 `#L<起>-L<止>` 锚点行号，归入 `linkPath`（经 `path.resolve` 在右栏打开文件查看器并滚到对应行，Markdown 默认渲染预览；回复里的 `file://` 链接不弹浏览器外链确认框）。
  - `conversation://<uuid>`：只在 Chat 内点击时识别，严格校验小写 UUID，定位同一配置根下的 `brain/<uuid>/.system_generated/logs/transcript_full.jsonl`，直接在右栏打开"子代理"标签显示只读记录（不变量 4：用户的点击才打开；绝不交给系统 `ShellExecute`）。
- **Artifact 卡片**：
  - agy 调用写改文件工具且参数含 `ArtifactMetadata`（`UserFacing` 不为 `false`），或目标路径落在当前对话 `brain/<id>/` 顶层产物目录下（排除 `.system_generated/`、`.user_uploaded/`、`scratch/`）时，`ChatRow` 带上可选的 `artifact` 元数据（路径、文件名、`Summary`、`RequestFeedback`）。
  - Chat 渲染简洁的产物卡（文档图标、文件名、摘要、`RequestFeedback` 审阅提示、"查看"按钮打开右栏预览）。
  - **变更总结隔离**：路径落在 `~/.gemini/antigravity-cli/brain/` 下的写改调用不计入回合末尾的"代码变更总结卡片"（ADR-0039），不把计划书和草稿混进仓库改动统计。

### 7. 工具读图预览（`ChatImage`）、"上一轮"变更比较（`chatTurnReader`）与 `/rewind` 清理

- **工具结果图片（ADR-0039）**：`GENERIC` 行解析 `media`，把 `uri` 指向当前对话 `brain/<id>/.system_generated/logs/media/` 下且 `mime_type` 为 png/jpeg/gif/webp 的项计入 `toolResult.Images`；`ChatImage` 去 `file://` 前缀后校验路径干净、确属该对话 `logs/media/` 目录、当前用户拥有的常规文件、不跟符号链接、≤20 MiB，返回图片字节。
- **"上一轮"单回合改动（ADR-0040）**：agy 实现 `ChatTurnBefore`，从当前磁盘文件按该回合的写改记录从后往前反推：
  - `edit_file` / `replace_file_content` / `multi_replace_file_content`：`Replacement` 在当前文本中唯一命中时替换回 `Target`；0 次或多次命中则返回 `unknown`（标"无法比较"）。
  - `write_file` / `write_to_file`：不带 `Overwrite: true` 且当前内容等于写入的 `Content` 时判为本轮新增（`Added`）；`Overwrite: true` 覆盖已有文件因记录不含旧全文，作为该文件本轮首条操作时返回 `unknown`。
- **`/rewind` 回退清理**：agy 接入 `helper` 已有的 `chatBranchReader`（`[]chatRecordRange`，不改协议）：顺序跟读 `transcript_full.jsonl` 时维护有效步骤表 `(step_index, span)`；读到新行的 `step_index <= 表尾 step_index`（S33 实测如 `..., 6, 7, 6, 7`）时，裁掉所有 `step_index >= 新行 step_index` 的旧区间，追加新行区间并发一次 `Reset: true` 的 `chat.rows`。被回退的步骤从消息列表、上下文统计、子代理表和变更卡片里同时清掉，`chat.history`、`chat.image`、`chat.search` 也只看有效区间。

### 8. 分阶段落地顺序

1. **第一批（交互闭环）**：`ChatPrompt` 桌面内嵌 + `ChatKeys`/`ChatFill`（权限框含 `Tab` 拒绝附言、单选/多选提问与 `Write-in...`）+ `ChatInterrupt` 打断与中断提示 + 未开 `statusLine` 的等待状态转移通知。
2. **第二批（模型、模式与发送体验）**：`ChatModel`/`ChatModelLive`（`/model <id>` 单行切换、目录缓存、修 `agyStatuslineBar` 无 `effort` 空行）+ `cycle_mode` 显示 + `ChatSendWhileRunning` 排队发送与本地回显。
3. **第三批（状态栏与阅读细节）**：`ChatMeta` 分支 + `ChatContext` 圆环与 `StatuslineWindow` + `Usage` 额度条 + `/rewind` 分支裁剪 + 工具读图 `ChatImage` + "上一轮" `ChatTurnBefore`。
4. **第四批（子代理与产物）**：`file://` 与 `conversation://` 链接 + Artifact 卡片与变更隔离 + `invoke_subagent` / `run_workflow` 的 `ChatAgents` 与右栏子代理面板。

### 取代

- ADR-0061 §6 的"工具结果图片不显示"、"不实现的 Chat 能力：模型选择器、读图、上一轮、提示框内嵌、子 agent 的记录"、"`/rewind` 之后被回退的那几步仍然在上面"，以及 §7 的"不做：回答批准框和提问、中断"。
- ADR-0061 §4 的"自述状态不发通知"（对无等待 hook 的 agent 改为已知会话转移到 `waiting` 时发桌面通知）。
- ADR-0062 §4 的"不做：本地回显"。
- ADR-0063 §3、§6 的"工具结果的图片不做"。
- ADR-0067 §6 的"agy 自己的子代理没有适配器，不会出现在胶囊和面板里"。

## 后果

- **协议**：新增可选字段（`ChatModelsResult.orchestrator`、`ChatModelSelection`/`ChatModelParams` 的 `planner` 与 `executor`、`ChatRow.artifact`、快照/`chat.models` 的可选 `mode`）和 `AgentSpec` 的能力标志（`ChatSendWhileRunning` 等），允许 `ChatModelLive` 目录项 `efforts` 为空列表；复用现有的全部通道 A/B 方法，协议版本不升（不变量 2）。`docs/protocol.md` 先改，Go `proto` 和 `mobile/core` 补齐测试向量。
- **不变量**：服务器路径一律用 `path`（不变量 1）；`statusline` 绝不解码 `email` 等身份字段，屏幕、提示框文字、文件内容不进日志（不变量 3）；权限框第 3 项永不进 `form`，产物卡片、`file://`、`conversation://` 和子代理面板只由用户点击打开（不变量 4）；helper 保持纯标准库静态编译（不变量 7）；模式胶囊与产物提示不用窑红（不变量 9）。
- **版本回归**：单行 `/model <id>`、权限框 `Tab` 附言、提问框 `Write-in...`、`.system_generated/subagents/*.json` 与 `tasks/task-N.log` 格式均随 agy 版本演进，回归脚本固定在 `spikes/33-agy-chat/probe.py`。

## 考虑过的其他方案

- **对普通单模型也驱动 `Switch Model` 面板，或直接由 helper 改写 `settings.json` 切协调者**：普通单模型用 `/model <完整id>` 只需 0.2 秒且不弹面板；协调者模式若由 helper 在外面直接改 `settings.json` 会跳过 `agy` 自己的候选校验、在多开会话时还会串改别的窗口（而且原子 `rename` 会打断 `agy` 的单文件 `fsnotify` 监听），所以在锁内驱动 `Switch Model` 的 `Orchestrator` 四格由 `agy` 自己校验并落盘最稳。
- **把 SQLite 只读 WAL 原型搬进来做流式半成品**：WAL 重放边界和无 schema 的 protobuf 字段号随版本漂移风险高，明确不做。
- **在 Chat 里点模式胶囊发 `Shift+Tab` 切换 TUI 模式**：按键循环和用户同时按键容易错位成 `auto` 放宽执行权限，只读显示最稳妥。
- **写产物时自动在右栏弹出预览标签**：连写多个草稿文件会频繁抢切右栏标签，保留手动点击打开。
- **`Overwrite: true` 的 `write_file` 在"上一轮"里和 `git HEAD` 比**：回合开始前工作区已脏时会算错单轮改动，推不出就标"无法比较"。
