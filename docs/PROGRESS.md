# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S2 后台网页**（protocol 附录 E-1）：加载这一半已观察到可用（从没显示过的预览标签照样加载并报告完成）。悬着的是截图：WebView 不在可见标签里（右栏收起、标签在后台、会话不可见）时 `WebView.CapturePage` 能不能出图。结论决定 `preview.screenshot` 对后台页面直接截还是返回 `not_ready`，以及 DESIGN §3.2 第 5 条的 warning 还要不要。
- **S3 agent 沙箱的余下部分**（ADR-0003，附录 E-2、E-3；Codex 的结论见 `spikes/03-agent-sandbox`）：Claude Code 沙箱真正生效时（服务器装了 `socat`）`excludedCommands`、`allowAllUnixSockets` 的放行实测；Codex 的 `prefix_rule` 在真实会话里是否让 glaterm 在沙箱外执行；Codex 命令的默认超时、被杀时是否保留部分输出（E-3），要等确认流程的 `wait` 有了再测。

## 骨架

- **正式终端的连接**（DESIGN §9.14）：启动页、标题栏的主机切换和最近连接已有。剩下：连接失败的"查看详情"（§9.10；app 只取了错误类别，文本丢掉）；私钥口令对话框和 ssh-agent（sshx 的 TODO）；未知主机密钥的确认（与 §9.10"不提供一键放行"冲突，要先改设计稿或写 ADR）；"启动时连接上次的主机"固定开启，等设置的存储（§11.2）。连上后总是 attach 默认会话 `gt-home-1`，不恢复上次开着的标签；窗口大小和栏宽不记。
- **通道 B 的其余部分**（protocol §6）：serve 的 hello、`tmux.subscribe`、`tmux.newSession`、`tmux.killSession`、`tmux.renameSession`，终端侧的启动、退避重启和恢复订阅（`internal/chanb`），左栏按快照分组、按窗格的 `agent` 认会话，`sessions.list` 和各项目的历史与恢复（没有会话的近期目录也成组），项目行的一键新建（ADR-0006），会话行菜单的关闭（确认对话框）和重命名，"+"的新建弹出层（目录、agent 或普通 shell、名字），没有 tmux 时的降级（提示行，新建、重命名、关闭禁用，终端开登录 shell），通道 A 按快照解析会话、预览进对应会话的右栏（解析不到的进"未归属"标签）、不在前台的会话标"有更新"，都已有。剩下：
  - 新建、恢复、关闭、重命名失败已弹 toast；用户展开历史时 `sessions.list` 失败还只记日志。新建弹出层的"其他目录"是手输路径，没有目录选择器，也不记最近用过的目录。
  - `session.status`：终端已按它显示运行中、等你、出错和跑完一轮的"有更新"，会话行取 agent 会话的标题，hook 报来的配置目录加进 `sessions.list` 的 roots。剩下：会话不可见时变成 waiting 的系统通知（DESIGN §9.6，Platform 还没有通知）；tmux 会话没了、还记着 agent 会话时的"可以恢复"行（DESIGN §9.2）；tooltip 里的空闲时长。
  - serve 的 `ports.subscribe`、`path.resolve`、git、fs、secret 各方法、清理（§6.11）和 `~/.glaterm/logs/serve.log` 已有，终端还没用上：`internal/chanb` 只有 tmux 和 `sessions.list` 的客户端方法；状态条的端口和新端口提示（DESIGN §9.11.6，`Model.Ports` 没人写）；重启 serve 后恢复 `ports`、`fs` 的订阅。
- **权限分级和确认流程**（protocol §5.3、§5.4）：request.pending、requestId、`wait`、`request.wait`/`request.cancel`、"本会话总是允许"的记忆、auto 方法的限流和每会话一个待处理请求，加上权限分级的测试（不变量 4）。确认、隐私输入、选文件卡片只在 view 和参考界面里：终端从不发 request.pending，`app.do` 不处理卡片的动作。非回环目标的预览现在返回 unsupported。
- **首次设置**（DESIGN §9.13，protocol §3 第 5 条、§7.6、附录 C）：helper 的 `glaterm setup` 已能写 hook 配置、安装 agent 说明，`deploy.AddToPath` 也有，但终端还没调用它们，新服务器上仍要手动跑。缺首次设置卡片（加入 PATH、为 agent 启用 glaterm，把 hook 报来的各配置目录传给 `--claude-dir`、推荐的 tmux 配置）和设置页的终端分组；Codex 沙箱要的 `prefix_rule`（附录 C）怎么提示或代写也还没定。
- **helper 部署的其余部分**（protocol §3）：通道 B 的 hello 报协议不一致时重新部署；关于页的"重新部署 helper"。
- **设置**（DESIGN §11）：`settings.json` 的存储和各项生效。agent 分组的改动当次生效、重启丢失；外观与字体改了不生效（`widget.Frame` 拿的是空的 `theme.Settings`），终端字体字号写死；其余 8 个分组没画，导航点进去显示的是外观页。
- **基础组件**（DESIGN §9）：标签的拖动重排；会话列表本身（上下键、增删的 Collapse 过渡）；常驻动效在窗口最小化时暂停（§7.3）还没接，要在 theme 里加暂停标志、widget 的 Draw 回调读它。`widget.Frame`、按钮、三栏 Pane、标签条、分段控件、开关、弹出层、菜单和右键菜单、下拉、字体选择器、对话框（含确认对话框）、toast（含操作和关闭按钮）、会话行、进度条、测试夹具 `internal/ui/uitest` 和不可信文本的清洗函数（`internal/textsafe`）已有。无窗口测试覆盖不到、要到 Windows 上验证的：标签的中键关闭（发不出中键），菜单开着时再次右键、按下和松开落在同一帧时在新位置重开。
- **终端和窗口的其余交互**（DESIGN §9.9、§9.12、§9.16、§9.17）：命令面板（标题栏的"搜索或运行命令"现在点了没反应）、窗口快捷键（Ctrl+Shift+B/J/T/F 都没接）、粘贴上传、终端内搜索、Ctrl+点击路径（经 `path.resolve`）、自写的终端右键菜单、字号全局生效。tmux 没开 mouse 时滚轮在 agent 里是翻输入历史还是回看输出，待真机确认后决定进不进推荐配置。
- **参考界面的缺口**（`internal/ui/view`，基准在 `docs/screens/`）：卡片进场的淡入；活动流跟随最新一条（`ui.List` 的 FollowEnd）；隐私输入的多行值；右栏的文件、差异、图片、目录视图（不只是界面：app 不建这些标签，chanb 没有 git、fs 的调用）；"显示全部字体"按 `ui.FontFamilies()` 的顺序；动态条上打开新预览的按钮。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）、窗口获得焦点时立即重试、设置页的三个设置项、待处理请求卡片在断线时关闭。经 ProxyJump 时中间跳在握手中途不再响应，这一次拨号可能一直不返回（关掉经跳板的通道结束不了阻塞的读，评审发现、未实测），自动重连就停在这次尝试上，只能点"立即重试"。旧 SSH 会话在 sshd 上超时断开时会不会删掉新连接的 socket，以及 Windows 上合盖、换网络的实际表现，待实测。
- **helper 的其余命令**：protocol §7.1 里除 `ping`、`preview`、`version`、`serve`、`status`、`hook`、`setup` 以外的命令都还是返回 unsupported 的存根，`internal/proto` 里通道 A 也只有 hello、ping、preview.open、session.status 的类型。`secret run/list/path/rm` 在服务器本地执行，不依赖终端和权限流程。`preview.screenshot` 整条链路没开工（`app.Page` 还没有截图方法），只做本会话预览的 auto 情形时不依赖权限流程。
- **e2e 驱动**：参考界面已经能在 Windows 上单独开窗（`scripts/build-view-e2e.sh`，可接真实终端、注入请求），但焦点、Esc 和截图对比目前是手工驱动的。缺一个经 automation socket 跑场景、存截图的测试驱动。`drive` 在标着"不再维护"的 `spikes/01-mainlink/drive`，却是 `build-windows.sh -e2e` 和 `build-view-e2e.sh` 的构建依赖，先搬到正式位置。驱动只管操作界面，不管程序怎么送到 Windows 上。
- **AGENTS.md 不变量里标"待加"的检查**：终端的日志和活动日志的哨兵值扫描（通道 A 本身已有）；helper 在没有 tmux 的环境里降级的测试。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
