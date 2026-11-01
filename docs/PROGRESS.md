# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S2 后台网页**（protocol 附录 E-1）：WebView 不在当前可见的标签里时（右栏收起、标签在后台、会话不可见），网页能不能加载，`WebView.CapturePage` 能不能截图。结论决定 DESIGN §3.2 第 5 条用不用 warning 和 `not_ready`。
- **S3 agent 沙箱**（ADR-0003，附录 E-2、E-3）：Codex workspace-write 模式能否连上 socket；Codex 命令的默认超时，以及被杀时是否保留部分输出；Claude Code 开沙箱时放行 Unix socket 的写法。
- **S5 WebView 上的浮层**（ADR-0004）：Windows 真机上，抽屉、浮动卡片、提示盖在 WebView 上时能否正常绘制、点击是否落在浮层上。不通就走 DESIGN §13 的退路。

## 骨架

- **正式的终端**：`cmd/glaterm` 和 `internal/ui` 还没有，S1 的界面在 `spikes/01-mainlink/app`。从 S1 移植，并处理它 README 里的"发现"和"移植清单"；状态里存拼好的英文的地方改成枚举（DESIGN §10）。
- **主题包** `internal/ui/theme`（DESIGN §4–§7）：三层 token、`colorx`、每帧 `SetTheme`、终端配色。做完的标准：对比度测试通过；扫描测试守住"主题包以外不写颜色字面量"，并把这条加进 AGENTS.md 不变量。
- **字体**（DESIGN §6）：子集化的 Inter、JetBrains Mono 和 OFL 许可证内嵌进 `internal/ui/fonts`，启动时注册；总大小 ≤ 600 KB。
- **i18n 骨架**（DESIGN §10）：`mygo.json`、`internal/ui/locales` 的 en/zh-Hans 目录、目录完整性测试、硬编码文字扫描、en-XA 运行时测试。
- **基础组件**（DESIGN §9）：基于 `*Base` 的按钮、会话行、标签条、分段控件、开关、下拉、弹出层、对话框、toast，自写的三栏 Pane，Lucide 图标子集，不可信文本的清洗函数。
- **参考界面**：用 mygo 实现主界面、五种抽屉状态、设置页（外观与字体）和各种卡片，按深浅两种模式、三种语言导出 `ui.Tester` 截图作为基准，同时测一下弹出层的进出动画能不能播放（DESIGN §13）。
- **断线重连**（ADR-0005）：sshx 把 TCP 连接失败和超时报成可识别的类型，并提供"能否重试"的判断；终端的连接管理实现退避、停止条件和恢复顺序；集成测试里让进程内 SSH 服务端断开再恢复来验证。
- **e2e 驱动**：经 automation socket 跑场景、存截图的测试驱动，从 `spikes/01-mainlink/drive` 起步。只管驱动界面，不管程序怎么送到 Windows 上。
- **AGENTS.md 不变量里标"待加"的检查**：depguard 禁止远端路径代码导入 `filepath`、日志哨兵值扫描、hook 行为、只监听回环、agent 卡片出现时焦点不动（`ui.Tester`）。

## 设计

- **agent 说明**（protocol 附录 C）：写成 Claude Code skill 和 AGENTS.md 片段，随 helper 一起部署。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
