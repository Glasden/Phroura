# ADR-0037 Chat 的模型和思考强度可以取自 Claude 的状态栏输入：setup 可选地把 `statusLine` 包一层 `phroura statusline`

- 状态：已采纳（验证项 2026-11-11 全部通过，见文末）
- 日期：2026-11-11

## 背景

Chat 的模型和思考强度由 serve 从 transcript 解析（ADR-0024）。新对话在第一条消息之前，transcript 里没有这两项：Claude 的 `model` 附件和 `api-request` 都随第一条消息写入。2026-11-11 已经补上两处（protocol §5.5 的 `agent.model`、§6.13 的"新记录开头的模型设置"）：

- `/clear`、`/resume` 是同一个进程换对话，终端把上一份记录的值带过来；
- 全新启动时，SessionStart 的输入带模型 ID，作为底子。

剩下一段：**全新启动、第一条消息之前的思考强度**。2.1.322 实测各来源：

| 来源 | 模型 | 思考强度 | 什么时候有 |
|---|---|---|---|
| statusline 命令的 stdin | `model.id`、`model.display_name` | `effort.level` | 启动就有，之后随时刷新 |
| SessionStart hook | `model`（只有 `source` 为 `startup` 时） | 无 | 启动 |
| InstructionsLoaded、UserPromptSubmit hook | 无 | 无 | |
| Stop hook | 无 | `effort.level` | 回合结束 |
| transcript | 有 | 有 | 第一条消息起 |
| `sessions/<pid>.json`（ADR-0034） | 无 | 无 | |

无头模式（`-p --output-format stream-json`）的 init 消息不适用于 TUI；`sessions/<pid>.json` 里的 `messagingSocketPath` 是会话之间的消息通道，没有文档，不拿来查询。

也考虑过直接解析配置文件。思考强度由 `--effort`、`--settings`、`--setting-sources`、环境变量、managed、用户、项目、local 各层设置、按模型的 `modelSettings.<模型>.effortLevel`，以及都没设时按模型（可能还按账号）定的默认值共同决定，最后一项文件里没有。读错的后果比空着更糟：选择器选的值和"当前值"相同就不发命令（`chatModelChoose`），推断错了用户选正确的值也不生效。

状态栏的输入是 Claude 自己算好的结果，所以用它。但 `statusLine` 只有一个槽位，多数重度用户已经占用了（本机是 `claudeswitch statusline`）。

## 决定

**可选，默认不写。** 设置页 Claude 的标签里单独一项"状态栏"，和 hook、说明并列，自己有检查、变更预览、启用、撤销（ADR-0010 的流程不变）。不启用时一切照旧，Chat 的发送条件也不看它。

**包装而不是替换，原命令仍由 Claude 的 shell 执行。** Claude 用 `$SHELL`（argv[0] 为 `/bin/sh`）的 `-c` 执行 `statusLine.command`（2.1.322 实测：bash 以 sh 的名义，即 POSIX 模式）。helper 自己去执行原命令很难和这个一致，所以包装只在前面接一段管道，helper 把 stdin 原样复制到 stdout，原命令照旧从 stdin 读到同一份 JSON：

```sh
{ $HOME/.phroura/bin/phroura statusline 2>/dev/null || cat; } | {
<原命令>
}
```

- helper 永远以 0 退出，`|| cat` 只在 helper 不存在或不能执行时生效，原命令照样拿到完整输入，状态栏不坏。
- 原命令放在单独的行上，结尾的注释、`;`、`&&` 都不影响分组；退出码是管道最后一段即原命令的。
- 原来没有 `statusLine` 的，写入固定的 `$HOME/.phroura/bin/phroura statusline >/dev/null 2>&1`：没有输出，Claude 不显示状态栏，和原来一样。

**撤销按固定内容还原。** 命令以固定前缀开头、以固定后缀结尾的，去掉两者就是原命令，逐字节还原；等于固定的单独命令的，删掉 `statusLine`（只有我们写的 `type` 和 `command` 两个键时）。前缀或后缀被改过的不认、不动。不另存原命令，符合 ADR-0010"按固定内容比对，不记清单"。

**报告里仍只有 Phroura 的文本。** 包装是新的变更 `op`：`wrap`（`add`）、`unwrap`（`remove`），`pointer` 指向命令字符串，`text` 是前缀，`suffix` 是后缀，原命令不进报告（不变量 3）。这是 ADR-0010"已有文件只插入"之外的第一种改写；改写的范围是一个字符串值的两端，原值整段保留。

**helper 的 `phroura statusline`。** 先把 stdin 一字不差地写到 stdout 并关掉，再解析留下的前 64 KiB，取 `session_id`、`transcript_path`、`model.id`、`model.display_name`、`effort.level`，和上次报给这条终端连接的不同才经通道 A 的新方法 `agent.model` 报一次（状态栏几秒刷新一次，不能每次都连 socket）。约束同 hook（不变量 6）：退出码 0、stderr 不输出、报告阶段有时限。

**终端的合并。** 状态栏说的是 Claude 此刻的设置，transcript 说的是请求和命令的结果。两者按到达的先后逐字段合并；`reset` 重建时先恢复底子、合并记录、再合并这条记录最近一次的状态栏值。状态栏的值按会话和记录路径存，先于 hook 到达也不丢。它只改 Chat 显示的模型设置，不改状态、不发通知、不授权发送。

## 后果

- `docs/protocol.md`：§5.5 加 `agent.model`（`auto`，不限流）；§5.2 的 `via` 不变（报告用 `hook`）；§2 加 `run/statusline/`；§6.11 清理它；§7 加 `statusline` 命令；§7.6 加 `--statusline`、kind `statusline`、op `wrap`/`unwrap` 和字段 `suffix`。新增方法、字段和枚举值不升协议版本。
- `SetupChange` 多一个字段 `suffix`，排在 `text` 后面，进摘要的规范顺序。
- 用户在启用后自己改了状态栏命令（或 claudeswitch 之类的工具重写了它），检查会报"未启用"，Chat 回到没有它时的行为；不自动重写。
- helper 被删、`~/.phroura` 被清空时状态栏照常工作（`|| cat`）；单独命令的情况下状态栏本来就是空的。
- 项目级、local 设置里另有 `statusLine` 的，会盖过用户级的，包装不生效，Chat 回到没有它时的行为。

## 考虑过的其他方案

- **解析配置文件推断思考强度**：见背景，读不全，猜错会让选择器失效。
- **遇到已有 `statusLine` 就报 `conflict`，让用户自己合并**（Codex `notify` 的做法）：符合"只插入"，但多数用户都有状态栏，等于这项功能只对少数人可用。
- **helper 自己用 `sh -c` 执行原命令**：Claude 用的是 bash 的 POSIX 模式，dash 下 bash 写法会坏；用 `$SHELL` 又未必是 Claude 选的那个。管道写法让原命令的执行方式完全不变。
- **把原命令存进 `statusLine` 里的自定义键**：Claude 是否容忍未知键没有验证，校验失败会让整个设置文件失效。
- **每次刷新都上报，由终端去重**：几秒一次的 socket 连接和 hello 太浪费。

## 验证项

- V1：`/effort`、`/model` 之后状态栏的输入是否立即刷新（还是要等 `refreshInterval`）；没有 `refreshInterval` 时启动后是否至少执行一次（启动一次已实测）。
  - **通过**（2026-11-11，Claude Code 2.1.322，没有 `refreshInterval`）：启动后约 1 秒执行一次；`/effort low` 之后 0.5 秒、`/model sonnet` 之后 0.6 秒带着新值再执行，窗口里的 Chat 跟着变成"Sonnet 5.5 · 低"。
- V2：包装后本机的 `claudeswitch statusline` 显示和原来一致，退出码透传。
  - **通过**（2026-11-11）：用一份真实的状态栏输入，以 `bash -c` 执行原命令和包装后的命令，stdout 逐字节相同、stderr 都为空；原命令以 3 退出时包装后也是 3；helper 不存在时 `|| cat` 兜底，输出照样相同。
- V3：Windows 真机上新会话发消息前 Chat 显示"模型 · 思考强度"。
  - **通过**（2026-11-11，第 5 级）：测试账号里的真实 Claude 2.1.322（假模型，`--model claude-opus-5-5`），用户的状态栏命令经 `setup --statusline` 包装后启动，第一条消息之前 Chat 显示"Opus 5.5 · 中"。同一轮在设置页点了"撤销、启用、撤销"：只改动命令字符串两端，撤销后逐字节还原；原本没有 `settings.json` 的目录启用时新建文件，撤销后留下 `{}`（同 Codex 的 `hooks.json`，ADR-0010）。
