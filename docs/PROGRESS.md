# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3；沙箱的结论见 `spikes/03-agent-sandbox`）：Codex 命令的默认超时、被杀时是否保留部分输出，要等确认流程的 `wait` 有了再测。
- **Chat 视图的余项**（ADR-0023，结论见 `spikes/09-chat-render`、`spikes/10-prompt-embed`）：hook 到窗口的延迟和回合中发送的竞态、`PermissionRequest` 的误报、跨屏复制的补齐、分类规则和 TUI 逐条对比、Chat 下改窗口和断线、真实模型和 Codex 的窗口内嵌。ADR 的表全部有结论后改状态。helper 的解析和订阅、只读的桌面 Chat、等待信号和提示框内嵌、发送（DESIGN §9.20，protocol §6.14、§6.15）已落地，只有 Claude；接下来是 Codex。发送在 `running` 时也开着，等表里前两项实测；不通过就改成只在 `idle` 时发（`chatSendBlock`）。提示框的定位只照 Claude 2.1.319 的屏幕写，agent 升级后要拿真实屏幕回归（夹具在 `internal/helper/testdata/chat/prompt/`）。第一版的取舍：`/rewind` 产生的分支两支都显示；不跨条选择，每条有复制按钮；重启后没开着 Chat 的会话，要等下一个 hook 才有入口（只有开着的才记在 `state.json`）。已知限制：别的程序占着剪贴板时，复制会让窗口卡住最多 1 秒，mygo 在主线程上重试（见 `cmd/phroura/platform.go` 的 `WriteClipboard`），Chat 的代码块复制和"复制为 Markdown"走的也是这条路，要改 mygo。

## 骨架

- **终端的右键菜单**（DESIGN §9.16）：现在沿用插件的原生菜单；自写要等 mygo 补上 DESIGN §13 列的接口。
- **拖放的漏网情况**（DESIGN §9.12）：拖得极快、上传层还没画出来就松手时，文件不上传，Windows 路径（含本机用户名）会进输入行；要等 mygo 补上 DESIGN §13 列的接口。
- **Ctrl+点击的其余部分**（DESIGN §9.12）：不按 Ctrl 的悬停提示（连同设置"终端"分组里的开关）、中文相对路径的识别，都要 mygo 先提供接口（DESIGN §13）。
- **serve 重启时的界面**（DESIGN §9.10）：状态条没有"重启中"，端口、会话结构还显示重启前的快照。显示这个状态、相应位置不再当成实时数据算完。
- **secret 目录校验失败的告警**（protocol §6.10、DESIGN §9.6）：卡片只说存储不可用，校验失败到不了界面，`widget.ToastSecurity` 除了测试没人用。失败时弹它算完。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）。真的合盖、换网络时的表现待实测（keepalive 发现静默断开由 `TestSilentDrop` 模拟）；服务器端断开、等待重试时窗口获得焦点立即重试（2026-11-03）已在真机上验证过。
- **截图和剪贴板的遗留**：150% 缩放下 `preview.screenshot` 的 `scale` 没测（测试机的显示器是 100%）。窗口最小化时截图要等满 5 秒才返回 `not_ready`，可以改成立即返回、说明窗口最小化了。剪贴板被别的程序占着时，mygo 在主线程上最多重试 1 秒，点"复制"后窗口会卡这么久，看是否需要给 mygo 提改成异步。
- **正式终端 e2e 的缺口**（`cmd/phroura/e2e`）：首次设置的真实写入、选文件和下载的原生对话框、等待重试时窗口获得焦点立即重试。通知、任务栏按钮和托盘图标的显示、托盘的真实点击和右键菜单、剪贴板和拖放在窗口外、动的是用户的桌面，不进场景。
- **手输的会话名里的 `$`、`\`**：新建用的默认名已经把它们换成 `_`，但改名时 `ValidSessionName` 还放行，tmux 存成别的名字后按名字找不到（protocol §6.5）。改名时拒绝这两个字符算完。
- **Codex 的 API 失败后左栏一直显示运行中**：只对不是派发出来的会话（子会话看折叠）。回合因 API 错误结束时 Codex 什么都不发，到下一个事件才恢复（protocol 附录 B）。要 serve 也读 rollout 末尾。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。
- **首次启动的窗口可能超出屏幕**：默认 1440×900 不看工作区，在 1024×768 上实测标题栏被裁到屏幕外，小屏或高缩放下应该也一样（没测）。按工作区收窄默认尺寸算完。
- **应用内自动更新**（ADR-0022）：换成 `mygo build -upload` 和 mygo 的更新器，要签名密钥、公开仓库或自备服务器、更新界面和新的 ADR。
- **公开发布前**（ADR-0022）：补 README、LICENSE、第三方许可证（mygo、ghostty、字体、图标、移植自 Orca 的 Chat 噪声规则）；决定要不要代码签名，没有签名时 SmartScreen 会警告。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
