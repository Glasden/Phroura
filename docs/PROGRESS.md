# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S2 后台网页**（protocol 附录 E-1）：WebView 不在当前可见的标签里时（右栏收起、标签在后台、会话不可见），网页能不能加载，`WebView.CapturePage` 能不能截图。结论决定 DESIGN §3.2 第 5 条用不用 warning 和 `not_ready`。
- **S3 agent 沙箱**（ADR-0003，附录 E-2、E-3）：Codex workspace-write 模式能否连上 socket；Codex 命令的默认超时，以及被杀时是否保留部分输出；Claude Code 开沙箱时放行 Unix socket 的写法。

## 骨架

- **正式的终端**：`cmd/glaterm` 和 `internal/ui` 的界面代码还没有，S1 的界面在 `spikes/01-mainlink/app`。从 S1 移植，并处理它 README 里的"发现"和"移植清单"；状态里存拼好的英文的地方改成枚举（DESIGN §10）。启动时 `SetName("glaterm")`、调用 `fonts.Register()`，界面文字走 `internal/ui/locales`。
- **基础组件**（DESIGN §9）：标签的拖动重排；会话列表本身（上下键、增删的 Collapse 过渡）；常驻动效在窗口最小化时暂停（§7.3）还没接，要在 theme 里加暂停标志、widget 的 Draw 回调读它。`widget.Frame`、按钮、三栏 Pane、标签条、分段控件、开关、弹出层、菜单和右键菜单、下拉、字体选择器、对话框（含确认对话框）、toast（含操作和关闭按钮）、会话行、测试夹具 `internal/ui/uitest` 和不可信文本的清洗函数（`internal/textsafe`）已有。无窗口测试覆盖不到、要到 Windows 上验证的：标签的中键关闭（发不出中键），菜单开着时再次右键、按下和松开落在同一帧时在新位置重开。
- **参考界面的缺口**（`internal/ui/view`，基准在 `docs/screens/`）：卡片进场的淡入；活动流跟随最新一条（`ui.List` 的 FollowEnd）；隐私输入的多行值；右栏的文件、图片、目录视图；标题栏拖动窗口；"显示全部字体"按 `ui.FontFamilies()` 的顺序；动态条上打开新预览的按钮。
- **断线重连的终端侧**（ADR-0005）：sshx 的错误分类和 `internal/conn` 的状态机已有。剩下：终端接入 `conn.Manager`，重连后按 ADR 的顺序恢复（helper、serve 和订阅、通道 A、各标签 attach、隧道），断线遮罩丢弃输入，窗口获得焦点时立即重试，设置页的三个设置项。
- **helper 的其余命令**：protocol §7.1 里除 `ping`、`preview`、`version` 以外的命令和 `serve`（通道 B）都还是返回 unsupported 的存根；`hook` 是什么都不做的空实现，§7.5 的状态上报还没做。
- **e2e 驱动**：参考界面已经能在 Windows 上单独开窗（`scripts/build-view-e2e.sh`，可接真实终端、注入请求），但焦点、Esc 和截图对比目前是手工驱动的。缺一个经 automation socket 跑场景、存截图的测试驱动，从 `spikes/01-mainlink/drive` 起步，把这些检查固定下来。驱动只管操作界面，不管程序怎么送到 Windows 上。
- **AGENTS.md 不变量里标"待加"的检查**：终端的日志和活动日志的哨兵值扫描、只监听回环、权限分级（protocol §5.3）的测试，等正式的终端有了再加；helper 在没有 tmux 的环境里降级的测试。

## 设计

- **agent 说明**（protocol 附录 C）：写成 Claude Code skill 和 AGENTS.md 片段，随 helper 一起部署。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
