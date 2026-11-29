# ADR-0133 Claude 插件不挂 `command.run`：换会话靠 `session.end`，压缩后靠 `session.compact`

- 状态：已采纳（2026-11-29，S44 第 3 级实测）
- 日期：2026-11-29

## 背景

ADR-0038 让 Phroura 的 Claude 插件在 `session.start`、`session.measure`、`command.run`、`config.set` 之后报上下文，理由是 `/clear` 换会话 ID 时只有 `command.run` 触发（S20）。ADR-0131 的命令清单同样靠"`command.run` 之后会话 ID 变了"来补报。

S44 第 3 级（Claude Code 2.1.332）发现：只要有插件挂了 `command.run`，运行中排队的斜杠命令写进记录的 `enqueue`（`queue-operation`）就不带 `content`，纯文字不受影响。对照的做法是：在同一个长回合里，经 `chat.send` 先排一条纯文字，再排一条 `/compact`：

| 加载的插件 | `/compact` 的 `enqueue` |
|---|---|
| 不装插件 | 带 `content: "/compact"` |
| 现在的插件去掉 `command.run` | 带 |
| 只挂 `session.measure` 的最小插件 | 带 |
| 只挂 `command.run`、原样 `next(e)` 的最小插件 | 不带 |
| 现在的插件、改之前的插件 | 不带 |

后果有两处：
- `chat.send` 运行中发斜杠命令时，认不出它进了队列。§6.20 第 7 步按"`content` 等于这次的字"认，所以结果里没有 `queued`。
- `chat.rows` 的 `queue`（§6.13 Claude 的来源）多出一条正文为空的项，撤回也对不上。

## 决定

1. 插件不挂 `command.run`。这条取代 ADR-0038"四个事件都要"里的 `command.run`，别的照旧。
2. **换会话 ID**：挂 `session.end`。按 Claude 的文档，`/clear` 和 resume 时它会触发，`reason` 是 `clear` 或 `resume`，`sessionId` 是结束的那个。
   - 先 `await next(e)`。
   - 是这两个 `reason` 时，每 250 ms 取一次 `$.session.id()`，最多 3 秒；变了就报一次上下文，并照 ADR-0131 补报命令清单。
   - 实测 `/clear` 之后 3 秒内用新 ID 报了，新会话的命令文件也写了。
3. **压缩**：挂 `session.compact`。先 `await next(e)`，只对主对话（没有 `agentId`）报一次上下文。`/compact` 不开回合，后面没有 `session.measure`：实测去掉 `command.run` 之后，压缩完 6 秒内没有任何上报；加上这个 hook 后，压缩一完成就报了。
4. `/model` 这类改配置的命令照旧靠 `config.set`（S20）。别的命令之后不再当场补报，等下一个回合的 `session.measure`。
5. 插件只挂不改变 Claude 行为的事件。新挂一个事件之前，先照上面的对照确认排队的斜杠命令仍带 `content`（`probe_helper.py claude-queue <插件目录>`）。

## 后果

- 运行中经 Chat 发的斜杠命令重新带上 `queued`，Chat 的队列里显示它的原文。
- 每次压缩，`session.compact` 都要把整份对话交给插件模块。一个会话里通常只有几次，可以接受。
- 别的命令改了上下文时（比如 `/memory` 改了记忆文件），统计环要等下一个回合才更新。
- 已经在跑的 Claude 要重新加载插件，才会换上新模块（没实测）。在那之前，排队的斜杠命令仍然拿不到 `queued`。

## 考虑过的其他方案

- **serve 接受不带 `content` 的 `enqueue`**：发送确认可以放宽成"这次发的是 `/` 开头"，但队列显示拿不到原文，只能空着或者猜，撤回也对不上。治标不治本。
- **用 `$.clock.every` 轮询会话 ID**：不用挂事件，但每个 Claude 进程都要常驻一个定时器。`session.end` 已经明确覆盖 `/clear` 和 resume。
- **压缩后不补报**：可以省掉 `session.compact`，但统计环要到下一个回合才变。ADR-0038 原来的行为是当场补报。
