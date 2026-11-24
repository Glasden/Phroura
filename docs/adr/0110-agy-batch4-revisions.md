# ADR-0110 agy 第四批的修订：子代理按结果行对应、状态看进程启动时刻、工作流按任务日志整份读、swarm 和留言板、子代理等批准读屏

- 状态：已采纳
- 日期：2026-11-24

## 背景

ADR-0090 第四批要接 agy 的原生子代理、工作流、产物卡片和两类链接。S33 对子代理和工作流各只看过一个样本，动手前做了 S38（`spikes/38-agy-subagents/`，agy 1.5.16）。S38 把完成、失败、被停、被取消、退出 agy、续上、`/rewind` 都跑了一遍，有几处和 ADR-0090 第 5 条的写法对不上：

1. **`spawnStepIndex` 会撞。** 同一回合并行派出的子代理共用这一批最后一个结果行的下标：两个、三个都试过，swarm 一次加三个成员也一样。照"`toolId` 取 `s` 加 `spawnStepIndex`"，几个子代理会挂到同一次调用上。
2. **状态判错两处。** `subagents/*.json` 的 `state` 不是恒为 `ALIVE`，被停掉的会变成 `SUBAGENT_STATE_KILLED`。退出 agy 时子代理一起停下，`agy -r` 续上后不会自己恢复，可这时 agy 进程又在了，照"主会话进程在就是 `running`"会一直显示运行中。
3. **`/rewind` 会立刻删掉被回退的子代理 json**，记录要等下一条用户消息才裁（ADR-0106），这中间两边对不上。
4. **工作流的日志不是只追加的。** `task-N.log` 在运行中整份重写，代理那一行从 `running (<uuid>)` 原地改成 `done`、`error`；后台跑的普通命令也写 `task-N.log`；在 `WaitMsBeforeAsync` 之内同步结束的工作流根本不建它。取消和真失败在日志里是同一句 error，只有父记录里的通知分得开；退出 agy 时通知要等续上、发下一条消息时才补写。
5. **工作流代理会混进会话列表。** 它们的记录首行和用户开的对话一样是 `USER_EXPLICIT` 的 `USER_INPUT`，`sessions.list` 现在就会把每个工作流代理列成一个会话。agy 自己靠 `conversation_summaries.db` 藏起来，我们不读 SQLite（ADR-0061）。
6. **子代理等批准时，hook、状态栏、现在的读屏都看不到。** 父代理报 `idle`，输入框照常能用；只有输入框上方多出一块 `┃ self needs approval for Bash … ctrl+k approve · alt+j manage`，托盘那行写 `Blocked · Bash`。等了 80 秒没有超时，没人看就一直卡着。

S38 也跑了 swarm（1.5.5 起的预览功能：`/swarm` 让当前对话当协调者，worker 在一块公共留言板上协作）。落盘很规整：`brain/<协调者>/.system_generated/swarm/` 下有名册 `members.json`、只追加的 `board.jsonl`、`plan.json` 和 `swarm.json`；成员同时是协调者的子代理。agy 自带的 swarm 侧栏（`builtin/plugins/swarm/sidecars/swarm_board`）只读这些文件，不能发帖，用户要对 swarm 说话就是对协调者说。

用户定了两件事：swarm 要做，留言板一起做；子代理等批准要读屏。

## 决定

### 1. 子代理按自己的结果行对应

每个 `invoke_subagent` 调用的结果行（`GENERIC`）正文里有 `"conversationId": "<child>"`，这个子代理的 `toolId` 就是 `s` 加这个结果行的 `step_index`。现有的行映射给每个调用的 `toolId` 也是这么算的（`agent_agy_chat.go`），所以卡片直接对得上 `toolUse` 行。结果行找不到（被压缩、还没写）时，取子代理收到的第一条消息 `brain/<child>/.system_generated/messages/<id>.json` 里的 `sourceMetadata.tool.stepIndex`；两处都没有就不带 `toolId`，只出现在面板里。`spawnStepIndex` 不再使用。

列表以父对话的 `subagents/` 目录为准：json 被 `/rewind` 删掉，这一项就没了，不等记录裁剪。嵌套的照 ADR-0090，由子对话自己的 `subagents/` 给出 `parent`。

### 2. 子代理的状态

按顺序取第一条成立的，取代 ADR-0090 第 5 条的状态规则：

1. json 的 `state` 是 `SUBAGENT_STATE_KILLED`：`stopped`。
2. 子记录最后一步是 `ERROR_MESSAGE`：`failed`。
3. 最后一步是不带 `tool_calls` 的 `PLANNER_RESPONSE`：`done`。
4. 有一个 agy 进程持有最外层父对话的 presence 文件，并且子记录最后一行的 `created_at` 不早于这个进程启动时刻所在的那一秒：`running`。
5. 其余：`interrupted`。

子代理和父代理跑在同一个进程里，进程启动以后没写过一行的子代理就不可能在跑。`created_at` 只精确到秒，所以按秒比较，宁可在进程刚启动的那一秒里多报一次 `running`。被 `send_message` 或 swarm 的帖子重新唤醒的子代理会在原记录里续写，按新行重新落到第 4 条。`startedAt`、`endedAt` 取子记录首尾行的 `created_at`，`endedAt` 只在 `done`、`failed`、`stopped` 时有。状态栏的 `subagents` 不用：被停的、被打断的它都报 `completed`。

Chat 里按 Esc（`chat.interrupt`）只打断父代理自己的回合，子代理照跑，回信时还会唤醒父代理。面板和卡片照实显示运行中，不替它改成已中断。

### 3. 工作流

工作流只来自父记录里的 `run_workflow` 调用。`run` 是这个调用的 `toolId`（`s` 加结果行的步骤号），名字取参数 `Description`。按结果行分三种：

- **同步完成**：结果行是 `DONE`，正文以 `Workflow "<描述>" completed.` 开头，日志和 `Output:` 段就在正文里，同 `steps/<N>/output.txt`。状态 `done`。
- **同步失败**：结果行是 `ERROR`，状态 `failed`，`error` 取正文第一行（`workflow execution failed (line N): …`）。
- **异步**：结果行是 `RUNNING`，正文 `… background task with task id: <父>/task-<M>`，并且永远停在 `RUNNING`。日志读 `tasks/task-<M>.log`。不在任何 `run_workflow` 结果行里的 `task-*.log` 是后台命令的，不读。

`task-<M>.log` 每次变了（大小、修改时间或 inode）就**整份重读**，不按偏移续读，上限 4 MiB，超过的当作读不到。行的读法照 ADR-0090：`- [phase] <名>` 是阶段；`- [agent:<type>] <Role>: <状态> (<uuid>)[: <结果>]` 是代理，状态 `running`、`running, turn N` 是 `running`，`done`、`done, turn N` 是 `done`，`error` 是 `failed`，代理的阶段是它前面最近的一条阶段行；其余的行是脚本自己 `log()` 的，不显示。

异步工作流怎么结束，看父记录里 `sender=<父>/task-<M>` 的那条通知：

| 通知 | 工作流 | 代理 |
|---|---|---|
| `… finished with result:` | `done` | 照日志 |
| `… failed with result:` | `failed`，`error` 取 traceback 的最后一行 | 照日志 |
| `… was canceled with result:` | `stopped` | 日志里写着 `the agent ended without calling finish` 的改成 `stopped` |
| `… failed with result:`，结果里有 `the agent's trajectory was not found` | `interrupted`（退出 agy 时在跑的工作流：代理行当时就改成这一句，通知要等续上后随下一条用户消息才写进记录） | 写着这一句的和还在 `running` 的改成 `interrupted` |
| 还没有通知 | 进程规则同第 2 条（日志的修改时间对进程启动时刻）：`running` 或 `interrupted` | `interrupted` 时同上一行 |

`file` 是 `steps/<N>/output.txt`，有这个文件时才带。结果卡的正文是 `Output:` 段，来自通知或 output.txt。

### 4. 工作流代理不列成会话

`sessions.list`、`sessions.search` 和左栏的历史不列首行 `USER_REQUEST` 以 `\n\nWhen you are done, call the finish tool with your result.` 结尾的 agy 对话：这是 agy 给工作流代理固定加的一句。按父对话日志里列出的 uuid 来排除更准，可那要每次扫遍所有对话的 `tasks/` 和 `steps/`（本机已有 1338 个 output.txt）。用户的第一条消息恰好以这一句结尾的可能可以忽略；即使误判，也只是这段对话不出现在恢复列表里，记录本身不受影响。agy 改了这句话时，工作流代理会重新出现在列表里，不会把用户的对话藏起来。

这一条修的是现在就有的问题，第四批里先做。

### 5. swarm

协调者的 `swarm/swarm.json` 存在、`backend` 是 `local` 时，这个对话有一个 swarm。别的 backend（成员分在几台机器上，目录里只有 `swarm.json`）不显示。`agents` 新增可选的 `swarms`，一个对话最多一项：

- `id` 取 `swarm.json` 的 `swarm_id`（就是协调者的对话 id）；`toolId` 是第一个 `action` 为 `add` 的 `swarm` 调用；`title` 取 `members.json` 的 `title`，没有就用 `plan.json` 的 `goal.title`；`goal` 取 `plan.json` 的 `goal.line`；`posts` 是留言板的条数；`last` 是最新一条（`seq`、`agent`、`time` 和正文的第一行）；`startedAt` 取 `swarm.json` 的 `created_at`，`endedAt` 取结束那条帖子的 `time`。
- `members`：名册里 `role` 不是 `coordinator` 的成员，按加入的先后排（`add` 结果行的顺序，对不上的排在后面）。每个成员有 `name`、`id`（`conversation_id`）、`role`（`worker`、`monitor`、`narrator` 等，照名册）、`model`、`state`，点开就是它的记录，同子代理。
- **成员的状态**照 agy 自己的规则（sidecar README 的 `board.StateOf`）：名册 `killed` 为真，或者 json 是 `KILLED`，是 `stopped`；记录最后一步是 `ERROR_MESSAGE` 是 `failed`；最近一轮停下了（以不带 `tool_calls` 的回复结束，或者以一批带 `swarm_wait` 的工具结果结束，并且 `swarm_wait` 自己的结果是 `DONE`）是新的状态 `idle`（待命，有人 @ 它就会醒）；否则按第 2 条第 4、5 步得 `running` 或 `interrupted`。`idle` 只用在 swarm 成员上。
- **swarm 的状态**，按顺序取第一条成立的：留言板最后一条是 `coordinator` 发的、以 `[done]` 开头，是 `done`（sidecar 也这样判）；持有协调者对话的 agy 进程不在，或者这个进程启动之后协调者的记录、成员的记录、名册和留言板都没再写过，是 `interrupted`；有成员是 `running`，或者协调者最近一轮还没停下（停下的判法同成员），是 `running`；其余是 `idle`。退出 agy 再续上后名册不会改，所以只能靠进程启动时刻判断，同第 2 条。
- `idle` 的 swarm 和成员排在面板的"运行中"那组、胶囊也算作运行中，但不转圈、不走秒：它们没结束，只是在等留言。
- 成员同时出现在协调者的 `subagents/` 里（`typeName` 是 `worker`）。按 `conversation_id` 从 `subagents` 里去掉，只列在 swarm 下面，同工作流的代理。

界面：

- **面板**：swarm 一行，图标 `messages-square`，名字是标题，说明"N 个成员 · N 条留言"，行尾状态同工作流（`idle` 写"待命"，`TextMuted`）。展开后先是成员，缩进一级，说明是角色和模型；最后一行是"留言板"。在跑的默认展开，结束的默认收起，同工作流。
- **Chat**：`toolId` 那个 `swarm` 调用的位置放一张 swarm 卡片，框同工作流卡片。头是图标、标题、目标和状态；下面列成员（名字、角色和模型、状态）；底部是最新一条留言（作者和第一行）和"N 条留言"，右边一个 ghost 的"查看留言板"。显示档位跟"子代理和工作流"走（ADR-0060），"一行"的动词同工作流"开始工作"。
- **胶囊**：多一类，图标 `messages-square`，一个 swarm 算一个。

### 6. 留言板

通道 B 新增 `swarm.subscribe`、`swarm.unsubscribe`、`swarm.history` 和事件 `swarm.posts`。参数同 `subagents.subscribe` 的 `agent`、`path`（协调者的主对话记录），只有 agy 支持，别的回 `unsupported`。

- 订阅后先发一条 `reset`，带最新的至多 300 条和更早还有多少条（`more`）；之后只发新追加的。一条帖子是 `seq`、`agent`、`time`、`text`，可选的 `kind`（任务简述是 `brief`）；`text` 最多 16 KiB，在 rune 边界截断并标 `truncated`。`swarm.history` 按 `before`（`seq`）往前取，一次至多 200 条。
- `board.jsonl` 按增量读，规则同 Claude 工作流的 journal（protocol §6.13）：没写完的最后一行等写完；文件变短、换了 inode 或者已读部分变了就从头读，再发一条 `reset`。
- **只读**：Phroura 不往留言板写。agy 自己的留言板也不能发帖，要对 swarm 说话，就在主对话里对协调者说。
- **界面**：点面板里的"留言板"或卡片的"查看留言板"，在子代理标签里替换列表打开，顶上一条返回，同代理的记录（§9.20）。一条帖子一块：作者（成员名，协调者另带一个小标签）和时间一行，下面是按 Markdown 显示的正文，字号同子代理的结果卡；新帖子来时跟到底，往上翻就停，规则同 Chat 的滚动。帖子里的 `@名字` 照原文显示，不做跳转。

### 7. 子代理等批准：读屏

tmux 快照对 agy 窗格本来就读屏判断状态（protocol §6.5）。在这一层加一条：光标在输入框里，输入框上沿上面紧挨着的一块行去掉行首空白后都以 `┃` 开头，其中第一行是 `┃ <type> needs approval for <Tool>`，最后一个非空行是 `┃ ctrl+k approve · alt+j manage` 时：

- `state` 报 `waiting`，`waiting` 报新值 `subagent`。左栏的"等你"和通知都照现有的 `waiting` 走；通知正文写"子代理在等你批准"。父代理同时在跑时也报 `waiting`：要你处理的优先。
- `PaneAgent` 新增可选的 `blocked`：每个在等批准的子代理一项，`type`、`role`、`tool`、`detail`。托盘里写着 `Blocked` 的行（`● Agent(<type>: <role>) · <型号>  Blocked · <Tool> · <用时>`）各给一项；托盘读不到时，用提示块本身给一项，只有 `type`、`tool` 和 `detail`（`┃ ● <Tool>(<detail>)` 括号里的内容，最多 256 字节）。都是屏幕上的不可信文本。
- `chat.send`、插话、`chat.ready` 把 `waiting: subagent` 当作它下面的输入框状态：空闲照常发，在跑就插话（ADR-0100）。`chat.prompt` 不把这块当作提示框（`open` 为 `false`）。
- **界面**：Chat 输入框上方一条提示："〈type · role〉等你批准 〈Tool〉"，下面一行等宽的 `detail`，右边一个 ghost 的"到终端里处理"，点了把这个组显示的成员切到终端。这是用户的点击，可以切换（不变量 4）。终端按 `(type, role)` 把 `blocked` 对到运行中的子代理、swarm 成员和工作流代理上（工作流代理在托盘里的写法 S38 没见过，对不上时算到它的工作流上）：对上的行写 `AccentDot` 加 `AccentInk` 的"等你批准 · 〈Tool〉"，胶囊写"N 个等你处理"；对不上的只算到会话上，面板顶上一行"有子代理在等你批准，到终端里处理"。
- **不代按 `ctrl+k`。** 这一批 Phroura 只显示和通知，批准仍在终端里做。

### 8. 产物和链接

ADR-0090 第 6 条照做，S38 证实了格式：`write_file` 的参数带 `ArtifactMetadata{RequestFeedback, Summary, UserFacing}`，旁边写 `<名>.md.metadata.json`；回复里有 `file://` 和 `conversation://<uuid>` 链接，agy 提到子代理时也常写 `conversation://`。`conversation://` 指向 swarm 成员、工作流代理的，同样在子代理标签里打开只读记录。

### 9. 协议

都是新增方法、可选字段和新的枚举值，不升协议版本（不变量 2）：

- §6.13 `agents`：agy 的 `subagents`、`workflows` 来源照第 1–3 条写；新增 `swarms`（上限 1 项，每项 `members` 至多 200 个）；`state` 加 `idle`，只在 swarm 成员上出现。
- §6.25 `subagents.subscribe`：agy 照样带 `agents`（现在只写了 Claude）。
- 新的 §6.38 `swarm.subscribe`、`swarm.unsubscribe`、`swarm.history`，事件 `swarm.posts`。没有对应的 CLI，agent 调不到。
- §6.5：agy 的读屏表加第 7 条那一行；`waiting` 加 `subagent`；`PaneAgent` 加 `blocked`。

## 后果

- 第四批的顺序：第 4 条（会话列表）先单独做，然后是子代理和工作流（第 1–3 条）、第 7 条（等批准）、swarm 和留言板（第 5、6 条）、产物和链接（第 8 条）。
- 手机已经读 `agents` 画子代理和工作流卡片，agy 的子代理和工作流跟着就有；`waiting: subagent` 走现有的等你和锁屏通知。swarm 卡片、留言板和 Chat 里的等批准提示这一批只做桌面，手机另排，记进 `docs/PROGRESS.md`。Dart 客户端忽略未知字段和值，不用先改。
- serve 对每个订阅了子代理快照的 agy 对话，多读 swarm 目录的几个文件、多做一次 presence 查找（持有对话的 agy 进程和它的启动时刻），每秒最多一次，按文件的身份和大小缓存，同现有的 `agents`。
- 读屏的规则多一种要随 agy 版本回归的格式：提示块、托盘行的写法都是 S38 在 1.5.16 上看到的。agy 改了样子时退回现在的行为：父代理报 `idle`，没有标记。
- 参考截图要加：带 swarm 的面板、留言板、swarm 卡片、Chat 上方的等批准提示、带"等你批准"的面板行和胶囊。
- DESIGN §9.11.9 和 §9.20 的"只有 Claude""agy 没有适配器"改掉，加 swarm 和留言板。

## 没有选的方案

- **`toolId` 照用 `spawnStepIndex`，撞了再按顺序分**：同一批的几个结果行和 json 之间没有顺序可依，只有结果行里的 `conversationId` 是确定的。
- **按状态栏的 `subagents` 判状态**：被停的、被打断的它都报 `completed`，而且只有父代理的进程在跑时才有。
- **按父对话的工作流日志排除会话**：最准，但要扫遍所有对话的 `tasks/` 和 `steps/`；第 4 条的后果是误判只会藏起一段几乎不可能存在的对话。
- **留言板放进 `agents` 快照**：快照每次都整份发，帖子一长、一多（worker 的总结常有几百字）就超过事件的大小；留言板只在用户打开时才要，单独订阅、按增量发。
- **在 Phroura 里往留言板发帖**：agy 自己的留言板也不能发帖，往 `board.jsonl` 直接写会绕过 agy 的唤醒和 @ 规则；对协调者说话已经能做到。
- **在 Chat 和手机里直接批准（代按 `ctrl+k`）**：离开电脑时最有用，但 S38 只见过一个子代理在等，没试过几个同时等时 `ctrl+k` 批的是哪一个，也没试过 `alt+j` 的管理面板能不能拒绝。按错就是替用户批准了别的命令。补一次实测之后另写 ADR。
- **等批准时不改 `state`，只加 `blocked`**：左栏的"等你"、通知、手机的锁屏提醒都要再接一遍，而这正是最需要它们的时候：子代理不会超时，没人看就一直卡着。
