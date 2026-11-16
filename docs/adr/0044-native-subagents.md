# ADR-0044 Claude Code 原生的子代理和工作流：保留，只读地显示在 Chat 里，状态取自它自己的文件

- 状态：已采纳，四步都已实现（依据是 spike S21 和取自它的夹具，验证到第 4 级：Windows 真机上的场景 `TestChatAgents` 把夹具放到真实服务器，用替身进程发 hook，走的是真实的 helper、tmux 和 SSH；S21 没跑的几项见 `docs/PROGRESS.md`，第 5 级真实 Claude Code 的端到端还没看）。实现时定下的细节以 `docs/protocol.md` 和 `docs/DESIGN.md` 为准，和下文不一样的有三处：子代理的行和工作流的卡片不挤在 `Agent`、`Workflow` 那一行里，而是放在段的标题下面（过程收起时在回合那一行下面），位置同读到的图片（DESIGN §9.20）；点开代理的记录时对话的订阅不断，顶上的状态靠它；`session.status` 的 `background` 数的是 `subagents`、`workflows`、`other`，没有单列 shell，S21 没见过它的 `type`（protocol §5.5）。第 2 条的"不加设置项"已被 ADR-0060 取代
- 日期：2026-11-12

## 背景

Claude Code 自己有两种子代理，都不经过 Phroura：

1. **直接分派的**：模型调 `Agent` 工具，子代理在同一个进程里跑，TUI 底栏多出一行，用户按 ← 可以切过去看。
2. **动态工作流里的**：模型调 `Workflow` 工具交一段脚本，脚本分阶段起一批代理，底栏只有一行进度。

在 Phroura 里它们现在几乎看不见。Chat 把 `Agent` 调用画成一行普通的工具调用，`Workflow` 也是；过程、各自在跑还是结束了，都要切回终端看 TUI 的底栏。父回合 `Stop` 之后左栏显示空闲，其实后台还有代理在跑。

要定两件事：这两种代理显示到什么程度；第一种要不要干脆禁用，让 agent 只能经 `phroura delegate` 委派。

**实测**（`spikes/21-claude-subagents/README.md`，Claude Code 2.1.322）：

- 两种代理各有自己的记录文件，格式和主对话相同，行在产生后 0.2 秒内落盘。旁边的 `meta.json` 给出类型、描述、模型、所属的那次工具调用（`toolUseId`）、父代理（`parentAgentId`）。
- 这个版本里直接分派的子代理一律在后台跑，`Agent` 的工具结果立刻回来，父回合可以先结束；代理结束时客户端自己提交一条 `<task-notification>` 开新回合。
- 工作流有一份实时追加的 `journal.jsonl`（每个代理的开始、结果、失败，带 label 和阶段），结束时才写一份汇总（状态、阶段表、每个代理的 token 和工具次数）。
- 每一种结束方式都能从文件分辨：正常、API 出错、用户停掉、脚本抛错、工作流被停。hook 分辨不全：API 出错发的是 `StopFailure`，用户停掉和工作流被停什么都不发。
- 子代理自己的 `PostToolUse`、`PermissionRequest`、`StopFailure` 都带 `agent_id`，其余字段是父会话的。Claude 的 `ParseHook` 现在不读 `agent_id`。
- `Stop` 的 `background_tasks` 列着还在跑的子代理和工作流；每个后台任务结束都会带来新的回合和新的 `Stop`，所以空闲时最近一个 `Stop` 的列表总是当前的。

## 决定

### 1. 保留原生子代理，Phroura 不禁用它

不往 Claude 的 settings 写 `permissions.deny`，不在 skill 里要求 agent 只用 `phroura delegate`。两种委派各管各的：原生的在进程内，便宜，适合几十秒的搜索和隔离上下文；`phroura delegate` 起的是用户看得见、能接着对话的完整会话，占一个 PTY 名额，要过卡片。

### 2. 只读地显示，都在 Chat 里

- **`Agent` 那一行**显示描述、类型、模型和状态，嵌套的缩在父代理下面。
- **`Workflow` 那一行**变成一张卡片：名字、摘要、状态；按阶段列出代理（label、模型、状态）和"完成 N / 已开始 M"。运行中只列已经开始的阶段，结束后用汇总里的阶段表和合计。不画百分比：代理总数由脚本在运行时决定。
- **点开一个代理**，Chat 的列表原地换成它的记录，用现有的渲染（回合、段、工具、Markdown），顶上一条返回主对话的路径，没有输入框。这是用户的点击，不是 agent 的动作。
- **左栏的会话行**：`Stop` 之后后台还有任务时，在状态旁边写"后台 N"。

不做的：给子代理发消息、单独停掉某一个、把子代理做成标签或窗格组成员（它们没有 tmux session，和 `phroura spawn` 的子 agent 不是一类）、子代理结束时单独通知（父会话随后的回合结束照常通知）。终端视图不加东西，TUI 自己有底栏。

不加设置项。用色不用窑红：子代理在跑不需要用户处理；它要批准时会话本身已经是 `waiting`。

### 3. 状态只取自文件，按当前内容判断

serve 读，不加 hook，不改用户的任何设置。

**直接分派的子代理**（`<会话>/subagents/agent-<id>.meta.json` 和同名的 `.jsonl`）：

| 文件里有什么 | 显示 |
|---|---|
| `stoppedByUser` | 已停止 |
| `finished`，记录最后一条 assistant 消息是 API 错误 | 出错 |
| `finished` | 已结束 |
| 都没有，对话的 Claude 进程还在 | 运行中 |
| 都没有，进程不在了 | 已中断 |

`finished` 会消失再出现（嵌套的内层结束后外层被唤醒再跑一轮），所以每次按当前内容判断，不记"曾经结束过"。"已结束"不叫"已完成"，和 ADR-0017 一样只说信号能确定的事。

**工作流**（`<会话>/subagents/workflows/<runId>/journal.jsonl`，结束时的 `<会话>/workflows/<runId>.json`）：

- 没有汇总文件：运行中（进程不在了就是已中断）。代理有 `result` 是已结束，有 `failed` 是出错，都没有是运行中。
- 有汇总文件：按它的 `status` 显示已结束、失败、已停止，失败时带 `error` 的第一行。这时还没有 `result` 和 `failed` 的代理是已停止。一个代理出错不等于工作流失败。

**和 Chat 的行对上**：子代理按 `meta.json` 的 `toolUseId`，工作流按 `Workflow` 工具结果里的 `runId`。对不上的（记录被压缩掉了、格式变了）不显示，那一行保持现在的样子。

不解析工作流的脚本。工作流代理的记录开头两条 harness 加的包装不显示，只显示缩进的任务文字。

### 4. 协议

精确的字段和示例在实现时先写进 `docs/protocol.md`，这里只定形状。都是新增的可选字段，不升版本。

- **`chat.rows` 加 `agents`**：这个对话的子代理和工作流的快照，和 `meta`、`model`、`context` 一样，变了才带，带的是完整的当前值。项里是 id、所属的工具调用、父代理、类型、label、模型、状态；工作流另有名字、摘要、阶段和合计。条数和每个文本字段的长度都有上限，超出的丢最旧的。
- **`chat.subscribe` 的 `path`** 多认两种布局：`<会话>/subagents/agent-<id>.jsonl` 和 `<会话>/subagents/workflows/<runId>/agent-<id>.jsonl`，`<id>`、`<runId>` 按固定的字符集校验，其余的检查（当前用户的常规文件、不跟符号链接）不变。这种订阅解析时不跳过 `isSidechain` 的行，不带 `agents`。
- **`session.status` 加 `background`**：Claude 的 `Stop` 带上 `background_tasks` 里子代理、工作流、shell 各有几个。终端只用来画左栏的"后台 N"，不改状态，不发通知。

读文件的一方按 ADR-0009 加一个 helper 的能力接口，Claude 实现；核心不认 kind。Codex 的子代理以后另写适配器，不在这份 ADR 里。

### 5. Claude 的 hook 丢掉子代理的事件

带 `agent_id` 的事件除 `PermissionRequest` 外都不报，和 Codex 的适配器同一条规则（protocol 附录）。现在子代理的 `StopFailure` 会把父会话报成 `idle` 加 `turnEnd`，父回合还在跑时用户会收到一次不该有的"回合结束"；子代理的 `PostToolUse` 会在父回合 `Stop` 之后把会话报回 `running`。这一条不依赖上面几条，先做。

### 6. 顺序

1. hook 的修正（第 5 条）。
2. `agents` 快照和 Chat 里的两种行。
3. 点开代理的只读记录。
4. 左栏的"后台 N"。

每一步之前先在 `docs/DESIGN.md` 写清楚那一处的样子，导出截图看过。

## 后果

- 依赖的文件都不是 Claude Code 的公开接口，会随版本变。读它们的代码只在 Claude 的适配器里，一个文件解析失败只丢这一个代理；全都读不懂时 Chat 退回现在的样子。夹具用 S21 的运行结果和真实记录的脱敏片段。
- serve 给每个显示着的 Chat 多看一个目录：一次列目录、若干个几百字节的 `meta.json`、journal 的增量。只在有订阅时做，读取有界，不在主线程。
- 代理的 label、描述、结果都是模型写的，和记录里别的文字一样按不可信文本清洗后显示，不进日志。
- "后台 N"只在 `Stop` 时更新。两个 `Stop` 之间会话是 `running`，不显示它。
- 不变量 4 不受影响：这里没有新的 agent 动作，只有用户点击打开的只读视图。
- 没有 hook 的 Claude 会话（用户没装）也能看到子代理，因为数据来自文件；只是没有"后台 N"。

## 考虑过的其他方案

- **禁用 `Agent` 工具，只留 `phroura delegate`**：看得见、可控，但一次 30 秒的搜索也要开一个 tmux session、占一个 `MaxSessions` 名额、过一张卡片；Explore、Plan、在子代理里跑的 skill、`/code-review` 都依赖它；还要改用户的 Claude 配置，ADR-0018 的总开关特意不写服务器。想禁用的理由是看不见，而看不见可以解决。
- **订阅 `SubagentStart`、`SubagentStop`**：要往用户的 settings 再加两个事件；三种结束方式不发 `SubagentStop`，数开始和结束的差会一直多出来；终端重连后状态要重放。文件随时能重新读出完整的状态。
- **包一层 `subagentStatusLine`**（像 ADR-0037 包 `statusLine`）：输入里有现成的任务列表和 token 数，但约 5 秒才调一次，工作流期间不调，还要再改一项用户的设置。
- **把子代理做成标签或窗格组成员**：它们没有 PTY 和 tmux session，做出来是另一种东西却长得一样；工作流一次十几个，标签条装不下。
- **驱动 TUI 的底栏**（发方向键切到某个代理、给它发消息）：没有稳定的接口，界面一改就错，发错键会打到主对话里。
- **解析工作流脚本拿完整的阶段表**：`meta` 是纯字面量，但它是 JavaScript，要么带一个解析器，要么写一个容易错的。运行中少看到几个还没开始的阶段，代价小得多。
