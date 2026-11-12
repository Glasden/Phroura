# ADR-0034：agent 自己记的状态是第二个状态来源，Chat 按它决定发送、嵌入和探测

状态：已采纳（2026-11-11；Linux 上对真实的 Claude Code 2.1.322 逐页实测，Windows 真机 2026-11-11 跑过第 4、5 级；没做的见 `docs/PROGRESS.md` 的"Chat 发送的缺口"）

## 背景

Chat 视图（ADR-0023）的发送和提示框都靠 hook 报的状态，实际用下来有三处要回终端：

1. **"还没收到 agent 的状态，先在终端里回复"经常出现。** 状态只在内存里，重启 Phroura、SSH 重连之后要等当前对话的下一个 hook；而 agent 空闲时不会有 hook，等于一直发不了。
2. **AskUserQuestion 的最后一页要回 TUI。** 多个问题答完后是"Review your answers"页，上面没有 `LocatePrompt` 认的字样，连续两次读不到框，嵌入的提示框就收掉了，Submit 只能去终端按。
3. **没有 hook 的转移一律卡住。** Esc 关掉提示框、运行中按 Esc 打断、批准之后长时间跑工具，都不发 hook，状态停在 `waiting` 或 `running`。`/model`、`/config`、`/permissions`、`/resume` 这些对话框也不发 hook，在 Chat 里看不到。

S18（`spikes/18-claude-self-state/`）查到 Claude Code 自己在配置目录下记着这些：`sessions/<pid>.json` 的 `status` 是 `idle`、`busy`、`waiting`，随转移实时改写；`waiting` 覆盖所有对话框，包括上面没有 hook 的那些；Esc 之后立刻回 `idle`，批准之后立刻回 `busy`；同一个文件有 `sessionId`、`cwd`，`/clear` 之后跟着变。时序上它比 `PermissionRequest` 的 hook 晚约 10 ms，比提示框上屏早约 350 ms。

用户的取舍很明确：Chat 现在好用更重要，TUI 升级后坏掉可以接受、到时再修。

## 决定

**serve 读 agent 自己记的状态，作为和 hook 并列的第二个来源（"自述状态"）。** 现在只有 Claude 有；适配器实现 `ReadSelfState`，别的 agent 以后有类似的记录再加。读法、校验（`procStart` 对上进程、`kind` 是 `interactive`）和对话记录路径的推法在 protocol §6.5。

### 状态怎么合并

- 自述状态随 tmux 快照（`pane.agent` 的 `state`、`sessionId`、`transcriptPath`）、`chat.prompt` 的结果和 `chat.ready` 的判断到终端。
- 终端按"后到的为准"和 hook 合并（protocol §5.5）。hook 带着更多信息（message、工具名），自述状态只带状态本身。
- **自述状态不发通知、不标"有更新"。** 通知和左栏的"需要你处理"仍然只由 hook 触发：自述状态是轮询读到的，重启后第一次读到 `waiting` 不代表刚刚发生；它只让状态本身正确。`error` 不被自述的 `idle` 改掉。
- 重启、重连之后不用等 hook：第一个快照就带着状态和对话记录的路径，Chat 的入口和发送马上可用。

### 发送

ADR-0023 的条件 1 改为：**当前对话的状态是 `idle`，来源是 hook 或自述都算。** 条件 3（setup 的 hooks 检查）只在状态来自 hook 时要求：它存在的原因是旧的 hooks 报不出提示框，自述状态不靠 hook。

`chat.ready` 在服务器上、紧挨着粘贴之前再读一次自述状态：发送要 `idle`，中断要 `running`，否则报 `waiting`、`running`、`idle`，终端显示"没有发送：agent 这会儿不在等输入"并立即重读。这比终端手里的状态新，原来"框可能在窗口知道之前就能收键"的残余风险，对 Claude 缩到一次文件读取和粘贴到达之间。

**状态未知时**，Codex 由服务器的空输入框检查决定（`AgentSpec.ChatComposer`）：它的批准框、菜单都不会留下空的输入框。Claude 状态未知（自述读不到、也没有 hook）仍然不发。

**输入框里留着字时先清掉。** Claude 在还没出字就被打断时把那句话放回输入框，这时从 Chat 再发会接在它后面，"打断后改口"正好是这条路径。`chat.ready` 认出输入框里有草稿就报 `draft`，终端发一次 Ctrl+C、200 ms 后再查、然后粘贴。从 Chat 发送就是替换：用户在终端里打到一半的字也会被清掉（Claude 里按 Ctrl+Y 能找回）。同一个终端 3 秒内只清一次：实测第二个 Ctrl+C 在 0.75 s 内到会让 Claude 退出，1.05 s 之后不会，中间打字不解除。认不出输入框时不报 `draft`，照旧放行。

运行中仍然不发、不排队（ADR-0023 的 S11 结论没有变）。

### 提示框

- **开没开由状态定，不再靠字样。** 有自述状态时，`open` 等于"状态是 `waiting`，而且屏幕上看不到输入框"。于是没有 hook 的对话框、Submit 页、以后新加的对话框都能嵌入，不用一个个加字样。字样表只在读不到自述状态时兜底，补了 Submit 页的那一句。
- **探测代替"等 hook"。** `chat.prompt` 的调用时机改为：状态是 `waiting` 时；从 Chat 发送、中断之后的 2 秒内；切换模型期间。认出过的框不见了、或者状态未知时每秒一次，其余不调用（protocol §6.14）。每次的结果里带着自述状态，喂回合并规则，所以 Esc、打断、批准之后的转移不用等下一次快照。
- **焦点**：输入框空着时按回车进入提示框（占位文字说明）；答完之后，草稿为空就回输入框，不为空回列表（ADR-0023 担心的"连按回车把草稿发出去"只在有草稿时成立）。出现时仍然不抢焦点，500 ms 内不响应指针（不变量 4、DESIGN §8）。

## 后果

- **依赖 Claude Code 的内部文件。** `sessions/<pid>.json` 不是公开接口，字段和取值随版本可能变。读不到、认不出时退回只有 hook 的行为，也就是这次改动之前的样子，不会更差；升级 Claude 后要按 S18 的脚本回归。
- serve 每次快照多读几个小文件（每个 agent 进程一个状态文件、一个 `stat`、一次 `environ`），对话记录的路径按进程缓存。
- `chat.ready` 对 Claude 的发送多一次 `capture-pane`。
- 从 Chat 发送会清掉 TUI 输入框里的草稿，这是有意的。
- hook 仍然要装：通知、左栏的"需要你处理"、Codex 的全部状态都靠它。

## 没有选的方案

- **把状态存到本机，重启后恢复。** 恢复的是关闭那一刻的状态，期间 agent 做了什么不知道，还是得等 hook 才能信。
- **状态未知时直接发、靠读屏判断有没有框。** 字样表追不上 TUI 的对话框，而错发一次回车就是批准一次权限。
- **给 Submit 页、每个对话框各加字样。** 能解决问题 2，解决不了没有 hook 的那些，也挡不住以后新增的。
- **用两次 Esc 清输入框。** 不会让 Claude 退出，但经 tmux 时两个 Esc 的间隔受 `escape-time` 影响，而且输入框空着时两次 Esc 会打开回退对话框。
- **打断后把那句话放回 Chat 的输入框**（照 Claude 的意思"改了再发"）。要判断 Claude 这次放没放回、Chat 的框里有没有新草稿，这次先不做。
