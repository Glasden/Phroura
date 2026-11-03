# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3；沙箱的结论见 `spikes/03-agent-sandbox`）：Codex 命令的默认超时、被杀时是否保留部分输出，要等确认流程的 `wait` 有了再测。

## 骨架

- **正式终端的连接**（DESIGN §9.14）：启动页、标题栏的主机切换和最近连接已有。剩下：连接失败的"查看详情"（§9.10；app 只取了错误类别，文本丢掉）；私钥口令对话框和 ssh-agent（sshx 的 TODO）；未知主机密钥的确认（与 §9.10"不提供一键放行"冲突，要先改设计稿或写 ADR）。连上后总是 attach 默认会话 `ph-home-1`，不恢复上次开着的标签；窗口大小和栏宽不记。
- **通道 B 收尾的真机验证**：可以恢复的会话行和空闲时长、隧道面板（新建、连接数、关闭、agent 隧道自动关闭的设置）、隐私输入经通道 B 写入（单行和多行值、作用范围）2026-11-03 在 Windows 真机上走过。没在真机上测的：保存中关掉卡片、多行值的"从剪贴板粘贴"、可恢复行的"恢复"（会在服务器上起真的 agent）。隧道面板走查时自己关过两次，没能复现，原因待查。
- **权限分级和确认流程**（protocol §5.3–§5.6）：通用机制已有（级别和下限、request.pending、`wait`、`request.wait`/`request.cancel`、按 tmux 会话身份记的"本会话总是允许"、展示类 auto 限流、每会话一个待处理），用 `preview.open` 的非回环目标接通了确认卡片；断线、会话关闭时关闭卡片，活动流记下结局。剩下：其余 confirm 级方法（`tunnel.open`、`clipboard.write` 等）随各自的方法实现；选文件卡片还没接上实际方法（`file.pick` 是存根）；DESIGN §9.3 说过期后卡片变淡、留在流里，现在过期直接关闭卡片、记一条活动。
- **基础组件**（DESIGN §9）：标签的拖动重排；会话列表本身（上下键、增删的 Collapse 过渡）；常驻动效在窗口最小化时暂停（§7.3）还没接，要在 theme 里加暂停标志、widget 的 Draw 回调读它。`widget.Frame`、按钮、三栏 Pane、标签条、分段控件、开关、弹出层、菜单和右键菜单、下拉、字体选择器、对话框（含确认对话框）、toast（含操作和关闭按钮）、会话行、进度条、测试夹具 `internal/ui/uitest` 和不可信文本的清洗函数（`internal/textsafe`）已有。无窗口测试覆盖不到、要到 Windows 上验证的：标签的中键关闭（发不出中键），菜单开着时再次右键、按下和松开落在同一帧时在新位置重开。
- **终端和窗口的其余交互**（DESIGN §9.9、§9.12、§9.16、§9.17）：命令面板（标题栏的"搜索或运行命令"现在点了没反应，Ctrl+Shift+P 留给它）、粘贴上传、终端内搜索（Ctrl+Shift+F 留给它；两者实现后加进设置里可改的快捷键表，DESIGN §9.17）、自写的终端右键菜单。tmux 没开 mouse 时滚轮在 agent 里是翻输入历史还是回看输出，待真机确认后决定进不进推荐配置。
- **参考界面的缺口**（`internal/ui/view`，基准在 `docs/screens/`）：动态条上打开新预览的按钮；预览标签在没有 `title` 参数时用页面标题（DESIGN §9.11 的表），现在用的是 host:port：mygo 的 WebView 没有标题变化的事件，要在加载完成后读 `document.title`，按不可信文本处理。
- **文件浏览、查看器和 Ctrl+点击的其余部分**（DESIGN §9.11、§9.12）：浏览、文件和图片标签、"＋"菜单、目录选择器、Ctrl+点击和悬停提示已有，2026-11-02 在 Windows 真机上走过一遍（键盘操作、筛选、复制到剪贴板和深色模式没在真机上测：测试窗口不在前台，收不到按键）。差异标签（§9.8）和用户发起的下载（"下载…""下载到本机…"，另存为对话框、toast、网络来源标记）已接上，2026-11-02 在 Windows 真机上走过各个入口：差异的统一视图和折叠、二进制占位、只看暂存区、改文件和 `git add` 后自动刷新；另存为的默认目录和文件名、保存的内容和 Zone.Identifier、取消不提示、成功的 toast。toast 里的"在文件夹中显示"没在真机上点（会在用户桌面上开资源管理器）。剩下：不按 Ctrl 的悬停提示（连同设置里的开关）和中文相对路径的识别（要 mygo 的接口，DESIGN §13）。通道 A 的 `file.open`、`diff.open`、`file.download` 的确认卡片、差异的 base 选择、"＋"的补全（含键盘）和网页预览、被 git 忽略的条目变淡、重新加载保持位置，2026-11-03 在真机上走过；`file.download` 允许后的实际下载没测（会写进用户的下载目录）。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）。合盖、换网络这类静默断开（靠 keepalive 发现）在 Windows 真机上的表现待实测；服务器端断开、等待重试时窗口获得焦点立即重试（2026-11-03）已在真机上验证过。
- **helper 的其余命令**：protocol §7.1 里除 `ping`、`preview`、`open`、`diff`、`download`、`secret`、`wait`、`cancel`、`version`、`serve`、`status`、`hook`、`setup` 以外的命令（`screenshot`、`tunnel`、`pick`、`copy`、`notify`）都还是返回 unsupported 的存根。`preview.screenshot` 整条链路没开工（`app.Page` 还没有截图方法），只做本会话预览的 auto 情形时不依赖权限流程；后台页面的截法按 S2 的结论（`spikes/02-background-web`）：临时挂到不透明元素下面、按右栏尺寸布局，5 秒超时返回 `not_ready`。S2 只测了 100% 缩放，150% 缩放下 PNG 与 DIP 的换算、窗口最小化时临时挂载能否出图，实现时要在真机上补测。
- **应用图标的点亮状态**（DESIGN §9.18）：有待处理的请求时经 `Window.SetIcon` 换成点亮的图标，处理完传 nil 换回。`SetIcon` 只收一张 PNG、按 DPI 缩放到两档，16 和 24 的单独绘制用不上，要么接受缩放、要么给 mygo 提多尺寸。钉在任务栏上的图标会不会跟着变，待验证。系统通知的来源显示为 `phroura.exe`：exe 没有版本资源（FileDescription、ProductName），要和图标一起由 `scripts/appicon/build.py` 写进资源。
- **e2e 驱动**：参考界面已经能在 Windows 上单独开窗（`scripts/build-view-e2e.sh`，可接真实终端、注入请求），但焦点、Esc 和截图对比目前是手工驱动的。缺一个经 automation socket 跑场景、存截图的测试驱动，在 `cmd/drive` 的单条命令之上搭。驱动只管操作界面，不管程序怎么送到 Windows 上。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
