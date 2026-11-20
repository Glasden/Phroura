# 架构决策记录（ADR）

每份 ADR 记录一个已经做出的决定：为什么这么选、放弃了什么、带来什么后果。它们的作用是让人和 agent 不再反复推翻已经论证过的结论。

## 规则

- ADR 一经采纳就不再修改正文。要改变决定，就新写一份 ADR，并把旧 ADR 的状态改为"已被 ADR-xxxx 取代"。只改了一部分的，状态写成"已采纳（某某一条已被 ADR-xxxx 取代）"。
- 状态只有四种：**提议**、**已采纳**、**待验证**（依赖 `docs/PROGRESS.md` 里的某个 spike）、**已被取代**。
- spike 有结论后，把 ADR 从"待验证"改为"已采纳"，或者写新 ADR 取代它；结论写进 `spikes/<名字>/README.md`。
- 文件名 `NNNN-<英文短名>.md`；正文按"背景、决定、后果、考虑过的其他方案"四节写。

## 索引

| 编号 | 决定 | 状态 |
|---|---|---|
| [0001](0001-stack-and-platform.md) | 技术栈和平台：mygo 原生 UI 加官方终端插件；SSH 用 x/crypto/ssh 在进程内建立并复用；只做 Windows | 已采纳 |
| [0002](0002-tmux-sessions.md) | 会话保活交给服务器上的 tmux，左栏的一个会话就是一个 tmux session | 已采纳（"新建和恢复"一条的执行方式已被 0006 取代，"推荐的 tmux 配置"的写入方式已被 0007 取代） |
| [0003](0003-helper-channels.md) | 服务器上部署 helper：agent → 终端走 streamlocal 反向 socket，终端 → 服务器走常驻的 serve；协议规格见 `docs/protocol.md` | 待验证（S3 的 E-3；S1 已通过，Codex、Claude Code 沙箱已实测） |
| [0004](0004-visual-system.md) | 视觉体系：浮岛布局加 agent 动态抽屉，窑红只表示"需要你处理"；三层 token；内嵌 Inter 和 JetBrains Mono；界面做中英双语；细则见 `docs/DESIGN.md` | 已采纳 |
| [0005](0005-reconnect.md) | 断线自动重连：指数退避（1 秒起、上限 30 秒）、30 分钟后放弃，都可以配置；只重试认证之前的网络层失败；断线期间丢弃输入 | 已采纳 |
| [0006](0006-launch-commands.md) | 一键新建和恢复用设置里可配置的启动命令，在会话的登录 shell 里像用户输入一样执行；认 agent 靠进程树；会话记录目录由终端给 | 已采纳（"启动命令可配置"一条里的默认命令已被 0009 取代） |
| [0007](0007-tmux-config-setup.md) | 推荐的 tmux 配置由终端经 `phroura setup --tmux` 代为写入（标记块、不覆盖用户已有的设置、写完立即生效），状态以服务器上 tmux 的有效值为准 | 已采纳（"在卡片上同意"已被 0010 取代） |
| [0008](0008-rename-phroura.md) | 产品改名为 Phroura（φρουρά，守望）：界面写 Phroura，技术名一律小写 `phroura`，会话名前缀 `ph-`；不写迁移代码，旧版的部署手动清理一次；0001–0007 正文里的 glaterm 按 0008 的对照表理解 | 已采纳 |
| [0009](0009-agent-adapters.md) | agent 适配器：kind、helper 能力接口、终端外观集中成三张编译期的表，每个 hook 来源一张事件表；Codex 改用 hooks（只追加、只读查信任），notify 作后备；pi 为第三个 agent；Gemini 冻结为只识别 | 已采纳（"不写卸载代码"已被 0010 取代；后续批次里 agy 的一条和 Gemini 的去留已被 0061 取代） |
| [0010](0010-setup-preview-remove.md) | 首次设置的写入放进设置页：报告带上精确的变更（只含 Phroura 自己的文本），可以一键撤销（只删 Phroura 写的部分）；JSON 只插入不重排；PATH 也交给 helper；setup 可以只处理一个 agent | 已采纳（"看过变更后才执行"在 agent 页放宽为一点就看全，见 0064） |
| [0011](0011-codex-sandbox-rules.md) | 为 Codex 启用 Phroura 时一并写 `rules/phroura.rules`（整文件归 Phroura，撤销即删），用 `prefix_rule` 让已实现的 agent 子命令在沙箱外执行；放行表由测试和命令表绑定，`secret` 永不放行 | 已采纳（收录标准已被 0016 部分取代） |
| [0012](0012-unknown-host-key.md) | 未知主机密钥：用户发起的首次连接弹确认框，信任后按 OpenSSH 格式追加进 known_hosts；`StrictHostKeyChecking yes` 的主机不问；已变更的密钥永不放行 | 已采纳 |
| [0013](0013-terminal-search-tmux.md) | 终端搜索在 tmux 的 copy-mode 里做（`tmux.search`），因为备用屏上插件只搜得到当前屏；普通 shell 仍用插件的搜索；去掉大小写开关 | 已采纳 |
| [0014](0014-right-pane-auto-show.md) | 右栏自动显示项目文件夹和变更（两个开关，默认开）：不动焦点和布局，只在用户没有主动选中别的内容时切换标签，一段改动只显示一次；差异视图跟随会话的工作目录，`git.worktrees` 列出并切换 worktree | 已采纳 |
| [0015](0015-pane-groups.md) | 分屏用窗格组：分割树的叶子是一组会话，每组一条标签条、一个显示中的成员，窄时收成图标，不做组里套组；一个窗格一个 tmux session；成员都有 PTY，超出 `MaxSessions` 显示名额不足而不是已结束；硬下限 48×16 | 已采纳（显示模式和平铺已被 0017 部分取代） |
| [0016](0016-agent-spawn.md) | `phroura spawn`：启动走通道 A 和卡片，等结果用只读服务器文件的 `join`；启动命令只来自本机预设，`exec` 和 `tui` 两种模式；默认确认、可按预设免确认；默认不改布局，用户打开开关才自动并排；核心不认 kind，调用规则归用户的 skill | 已采纳（`--split` 和卡片按钮已被 0017 取代，"预设是一整行命令"已被 0018 扩展） |
| [0017](0017-pane-views.md) | 窗格组有标签、总览、并排三种显示模式，右上角切换，并排是组内固定网格、放不下的留在标签条上，取代平铺；总览的状态只说信号能确定的事（已回复不叫已完成）；子 agent 自动分屏只由一个设置项决定，删掉 `--split`；Codex 加 `PreToolUse` 报提问框 | 已采纳（"设置页通用的布局分组"一句已被 0018 取代） |
| [0018](0018-subagent-settings.md) | 设置页的"子代理"分组：总开关（`cause=off`，skill 自门控，不写服务器）；结构化预设（终端侧编译，系统提示词走文件）；按调用方的可见性（取快照，不是权限边界）；隐藏底栏；同时运行上限和自动关闭 | 已采纳（"model 自由文本加静态建议"已被 0073 取代） |
| [0019](0019-close-ended-child-tabs.md) | 子 agent 的会话结束时自动关掉它的标签（设置，默认开）：不移动键盘，键盘所在的成员、卡片或搜索条开着时会收掉组的成员留给用户关；组收掉不算用户关闭；普通会话仍按 ADR-0015 | 已采纳 |
| [0020](0020-close-to-tray.md) | 关闭窗口时询问（默认）、直接关闭或最小化到托盘：托盘图标只在窗口隐藏时存在，建不出图标就退回最小化；退出路径不询问，隐藏时被别的程序关闭就真的关闭；agent 不能把窗口带回来 | 已采纳（"托盘图标只在窗口隐藏时存在"已被 0075 取代） |
| [0021](0021-single-instance.md) | 单实例：一个数据目录一个实例，再次启动把已有窗口带回来，参数不生效；新实例开窗前等上一个实例清理完 | 已采纳 |
| [0022](0022-release.md) | CI 和发版：产物由 `mygo build` 构建（安装包加 zip），版本号只在 `mygo.json`，tag 触发、建 draft Release，人工发布；暂不做代码签名和应用内更新 | 已采纳 |
| [0023](0023-chat-view.md) | Chat 视图：同一个 TUI 进程原地换显示，不用 Agent SDK；serve 解析 transcript、按位置推送；提示框裁剪真实的终端视图内嵌；Claude 加 `PermissionRequest`；不只按 `type` 分类；回复可渲染 Markdown 但不加载图片；跨屏复制不许静默丢内容 | 待验证（S9、S10 已通过，余项见 ADR 的表；发送的条件 1 和 3、提示框的开关和焦点已被 0034 取代；入口要有记录的条件对 agy 已被 0062 放宽） |
| [0024](0024-chat-model-picker.md) | Chat 的模型和思考强度选择：选择器在 Chat 里，命令照常发给 TUI（只发固定的别名和级别）；输入框里的 `/model`、`/effort` 改为打开选择器；发出后等记录里的结果，期间读屏、认出无 hook 的确认框就嵌入；当前值由 serve 从记录解析 | 已采纳 |
| [0025](0025-chat-attachments.md) | Chat 的附件：按钮、粘贴、拖放加入，加入就传到 `~/.phroura/uploads`；发送时每个路径单独粘贴、排在正文前面，相邻两步隔 50 ms；已发消息去掉开头的 `[Image #N]` | 已采纳（图片附件的节奏已被 0042 取代） |
| [0026](0026-chat-turns-zoom.md) | Chat 按回合和段折叠工作过程：一个回合是用户消息、过程、最终回复三行，过程里两段正文之间的思考和工具收成一段；结束后过程收成一行（用户动过或不在底部时不收）；测高度加裁剪的动画；复制按钮挪到消息下面，列宽 840；整窗缩放，Ctrl+= 在哪里都是整窗 | 已采纳（"点开时不滚动"已被 0028 取代；整窗缩放已被 0029 分成三处） |
| [0027](0027-outcome-delegation.md) | 以结果为中心的委派：父 agent 写简报（结果、可写范围、验收命令），拿回声明和事实分开的结果信封；名字是唯一句柄，`delegate`/`send`/`await`/`status`，发起即等待、由自己启动的进程唤醒；同一对话续接（先关掉再开，R1 通过后原地重启）；打断只发 running 时的 Esc；harness 差别只进 ADR-0009 的能力表，核心不认 kind；不放宽不变量、不改 hook | 待验证（W1、W2、F1、G1、R1、R2、S-stop） |
| [0028](0028-chat-reading-details.md) | Chat 的阅读细节：用户点开的折叠长大时列表滚到刚好露出它（底部的最后一行照常跟随）；段展开后放进最高半个列表的滚动窗口，边缘渐隐；复制行下面的回合间距收小；列表文字加 0.05 em 字距，等宽字不加；"回到最新"悬停时保持不透明 | 已采纳（字距已被 0029 取代） |
| [0029](0029-zoom-areas-chat-font.md) | 界面、终端、Chat 各自缩放：界面是整窗缩放，终端字号和 Chat 的 token 按"自己的缩放 ÷ 界面缩放"折算；按键调焦点所在、滚轮调指针下的区域；Chat 可单独选字体（缺省跟随界面）；去掉 Chat 的字距 | 已采纳 |
| [0030](0030-codex-chat-model-picker.md) | Codex Chat 的模型与思考等级取自模型目录，以 TUI 的 `/model` 命令原地切换，等 rollout 确认。Ultra 是一个等级 | 已采纳 |
| [0031](0031-git-panel.md) | Git 面板：分四个阶段（看全、本地的写、分支和 worktree、同步），不做合并变基和冲突；提交图就是历史列表，可放大到全窗口；读不执行仓库配置的程序，写只由用户的点击发起、按用户的 git 环境执行、经固定的命令表和作业；写不进通道 A；丢弃等毁数据的动作必经确认 | 待验证（阶段 1、2 已落地；G-auth） |
| [0032](0032-sidebar-projects.md) | 左栏改为用户维护的项目列表：项目是一个文件夹，只有用户能加、置顶、拖动排序、移除；会话按 `session_path` 归入最深的项目，不存成员，改项目不碰会话；其余的会话归默认折叠的"其他会话"，折叠的标题显示最急的状态；新建弹出层的"目录"改为"项目"；升级后一次性导入现有分组 | 已采纳（"拖动"一条已被 0033 取代；候选不含临时目录、列表限高见 0085） |
| [0033](0033-projects-pin-from-menu.md) | 项目只从标题行的菜单置顶、取消置顶，置顶区内的顺序用菜单的上移、下移调；标题行不能拖动 | 已采纳 |
| [0034](0034-agent-self-state.md) | agent 自己记的状态是第二个状态来源：serve 读 Claude 的 `sessions/<pid>.json`，随快照、`chat.prompt`、`chat.ready` 到终端，和 hook 按后到的为准合并，不发通知；发送认两种来源的 `idle`，服务器在粘贴前再读一次；提示框开没开由状态定，没有 hook 的对话框和 Submit 页都能嵌入；输入框里留着的字先用一次 Ctrl+C 清掉再发 | 已采纳 |
| [0035](0035-browser-control.md) | 浏览器控制经终端里的 CDP 网关：agent-browser 原样跑在服务器上，经 SSH 反向转发连网关，agent 用包装命令 `phroura browser` 调它；网关只给它看自己的标签、逐条过滤方法；标签的控制权在 agent 和用户之间切换，用户驱动时命令报错、事件不外传；每个会话确认一次，局域网地址另行确认 | 待验证（S19 已通过；已实现，真机手动走过，余项见 PROGRESS） |
| [0036](0036-dev-update-channel.md) | 开发通道：`scripts/publish-dev.sh` 在开发机上构建已提交的 `main`、用仓库外的密钥签名，放进服务器的 `~/.phroura/updates/`；只有它构建的终端带这个通道，经现有 SSH 连接的 SFTP 取回（`mygo.Updater.SetSource`），签名由 mygo 校验、不能降级；只自动检查，点了才安装并重启；发布版不带 | 已采纳 |
| [0037](0037-claude-statusline-model.md) | Chat 的模型和思考强度可以取自 Claude 的状态栏输入：setup 可选地把 `statusLine` 包一层 `phroura statusline`（管道透传，原命令仍由 Claude 的 shell 执行，撤销按固定前后缀还原）；helper 变了才经 `agent.model` 报；终端和记录按到达先后逐字段合并 | 已采纳 |
| [0038](0038-chat-context-ring.md) | Chat 底部的上下文圆环：用量由 serve 从记录解析（`chat.rows` 的 `context`），窗口大小是模型设置的字段 `window`（Claude 来自状态栏或 mod，Codex 来自记录）；Claude 的自动压缩阈值由可选、默认不装的 Phroura mod 取 `$.session.usage` 的 `autoCompactThreshold`，经 `phroura context` 和 `agent.context` 报，Codex 不画刻度；整圈是模型窗口还是压缩窗口由新开的"Chat"设置分组决定；压缩后用量先清空；不用窑红 | 已采纳（V3 由 spike S20 验证，未信任的工作区和组织策略两种情形除外；V5 的第 2 级已看过；V1、V2、V4 和 V5 的第 5 级待验证） |
| [0039](0039-chat-changes-images.md) | Chat 的变更总结卡片和读图预览：回合结束时按记录里的改文件调用列文件和增删行数，"查看变更"和点文件行都交给右栏的变更标签，不做撤销；agent 读到的图片取自记录本身（新方法 `chat.image` 分块取），显示在段的标题下面，点开铺满窗口；Codex 补 `FileChange`、`ImageView` 两种行；"Chat"分组两个默认开的开关 | 已采纳（第 4、5 级待验证） |
| [0040](0040-chat-last-turn-changes.md) | 右栏的"上一轮"：最新的变更卡片打开最近一个改过文件的回合的改动（卡片列的文件，从回合开始前到现在），更早的卡片照旧打开工作区；回合开始前的内容由 serve 从记录推出（Claude 取 `originalFile`，Codex 从现在的文件反向撤销 hunk，推不出就标"无法比较"），新方法 `chat.turnChanges`、`chat.turnFile` 按记录定位、不靠订阅；"对比的版本"加"上一轮"，只看不写，跟着最新的回合走，agent 不能带进带出 | 已采纳（Codex 的第 5 级、第 4 级的观感待验证） |
| [0041](0041-chat-user-images.md) | Chat 里用户自己的图片：输入框的图片附件点开是同一个全窗口浮层，直接用本机解好的位图；用户消息里的"N 张图片"换成缩略图，取自记录（`chat.image` 省略 `toolId`），按上一帧的宽度只排一行、其余折进"+N"；Codex 的 `local_image` 只记路径，是唯一按路径读服务器文件的例外；不受读图开关管 | 已采纳（字体和缩放的观感待验证） |
| [0042](0042-chat-image-wait.md) | Chat 发图要等 Claude 收下：每贴一个图片路径就问 `chat.ready`（`images`），输入框里的 `[Image #N]` 够数才粘贴下一步；20 秒等不到、或者认不出输入框就停下，交给用户；只等扩展名是图片的附件，Codex 同步收下不用等 | 已采纳（发送期间转圈的观感待看） |
| [0043](0043-agent-usage-status-bar.md) | 状态条显示 agent 的额度用量：只读现成的数、不碰凭据，账号按配置目录区分；Claude 由 `phroura statusline` 把 `rate_limits` 写进 `run/usage/`，Codex 由 serve 读记录结尾的 `token_count`；终端经通道 B 的 `usage.read` 每 60 秒和回合结束后读一次；状态条右侧每种 agent 一段，细条加刻度和百分比，重置时刻和偏差在悬停说明里，90% 起 `Warning`、不用窑红；"agent"分组一个默认开的开关 | 已采纳（第 4、5 级待验证） |
| [0044](0044-native-subagents.md) | Claude Code 原生的子代理和工作流：保留、不禁用；只读地显示在 Chat 里（`Agent` 行、`Workflow` 卡片、点开看代理的记录），左栏写"后台 N"；状态由 serve 读 Claude 自己的文件（`meta.json`、记录、`journal.jsonl`、结束时的汇总），不加 hook、不改用户设置；`chat.rows` 加 `agents`，`chat.subscribe` 认子代理记录的路径，`session.status` 加 `background`；Claude 的 hook 丢掉带 `agent_id` 的事件（`PermissionRequest` 除外） | 已采纳（S21 没跑的几项和第 4、5 级待验证；"不加设置项"已被 0060 取代） |
| [0045](0045-delegation-cards.md) | Chat 里的委派卡片和子代理结果条：`phroura delegate` 的每一轮在发起的那次调用下面有任务卡（名字、预设和模型、简报开头、可写范围、验收命令、活的状态），在带回它的后台任务通知处有结果卡（结论、自述和事实分开、检查、改动、越界）；原生子代理不加卡片，带 `<result>` 的通知升级成结果条；按 Claude 的后台任务 id 精确对上（命令从 fd/1 读出、记进轮次目录的回执和 `announced`），不加 hook；`chat.rows` 加 `delegations`，`Bash` 结果的 `ref` 带任务 id，通知带 `toolId`、`ref`、`task`；命令另写 `brief.md`、`result.json`；按钮只做用户的事 | 已采纳（第 5 级待验证） |
| [0046](0046-native-result-cards.md) | 原生子代理和工作流的结果卡：带回结果的后台任务通知从结果条换成小卡片（头部同委派的结果卡，身体只有结果）；子代理的结果按 Markdown 显示并折叠，工作流的结果不认字段、只按 JSON 语法读成大纲（截断的读到断开处为止，不是对象或数组时退回纯文本），上面一行阶段和出错数；`agents.workflows` 加 `file`（汇总文件的路径，serve 拼出），给"完整结果"打开文件查看器；替换 ADR-0045 的结果条 | 已采纳（第 4 级；第 5 级待验证） |
| [0047](0047-mobile-client.md) | 手机端：只做 Android，Flutter 加纯 Dart（dartssh2），手机自己 SSH 到服务器运行 `serve --stdio`，不启动通道 A、不部署 helper；只做 Chat（会话列表、读、发送、通知）；前台服务保持连接，按观察到的状态转移发本地通知，先只有 Claude；serve 新增 `chat.send`、`chat.interrupt`；Dart 客户端是协议的第二份实现，不变量 2 相应改写 | 已采纳 |
| [0048](0048-mobile-visual-direction.md) | 手机端的视觉方向：三个方向的样稿里选了分诊台，首页按“谁在等你”排（在等你的、正在工作、停下来的），在首页就能答；对话通栏阅读，等你处理时底部升起面板；颜色、字体、图标和“窑红只表示需要你处理”沿用桌面；完整设计和 `docs/DESIGN-mobile.md` 还没做 | 已采纳（首页、浮层和材质已被 0049 取代） |
| [0049](0049-mobile-tabs-liquid-glass.md) | 手机端改为三个页签（消息、动态、项目）加流体玻璃：消息页像 IM，列出服务器上所有 tmux 会话，在等你的置顶并展开成卡片，其余按回合级事件排、手指在列表上时不重排；对话页参考 ChatGPT，顶部切换“对话 / 动态”（逐步过程）；A 的动态条浮在导航上、在对话里变成输入框上的胶囊；回答先选再确认；玻璃只用在浮在内容上的一层，玻璃上只用两级最亮的文字色，等你处理的玻璃用窑红高光，有不透明的退路；默认深色；手机新增材质 token，颜色仍取桌面的语义层 | 已采纳（第 6 条的材质组成已被 0051 取代） |
| [0050](0050-mobile-send-and-answer.md) | 手机端的发送和作答：serve 在服务器上做完检查、粘贴和回车（`chat.send`、`chat.interrupt`），文字规则放进 proto 共用；`chat.prompt` 加可选的 `content`，回提示框那几行的带样式文字、令牌和认得出时的选项（`form`）；`chat.keys` 只在 agent 自己说在等、屏幕还是令牌那一屏时发白名单里的键，不收文字，"写别的回答"是 Esc 加正常发送（后由 0083 改为填进框自带的输入栏，Esc 加发送只作退路）；同一窗格同一时间只有一个 serve 在发（`run/chat/` 的锁）；桌面的提示框仍内嵌真实终端，发送以后再换到 `chat.send` | 已采纳 |
| [0051](0051-mobile-bevel-glass.md) | 手机端的玻璃定为立体（spike G1、G2 的结论）：体只轻轻模糊、透过约三分之一，背后的字是一层淡影；最外 3.4 pt 是向内折射的透镜，显示玻璃正中下面的东西；边缘一层暗而软的光，随手机倾斜，不画描边；强玻璃只加密度，选中项切换时升起成清澈的透镜；浮层的玻璃放进一个 `BackdropGroup`、整组一个着色器（最多 8 块），逐块滤的画法不用；退路只有不透明一档，不保留“模糊加高光” | 已采纳（第 4 级；消息页 144 Hz、浅色真机等待验证） |
| [0052](0052-codemode-turns-and-cards.md) | Claude Code Mode 下的回合和卡片：后台代码把空闲的 agent 叫醒算新回合（`notice: "wake"`，取自 `turnOrigin: "system"` 的 meta 记录），变更卡片各算各的；代码分派的原生子代理按 `meta.json` 的 `enclosingToolUseId`（`scriptToolId`）跟着外层 `REPL` 调用；代码里跑的 `phroura delegate` 对不上任务 id，回执的 `caller` 记下命令开始的时刻，Chat 把对不上的轮次放在那之前最后一次调用处，近似、可能差一段 | 已采纳（第 2 级；第 4、5 级待验证） |
| [0053](0053-mobile-live-data.md) | 手机端的真实数据：serve 给回合摘要（`turns.subscribe`，最近 5 个回合怎么开始、怎么结束、回复开头、步数、改动和此刻的一步；后台只发回合级的变化，前台连每一步），“一轮结束”的通知正文取自它；项目列表手机自己维护，不和桌面同步，添加时给出会话和 agent 对话的目录作候选；连接留在前台服务的 isolate，换算在界面一侧 | 已采纳（连接放在哪个 isolate 已被 0058 取代） |
| [0054](0054-open-in-chat.md) | 打开会话时默认显示 Chat："Chat"分组一个默认关的开关；用户打开会话时已有入口就直接进 Chat，新会话等 agent 报出记录再切，只切一次，15 秒内、标签还开着、期间没往终端打字也没自己选过才切；没有适配器的 agent 报不出记录，自然不生效；已开着的标签和启动时恢复的不变 | 已采纳（第 4、5 级待验证；等的对象已被 0062 扩成"入口出现"） |
| [0055](0055-mobile-attachments.md) | 手机端的附件：输入框的“+”原地展开一块小玻璃（拍照、照片、文件），只用系统自己的页面、不申请权限；拍照和照片在手机上重新编码成长边 2048 的 JPEG、转正、去掉全部元数据，文件原样；加入就经前台服务的 SFTP 传到 `uploads/`，离开对话页时没发的删掉；用户气泡里显示发出的图片 | 已采纳 |
| [0056](0056-mobile-model-picker.md) | 手机端的模型选择：收起的短胶囊和展开的两行输入框，强度滑条加表单，serve 按固定的表发命令 | 已采纳 |
| [0057](0057-mobile-live-turn.md) | 手机端进行中的回合：对话一侧只留最近一段说明，新的换掉旧的，换掉的在动态一侧点开看全文；回合最下面一行写此刻的一步（还没有结果的工具调用、“工作中”、在等委派、在等你），取自这个回合自己的行，不取 `turns.subscribe` 的 `step`；输入框上面“此刻在做什么”的胶囊去掉；回合结束时活的一行换成回复上面的“已完成” | 已采纳（第 2 级；真机没看） |
| [0058](0058-mobile-link-isolate.md) | 手机端的连接挪进后台 isolate：Android 上前台服务的 isolate 和界面同在主线程，`Link` 的解密和 JSON 占帧时间；`Link`、桥、通知的时机和文案放进服务 isolate spawn 出来的 isolate，给界面的消息直接发到界面的端口；服务 isolate 只留要插件的事（读私钥并交给连接 isolate、发通知、连接记录），只收小消息；连接 isolate 盯着服务 isolate，没了就自己收尾 | 已采纳（第 4 级；锁屏保活、通知待复测） |
| [0059](0059-writable-files.md) | 文件浏览和查看器可写：新建、重命名、删除、改权限、编辑保存、多选、移动复制、上传到当前目录；只由用户的点击和按键发起，不进通道 A；内容走 SFTP，递归的删除和复制走通道 B 的 `fs.run` 作业；删除永久、必经确认并核对种类；编辑要点一下才进入，保存前按内容哈希比对、原地写、未保存的缓冲区只因用户选择而丢掉 | 已采纳（第 4 级；拖放和粘贴上传真机没看） |
| [0060](0060-chat-card-levels.md) | Chat 里子代理和委派卡片的显示档位："对话里的卡片"下两个分段控件，子代理和工作流（不显示、一行、精简、完整，缺省一行）、委派（一行、精简、完整，缺省精简，不给不显示）；精简就是完整卡片收起后只留头和一行要点（委派结果只留测得的事实），卡片头一个箭头在两者间切换；一行是折叠的标题，派出时同类合成一行、行尾是活的汇总状态，带回时名字各跟自己的结论；改档位清掉手动的展开；取代 ADR-0044 的"不加设置项" | 已采纳（第 2 级；Windows 真机没看） |
| [0061](0061-agy-adapter.md) | agy（Antigravity CLI）是第四个 agent：hook 只订阅 `PreInvocation`、`Stop`，命令外包一层固定的 `{}` 回复，不变量 6 不放宽；等批准和取消由 serve 读屏得出（自述状态），可选包装 `statusLine` 换及时的状态和通知；Chat 读 agy 自己写的 `transcript_full.jsonl`，不读 SQLite，工具调用按步骤下标配对；只发给空闲的空输入框；Gemini 保持只识别 | 已采纳（第 3 至 5 级和 V1–V7 待验证；"第一条消息要在终端里发"已被 0062 取代，附件和用户行的图片见 0063） |
| [0062](0062-chat-before-record.md) | 还没有记录的 Chat：对话从第一条消息才开始的 agent（`AgentSpec.ChatBeforeRecord`，只有 agy）在自述有状态、没有对话、这个进程没报过记录时，桌面和手机都给一个空会话样子的 Chat，不订阅，可以发第一条；记录报出后同一个 Chat 接着读，不清空、不取消路上的发送；同一个进程报过记录后读不到锁不算回到没有对话，换了进程才算；"打开会话时显示 Chat"等的对象扩成入口出现；重启后不恢复；不改协议 | 已采纳（第 2 级；第 3 级只到 helper 已有的读屏夹具，第 4、5 级待验证；不给 Codex 入口的两处已被 0082 取代） |
| [0063](0063-agy-attachments.md) | agy 的附件：agy 声明 `ChatAttachments`、`ChatImageWait`，新增 `ChatImageNames`（等哪些扩展名）和 `ChatAttachmentsNeedText`（带附件就要文字，只有附件时 agy 按回车什么都不发）；serve 数 agy 输入框上边线紧上方的附件行当图片占位，发送前那里有附件算草稿；`chat.ready` 带 `images` 时不再查空输入框；`USER_INPUT.media` 里 png、jpeg、gif、webp 算用户行的图片，`chat.image` 读 `.user_uploaded` 下的副本；桌面和手机带附件没字时不能发、占位说要配一句话；手机的"+"只给能带附件的 agent | 已采纳（第 3 级，第 4、5 级待验证） |
| [0064](0064-agent-setup-changes-fold.md) | agent 页的变更按文件折叠、默认收起：文件那一行留路径和改在哪，右端"查看"展开这个文件的全部变更；建删目录和撤销保留的说明不折叠；按钮的无障碍名带块名和路径；展开状态只在内存里；终端页不变；ADR-0010 的"看过变更后才执行"在 agent 页放宽为一点就看全，`--expect` 不变 | 已采纳（第 2 级；Windows 真机没看） |
| [0065](0065-agy-delegation.md) | agy 接入委派：声明 `Spawn`，`tui` 子 agent 用 `-i` 带首条 prompt，回合只靠已装的 `PreInvocation`、`Stop` 两个 hook，适配器在写 spawn 事件前读记录补全回复和"唤醒的回合接着上一回合"；`exec` 读 `--output-format json` 的一行结果；没有系统提示词参数，serve 把它放进第一条消息（`SpawnSystemInPrompt`），续接不再放；当协调者用后台唤醒（`WaitBackground`）；等批准、提问、Esc 和打断这一版不声明；caller 取 `ANTIGRAVITY_CONVERSATION_ID`，没有任务 id | 已采纳（第 3 级；V4 只到单元测试和唤醒实测，第 4、5 级待验证） |
| [0066](0066-spawn-allowed-places.md) | 子 agent 目录的"总是允许"：派活卡片因为目录不在父会话的仓库里而出现时，多一个"总是允许这个仓库"，只免目录这条下限；按（ssh 别名，git common dir）记进 `settings.json` 的 `subagents.allowedPlaces`，含仓库的所有 worktree，不在仓库里的记目录本身；对这台服务器的所有会话生效、重启后仍有效，设置的子代理页列出和移除；读不懂的条目不当作允许、原样保留；`agent.checkCwd` 加可选字段 `repo` | 已采纳 |
| [0067](0067-subagent-panel.md) | 右栏的子代理面板和标签条上的胶囊：右栏新增每会话一个的"子代理"标签，分"运行中""已结束"两组列原生子代理、工作流和委派；子代理的记录从中栏原地替换挪到这个标签里（取代 ADR-0044 第 3 步）；窗格标签条上分支之前一个胶囊汇总，点了打开标签；数据走新的 `subagents.subscribe`（只带快照，不读行），快照的子代理和工作流加 `startedAt`、`endedAt`；只由用户打开 | 已采纳（第 2 级；SSH 集成和 Windows 真机没跑） |
| [0068](0068-mobile-session-lifecycle.md) | 手机端能从项目新建、恢复、关闭会话：桌面把启动和恢复命令、记录目录同步到服务器的 `launch.json`（`launch.set`、`launch.get`），手机只说起哪个 agent，命令和名字由 serve 拼（`launch.start`）；四种 agent 都做；关闭只在对话页菜单里，确认框倒计时 5 秒，带快照里的身份 | 已采纳（L1 已验证；L2、L3 待验证） |
| [0069](0069-hook-state-on-disk.md) | Codex、pi 的 hook 把状态写进 `run/hookstate/<pid>.json`，serve 按进程树把它放进快照，客户端照自述状态用（不发桌面通知，不参与发送的放行）；手机上 Codex、pi 因此有状态和通知，Codex 有 Chat，第一条消息之前也能发 | 已采纳（V1 已验证；V2 待验证；第 3 节"桌面不做第一条消息之前的 Codex Chat"已被 0082 取代） |
| [0070](0070-taskbar-badge-follows-sessions.md) | 任务栏圆点跟着左栏的标记走：取所有会话里最高的一档，有待处理请求或 agent 在等你是窑红圆点加点亮的火焰，只剩"有更新"是灰圆点、火焰不变；断线时等你不算、有更新照算；"看过"改成和通知同一个判断，窗口不在前台时显示着的会话跑完一轮也算有更新；快捷方式启动和钉住的按钮不跟窗口图标，圆点是任务栏上唯一可靠的信号；不加闪烁 | 已采纳（第 2 级；Windows 真机待验证） |
| [0071](0071-opencode-chat.md) | OpenCode 的 TUI 和桌面 Chat 共用服务会话，插件报当前窗格的对话，helper 通过 API 和 SSE 读写 | 第 5 级通过（OpenCode 2.3.0，显式回环服务和模拟模型；"打开会话后才有入口"已被 0076 取代） |
| [0072](0072-pi-chat-extension.md) | Pi 的 Chat 通过 `phroura setup` 安装的扩展提交文字，桌面和手机共用 `chat.send`，活动叶节点决定显示的历史，Chat 和终端共用一个 Pi 进程 | 已采纳（Windows E2E 通过，手机真机待验证） |
| [0073](0073-preset-model-catalog.md) | 预设的模型和思考强度从服务器读目录：新的通道 B 方法 `agent.models`，按 kind 读，不绑定会话（Codex 的模型缓存或内置目录，agy 的 `agy models` 按系列合并，Claude 是固定别名加 `.claude.json` 的额外选项），回复不按请求顺序（`Request.Defer`），不取登录 shell 的环境；编辑器打开时取、按连接缓存；模型改成下拉，留"自定义…"，取不到时退回静态建议；强度只列所选模型支持、模板认得的档位，换模型不支持时回到跟随配置；目录不进 `ResolvePresets` | 已采纳 |
| [0074](0074-mobile-search.md) | 手机端的搜索：主页搜开着的会话、历史标题和所有对话的内容，会话菜单里搜这一段对话；在服务器上搜，新增 `chat.search`（绑在订阅上）、`sessions.search`（候选同 `sessions.list`，按修改时间分段），`chat.history` 加 `after`；只匹配 serve 会发出的行，字面、简单大小写折叠，`conversation`/`all` 两档；有界、延后回复、新的取代旧的；跳到加载范围外时换成命中附近的一段；关掉的对话只读查看、菜单里恢复；这一版不搜 pi、OpenCode | 已采纳 |
| [0075](0075-tray-icon-always.md) | 托盘图标常驻：从窗口建好起一直在，窗口关闭时移除（取代 0020 的"只在隐藏时存在"），ID 不变；左键把窗口带到前台，右键是显示和退出，退出不问关窗设置；菜单随语言重建；启动时建不出只记日志，关进托盘时再试，仍不行退回最小化；不加开关，显示与否交给 Windows 的托盘设置 | 已采纳 |
| [0076](0076-opencode-chat-before-session.md) | 新开的 OpenCode 停在首页也给 Chat 入口：插件在首页（按键层 `base`、有焦点输入框）报 `idle`、不报会话，OpenCode 声明 `ChatBeforeRecord`，同一进程回到首页时 Chat 回到空会话；不带 `agentSessionId` 的 `chat.send` 由 serve 交给插件，插件写入焦点输入框（替换草稿）、执行 `prompt.submit`，TUI 用自己选的 agent 和模型建会话，切过去才算发出；首页不中断，手机不做 | 已采纳（第 3 级；Windows 真机待验证） |
| [0077](0077-delegation-handoff-and-cards.md) | 委派的交接和结果卡补齐：卡片待处理时留交接记录，带请求 ID 的 `phroura wait` 对委派补写回执和简报、以 `next: phroura await` 结尾，不跑 check、不等结果（修订 0027 的"wait 保留原输出"）；结果卡的 `changes` 加 `root`、合计、`othersWrites`、`sharedWith` 和超出的个数，点文件按工作树的根拼原始路径；派发卡片列出 writes 和 checks；结果卡和面板按 spawn ID 认子会话，面板取同名里最后开始的一轮，会话不在时打开回复；常驻说明改成 delegate | 已采纳 |
| [0078](0078-mobile-search-rounds.md) | 手机端主页搜索自动接着搜：`sessions.search` 的结果加可选的 `reached`（这一页最后搜过的记录的修改时间）；手机一轮自动要好几页，还没找到时要到找到或搜完，已有结果时再添 5 段或再要 8 页就停，来一页添一页；转圈和末尾写"已搜到 11月12日"，没搜完不再写"已搜最近 30 天" | 已采纳 |
| [0079](0079-live-chat-model-picker.md) | Pi 和 OpenCode Chat 读取并修改当前窗格的模型与强度；OpenCode 首页的型号交给原生菜单（后由 0080 改为插件换型号，原生菜单只作退路） | 已采纳 |
| [0080](0080-opencode-mobile-and-home-model.md) | 手机端接入 OpenCode Chat；首页由插件借 TUI 的最近模型列表换到目录里任何型号，原生菜单只在插件换不了时留给桌面；已有会话两端选择不一致时，两端都能采用终端的选择 | 已采纳 |
| [0081](0081-model-picker-groups-and-search.md) | 模型选择器里 Pi、OpenCode 的型号按提供商分段（两个以上提供商才分，段头写提供商 ID，行里只写名字）；目录多于 8 个型号时列表上方有搜索框，按词匹配名字和完整 ID，两端相同 | 已采纳 |
| [0082](0082-codex-before-record.md) | 第一条消息之前的 Codex：桌面也给 Chat（判定是窗格认出了 Codex 进程、这个进程没报过记录；发送只靠 serve 的空输入框检查；入口出现时打开会话可切到 Chat；从历史恢复的会话先读被恢复的记录），两端都能在第一条之前换型号：`chat.models` 加按窗格读的 Codex 形式，`current` 读自状态行；`chat.model` 不带记录时回车后重读状态行，结果带 `current`；桌面这时也经 serve 切换；窗格里换了 Codex 进程时旧记录的授权作废，选择只对读出目录的进程有效 | 已采纳（第 1 至 3 级；第 4、5 级待验证） |
| [0083](0083-prompt-own-input.md) | 手机端写别的回答填进提示框自带的输入栏（提问的 Type something、权限框 No 的补充说明、计划框的 Tell Claude what to change），成为这一次调用的回答，不再 Esc 关框再发新消息（Code Mode 下 Esc 只拒绝代码里的调用，模型先对拒绝回话）；`form` 加 `input`（意思和已有的字，不带按键），新方法 `chat.fill` 在窗格锁里到达、确认焦点和空、括号粘贴（`-r`）、确认、提交，对不上就停；认不出时退回 Esc 加发送，等 `idle` 放宽到 30 秒 | 已采纳 |
| [0084](0084-subagent-turn-end-quiet.md) | spawn、委派开出的子会话跑完一轮默认不提醒：桌面不标"有更新"（左栏圆点、任务栏灰点都没有，关上时清掉已有的），两端都不发"跑完一轮"的通知；设置里各一个开关（桌面"子代理回合结束时"、手机"子代理一轮结束时"），打开后和普通会话一样，通知仍受"回合结束"的开关管；子会话在等你照旧提醒 | 已采纳（第 2 级；Windows 和手机真机待验证） |
| [0085](0085-add-project-candidates.md) | 添加项目的候选：`/tmp`、`/var/tmp`、`/dev/shm` 下的 agent 对话不进"最近用过 agent 的文件夹"，迁移也不导入，有会话的文件夹照旧；候选列表最多露出 8 行半再滚动，弹出层不超出窗口 | 已采纳（第 2 级；Windows 真机待验证） |
| [0086](0086-server-settings.md) | 设置分成本机和服务器两层：说的是服务器上的东西（启动和恢复命令、记录目录、快捷区、子代理的预设和可见性、端口的忽略和静音）就按服务器存，仍存在本机的 `settings.json`（`servers`，键同 `state.json`），不以服务器为源头、放宽权限的字段不上服务器；每台一份完整的，不做继承；升级时把顶层的复制给记过的每台；新服务器在已有别的服务器时问一次沿用哪台还是用默认值，定下来之前不同步 `launch.json`；设置页按段标范围，可以从别的服务器整份复制 | 已采纳（第 2 级；Windows 真机待验证） |
| [0087](0087-multiple-servers.md) | 同时连多台服务器：同一个窗口，服务器是最外的一层（只连一台时不显示）；身份带上服务器；每台独立的连接；服务器之间按连接隔离，卡片写明服务器，cookie 隔离先不做；状态、通知、任务栏圆点汇总；窗格组可混放；手机一把钥匙、每台一个 `Link`，锁屏后各自心跳，界面看不见时不转快照（S32）；顺序是 0086 → 手机 → 桌面 | 已采纳 |
