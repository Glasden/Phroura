# ADR-0130 协调者会话：新建时选定角色，设置里只放它的说明

- 状态：已采纳（2026-11-28；V1 见 S41，`spikes/41-coordinator-prompt/README.md`）
- 日期：2026-11-28

## 背景

ADR-0129 做了复核的机制，用户要拿它当**协调者模式**用：主会话只派活、把控进度，验收交给复核。开始第二期（桌面和手机的显示）之前，要先定协调者模式在哪里开、怎么开。

agent 的行为由三处决定，Phroura 能动的只有最后一处：

- 用户自己的 delegate skill：调用规则归它，Phroura 不安装、不知道它叫什么（ADR-0016、0018）。
- setup 装的常驻说明：只说"只有用户或 skill 要求时才用 `phroura delegate`"（附录 C，ADR-0077）。
- 启动参数：子代理预设已经在用追加的系统提示词（ADR-0018，`spikes/08-preset-flags`）。

几条约束把"设置里一个全局开关"排除了：

1. **两种会话同时存在是常态。** 用户的规矩是前端视觉的活由主会话自己做、不委派；全局开着时每个 Claude 会话都只派活，做界面的那个就不对了。协调者是一个会话的角色，不是这台电脑的模式。
2. **运行中的会话改不了角色。** 系统提示词只在进程启动时给；Claude 把每个对话第一次请求的系统提示词写进记录，恢复时沿用它，命令行再带别的也不生效（S08，S41 测清了细节）。hook 不能往对话里写（不变量 6）。按开关改说明文件、往 `skillOverrides` 注入，ADR-0018 已经否掉：多终端、多配置目录下会来回漂移。
3. **"Phroura 接不接派活"已经有总开关**（ADR-0018）。不再叠第二个总开关。

## 决定

### 1. 角色在会话上，新建时选

- 新建弹出层里，能当协调者的 agent 在自己的卡片后面多一张"协调者"卡片；快捷区也可以加这一项（本机的条目，不进 `launch.set` 的 `order`）。文档里把这样开出来的叫**协调者会话**。
- **能当协调者**是一项能力，不按名字判断（ADR-0027 第 7 条）：`proto.Agents` 里当协调者的等待方式是 `background`，并且声明了追加系统提示词的写法（同预设的模板）。现在只有 Claude Code：agy 是 `background` 但没有系统提示词参数（ADR-0065 只能放进第一条消息，用户自己开的会话没有这条消息）；Codex 是 `poll`，用户也不拿它当协调者。
- 子代理的总开关关着时，卡片照样显示、不能点，悬停写原因。这台服务器的启动设置还没同步（ADR-0086：新服务器在设置卡片定下来之前不同步 `launch.json`）时同样不能点。
- 手机端的入口随第二期的手机部分做；协议在这里一起定（第 3 条）。

### 2. 告诉 agent 的方式：追加系统提示词，内容是一句角色声明

- 正文取自设置（第 5 条），缺省是下面这段。规则本身（复核简报怎么写、修复环、两轮为限、"不改"由谁定）留在用户的 skill 里：提示词的结构归 skill（ADR-0016），这里只说角色。

  ```
  This session is a coordinator. Hand implementation, fixes and their review to sub-agents with `phroura delegate` (assign a reviewer with `--review`), following your delegation skill. Do not edit code, read diffs or run the verification yourself; track progress, act on the reviewers' verdicts as the skill says, and report to the user. Do work yourself only when the user asks you to.
  ```

- 正文的规则同预设的 `system`（ADR-0018）：合法 UTF-8，不含 NUL，最多 `MaxSpawnSystemBytes`（64 KiB）；含通道 A 的 token 时不保存、不启动；界面写"不要放密钥"。空着等于缺省。
- 正文会出现在 agent 的对话上下文里，也进 argv（同预设，ADR-0016 已接受）。agent 能改 `~/.phroura` 下的文件，也就能改它，这不在防御范围内（ADR-0097 的同一理由）：它改的是它自己的说明，不放宽任何权限。

### 3. 由 serve 统一拼命令：`launch.start` 加 `role`

协调者会话桌面和手机都经 `launch.start`（§6.26）新建，不走桌面自己拼命令的 `tmux.newSession`：拼命令只有一处，serve 知道登录 shell，手机本来就只能走这条。

- `launch.set` 加可选的 `coordinator: {"system": "…"}`，规则同上，写进 `launch.json`；省略时用缺省正文。
- `launch.start` 加可选的 `role`，现在只有 `"coordinator"`。kind 不能当协调者时 `invalid_params`。
- serve 在建会话之前把正文写进 `~/.phroura/coordinator.md`（0600，同目录临时文件再 rename，内容相同不写，符号链接和属主的规则同 `launch.json`）。命令是这个 agent 的启动命令后面接模板的参数：Claude 是 `--append-system-prompt "$(cat '<绝对路径>')"`。路径含 `'` 或 `\` 时 `internal_error`。
- 登录 shell 的检查同 `agent.launch`（§6.12）：fish 低于 3.4 回 `unsupported`（不认 `$(...)`），整行超过 4095 字节回 `invalid_params`，再用同一个 shell 只解析不执行一遍。
- 同一次 tmux 调用写会话选项 `@phroura-role coordinator`，和 `status off` 一起。

### 4. 认出协调者会话、记下它的对话

- 快照（§6.5）的会话加可选的 `role`。里面认出的 agent 能当协调者，并且满足下面两条之一时才给：
  - 会话有 `@phroura-role`，并且从窗格进程到 agent 进程这一串里，有一个的 argv 带着模板的参数（`--append-system-prompt`）。包装器丢掉了参数时说明也没送到，不标。
  - agent 当前对话的 `sessionId` 记在 `roles.json` 里：这样的对话不管在哪个会话里恢复、带没带参数，说明都还在（S41），所以这一条不要求会话有 `@phroura-role`。

  用户在同一个 tmux 会话里退出协调者、手动再开一个 `claude`，两条都不满足，就不再是协调者会话。
- serve 每次在快照里看到带 `role` 的会话、它的 agent 有 `sessionId`，就把 `{agent, id, role, at}` 记进 `~/.phroura/roles.json`（0600，写法同 `launch.json`，最多 512 条，满了去掉最旧的）。`/clear` 换出的新对话照样记上，进程还是那一个。
- `sessions.list`（§6.7）的条目加可选的 `role`，取自 `roles.json`。

### 5. 设置：子代理分组加"协调者会话"一段

- 只有一项：协调者的说明（多行），带缺省正文和"恢复默认"。说明写清：只在新建或恢复时生效，运行中的会话不变；现在只有 Claude；不要放密钥；具体规则在你的 delegate skill 里。
- 按服务器存（ADR-0086 的服务器层：说的是在这台服务器上怎么启动），随启动设置一起 `launch.set`。
- 不放全局开关，也不放修复轮数、每批块数这类参数：它们是 ADR-0129 第 10 条里 skill 的规则，Phroura 不检查；放进设置就要发布到服务器、skill 再读回来，多一条会漂移的路。以后实测需要调了再加。

### 6. 恢复

- `sessions.list` 的条目带 `role` 时，恢复走 `launch.start`，同时带 `resume` 和 `role`，会话照样写上 `@phroura-role`。
- 恢复时命令里照样带上说明（S41）：Claude 恢复时沿用这个对话第一次请求时的系统提示词，再带一次不会出现两份；不带的话，恢复后 `/clear` 开出的新对话就没有说明了，那时用的是这个进程启动时的参数。
- 普通对话不能靠恢复变成协调者：S41 里普通对话带着说明恢复，请求里没有它。所以 `launch.start` 同时带 `resume` 和 `role` 时，这个对话必须记在 `roles.json` 里，否则 `invalid_params`：不然会标出一个其实不是协调者的会话。
- 反过来也一样，协调者的对话去不掉说明，所以不提供"按普通会话恢复"。
- 改了说明只影响新对话：恢复的对话沿用它第一次请求时的那份，恢复后 `/clear` 开出的用新的。设置页这一段的说明写明这一点。

### 7. 中途想换角色

- 普通会话想让它当协调者：直接对它说，或者调用 delegate skill。skill 调用过以后，压缩时会重新附上。这条路不经 Phroura，标签也不显示。
- 协调者会话里某件事要它自己动手：直接说。缺省正文最后一句就是留给这种情况的。
- Phroura 不做中途切换的按钮，也不替用户往对话里发"进入协调者模式"。

### 8. 显示

左栏那一行和 Chat 显示协调者的标记；第二期的复核分组和子代理面板看到 `role` 就默认展开。文字和位置随第二期写进 DESIGN，要和 agy 的 Orchestrator（规划、执行两个型号）、swarm 留言板上"协调者"的小标签分得开。

### 9. 不变的

- 不变量 4：协调者会话派活照常经过 `agent.spawn` 和 §5.3 的分级。角色不是调用方的属性：可见性照旧按调用方的 kind 算，不因角色放宽任何级别。
- 总开关的语义不变：关着时协调者会话的 `delegate` 照旧收到 `cause=off`。
- setup、hook、常驻说明、`phroura presets` 都不变。

## 后果

- 协调者模式不是全局开关，是开会话时的一个选择。同时开着一个协调者会话、一个自己干活的会话是正常用法。
- 只有 Claude 能开协调者会话。agy 要等它有了系统提示词参数，或者另找送达说明的办法。
- 桌面新建会话有了第二条路（协调者会话走 `launch.start`），它依赖启动设置已经同步到这台服务器。
- 服务器上多两个文件：`coordinator.md`、`roles.json`。
- 恢复的规则依赖 Claude 把系统提示词写进记录（`prompt_snapshot`，内部格式）。Claude 版本变了要重跑 S41。
- 要改的文档：protocol §2 的目录布局；§6.5 会话的 `role` 和 `@phroura-role`；§6.7 的 `role`；§6.26 的 `launch.set.coordinator`、`launch.start.role` 和 `coordinator.md`；proto 的类型和测试向量；`proto.Agents` 的能力表（追加系统提示词的模板从预设那里共用）；DESIGN 的新建弹出层、设置页这一段、左栏和 Chat 的标记（随第二期）；`docs/skills/delegate` 加一句"系统提示词说这是协调者会话时，实现一律照第 6 步交出去"；用户自己的 skill 跟着同步。

## 考虑过的其他方案

- **设置里一个全局"协调者模式"开关**：见背景的三条。
- **按开关改说明文件（CLAUDE.md、AGENTS.md）或注入 `skillOverrides`**：ADR-0018 已经否掉，多终端、多配置目录下会漂移；而且粒度是整台服务器。
- **hook 在会话开始时注入说明**：hook 的 stdout 不能有任何内容（不变量 6）。
- **Chat 里一键发一句"进入协调者模式"**：等于 Phroura 替用户往对话里写指令，和用户自己说没有区别，却多了一份要维护的提示词；压缩、重启之后靠不靠得住要看 skill。
- **桌面照旧自己拼命令、调 `tmux.newSession`**：拼命令就有两处；桌面不知道登录 shell，查不了 fish 的版本；手机反正要走 serve。
- **通用的"主会话启动预设"**（快捷区里自定义命令和系统提示词）：更通用，但现在只有协调者一个用途。`launch.start` 的 `role` 以后可以扩成预设。
- **角色只看 tmux 选项**：同一个 tmux 会话里手动重开的 agent 会被当成协调者，它的对话也会被记错。
- **借用 agy 的 Orchestrator**：那是规划和执行两个型号的分工，不是"只派活、交给复核"。

## 验证

- **V1**（S41，2026-11-28，第 3 级：Claude Code 2.1.332 配回环假模型，看请求体，`-p` 和交互式一样）：带说明启动，`system` 里有一份；同一进程 `/clear` 后还有；恢复时不带参数还有，带别的不生效，再带同一份不重复；恢复时不带参数再 `/clear` 就没有了，带了就还有；普通对话带着说明恢复，没有。Claude 把每次请求的系统提示词作为 `prompt_snapshot` 写进记录，恢复时用记录里的。定下第 6 条：恢复照样带说明，带 `resume` 的 `role` 要求对话记在 `roles.json` 里。
- **第 1 级**：`launch.start` 的 `role`（拼出的命令、shell 检查、`coordinator.md` 的写法、kind 不合格）；快照 `role` 的条件（选项加 argv、选项加记录、手动重开的不算）；`roles.json` 的上限和淘汰；`sessions.list` 的 `role`；说明正文在 sh、bash、dash、zsh、fish 里逐字节到达（末尾的换行除外：命令替换会去掉）（同 `TestPresetLinesThroughShells`）。
- **第 2 级**：设置页这一段和新建弹出层的卡片，导出截图看。
- **第 5 级**：用户用协调者会话跑一批真实的活：派活、复核、修复环、交给用户。
