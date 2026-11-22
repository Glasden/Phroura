# ADR-0098：运行中也能发：Chat 显示并操作 Claude Code、Codex 自己的发送队列

状态：已采纳（2026-11-22）

## 背景

ADR-0023 定了"运行中不发"：S11 在运行中粘贴加回车，权限框在 hook 到窗口之前就能收键，17 次里 6 次回车批准了框。从那以后 Chat 只能等这一轮结束再说话，这是现在最影响体验的缺口（PROGRESS"Chat 发送的缺口"）。

两个 TUI 自己都有运行中的发送队列，用户在终端里一直在用：

- **Claude Code**：运行中回车是入队，当前工具结束后插进同一回合；最终回复输出时入队的，这一轮结束后成为新回合。`ctrl+x ctrl+s` 立即发送；输入框空着时按 ↑ 把排队的全部拉回输入框改。
- **Codex**：运行中回车是插话（steer），当前工具调用结束后插进同一回合，输出中立即插入；插话待发时按 Esc 打断并立即送出。Tab 是排到这一轮之后，`shift+←` 把最后一条拉回输入框改。

Chat 是同一个 TUI 进程的另一种显示（ADR-0023）。Phroura 另存一份队列、到回合结束再发，会和终端里的那份各走各的：终端里插的话 Chat 看不见，Esc、拉回修改这些 TUI 自己的语义也对不上。所以队列只用 TUI 自己的，Chat 负责显示它、往里放、触发它的立即发送和撤回。

要解决的还是 S11 的问题：往 TUI 里按键，不能落到提示框上替用户作答。S34（`spikes/34-steer-queue`，第 3 级，Claude Code 2.1.330、Codex 0.170.0）的结论：

- 两边都能配一个输入框认、提示框不认的提交键：Claude 的 `chat:queueSubmit` 绑一个自定义和弦，Codex 的 `tui.keymap` 给 `composer.submit`、`composer.queue` 各加一个和弦。默认的立即发送 `ctrl+x ctrl+s`（Claude）在提示框上也没有反应。
- 光换键不够：Codex Plan 模式的提问框会把粘贴收进它的备注栏，备注栏用的是输入框的键位，和弦就成了交答案（15 轮 9 次）。粘贴之后先读屏、确认字在主输入框里再按键，各种提示框上的打靶都是 0 次作答（Claude 权限框 30 轮、Codex 批准框 25 轮、Codex 提问框 15 轮）。回车对照组 12 轮 9 次批准。
- 撤回：Claude 的 ↑ 一次拉回全部，记录里每条一行 `popAll`、带原文；Codex 的 `shift+←` 一次拉回最后一条。拉回之后用 Ctrl+U 加退格循环清空，多行、折行都清得干净，回合不受影响。两边运行中都不能用 Ctrl+C 清：Claude 会打断回合，Codex 的 Ctrl+C 落在提示框上是取消请求。**Codex 的插话撤不回**：提交时就交给了它的内核，TUI 自己也拉不回来。
- ↑、`shift+←`、Ctrl+U、退格在提示框上都不作答，↑ 只会移动选中项。
- Claude 热加载 `keybindings.json`，写入几秒后正在跑的进程就认；Codex 不重读 `config.toml`，要重开。空闲时两边的提交和弦都等于回车。
- Claude 的队列在记录里有完整的入队、插入、出队、拉回，带原文；Codex 的只在屏幕上。

## 决定

**1. Chat 不另存队列，显示并操作 TUI 自己的。** 第一版做 Claude Code 和 Codex。agy 和别的 agent 以后各自先做同样的实测再接入：键位、提示框、队列在哪里读，每个 TUI 都不一样。

**2. 四种操作，各用 TUI 自己的键。** 提交不用回车，用提示框不认的和弦。

| | 插话（下一步就送到） | 排到这一轮之后 | 立即发送 | 撤回 |
|---|---|---|---|---|
| Claude Code | `ctrl+x ctrl+y` → `chat:queueSubmit`（setup 写进配置目录的 `keybindings.json`） | 没有 | 默认的 `ctrl+x ctrl+s`（`chat:sendNow`） | ↑ 拉回全部，Ctrl+U 加退格清空 |
| Codex | `ctrl-x ctrl-y` 加进 `[tui.keymap.composer] submit`（setup 写进 `config.toml`，保留 `enter`） | `ctrl-x ctrl-t` 加进 `queue`（保留 `tab`） | 插话待发时按 Esc，只对插话 | `shift+←` 一条一条拉回、每条清空，只对排到这一轮之后的 |

- 和弦的最后一个键单独按在提示框上也必须没有反应。Claude 默认就有的 `ctrl+x Enter` 不用：提示框上它没反应只是因为回车被和弦吃掉了，和弦一断，单独的回车就是批准。
- 装了和弦时，空闲时的发送也用提交和弦代替回车。最后一次检查和回车之间那几毫秒里冒出来的提示框（ADR-0023 留下的残余竞态）因此也不会被答掉。
- 没装和弦、和弦被用户占了、Codex 进程是写入之前启动的：空闲时照旧用回车，运行中不能发，Chat 说明原因和办法。撤回和立即发送不需要和弦，只要 agent 支持就能用。
- Codex 的插话和"这一轮之后"二选一：插话来得及影响这一轮，但撤不回；"这一轮之后"能撤回。Chat 默认插话（同 Codex 的回车，也和 Claude 的送达时机一致），另给一个"这一轮之后再发"。

**3. 整个序列在 serve 里做，桌面和手机都走 serve。** 粘贴之后读屏确认、再按键，这几步之间只能隔几毫秒，桌面隔着一个往返做不到。桌面对这两个 agent 的发送也改走 `chat.send`（空闲时的也一样，一套序列）；粘贴和按键都发给第 1 步核对过、加了锁的 `pane_id`，不再按会话名（顺带解决 PROGRESS 里"Chat 的粘贴按会话发送"）。`chat.send` 带新参数 `running`（`step` 插话、`turn` 这一轮之后）时，运行中的序列是：

1. 拿窗格锁，同 protocol §6.20 第 1 步。
2. 检查：前台和模式同现在；agent 在运行（Claude 看自述状态；Codex 看屏幕上的运行行，它的 hook 要用户批准才有）；屏幕上没有提示框；主输入框是空的。有草稿报 `draft`。和弦不可用报 `keys`，Codex 要重开报 `restart`。
3. 括号粘贴文字。运行中只收文字，带附件报 `running`，同现在。
4. 约 50 ms 后读屏：主输入框里是这次的字（或者 agent 把长粘贴折叠成的占位），屏幕上没有提示框，才往下走；否则按第 7 步处理。
5. 按和弦。
6. 确认收下：每 50 ms 读一次屏，主输入框空了就是 TUI 收下了（进了队列，或者这一轮恰好结束、直接发成了新回合），回 `{"sent": true}`；Claude 的记录里出现这条的入队、Codex 的屏幕上出现这条的待发行时带 `queued: true`。2 秒内字还在输入框里，报 `keys` 和 `pasted: true`。
7. 第 4 步发现字不在主输入框里：认得出、清得干净的清掉，再报 `waiting`：Codex 提问框的备注栏里正好是这次的字时按一次 Tab（备注栏里 Tab 是清空），Claude 提问框的 Type something 里是单行的这次的字时按 Ctrl+U（S31）。别的情况什么都不按，报 `waiting` 和 `pasted: true`，字留在框里由用户处理。权限框、计划框会整段丢掉粘贴，没有东西要清。这一步绝不按回车、Esc 或和弦。

客户端在所有没发出的情况下都把字留在自己的输入框里。不带 `running` 的旧客户端在运行中照旧报 `running`。

**4. 立即发送是新方法 `chat.sendNow`。** 作用于整个待发队列，不分条：两个 TUI 都是一次全发。

- Claude：队列非空、主输入框空、没有提示框时按 `ctrl+x ctrl+s`。工具在跑时约 3 秒后 Claude 把正在跑的命令转到后台，排队的作为新的用户消息立即送出；输出中立即打断输出、发出。
- Codex：屏幕上有插话待发的那一块、没有提示框时按 Esc：打断并立即送出插话，正在跑的命令留在后台。
- 残余的竞态：Codex 的 Esc 按下前一瞬冒出的批准框会被 Esc 拒绝。拒绝不是批准，同 `chat.interrupt` 的现状。

**5. 撤回是新方法 `chat.withdraw`，把能撤回的全部拉回客户端的输入框。** 不分条：Claude 的 ↑ 只能全部拉回，Codex 的 `shift+←` 只能从最后一条拉起。拉回来的按原来的顺序用换行接上（同 Claude 自己拉回时的样子），接在客户端输入框已有的字后面，用户改完再发。序列：

1. 拿窗格锁；检查前台、模式、agent 在运行、没有提示框、主输入框空、有能撤回的（Claude 看记录里的待发项，Codex 看屏幕上"这一轮之后"的那一块）。
2. 拉回：Claude 按一次 ↑，等记录里的 `popAll`，原文就从这几行取，不读屏。Codex 按一次 `shift+←`，读输入框里拉回的字，对得上 serve 记得的、经它发出的全文就用全文。
3. 清空：Ctrl+U 加退格循环，每轮之后读屏，主输入框空了为止，有上限。
4. Codex 回到第 2 步，直到"这一轮之后"的那一块没了。
5. 回 `{"withdrawn": [...]}`。

- 第 2 步之前恰好送达了（Claude 到了工具边界，Codex 这一轮结束）：Claude 的 ↑ 变成翻历史，没有 `popAll`，输入框里是上一条，照样清空，回空列表，客户端说"已经送到了"；Codex 的 `shift+←` 没有反应，回空列表。
- 任何一步读屏看到了提示框：停下，不再按键，报 `waiting`。已经拉回、还没清掉的照样放进 `withdrawn`，带 `left: true`：字留在 TUI 的输入框里，下一次发送会报 `draft`。↑ 落在框上只是移动了选中项（S34：权限框、计划框绕到"No"），不作答。
- 不用 Ctrl+C 清：运行中 Claude 会打断回合，Codex 的 Ctrl+C 落在提示框上是取消请求。
- Codex 的插话撤不回，TUI 自己也不能。队列里插话的那几条不带撤回。

**6. 队列非空时，中断照 TUI 自己的意思。** Claude 有排队时 Esc 是打断当前工具、排队的几条接成一条立即发出；Codex 有插话待发时 Esc 是打断并送出插话，有"这一轮之后"的时 Esc 打断、把它们退回终端的输入框。只想停下、不想发出排队的，先撤回再中断。中断按钮的说明在队列非空时写清排队的会随即发出。

Codex 同时声明 `ChatInterrupt`：运行中（看屏幕）、没有提示框时按 Esc，检查同 Claude。这样两边的输入框行为一致：运行中框里有字时按钮是发送，空着时是中断（DESIGN §9.20、DESIGN-mobile 的现有规则）。

**7. 队列显示在 `chat.rows` 的新字段 `queue` 里，桌面和手机读到的一样。** 每次变化发整个列表，空了发空列表。每项是文字、送达时机（`step`、`turn`）和能不能撤回；列表另说能不能立即发送。

- Claude 从记录读：`queue-operation` 的 `enqueue` 加一项（带原文）；`remove`（插进了回合）、`dequeue`（作为新回合发出，不带原文，取最早的一项）、`popAll`（拉回了输入框）去掉。harness 自己入队的（后台任务通知、Code Mode 的事件、子代理被停的通知）按内容形式认出来不显示，认不出的照显示。自述状态回到空闲就清空：空闲时不会有待发的，残留只能是进程没了留下的。都是 `step`，都能撤回。
- Codex 从屏幕读：订阅着、agent 在运行时 serve 每 500 ms 读一次窗格，"Messages to be submitted after next tool call"下面的是 `step`（不能撤回），"Queued follow-up inputs"下面的是 `turn`（能撤回）。屏幕上长的会截断，serve 记得这个窗格最近经它发出的文字，开头对得上就换成全文；终端里打的只有屏幕上那部分。不在运行就清空。
- 送到以后，它在记录里成为一条普通的用户消息，出现在 TUI 插入的位置（Claude 是回合中间的 `queued_command`，Codex 是回合中间的用户消息），解析已经支持。

**8. 键位由 `phroura setup` 写，同 hook 一样属于默认的设置项。** 按 ADR-0010 的规矩：报告带精确的变更、能一键撤销、只删 Phroura 写的部分、JSON 只插入不重排。

- Claude：在每个配置目录的 `keybindings.json` 里加一个 `Chat` 上下文的绑定。用户已经把 `ctrl+x ctrl+y` 绑给别的动作，或者改了 `ctrl+x ctrl+s`，报冲突、不写，这个目录运行中不能发（改了 `ctrl+x ctrl+s` 的只是没有立即发送）。撤回用的 ↑、Ctrl+U、退格是输入框本身的编辑键，不绑。
- Codex：在 `config.toml` 里给 `composer.submit`、`composer.queue` 各加一个和弦。放的位置要合 TOML 的规矩：已有 `[tui.keymap.composer]`、`[tui.keymap]`、`[tui]` 的写进最深的那个，都没有的在文件末尾加 `[tui.keymap.composer]`；用户自己设了 `submit`、`queue` 的加进它的列表。用户在别处用了 `ctrl-x` 开头的键（Codex 会因为和弦冲突拒绝启动）、或者写法认不出，报冲突、不写。
- serve 操作前读一遍这个进程用的配置（按进程环境里的 `CLAUDE_CONFIG_DIR`、`CODEX_HOME`），确认和弦还在、撤回和立即发送要用的键（Claude 的 `ctrl+x ctrl+s`，Codex 的 `shift-left`、`ctrl-u`、Esc）没被改掉。Codex 还要比进程的启动时刻和 setup 写入和弦的时刻：早于写入的报 `restart`。写入时刻记在 `~/.phroura` 自己的文件里，不写进 agent 的配置，否则预览和执行的内容对不上（ADR-0010 的 `--expect`）。用户手写的和弦没有记录，照用，按完核对不到就报 `keys`。
- 客户端从 §6.5 快照里 agent 自述的新字段 `steer` 知道这个窗格能不能运行中发：`ready`、`restart`、`setup`（没装或冲突），不支持的 agent 省略。

**9. 第一版不做**：运行中带附件；撤回单独一条；把"这一轮之后"的改成插话；agy、OpenCode、Pi。

## 后果

- 两端的 Chat 在 Claude Code、Codex 运行中都能插话，看得见排队的话，能立即发送、能撤回来改。显示的就是 TUI 的队列，终端里插的话 Chat 里也有，两边不会对不上。
- Codex 的插话撤不回，Chat 要在界面上说清楚，想留撤回余地的用"这一轮之后再发"。
- 空闲时的发送也不再用回车，ADR-0023 留下的"检查和回车之间冒出提示框"的竞态没有了。
- 用户的 agent 配置里多几个和弦，在 agent 页能看到、能撤销。已经在跑的 Codex 要重开一次才能运行中发送。
- 订阅着、在运行的 Codex 会话，serve 每 500 ms 读一次屏幕。
- 键位、屏幕上的字样都随版本变。确认都是"认出来才往下走"，认不出时不按键、报原因，最坏是发不了、撤不回；版本升级和提示框定位一起回归（S34 的探针）。
- Claude 入队时就触发 `UserPromptSubmit`，Codex 送达时才触发，两边带的都是当前回合的 id。派活的回合统计按 id 合并（"A start told twice is one turn"），不会多出一轮；终端里插话本来就会这样触发。
- 修订 ADR-0023 的"运行中不发"；取代 ADR-0090 第 3 条的"运行中排队发送"和"本地乐观回显"（agy 以后按本 ADR 接入），那一条的运行中打断不变。改 protocol §6.5、§6.20（`running` 参数、`queued`、`keys`、`restart`、运行中的序列、按 `pane_id` 发）、新的 `chat.sendNow`、`chat.withdraw`、§6.13 的 `queue`、setup 的新设置项；`proto.Agents` 加 `ChatSteer`、`ChatSendNow`、`ChatWithdraw`，Codex 加 `ChatInterrupt`；DESIGN §9.20 和 DESIGN-mobile 的输入框、"这一轮之后再发"和待发队列；PROGRESS 去掉"运行中发送、排队没做"和"Chat 的粘贴按会话发送"。
- 协议不升版本：新方法、新的可选参数和字段。旧客户端不带 `running`，运行中照旧报 `running`；新客户端连旧 helper 时快照里没有 `steer`，按不支持处理。
- 验证：第 3 级对真实 TUI 跑 serve 的整条序列，包括 S34 那样的打靶；第 4 级 Windows 真机、手机真机看输入框和队列。

## 考虑过的其他方案

- **Phroura 自己存队列，回合结束后发**：两份队列会分叉；做不了回合中途的插话；Esc 的语义对不上。
- **还用回车，缩小检查和回车之间的窗口**：S11 是 17 次 6 次，S34 的对照组 12 次 9 次。窗口缩不到零，提示框也不等 hook。
- **Claude 用默认的 `ctrl+x Enter`**：提示框上没反应全靠和弦吃掉回车，和弦一断就是批准。
- **撤回用和弦**：Claude 的 `history:previous`、`chat:clearInput` 绑成和弦都不起作用；↑、Ctrl+U、退格在提示框上本来就不作答，不需要。
- **Codex 默认用"这一轮之后"，换来都能撤回**：Chat 发的话就要等这一轮结束才送到，失去插话；和 Claude 的送达时机也不一样了。
- **Codex 不改 `config.toml`，Phroura 启动它时带 `-c tui.keymap...`**：不动用户的文件，从 `/proc/<pid>/cmdline` 就知道这个进程有没有和弦；但用户自己敲 `codex` 起的都没有，用户在配置里用了 `ctrl-x` 开头的键时 Codex 直接起不来，又看不到冲突在哪。
- **从 hook 推出队列**：Claude 入队时有 `UserPromptSubmit`、送达时没有，Codex 正相反，两边都拼不出"现在还有哪些没送到"。
- **读 Codex 的 `queue_1.sqlite`**：那是 `codex queue` 和 daemon 用的，TUI 的队列在内存里，表一直是空的。
