# ADR-0052 Claude Code Mode 下的回合和卡片：叫醒算新回合，子代理跟着代码，委派按时间放

- 状态：已采纳（第 2 级：helper 的夹具取自 2.1.325 的真实记录，Chat 的放置有无窗口测试；第 4、5 级待验证）
- 日期：2026-11-14

## 背景

2026-11-14 起用户全局开着 Claude Code 的 Code Mode（2.1.325，实验功能）。模型写一段 JavaScript，由 Claude Code 执行，代码里调用工具；bypass 和 auto 模式下代码在后台跑，`REPL` 调用的结果只有 `(dispatched #N)`。提交 ebfe70a 让 Chat 读懂了这种记录（protocol §6.13 的 Code Mode），用了一天发现三处卡片和回合的回归，都出在记录的写法上，不是 helper 读错了：

1. **原生子代理看不见。** ADR-0044 按 `meta.json` 的 `toolUseId` 对上 Chat 里的 `Agent` 行。Code Mode 下这个 id 是代码里那次调用的 `repl_<UUID>`，而代码里的调用要到结束时才写进记录（`tool_use` 和 `tool_result` 一起写）。子代理跑着时记录里只有外层的 `REPL` 行，对不上就不显示。好在 `meta.json` 多了 `enclosingToolUseId`，就是外层 `REPL` 调用的 id。
2. **委派的卡片不出现。** ADR-0045 按回执里 `caller.task` 对上 `Bash` 结果的 `backgroundTaskId`。Code Mode 下每条 `$` 命令也有自己的任务（fd/1 照样是 `tasks/<id>.output`，回执照常写上），可是嵌套的 `Bash` 记录同样要到命令结束才写，结果里只有 `stdout`、`stderr`、`interrupted`、`isImage`、`noOutputExpected`，没有任务 id。整份记录里找不到它，环境变量里也没有外层调用的 id。精确的锚点不存在。
3. **委派回来不算新回合，变更卡片一直挂着。** 不开 Code Mode 时，后台任务结束会来一条 `<task-notification>` 用户消息，Chat 把它当作回合的开头。Code Mode 下 `phroura delegate` 由代码 await，结束时是代码的输出交给模型：模型空闲时 Claude Code 自己开一个回合（`turnPosition.turnIndex` 加一），记录里先是一条 `isMeta`、`turnOrigin: "system"`、内容为空的用户记录，再是一行 `poll_events` 附件。helper 不认它，Chat 就把之后的一切都算在用户上一条消息的回合里：变更卡片把几个回合改过的文件全列进来（实测 81 个文件），回合的用时、收起也都按一个回合算。

实测记录：会话 `6833de01`，一段代码同时起了三个 `tools.Agent` 和一次 `phroura delegate`。

## 决定

### 1. 叫醒是新回合

`type` 为 `user`、`isMeta` 为真、`turnOrigin` 为 `system` 的记录给一行 `notice: "wake"`，不带文字。终端把它当作回合的开头，同 `task` 提示；行本身是一行小字"后台有新的结果"，图标同后台任务。

模型正在工作时送到的事件只有那行附件，前面没有 meta 记录，不是新回合，也不产生行。`turnOrigin` 是别的值的 meta 记录（例如 2.1.322 见过的 `auto_continuation`）不算。

附件里的事件是给模型的文字（代码的日志、返回值），不解析、不显示：要看的是模型接下来说的话，代码的输出在终端里有。

### 2. 子代理跟着代码的调用

`agents.subagents` 的项加可选的 `scriptToolId`，取自 `meta.json` 的 `enclosingToolUseId`。终端：外层调用在已加载的行里时，子代理放在它所在的段下，嵌套的 `Agent` 行后来写进记录也不跟过去（它常常落在后面被叫醒的回合里，跟过去等于子代理在开始它的地方消失）；外层调用没加载时，照旧跟着自己的调用。嵌套行照常用 `toolId` 显示子代理的描述，结果卡照常按通知的 `toolId` 对上。

### 3. 委派按命令开始的时刻放

这是近似的，用户 2026-11-14 同意了。

- `caller` 加 `at`：CLI 开始运行的时刻（UTC，带小数秒），有 `conversation` 时才写。用开始的时刻，不用回执写下时的：要等卡片时那可能是几分钟以后。
- `delegations` 的每轮加 `calledAt`，条件同 `task`（回执的 `caller.conversation` 是这个对话）。
- 终端：没有一行结果的 `ref` 等于这一轮的 `task` 时，把这一轮放在记录里时间不晚于 `calledAt` 的最后一次 `toolUse` 处。放下以后和按 `task` 对上的一样：任务卡在那一段，结果卡没有对得上的通知（Code Mode 本来就没有）就接在任务卡下面。没有 `calledAt`、或者比已加载的行都早的，不放，不画。

**会放错的情形**：模型在同一条回复里发了好几个 `REPL`（后面的调用写进记录的时刻早于前面的代码开始跑）；命令是在代码返回以后的回调里才起的，中间又开了新的代码。两种都只是卡片落在相邻的一段。

ADR-0045 否决过"按时间对"：那是拿时间去认是哪一次 `delegate` 调用、取它的结果，认错就是数据错。这里时间只决定卡片画在哪，卡片的内容仍全部来自轮次目录，错了只是位置偏。按任务 id 能对上的照旧按 id，时间只用在对不上的轮次上，所以不开 Code Mode 时行为不变；在前台跑的 `phroura delegate` 原来没有卡片，现在也按时间有了。

### 4. 协议

都是新增的可选字段和提示，不升版本：`notice` 加 `wake`，`agents.subagents[].scriptToolId`，`caller.at`，`delegations.rounds[].calledAt`。精确的规则见 protocol §6.12、§6.13。手机端的 Dart 客户端不认识的提示和字段照规则跳过。

## 后果

- 依赖的都是 Code Mode 没有文档的记录格式（`turnOrigin`、`enclosingToolUseId`、嵌套调用结束时才写），实验功能随版本会变。变了的后果是退回现在的样子：子代理和委派卡片不出现、叫醒不分回合，Chat 别的部分不受影响。
- 终端每次重新排版时多做一遍委派的放置：只看对不上的轮次（最多 20 轮），从记录末尾往前扫一遍，只解析 `toolUse` 行的时间，都放好就停。
- Claude Code 给 Code Mode 的命令传了调用的 id（环境变量或任务文件旁边的元数据）时，委派改回精确对上，这份 ADR 的第 3 条作废。

## 考虑过的其他方案

- **从嵌套 `Bash` 行的命令或输出里认 `phroura delegate`**：命令是模型写的，输出是给 agent 读的文字，ADR-0045 因此没用它们；而且这一行要到委派结束才写，任务卡在委派进行中仍然没有位置。
- **按外层 `REPL` 调用的运行时段对**（`queue-operation` 里的结束时刻减去用时）：比按 `toolUse` 的时刻准一点，但要逐行解析 `queue-operation` 和派发结果里的 `evalId`，超过 30 秒转入后台的代码会和后面的代码同时在跑，仍然不精确。
- **没有锚点就放在最后一个回合**：委派往往跑十几分钟，几轮对话之后卡片会跳到最新的回合，看起来像刚发起的。
- **把附件里的事件当作提示的文字**：那是代码的日志，可能很长、格式随代码而定，和 `task` 提示的一行摘要不是一类东西。
