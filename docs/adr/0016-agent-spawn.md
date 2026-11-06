# ADR-0016：`phroura spawn`：父 agent 在看得见的窗格里派发子 agent，用法和 `codex exec` 一样

状态：已采纳（2026-11-04；实测见 `spikes/07-spawn`；`--split`、卡片的"允许并并排"和并排的方向已被 ADR-0017 取代；"预设是一整行命令、不写结构化预设"已被 ADR-0018 扩展，手写的 `command` 仍原样执行）

## 背景

agent 之间委派任务，现在靠父 agent 在 Bash 里跑 `codex exec` 这类命令。结果拿得到，但过程看不见。用户要的是两个 harness 的窗格同屏，直接看它们协作，由父 agent 驱动，调用的感觉和 `codex exec` 一样：给 prompt、拿最终回复。第一版做 Claude Code 和 Codex，要留接别的 harness 的余地。

真实 TUI 的实测（Claude Code 2.1.318、Codex 0.162.1，Linux，隔离的 tmux）：

- 首条 prompt 用 `-- "$(cat 文件)"`，两边都立即提交，多行、`-` 开头、引号、`$HOME`、反引号都正常。Claude 的首条 prompt 以 `/` 开头会被当斜杠命令执行。
- 回合结束：Claude 的 `Stop` hook 带 `last_assistant_message`；Codex 的 `Stop` hook 和 `notify` 都带回复（`spikes/04-codex-hooks/samples/stop.json`）。hook 批准之后（2026-11-04 实测）一个回合的事件顺序是：`SessionStart`（idle，带 `transcriptPath`）、`UserPromptSubmit`（running）、标题线程的 notify（idle、`turnEnd`，**另一个** `sessionId`，没有 `transcriptPath`）、`Stop`（idle、`turnEnd`，带 `transcriptPath`）、主线程的 notify（idle、`turnEnd`，同一个 `sessionId`，比 `Stop` 晚 25 到 30 毫秒）。Codex 的 `SessionStart` 要到第一个 prompt 才发。
- 有子代理时 Codex 每个父回合一个 `Stop`，子代理晚完成也不会唤醒父回合，它的结果要到下一条 prompt 之前才交给模型。同一个 `turn_id` 发两次 `Stop` 只是罕见的竞态，相隔约 0.1 秒（spike 04 把它当成常态，S7 纠正了）。
- Esc 打断时 Claude 没有任何 hook，transcript 记一行带 `interruptedMessageId` 的 user 行；Codex 只有 `Interrupt`，没有 `Stop`。
- 回合因 API 错误结束时，Claude 只有 `StopFailure`；Codex 没有任何 hook，只在 rollout 的 `task_complete` 里带 `error`。
- Claude 的 `Stop` 带 `background_tasks`，后台任务结束时客户端自己提交 `<task-notification>`，算一个新的 `UserPromptSubmit`，再来一个 `Stop`。长驻进程和循环的定时任务不会等到列表变空。
- 无头模式的退出码不全可信：`claude -p` 收到 Ctrl+C 自己退出，退出码是 0，文本模式还把 `Execution error` 写进 stdout；`codex exec` 收到 Ctrl+C 退出码是 1，没有 `-o` 文件。
- 按键注入不能用：批准框开着时，文字加回车在两边都等于批准；agent 已退出时，文字进 shell 被执行。原生通道（Claude 的收件箱 socket、`codex queue --thread`）都能送进可见窗格、不回答批准框，但前者帧格式没公开，接收方是 bypass 模式时消息会被扣下弹审批框；后者是实验性的。
- 启动对话框会挡住首条 prompt：Codex 的目录信任框（信任按 git 根算，每个新 worktree 都是新目录）和 hook 审阅框，Claude 在未信任目录的信任框，默认项是 "No, exit"。
- 窄窗格 40×20 两边都不崩，Claude 的状态行会折成很多行。
- 交互 shell 跑 `a; b; c` 时（S7，bash、dash、zsh、fish 相同，除非注明）：Ctrl+C 杀掉 `b` 后整行被放弃，`c` 不跑，shell 还在、没有子进程；`b` 自己处理了 SIGINT 再退出时 `c` 照跑；Ctrl+Z 让 `c` 照跑，退出码是 148（fish 是 0），而 `b` 还挂着，`fg` 之后 `b` 结束时不会再跑一次 `c`；`tmux kill-session` 后 `c` 不跑，shell 在 62 毫秒内消失（0/352）。

SSH 连接会断、一个子任务可能跑一小时，而 §5.4 的请求生命周期连接一断就清空、单次等待上限 600 秒、结果只留 10 分钟。

## 决定

**两段式。** 启动要终端，等结果不要：

1. `phroura spawn` 走通道 A 的 `agent.spawn`（protocol §5.5）。卡片和级别沿用现有机制，批准后终端经通道 B 的 `agent.launch` 在服务器上建好会话，CLI 立刻拿到 `{id, session}`。
2. `phroura join <id>`（或 `spawn --join`）只读服务器上的 `~/.phroura/spawn/<id>/`（protocol §6.12），不连 socket、不依赖终端、不怕重连。stdout 只有最终回复，进度、id 和状态都走 stderr，所以 `> out.md 2> log` 和 `codex exec -o` 等价。父 agent 的命令被超时杀掉不影响子 agent，再 `join` 一次就行。

**启动预设。** agent 只能传预设的名字，启动命令只来自 Windows 本机的设置，这是不变量 4 的落实：服务器上的 agent 决定不了跑什么命令。

```jsonc
{"name": "impl", "kind": "codex", "mode": "exec",
 "command": "codex exec --skip-git-repo-check -o \"$PHROURA_RESULT_FILE\" - < \"$PHROURA_PROMPT_FILE\"",
 "resume": "", "description": "实现任务", "level": "auto"}
```

- 预设存在本机 `settings.json`，按（kind、name）区分，同 key 的用户预设覆盖内置的。`resume` 是续接用的命令，含 `{id}`，没有时带 `--resume` 返回 `invalid_params`。`level` 省略就跟随方法的级别；内置预设都不设。
- 每个支持 spawn 的 agent 有两个内置预设：`default`（`tui` 模式，命令就是设置里的启动命令，续接用现有的 `ResumeCommand`）和 `exec`（`view.AgentInfo` 新增的无头命令字段）。用户可以加自己的。不用配置就能用。
- 内置的 `exec` 预设：
  - Codex：`codex exec --skip-git-repo-check -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`，续接 `codex exec --skip-git-repo-check resume {id} -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`。非 git 目录下不带这个参数会直接失败，目录已信任也一样；worktree 是否安全由 `cwd` 校验和 skill 负责。
  - Claude：`claude -p --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`，续接再加 `--resume {id}`。用 JSON 才分得清打断和成功，见下面的 `resultReader`。
- `agent.presets` 给 agent 看名字、kind、模式、说明和生效的级别，不给命令。卡片给用户看最终的命令行。
- 叫 `--preset`，不叫 `--profile`：Codex 自己有 `-p/--profile`。

**两种模式，共用一条链路。** 差别只在完成信号：

| | `exec` | `tui` |
|---|---|---|
| 窗格里 | 无头命令的输出；不能打字 | 真实的 TUI；能打字、批准、追问 |
| 回合结束 | 进程退出 | hook 的 `turnEnd` |
| 回复来源 | 命令写的 `$PHROURA_RESULT_FILE` | `Stop` 优先，notify 补缺，最后读 transcript 末尾 |
| 依赖 | 无 | `phroura setup` 装好且批准的 hook |

终点是 `tui`，这才是"看得见两个 harness 协作"。先落地 `exec`：结果目录、`join`、预设、卡片、布局它都用得上，而且不依赖 hook，能先把链路跑通。这个阶段 `default` 按"没有声明支持"返回 `unsupported`，不偷偷换成 `exec`，以后才不会悄悄改变行为。`exec` 也看不全过程：Claude 的 `-p` 没有 `-o`，只能把 stdout 重定向进结果文件，窗格里是空的，要看过程就得用 `tui`。

**启动方式沿用 ADR-0006。** 不起监督进程，在会话的登录 shell 里输入一行（实际是 helper 的绝对路径）：

```sh
phroura __spawn sp_x started; <预设命令>; phroura __spawn sp_x exited $?
```

- 用户的别名、函数和账号切换工具照常生效，和手敲一致。
- agent 退出后 shell 还在，窗格和回滚都留着，用户能回看。
- 预设命令结尾的空白和 `;` 去掉；结尾是 `&`、`|`、`\` 或开头是 `exec ` 就拒绝。整行再用同一个 shell 的 `-n -c` 只解析不执行，未闭合的引号在这里拦下，否则会话停在续行状态、吞掉之后的输入。shell 不在或超时就跳过检查（不变量 7）。以注释结尾的预设查不出来，尾部不会执行，命令结束后按下一条的"打断"处理。helper 路径和 id 经过 shell 转义。
- 尾部那条不是可靠的退出信号，上面背景里的实测说明了为什么。所以 `__spawn started` 记下 shell 的 pid、`/proc` 启动时间和 PID 命名空间，读的一方再看 `/proc`：shell 没了算 `closed`，shell 还在、作业也没了算 `interrupted`，这条规则放在 protocol §6.12，由 serve、`join`、`children` 共用，不写文件。沙箱里 PID 命名空间不同，或 `/proc` 返回 `ENOENT` 以外的错误时跳过这条判断，只有 `ENOENT` 才算没了，否则受限的 `/proc` 会读成 `closed`。父 agent 的 `join` 多半就跑在这样的沙箱里，所以 serve 把算出的结果追加一行，沙箱里的读者取它；否则 Ctrl+C 和关窗格永远传不进去，`join` 一直等。这一行不是状态的来源，别的读者照常按规则算。fish 的 Ctrl+Z 退出码是 0，`__spawn exited` 还要看 shell 有没有 T 状态的子进程，否则挂起的作业会读成结束了。
- prompt 只在文件里，不进这一行，也就不进屏幕和 shell 历史。`tui` 模式的 prompt 用 `-- "$(cat "$PHROURA_PROMPT_FILE")"` 这类写法，由适配器追加，所以**它会出现在 agent 进程的 argv 里**，同服务器的其它用户能从 `/proc` 读到（除非 `hidepid`），也是长度上限的来源。`exec` 模式的预设从文件读，不进 argv。prompt 文件开头固定一行来源说明，既解决 `/` 开头被当斜杠命令，也告诉子 agent 这不是用户亲手输入的。它只是标注，不是安全边界。
- 环境变量经 `tmux new-session -e` 传入：`PHROURA_SPAWN`、`PHROURA_PROMPT_FILE`、`PHROURA_RESULT_FILE`。
- 退出码变量按 tmux 的 `default-shell`（设了 `default-command` 时看它）选：sh 系是 `$?`，fish 是 `$status`。fish 拒绝 `$?`，也拒绝 3.4 之前的 `$(...)`，`-n` 查不出后者，所以低于 3.4 时 `tui` 模式返回 `unsupported`。认不出的 shell 返回 `unsupported`，不去猜。
- `__spawn` 只写文件，不连 socket，不输出、不阻塞、永远退出码 0（不变量 6）。左栏状态在 `tui` 模式来自 hook，在 `exec` 模式来自快照的 `spawn.state`：尾部不一定跑，靠它上报就会在 Ctrl+C 后停在运行中。
- 这一行被 rc 吞掉时（rc 读了 tty 或 `tcflush`；只是慢不会吞，ADR-0006、protocol 附录 E-7），30 秒内没有 `started` 就判为启动失败，`join` 退出码 1，原因 `launch_failed`。迟到的 `started` 会把状态改回运行，所以这时 stderr 提示先 `close` 再重派，免得跑两份。

**`tui` 模式的信号只靠 setup 装的 hook。** 第一版不按次注入 `--settings`、`-c notify=`：配置对用户可见，也没有参数覆盖的问题。折叠规则全部在 protocol §6.12，要点：

- hook 只追加原始事件。身份绑定、回合划分、去重都在读的时候折叠，不在 hook 里算：同一个回合 `Stop` 和 notify 并发运行，让它们各自读写同一份状态就要加锁，而 hook 只有 1 秒预算。
- 身份绑定：第一个带 `transcriptPath` 的事件绑定子 agent 的 `sessionId`，之后别的 `sessionId` 的事件忽略。这就过滤了 Codex 的标题线程。环境变量是会话级的，同一会话别的窗口里的 agent 也继承它，所以 hook 还要看自己的进程祖先里有没有 `started` 记的 shell，否则不写，它们就抢不走绑定。
- 回合只在 `UserPromptSubmit` 时加一。第一版没有 `send`，后面的回合都是用户在窗格里亲手打的，所以 `join` 默认等第 1 回合，也就是派发的那个任务，别的回合用 `--turn N`。
- 打断和失败要谨慎判断：只认本回合已经开始之后，Codex 原生的 `Interrupt`、Claude 的 `StopFailure`，或安静 5 秒后 transcript 末尾有已知的记录（Claude 的 `interruptedMessageId`，Codex 带本回合 `turn_id` 的 `task_complete`、`turn_aborted`）；认不出就还算运行中。Claude 的 `Stop` hook 丢了时，安静 30 秒后认 `stop_reason` 为 `end_turn` 的 assistant 行，否则 `join` 不带超时就永远等。误判成结束比多等更糟。用户打断后接着打字时，新回合取代了旧回合，旧回合的结局也是 `interrupted`，除非 transcript 查得到别的结论；已经有 `Stop` 的回合不会被取代，回复照常交付。
- Claude 的后台任务不能一直等。`Stop` 带非空的 `background_tasks` 时最多多等 60 秒，等到后面不带的 `Stop` 就正常结束；否则带着 `background` 标记交付，后来的 `Stop` 替换回复，再 `join` 一次读到最新的。`<task-notification>` 不算新回合。`session_crons` 不看，循环任务永远不会清空。
- `join` 先看目标回合的结局，再看进程。回合已经正常结束，之后会话被关掉也照样交付回复，父 agent 被杀后再 `join` 才可靠。
- 启动后 60 秒内没有 `UserPromptSubmit`（hook 没批准、卡在启动对话框），会话标成需要你处理，`join --timeout` 按退出码 5 返回并写明 `no_signal`。Codex 的 hook 没批准时 notify 照报，但它开始不了回合，不算信号。Phroura 永远不代答对话框，也不写任何 agent 的信任状态（ADR-0009）。
- 回复按事件写单独的文件，截到 256 KiB 并标记。hook 的读入上限是 1 MiB，否则长回复的 `Stop` 整条丢掉。hook 先写目录再连终端，两者的失败互不影响。
- 内置的 `tui` 预设用 `codex --no-daemon`：daemon 模式的 app-server 是几个会话共用的，它的环境不属于这个窗格（protocol §5.2），hook 看到 `SharedProcess` 就忽略 `PHROURA_SPAWN`。

**身份一律用（socket、tmux session ID、创建时间），不用名字。** 名字用户能改，`$N` 在 tmux server 重启后从头编号。`close` 按 `-t <tmuxId>` 关，三者对不上返回 `not_found`；显示名取自快照。调用方的会话从 `$TMUX` 的三段（socket、server 的 pid、session 的数字）得到，server 那段再比启动时间（protocol §6.12），不调 tmux：沙箱里连不上 tmux 的 socket（ADR-0011），`join`、`children` 又要能在沙箱里跑。`close` 要动 tmux，沙箱里退出码 3 并说明。

**权限。**

- `agent.spawn` 默认 `confirm`，除了下面的 `cwd` 规则没有下限（它不碰本机），可以按预设设成 `auto`。用户今天用 `codex exec` 不用点任何东西，改成每次确认反而退步。方法级的 `disabled` 压过一切。不提供"本会话总是允许"，`auto` 取代它。
- 级别是 `auto` 的那一条，`cwd` 不在父会话的仓库或它的 worktree 内时抬到 `confirm`。判断由 serve 做（`agent.checkCwd`）：规范化路径后比较 git common dir，父目录用已验证会话的窗格目录，不用 origin 自报的；不是仓库、没有 git、查询失败都按"不在"处理。`situationOf` 在锁里跑不能阻塞，所以这一步在锁外先查好，回来复核路由版本（protocol §5.3）。卡片和启动都用规范化后的路径。
- 硬上限按整条终端连接计，因为 origin 是自报的，按 origin 计可以被绕过：存活 ≤ 12，同时运行 ≤ 8，滚动 60 秒启动 ≤ 16 条，一批 ≤ 8 条，prompt ≤ 120 KiB。前两项从最新的快照算，终端重启不清零。启动限速按条计，这样才不会和"一批 8 条"自相矛盾。启动用通道的 ctx，不用 CLI 的：CLI 被杀不能留下启动到一半的一批。定义和错误见 protocol §5.3。
- 第一版不许递归：调用方的会话已是子会话，或解析不到已验证的会话时，返回 `policy_denied`。按快照里的用户选项判断，不看环境变量，子 agent 可以清掉环境变量。这是尽力而为：没有沙箱的子 agent 也能改掉 tmux 选项。真正的底线是硬上限。
- spawn、close 和 `__spawn` 永不进 Codex 的放行表（ADR-0011）。放行表现在的收录标准是"只经 socket 和终端对话"，spawn 也符合，但它能让沙箱里的 agent 在沙箱外起进程，所以标准要加一句：结果不会在沙箱外执行 agent 指定的内容。`presets` 符合标准，进表。`join`、`children` 只读文件，沙箱里也能跑，不用进表。Claude 的 `excludedCommands` 也从这张表来，逐条写 `"phroura <子命令> *"`（protocol 附录 C）：它按整条命令判断，复合命令夹带不出去，而 `"phroura *"` 实测放行了 `secret run`。
- 子 agent 的回复当不可信数据：`--help` 和参考 skill 都写明。

**并行。** 确认模式下同一会话第 2 条起会 `busy`，父 agent 很可能悄悄退回 `codex exec`。所以有 `spawn --batch`，一张卡片列 N 行、一次批准；单条遇到 `busy` 时 CLI 等前一张卡片处理完再重试一次，还不行就在 stderr 写明别退回 `codex exec`。

**显示名和归属。** `--name` 只许 `[A-Za-z0-9._-]`，不许空格：tmux 的输出会转义 `$`、把换行变成 `_`，`children` 的输出又按列解析。省略时是 `<kind>-<n>`。同一父会话的存活子 agent 里唯一，冲突返回 `invalid_params`。tmux 会话名由终端生成（`ph-<cwd 末段>-<n>`），一批之内也不重复。左栏里父会话活着就归在它下面，父会话没了就按 `cwd` 归组。没有批次标签：没有哪个地方消费它。

**布局。** agent 请求默认不改布局：子会话只进左栏（`@phroura-parent` 用户选项，创建时同一次 tmux 调用写入）。`--split` 只是提示。两种情况才并排，都是用户决定的：

- 卡片上用户点了"允许并并排"。
- 用户打开了设置里的"子 agent 启动时自动并排"（默认关），否则免确认的 `auto` 没有卡片可点，零点击和同屏看协作就不能同时成立。

这是不变量 4、DESIGN 原则 3 的第二个受限例外（第一个是 ADR-0014），规则是：

1. 不动键盘焦点，不切换任何组显示的成员，不把窗口拉到前台。
2. 只有父会话正显示在某个组里才动。同一父会话的第一个子 agent 在父的组旁边新建一个组，方向取 `--split`，默认右边；放不下（ADR-0015 的硬下限）就不动布局，只进左栏。
3. 同一父会话后面的子 agent 作为这个组的成员加入，不改变几何，标签放不下时按 ADR-0015 收成图标。一批先算好布局、全部启动、再一次提交，所以一次派发只有一次 resize。
4. 用户关掉这个组之后，这个父会话这一轮不再自动开。"这一轮"指父会话还有存活子 agent 的这段时间，从快照算，记号不跨重启。
5. 名额不做预判，终端读不到服务器的上限（ADR-0015）。成员都挂进组，被 sshd 拒绝的按 ADR-0015 显示"未连接，名额不足"，不改几何。子 agent 在 tmux 里照跑，不需要 PTY，所以派发本身不受影响。

**解耦分两层。** 核心（预设、上限、文件、CLI）不认 kind：

- 预设是第一层：有无头模式的 harness，加一条预设就能用 `exec` 模式，不用写代码。
- 适配器是第二层，沿用 ADR-0009：`tui` 模式要 `proto.AgentSpec.Spawn` 位和 helper 的两个可选能力，一致性测试把它们绑住。

```go
type spawnLauncher interface { agentAdapter; SpawnWords(promptFile string) []string } // 追加到启动命令后面的参数
type turnReporter  interface {
	agentAdapter
	ParseTurn(src hookSource, input []byte) (*turnReport, error) // 原生事件名、phase、turnId、agentId、bgWork、continues、failed、fallback
	ReplyFromTranscript(path string) (string, bool)
	OutcomeFromTranscript(path, turnID string) (turnOutcome, bool) // 安静 5 秒后才调，只认已知的记录
}
type resultReader interface { agentAdapter; ReadResult(data []byte) resultOutcome } // exec 模式的 result.md，可选；没声明就按原文
```

- pi、gemini 不声明，`tui` 模式返回 `unsupported`。用 pi 走过一遍：`-- @<文件>` 的写法、扩展里写回复文件，这两个接口够用。没有 hook 的 harness 不能声明 `Spawn`，只能走 `exec`。
- `internal/archtest` 禁止适配器文件之外出现 kind 分支（AST 扫描，现有的泄漏登记成只减不增的表）。
- 核心的测试用一个只在测试里登记的假 kind，参数形状故意和 Claude、Codex 都不同，用测试二进制重入当假 TUI。核心要是偷偷假设了某个 kind，这些测试会失败。

**分工。** Phroura 提供能力，何时调用由用户的 skill 决定：

| 归属 | 内容 |
|---|---|
| Phroura 强制 | 级别和卡片、上限、启动命令只来自本机预设、`cwd` 校验、布局规则、不代答对话框、文件权限和清理、活动日志不记 prompt 正文 |
| `phroura spawn --help` | 语法、退出码、被杀后怎么恢复、各 harness 怎么等 |
| agent 说明（附录 C） | 只加一句条件句：用户或 skill 要求委派时才用，详见 `--help`。写多了所有 agent 都会被提示可以派发 |
| 用户的 skill | 何时派、派给谁、用哪个预设、任务拆分、worktree 的创建和清理、提示词结构、审核闭环 |

worktree 由 skill 建好再传 `--cwd`：helper 的 git 全是只读的（不变量 7），各 harness 自带的 `--worktree` 位置和命名都不一样，清理也没人负责。Phroura 只校验 `cwd` 存在，并在卡片上写明它属于哪个 worktree、是否已有别的会话在用；并发写同一目录只警告不拦。

另外随文档提供一份参考 skill，不由 setup 安装。这些坑写错了不报错，要集中写清楚：Claude 的 Bash 前台最长 10 分钟，长任务要后台跑；`ping` 不能和 spawn 写成一条复合命令；stdout 只有回复；退出码 5 表示还在跑；`busy` 时不要退回 `codex exec`。

**第一版不做。** `send`（往活着的子 agent 发新一轮）：原生通道都还不稳，续接对话用 `spawn --resume`。子 agent 向父 agent 推送、同级互发。按次注入 hook。`dialogDetector`（识别启动对话框的文字）。

## 后果

- 不变量 4 多一个受限例外，落地时改 AGENTS.md 和 DESIGN 原则 3，由新的 `TestAutoSplitDoesNotTakeFocus`、`TestSpawnNeverChangesLayoutByDefault` 守着。`setup_codex_rules_test.go` 的禁止名单加上 spawn、close、`__spawn`。
- 落地时要改 DESIGN：§2.2（自动并排和窄窗格）、§5.3（`no_signal` 是窑红的一种新用法）、§9.2（子会话的左栏行和归属）、§9.3（卡片的"允许并并排"）、§9.13（确认卡片的批量形式）、§11.2（权限分组加 spawn 和"自动并排"开关）、§11.4（预设编辑器）。
- 采纳时在 ADR-0011 的状态和索引里注明放行表的收录标准被本 ADR 部分取代。
- agent 识别不再扫整条 cmdline：子 agent 的 prompt 进了 argv 后，提到 `@anthropic-ai/claude-code` 的 Codex 会被认成 Claude。现在先按进程名认，都不匹配才看 argv[0] 和解释器跑的脚本（protocol §5.2）。
- 用户自己写的包装器（固定了 `--disable hooks`、用独立配置目录的那种）只能作 `exec` 预设。预设命令是原样执行的，包装器自带的参数不能重复传。并行启动有竞态的包装器，在 `--batch` 下会随机失败，这要用户修自己的脚本。启动时要问选哪个账号的启动器，也要把选择写进预设：不写的话 `tui` 模式读成 `no_signal`，`exec` 模式没有终端可问，可能落到默认账号。
- 不带 `--yolo` 的 Codex 在每个新 worktree 都会弹目录信任框，子 agent 卡住等用户点。这是 Codex 的规则，Phroura 不绕过，只把会话标出来；要免这个框由预设命令自己处理。
- 左栏多了子会话，要有回收：`phroura close <id>`、会话行上的关闭；结果目录在结束 24 小时后清理（protocol §6.11）。
- 活的 TUI 回合结束后进程还在，占内存，也可能忘了关。第一版靠 skill 调 `close` 和用户手动关，不自动回收。
- Codex 的子 agent 自己再派生子代理、回合结束时还没跑完的，它们的结果不在 `join` 的回复里，再等也不会有新的 `Stop`。所以照常返回，在 stderr 和 `subagents` 字段注明。判断它要 `SubagentStart`、`SubagentStop`，setup 的 Codex hook 从七个事件变成九个，已批准的用户要在 `/hooks` 里再批准一次，已有的七个信任不受影响。
- `codex exec` 的 hook 没批准时一个都不跑，也不报错，拿不到 `agentSessionId`，这时不能 `--resume`。不从窗格抓 session id，也不加 `--json`：后者会把窗格变成 JSONL。
- `codex exec` 收到 Ctrl+C 和回合失败分不开，都读成 `child_error`，不会误判成成功。
- `close` 不保证一切都停：Claude 的后台 Bash 活过 `tmux kill-session`。TUI 里 Esc 打断 Codex 也不杀正在跑的工具进程。这两条写进 `--help`。
- Codex 作父 agent 阻塞等 `join` 时，工具 10 到 30 秒返回一次，每轮一次模型调用（真实模型约 13 秒一轮，等 200 秒 16 轮）。能等到结果，但等得越久越费，`--help` 和参考 skill 写明。
- 带交互式选择的包装器（账号切换工具的选号框）在 `tui` 下会停住，读成 `no_signal`，预设要固定选择。
- 费用和并行的混乱是新成本，只能靠上限和左栏看得见来兜底。

## 考虑过的其他方案

- **阻塞放进 §5.4 的请求生命周期**：连接一断请求就清空，单次等待 600 秒、结果 10 分钟，一小时的任务几乎必然跨过重连。
- **每次都确认**：比今天的 `codex exec` 多一道手续，父 agent 又不是隔离对象。无沙箱的父 agent 本来就能自己起 tmux 和 `codex --yolo`，卡片对它是知情同意，不是隔离，所以做成可关的。
- **`--wait` 表示等结果**：它在整个 CLI 里已经表示等用户多少秒。改叫 `--join`。
- **让 agent 传启动参数**：等于让被注入的 agent 决定跑什么命令。
- **`tmux` 直接运行 `phroura __run` 监督进程**：agent 一退出会话就没了，回滚也没了，用户回看不了；而且绕开了用户的 shell 配置，和手敲的行为不一致（ADR-0006）。
- **按键注入发 prompt 和后续消息**：批准框开着时等于批准，见背景。
- **按次注入 hook**：能在 setup 没做时也拿到信号，但 Claude 的 `--settings` 重复给时后者覆盖前者，Codex 的 `notify` 是整槽替换，且源码里标着遗留。正常配置的用户用不上，以后作为可关的选项再加。
- **把使用规则内置进 Phroura**：何时派发、派给谁因人因项目而异，内置就要加配置项，还会让所有用户的 agent 都被提示派发。
- **自动并排默认开**：会让正在跑的每个 TUI 收到一次 resize，也违反"非用户动作不改布局"的默认预期，所以要用户明确打开。
- **批次标签（`--group`）**：布局和左栏的归属都不需要它，还和 ADR-0015 的窗格组撞名。
- **状态写进文件，由 hook 维护**：hook 并发运行，维护同一份状态要加锁；而读的一方总要处理"没写成"的情况，不如只读原始事件。
