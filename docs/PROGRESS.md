# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。现在还没开工，所以下面就是全部的起点。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S1 主链路**（ADR-0003）：Windows 真机上，mygo 终端通过 `Options.Conn` 接 x/crypto/ssh 的 session，attach tmux；`ListenUnix` 加 `glaterm ping` 打通通道 A；`glaterm preview <端口>` 经隧道在右栏 `ui.WebView` 里打开。
- **S2 截图**（protocol 附录 E-1）：右栏折叠、会话不可见时，`WebView.CapturePage` 是否可用。
- **S3 agent 沙箱**（ADR-0003，附录 E-2、E-3）：Codex workspace-write 模式能否连上 socket；Codex 命令的默认超时，以及被杀时是否保留部分输出；Claude Code 开沙箱时放行 Unix socket 的写法。
- **S4 Windows 真机的自动化验证**：在 Windows 桌面会话里启动 `-tags e2e` 构建，经 mygo automation 的 socket 驱动界面、截图。

## 骨架

- **仓库骨架**：go.mod（锁定 mygo 的 commit）、AGENTS.md 里约定的目录、`go test ./...` 跑通；补全 AGENTS.md 的命令表和目录表。
- **主题机制**：在 mygo 的 `c.Theme()` 上扩展 glaterm 自己的 token（会话状态色、agent 动作的标记色等），集中放在一个包里，值先用 mygo 默认的暗色。在 AGENTS.md 加一条不变量："主题包以外不写 `ui.Hex`、`ui.RGBA` 字面量"，用扫描源码的测试守着。
- **e2e 驱动**：经 automation socket 跑场景、存截图的测试驱动。只管驱动界面，不管程序怎么送到 Windows 上。
- **AGENTS.md 不变量里标"待加"的检查**：depguard 禁止远端路径代码导入 `filepath`、proto 的测试向量、日志哨兵值扫描、hook 行为、只监听回环。

## 设计

- **视觉定稿**，写成 `docs/DESIGN.md`。时机：S1 在 Windows 上跑通之后、写第一块正式界面之前。
  - 要回答的问题：界面配色与终端主题的关系、暗色优先还是亮暗都做、用系统标题栏还是自己画、招牌元素是什么。
  - 做法：先出 2～3 个方向的样稿选定，再用 mygo 做几张参考界面，用 `ui.Tester` 导出截图作为基准。
- **agent 说明**（protocol 附录 C）：写成 Claude Code skill 和 AGENTS.md 片段，随 helper 一起部署。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
