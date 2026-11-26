# ADR-0119 Chat 显示 recap 和提示词推荐；Chat 显示着时由 Phroura 报告焦点

- 状态：已采纳（第 5 条里"什么算在场"已被 ADR-0123 取代）
- 日期：2026-11-25

## 背景

用户想在 Chat 里看到 Claude Code 和 Codex 的 recap（离开一阵后回来时的一段回顾）和提示词推荐。读了 Claude Code 2.1.332 的程序、Codex 0.172.0 的源码（`rust-v0.172.0`）和本机的记录，两边的情况是：

| | Claude Code 2.1.332 | Codex 0.172.0 |
|---|---|---|
| recap 何时生成 | 终端失焦、回合结束后过一阵（赶在提示缓存过期之前），输入框里没有草稿、没有后台的子代理和工作流、没到额度上限；配置项 `awaySummaryEnabled` 可关 | 终端失焦 30 分钟（从失焦和上一回合结束两者中晚的算起），至少完成 3 个回合，距上一次 recap 至少 2 个回合；`tui.auto_recap`，默认开 |
| 手动 | `/recap`（本地命令，输出是一行本地命令的结果） | `/recap` |
| 结果在哪 | 记录里一行 `type: "system"`、`subtype: "away_summary"`，`content` 是正文；每个进程的头几条末尾带 " (turn off recaps in /config)"，2.1.322 写作 " (disable recaps in /config)"。本机记录里有 8 条 | 在一个不落盘的临时线程里生成（JSON 的 `summary` 和可空的 `next_action`），结果只画在 TUI 里：一格暗色斜体，第一行 `  ↳ Recap: ` 起头，后面各行缩进 11 格，有 `next_action` 时另起一行以加粗的 `Next: ` 开头。**不进 rollout** |
| 提示词推荐 | 回合结束后生成（至少两条回复、上一条不是 API 错误、不在计划模式、缓存还热、额度允许），**终端失焦时不生成**；输入框空着、agent 没在回复时，作为暗色的字显示在输入框里，Tab 接受。**不写进任何文件** | **没有这个功能**。recap 的 `next_action` 是写给人看的下一步（"请你决定是否提交"），不是能发出去的提示词 |

两边判断"人在不在"都靠终端的焦点报告（DECSET 1004）。Phroura 的终端组件（mygo 终端插件）只在自己被画出来的那一帧比较焦点，变了才经 tmux 报给 agent；状态存在 `Terminal` 对象上，不画的帧不更新。Chat 打开时终端不画，agent 收到的焦点状态停在切过去的那一刻：停在失焦，Claude 就不生成推荐，还会在用户盯着 Chat 的时候写 recap；停在聚焦，用户真走开了也没有 recap。2026-11-23 至 24 用户自己的 15 小时里，Claude 的 `prompt_suggestion` 请求只有 9 次（ADR-0101 的测量），和这个推断一致。切回终端时，组件拿新的焦点和存着的旧值比，Phroura 在 Chat 期间发出的报告它不知道，状态就可能永远对不上。

## 决定

1. **Claude 的 recap 读记录。** `subtype` 为 `away_summary` 的 `system` 记录给新的通知 `recap`（protocol §6.13），`text` 是 `content` 去掉首尾空白、再去掉末尾那段 " (… recaps in /config)" 提示（括号里以 `recaps in /config` 结尾）。手动 `/recap` 的输出不改，仍是本地命令的输出（见"考虑过的其他方案"）。
2. **Claude 的提示词推荐读屏。** Claude 主对话的订阅也可以带 `session`。带了、窗格里的进程是 Claude、它自述的当前记录（ADR-0034，适配器读进程的内部文件）就是订阅的 `path` 时，serve 在 Claude 空闲时每 2 秒读一次这个窗格（同 Codex 待发队列的读法），在 ADR-0034 那个输入框里找：框里没有默认颜色的字（没有草稿），框里暗色或有颜色的字就是 Claude 显示的东西。Claude 在空框里还会显示别的暗字：首条消息前的 `Try "…"`、看子代理时的 `Message @…`、撤回时的 `Taking your message back…`、队列的 `Press up to …`、`Press Enter to edit …`、API 错误后的 `Resend your message to try again`、`Run /rewind to go back`。这些开头的不算；待发队列不空、记录的最后一个回合以 API 错误结束时也不给。剩下的才是推荐，经 `chat.rows` 新的 `suggestion` 带给终端。
3. **Codex 的 recap 读屏。** 带 `session` 的 Codex 订阅本来就每 2 秒读屏找待发队列（ADR-0098），同一次读屏里从输入框首行往上：跳过空行，紧挨着的一块必须是 recap 那一格（往上到 `  ↳ Recap: ` 起头的一行为止，中间每行缩进 11 格）。认出来就经 `chat.rows` 新的 `recap` 带上正文和 `next`（`Next: ` 那几行）。之后有了别的格（新回合的用户消息、通知），recap 不再紧挨着输入框，就不给了：TUI 里它还在，但已经不是"回来时的那一段"。运行中不找。
4. **`suggestion` 和 `recap` 的发法同 `queue`**：订阅后的第一条事件带（空的也带），之后只在变了时带完整的当前值，省略表示没变，`reset` 带当前值，`ended` 和 `chat.history` 不带。都是不可信文本。
5. **Chat 显示着时由 Phroura 报告焦点。** 每个 PTY 的焦点报告由 Phroura 统一发：终端组件自己写出的 `CSI I`、`CSI O` 在写进 PTY 之前丢掉（它们本来就是单独的一次写入），Phroura 按下面算出的值，变了才写一次：
   - 这个会话的终端显示着：终端元素有没有键盘（`FocusWithin`，窗口不在前台时自然没有）。
   - 这个会话的 Chat 显示着：窗口在前台、窗口当前显示的是这台服务器（ADR-0088）。
   - 都没显示（切到了别的会话、窗格里是别的成员）：失焦。

   PTY 新开（打开、重连）后第一次算出值就发，不等变化。这样 Chat 里看着就算在场：Claude 照常生成推荐，recap 只在真的离开、切走之后出现。手机看 Chat 时不报焦点（见后果）。
6. **桌面的样子**（DESIGN §9.20）：
   - **回顾卡片**：Claude 的 `recap` 通知和 Codex 的 `recap` 都画成同一种卡片，框同变更总结（一圈 `Hairline`、`Lg` 圆角、不填底色）：头一行 `Raised` 小方块里的 `history` 图标、"回顾"，右边 `Caption`、`TextMuted` 的时间；下面是正文，Codex 有 `next` 时再一行"下一步"。Claude 的在记录里的位置，不开回合、不算最终回复，不折进过程；Codex 的接在列表末尾，屏幕上没了就收走。
   - **推荐**：输入框空着（也没有附件）、agent 空闲、有推荐时，占位文字换成推荐（`TextMuted`），末尾一个 `Tab` 的键帽；按 Tab 把推荐填进框，光标在末尾，用户可以改了再发；不直接发送。框里有字、agent 在工作、提示框开着时不显示，Tab 照旧。
7. **手机的样子**（DESIGN-mobile §5）：回顾卡片同桌面的内容，用手机的卡片样式。推荐显示在输入框的占位处（收起的短胶囊和展开的框都是），右端一个小的"填入"按钮，点了填进框、框随之展开；同样不直接发送。

## 后果

- 新的通知值、`chat.rows` 的两个可选字段、Claude 订阅可带 `session` 都是可选的扩展，不升协议版本。旧版终端和手机跳过不认识的通知和字段；旧版 serve 拒绝带 `session` 的 Claude 订阅（`invalid params`），终端和 helper 由同一个提交构建（不变量 2），手机连旧版 helper 时不带。
- 推荐和 Codex 的 recap 靠认 TUI 画出来的字，认的是这两个版本的写法；Claude 改了占位文字、Codex 改了 recap 的格子，就会认错或认不出。认错时最坏是把 Claude 的一句提示当成推荐显示，Tab 后用户看得见、不会自动发出。
- 推荐只在 serve 读屏的时候有：Claude 每个带 `session` 的订阅空闲时每 2 秒多一次 `capture-pane`。
- Codex 的 recap 不持久：TUI 往上滚走、新开回合、Codex 重开以后就没有了。
- Phroura 接管了焦点报告：隐藏的终端现在会报失焦（以前停在最后一帧）。被切到后台的会话，Claude 会在回合结束后写 recap、不生成推荐，这正是"回来时看一眼"的用法。
- 手机看 Chat 时不报焦点：桌面在前台显示着那个会话就算在场，否则是失焦。手机上看到的 Claude 推荐因此常常没有，recap 会在回合结束后出现。要让手机也算在场，得经 serve 往窗格发焦点报告，绕开 tmux 自己的客户端焦点，留给以后。
- 本地只多一个状态，不抢键盘、不切换（不变量 4）：焦点报告只告诉服务器上的程序用户在不在，键盘焦点照旧只在用户操作时移动。

## 考虑过的其他方案

- **手动 `/recap` 也画成回顾卡片**：它的输出是一行 `<local-command-stdout>`，靠 `parentUuid` 才能知道是哪条命令的输出，订阅和翻页都是逐行解析，跨行对号会在页的边界上出错；失败时（"Nothing to recap yet"）的输出也在同一个位置。用户自己敲的命令，输出照命令的样子显示也说得过去。
- **Codex 没有推荐，拿 `next_action` 当推荐**：它是对人说的话，常常是"请你决定""等你回复"，填进输入框发出去没有意义。
- **Phroura 自己生成 recap 或推荐**：要花用户的额度，和 agent 自己写的重复，也不是用户要的"显示它们的"。
- **读 Claude 的推荐用插件（mod）的 `prompt.suggest` 钩子**：不靠读屏，但要往用户的 Claude Code 里装一个插件，接口还在变；读屏的路已经有（ADR-0034 的输入框、ADR-0098 的轮询）。
- **不碰焦点，只做显示**：推荐在 Chat 里几乎不出现，recap 出现的时机随机，做了等于没做。
- **只在 Chat 显示时发焦点报告、终端照旧自己报**：终端组件存着旧的焦点，切回去时它不知道 Phroura 发过什么，可能一直报不出聚焦。
