# ADR-0076 OpenCode 首页的 Chat：新开的 OpenCode 也给 Chat 入口，第一条消息由 TUI 首页提交

- 状态：已采纳（第 3 级通过；Windows 真机待验证）
- 日期：2026-11-18

## 背景

ADR-0071 的 Chat 按"窗格 + OpenCode 会话 ID"绑定，TUI 打开一个会话之后才有入口。新开的 OpenCode 停在首页（输入框加 logo），插件答话但不报状态和会话（protocol §6.5），终端没有入口。2026-11-18 用户把开发机的 OpenCode 升到 2.3.2 后新开一个，找不到 Chat 入口，要求像 agy 那样直接进 Chat（ADR-0062）。

OpenCode 和 agy 的不同：

- 首页不是"读不到"，是插件明确答出来的：路由是 `home`。同一个 TUI 进程能从会话回到首页（新会话 `<leader>n`），再从首页进下一个会话。ADR-0062 的"同一个进程报过记录之后不回到没有对话"对它不成立。
- 第一条消息由谁来建会话：首页回车时 TUI 用自己选的 agent、模型和 variant 调 `session.create`，再切到新会话、提交提示词。插件接口拿得到模型（`ui.model.current()`），拿不到 agent（Build/Plan）。helper 直接用 API 建会话，会丢掉用户在首页选的 agent。

S28（spike 28，OpenCode 2.3.2，隔离的配置和模拟模型）实测：

- 插件在首页读得到路由 `home`、按键层的模式（`keymap.mode.current()`：平常是 `base`，开着对话框是 `modal`，菜单 `menu`，补全 `autocomplete`）和焦点输入框（`renderer.currentFocusedEditor` 的 `plainText`）。命令面板开着时焦点在面板自己的输入框上。
- 插件 `setText` 写焦点输入框、`keymap.dispatch('prompt.submit')`：TUI 自己建会话、切过去，0.1–0.3 秒后路由变成新会话；首页切到 Plan 时新会话的 agent 是 `plan`；多行文字原样到达。tmux 括号粘贴加回车同样可行（0.4 秒）。
- `keymap.dispatch('prompt.clear')` 清空草稿，不经过 Ctrl+C（输入框为空时 Ctrl+C 是退出）。
- 服务端事件 `tui.prompt.append`、`tui.command.execute` 按目录广播，同目录的别的 TUI 也会执行，不能用。

## 决定

### 1. 首页报"空闲、没有对话"

- 插件在路由是 `home`、按键层是 `base`、有焦点输入框，并且够得着提交（TUI 的命令里有 `prompt.submit`、能按 ID 读会话）时报 `state: "idle"`，不报 `sessionID`。开着对话框、菜单、补全，没有焦点输入框，或这些接口不在时照旧都不报。草稿不影响状态：发送时会替换它（第 3 节）。
- `proto.Agents` 的 OpenCode 声明 `ChatBeforeRecord`。终端按 ADR-0062 提供还没有记录的 Chat：不订阅，样子同 Claude 新会话的空会话（DESIGN §9.20），不加新文字。
- 和 agy 不同，OpenCode 的"有状态、没有会话"是插件明确答的，同一个进程报过会话之后也算回到没有对话：开着的 Chat 换成还没有记录的 Chat，输入框回到正中，等于"换了一份记录而新的是空的"。插件没答时 serve 按 ADR-0071 在 5 秒内沿用上次的结果，读不到不会被当成回到首页。

### 2. 发送的授权

- 有会话的 OpenCode Chat 照旧看订阅的 `chat.rows.state`。还没有会话时没有订阅，看自述状态：照 ADR-0062，授权绑在报出状态的 TUI 进程上，CLI 报的状态会解开它，等下一次自述；状态要是 `idle`。
- 首页没有可打断的东西，不提供中断。

### 3. 第一条消息

- `chat.send` 带 `agent: "opencode"`、不带 `agentSessionId` 是首页的第一条（protocol §6.20），带上终端放行时依据的自述里的 TUI 进程（`agentPid`）。serve 拿窗格锁，前台不是这个进程（切到了同一 tmux 会话的别的窗格，或窗格里换了一个 OpenCode）报 `changed`；再重读插件：要是同一个窗格、路由 `home`、状态 `idle`；有会话、状态没了报 `changed`，插件不答报 `unknown`。
- serve 把文字交给插件（附录 B 的 OpenCode 插件接口）。插件提交前在 TUI 里再查一遍路由、按键层和焦点输入框，用 `setText` 写入（输入框里有草稿就替换掉，同 agy 发送前清草稿），`dispatch('prompt.submit')`，等路由变成这次提交新建的会话再回答，最多 2 秒：会话的创建时间不早于提交前 1 秒才算；没切过去、或切到的是更早的会话（提交没成，用户这期间自己打开了一个旧会话）回 `unknown`。agent、模型、variant、会话的位置都是 TUI 自己的。
- serve 收到插件的确认才回 `sent: true`。`unknown` 时终端照 ADR-0071 保留草稿、不自动重发：可能已经提交（比如提交了但 2 秒内没切过去），也可能没有（没有可用的模型时 TUI 只弹一条提示）。
- 只收文字。斜杠和 `!` 开头的照旧报 `command`，留给终端。

### 4. 会话报出来时接着用

插件在下一次快照里报出新会话，终端照 ADR-0062 的规则接着用同一个 Chat：路上的发送照常、不清空、不把输入框放回正中，然后按 ADR-0071 订阅这个会话、从最新一页读。

### 5. 不做

- 手机：手机端还没接 OpenCode（PROGRESS）。
- 本地回显：从发出到会话报出来（一般不到 2 秒的快照间隔）Chat 里只有落到底部的输入框，同 ADR-0062。
- tmux 粘贴的方案：插件提交时检查和写入在 TUI 里一步完成，粘贴要隔着 tmux 往返，还看不到输入框里有没有草稿。

## 后果

- 新开的 OpenCode 在桌面上能从 Chat 发第一条；"打开会话时显示 Chat"（ADR-0054）在首页出现入口时就切过去。ADR-0071 的"TUI 打开一个会话后提供 Chat 入口"被取代。
- 插件要更新到这一版（设置的 OpenCode 页重新启用，或 `phroura setup --agent opencode`）。旧插件在首页不报状态，没有入口，也就不会收到提交请求；协议版本不变。
- 在 TUI 里点"新会话"会让开着的 OpenCode Chat 回到空会话。
- 依赖 OpenCode TUI 的 `renderer.currentFocusedEditor`、`keymap.mode`、`prompt.submit` 这几个插件能碰到的接口；它们变了，插件在首页就不报状态（没有入口），不会把字写错地方。

## 考虑过的其他方案

- **helper 用 API 建会话、插件切过去**：丢掉首页选的 agent；位置和工作区要 helper 自己猜。
- **tmux 粘贴加回车**（S28 的 A）：见第 5 节。
- **服务端 `tui.prompt.append` 事件**：按目录广播，同目录的别的 TUI 也会写入。

## 验证

- 第 1、2 级：proto 的 §6.20 新例子；helper 的首页路由、插件提交调用（权限和对端校验同路由调用）、首页发送的各种拒绝；终端的首页入口、首条发送不带会话 ID、会话报出来后接着用、同一进程回到首页、对话框挡住状态、CLI 状态解开授权、不写进 `state.json`、不发中断、ADR-0054（`internal/app/chatbefore_opencode_test.go`）。
- 审核（codex/audit，2026-11-18）报 9 条。按它改了：首页的发送带 `agentPid` 绑定 TUI 进程；插件只认这次提交新建的会话；提交接口不全时首页不报状态（不会先把草稿换掉再失败）；回到首页时清掉状态里旧会话的 ID（左栏不再给它标题和恢复项）。没改的：serve 最后一次检查之后、插件写入之前进入 copy-mode（写入不经过 tmux，窗口只有几毫秒）；5 秒沿用和 CLI 状态交错时界面上短暂显示可发送（发送时 serve 现读插件）；CLI 报 `error` 后首页的 `idle` 不解除（同 agy，下一次 `running` 解除）；畸形提交请求按分块不同而结果不同（只有同一用户的进程能连这个 socket）。
- 第 3 级：2026-11-18，[spike 28](../../spikes/28-opencode-home-chat/README.md) 的 `home_product_smoke.py`，开发机上的 OpenCode 2.3.2 加 `phroura serve --stdio`：首页自述、面板开着时拒绝、替换草稿后发出（0.64 秒）、会话和 Chat 里各一条、回到首页、再发第二条都通过。
- 第 4、5 级（Windows 上的 Phroura 连真实服务器）没跑，由用户在自己的 OpenCode 上确认。
