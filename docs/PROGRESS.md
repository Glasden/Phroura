# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3；沙箱的结论见 `spikes/03-agent-sandbox`）：Codex 命令的默认超时、被杀时是否保留部分输出，要等确认流程的 `wait` 有了再测。
- **S6 分屏的真机验证**（ADR-0015，`spikes/06-panes`）：状态条的列行和 ADR 的表对得上；60×16、50×16 下真实的 Claude Code、Codex 还能用，定下硬下限；拖出标签转交 `Drag(value)` 的场景进 `view/e2e`；切换不同尺寸组的成员时重排看不出闪动；`Absolute` 平铺时组的状态在分割、关闭后不丢。
- **S7 spawn 的启动和信号**（ADR-0016，`spikes/07-spawn`）：那一行命令经真实的账号切换工具时进程树和环境变量对、退出码拿得到、慢启动 rc 吞掉时能判失败，zsh、fish 下尾部和退出码的行为；bubblewrap 这类开了 PID 命名空间的沙箱里 `join` 能否判断（protocol §6.12 第 2、3 条）；Esc 打断在两边的事件和 transcript 标记的时序；Claude 的 `Stop` 的 `background_tasks`、`session_crons` 字段；Codex 子代理时 `Stop` 的次数和间隔（回合内等子代理时是否只有一个）；`codex exec`、`claude -p` 收到 SIGINT 是被杀还是自己退出；首条 prompt 加 `--resume` 两边是否可用；`codex exec` 怎么取 session id；Claude 的 `excludedCommands` 能否逐子命令放行；Codex 作父 agent 时阻塞 `join` 的工具超时。

## 骨架

- **终端的右键菜单**（DESIGN §9.16）：现在沿用插件的原生菜单；自写要等 mygo 补上 DESIGN §13 列的接口。
- **拖放的漏网情况**（DESIGN §9.12）：拖得极快、上传层还没画出来就松手时，文件不上传，Windows 路径（含本机用户名）会进输入行；要等 mygo 补上 DESIGN §13 列的接口。
- **Ctrl+点击的其余部分**（DESIGN §9.12）：不按 Ctrl 的悬停提示（连同设置"终端"分组里的开关）、中文相对路径的识别，都要 mygo 先提供接口（DESIGN §13）。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）。真的合盖、换网络时的表现待实测（keepalive 发现静默断开由 `TestSilentDrop` 模拟）；服务器端断开、等待重试时窗口获得焦点立即重试（2026-11-03）已在真机上验证过。
- **截图和剪贴板的遗留**：150% 缩放下 `preview.screenshot` 的 `scale` 没测（测试机的显示器是 100%）。窗口最小化时截图要等满 5 秒才返回 `not_ready`，可以改成立即返回、说明窗口最小化了。剪贴板被别的程序占着时，mygo 在主线程上最多重试 1 秒，点"复制"后窗口会卡这么久，看是否需要给 mygo 提改成异步。
- **正式终端 e2e 的缺口**（`cmd/phroura/e2e`）：首次设置的真实写入、选文件和下载的原生对话框、等待重试时窗口获得焦点立即重试。通知、任务栏按钮的显示、剪贴板和拖放在窗口外、动的是用户的桌面，不进场景。
- **分屏和子 agent 的前置修复**：hook 读入上限（64 KiB 时长回复的 `Stop` 整条丢掉，stdin 和 argv 拆成两个常量）；超出 `MaxSessions` 的标签被标成已结束并从记住的标签里删掉（ADR-0015）；`tmux.newSession` 的 `cols`、`rows` 和建好后叫轮询立刻查一次（protocol §6.5）；agent 识别不扫 prompt（protocol §5.2）；`internal/archtest` 禁止适配器之外的 kind 分支，并修掉 `deploy/setup.go`、`view/setupchanges.go` 对 pi 的特判（ADR-0016）。
- **窗格组**（ADR-0015）：还没开始。先过 S6，做到拖标签分屏、图标、平铺、布局恢复都在真机上跑通算完。
- **`phroura spawn`**（ADR-0016）：还没开始，protocol §5.5、§6.12、§7.7 已定义。先做 `exec` 模式，再做 `tui` 模式；`send` 不在第一版。做到 Claude Code、Codex 都能并排跑完一轮并由 `join` 拿到回复，附上参考 skill 算完。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
