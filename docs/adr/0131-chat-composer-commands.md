# ADR-0131 Chat 输入框补上 / 命令、skill 和 @文件

- 状态：已采纳（2026-11-29，用户在对话里定下）
- 日期：2026-11-29

## 背景

Chat 的输入框现在只能写纯文字：
- 发 `/` 开头的话，Codex 和 agy 一律在粘贴前报 `command`（protocol §6.20 的 `ChatTerminalPrefixes`）。Claude 放行，但没有清单，用户得自己记名字。
- 唯一的例外是 `/model`、`/effort` 开头的内容，按发送时打开 Phroura 的模型选择器（DESIGN §9.20，ADR-0113）。
- 没有 skill 清单，也没有文件补全。

S44（`spikes/44-chat-composer-research/`）先由 agy swarm 读了 Claude Code 2.1.332、Codex 0.172.0、agy 1.5.20 的源码和二进制，再在隔离环境里对真实的 TUI 做了第 3 级实测：直接按键，以及经过这棵树编出的 serve 调 `chat.send`。和这个决定有关的结论：

- **粘贴纯文字等于从 TUI 的弹层选中**：三家的 skill 和命令都是这样，选中只是写入名字。所以 Chat 可以自己画弹层、最后发纯文字，不必驱动 TUI 的弹层。
- **skill 的写法各家不同**：Claude、agy 是开头的 `/名字 参数`，Codex 是可以写在句中的 `$名字`。
  - Codex 有同名的 skill 时由 repo 的胜出，纯文字区分不了。
  - agy 会把前缀模糊匹配到别的 skill（`/dem` 执行了 `demo`），不认识的 `/xxx` 当成普通消息发给模型。
- **`@文件` 只有 Claude 真的附上**：粘贴的 `@path` 在提交时读成附件，内容随请求发给模型。Codex 和 agy 里它只是一段文字，模型要自己去读。
  - agy 例外：在它自己的弹层里选过一次之后，同一会话里再粘贴同样的文字会被认出来。
  - Codex 只粘贴一个图片的绝对路径时，会把它变成图片附件。
- **TUI 的弹层会截住按键**：
  - Claude 按回车执行弹层高亮的那一项。前缀后面加空格也一样，`/co` 执行了 `/copy`。提交和弦（`chat:queueSubmit`）绕过弹层、原样提交。
  - Codex 的弹层开着时提交和弦没有反应，末尾补一个空格才行。不收参数的命令带了参数（`/compact foo`），会当成普通消息发给模型。
  - agy 的 `alt+m` 绕过所有弹层。
- **会开面板或确认框的命令，经 `chat.send` 发出后结果对不上**：
  - 不带参数的 `/model`、`/cd /tmp`、运行中的 `/model opus`，serve 报 `waiting` 加 `pasted: true`。按协议这是"字留在 TUI 的输入框里"，其实命令已经收下，开着的是它自己的面板。
  - 运行中的 `/status` 报 `sent`，System diagnostics 面板却一直开着，下一次发送会报 `waiting`。
  - 打错的 `/dem` 也报 `sent`，记录里只多一行 `system/informational` 的 "Unknown command"。
- **运行中能发什么，三家不同**：
  - Claude：describe 里 `immediate` 为真的命令（`/rename`、`/effort`、`/model`、`/status` 等）立即执行、不入队；别的命令和 skill 入队，回合结束后执行。
  - Codex：不在 `available_during_task` 里的命令会被拒，被拒时有的留着草稿（`/compact`），有的却把输入框清空了（`/resume`）。插话发的 `$skill` 丢掉 skill 正文，排到这一轮之后的正常。
  - agy：运行中按 `alt+m` 发的 `/compact`、skill 立即生效，正在跑的命令被转到后台。
- **清单的来源**：
  - Claude：Phroura 已经装在 Claude 里的插件可以调 `$.command.list()`，1–2 ms 拿到全集，包括 MCP prompt。`command.describe` 事件补上 `argumentHint`、`isHidden`、`immediate`：启动时触发一次，之后有变化会自己补发。
  - Codex：内置命令没有接口能取。skill 可以从 `codex app-server` 的 `skills/list` 取，16 ms；但 app-server 启动时会连 GitHub 同步插件市场。
  - agy：没有一条路能拿全。`-p /skills` 要 4 秒，会多出 TUI 不列的 skill。`acp` 每次都会新建一个空对话，不能用。
- **记录里的痕迹**：
  - Claude 的 skill 和本地命令写一行 `<command-name>`，带 `origin: human`；展开的正文是另一行 `isMeta`。
  - Codex 的 `UserMessage` 带 `skill` 项，`<skill>` 正文另起一条。
  - agy 的 `USER_INPUT` 在 `<ADDITIONAL_METADATA>` 里带 `<SKILL>` 和引用的文件。

## 决定

### 1. Chat 自己的弹层，三个触发字符

- 弹层是 Chat 输入框的，不是 TUI 的。选中一项只往 Chat 的输入框里插字，不发送。发送照旧经 `chat.send`（第 5 条）。
- 三个触发字符：
  - `/`：输入框的第一个非空白字符。Claude、agy 列命令和 skill，Codex 只列命令。
  - `$`：一个词的开头，只有 Codex，列 skill。
  - `@`：一个词的开头，三家都有，列文件（第 4 条）。
- 按键：
  - 弹层开着时，↑、↓ 移选中，Tab 和回车插入选中的那一项。**回车只插入、不发送**，不让人像在 TUI 里那样一按就执行了高亮项。
  - Esc 只关弹层，字留着。接着打字就接着筛，打出空格、名字已经完整时弹层自己关上。
- 每一行写：名字，参数提示（灰显），说明，类别（第 2 条），来源（内置、用户、项目、插件名、MCP；Codex 的 skill 写范围）。文件行另写所在的目录。
- 样子写进 DESIGN §9.20：颜色和尺寸只取 token，不用窑红。实现前另画参考截图。

### 2. 命令分四类，按类决定能不能从 Chat 发

| 类别 | 例子 | Chat 里怎么处理 |
|---|---|---|
| 直接执行 | `/compact`、`/clear`、`/rename 名字` | 能发 |
| 提示词 | skill、自定义命令、`/init`、`/review` | 能发 |
| 面板 | 不带参数的 `/model`、`/config`、`/resume`，`/cd`，`/status` | 不发。有原生对应的打开 Phroura 的选择器（型号、强度、速度，同现在）；没有的行照常列出，但灰显，写"到终端里用"，选中时状态行说明，不插字 |
| 只在终端显示 | Codex、agy 的 `/status`、`/diff` 这类，输出不进记录 | 同"面板"，写"到终端里看" |

- 带不带参数会改变类别：`/model` 是面板，`/model <型号>` 交给模型选择器。
- Claude 的本地信息命令输出写进记录（`<local-command-stdout>`），Chat 看得到。所以 Claude 没有"只在终端显示"这一类，但会开面板或确认框的照样算面板。
- 类别的来源：
  - 内置命令一律查 proto 里每个 agent 的一张静态表，取自 S44 实测和 `swarm-reply.md` 的 Q1、Q3。表里记名字、类别、参数（无、可选、必填），以及 Codex 的 `available_during_task`。
  - skill、自定义命令、插件命令、MCP prompt 都算提示词。
  - Claude 的内置命令不在表里时按"直接执行"算：它的输出会进记录。万一它其实开了面板，后果是 `waiting` 加 `pasted`（背景里说过），比漏掉一个能用的命令轻。

### 3. 清单：新方法 `chat.commands`

- `chat.commands` 的参数是 `session`、`agent`，作用于这个会话当前的窗格（同 `chat.ready`）。
- 结果是一个列表，每项有：名字、类别、参数、参数提示、说明、来源，以及运行中怎么处理（`now` 立即执行、`queued` 入队、`no` 不能发）。另外标明清单是否完整，以及取自多久以前。
- 清单和文件名不进日志。
- **Claude**：
  - 由 Phroura 插件的模块取。一个插件只能有一个 hooks 模块，所以写进现有的 `context.ts`。
  - 在 `session.start` 和每批 `command.describe` 之后，合并 `$.command.list()` 和 describe 的 `argumentHint`、`isHidden`、`immediate`，去掉 `isHidden` 的，交给新的 `phroura commands`（stdin 是 JSON，用法同 `phroura context`，§7.5）。
  - `phroura commands` 写 `run/commands/<sessionId>`（0600，7 天后清理）。serve 按窗格里 Claude 的会话 ID 读。
  - `immediate` 为真的记 `now`，别的记 `queued`。
  - MCP prompt 只在 `list()` 里有，没有 describe，按提示词收。名字带的 ` (MCP)` 后缀实际怎么发，待验证。
  - 模块拿不到 `$.command`（Early Access 改了、旧版本）时什么都不报。
  - 没装插件、插件关着时没有清单，弹层只有一行"启用 Phroura 的 Claude 插件后可用"，点了打开设置里 Claude 的页。不退回 `stream-json`。
- **Codex**：
  - 内置命令用静态表。
  - skill 由 serve 用 agent 进程的环境（`CODEX_HOME`、`HOME`）和工作目录起一次 `codex app-server`，调 `skills/list`，取完就关。
  - 按 (`CODEX_HOME`, 工作目录) 缓存 60 秒，弹层打开时先给缓存，过期就在后台重取。
  - 不带 `--disable plugins`：插件自带的 skill 也要列出来，启动时连 GitHub 是 Codex 自己的行为，TUI 每次启动也一样。
  - 同名的 skill 只列胜出的那个（repo、user、system、admin 的顺序），写明范围。
  - 服务器上没有 `codex` 时只有内置命令（不变量 7）。
- **agy**：
  - 内置命令用静态表，包括本地命令和提示词类的系统命令（goal、compact、plan 等）。
  - skill 由 serve 用 agy 进程的 `HOME` 和工作目录跑 `agy -p /skills --output-format json`，按 (`HOME`, 工作目录) 缓存 10 分钟，弹层打开时在后台重取。
  - 去掉 agy 的 `/` 菜单不列的 skill：静态名单，1.5.20 是 `automation`、`migrate-agent-settings`、`migrate-workflows`，判断规则不明。
  - 不用 `acp`。
- **静态表随版本维护**：表里写取自哪个版本。agent 升级后表可能缺新命令，缺的只是不列、不能发（第 5 条按名单放行），不会发错。

### 4. 文件候选：新方法 `chat.files`

- serve 一个实现，三家共用。根目录是窗格里 agent 进程的工作目录。
  - 在 git 仓库里用 `git ls-files --cached --others --exclude-standard`，走 ADR-0121 的受控配置视图。
  - 不在仓库里就有界地遍历（深度和条目数都有上限），跳过 `.git`。
- 按输入的查询模糊打分，返回前 20 项和匹配位置，目录也列。
- 客户端每次按键停 100 ms 再问。serve 对同一个根目录的文件列表缓存 5 秒。
- 服务器路径一律用 `path`（不变量 1）。
- 插入的写法按 agent 分开：
  - Claude：`@相对路径`。有空格时写 `@"…"`，目录写 `@目录/`。
  - Codex、agy：只插相对路径，不带 `@`。有空白或反引号时用反引号括起来，同 DESIGN 里"插入到 Chat 输入框"的规则。写 `@` 只会触发它们自己的补全，对模型没有区别。
  - 选中的是图片、agent 又收附件（`ChatAttachments`）时，变成输入框上方的附件，不插字。附件本来就是服务器上的路径，`chat.send` 会单独粘贴它。

### 5. 发送

还是 `chat.send`，客户端发的就是框里的字。serve 改这几处：

- **`/` 改成按名单放行**：取第一个词当名字，查第 2 条的类别和第 3 条的清单。
  - 直接执行和提示词放行，面板和只在终端显示的报 `command`。
  - 不认识的名字：Claude 放行，它自己会写一行 Unknown command（第 6 条显示）。Codex、agy 报 `command`，免得 agy 把前缀模糊匹配到别的 skill。
  - Codex、agy 的 skill 要和清单里的名字完全一致。Claude 的 `!` 照旧拦。
- **Codex 的命令**：
  - 正文以命令开头时，serve 在命令名后面补一个空格：弹层开着时和弦没有反应。
  - 不收参数的命令带了参数报 `command`。
- **运行中**：
  - 按清单的 `now`、`queued`、`no` 放行。
  - Claude 的 `now` 立即执行，结果没有 `queued`，客户端写"已执行"。
  - Codex 只放行 `available_during_task` 的命令。含 `$skill` 的消息带 `running: "step"` 时报新的 `reason`：`turn`，客户端改用"这一轮之后"。插话会丢掉 skill 正文。
  - agy 运行中不发命令和 skill，报 `running`：`alt+m` 会让它们立即生效、把正在跑的命令转到后台。排到这一轮之后要走回车加尾随空格的另一条路，这一版不做。
- 面板类命令不再经 `chat.send` 发，背景里那几种 `waiting` 加 `pasted` 就碰不到了。`chat.send` 对它们的判断不改。

### 6. Chat 怎么显示

用户的那一行把命令和 skill 画成一枚标签（`/demo 参数`、`$demo`），引用的文件画成文件标签，注入的正文不显示：

- **Claude**：
  - 先解包 `<command-name>`、`<command-args>`，再看 `origin`。现在先看 `origin: human`，命令行会被当成普通消息原样显示。
  - `isMeta` 的展开正文不出行。
  - `<local-command-stdout>` 画成这一行下面的输出块。
  - `system/informational`（比如 "Unknown command: /dem. Did you mean /demo?"）画成一条提示。
  - `@` 读进来的 `attachment` 只画成文件标签，不显示内容。
- **Codex**：`UserMessage` 里的 `skill` 项画成标签，`<skill>` 正文照旧跳过。
- **agy**：`USER_INPUT` 里的 `<SKILL>` 和 `[Slash Command]` 画成标签，`<ADDITIONAL_METADATA>` 里引用的文件画成文件标签。
- 这些作为 `chat.rows` 用户行的可选字段（§6.13）。手机不认识就照旧只显示正文。

### 7. 手机

- 手机用同一套 `chat.commands`、`chat.files`、`chat.send`。
- 输入框的弹层另写进 DESIGN-mobile，排在桌面之后。手机先认第 6 条的新字段。

## 后果

- **协议**：
  - 新增 `chat.commands`、`chat.files`。
  - `chat.send` 的 `/` 改为按名单放行，Codex 补空格，新增 `reason` `turn`。
  - `chat.rows` 的用户行加可选字段。
  - 新增 CLI `phroura commands`（只给插件用，同 `phroura context`：不在线也退出码 0，不写进给 agent 的说明），`run/commands/` 和它的清理写进 §2。
  - §7.6 插件模块的说明跟着改。
  - 按 AGENTS.md 的顺序改：protocol.md → proto 和测试向量 → 两端 → Dart 客户端。
- **proto** 加三张内置命令表，取代 `ChatTerminalPrefixes` 里的 `/`。一致性测试守住每个 agent 都有表、表里的类别合法。
- **helper** 开始在用户的身份下起 agent 自己的二进制取清单：
  - `codex app-server` 每次连一次 GitHub，在 CODEX_HOME 下写 `.tmp/.staging/`，和 TUI 共用那里的 sqlite，不动 `config.toml`；
  - `agy -p /skills` 第一次运行会解出 builtin 目录、把 `settings.json` 重新格式化一遍（内容不变），不建对话。
  - 都只在弹层打开、缓存过期时跑。二进制不在就降级（不变量 7）。
- **Claude 的清单依赖 Early Access 的 `$.command` 和 `command.describe`**：它们改了，模块什么都不报，弹层退回"不可用"，不影响发送。
- **静态表要随 agent 版本更新**：过时只会少列，不会多发。发版前对比新版本的命令表，写进 PROGRESS。
- Chat 不再发面板类命令。`/model`、`/effort` 开头打开选择器的做法推广到所有"有原生对应"的命令。
- **DESIGN**：§9.20 加弹层、标签、灰显行和状态行的说明，§12 加测试。
- **守护**：
  - proto 的表和 protocol 的示例一致；
  - `chat.send` 对每一类、运行中的每种放行都有测试；
  - 面板类命令不粘贴；
  - 弹层开着时回车不发送；
  - 清单和文件名不进 serve 的日志（`TestSentinel*` 的思路）。

## 考虑过的其他方案

- **让 TUI 自己的弹层补全**（粘贴 `/` 后交给 TUI）：弹层截住按键，serve 核对不了输入框里的字，Chat 也没有清单可以显示。S44 的回车、和弦、尾随空格的各种情况都是这条路上的坑。
- **Claude 的清单用 `claude -p --input-format stream-json` 的 `initialize`**：要另起进程，缺 `cd`、`status`、`resume` 这些 TUI 专用的命令，还会跑用户配置的 SessionStart hook，其中包括 `phroura hook`。
- **文件候选用各家自己的搜索**（Codex 的 `fuzzyFileSearch`、agy 的索引）：三套实现、三种排序。只有 Claude 真的附上文件，一个 serve 实现就够了。
- **agy 用 `acp` 取清单**：每次新建一个空对话，会出现在用户的历史里。
- **Codex 带 `--disable plugins`**：不连 GitHub，但插件自带的 skill 列不出来。
- **面板类命令照发，再特殊处理 `waiting` 加 `pasted`**：serve 分不清"命令收下了、开着它的面板"和"字卡在输入框里"，Chat 也驱动不了 TUI 的面板，只有认得出骨架的提示框例外（ADR-0124）。
- **Codex、agy 也插 `@路径`**：会触发它们自己的补全，Codex 选中后本来就去掉 `@`。
- **agy 运行中用回车把命令排到这一轮之后**：可行，S44 测过，但要给 `chat.send` 加一条和 `alt+m` 并行的路。等用起来有需要再做。

## 待验证

| 级别 | 内容 |
|---|---|
| 1 | proto 的三张表和 protocol 的示例；`chat.send` 的名单放行、Codex 补空格、`turn`；`chat.files` 的打分和上限；`phroura commands` 写缓存 |
| 2 | 无窗口测试和截图：弹层的三种触发、筛选、灰显行、回车只插入；用户行的命令、skill、文件标签和 Unknown command 的提示 |
| 3 | 照 S44 的环境：真实 Claude 的插件报清单（含中途加 skill、MCP prompt 的名字），serve 起 `codex app-server` 和 `agy -p /skills` 取 skill，`chat.files` 在仓库里和仓库外，每一类命令经 `chat.send` 发出的结果 |
| 4 | Windows 真机：弹层的键盘和焦点、Chat 缩放下的观感 |
| 5 | 用户日常用一段时间，看静态表漏了哪些常用命令 |
