# ADR-0038 Chat 底部的上下文圆环：用量取自记录，窗口大小是模型设置的一个字段，Claude 的自动压缩阈值经可选的 Phroura mod 取自 Claude 本身

- 状态：已采纳（V3 由 spike S20 验证，未信任的工作区和组织策略两种情形除外；V5 的第 2 级已看过；V1、V2、V4 和 V5 的第 5 级待验证；模块挂的事件里 `command.run` 一项已被 ADR-0133 取代）
- 日期：2026-11-11

## 背景

想在 Chat 右下角放一个圆环，显示上下文窗口、当前上下文和自动压缩阈值。三样数据各在哪里（Claude Code 2.1.322 读二进制里的代码、内嵌的状态栏文档和 mod 接口的类型文件，Codex 0.167.0 读 `rust-v0.167.0` 的源码，两者都对过本机的真实记录）：

| | Claude 的记录 | Claude 的状态栏输入（ADR-0037） | Claude 的 mod 接口 | Codex 的 rollout |
|---|---|---|---|---|
| 当前上下文 | 每条 assistant 记录的 `message.usage` | `context_window.total_input_tokens` 等 | `$.session.usage()` 的 `context.tokens`，和状态栏同一个数 | `token_count` 的 `info.last_token_usage.total_tokens` |
| 窗口大小 | 没有；模型 ID 看不出 1M 窗口生没生效 | `context_window.context_window_size`，模型的完整窗口 | `context.window`，同状态栏 | `token_count`、`task_started` 的 `model_context_window`，已经是窗口的 95% |
| 自动压缩阈值 | 没有，压缩之后才有 `compact_boundary` | 没有 | `$.session.usage({breakdown: 'summary'})` 的 `autoCompactThreshold`、`isAutoCompactEnabled`，压缩窗口 `rawMaxTokens` 和它的来源 `autocompactSource` | 没有 |

**Claude 的阈值不能在外面算。** 压缩窗口依次取 agent 定义、环境变量、设置里的 `autoCompactWindow`（可以按模型设）、服务端下发的 clientdata、实验开关、模型默认值，再扣掉输出预留和远程开关给的缓冲。本机的例子：设置里给 `claude-opus-5-5` 配了 `autoCompactWindow: 400000`，阈值是 400000 − 20000 − 13000 = 367000，那个 1M 窗口的会话在 366,477 处自动压缩了。但没配的人走的是服务端和实验那几层，读不到。

**mod 接口能直接问 Claude 要。** 2.1.322 的插件可以带一个 hooks 模块（`hooks/hooks.json` 的 `modules`），在 Claude 进程里运行。它拿到的 `$` 有 `session.usage`、`session.id`（就是记录文件名）、`process.run`（按 argv 执行命令，不经 shell）。还有 `session.start` 事件，以及每个主线程回合后上下文变了就触发的 `session.measure`。用户在用的 ccline 就是这么做的：它的 mod 在这两个事件里取 `breakdown`，写进自己的 bridge 文件，状态栏命令再读出来，显示"183k to compact"。

**Claude 状态栏里的用量和记录同源。** Claude 从后往前找第一条带 `usage` 的 assistant 消息，跳过 `model` 为 `<synthetic>`（API 错误等合成消息，用量全是 0）和 `isUnmetered` 为真的。`usage.iterations` 里有有效的迭代时取最后一个：跳过 `type` 为 `advisor_message`、`compaction` 的，只认 `message`、`fallback_message`。`input_tokens + cache_creation_input_tokens + cache_read_input_tokens` 就是 `total_input_tokens`。同一条消息按内容块分成几行写，每行带同样的 `usage`。压缩之后、下一次响应之前，Claude 自己也说用量不知道（mod 接口的 `tokens` 在这段时间缺省）。

**Codex 的阈值**在 `Total` 范围下是 min(`model_auto_compact_token_limit` 或模型目录给的值, 窗口 × 90%)。另外还有 `BodyAfterPrefix` 范围、token budget 的回退缓冲、回合末的压缩比例，配置有 profile 和 `-c` 覆盖，模型目录可以来自服务端。Codex 没有插件接口，rollout 里也不写这个数。

## 决定

**圆环显示"当前上下文 ÷ 窗口"，阈值是环上的一个刻度（画出来是外圈颜色的分界，见"样子"）。三样数据都只用 agent 自己报的数，不推算。**

**当前上下文取自记录，由 serve 解析。** §6.13 的 `chat.rows` 加可选字段 `context`，形如 `{"used": 72970}`。记录随每次 API 响应写入，和状态栏、mod 的刷新一样及时，所有用户都有，也不给通道 A 加连接。

- Claude 取到 `end` 为止最后一条符合上面规则的非 sidechain assistant 记录，按 Claude 自己的规则算（含 `iterations`）。Codex 取最后一条 `token_count` 的 `info.last_token_usage.total_tokens`。
- 压缩之后、下一条用量记录之前是"不知道"。`used` 只取最后一个压缩点之后的记录；终端收到 `chat.rows` 里的 `compacted` 提示行时清掉已有的 `used`（两个 agent 的压缩都已经产生这一行），`chat.history` 拿到的旧行不清。不拿 `postTokens` 顶上：本机的例子里它是 23,572，下一次请求实际是 72,970，重新附上的文件和系统提示都不在里面。
- 发送规则同 `model`：`reset` 带扫描范围里最新的值，之后变了才带，不带 `reset` 的事件按字段合并。

**窗口大小是模型设置的一个字段。** §6.13"模型设置的格式"加 `window`（正整数，单位 token），沿用现有的逐字段合并、底子和 `reset` 的规则；`id` 变了就丢掉带来的 `window`，同 `name`。

- Claude 来自状态栏（`phroura statusline` 多取 `context_window_size`，随 `agent.model` 报；它只随模型变，去重照旧有效）或下面的 mod，两者是同一个数。
- Codex 来自记录：`token_count` 和 `task_started` 的 `model_context_window`。

**Claude 的阈值来自一个可选的 Phroura mod。** setup 在 Claude 的标签里加一项，和 hook、说明、状态栏并列，走 ADR-0010 的检查、变更预览、启用、撤销：

- 安装：helper 内嵌插件文件，写到 `~/.phroura/claude-plugin/`；用户级 `settings.json` 插入 `extraKnownMarketplaces.phroura`（`directory` 来源，指向那个目录）和 `enabledPlugins["phroura@phroura"]: true`。两处都是在对象里新增键，符合"已有文件只插入"；撤销按固定内容删掉这两个键。S20 实测只写这两项，新启动的 Claude 就加载，不弹确认。
- 插件目录是 Phroura 的，不是用户的配置，不进变更预览：setup 启用时先写好目录再改 `settings.json`，serve 每次连上时目录在就更新成内嵌的版本，模块因此总和 helper 同一个版本。撤销不删目录：别的配置目录可能还指着它，指着不存在的 marketplace 会让 Claude 报错，留着则不会被加载。
- 可选，默认不装：它在 Claude 进程里运行代码，依赖的接口也还年轻。不装时一切照旧，圆环只是没有刻度。
- 模块只做一件事：在 `session.start`、`session.measure`、`command.run`、`config.set` 之后取 `$.session.id()` 和 `$.session.usage({breakdown: 'summary'})`，把模型窗口、压缩窗口、阈值、自动压缩开没开交给 `$.process.run(["<HOME>/.phroura/bin/phroura", "context"])` 的 stdin。四个事件都要：S20 里 `session.start` 每个进程只有一次，`/clear` 换了会话 ID 时只有 `command.run`；`/model` 之后 `config.set` 当场就取得到新阈值；`session.measure` 每个回合一次，有时只说 `cost` 变了。先 `await next(e)`，上报放进 `$.clock.after(0, …)`，一次只跑一个，命令和回合都不等它；失败就算了，不改任何事件，不画界面。
- 模块不记上次报的值，每次都调用；`phroura context` 像 `phroura statusline` 那样按"token 文件的身份 + 会话 ID + 值"去重，相同就不连终端。模块自己去重的话，终端重连之后要等这几个值变了才会再报，长时间开着的会话会一直没有刻度；现在是重连后的下一个回合就补上。代价是每个回合多一个很短的进程，状态栏命令本来就比这更频繁。
- `phroura context` 的约束同 hook（不变量 6）：退出码 0，stdout、stderr 都不输出，有时限。它经通道 A 的新方法 `agent.context` 报告。终端按 origin 解析会话、按会话记下最近一次报告；Chat 正在读的记录是 Claude 的、文件名等于报告的会话 ID 时用它。`/clear`、`/resume` 之后模块马上重报新 ID，所以不需要像模型设置那样按 agent 进程沿用。用量不经这条路：记录里已经有了，而它每次响应都变。
- 只用来显示：不改状态，不发通知，不提供 Chat 的入口，不授权发送；和其它字段一样是不可信文本。

**Codex 不画刻度。** 没有能问的接口，按配置算又算不全。

**样子**（DESIGN §9.20 的"框下面一行"）：

- 放在目录和分支那一行的右端，和输入框的右边对齐。直径同中号图标，画成饼图：从 12 点顺时针的扇形是已用的部分，用 `TextSecondary`；外面一圈细线，阈值之前用 `TextMuted`，之后用 `Border`，深浅的分界就是刻度。
- 不画"轨道加弧"：1 倍缩放下它和 Chat 工作中的转圈图标几乎一样，看着像还在加载。径向的刻度线伸出环外像字母 Q 的尾巴，只有一条辐条时像钟的指针；粗环在两段交接处有锯齿。饼图在这个尺寸下最不像转圈。
- 整圈代表多大由设置决定（见下）。缺省是模型窗口：压缩窗口比模型窗口小时（本机是 400k 对 1M），外圈在三分之一多一点处就变浅，后面那段平时用不到，和状态栏的百分比是同一个口径。选"压缩窗口"时整圈是 mod 报的压缩窗口，分界在九成多的位置，环更满；不知道压缩窗口时（没装 mod、Codex）照模型窗口画，悬停时说明。
- 离阈值不到阈值的 10% 时，扇形改用 `Warning`。没有刻度时外圈一色，扇形一直是中性色。不用窑红：快满了不算"需要你处理"（§5.3）。
- 环旁边不写字。悬停（键盘也能到）时说"上下文 18.4 万 / 100 万（18%）"，下一行"距自动压缩 18.3 万"；自动压缩关着时写"自动压缩已关闭"。数字按 locale 的写法。
- 不知道窗口时不画环，只写已用的数，悬停时说明在设置里启用 Claude 的状态栏或 Phroura 插件才有窗口大小。不知道用量时（新对话、刚压缩完）不画扇形，外圈全用 `Border`：深浅两段的外圈单独出现时又像转圈，阈值写在悬停里。已用超过整圈时画满。

**设置：新开一个"Chat"分组。** 放在"终端"后面，收 Chat 视图里各个组件的设置，之后的 Chat 组件也放这里。第一项是"上下文圆环的整圈"，两个选项：模型窗口（缺省）、压缩窗口。

- 本机设置（`settings.json`，§11 的规则不变）：缺省不存；值不认识就当缺省。断线时照样能改，改了立即重画。
- Chat 字体和 Chat 缩放留在"外观与字体"：它们和界面、终端的字体、缩放放在一起比较、一起复原（§11.1）。
- Phroura mod 的安装是服务器上的配置，留在"agent"分组 Claude 的那一页（§11.4）。Chat 分组这一项的说明写明刻度和压缩窗口要先在那里装插件，下面一个按钮跳过去。

## 后果

- `docs/protocol.md`：§6.13 加 `context`（来源、格式、发送规则，`compacted` 提示行清掉 `used`）；"模型设置的格式"加 `window`，它属于写下它时生效的模型，换了 ID 而没带新窗口时作废（Codex 先写 `task_started` 再写 `turn_context`）；Codex 的模型设置来源加 `model_context_window`；§5.5 `agent.model` 的 `model` 可以带 `window`，新增 `agent.context`，§5.3 的限流豁免它；§7 加 `context` 命令和它的去重，`statusline` 多解析一个字段；§7.6 加插件目标（`--plugin`，kind `plugin`）和它的变更；§2 加 `claude-plugin/`、`run/context/`，§6.11 清理后者、更新前者。都是新增，不升协议版本；proto 的测试向量照 protocol.md 补。
- helper 多内嵌一个插件（`plugin.json`、`hooks.json` 和一个 TypeScript 模块）。模块按 2.1.322 的类型文件写，Claude 升级后要回归。接口不认识的版本会跳过这个模块，Claude 照常运行，圆环回到没有刻度。
- 两个 agent 的环不能直接比较：Claude 的分母是完整窗口，Codex 的是它的可用窗口（95%）。Codex TUI 的"N% context left"还扣了 12000 token 的基线。都以 agent 自己报的数为准。
- 用量依赖没有文档的记录格式（`usage.iterations`、`isUnmetered`、`token_count`），agent 升级后要回归；解析失败的行只跳过。
- mod 也拿得到模型。以后可以考虑用它取代 ADR-0037 的状态栏包装（插件之间不抢槽位），要另写 ADR。
- DESIGN §9.20 补圆环的规则；§11 加"Chat"分组（新的一节），§11.4 补 mod 这一项；`internal/localsettings` 加圆环整圈的字段；locales 加悬停、分组名和设置项的文字。

## 考虑过的其他方案

- **用量和阈值都从状态栏取**：状态栏没有阈值。用量每次响应都变，`phroura statusline` 的去重就失效了。状态栏也默认不开。
- **模块自己记住上次报的值，没变就不执行**：进程更少，但终端重连后它不知道要再报，阈值要等换模型、改设置才回来。去重放在 helper，靠 token 文件的身份就知道终端换了连接。
- **mod 连用量一起报**：用量每次响应都变，等于每次响应启动一次进程、连一次 socket；记录里本来就有。
- **mod 写文件、serve 去读**（ccline 的 bridge 做法）：serve 要为每个会话轮询一个新文件，还要清理；变化很少的数据走一次通道 A 更简单，也和 `agent.model` 一致。
- **读 ccline 的 bridge 文件**：依赖用户恰好装了的第三方工具，格式也是它自己的。
- **按配置推算阈值**：见背景，两个 agent 都有一部分由服务端和远程开关决定。
- **读 TUI 屏幕上的"% until auto-compact"**：只在快满时出现，画法随版本变；为它常驻读屏不值得。
- **按模型 ID 猜窗口大小**：1M 生不生效取决于 opt-in、账号和入口，猜错整个环就错了。
- **用最近一次自动压缩的 `preTokens` 当刻度**：有 mod 时多余；没有 mod 时它是历史，换模型、改设置后就不对了，还要多一个协议字段。
- **整圈只按一种画**：模型窗口和状态栏的百分比是同一个口径，但压缩窗口小得多时环总是空着大半；压缩窗口看得出离压缩还有多远，但看不出模型窗口。两种都有道理，交给设置。
- **Chat 的设置放进"外观与字体"**：那里讲的是三处共用的字体和缩放；Chat 组件的行为设置以后还会变多，单独一组更好找。

## 验证项

- V1：Claude 2.1.322 的真实会话里，serve 算出的用量和同一时刻状态栏的 `total_input_tokens` 相同。要覆盖工具循环、带多个 `iterations` 的响应，以及手动 `/compact` 之后第一次响应接上的情况。
- V2：mod 报的阈值就是真正触发压缩的点：用小的 `autoCompactWindow` 跑到自动压缩，对比 `compact_boundary` 的 `preTokens`。另外要确认：`/model`、改设置之后最晚下一个回合阈值就跟上；关掉自动压缩时 `isAutoCompactEnabled` 为假。
- V3：setup 写入的 directory 来源和 `enabledPlugins` 在新启动的 Claude 里直接生效、不弹确认（S20 已验证）；`$.process.run` 的子进程带着 `TMUX`、`TMUX_PANE`，helper 能解析到所在的 tmux 会话（S20 已验证）；正式的插件在启动、每个回合、`/model`、`/clear` 之后都调用了 `phroura context`，`$.clock.after` 里的 `$` 在派发结束之后照常可用；`phroura` 不存在时 Claude 照常回复、界面上没有报错（S20 的 `module.py`）。还没验证的：工作区没被信任、组织策略限制插件时各是什么表现。
- V4：Codex 0.167.0 切换模型后 `model_context_window` 跟着变。
- V5：第 2 级截图看明暗两种模式下的环、刻度和悬停，两种整圈各一张，再加 Chat 设置分组（已看过，参考截图 `main-chat-*`、`settings-chat`、`settings-agents-plugin`）；第 5 级在 Windows 真机上看一次真实会话：环随回合增长，到阈值附近变色，压缩后弧先消失、下一次回复后回落。
