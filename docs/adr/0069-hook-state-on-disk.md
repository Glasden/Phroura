# ADR-0069 hook 报的状态落在服务器上：Codex、pi 在快照里有状态和记录

- 状态：已采纳（2026-11-17，用户要求和 ADR-0068 同一批做；V1 已验证，V2 待验证，见文末"验证结果"；第 3 节"桌面不做第一条消息之前的 Codex Chat"已被 ADR-0082 取代）
- 日期：2026-11-17

## 背景

Claude 有自述状态（ADR-0034），agy 靠读屏（ADR-0061），Codex 和 pi 只有 hook。hook 经通道 A 把状态报给终端，终端不在线时没有地方可去（protocol §7.5 写明这是常态）。于是：

- 手机不起通道 A（ADR-0047 第 2 条），Codex、pi 的会话在手机上没有状态、没有通知，Codex 也没有 Chat 的入口。ADR-0047 的"后果"第一条和第 3 条留了这件事："要让 `phroura hook` 在通道 A 之外把状态落到 `run/` 下的文件、serve 读它，另写 ADR"。
- 桌面重启、重连之后，Codex 的会话要等下一个 hook 才有状态和 Chat 入口（PROGRESS 的"Chat 的其余缺口"）。
- ADR-0068 让手机能新建、恢复 Codex 和 pi 的会话。没有这一条，建出来的只是一行没有状态的会话。

可以照搬的先例：`phroura statusline` 已经把用量写在 `run/usage/` 下，由 serve 读（ADR-0043）。

另外两个事实决定了下面的细节：

- Codex 的 `SessionStart` 不在 TUI 启动时发，而在第一回合的 `UserPromptSubmit` 前一刻（protocol 附录 B）。新建、恢复的 Codex 在用户发出第一条之前，既没有 hook，也没有记录路径。
- pi 没有 Chat 适配器（`proto.Agents` 里 pi 没有 `Chat`），桌面上也没有 pi 的 Chat。

## 决定

### 1. hook 把状态写进 `run/hookstate/`

- `AgentSpec` 新增 `HookState`：这个 agent 没有自述状态，hook 报的状态要落盘。Codex、pi 声明。
- `phroura hook codex`、`phroura hook pi` 映射出 state 之后、连接终端之前，把状态写进 `~/.phroura/run/hookstate/<pid>.json`。`<pid>` 是 hook 沿父进程链找到的 agent 进程，也就是 hello 里的 `origin.agent`。找不到，或者它同时服务几个窗格（Codex 的 app-server），就不写。
- 内容是一行 JSON：`kind`、`pid`、`procStart`（`/proc/<pid>/stat` 的第 22 个字段）、`state`、`waiting`、`sessionId`、`transcriptPath`、`at`。`waiting` 只在能认出时给：Codex 的 `PermissionRequest` 是 `permission`，`request_user_input` 的 `PreToolUse` 和 pi 的 `ui_prompt_start` 是 `question`。`message`、`turnEnd`、`background` 不写：手机的通知正文取回合摘要（ADR-0053），文件里不留 agent 写的文字。
- 不带 `transcriptPath` 的事件只改状态，而且它的 `sessionId` 和文件里的不同时不写：这是 Codex 生成标题的线程发的 notify，终端对这类 `idle` 也是忽略的（§5.5）。`ended` 删掉文件。
- 写法同 statusline 的缓存：同目录临时文件再 rename，文件 0600、目录 0700；目录或文件是符号链接、属主或权限不对时不写。和终端在不在线无关。
- 读旧文件到 rename 持有目录上的 `flock`，serve 删过期文件也取这把锁（占着就下次再删）：并发的 hook 和清理不会盖掉或删掉更新的那份。不支持目录锁的文件系统不加锁。
- 在 hook 的 1 秒总时限之内，先写文件、再连接终端：这样终端收到这条状态之后读到的任何快照，都不会比它旧。不变量 6 不变：写失败只在 `hook.log` 记一行定长消息，照样以 0 退出、stdout 不输出。

### 2. serve 把它放进快照

- 轮询 tmux 快照时，对声明了 `HookState` 的 agent，serve 找满足三个条件的文件：pid 在这个窗格的进程树里（是窗格的 agent 进程本身或它的子孙，Codex 可能是 node 包装加真正的二进制两个进程）；kind 相同；`procStart` 对得上。有几份时取 `at` 最新的。找到了就填 `pane.agent` 的 `state`、`waiting`、`sessionId`、`transcriptPath`；记录路径按 §5.2 的布局校验，不合就不给路径。
- 字段和含义不变，也不加新字段。客户端照"自述状态"的规则用（§5.5）：只改状态，不发桌面的系统通知，不算回合结束；桌面的通知照旧来自 hook。
- 它和真正的自述不同的地方写进 protocol：它是 hook 报的最后一条，hook 漏掉的转移（Codex 回合因 API 错误结束、Esc 关掉提示框都不发 hook）照样漏掉，不会比终端手里的状态更新。所以 `chat.ready`、`chat.send`、`chat.interrupt` 不用它，Codex 照旧靠空输入框（`ChatComposer`）放行。
- 进程已经没了、或者 `procStart` 对不上的文件，serve 在启动时和每次快照时删掉，每次最多看 64 个。

### 3. 手机

- Codex、pi 的会话行有状态，"需要你处理"和"一轮结束"的通知按观察到的转移发（ADR-0047 第 3 条）。正文取回合摘要：Codex 有记录就有摘要；pi 没有 Chat 适配器，通知写"已回复"。
- Codex 报出记录路径之后有 Chat，读、发、打断照 ADR-0050 现在对 Codex 的支持。
- **第一条消息之前的 Codex**：窗格里认出了 Codex 进程，快照里却没有它的记录时，手机给一个还没有记录的 Chat，样子同 ADR-0062。`chat.send` 不带 `transcriptPath`：serve 只发给空的输入框，批准框、菜单开着时发不出去。从手机恢复的 Codex，先显示被恢复的那份记录（`sessions.list` 给的路径），直到快照报出记录或者换了进程。
- 桌面不做第一条消息之前的 Codex Chat：桌面有终端，ADR-0062 不把 Codex 算进去的理由仍然成立。
- pi 在哪里都没有 Chat，手机上只有状态和通知。

### 4. 桌面

代码路径不变。快照里多出 Codex、pi 的状态和记录，按已有的自述规则合并，重启、重连之后 Codex 的 Chat 入口马上可用，PROGRESS 里"Codex 重启后要等下一个 hook 才有入口"那一条随之解决。实现时核对桌面合并自述状态的代码没有按 kind 过滤。

## 后果

- 每次 hook 多写一个小文件，在 1 秒时限之内。
- `run/hookstate/` 里留着每个 Codex、pi 进程最后的状态和记录路径。记录文件本来就在服务器上，`run/` 是 0700，不写 agent 的文字，不增加需要保护的内容。
- Codex 的漏报（API 错误之后停在 running）现在会跨重连保留，手机上也看得到。要修得让 serve 读 rollout 的末尾（PROGRESS 已有一条），不在这次。
- Claude（自述）和 agy（读屏）不受影响。
- 协议没有新方法、新字段，不升版本；`AgentSpec.HookState`、hook 的落盘、快照里状态的这个来源写进 protocol §5.5、§6.5、§7.5。Dart 的解析不用改。

## 考虑过的其他方案

- **由桌面记下状态、再转给手机**：桌面关着就没有，和 ADR-0047 的前提相反。
- **serve 读 Codex 的 rollout 推出状态**：能补上 API 错误，但批准框、提问框不在 rollout 里，推不出 `waiting`。以后可以叠加在这一条上。
- **按 tmux 窗格 ID 存**：hook 里的 `TMUX_PANE` 是 agent 启动时继承的，包装器自己保活时会指错窗格（ADR-0006）；窗格 ID 在 tmux server 重启后还会复用。
- **给快照加一个 `source` 字段区分来源**：两端对它没有不同的处理，先不加。

## 待验证

| 编号 | 要回答的 | 怎么算通过 |
|---|---|---|
| V1 | 真实的 Codex 里，hook 找到的 agent 进程和 serve 在窗格里认出的是不是同一个，或者至少在同一棵进程树里 | 开发机上起真实的 Codex，发一条消息后快照里有 `state` 和 `transcriptPath` |
| V2 | pi 的扩展起的分离子进程，父进程是不是还是 pi | 真实的 pi 里 `session_start` 之后快照里有状态 |

## 验证结果

2026-11-17，开发机的 ubuntu 账号，真实的 Codex 0.168.0、pi，备用机连着。

- **V1 通过**：手机在 `/workspace/phroura` 起 Codex，发一条消息后 `run/hookstate/` 出现一份文件。文件里的 pid 是窗格 shell 的直接子进程 `codex`，带 `state: idle`、`sessionId`、`transcriptPath`；手机对话页显示了这一轮。关闭会话后文件被删掉。
- **V2 没测**：ubuntu 账号没装 pi 的扩展（`phroura setup --check --agent pi` 报 missing），这是用户自己的配置，测试没有动它。没有扩展时 pi 没有状态，手机状态页写"Pi 在这个会话里"。
