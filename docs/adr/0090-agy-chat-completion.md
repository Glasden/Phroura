# ADR-0090 补齐 agy 的 Chat：提示框内嵌与作答、模型与模式、中断与排队回显、上下文与额度、原生子代理与产物卡片、回退与上一轮

- 状态：提议（采纳前需由 S33 实测验证项，见文末）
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

流式半成品文字只存在于 `conversations/<id>.db` 的 WAL 里（S25），长期维护无 schema 的 protobuf 字段漂移与 WAL 并发读得不偿失，明确不做；其余十项全部补齐。

## 决定

### 1. 提示框：桌面内嵌终端，手机经 `form`、`chat.keys`、`chat.fill` 作答

- agy 声明 `ChatPrompt`、`ChatKeys`、`ChatFill`。
- **定位（`LocateStatePrompt` / `LocatePrompt`）**：沿用 ADR-0061 §4 的等待判定——光标隐藏，屏幕最后一条整行宽 `─` 线下方首条非空行以 `Requesting permission for:` 或 `Question N/M:` 开头时提示框打开。
  - `first`：取这条整行宽 `─` 线；若紧贴它上面一行是粗体的类目头（`Command`、`Question` 等），把类目头一并算进 `first`。
  - `last`：取到框底部的按键说明行（含 `Navigate`、`Select`、`Amend`、`Skip` 的那一行）为止，**排除最底下一行状态栏**。这样开启了 `statusLine` 或终端底栏刷新时，`Screen` 的令牌不会因框外底栏变化而失效（ADR-0050 A2）。
  - 桌面端原样走 `chatPrompt`（ADR-0023、0050 §5）：裁剪真实终端视图内嵌在输入框上方，保留 500 ms 防误触护栏。
- **结构化 `form` 与 `chat.keys`**：
  - **权限框**：解析编号项（`> 1. ...`、`  2. ...`）。**凡含 `Persist to settings.json`（或写配置文件永久放行，即第 3 项）的选项一律不放进 `form.options`，也不生成按键**（守 ADR-0061 §7 和不变量 4）。其余项的按键就是对应的单个数字键（agy 权限框按数字键立即生效，不补 `Enter`），取消键为 `Escape`。
  - **提问框（`ask_question`）**：
    - 单选：解析编号项；末项 `Write-in...` 不列进 `options`，改为产出 `form.input`（`kind: "answer"`，`submit: true`）。普通选项按其数字键（或光标已在输入栏时改用方向键加 `Enter`，同 ADR-0083），跳过键为 `Escape`。
    - 多选：按 S33 实测的复选框记号、切换键、提交行填出 `checked`、`next`，`Write-in...` 填 `form.input`（`submit: false`）。
- **填框自带输入栏（`chat.fill`）**：
  - 提问框的 `Write-in...` 在窗格锁内一次做完：核对 `waiting` 状态与令牌 → 移焦至 `Write-in...` → 轮询确认输入栏获得焦点且为空（有字报 `draft`） → `paste-buffer -p -r -d` 括号粘贴 → 核对回显 → 单选按 `Enter` 提交、多选移出输入栏等客户端发 `next`。
  - 权限框的 `tab Amend` 由 S33 实测语义决定：若是给拒绝附言（同 Claude `No` + `Tab`），作为 `kind: "deny"` 接入 `form.input`；若是直接原地编辑待执行的 shell 命令文本，则不在 `form.input` 开放（改命令回终端做，避免拼错命令直接执行）。

### 2. 模型与思考强度选择器（`ChatModel`、`ChatModelLive`）及 TUI 模式指示

- **统一走实时选择器**：agy 声明 `ChatModel`、`ChatModelCatalog`、`ChatModelLive`（实现 `liveChatPicker`），有记录的会话与第一条消息之前的空会话走同一套 `chat.models` / `chat.model`，桌面和手机共用；输入框里的 `/model`、`/effort` 拦截为打开选择器（ADR-0024）。`ChatEfforts` 设为 `low`、`medium`、`high`、`xhigh`、`max`。
- **目录读取与缓存**：
  - 复用 ADR-0073 的 `agy models` 解析（按系列合并五档强度，剥掉显示名末尾的强度括号），可执行文件只取 `PATH` 或 `~/.local/bin/agy` 中与窗格前台 `agy` 进程 `/proc/<pid>/exe` 同一文件的二进制（同 Codex 的 `codexCatalogExecutable`），限时 15 秒。
  - `agy models` 每次联网约 3 秒，`serve` 按（配置根，二进制文件身份）在内存里缓存非空目录 10 分钟；`currentOnly` 只读屏幕不跑命令。列表超过 8 项时两端自动带搜索框（ADR-0081）。
- **当前模型与强度的合并**：
  1. **记录**：`ChatRecord` 同时解析 `USER_INPUT` 的 `<USER_SETTINGS_CHANGE>`（`Model Selection` 变更行，拆显示名与括号内强度）和 `PLANNER_RESPONSE.model`（拆系列 ID 与后缀强度），按记录顺序覆盖。
  2. **状态栏**：启用了 `statusLine` 包装时，`phroura statusline agy` 从输入的 `model.display_name`、`model.effort`、`context_window.context_window_size` 拼出 `ChatModel`，与上次上报值不同时经通道 A 发 `agent.model`（不读 `email`）。
  3. **屏幕底栏**：输入框为空时，输入框下边线紧下方一行的右端（内置底栏和 `--bar` 都是 `[<mode> · ]<显示名> · <effort>`）给出 TUI 当前生效的选择，在目录里对上系列 ID 后作为 `chat.models` 的 `current` 返回。TUI 里刚切完模型还没发下一条消息时，以屏幕读到的 `current` 为准（agy 的模型切换在 TUI 内即时生效，不设 `modelConflict` 阻断）。
- **切换方式**：在窗格锁内操作。S33 先测 `agy` 当前版本是否支持 `/model <系列或完整ID>` 单行命令直接切换；若支持则走粘贴单行命令加状态行核对（同 ADR-0082）；若 `/model` 只开交互面板（`Switch Model`），则在锁内驱动面板：确认空输入框 → 发 `/model` 回车 → 等屏幕出现 `Switch Model` 与 `Search:`（最多 1 秒） → 括号粘贴目标显示名 → 核对选中行 `> <显示名>` 与目标完全一致 → 用 `Left`/`Right` 将粗体强度调至目标档位 → 按 `Enter` → 等回到空输入框并重读底栏确认；任一步对不上立即发 `Escape` 退回主界面并报未换成，绝不盲按回车。
- **TUI 模式（`cycle_mode`）显示**：
  - 来源：空输入框里的有色占位提示（`Auto mode:`、`Plan mode:`、`Accept-edits mode:`，即使自定义 `statusLine` 覆盖了底栏也照样存在）以及底栏/`statusLine` 的 `cycle_mode`（`auto`、`plan`、`accept-edits`，空为 `default`）。
  - 快照与 `chat.prompt`/`chat.models` 带上可选的只读 `mode`。非 `default` 时，桌面和手机在模型胶囊旁画一枚中性色只读标签（`plan`、`auto`、`accept-edits`，不用窑红）；处于 `plan` 模式时，空输入框占位提示写明"按计划模式发给 Antigravity"，提醒用户这句话会被当作 `/plan` 提交。这一版不从 Chat 发 `Shift+Tab` 切模式。

### 3. 运行中打断（`ChatInterrupt`）、运行中排队发送与本地回显

- **运行中打断**：S33 实测确认 agy 在 `running` 态下收到单个 `Escape` 只打断当前回合、不触发退出或误批任何框后，agy 声明 `ChatInterrupt`（同时补齐 ADR-0065 委派 `stop` 的 `TUIKey: "Escape"`）。`chat.ready`（`interrupt: true`）和 `chat.interrupt` 要求前台是 agy 且屏幕认出 `running`（有转圈行、光标可见、无等待框）才发键。
- **中断后的回合提示**：agy 被 `Escape` 打断时不写记录行。终端状态从 `running` 回到 `idle`、没有收到 `turnEnd`，且最后一个回合有起始用户消息但还没有最终回复或中断行时，Chat 在该回合末尾补一条客户端侧的"已中断"提示（样式同 `ChatNoticeInterrupted`）；后续有新记录行进来或重订时按真实记录重算。
- **运行中排队发送**：
  - `AgentSpec` 新增 `ChatSendWhileRunning`（只有 agy 声明）：当会话状态为 `running`（不是 `waiting`）时，桌面发送按钮和手机发送不锁死（桌面停止按钮与发送按钮在输入框有可发内容时并排显示，空框时只显示停止按钮，500 ms 防误触照旧）。
  - `chat.ready` 和 `chat.send` 对声明了 `ChatSendWhileRunning` 的 agent 放宽"`running` 时报 `running` 拒发"：只要屏幕认出空的输入框（`EmptyChatComposer` 放行：运行中转圈行在输入框上方，输入框本身仍是空的 `> `）、上方没有待发附件草稿，就照常粘贴并回车；回车后不等待离开 `idle`，消息进入 agy 自己的 `▸` 队列。
  - **清空草稿**：S33 实测输入框有草稿时是否有无副作用的清空键序列（不能用 `Ctrl+C` 以免连按退出，也不能在运行中发 `Escape`）；若没有单键可靠做法，`ChatClear` 保持为空，继续提示回终端处理草稿。
- **本地乐观回显**：从还没有记录的空 Chat 发出第一条消息、或在 `running` 期间发出排队消息，在发送调用成功返回后，客户端在列表末尾暂挂一条带"排队中 / 发送中"弱标记的待落盘用户气泡（含文字，不含未落盘图片缩略图）；一旦 `chat.rows` 推来新的 `USER_INPUT` 行、切换会话或重订，立即移除对应的暂挂气泡。

### 4. 底栏分支（`ChatMeta`）、上下文圆环（`ChatContext`）、额度条（`Usage`）与等待通知

- **底栏目录与 Git 分支**：agy 记录本身不含 `cwd` 和分支。`serve` 的 Chat 订阅在 `reset` 和新行到达时，若适配器没从记录行给出 `ChatMeta`，则按会话当前工作目录（优先窗格里 agy 进程的 cwd 或会话索引里的工作区）用受控只读 git 查一次 `HEAD` 分支（按目录加 `.git/HEAD` 修改时间缓存），填入 `chat.rows` 的 `meta`。输入框左下角因此有目录和可一键打开右栏变更标签的分支按钮。
- **上下文圆环（ADR-0038）**：
  - agy 实现 `chatContextReader`：取最后一个 `CHECKPOINT` 之后最后一条 `PLANNER_RESPONSE` 的上下文 token 总数作为 `context.used`（具体由 `input_tokens`、`cache_read_tokens`、`output_tokens` 哪几项相加，由 S33 与同一时刻 `statusLine` 的 `context_window` 对账定准）；遇到 `CHECKPOINT` 产出的 `compacted` 行时清零，等下一次模型响应。
  - agy 声明 `StatuslineWindow: true`：`phroura statusline agy` 读取 `context_window.context_window_size` 随 `agent.model` 的 `window` 上报。未开状态栏时右下角只显示已用 token 数字，悬停说明可在设置页开启状态栏获取窗口大小；agy 无压缩阈值接口，不画阈值刻度。
- **状态条额度（ADR-0043）**：
  - agy 声明 `Usage: true`（`UsageRecords: false`）。`phroura statusline agy` 从输入读取 `quota` 对象（如 `gemini-5h`：窗口 300 分钟，`used` 取 `(1 - remaining_fraction) * 100`，重置时刻取 `reset_time`；以后出现周窗口按键名或 `reset_in_seconds` 归档），**绝不解析 `email`、`plan_tier` 等账号字段**（不变量 3），按 ADR-0043 的同窗口单调合并规则写入 `~/.phroura/run/usage/agy-<配置根摘要>`。终端现有的 `usage.read` 轮询无需改动即可在底部状态条画出 agy 的额度细条。
- **未启用 `statusLine` 时的桌面等待通知**：ADR-0061 §4 定了"自述状态不发通知"，初衷是重连首帧快照不重复打扰、且 Claude 有 `PermissionRequest` hook。对没有等待类 hook 的 agent（agy），桌面 `applySelf` 在**已知会话发生状态转移**（`had && prev.kind == kind && prev.state != StateWaiting && state == StateWaiting`）时，照常触发一次"等待你处理"的系统通知；首次连接收到的第一份快照（`!had`）仍静默不通知。这与手机端按相邻快照做差发通知（ADR-0061 取代节）完全一致。

### 5. 原生子代理与工作流（`ChatAgents`、右栏子代理面板）

- agy 实现 `chatAgentsReader` 和 `chatSubagentReader`，接入 ADR-0044、0046、0060、0067 的全部现有界面：过程段里的子代理行与工作流卡片、返回时的 Markdown / JSON 大纲结果卡、窗格标签条胶囊、右栏"子代理"面板及面板内的只读记录浏览。
- **原生子代理（`invoke_subagent`）**：
  - 主记录里每次 `invoke_subagent` 调用（取参数 `Role` 作 `label`、`TypeName` 作 `type`、`Model` 作 `model`，`toolId` 为 `s<结果步下标>`）及其紧随的 `GENERIC` 结果行（解析 JSON 里的 `conversationId`）登记一个 `ChatSubagent`。
  - 子记录路径固定在同一配置根下的 `brain/<child-id>/.system_generated/logs/transcript_full.jsonl`；`AgentSpec` 放行同一配置根下子会话记录的只读 `chat.subscribe`（首行以 `SYSTEM_MESSAGE` 开头，正好与主会话区分，ADR-0061 §8）。嵌套子代理（子记录里再调 `invoke_subagent`）同样归入 `parent`。
  - 状态按子记录与主会话进程判定（由 `chatAgentsCache` 按 `mtime` + `size` + 文件身份缓存）：最后一步是 `ERROR_MESSAGE` 或未恢复错误为 `failed`；主记录已收到 `sender=<child-id>` 的回信或子记录最后一步是不带 `tool_calls` 的 `PLANNER_RESPONSE` 为 `done`；否则主会话 `agy` 进程仍在为 `running`，不在为 `interrupted`。`startedAt`、`endedAt` 取子记录首尾行的 `created_at`。
  - 主记录里 `sender=<child-id>` 的 `SYSTEM_MESSAGE` 行从普通 `wake` 升级为带 `ref: <child-id>` 和 `task`（正文即子代理发回的消息）的通知，Chat 自动按 ADR-0046 渲染成带标题、可折叠正文、点头部在右栏打开子记录的结果卡。
- **工作流（`run_workflow`）**：由 S33 实测 `run_workflow` 在 `brain/<id>/.system_generated/` 下产出的任务日志与子会话文件结构；能对上阶段与子会话列表的映射为 `ChatWorkflow` 及 `ChatWorkflowAgent`，结束通知带回的 JSON 返回值自动走现有的大纲渲染（ADR-0046）。

### 6. 产物文档（Artifacts）卡片与 `file://`、`conversation://` 链接

- **打通两类链接（`internal/app/links.go` 与手机端同步）**：
  - `file://` URI（空 host 或 `localhost`）：百分号解码成服务器绝对路径，解析可选的 `#L<行>` 或 `#L<起>-L<止>` 锚点行号，归入 `linkPath`（经 `path.resolve` 在右栏打开文件查看器并滚到对应行，Markdown 默认渲染预览；手机端打开只读文件页或复制路径）。回复正文里的 `[plan.md](file:///...)` 不弹外链确认框（它不是网络地址，不经浏览器打开）。
  - `conversation://<uuid>`：只在 Chat 内点击时识别，严格校验小写 UUID，拼出当前会话同一配置根下的 `brain/<uuid>/.system_generated/logs/transcript_full.jsonl`，直接在右栏打开该会话的"子代理"标签显示只读记录（不变量 4：用户的点击才打开；绝不传给系统 `ShellExecute`）。
- **Artifact 卡片**：
  - agy 调用 `write_file`、`write_to_file`、`edit_file`、`replace_file_content`、`multi_replace_file_content` 时，若参数含 `ArtifactMetadata` 对象（取 `Summary`、`UserFacing`、`RequestFeedback`），或目标路径落在当前对话自己的 `brain/<id>/` 顶层产物目录下（排除 `.system_generated/` 和 `.user_uploaded/`），`ChatRow` 带上可选的 `artifact` 元数据（路径、标题基名、摘要、是否请求反馈；`UserFacing` 显式为 `false` 时不升格为卡片）。
  - Chat 在过程段外（同结果卡层级，受"对话里的卡片"控制或跟随回合末尾）渲染一张产物卡：文档图标、文件名、摘要文字（最多两行折叠）、`RequestFeedback` 时标出"等待审阅计划"提示（中性强调，不用窑红），右侧"查看"按钮点击即在右栏打开该文件预览。
  - **变更总结隔离**：路径落在 `~/.gemini/antigravity-cli/brain/` 下的写改调用不计入回合末尾的"代码变更总结卡片"（ADR-0039），避免把对话草稿和计划书混进项目仓库的文件改动统计。

### 7. 工具读图预览（`ChatImage`）、"上一轮"变更比较（`chatTurnReader`）与 `/rewind` 清理

- **工具结果图片（ADR-0039）**：`GENERIC` 行解析 `media`，把 `uri` 指向当前对话 `brain/<id>/.system_generated/logs/media/` 下且 `mime_type` 为 png/jpeg/gif/webp 的项计入 `toolResult.Images`；`ChatImage` 去掉 `file://` 前缀后校验路径干净、确属该对话的 `logs/media/` 目录、当前用户拥有的常规文件、不跟符号链接、不超过 20 MiB，返回字节流，直接点亮段标题下方的读图缩略图与全屏预览。
- **"上一轮"单回合改动（ADR-0040）**：agy 实现 `ChatTurnBefore`。对最新变更卡片里的每个仓库文件，从当前磁盘文件按该回合的写改记录从后往前反推回合开始前的内容：
  - `edit_file` / `replace_file_content`：检查 `Replacement` 在当前文本中唯一出现（或 `multi_replace_file_content` 各片段互不重叠且唯一命中）时替换回 `Target`；出现 0 次或多次（说明同一文本多处相同，或回合后又被命令/手动改过）则停下返回 `unknown`（右栏标"无法比较"）。
  - `write_file` / `write_to_file`：不带 `Overwrite: true`（新建文件）且当前内容等于写入的 `Content` 时，回合前为不存在（`Added`）；`Overwrite: true` 覆盖已有文件时记录里没有旧全文，若它是该回合第一次碰这个文件则返回 `unknown`，绝不拿空文件冒充。
- **`/rewind` 回退清理**：agy 接入 `helper` 已有的 `chatBranchReader`（`[]chatRecordRange`，同 Pi 的活动分支机制，不改协议）：顺序跟读 `transcript_full.jsonl` 时维护有效步骤表 `(step_index, span)`；当读到新行的 `step_index` 小于或等于表尾步骤的 `step_index` 时，裁掉表尾所有 `step_index >= 新行 step_index` 的旧区间，追加新行区间并发一次 `Reset: true` 的 `chat.rows`。被回退的步骤从消息列表、上下文统计、子代理表和变更卡片里同时清干净，`chat.history`、`chat.image`、`chat.search` 也只遍历有效区间。

### 8. 分阶段落地顺序

每一批独立可测、独立合入，避免单个超大改动：

1. **先跑 spike S33**（见文末表），把依赖 agy 1.5.14 实测的 6 个细节钉死，将本 ADR 从"提议"更新为"已采纳"。
2. **第一批（交互闭环）**：`ChatPrompt` 桌面内嵌 + `ChatKeys`/`ChatFill` 作答 + `ChatInterrupt` 打断与中断提示 + 未开 `statusLine` 的等待状态转移通知。
3. **第二批（模型、模式与发送体验）**：`ChatModel`/`ChatModelLive` 选择器与目录缓存 + `cycle_mode` 显示 + `ChatSendWhileRunning` 排队发送与本地回显。
4. **第三批（状态栏与阅读细节）**：`ChatMeta` 分支 + `ChatContext` 圆环与 `StatuslineWindow` + `Usage` 额度条 + `/rewind` 分支裁剪 + 工具读图 `ChatImage` + "上一轮" `ChatTurnBefore`。
5. **第四批（子代理与产物）**：`file://` 与 `conversation://` 链接 + Artifact 卡片与变更隔离 + `invoke_subagent` / `run_workflow` 的 `ChatAgents` 与右栏子代理面板。

### 取代（采纳后生效）

- ADR-0061 §6 的"工具结果图片不显示"、"不实现的 Chat 能力：模型选择器、读图、上一轮、提示框内嵌、子 agent 的记录"、"`/rewind` 之后被回退的那几步仍然在上面"，以及 §7 的"不做：回答批准框和提问、中断"。
- ADR-0061 §4 的"自述状态不发通知"（对无等待 hook 的 agent 改为已知会话转移到 `waiting` 时发桌面通知）。
- ADR-0062 §4 的"不做：本地回显"。
- ADR-0063 §3、§6 的"工具结果的图片不做"。
- ADR-0067 §6 的"agy 自己的子代理没有适配器，不会出现在胶囊和面板里"。

## 后果

- **协议**：新增可选字段（`ChatRow.artifact`、快照/`chat.models` 的可选 `mode`）和 `AgentSpec` 的能力标志，复用现有的 `chat.prompt`、`chat.keys`、`chat.fill`、`chat.models`、`chat.model`、`chat.interrupt`、`chat.image`、`chat.turnChanges`、`chat.turnFile`、`usage.read`、`subagents.subscribe`；协议版本不升（不变量 2）。`docs/protocol.md` 先改，Go `proto` 和 `mobile/core` 补齐测试向量。
- **不变量**：
  - 服务器路径处理一律用 `path`（不变量 1）。
  - `phroura statusline agy` 多读 `model`、`context_window`、`quota`，仍绝不解码 `email` 等身份凭据；屏幕内容、提示框输入、文件内容不进任何日志（不变量 3）。
  - 权限框第 3 项（写 `settings.json`）永不进 `form`；产物卡片、`file://`、`conversation://` 和子代理面板只响应用户点击，agent 写产物不自动抢开右栏标签、不切焦点（不变量 4）。
  - helper 保持纯标准库静态编译，不引 SQLite，不做流式半成品（不变量 7）。
  - 模式胶囊、产物提示、上下文圆环和额度条都用语义中性色或 `Warning`，窑红仍只表示"需要你处理"（不变量 9）。
- **对 agy 版本的耦合面变宽**：`Switch Model` 面板按键、权限框与提问框字样、`cycle_mode` 占位词、`invoke_subagent` 结果信封都不是公开承诺的接口。按 ADR-0061 的防守原则设计：认不出框时桌面仍能看内嵌终端、手机不给 `form`；模型面板核对不上立即 `Escape` 退出不按回车；反推不出"上一轮"标"无法比较"；某条子代理或产物解析失败只跳过那一条。回归清单并入 `spikes/25-agy/README.md`。

## 考虑过的其他方案

- **把 SQLite 只读 WAL 原型搬进来做流式半成品和步骤状态**：S25 已验证可行（约 1100 行标准库代码），能拿到生成中的流式文字、原生 call id 和被取消的步骤；但 WAL 重放边界和无 schema 的 protobuf 字段号每次 agy 升级都有静默读错的风险，收益不抵长期维护成本，不做。
- **走 `agy acp` 替代原生 TUI**：ACP 有结构化消息和模型接口，但与 ADR-0023"同一个 TUI 进程原地换显示、随时一步切回终端"相反，且 T3 Code 实测 ACP 同样缺大量字段仍得回头读记录。
- **在 Chat 里点模式胶囊发 `Shift+Tab` 切换 TUI 模式**：按键循环依赖当前顺序，和用户同时按键容易错位成 `auto`（自动放行编辑和命令），涉及放宽执行权限，只读显示最稳妥。
- **写产物时自动在右栏弹出预览标签**：方便看计划书，但一次复杂任务可能连写多个草稿文件，自动切标签干扰正在看的代码差异（若以后需要，照 ADR-0014 单独做成默认关的设置项）。
- **`Overwrite: true` 的 `write_file` 在"上一轮"里和 `git HEAD` 比**：当工作区在回合开始前已经有未提交改动时，拿 `HEAD` 充当回合前内容会算错这一轮改了什么；和 ADR-0040 一致，推不出就诚实标"无法比较"。

## 待验证（spike S33，基于本机 agy 1.5.14）

| 编号 | 要实测的问题 | 怎么定方案 |
|---|---|---|
| M1 | TUI 里输 `/model <id>` 是否支持直接带参切换；不支持时，`Switch Model` 面板的 `Search:` 粘贴、`←/→` 调强度、`Enter` 确认与 `Esc` 取消的精确屏幕形态和耗时 | 支持带参则走单行命令；不支持则按实测写锁内面板驱动与逐帧核对夹具 |
| P1 | 提问框的多选形态（复选框符号、数字键/空格键行为、多题切换与提交行）、`Write-in...` 聚焦后的光标/反显特征，以及权限框 `tab Amend` 到底是拒绝附言还是编辑待执行命令 | 决定 `form` 多选按键、`chat.fill` 焦点判定，以及权限框是否给 `deny` 输入栏 |
| P2 | 权限框、提问框打开期间开启 `statusLine --bar` 静置 60 秒，框内各行和底栏是否重绘 | 确认 `last` 停在按键说明行即可保证令牌稳定 |
| I1 | `running` 态下发单个 `Escape` 的效果；在刚出现信任框、刚进批准框的边沿发 `Escape` 会不会同意任何操作；输入框有单行/多行草稿时有没有无副作用的清空键 | 确认 `ChatInterrupt` 安全边界和 `ChatClear` 是否留空 |
| C1 | 同一回合里 `PLANNER_RESPONSE` 的 `input_tokens`、`cache_read_tokens`、`output_tokens` 与 `statusLine` 输入里 `context_window.total_input_tokens` / `current_usage` 的精确算术关系 | 定下 `ChatContext` 的求和公式 |
| W1 | `invoke_subagent`（含嵌套）和 `run_workflow` 在 `brain/` 下生成的所有文件、目录、状态与结果行格式 | 定下 `ChatAgents` 的文件读取与状态映射细节 |
