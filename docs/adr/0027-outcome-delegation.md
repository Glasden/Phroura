# ADR-0027：以结果为中心的委派：命名委派、结果信封、同一对话续接、只发 Esc 的打断

状态：待验证（2026-11-08 用户按推荐定下全部待决事项，见"用户的决定"；阶段 1 依赖 W1、W2、F1、G1，阶段 2 依赖 R1、R2，阶段 3 依赖 S-stop，见"分阶段"；W1、G1 已通过，F1 按用户决定并入第 5 级，结论见 `spikes/15-delegation/README.md`）

## 背景

ADR-0016、0017、0018、0019 建好了委派的底座：`phroura spawn` 经通道 A 和卡片在新的 tmux session 里启动子 agent，`join` 只读服务器文件拿最终回复，启动命令只来自本机预设，按调用方决定可见性。底座本身没问题，问题出在给父 agent 用的那一层：它暴露的全是过程。

- **父 agent 要记住的东西太多。** reference skill 8.5 KB，大半是机制：`sp_` id 和 agent 会话 id、6 个退出码乘约 15 个原因词、卡片的 `wait rq_N`、两套 harness 的等待写法、`--resume` 前先 close。
- **拿回来的只有一段回复。** 回合结束不等于任务完成（ADR-0017 已经只说"已回复"），可是回复里说没说完、改了哪些文件、有没有越界、测试过没过，都要父 agent 自己去查。
- **没有多轮。** 第一版不做 `send`（ADR-0016），续接只能 `spawn --resume`，`tui` 还得先关掉。
- **没有打断。**

**用户的实际用法**（2026-11-07 至 08 在 Orca 里的记录）：Claude Code（Opus）当协调者，Codex 当 worker。`impl` 预设负责实现，`audit` 预设用另一个模型做只读复核，复核只拿编号结论去证实或推翻，不看实现者的叙述。worker 是看得见、能打字的 TUI，左右分屏。

- 循环：写 5–18 KB 的规格文件 → 派发 → 结束回合 → 被唤醒 → 读简短结论和完整报告 → 自己看 diff、重跑测试 → 在同一会话、同一模型上追加修正 → 复核 → 修完再复核 → 列出"声称"和"核实"对照表 → 用户说提交。
- 量：10 次派发里 6 次实现、4 次复核，约 7 次追加，2 次提问（两次都是"可写文件清单漏了一个"），0 次打断。worker 一个回合 5–15 分钟。
- 摩擦：
  - 规格的样板每次重写：不许写 git、不读 `~/.claude`、只跑定向测试、怎么提问、报告写哪。
  - 每次追加 dispatch id 都会变，压缩上下文后要手抄。
  - worker 的目录跟着终端的工作区走，不跟协调者的 worktree。
  - 胶水有 421 行包装脚本，加 166 行 skill。
  - 唤醒文字打进协调者的输入框，10 分钟后会和用户没打完的草稿一起提交。
  - 关掉 worker 再追加，会静默换成默认模型。

**调研**（herdr v0.9.5 和 herdr-core 0.1.18、Orca 1.4.251、t3code 0.1.7，以及 Claude Code、Codex 自带的通道）。几家收敛到同一组做法：

| 经验 | 出处 |
|---|---|
| 一个委派动词、一个稳定句柄，同一个动词也用来继续。回执要说清实际怎么送达的 | Orca `send` 的 follow_up / reopened / started_fresh；herdr-core `hc run` 一次调用完成启动和发送 |
| 回合结束 ≠ 任务完成。核心不替你判断完成，子 agent 要按约定报告 | herdr-core#176、herdr#5730；t3code 分开 `status` 和 `workState` |
| 结果分成子 agent 的声明和运行时算出的事实 | Orca 的 worker_done 带 files-modified；t3code 用隐藏 ref 存 checkpoint 算 diff |
| 推送唤醒，不轮询；每次唤醒都花父 agent 一个回合，要合并、去重 | Orca#26767（一次长运行里 80–90% 的协调者回合是提醒）；t3code 的评测里轮询是头号失败模式 |
| 审批只属于人，提问可以交给父 agent | t3code、Claude teams |
| 往运行中的 TUI 打字加回车会批准对话框 | herdr#5263（这样批准了一次合并到生产分支）；本仓库 S11 |
| 做了没人用的东西 | Orca 的任务 DAG 和决策门，用户 0 次使用 |
| 指南由二进制按版本提供，每个回执带下一步 | Orca `skills get` 和 receipts 的 `next` |

**实测和核对过的约束**（本仓库的 spike 和对 harness 源码、文档的核对）：

- 往 Claude TUI 打字：S11 里在 `running` 时发送，17 次有 6 次批准了权限框，因为框先画出来、hook 后到。只在空闲时粘贴则 8/8 安全。可是空闲门看不见 agent 自己开始的回合，也看不见 Stop-block 续上的回合。
- Esc 是唯一安全的键。在 Codex 的审批框上，Esc 是取消并打断整个回合；对空闲的 Claude 按 Esc 会打开回退菜单；在 Claude 启动时的目录信任框上按 Esc 等于退出。对空闲的 Codex 按 Ctrl+C 会退出它。
- Claude 后台 Bash 进程结束时会唤醒空闲的会话，S7 实测过，现在的 skill 就靠它。交互会话里后台 Bash 不限时长。
- hook 能做的更多：Claude 有 `asyncRewake` 和 Stop `decision:block`，Codex 有 Stop 续接和 `additionalContext`。但 Codex 的 Stop 续接留在同一个回合里，不发 `UserPromptSubmit`，于是 fold 会在 Codex 还在干活时读成空闲。Codex 的 hook 按哈希信任，改一次就要在每个 `CODEX_HOME` 里重新批准。这些都要放宽不变量 6。
- `codex queue` 只在空闲时投递，对已死的线程也以 0 退出，过时的行会在之后某次 resume 时自动投递。Codex app-server 的 `turn/steer`、`turn/interrupt` 不受审批门限制，但传输层不承诺稳定。Claude 的跨会话收件箱在 bypass 模式下会把非后代会话的消息扣在对话框后面 5 分钟，帧格式是不公开的二进制。

## 决定

### 原则

1. **委派是一份契约。** 父 agent 写一份简报：要什么结果、可以改哪些文件、用什么命令验收。它拿回一个结果信封，里面子 agent 的**声明**和 Phroura 测得的**事实**分开放。
2. **名字是唯一句柄。** 父 agent 起的名字贯穿整个委派，跨轮次、跨压缩都不变。
3. **发起即等待。** 唤醒只来自父 agent 自己启动的进程。Phroura 从不往父 agent 的窗格里写字。
4. **对 TUI 只发一个键：Esc，只在它 running 时发。** 续接不往 TUI 里打字。
5. **审批属于人。** 父 agent 只能告诉用户去哪个窗格。
6. **不放宽任何不变量，不改 hook。**
7. **核心不认 kind。** 现在只有 Claude Code 和 Codex 当子 agent、只有 Claude Code 当协调者，但每一处和 harness 有关的差别都写成 ADR-0009 那几张表里的一项能力，接新的 harness 只填表，不改核心（见"扩展"）。

### 给父 agent 的命令

| 命令 | 做什么 |
|---|---|
| `phroura presets` | 不变（ADR-0018） |
| `phroura delegate <简报>... ` | 新委派，1–8 份简报共用一张卡片。等到第一批结果再返回 |
| `phroura send <名字> <简报>` | 同一对话的下一轮：回答提问、要求修正、追加工作。等到结果再返回 |
| `phroura await [<名字>...]` | 等任何未读的结果。没有在跑的就立刻返回 |
| `phroura show [<名字>]` | 不带名字是名册，带名字是那个委派的完整信封。不阻塞，不标已读，不跑验收（落地时改的名字，原来写的是 `status`：`phroura status <state>` 已是 `session.status` 的命令，名字和状态值会混） |
| `phroura stop <名字>` | 打断当前一轮，对话保留（阶段 3） |
| `phroura close <名字>...` | 结束会话。对话 24 小时内仍可以 `send` |

- 简报是文件，或用 `-` 从 stdin 读。简报的头部键都有同名 flag，flag 优先。
- 协调者有后台唤醒时（现在是 Claude Code），`delegate`、`send`、`await` 一律放进后台运行（Claude 的 `run_in_background`），然后结束回合，进程退出时它会被唤醒。命令被杀掉不影响子 agent，stderr 第一行就写着 `if this command is killed: phroura await <名字>`。
- `spawn`、`join`、`children`、`wait rq_N` 保留原有的含义和输出，作为底层命令。skill 只教上面这几个。

**退出码**（从 6 个加约 15 个原因词，减到 6 个）：

| 码 | 含义 | 父 agent 怎么办 |
|---|---|---|
| 0 | 打印了结果，不管结论是什么（包括 `failed`、`question`） | 读它 |
| 1 | 动作没做成：名字不存在、已被占用、`send` 的前提不满足等。原因在 stderr | 照 `next:` 行做 |
| 2 | 用法或简报写错了，stderr 指出是哪一行 | 改了再来 |
| 3 | 终端没连上，或沙箱挡住了 socket、tmux | 在沙箱外运行，或告诉用户 |
| 4 | 用户拒绝、卡片过期、功能关着、不许递归 | 告诉用户，不要换个办法绕开 |
| 5 | 还没有结果：显式的 `--timeout` 到了，或 `send` 的对象正在运行 | 照 `next:` 行做，通常是 `await` |

每个回执和结果的最后都有 `next:` 行，写着可以直接运行的下一步。各命令的细节由 `phroura <命令> --help` 提供，和 helper 同一个提交构建。reference skill 压到 1.5 KB 左右，父 agent 要掌握的概念从约 25 个降到 7 个：简报头部、`delegate`、在后台运行、声明和事实、`next:` 行、`send`、退出码 4。

**一次真实循环的样子**（Claude 协调者，`impl` 和 `audit` 两个预设）：

```
$ cat .scratch/chat-ready.md
preset: impl
writes: internal/helper/chat_ready*.go, docs/protocol.md
check: go test ./internal/helper -run ChatReady
check: go vet ./internal/helper
---
# chat-ready
在 serve 里实现 protocol §6.15 的 chat.ready……（目标、接口约定、不做什么）

$ phroura delegate .scratch/chat-ready.md          # 后台运行，然后结束回合
stderr: phroura: chat-ready: waiting for the user's approval (codex/impl)
stderr: phroura: chat-ready started in ph-telescopefish-3; if this command is killed: phroura await chat-ready
   …… 11 分钟后命令退出，Claude Code 发起一个后台任务通知的回合 ……
chat-ready  round 1  claimed  codex/impl gpt-6.1-sol high  11m02s
  claim (untrusted): Added chat.ready with the pgrp check; 14 targeted tests pass.
  checks: 2/2 pass, run as you (14.2s)
  changes: 3 files +212 -31; outside writes: none; commits: none
  report: phroura show chat-ready
still working: none
next: phroura send chat-ready <brief>   |   phroura close chat-ready
[exit 0]
```

`checks` 全过时结论是 `done`。上例写 `claimed`，是为了演示没有 check 时的样子。追加修正 `phroura send chat-ready fix.md`；复核另起一个 `delegate`，简报头 `preset: audit`、不写 `writes`；修完再复核时用 `phroura send chat-ready-audit --changes recheck.md`。

### 简报

一份简报分三层，父 agent 只写每次都不一样的那层：

1. **长期规则放进预设的 `system`**（ADR-0018 已经支持）：不许写 git、不读 `~/.claude` 和 `~/.codex`、只跑定向测试、不跑 Docker 也不部署、服务器路径用 `path`。这是阶段 0，不写代码。
2. **Phroura 生成的头尾**：名字和轮次、STATUS 约定、提问的规矩、可写范围（下一节）。
3. **父 agent 写的正文**：目标、事先定好的接口约定、什么不做、它需要知道什么（它看不到父 agent 的对话）。

头部是 `key: value` 行，到一行恰好是 `---` 为止，用标准库解析，不用 YAML。未知的键以退出码 2 退出并指出行号，拼错的 `check` 不会被悄悄丢掉。

| 键 | 含义 |
|---|---|
| `preset` | `delegate` 必填。名字在各 kind 间重复时写 `codex/impl` |
| `name` | 默认取第一个 `# ` 标题的 slug，没有就取文件名。`[A-Za-z0-9._-]{1,32}`，在父会话内唯一 |
| `writes` | 可写范围，逗号分隔的 glob，相对委派的工作目录。省略就是只读 |
| `check` | 验收命令，可重复，每条一行 `sh -c` |
| `cwd` | 默认是调用方当前的目录，在 worktree 里就是那个 worktree |

`send` 的简报可以只有正文。写了 `writes:`、`check:` 就从这一轮起替换掉原来的，`preset:` 和原来不同是用法错误。

### 子 agent 的契约

子 agent 只需要多学一件事。Phroura 在首条 prompt 末尾追加一段，内容和 helper 同一个版本：

```
[phroura] When you stop, begin your final message with exactly one line:
  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
then a summary of at most three sentences, a blank line, and your full report.
If you need an answer or a file outside your scope, end your turn with STATUS: question.
Do not open a question dialog: nobody who can answer it is watching.
Scope: change only internal/helper/chat_ready*.go, docs/protocol.md. Changes elsewhere are reported to the sender.
```

- 不用在子 agent 那边跑任何 Phroura 命令。所以这份约定在 `exec` 和 `tui` 下都成立，有没有沙箱都成立，对每个 harness 都成立。
- 解析：先找最终回复里第一个非空行，去掉 Markdown 的标题和强调符号后匹配 `^status:\s*(done|partial|question|failed)\b`（不分大小写），找不到再看最后一行。摘要是其后到空行为止的内容，最多 600 字符，去掉控制字符和 bidi 字符。
- 没有 STATUS 行，结论是 `no_report`，回复照样附上，父 agent 照样被唤醒。第一版不自动催报告：唯一安全的催法是续接，要重启一次。
- 想问就以 `STATUS: question` 结束这一轮，回答是下一轮。harness 有办法关掉提问框的，派发时默认关掉：这是 `view.AgentInfo` 模板里的"禁用提问工具"一项，Claude 填 `--disallowedTools AskUserQuestion`，预设可以关掉这个默认。Codex 没有对应的 flag，这一项留空，只靠这段文字约束。
- 不许递归照旧（ADR-0016）。harness 自带的子代理（Claude 的 Task、Codex 的 multi_agent）不经过 Phroura，这条管不到它们。要禁用，在预设的 `args` 里写。

### 状态和结果信封

**三层状态。** 轮次和任务分开：

- **委派**：用（父会话，名字）寻址。`launching → working ⇄ needs_user → settled`，`settled` 经 `send` 回到 `working`。`stop` 使它进入 `interrupted`，会话没了是 `closed`，记录在会话结束 24 小时后清理（§6.11）。名字被活着的委派占着时 `delegate` 拒绝；占着的是已关闭的委派时，替换它并在 stderr 警告。
- **轮次**：一轮就是一次由父 agent 发起的回合，也就是 `~/.phroura/spawn/<sp>/` 下的一个目录，原样复用 §6.12 的 fold。用户在委派窗格里亲手打的回合记为 `userTurns`，可以用 `--turn N` 读，不唤醒父 agent，也不打乱轮次编号。
- **声明**：子 agent 写的 STATUS，和轮次的状态正交，永远是不可信数据，只用来给这一轮贴标签，不授权任何事。

**结论（verdict）由运行时推出，父 agent 不用自己拼：**

| 结论 | 条件 |
|---|---|
| `done` | 声明 done，并且至少有一条 check，全部通过 |
| `claimed` | 声明 done，简报里没有 check |
| `unmet` | 声明 done，但有 check 失败 |
| `partial`、`question`、`failed` | 子 agent 的声明，原样照搬，check 结果附上 |
| `no_report` | 有回复，但没有 STATUS 行 |
| `no_reply` | 回合结束了，没有回复 |
| `needs_user` | 人工对话框挡着（不是终态，见"取回"） |
| `interrupted` | 被 `stop` 或用户打断 |
| `crashed` | 子进程退出、启动失败（§6.12 的 `child_error`、`child_exited`、`launch_failed`），以及回合因 API 错误结束（`turn_failed`，落地时加的） |
| `closed` | 会话被关掉了 |

文件改动和越界不会改变结论：共用工作树里归属不准（见"隔离"），越界只作为一个标记显示。

**信封**（`status <名字> --json`，文本形式见上面的例子）：

```jsonc
{
  "name": "chat-ready", "round": 2, "verdict": "unmet",
  "delegate": {"preset": "impl", "kind": "codex", "mode": "tui", "model": "gpt-6.1-sol", "effort": "high",
               "cwd": "/home/ubuntu/…/telescopefish", "session": "ph-telescopefish-3",
               "delivery": "launched",             // launched | resumed | restarted（阶段 2）
               "presetChanged": null},             // 续接时预设变过就列出变化的字段
  "claim": {"status": "done", "summary": "…", "reply": "…", "replyBytes": 6812},   // 子 agent 写的，不可信
  "facts": {                                        // Phroura 算的，从不取自子 agent
    "startedAt": "…", "settledAt": "…", "seconds": 662, "interim": false, "userTurns": 0,
    "checks": [{"cmd": "go vet ./internal/helper", "exit": 1, "seconds": 3.1, "tail": "chat_ready.go:88: unreachable code"}],
    "git": {"head": {"start": "a1b2c3d", "end": "a1b2c3d", "commits": 0},
            "changed": [{"path": "internal/helper/chat_ready.go", "status": "M", "added": 9, "deleted": 3}],
            "outsideWrites": [], "dirtyAtStart": ["docs/DESIGN.md"], "shared": true, "partial": false}
  },
  "next": ["phroura send chat-ready <brief>", "phroura close chat-ready"]
}
```

声明和事实永远不共用字段。文本形式里，声明一律标 `(untrusted)`。

**事实怎么算。** helper 的 git 保持只读：

- 启动前 serve 在轮次目录里写 `base.json`：HEAD、分支、`git status --porcelain=v2 -z`，以及每个脏文件和未跟踪文件的 `git hash-object --no-filters`（不带 `-w`）。
- 回合结束时，第一个观察者用 O_EXCL 写 `end.json`。终端连着时观察者是 serve；没连着时是正在等的 CLI，这时记上 `late: true`。
- `changed` 是两次哈希不同的路径；增删行数取自 `git diff --numstat`；`commits` 取自 `rev-list`；`outsideWrites` 按 `writes` 的 glob 匹配，只读委派的任何改动都算越界。
- 上限：最多 2000 个路径、单文件 8 MiB、总共 3 秒，超了就 `partial: true`。没有 git、不是仓库时，`git: null` 并写明原因（不变量 7）。
- **不执行仓库配置的任何程序。** 所有 git 调用都带 `-c core.fsmonitor= -c core.hooksPath=/dev/null`、`--no-ext-diff --no-textconv`，哈希用 `--no-filters`。子 agent 可能改过 `.git/config`，serve 却在沙箱外运行。守护测试：`TestFactsRunNoRepoProgram`。
- `send --changes`：拿上一轮的 `end.json` 和现在比，在给子 agent 的消息末尾附一段"由 Phroura 计算，不是发送者写的：自上一轮以来这些路径变了：……"，最多 60 行，不含任何叙述。复核者据此只看变化的部分。

**验收命令。** check 由报告结果的那个 CLI（`delegate`、`send`、`await`）以父 agent 的身份运行，处在父 agent 自己的沙箱里，工作目录是委派的目录，从不在 serve 里运行，所以不带来新的权限。

- 串行执行（flock），结果缓存在轮次目录的 `checks.json` 里。每条默认限时 5 分钟，保留输出的最后 40 行。`show` 不跑 check，`--no-check` 可以跳过。（落地时改的：原来写的是同一个父会话内串行，现在所有父会话共用 `~/.phroura/spawn/` 这一把锁：按父会话分锁要在沙箱里建锁文件，而 4 核机器上两个协调者同时跑测试本来也不好。）
- check 的命令随 `agent.spawn` 写进 `meta.json`（落地时加的），之后起的 `await` 才知道要跑什么。check 仍只由父 agent 的 CLI 运行，终端和 serve 从不执行。
- check 的结果反映的是整个工作树，不只是这个委派的改动。
- `await`、`show` 会在子 agent 写过的树上跑 git 和 check，所以永远不进 Codex 的放行表（ADR-0011）。

### 取回：唤醒、合并、去重

怎么等由协调者所在 harness 的**等待方式**决定，这是一项能力（见"扩展"），不是按 harness 名字写的分支：

- **`background`**（现在只有 Claude Code）：在后台运行的 `delegate`、`send`、`await` 一退出，Claude Code 就以后台任务通知发起一个新回合。这是 harness 自己的事件，不是往输入框里打的字，不会和用户的草稿合并（W1 要验证这一点）。
- **`poll`**（其余所有 harness，包括没声明的）：`delegate`、`send` 在卡片决定后就返回，写 `next: phroura await <名字> when you need the result; each wait costs a model turn`，之后在合适的时候运行 `await --timeout 25`。用户现在不拿 Codex 当协调者，这条路径只做通用的退路，不为 Codex 另做推送；`codex queue` 不用（见"考虑过的其他方案"）。
- 以后某个 harness 有了可靠的推送，就加一种等待方式，由它的适配器实现，同样遵守下面"推送不带子 agent 的文字"。
- 等待方式由终端按调用方已验证会话的 kind 查表，随 `agent.spawn`、`agent.send` 的结果返回 CLI。查不到 kind 时用 `poll`：最坏是多花几个回合，不会一直阻塞。
- **合并**：等待的进程收到第一条消息后再等 2 秒，把同时落地的结果一次打印出来，末尾一行名册 `still working: a, b`，还有在跑的就加 `next: phroura await`。
- **去重和租约**：
  - 每一轮的结果由第一个报告它的进程用 O_EXCL 建 `announced` 标记来认领，所以只唤醒一次。
  - 每个等待进程对它负责的委派持有 flock 租约，负责的是自己启动的委派，或者调用时点了名的那些。
  - 别的委派的结果，只在没有人持有租约时才顺带报告：同一父会话里没有活着的等待者，结果就不会丢；有的话也不会唤醒两次。
  - 沙箱挡住标记的写入时，退化成至少一次，并在 stderr 注明。
- **needs_user**：委派被人工对话框（审批、目录信任、hook 审阅）挡住时，终端照旧通知用户、在左栏标窑红。同一次阻塞持续 60 秒后，等待进程返回一次，结论 `needs_user`，写明是哪个窗格，`next:` 是"告诉用户，然后 `await`"。父 agent 永远不能回答这类对话框。
- **丢失的唤醒**：父 agent 重启或压缩后，后台等待进程可能没了。一轮结束后 60 秒内既没被认领、也没人持有租约，终端就在父会话那一行显示"有未读结果"，用户看得见。父 agent 下一次运行任何委派命令时，回执末尾的名册也会提醒它。
- **推送不带子 agent 的文字。** 以后凡是以用户或系统身份进入父 agent 上下文的通道（hook、队列、收件箱），只能带名字、枚举状态和数字，子 agent 的声明要父 agent 自己去取（`TestPushCarriesNoChildText`）。父 agent 自己运行的命令的输出属于工具结果，可以带声明，但要标 `(untrusted)`。

### 多轮：同一对话续接

- `send <名字>` 在同一个对话、同一个预设上开始下一轮。提问的回答、修正、追加工作都走它。
- 对正在运行的委派，`send` 以退出码 5 拒绝。不排队：实际的追加都发生在审阅之后。
- **幂等**：键由（父会话、名字、基于第几轮、正文的 sha256）推出。SSH 断了重跑同一个 `send`，会找到已经开始的那一轮，返回它的回执，接着等，不会发两次。
- **送达的证据**：续接用的 shell 行在启动 agent 之前写一条 `__spawn <id> started --msg <键>` 事件，不靠粘贴后看屏幕。
- **预设**：
  - 续接命令永远由终端从**当前的**本机预设编译。子 agent 和父 agent 都提供不了（ADR-0016），服务器上也不存可执行的配方：同一用户的子 agent 能改写它。
  - 启动时把预设的指纹和 model、effort 记进 meta。续接时指纹变了，就照用户现在的预设执行，并在回执和信封里逐项写明变化，例如 `model gpt-6.1-sol -> gpt-6.2`，绝不静默。
  - 预设被删、被关、被隐藏，按 ADR-0018 返回 `not_found`。
  - 记录里没有 agent 会话 id，就返回失败，提示去批准 hook。
- **权限**：续接走通道 A 和权限分级（不变量 4），级别取委派所用预设的级别。用户的预设都是 `auto`，所以平常续接不出卡片。只会往上抬的下限有两条：
  - `cwd` 不在父会话的仓库里（现有规则）；
  - 用户 120 秒内在这个委派的窗格或它的 Chat 里输入过：人正在接手，续接会丢掉他的草稿，抬到 `confirm`。

  卡片很紧凑：续接谁、第几轮、正文开头几行、最终的续接命令。没有"总是允许"。
- **阶段 1 的做法**：关掉旧会话，再用同一个名字 `spawn --resume`（S7 验证过）。代价是窗格会换一个。`exec` 模式本来每轮就是一个新的 `resume` 进程，不受影响。
- **阶段 2 的做法：原地重启。** 在同一个 tmux session 的同一个 shell 里结束旧的 agent 进程，再启动续接命令，窗格不动：
  1. 核对身份：tmux session id 和创建时间、轮次目录。
  2. 核对状态：最新一轮已经结束（settled、interrupted 或进程退出），没有后台任务，agent 是窗格的前台进程组。前台的判断按 `__spawn started` 记下的进程扫 `/proc`，不看进程名，所以对任何 harness 都一样；不能复用只认 Claude 的 `chat.ready`。
  3. 对 agent 的进程组发 SIGTERM，最多等 5 秒，等 `__spawn exited` 出现；不行就 SIGHUP；还不行就 `stop_timeout`，什么都不发。
  4. 再核对两次 shell 在前台、没有子进程，续接行过 `sh -n`，先发 `C-u`，再打这一行。这是 ADR-0006、0016 原有的启动路径：打进停在提示符的 shell，不是打进对话框。

  会话已经没了就新建，`delivery: resumed`。新增通道 A 的 `agent.send`，通道 B 的 `agent.relaunch`，先改 protocol.md。
- **生命周期**：会话跨轮保持，ADR-0019 的关标签只在会话结束时触发。`close` 结束会话，记录还在，24 小时内仍可以 `send`。续接已经不会换模型，所以 ADR-0018 的自动关闭（例如 60 分钟，开着的标签除外）可以放心推荐。
- **压缩之后**：摘要里留下名字就够了。`show` 列出名字、轮次、结论，`await --timeout 0` 取出所有未读结果。

### 中途打断

- `stop <名字>` 打断当前一轮，会话和对话都保留。改方向是 `stop` 加 `send`（`send` 最多等 20 秒，让打断落定）；收尾是 `stop` 加 `send "到此为止，报告你手上有什么"`。这些都是组合，不加新动词，也不做暂停。
- 机制：helper 在本机经 tmux 执行，和 `close` 一样，沙箱里退出码 3。按什么键、发什么信号、怎么确认打断生效，是每个 kind 的"打断"能力；没声明这项能力的 kind，`stop` 返回 `unsupported`，不去猜。
  - **tui**：同时满足三条才对窗格发且只发一次能力表里的键：委派的 fold 状态是 agent 自己的 hook 报告的 `running`；agent 是窗格的前台进程组；窗格不在 copy-mode。Claude 和 Codex 填的都是 Esc，只有在一次实测证明这个键在该 harness 的任何对话框上都不会批准之后，才可以填进表里（S-stop）。确认方式也在表里：Codex 等 `Interrupt` hook，Claude 等记录里的打断行。
  - **exec**：对窗格的前台进程组发 SIGINT。结果怎么读也在表里：`claude -p` 给出 JSON 的 aborted，读作 `interrupted`；`codex exec` 以 1 退出，读作 `crashed`，回执写明"codex exec 分不清打断和失败"。
- 拒绝的情况：
  - `waiting`：对话框开着。退出码 5 加 `needs_user`，让父 agent 去告诉用户。Esc 会取消属于用户的对话框，在 Codex 的审批框上还等于拒绝并打断整个回合。
  - `starting` 或 `no_signal`：在 Claude 的目录信任框上 Esc 等于退出。
  - 空闲或已结束：什么都不做，只打印状态。对空闲的 Claude 连按两次 Esc 会打开回退菜单。
  - agent 不在前台。
- 回执写明：Esc 不会结束它已经启动的工具进程，Codex 的 `exec_command` 和 Claude 的后台 Bash 都会继续跑。
- `send`、`stop`、`close` 都检查调用方是不是这个委派的父会话。现在的 `close` 没有这项检查，要补上。用户自己在窗格里怎么操作都可以。

### 隔离

- 默认在调用方自己的工作树里，用户现在就是这么用的：并行的委派各改各的文件，互不重叠。`writes` 加上事实，让重叠看得见；共用树里的改动可能是任何人做的，信封写 `shared: true`。卡片照旧在别的会话也在用同一个 worktree 时警告（`agent.checkCwd`）。
- 要隔离就由父 agent 自己 `git worktree add`，再把 `cwd:` 指过去。helper 的 git 保持只读（ADR-0016 的选择）。
- 以后若要 helper 建 worktree，另写 ADR。方向：用分离的快照 ref 带上父 agent 未提交的改动，不在用户的分支命名空间里建分支；回收前确认工作已经被接收，不销毁没合并的改动。

### 用户看得见什么

- 委派的标签和总览显示名字和轮次，状态按结论显示。子 agent 的声明要标明是自称的。只有 `needs_user` 用窑红（DESIGN §5），ADR-0017 的"已回复不叫已完成"照旧。
- 父会话那一行在有未读结果、又没有等待进程时显示标记。
- 具体外观按 DESIGN.md 另行设计，由主会话完成。

### 扩展：核心不认 kind

用户现在只用 Claude Code 和 Codex，只用 Claude Code 当协调者，可是 ADR-0009 已经接了 pi，PROGRESS 还排着 omp、opencode 等。所以实现分两层：

- **核心**：简报语法、STATUS 解析、结论推导、信封类型、事实（git）、验收命令、认领和租约、幂等键、续接和重启的流程。它只和轮次目录里的文件、能力表里的取值打交道，代码里不出现 kind 常量，不写 `switch kind`。放进单独的包，archtest 加一条规则：这个包不引用任何 kind 常量，也不引用 helper 的 `agent_<kind>.go`（`TestDelegationCoreKindAgnostic`）。
- **适配**：每个 harness 在 ADR-0009 的表里填一行。本 ADR 只新增三项能力，其余沿用已有的：

| 能力 | 所在的表 | Claude Code | Codex | 没声明时 |
|---|---|---|---|---|
| 启动、续接命令 | `view.AgentInfo` 模板（ADR-0018，已有） | 有 | 有 | 不能派发（已有） |
| 回合信号、最终回复、会话 id | helper 的 `agent_<kind>.go`（ADR-0009，已有） | hook | hook | `no_signal`（已有） |
| 需要人处理的信号 | 同上（已有） | `PermissionRequest`（ADR-0023） | `PreToolUse`（ADR-0017） | 只剩 60 秒无信号 |
| exec 的结果怎么读 | helper 的 `resultReader`（ADR-0016，已有） | JSON | `-o` 文件和退出码 | 不能用 exec |
| **禁用提问工具**（新） | `view.AgentInfo` 模板 | `--disallowedTools AskUserQuestion` | 空 | 只靠尾段的文字 |
| **打断**（新）：tui 的键和确认方式，exec 的信号和结果读法 | `proto.Agents` | Esc，等记录里的打断行；SIGINT | Esc，等 `Interrupt` hook；SIGINT | `stop` 返回 `unsupported` |
| **当协调者时的等待方式**（新） | `proto.Agents` | `background` | `poll` | `poll` |

规则：

- 一致性测试要求每个支持派发的 kind 对每项能力都写明取值，"不支持"也要写出来，漏填就失败（`TestAgentDelegationCapabilities`）。接新的子 agent 照 AGENTS.md"新的 agent"的顺序填表。
- 协调者只要能跑 shell 命令就能用这套委派，默认 `poll`。要改成 `background` 或别的推送，先像 S7 那样实测它的唤醒，再改表。
- 没声明、不认识的 kind 一律落到最保守的取值：不能打断、`poll`、不禁用提问工具。永远不会因为没声明就退到更危险的做法，比如往 TUI 里打字。
- 打断的键只有实测证明它在该 harness 的任何对话框上都批准不了，才能填进表里。
- reference skill 不写 harness 的名字，只写"能在后台运行就放进后台，否则照 `next:` 行做"。具体怎么等由 CLI 按能力表决定，写在 `next:` 行里。

### 不变量和既有 ADR

不放宽任何不变量：

1. 新的 facts、relaunch 代码用 `path`，相关包加进 `TestServerPathImports`。
2. 顺序是 protocol.md → proto → 两端。新增：
   - 方法：§5.5 `agent.send`、§6.12 `agent.relaunch`；
   - 文件：`base.json`、`end.json`、`checks.json`、`announced`、`needs_user`（落地时加的，记下已经为哪次阻塞返回过）；租约 flock 的是这一轮的 `meta.json`，只读打开就行，沙箱里也能做；
   - meta 字段：`name`、`round`、`prev`、`presetFp`、`model`、`effort`、`writes`、`checks`、`msgKey`；
   - `agent.spawn` 的子项加可选的 `round`、`prev`、`msgKey`、`writes`、`checks`，结果加调用方的等待方式和每条的 `presetFp`、`model`、`effort`；`agent.launch` 加同样的字段和 `replace`（阶段 1 的续接先关掉上一轮的会话）；以后 `agent.send` 的结果也带等待方式；
   - `proto.Agents` 加打断、等待方式两项能力，`view.AgentInfo` 加禁用提问工具一项；
   - §7.7 的 CLI。

   都是新方法和可选字段，不升版本。
3. 简报和续接正文只存在 0600 文件和卡片里。活动日志只记名字、轮次、长度和 sha256 前缀。facts 只有路径和数字，不含内容。摘要清洗后不进日志。
4. 续接走权限分级，没有 `auto` 例外；`stop` 和 `close` 只作用于服务器进程，不动焦点和布局；原地重启保持会话、标签和布局。新增守护：`TestSendLevelsAndFloors`（chana）、`TestSendDoesNotTakeOverTheKeyboard`、`TestRelaunchKeepsLayout`（app）。
5. 不涉及。
6. hook 一律不改：不用 `additionalContext`、Stop `decision:block`、`asyncRewake`。将来谁想走 hook，单独开一个 hook 条目、另写 ADR。
7. git 只读，信号用 `/proc` 和系统调用，只用标准库。没有 git 时事实缺省并写明原因。
8. 终端侧的续接和重启处理放进 goroutine，结果经 `Window.Update` 回到主线程。
9. 新标签只用主题 token。

采纳后要改状态的 ADR：

- ADR-0016："第一版不做 send""续接前先 close""调用规则归用户的 skill"（reference skill 随退出码一起重写）。
- ADR-0017：总览的状态改按结论显示。
- ADR-0018：预设的指纹，模板加禁用提问工具一项。
- ADR-0009：三张表各加本 ADR 的能力项，"新的 agent"的顺序里多填这几格。
- ADR-0011：放行表的收录标准补一句"会在子 agent 写过的树上执行命令的子命令永不进表"，`await`、`show`、`delegate`、`send`、`stop`、`close` 都不进。

### 分阶段

| 阶段 | 内容 | 前提 | 验证到第几级 |
|---|---|---|---|
| 0 | 不写代码：用现有功能重写 reference skill（约 40 行）；长期规则搬进 `impl`、`audit` 预设的 `system`；Claude 预设的 `args` 加 `--disallowedTools AskUserQuestion`；开自动关闭 | 无 | 用户的真实循环跑一遍 |
| 1 | 不认 kind 的核心包和 archtest 规则；三项能力进表；`delegate`、`send`（关掉再 `--resume`）、`await`、`show`；简报头部；STATUS 尾段；facts；check；认领和租约；新的退出码；`--help`；`close`、`send` 的父会话检查 | W1、W2 定稿 skill 之前过；F1、G1 定下默认值之前过 | 1–3 级，再用用户的 `impl`、`audit` 跑一次第 5 级 |
| 2 | 原地重启：`agent.send`、`agent.relaunch` | R1、R2 | 再加第 4 级，验卡片、布局不动、不抢焦点 |
| 3 | `stop` | S-stop；用户开始在实际中打断 | 3–5 级 |
| 以后 | 各自要 spike 和新 ADR：helper 建 worktree；别的 harness 当协调者时的推送；R2 显示 Claude 缓存损失大时的空闲投递；自动催报告；给运行中的委派排队；回合中途的 steer；hook 通道；有沙箱、强制范围的 worker 预设 | 有实际需求 | — |

**spike**：

- **W1**：后台任务的唤醒和输入框里的草稿。Claude 2.1.319 以上、bypass 模式、在 Phroura 的 tmux 窗格里；假委派 30 秒后结束；结束回合后打半句话不按回车。通过：5/5 草稿没被提交也没被改，通知作为单独的回合处理。不通过：改用前台 `await --timeout 540` 循环。
- **W2**：后台等待进程能活多久。等 60 分钟，中途手动 `/compact` 一次、自动压缩一次。通过：3/3 唤醒到达、内容完整。不通过：skill 写明压缩后重新 `await`，父会话行的标记兜底。
- **F1**：真实预设能不能守 STATUS 约定。20 次派发：8 次 `impl`、7 次 `audit`、5 次 Claude。通过：至少 19/20 解析出 STATUS 和摘要；脚本化地需要范围外文件的情况下，5/5 以 `STATUS: question` 结束、不开对话框。2026-11-08 用户决定不单独做：两个模型都够强，第 5 级的真实循环里 `impl`、`audit` 各一轮顺带核对 STATUS 和摘要。
- **G1**：facts 在本仓库、4 核机器上准不准、贵不贵。30 个脚本化场景：修改、新增、删除、改名、启动前已脏、协调者同时改、子 agent 提交、忽略的文件、2000 路径上限。通过：30/30 和 `git status`、`rev-list` 一致；50 个脏文件时 base 加 end 的 p95 ≤ 1.5 秒。不通过：facts 改成 `status <名字>` 时再算，标 `late`。
- **R1**：原地重启。空闲的 Codex（直接跑和经用户的包装脚本）和空闲的 Claude TUI，对前台进程组发 SIGTERM。每种 10/10 才算通过：
  - agent 2 秒内退出，5 秒后旧进程（包装脚本、MCP 服务器）都不在了；
  - shell 可用：没有备用屏残留，`stty -a` 正常；
  - `__spawn exited` 跑了；
  - 续接的 TUI 2 秒内提交消息，会话 id 相同，记得第 1 轮的事实，记录里的 model 和 effort 和预设一致。

  不通过：保留阶段 1 的关掉再开。
- **R2**：重启和直接打字的成本对比。约 6 万 token 的对话，回合结束 3 分钟内追加；比较重启后第一次请求的缓存命中和直接在 TUI 里打字时的差别。通过：Codex 相差 10% 以内。Claude 只记录，损失超过 50% 就把"空闲投递"列入以后。
- **S-stop**：`tmux send-keys -t <pane> Escape`，有和没有 attach 的客户端，长工具运行中。通过：
  - Codex 的 `Interrupt` hook 1 秒内到达，20/20；
  - Claude 记录里 1 秒内出现打断，20/20；
  - 权限框开着时 `stop` 拒绝，10/10；
  - 所有轮次里批准次数为 0，标记文件从未写出。

## 用户的决定（2026-11-08）

用户按推荐定下了全部待决事项，补充了两条事实：预设全部是 `auto` 加 yolo；现在只用 Claude Code 和 Codex，协调者只用 Claude Code，但实现要对扩展开放（见"扩展"）。

1. **验收命令由 Phroura 以父 agent 的身份重跑。** 结论能从"自称完成"升到"验收通过"。代价是 4 核机器上多跑一遍。
2. **委派卡在人工对话框上 60 秒后，唤醒父 agent 一次。** 父 agent 在用户正看着的协调者窗格里说明是哪个窗格，也可以先去做别的。
3. **续接原地重启。** 接受丢掉会话内的授权和 MCP 的热状态。Claude 的提示缓存损失等 R2 的数字，超过 50% 再把空闲投递列入以后。
4. **续接的级别跟随预设，另加两条只会往上抬的下限。** 用户的预设都是 `auto`，所以平常续接不出卡片，只在用户刚在那个窗格里输入过、或目录不在父会话仓库里时出卡片。
5. **协调者暂时只用 Claude Code。** 不为 Codex 当协调者做专门的推送，`poll` 作为所有其余 harness 的通用退路保留，等待方式写成能力。
6. **写到 `writes` 以外只标出来，不算失败。**
7. **不为 hook 通道放宽不变量 6。** 将来需要时另写 ADR，单独一个 hook 条目。
8. **worker 都是 yolo。** 所以范围和只读都只能事后发现，事实就是唯一的检查。有沙箱、强制范围的 worker 预设列入以后，不在这次范围内。

## 后果

**好处**

- 父 agent 写结果、读结果：简报三层，规格每份少 1.5–3 KB 样板；结论由运行时推出；skill 从 8.5 KB 降到约 1.5 KB；胶水脚本和例外表可以删掉。
- Orca 里的几处摩擦都有了对应：id 不再变；唤醒不和草稿合并；续接不会静默换模型；目录跟着协调者走；复核有现成的增量；"只读复核真的只读了吗"有事实回答。
- 不放宽任何不变量，不改 hook。阶段 1 只用验证过的机制，风险最大的原地重启有现成的退路。
- 核心不认 kind：接新的 harness 当子 agent 或协调者只填能力表，没填的格子落到最保守的取值。

**代价**

- 能力表多了三格，每接一个 harness 都要填。
- 新增 `delegate`、`send`、`await`、`status` 四个动词，和底层的 `spawn`、`join` 并存，文档要说清哪个给谁用。
- 共用工作树里事实的归属不准，只能当作标记，不能当作判决。
- 阶段 1 的续接要换窗格，直到 R1 通过。
- check 在协调者那边多跑一遍测试；没有后台唤醒的协调者每次等待都要花模型回合。
- 子 agent 不守 STATUS 约定时只有 `no_report`，第一版不催。

## 考虑过的其他方案

- **agent 驱动的空闲时粘贴加回车**：空闲门看不见 agent 自己开始的回合、Stop-block 续上的回合，也看不见 hook 延迟里刚开始的回合；S11 的 6/17 说明一旦看错就会批准对话框；现有的机制也只认 Claude。等 R2 证明重启太贵、再加上输入框为空的检查，才重新考虑。
- **gate hook**（`asyncRewake`、Stop `decision:block`、`additionalContext` 中途转向、压缩后注入名册）：要放宽不变量 6；Codex 的 Stop 续接留在同一回合，会让 fold 读成空闲；改 Codex 的 hook 要在两个 `CODEX_HOME` 里重新批准。
- **Claude 的 mods 和跨会话收件箱**：只有 Claude 有；托管设置能关掉；bypass 模式的接收方会把非后代会话的消息扣 5 分钟；帧格式不公开。
- **Codex app-server 的 `--remote` 通道**（`turn/steer`、`turn/interrupt`）：传输层不承诺稳定；hook 跑在 server 的环境里；控制端绝不能回应 server 的请求，回一个错误就等于拒绝审批。
- **`codex queue`**：对已死的线程也以 0 退出，过时的行会在之后某次 resume 时自动投递，`-c` 和 `--profile` 还会冲突。真要用，关闭时必须清掉它的行。
- **子 agent 那边的 `phroura report`、`ask` 命令**（Orca 的 worker_done）：子 agent 的沙箱多半挡住 socket，`exec` 模式也用不了。改为解析最终回复的第一行。
- **默认给写代码的委派建 worktree，回来再 land**（t3code、Orca 的 new-child）：用户的实际用法里 0 次，而且要 helper 写 git，另写 ADR。
- **任务 DAG 和决策门**（Orca）：用户 0 次使用。
- **服务器上存一份冻结的启动配方**：同一用户的子 agent 能改写它，serve 再照着执行，就成了绕过卡片的路。
- **预设变了就拒绝续接**：用户改预设是有意的，照当前预设执行并逐项写明变化，既不静默也不卡住。
- **给运行中的委派排队**：没有需求，追加都发生在审阅之后；排队还要处理"回合结束时还在不在"的过时问题。
- **把 `spawn` 改成这套语义**：会打破现有的退出码和输出约定；新动词也更直接地表达"委派一个结果"。
- **十种状态的消息账本和 TTL**：对每周几十次的量是过度设计；租约加 O_EXCL 认领已经够防重复和丢失。
