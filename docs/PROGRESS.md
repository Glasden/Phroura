# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3；沙箱的结论见 `spikes/03-agent-sandbox`）：Codex 命令的默认超时、被杀时是否保留部分输出，要等确认流程的 `wait` 有了再测。

## 骨架

- **正式终端的连接**（DESIGN §9.14）：启动页、标题栏的主机切换和最近连接已有。剩下：连接失败的"查看详情"（§9.10；app 只取了错误类别，文本丢掉）；私钥口令对话框和 ssh-agent（sshx 的 TODO）；未知主机密钥的确认（与 §9.10"不提供一键放行"冲突，要先改设计稿或写 ADR）；"启动时连接上次的主机"固定开启，等设置的存储（§11.2）。连上后总是 attach 默认会话 `ph-home-1`，不恢复上次开着的标签；窗口大小和栏宽不记。
- **通道 B 的其余部分**（protocol §6）：serve 的 hello、`tmux.subscribe`、`tmux.newSession`、`tmux.killSession`、`tmux.renameSession`，终端侧的启动、退避重启和恢复订阅（`internal/chanb`），左栏按快照分组、按窗格的 `agent` 认会话，`sessions.list` 和各项目的历史与恢复（没有会话的近期目录也成组），项目行的一键新建（ADR-0006），会话行菜单的关闭（确认对话框）和重命名，"+"的新建弹出层（目录、agent 或普通 shell、名字），没有 tmux 时的降级（提示行，新建、重命名、关闭禁用，终端开登录 shell），通道 A 按快照解析会话、预览进对应会话的右栏（解析不到的进"未归属"标签）、不在前台的会话标"有更新"，都已有。剩下：
  - 新建、恢复、关闭、重命名失败已弹 toast；用户展开历史时 `sessions.list` 失败还只记日志。
  - `session.status`：终端已按它显示运行中、等你、出错和跑完一轮的"有更新"，会话行取 agent 会话的标题，hook 报来的配置目录加进 `sessions.list` 的 roots。剩下：会话不可见时变成 waiting 的系统通知（DESIGN §9.6，Platform 还没有通知）；tmux 会话没了、还记着 agent 会话时的"可以恢复"行（DESIGN §9.2）；tooltip 里的空闲时长。
  - serve 的 secret 各方法和清理（§6.11）终端还没用上；`path.resolve`、`git.changes`、`git.fileVersions`、`fs.watch`（含递归监听）已接上。
  - 端口（DESIGN §9.11.6）：状态条的端口区、新端口自动建隧道和提示、从端口打开预览已有。剩下：隧道面板（列表、来源、连接数、单独关闭、"新建隧道…"），所以菜单里还没有"关闭隧道"；agent 建的隧道在端口停止监听 10 分钟后自动关闭（protocol §5.5）；"忽略"和"不再提示"只记在这次运行里，等设置的存储（§11）和设置页里可改的忽略表。
- **权限分级和确认流程**（protocol §5.3–§5.6）：通用机制已有（级别和下限、request.pending、`wait`、`request.wait`/`request.cancel`、按 tmux 会话身份记的"本会话总是允许"、展示类 auto 限流、每会话一个待处理），用 `preview.open` 的非回环目标接通了确认卡片；断线、会话关闭时关闭卡片，活动流记下结局。剩下：其余 confirm 级方法（`tunnel.open`、`file.download`、`clipboard.write` 等）随各自的方法实现；input 级的隐私输入、选文件卡片还没接上实际方法（`secret.request`、`file.pick` 是存根）；设置页里改级别，等设置的存储（§11）；DESIGN §9.3 说过期后卡片变淡、留在流里，现在过期直接关闭卡片、记一条活动。
- **首次设置**（DESIGN §9.13，protocol §3 第 5 条、§7.6、附录 C）：连上以后检查并在抽屉里出卡片（加入 PATH、为 agent 启用 Phroura、推荐的 tmux 配置），按主机记"不再提示"，设置页的终端分组能重查和恢复提示，都已有。tmux 配置一键写入（ADR-0007）：检查配置文件和正在运行的 tmux 的有效值，"写入"追加标记块并立即生效，块外有冲突的不写，已有，2026-11-02 在 Windows 真机上点过"写入"验证（块外字节和权限保留、只对没生效的项 set、重启后复查为已生效且不重写、新挂载的客户端有 extkeys）。Codex 的"待批准"和 pi 的扩展（ADR-0009）2026-11-02 在 Windows 真机上连真实服务器走过一遍（Codex 0.162.1、pi 0.85.1，隔离的配置目录和假模型，设置页把会话记录目录指过去）：Codex 的目录先显示"待批准"，在 `/hooks` 里批准、重新检查后变成"已启用"；批准前只有回合结束，批准后有运行中、等你、空闲，退出后回到 shell；pi 的会话有标志、标题、"有更新"和退出。没在真机上做的：从卡片点"启用"（会写开发机真实的 `~/.claude`，改由服务器上的 helper 往隔离目录执行，执行结果里的 `untrusted` 只有单元测试）；"只剩待批准时按钮变成重新检查"（真实的 `~/.claude` 一直需要更新，看不到这个状态，只有无窗口测试）。剩下：Codex 沙箱要的 `prefix_rule`（附录 C）怎么提示或代写还没定；服务器不回应开通道时，检查和执行会按超时返回，但卡在 `NewSession` 里的 goroutine 要等连接关闭才退出（x/crypto/ssh 开通道不带 context，部署、通道 B 也是这样）。
- **helper 部署的其余部分**（protocol §3）：通道 B 的 hello 报协议不一致时重新部署；关于页的"重新部署 helper"。
- **设置**（DESIGN §11）：`settings.json` 的存储已有（缺省即默认、未知字段保留、防抖原子写入、退出刷盘）；外观、agent 和快捷区的设置重启可恢复。快捷区已有顺序模型（最多 3 个，含普通 shell），agent 开关暂时加入/移出快捷区，调色板未做。agent 分组的改动当次生效；外观与字体改了不生效（`widget.Frame` 拿的是空的 `theme.Settings`），终端字体字号写死；其余 8 个分组没画，导航点进去显示的是外观页。
- **基础组件**（DESIGN §9）：标签的拖动重排；会话列表本身（上下键、增删的 Collapse 过渡）；常驻动效在窗口最小化时暂停（§7.3）还没接，要在 theme 里加暂停标志、widget 的 Draw 回调读它。`widget.Frame`、按钮、三栏 Pane、标签条、分段控件、开关、弹出层、菜单和右键菜单、下拉、字体选择器、对话框（含确认对话框）、toast（含操作和关闭按钮）、会话行、进度条、测试夹具 `internal/ui/uitest` 和不可信文本的清洗函数（`internal/textsafe`）已有。无窗口测试覆盖不到、要到 Windows 上验证的：标签的中键关闭（发不出中键），菜单开着时再次右键、按下和松开落在同一帧时在新位置重开。
- **终端和窗口的其余交互**（DESIGN §9.9、§9.12、§9.16、§9.17）：命令面板（标题栏的"搜索或运行命令"现在点了没反应）、窗口快捷键（Ctrl+Shift+B/J/T/F 都没接）、粘贴上传、终端内搜索、自写的终端右键菜单、字号全局生效。tmux 没开 mouse 时滚轮在 agent 里是翻输入历史还是回看输出，待真机确认后决定进不进推荐配置。
- **参考界面的缺口**（`internal/ui/view`，基准在 `docs/screens/`）：卡片进场的淡入；活动流跟随最新一条（`ui.List` 的 FollowEnd）；隐私输入的多行值；"显示全部字体"按 `ui.FontFamilies()` 的顺序；动态条上打开新预览的按钮；预览标签在没有 `title` 参数时用页面标题（DESIGN §9.11 的表），现在用的是 host:port：mygo 的 WebView 没有标题变化的事件，要在加载完成后读 `document.title`，按不可信文本处理。
- **文件浏览、查看器和 Ctrl+点击的其余部分**（DESIGN §9.11、§9.12）：浏览、文件和图片标签、"＋"菜单、目录选择器、Ctrl+点击和悬停提示已有，2026-11-02 在 Windows 真机上走过一遍（键盘操作、筛选、复制到剪贴板和深色模式没在真机上测：测试窗口不在前台，收不到按键）。差异标签（§9.8）和用户发起的下载（"下载…""下载到本机…"，另存为对话框、toast、网络来源标记）已接上，2026-11-02 在 Windows 真机上走过各个入口：差异的统一视图和折叠、二进制占位、只看暂存区、改文件和 `git add` 后自动刷新；另存为的默认目录和文件名、保存的内容和 Zone.Identifier、取消不提示、成功的 toast。toast 里的"在文件夹中显示"没在真机上点（会在用户桌面上开资源管理器）。剩下：通道 A 的 `diff.open`、`file.open`（连同 `phroura diff`、`phroura open`）和 `file.download` 的确认卡片；差异标签的 base 选择（现在固定对比 HEAD）；"＋"里路径的补全和"网页预览…"；被 git 忽略的条目变淡；重新加载保持滚动位置；只读末尾时行号从末尾那段的第 1 行数起，和文件的行号对不上；不按 Ctrl 的悬停提示（连同设置里的开关）和中文相对路径的识别（要 mygo 的接口，DESIGN §13）；服务器谎报大小时 ReadDir 没有硬内存上限。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）、窗口获得焦点时立即重试、设置页的三个设置项。合盖、换网络这类静默断开（靠 keepalive 发现）在 Windows 真机上的表现待实测，服务器端断开已在真机上验证过。
- **helper 的其余命令**：protocol §7.1 里除 `ping`、`preview`、`version`、`serve`、`status`、`hook`、`setup` 以外的命令都还是返回 unsupported 的存根，`internal/proto` 里通道 A 也只有 hello、ping、preview.open、session.status 的类型。`secret run/list/path/rm` 在服务器本地执行，不依赖终端和权限流程。`preview.screenshot` 整条链路没开工（`app.Page` 还没有截图方法），只做本会话预览的 auto 情形时不依赖权限流程；后台页面的截法按 S2 的结论（`spikes/02-background-web`）：临时挂到不透明元素下面、按右栏尺寸布局，5 秒超时返回 `not_ready`。S2 只测了 100% 缩放，150% 缩放下 PNG 与 DIP 的换算、窗口最小化时临时挂载能否出图，实现时要在真机上补测。
- **应用图标的点亮状态**（DESIGN §9.18）：有待处理的请求时经 `Window.SetIcon` 换成点亮的图标，处理完传 nil 换回。`SetIcon` 只收一张 PNG、按 DPI 缩放到两档，16 和 24 的单独绘制用不上，要么接受缩放、要么给 mygo 提多尺寸。钉在任务栏上的图标会不会跟着变，待验证。
- **e2e 驱动**：参考界面已经能在 Windows 上单独开窗（`scripts/build-view-e2e.sh`，可接真实终端、注入请求），但焦点、Esc 和截图对比目前是手工驱动的。缺一个经 automation socket 跑场景、存截图的测试驱动。`drive` 在标着"不再维护"的 `spikes/01-mainlink/drive`，却是 `build-windows.sh -e2e` 和 `build-view-e2e.sh` 的构建依赖，先搬到正式位置。驱动只管操作界面，不管程序怎么送到 Windows 上。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。
- **AGENTS.md 不变量里标"待加"的检查**：终端的日志和活动日志的哨兵值扫描（通道 A 本身已有）；helper 在没有 tmux 的环境里降级的测试。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
