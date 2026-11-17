# ADR-0009 agent 适配器：每种 agent 的知识集中成三张编译期的表，Codex 改用 hooks、notify 作后备，pi 为第三个 agent

- 状态：已采纳（后果里"不写迁移和卸载代码，Codex 的条目不能删"已被 0010 取代：改为 0010 的撤销规则；"后续批次"里 agy 的一条和"agy 落地时另写 ADR 决定去留"已被 0061 取代）
- 日期：2026-11-02

## 背景

用户要兼容更多 harness（本仓库叫 agent）：pi、omp（oh-my-pi）、opencode、dsh（DeepSeek Harness）、agy（Google Antigravity CLI）。现在的代码只认 Claude Code 和 Codex，而且两者的知识是散开写的：

- 五份 kind 名单，成员彼此不一致：进程识别 {claude, codex, gemini}（`helper/origin.go`），`session.status` 接受 {claude, codex, gemini, other}（`proto/chana.go`），`sessions.list` {claude, codex}（`proto/sessions.go`），`phroura hook` {claude, codex}（`helper/hook.go`），setup {claude, codex}（`deploy/setup.go`）。界面另有名字、标志、恢复参数各一份（`view/model.go`、`app/sessions.go`、`view/setupcard.go`）。Gemini 只接了识别。
- 未登记的 kind 各处处理不同：hello 归为 `other`，tmux 窗格原样透传，`session.status` 和 `sessions.list` 拒收。
- setup 的文件布局在 helper、deploy、app 各写一份，没有测试让真实的 helper 输出过 deploy 的校验。
- Claude 的 hook 事件在安装（`setupClaudeEvents`）和解析（`parseHook`）两处手工同步。
- 终端判断"Codex 的 idle 都算跑完一轮"是按 kind 写死的（`app/status.go`）。

2026-11-02 的调研（Codex 0.162.1 / 源码 0.166，Claude Code 2.1.316，pi 0.85.1，omp 18.2.11，opencode 1.18.32，agy 1.4.6）：

- Codex 已有完整的 hooks：`hooks.json`，事件与 Claude 基本同名，默认开启。用户级 hook 要在 Codex 里用 `/hooks` 信任后才执行，信任记在 `config.toml` 的 `[hooks.state."<路径>:<事件>:<组>:<序号>"]`，哈希覆盖处理器内容。notify 只报回合结束、只有一个槽，源码里标为遗留。
- pi、omp 只有进程内的 TS 扩展，会话记录是 JSONL。opencode 只有 JS 插件，会话在 SQLite 里，纯标准库的 helper 读不了。agy 的 hook 要求 stdout 回 JSON。dsh 以网页界面为主，一个进程对应多个对话，没有恢复命令。

## 决定

**术语。** 线上和 CLI 继续叫 agent（`kind`、`agents`、`roots`），代码里叫 agent 适配器，"harness" 不进标识符。线上字段名不变，协议版本不升。

**三张编译期的表。** 没有插件，也没有运行时注册（不变量 7）。

- `proto.Agents`（`internal/proto/agents.go`）记两端共享的事实：有哪些 kind；各自有没有 hook、会话记录、setup；setup 管哪些文件；默认目录；记录目录的布局。
- helper 的适配器在 package helper 的 `agent_*.go` 里：一个必选的 `Kind()`，加上几个可选的能力接口（进程识别、hook 解析、会话记录读取、setup 安装），在调用处做类型断言。hook 的四项保证（退出码 0、静默、1 秒内、日志脱敏）只由 core 负责。适配器只提供纯函数或有界的部分。
- 终端的 `view.AgentInfo` 记名字、标志、默认启动命令、恢复参数、默认目录。没有品牌标志的 agent 用 Bot。
- 三张表由一致性测试绑定：每个登记的 kind 都有适配器和 AgentInfo；声明的能力和实现的接口一一对应；setup 的文件名和顺序一致。

**每个 hook 来源一张事件表。** 装哪些事件、每个事件映射成什么状态、扩展订阅哪些事件，都从这张表来。表表达不了的分支用 Go 代码补，比如 Claude 的 Notification 按 `notification_type` 分支、pi 的 `ui_prompt_end` 要看当前是否在运行。

**kind 命名空间。** 语法是 `^[a-z][a-z0-9-]{0,31}$`，以终端登记的为准：

- hello 和 tmux 窗格里未登记的 kind 归为 `other`；
- `session.status`、`sessions.list`、setup 报告里未登记的 kind 拒收，与今天一致；
- `phroura hook <未登记>` 静默退出 0；
- 界面、权限卡片、密钥卡片只显示 AgentInfo 的名字，不显示原始 kind。

**回合结束显式化。** `session.status` 加可选字段 `turnEnd`，由 Claude 的 Stop、Codex 的 Stop、Codex 的 notify、pi 的 `agent_settled` 设置。终端判断"有更新"不再看 kind。

**setup。**

- 目标由 `proto.Agents` 声明。写入方式有四种：
  - JSON 合并：只在事件数组末尾追加；
  - TOML 单槽：Codex 的 notify；
  - 自有文件：首行带标记，首行不是我们的标记就报冲突、不覆盖；
  - 标记块。
- 新增可重复的参数 `--agent-dir KIND=DIR`，每个 kind 的目录个数有上限。`--claude-dir`、`--codex-dir` 永久保留为别名。
- 报告新增 target kind `notify`，新增 status `untrusted`。`untrusted` 表示文件已是最新，但要用户在 agent 里批准才会执行，退出码为 0。
- deploy 按表精确校验每个目标的路径，并用测试让真实的 helper 输出过一遍校验。

**Codex。**

- 向 `hooks.json` 只追加 7 个事件：SessionStart、UserPromptSubmit、PermissionRequest、PostToolUse、Stop、Interrupt、SessionEnd。命令写 helper 的绝对路径，带 `timeout: 3`。
- 处理器的定义一经发布即冻结，setup 永不删除、不重排条目。原因是信任键含组和处理器的下标，哈希又覆盖处理器的内容：改动会被判为 Modified，要用户重新信任；删除会让排在后面的用户条目下标移位，信任随之失效。
- 信任状态只读检查 `config.toml`，永不写入 trusted_hash，也不计算 Codex 的哈希。因为不算哈希，判断一律失败关闭：读不懂的写法报"无法判断"，本次新加的处理器即使位置上留着旧的信任也报待批准。
- notify 保留，是 hooks 未被信任时回合结束的唯一来源。`phroura hook codex` 后面有参数时按 notify 读最后一个参数，没有参数时从 stdin 读。
- spike（`spikes/04-codex-hooks`，Codex 0.162.1，隔离的 `CODEX_HOME`）的结论：
  - 7 个事件都能解析。未知的事件名、组和处理器里未知的键会被忽略；顶层出现未知的键或未知的处理器 type，整个文件作废，所以 setup 遇到这两种情况报冲突、不写。
  - 信任键是 `<CODEX_HOME 的真实路径>/hooks.json:<蛇形事件名>:<组>:<序号>`。用户在 `/hooks` 里关掉的条目记为 `enabled = false`，setup 报"待批准"并说明是用户关的。`[features]` 里 `hooks = false` 会静默关掉所有 hook，setup 报冲突。
  - hook 的 `session_id`、notify 的 `thread-id`、rollout 的 id 相同。子代理没有 SessionStart 和 Stop，它的 UserPromptSubmit、PostToolUse 带父会话的 `session_id` 和自己的 `agent_id`；这两种带 `agent_id` 的不上报，否则父会话会在子代理跑完后停在 running。
  - SessionStart 不在 TUI 启动时发，而在第一回合的 UserPromptSubmit 前一刻发。
  - 拒绝批准或按 Esc 只有 Interrupt、没有 Stop，所以 Interrupt 映射为 idle。
  - Codex 存下会话标题之前的每个回合（通常只有第一回合），还有一条生成标题的内部线程的 notify，`thread-id` 不同、没有记录文件，可能在主回合等批准时就到（实测），会把 waiting 盖成 idle、把会话 id 换掉。只有提示词的文字能直接认出它，不用。终端改为：记下每个会话里报过 `transcriptPath`（hook 都带）的 agent 进程（origin 的 kind 和 pid），这些进程之后不带 `transcriptPath`、会话 id 又不同的 `idle` 整条忽略。只忽略 `idle`，因为标题线程的 notify 只会是它，`running`、`waiting`、`ended` 永远不被吞。按进程而不按会话，是因为 agent 可能没报 ended 就退出，一个 tmux 会话里也可能有几个窗格，别的 agent（比如没有会话文件的 pi）不能被前一个的记录挡住。规则本身不按 kind 区别对待，kind 只和 pid 一起区分进程，防 PID 复用。只靠 notify 时没有 hook 的状态可比，id 可能短暂被盖掉；会话中途在 `/hooks` 里关掉 hook 后，同一进程里 `/new` 出的会话只有 notify，它的回合结束会被忽略到进程退出，都接受。
- **Codex 的共享 daemon。** Codex 的 TUI 默认把会话交给一个共享的 app-server daemon，hook、notify 和 agent 执行的命令都在 daemon 里运行，继承的是第一个启动它的 TUI 的环境：`TMUX_PANE`、`PHROURA_TAB` 指向别的窗格，状态和通道 A 的请求会归到别的会话。处理分两层：
  - helper 在父进程链上认出 Codex 的 app-server 时，不报环境里的 tmux 和标签页（protocol §5.2），宁可解析不到会话，也不报错会话；
  - 终端默认用 `codex --no-daemon` 启动和恢复，每个会话一个进程，环境就是自己窗格的。用户可以在设置里改回 `codex`，代价是 Codex 会话的状态和请求解析不到会话。没有这个参数的旧版 Codex 要用户自己改启动命令。

**pi 是第三个 agent。**

- 识别：进程名为 `pi`，取窗格里最上层的那个。
- 安装：setup 写一个自有的扩展文件 `<pi-dir>/extensions/phroura.ts`。pi 自动加载这个位置，不用改 `settings.json`。
- 上报：扩展经 `phroura hook pi` 上报事件，payload 是 phroura 自己定义的信封（protocol §7.5，在 proto 里只有一份实现），只在 TUI 模式下上报。
- 状态映射：

  | pi 事件 | state |
  |---|---|
  | `session_start` | idle |
  | `agent_start` | running |
  | `agent_settled` | idle，带 `turnEnd` |
  | `ui_prompt_start` | waiting |
  | `ui_prompt_end` | 仍在运行为 running，否则 idle |
  | `session_shutdown`（reason 为 quit） | ended |

- 会话记录：`<root>/sessions/*/*.jsonl`，头行带 id 和 cwd。恢复命令是 `pi --session {id}`。
- 项目行默认不显示 pi 的按钮。
- 最低版本 0.84.4，因为 `agent_settled` 和 `ui_prompt_*` 从这个版本起才齐全。
- 测试夹具用本机 pi 跑出来的真实记录，脱敏后使用。

**Gemini CLI 冻结为只识别。** 保留 kind 和识别规则，不加 hook、会话记录、setup。agy 落地时另写 ADR 决定去留。

**后续批次的顺序：**

1. omp：pi 的变体，复用信封和扩展模板。
2. opencode：自有插件，加 phroura 自己的会话索引，因为 helper 读不了 SQLite。
3. agy：先写 ADR 放宽不变量 6，允许 hook 输出固定的 JSON 回复。
4. dsh：一个进程对应多个对话，恢复只能打开网页界面。

**取代。** ADR-0006 里"默认是 `claude`、`codex`；恢复命令默认是启动命令加 `--resume {id}`、`resume {id}`"一条，改为取 `view.AgentInfo` 的默认值，Codex 的默认启动命令因此是 `codex --no-daemon`。采纳时只改 ADR-0006 的状态行。

## 后果

- 加一个 agent 的改动范围是固定的：protocol.md、一条 `proto.Agents`、一个 helper 适配器文件、一条 `view.AgentInfo`、夹具。漏改任何一张表，一致性测试都会失败。
- 服务器上已经装好的字符串永久有效：`settings.json` 里的 `$HOME/.phroura/bin/phroura hook claude`，以及 `notify = ["<abs>/phroura", "hook", "codex"]`。回退到旧终端时，旧 helper 遇到 `hook pi` 和不带参数的 `hook codex` 都静默退出 0。
- Codex 用户要在 Codex 里用 `/hooks` 批准一次。批准前卡片显示"待批准"，Codex 会话只有回合结束这一种状态。
- 新的持久产物（`hooks.json` 的条目、pi 的扩展文件）沿用 ADR-0008 的做法，不写迁移和卸载代码。Codex 的条目不能删，删了会让用户自己的信任失效。
- setup 报告里，Codex 的 `config.toml` 从 `kind: hooks` 改为 `kind: notify`，`hooks` 改指 `hooks.json`。两端由同一个提交构建，终端不受影响；自己解析 `setup --json` 的脚本会看到这个变化。
- 设置将来持久化时，按 kind 只存用户改过的项，加载时和表里的默认值合并，这样新加的 agent 会自动出现。
- 会话记录的读取预算仍由各 agent 共用。

## 考虑过的其他方案

- **运行时插件，或用配置文件定义适配器**：违反不变量 7。而且 kind 本来就是不可信的进程自报的。
- **全部写成声明式规格**（事件、文件布局、恢复模板都是数据，由一个通用解码器处理）：漂移最少。但 pi、opencode 这类要按运行状态或按进程聚合的逻辑放不进数据，规格会长成一门小语言。最后只采用了"每个来源一张事件表"。
- **helper 在 serve 的 hello 里报告自己支持哪些 agent**：两端由同一个提交构建，第一批用不上。
- **第一批就建 phroura 自己的会话索引**（由 hook 写入）：opencode、agy、dsh 用得上，pi 用不上，留给 opencode 那一批。
- **线上把 agent 改名为 harness**：要升协议版本。
- **由 helper 写 Codex 的 trusted_hash**：要复刻 Codex 的内部哈希，很脆弱；而且绕过了信任门本来要防的仓库注入。
- **只用 notify**：拿不到 running 和 waiting。**只用 hooks**：用户批准之前完全没有状态。
- **第一个新 agent 选 omp**：本机有真实记录，但它的扩展 API 只能从二进制里读出来，发版更快，子代理也多（本机 81 个子代理记录对 37 个主会话），而用来过滤子代理的 `ctx.agent.depth` 在已装版本里不存在。
- **第一个新 agent 选 opencode、agy 或 dsh**：分别要先有会话索引、先放宽不变量 6、先有多对话模型。
