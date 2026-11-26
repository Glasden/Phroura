# ADR-0118 agy 不以回复结束的回合，不发回合结束的通知

- 状态：已采纳（第 3 级；Windows 真机没跑）
- 日期：2026-11-25

## 背景

754e1b44 让 agy 的 `Stop` 从记录里读这一轮的回复，作为通知的正文：从末尾往前找第一条有正文、没有工具调用的 `PLANNER_RESPONSE`，碰到 `USER_INPUT` 才停。用户发现，agy 的回合不以回复结束时照样发通知，正文和上一条带回复的回合结束一样。

原因有两层：

- agy 的回合不只由 `USER_INPUT` 开启。后台任务结束、子 agent 回信时，agy 插入一条 `SYSTEM_MESSAGE`，再开始新的一轮（它也会把提醒插在回合中间）。本机 131 份记录里有 343 条 `SYSTEM_MESSAGE`、200 条 `USER_INPUT`。这样开启的一轮如果出错、被取消，或者撞到上限，往回找就会越过 `SYSTEM_MESSAGE`，拿到上一轮的回复。
- 即使读到的是空，通知也写"已回复"，而这一轮并没有回复。

agy 1.5.17 内置的 hook 文档给出了 `Stop` 载荷里 `terminationReason` 的含义：`NO_TOOL_CALL` 是正常结束（模型没有再调用工具）。`MAX_INVOCATIONS`、`MAX_FORCED_INVOCATIONS`、`MAX_TOKEN_BUDGET_EXCEEDED` 是撞到上限，`ERROR` 是出错，`USER_CANCELED` 是用户取消，`TERMINAL_CUSTOM_HOOK` 是被自定义 hook 终止。另外还有 `TERMINAL_STEP_TYPE`、`INJECTED_RESPONSE`，以及文档没写的几种。本机实测（1.5.17，三次）：agy 先把最后一步写进记录再跑 `Stop` hook，hook 开始时最后一条 `PLANNER_RESPONSE` 都已经在记录里。agy 也不接受正文和工具调用都为空的回包，会记一条 `ERROR_MESSAGE` 让模型重来。所以正常结束的一轮，最后一条 `PLANNER_RESPONSE` 就是它的回复。

ADR-0061 定了 hook 不读 `terminationReason`，和 `lastUserInput`、`error` 一样，为的是载荷里的东西不进日志。

## 决定

1. **hook 读 `terminationReason`，只拿来比较。** 修订 ADR-0061 里"不读"的一句：值只和下面那张表比较，不记下、不转发、不写日志；不是字符串的当作没有。`lastUserInput`、`error` 仍然不读。
2. **文档列出的不以回复结束的几种**，即 `ERROR`、`USER_CANCELED`、`MAX_INVOCATIONS`、`MAX_FORCED_INVOCATIONS`、`MAX_TOKEN_BUDGET_EXCEEDED`、`TERMINAL_CUSTOM_HOOK`：照常报带 `turnEnd` 的 `idle`（委派靠它结束回合，`background` 照给），不读记录，另带新的可选字段 `noReply: true`。`NO_TOOL_CALL`、文档没说清的、以后改名或新增的值，以及没有这个字段的载荷，都照旧读记录。agy 改了取值，代价是通知少了正文，而不是通知全停。
3. **`session.status` 加 `noReply`**（protocol §5.5），只能和带 `turnEnd` 的 `idle` 同用。终端照常把它当作回合结束：记下 `background`，会话不在前台时标"有更新"，并算进 5 秒内的合并。只是不发回合结束的系统通知。终端不按 kind 区别对待。新增可选字段，不升协议版本。
4. **读回复的规则改成"最后一条 `PLANNER_RESPONSE` 说了算"。** 从末尾往前找，碰到的第一条 `PLANNER_RESPONSE` 有正文、没有工具调用，就是回复，否则没有；在它之前先碰到 `USER_INPUT` 或 `SYSTEM_MESSAGE` 也是没有。这样即使 `terminationReason` 不在表里，也不会拿上一轮的回复冒充这一轮的。

## 后果

- agy 出错、被取消、撞到上限而停下的一轮，不再发通知，只在左栏标"有更新"。出错要从左栏或 Chat 里看到。Claude 的 `StopFailure` 带着错误文字，仍然通知，两者不一致。这是照用户说的"没有以回复结束就不该通知"做的。
- 委派读回复的规则（`RefineTurn`、`ReplyFromTranscript`、§6.12）不变：委派把一个 `USER_INPUT` 算作一个任务，后台唤醒的几轮接着同一个任务，回复取任务里最后的那条。
- `terminationReason` 的取值不是 agy 承诺的接口，只靠它的内置文档，agy 升级时要回归（ADR-0061 的回归清单）。
- 改了的文档：protocol §5.5（`noReply`、agy 的 `Stop` 映射）、§7.5（`phroura hook agy`），DESIGN §9.6，ADR-0061 的状态。
- 测试：proto 的 `noReply` 示例和校验；helper 的 `TestAgyStopReplyMessage`（后台唤醒的一轮、回合中间的 `SYSTEM_MESSAGE`、最后一条带调用、空回包）和 `TestAgyStopWithoutReply`；终端的 `TestTurnEndWithoutReplyNotNotified`。

## 考虑过的其他方案

- **只收紧读记录的规则，不加字段。** 重复的正文没了，但这些回合还是发通知，写的是"已回复"。用户要的是不发。
- **这些 `Stop` 不带 `turnEnd`。** 不用改协议，但委派的事件文件靠 `turnEnd` 结束回合（§6.12），出错、取消的委派就会一直等下去。
- **这些 `Stop` 干脆不发给终端。** 会话的状态只能等 serve 读屏才变成空闲，也不标"有更新"。
- **反过来只认 `NO_TOOL_CALL`，其余一律算没有回复。** agy 一改名，所有回合的通知就都停了，而且用户察觉不到。
- **终端按内容去重**（这一轮的正文和上一条通知一样就不发）。两轮真的回了同样的话（比如都只回"OK"）时会漏掉，也解决不了"已回复"写错的问题。
