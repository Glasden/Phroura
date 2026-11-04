# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3；沙箱的结论见 `spikes/03-agent-sandbox`）：Codex 命令的默认超时、被杀时是否保留部分输出，要等确认流程的 `wait` 有了再测。
- **S6 剩一项观感**（ADR-0015，其余实测见 `spikes/06-panes`）：切到尺寸过期的成员时看不看得出闪动，数字是 90 到 204 ms，要用户在前台看一次。看得出来的话，组变尺寸时也给隐藏成员发 resize。

- **spawn 用真实模型跑一轮**（第 5 级）：`cmd/phroura/e2e` 的场景只用 shell 命令；真实的 Claude Code、Codex 二进制配假模型在真机上手动跑过，都能作父 agent 和子 agent。还差真实模型下的长任务和 `--resume`，要真实凭据，升级正式版后试。

## 骨架

- **终端的右键菜单**（DESIGN §9.16）：现在沿用插件的原生菜单；自写要等 mygo 补上 DESIGN §13 列的接口。
- **拖放的漏网情况**（DESIGN §9.12）：拖得极快、上传层还没画出来就松手时，文件不上传，Windows 路径（含本机用户名）会进输入行；要等 mygo 补上 DESIGN §13 列的接口。
- **Ctrl+点击的其余部分**（DESIGN §9.12）：不按 Ctrl 的悬停提示（连同设置"终端"分组里的开关）、中文相对路径的识别，都要 mygo 先提供接口（DESIGN §13）。
- **断线重连的终端侧**（ADR-0005）：自动重连、重连后重做 helper、serve、通道 A 并重新 attach 各标签、状态条的次数和倒计时及重试按钮已有。剩下：隧道换到新连接且 ID 不变（现在随旧连接关闭，预览页要等 agent 再 `preview.open`）。真的合盖、换网络时的表现待实测（keepalive 发现静默断开由 `TestSilentDrop` 模拟）；服务器端断开、等待重试时窗口获得焦点立即重试（2026-11-03）已在真机上验证过。
- **截图和剪贴板的遗留**：150% 缩放下 `preview.screenshot` 的 `scale` 没测（测试机的显示器是 100%）。窗口最小化时截图要等满 5 秒才返回 `not_ready`，可以改成立即返回、说明窗口最小化了。剪贴板被别的程序占着时，mygo 在主线程上最多重试 1 秒，点"复制"后窗口会卡这么久，看是否需要给 mygo 提改成异步。
- **正式终端 e2e 的缺口**（`cmd/phroura/e2e`）：首次设置的真实写入、选文件和下载的原生对话框、等待重试时窗口获得焦点立即重试。通知、任务栏按钮的显示、剪贴板和拖放在窗口外、动的是用户的桌面，不进场景。
- **窗格组**（ADR-0015）：还没开始。S6 已验证平铺、转交和尺寸（`spikes/06-panes`）。做到拖标签分屏、图标、平铺、布局恢复都在真机上跑通算完，拖出标签转交的场景进 `view/e2e`。
- **`phroura spawn` 的 `tui` 模式**（ADR-0016，实测见 `spikes/07-spawn`）：`exec` 模式、批量、`--resume` 和参考 skill（`docs/skills/delegate`）已有；内置的 `default` 预设现在返回 `unsupported`，`--split` 只校验不生效。还缺适配器的启动和回合判定、附录 B 的 `StopFailure`、`SubagentStart`、`SubagentStop`，以及并排（要先有窗格组）。做到 Claude Code、Codex 都能并排跑完一轮并由 `join` 拿到回复算完；`send` 不在第一版。
- **启动预设的编辑**（DESIGN §11.4）：现在要手写 `settings.json` 的 `presets`，重连后才生效。做到设置页能增删改、改完立即生效算完。
- **spawn 认父会话**：`children` 和 `join --name` 按 socket 和 `$N` 认，tmux server 重启后 `$N` 会复用，新会话可能看到上一轮同号会话的子 agent。把 server 的身份也比上算完。
- **快照里带 `$` 的路径**：tmux 的格式输出把 `$` 写成 `\$`，会话目录含 `$` 时快照里的路径是错的。读回时还原算完。
- **API 失败后左栏一直显示运行中**：回合因 API 错误结束时 Claude 只发 `StopFailure`（现在没装，靠 60 秒后的 `idle_prompt` 恢复），Codex 什么都不发（到下一个事件才恢复，protocol 附录 B）。Claude 装上 `StopFailure` 就好；Codex 要 serve 读 rollout 末尾。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 控制在 40 行以内。
