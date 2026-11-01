# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S2 后台网页**（protocol 附录 E-1）：WebView 不在当前可见的标签里时（右栏收起、标签在后台、会话不可见），网页能不能加载，`WebView.CapturePage` 能不能截图。结论决定 DESIGN §3.2 第 5 条用不用 warning 和 `not_ready`。正式的终端里 agent 打开的预览一律不切到前台，所以它直接影响 `preview.open` 等不等得到加载完成。已观察到：从没显示过的预览标签照样加载并报告完成；截图未测。
- **S3 agent 沙箱**（ADR-0003，附录 E-2、E-3）：Codex workspace-write 模式能否连上 socket；Codex 命令的默认超时，以及被杀时是否保留部分输出；Claude Code 开沙箱时放行 Unix socket 的写法。

## 骨架

- **正式终端的连接和会话**：现在只能用 `-host` 启动（没有参数就退出，GUI 程序看不到提示），缺启动页和选主机（DESIGN §9.14）、私钥口令对话框和 ssh-agent（sshx 的 TODO）、连接错误的"查看详情"（§9.10）。sshx 不认 `HostKeyAlias`：经本机端口转发、用别名记主机密钥的配置会被当成未知主机拒绝。左栏按通道 B 的 tmux 快照列出服务器上的全部会话；重命名、关闭会话和历史见下一条。
- **通道 B 的其余部分**（protocol §6）：serve 的 hello、`tmux.subscribe`、`tmux.newSession`、`tmux.killSession`、`tmux.renameSession`，终端侧的启动、退避重启和恢复订阅（`internal/chanb`），左栏按快照分组、按窗格的 `agent` 认会话，`sessions.list` 和各项目的历史与恢复（没有会话的近期目录也成组），项目行的一键新建（ADR-0006），会话行菜单的关闭（确认对话框）和重命名，"+"的新建弹出层（目录、agent 或普通 shell、名字），没有 tmux 时的降级（提示行，新建、重命名、关闭禁用，终端开登录 shell），通道 A 按快照解析会话、预览进对应会话的右栏（解析不到的进"未归属"标签）、不在前台的会话标"有更新"，都已有。剩下：
  - 关闭、重命名、新建失败时只记日志，没有 toast；新建弹出层的"其他目录"是手输路径，没有目录选择器，也不记最近用过的目录。
  - `session.status`：终端已按它显示运行中、等你、出错和跑完一轮的"有更新"，会话行取 agent 会话的标题，hook 报来的配置目录加进 `sessions.list` 的 roots。剩下：把附录 B 的 hook 配置写进各 agent 配置目录的界面（现在要手写）；会话不可见时变成 waiting 的系统通知（DESIGN §9.6，Platform 还没有通知）；tmux 会话没了、还记着 agent 会话时的"可以恢复"行（DESIGN §9.2）；tooltip 里的空闲时长。
  - serve 的 `ports.subscribe`、`path.resolve`、git、fs、secret 各方法、清理（§6.11）和 `~/.glaterm/logs/serve.log` 已有，终端还没用上：状态条的端口和新端口提示（DESIGN §9.11.6），`internal/chanb` 重启 serve 后恢复 `ports`、`fs` 的订阅。
  - 快照用制表符分隔字段（tmux 3.4 会把 `\x1f` 转义成 `\037`），名字或路径里带制表符的窗格整行跳过。
- **权限分级和确认流程**（protocol §5.3、§5.4）：request.pending、requestId、`wait`、`request.wait`/`request.cancel`、"本会话总是允许"的记忆，接上已有的确认卡片，加上权限分级的测试（不变量 4）。非回环目标的预览现在返回 unsupported。
- **helper 部署的其余部分**（protocol §3）：连接后的检查、上传和确认已有。剩下："加入 PATH"的界面（首次设置卡片和设置页的终端分组，DESIGN §9.13、§11.2；`deploy.AddToPath` 已有）；通道 B 的 hello 报协议不一致时重新部署；关于页的"重新部署 helper"。
- **设置**（DESIGN §11）：`settings.json` 的存储和各项生效。设置页现在只是界面，改了不生效也不保存；只画了外观与字体、agent 两个分组。
- **基础组件**（DESIGN §9）：标签的拖动重排；会话列表本身（上下键、增删的 Collapse 过渡）；常驻动效在窗口最小化时暂停（§7.3）还没接，要在 theme 里加暂停标志、widget 的 Draw 回调读它。`widget.Frame`、按钮、三栏 Pane、标签条、分段控件、开关、弹出层、菜单和右键菜单、下拉、字体选择器、对话框（含确认对话框）、toast（含操作和关闭按钮）、会话行、进度条、测试夹具 `internal/ui/uitest` 和不可信文本的清洗函数（`internal/textsafe`）已有。无窗口测试覆盖不到、要到 Windows 上验证的：标签的中键关闭（发不出中键），菜单开着时再次右键、按下和松开落在同一帧时在新位置重开。
- **参考界面的缺口**（`internal/ui/view`，基准在 `docs/screens/`）：卡片进场的淡入；活动流跟随最新一条（`ui.List` 的 FollowEnd）；隐私输入的多行值；右栏的文件、图片、目录视图；"显示全部字体"按 `ui.FontFamilies()` 的顺序；动态条上打开新预览的按钮。
- **断线重连的终端侧**（ADR-0005）：终端经 `conn.Manager` 连接，自动重连关着；断线遮罩已有（输入随 PTY 关闭而丢弃）。剩下：打开自动重连，重连后按 ADR 的顺序恢复（helper、serve 和订阅、通道 A、各标签 attach、隧道换到新连接且 ID 不变），状态条的"重连中（第 n 次）"和"立即重试""重新连接"按钮，窗口获得焦点时立即重试，设置页的三个设置项。
- **helper 的其余命令**：protocol §7.1 里除 `ping`、`preview`、`version`、`serve` 以外的命令都还是返回 unsupported 的存根；`hook` 是什么都不做的空实现，§7.5 的状态上报还没做。
- **e2e 驱动**：参考界面已经能在 Windows 上单独开窗（`scripts/build-view-e2e.sh`，可接真实终端、注入请求），但焦点、Esc 和截图对比目前是手工驱动的。缺一个经 automation socket 跑场景、存截图的测试驱动，从 `spikes/01-mainlink/drive` 起步，把这些检查固定下来。驱动只管操作界面，不管程序怎么送到 Windows 上。
- **AGENTS.md 不变量里标"待加"的检查**：终端的日志和活动日志的哨兵值扫描（通道 A 本身已有）；helper 在没有 tmux 的环境里降级的测试。

## 设计

- **agent 说明**（protocol 附录 C）：写成 Claude Code skill 和 AGENTS.md 片段，随 helper 一起部署。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
