# 进度

只列还没做完的事。判断一个功能有没有：`docs/adr/README.md` 索引里已采纳的 ADR 决定要做的、加上 `docs/protocol.md` 定义的，除了下面列出的都已落地。

## 待验证（spike，结论写进 `spikes/<名字>/README.md` 和对应 ADR）

- **S3 的 E-3**（ADR-0003，protocol 附录 E-3）：Codex 命令的默认超时、被杀时是否保留部分输出，等确认流程的 `wait` 有了再测。
- **委派的后续阶段**（ADR-0027，`spikes/15-delegation/README.md`）：W2（后台等待进程跨压缩能活多久，不通过就在 skill 写明压缩后重新 `await`）；阶段 2 的原地重启先过 R1、R2；阶段 3 的 `stop` 先过 S-stop，并等用户真的开始打断。
- **Git 面板的阶段 3、4**（ADR-0031）：阶段 3 先定 worktree 里的会话归哪个项目（ADR-0032 按路径前缀归入，项目外的会落进"其他会话"）、默认建在哪；阶段 4 先过 G-auth（`spikes/17-git-write/README.md`）。
- **原生子代理的显示**（ADR-0044，`spikes/21-claude-subagents/README.md`）：四步都已落地，依据只到 S21 和夹具。S21 没跑的几项还要在真实的 Claude Code 上看：bypass 权限模式下工作流的确认框和子代理的权限框出不出现、Claude 进程中途没了之后文件的样子、`--resume` 之后新旧代理文件怎么共存、排队中的工作流代理 journal 什么时候写 `started`；另有 `background_tasks` 里后台 shell 的 `type` 是什么（现在数进 `other`）、它结束时有没有新的 `Stop`（没有的话“后台 N”会留到下一回合）。结论和夹具对不上的改适配器，对得上就删掉这条。
- **Chat 的委派卡片和结果条**（ADR-0045，`spikes/22-delegation-anchor/README.md`）：2026-11-12 在 Windows 上连真实服务器验证过（第 4 级）：真实的 Claude Code 2.1.322 接模拟模型，子 agent 是 exec 模式的替身预设。回执和 `announced` 带 caller，任务卡挂在发起它的后台 `Bash` 下面，结果卡先接在任务卡下、`await` 取走后挪到那条通知处、不重复，原生子代理的通知变成结果条、点开是它的记录（结果条已由 ADR-0046 的结果卡替换）。还没看过的：真实 Codex 的 TUI 子会话（"看完整报告"切到子会话的 Chat，只有夹具）。Claude 的 exec 预设没有解出来的回复文件，"看完整报告"打开的 `result.md` 是原始 JSON 信封；默认预设都是 TUI，回复文件是纯文本。Codex 的原生子代理在 Chat 里还没有适配器，不出结果卡。
- **原生子代理和工作流的结果卡**（ADR-0046）：2026-11-12 验证到第 4 级（真实的 Claude Code 2.1.322 接模拟模型，结果有 Markdown、JSON、helper 截断过的 JSON 和一个出错的代理；场景 `TestChatResults`）。还没做的：
  - "完整结果"打开的是整个汇总文件，压缩成一行，`result` 排在脚本原文和路径后面，开着换行也难读。只取出 `result` 不截断地显示成同样的大纲，或者文件查看器把单行的 JSON 格式化后显示，做了一种算完。
  - 结果断在字符串里时，字符串末尾和下面一行各有一个"…"，按 DESIGN §9.20 是有意的，真机上看着重复；要改就只留一个。
  - 第 5 级：真实模型跑出的工作流结果（多半超过 8000 字符、被 Claude Code 先截过一次）还没在卡片上看过。
- **Claude Code Mode 的 Chat**（protocol §6.13）：适配器照 Claude Code 2.1.325 在 auto、bypass、acceptEdits 三种模式下的真实记录写的，夹具 `claude-codemode.jsonl`，验证到第 2 级。代码分派的子代理、代码里跑的 `phroura delegate`、后台代码叫醒的回合见 ADR-0052，第 2 级，还要在真实会话里看一次子代理的结果卡（代码 await 子代理时还有没有 `<task-notification>`）。还没看过的：代码里调 `Workflow` 时工作流的卡片能不能对上那次调用（`runId` 在嵌套调用的结果里，Workflow 立刻返回，应该没问题）；代码在后台跑时读到的图片放在哪（同步跑时在 `REPL` 的结果里，后台跑时 `REPL` 的结果只有 `(dispatched #N)`）；Code Mode 下 Chat 的发送和就绪判断。实验功能，Claude Code 升级后要回归。
- **手机端**（ADR-0047、0049、0053，`spikes/23-mobile-flutter/README.md`）：S23 已通过，K1 按用户日常使用的结论算。规范在 `docs/DESIGN-mobile.md`；还没设计的在 §15：输入（协议见 ADR-0050），通知和常驻通知，字号放大和应用图标；`form` 的页签（§15）。材质是立体玻璃（ADR-0051，§9），没验证的几项在 ADR-0051“接下来”和 §15。`mobile/`（`mobile/README.md`）的界面做完了第一版：消息、动态、项目三页和动态条，对话页（对话、动态两侧，输入只有最小可用的一版），等你处理的面板和各种框，设置页（§14），项目的添加和管理（§8）。2026-11-14 接上了真实数据（ADR-0053）：连接在前台服务里，通知正文取 serve 的回合摘要（protocol §6.22），钥匙和主机的保存，手机开关的读取和 24 小时的连接记录。2026-11-14 上过真机。还没做：搜索，打开链接前的 URL 规范化（桌面的 `urltext`，现在只放行纯 ASCII 主机名的 http/https），几个页面各自写的小组件收进 `lib/ui`，动态页显示已关掉的会话的事件（`ActivityEvent` 没有标题，页面跳过找不到会话的事件），项目组头的分支（真实数据里没有），系统的“降低透明度”（Flutter 拿不到）。还没开始：hook 状态落盘（Codex 在手机上的状态，另写 ADR），serve 只开放 Chat 方法的模式。
- **手机端的发送和作答**（ADR-0050）：protocol §6.14、§6.20、§6.21 和 proto、helper 都做了，S24（`spikes/24-mobile-answer/README.md`）对真实的 Claude Code 跑过 helper 的真 serve，包括真实模型（C1）。helper 已把 `ExitPlanMode` 的 `text` 改成只放计划（protocol §6.13）；手机端的面板已经接上真实数据源（`LivePrompts`），还没在真机上对真实的 Claude Code 作答过；Codex 只能发送，审批仍在终端。手机端接上之后，桌面要不要把发送换到 `chat.send` 再定（ADR-0050 第 5 条）。
- **手机端的模型选择**（ADR-0056，DESIGN-mobile §5.4，protocol §6.23）：输入框的收起和展开、仪表盘、强度滑条、表单和模型列表、切换中的等待、切换时的确认框、`/model` 拦截，以及 serve 的 `chat.model`（桌面和 serve 共用 proto 里的命令表），都做了，验证到第 2 级（helper 的假 tmux 测试、无窗口测试和截图）。还没做：真机上看收起和展开跟键盘一起动的观感、滑块透镜的折射（测试引擎画不出着色器的折射，现在的参数没在真机上看过）；对真实的 Claude Code 和 Codex 跑 `chat.model`（命令能不能被收下、确认框会不会被读成 `dialog`、用户行的文字是不是和命令一致）。
- **手机端的附件**（ADR-0055，DESIGN-mobile §5.4）：“+”菜单、照片在手机上重新编码、加入就上传、离开对话页删掉没发的、用户气泡里显示发出的图片，都做了，验证到第 2 级（无窗口测试和截图）；2026-11-14 在真机上录屏看过菜单的展开、收起和玻璃。还没在真机上试：拍照、系统的照片选择器、选文件（SAF）、HEIC 和 GIF、超大图和转正、上传和发送、切到后台时的上传、离开对话页时删掉没发的。没做：拍照时 Android 杀掉应用后取回照片（image_picker 的 `retrieveLostData`）。core 上传的集成测试（`PHROURA_IT_SSH=1`）还没跑过。

## 骨架

- **Chat 发送的缺口**（ADR-0023、0034）：打断后 Claude 放回它输入框的那句话，没有放回 Chat 的输入框；运行中发送、排队没做；Codex 的提示框嵌入和中断仍在终端里做。
- **打开会话时显示 Chat**（ADR-0054）：验证到第 2 级（`internal/app` 的 `TestChatOpen*`）。还没在 Windows 上连真实服务器看过：新建 Claude、Codex 会话时从终端切到 Chat 的时机和跳变观感，15 秒够不够（慢服务器、首次信任对话框）。
- **Chat 的其余缺口**（ADR-0023）：`/rewind` 的分支两支都显示，不能跨条选择；Codex 重启后没开着 Chat 的会话要等下一个 hook 才有入口，因为只有开着的才记在 `state.json`。
- **委派的缺口**（ADR-0027）：
  - 第 2 轮起，启动前就脏的文件数不出这一轮的增删，显示成 `+? -?`。在 base 时保存这些文件的内容（protocol §6.12）算完。
  - 沙箱里的 agent 批准 `delegate`、`send` 时看不到简报里的 check，check 却在沙箱外运行（protocol 附录 C）。改成只在 `await` 里跑，或者让批准看得到，算完。
  - 父会话的"没取走"标记来自子会话的快照，子会话被自动关闭（ADR-0018）后就没了。要 serve 另列已关闭的委派。
  - Phroura 会话里父 Claude 的 Bash 在 PATH 里找不到 `phroura`，原因未查。
- **Git 面板**（ADR-0031）：按块操作没有键盘和读屏入口（mygo 的按钮条 Tab 走不到，要么给正文加快捷键，要么等 mygo 让它进焦点顺序）。serve 的 git 配置视图：facts 和 `split` 只中和开始时已配置的过滤器，途中改配置会和枚举竞争（protocol §6.12），换成只读系统、全局、仓库三层白名单键的受控视图算完，不分组的旧比较的 clean 过滤器一起改。
- **浏览器控制**（ADR-0035）：agent-browser 的守护进程总在服务器回环上开一个流媒体端口，状态条会冒出"新端口"，helper 认出来不报算完。
- **拖放的漏网情况**（DESIGN §9.12）：拖得极快、上传层还没画出来就松手时，文件不上传，Windows 路径（含本机用户名）会进输入行；要等 mygo 补上 DESIGN §13 列的接口。
- **Ctrl+点击的其余部分**（DESIGN §9.12）：不按 Ctrl 的悬停提示（连同设置"终端"分组里的开关）、中文相对路径的识别，都要 mygo 先提供接口（DESIGN §13）。
- **serve 重启时的界面**（DESIGN §9.10）：状态条没有"重启中"，端口、会话结构还显示重启前的快照。显示这个状态、相应位置不再当成实时数据算完。
- **secret 目录校验失败的告警**（protocol §6.10、DESIGN §9.6）：卡片只说存储不可用，校验失败到不了界面，`widget.ToastSecurity` 除了测试没人用。失败时弹它算完。
- **断线重连的隧道**（ADR-0005）：隧道随旧连接关闭，预览页要等 agent 再 `preview.open`。换到新连接且 ID 不变算完。
- **截图和剪贴板**：窗口最小化时截图要等满 5 秒才返回 `not_ready`，改成立即返回、说明窗口最小化了。别的程序占着剪贴板时 mygo 在主线程上最多重试 1 秒（`cmd/phroura/platform.go` 的 `WriteClipboard`），所有复制都会让窗口卡这么久，要给 mygo 提改成异步。
- **设置页 agent 卡片的两处毛病**（DESIGN §11.4，protocol §7.6）：目录判失败时只在右上角写"失败"，不标是哪个文件、为什么（比如 skill 目录是循环链接，看起来像 hook 坏了），在失败的文件上标出原因算完。几个目录经链接共用同一个文件时，点"启用"后排在后面的报 `changed since check`，重新算出来没东西要写时判 `ok` 算完。
- **Codex 的 API 失败后左栏一直显示运行中**：只对不是派发出来的会话（子会话看折叠）。回合因 API 错误结束时 Codex 什么都不发，到下一个事件才恢复（protocol 附录 B）。要 serve 也读 rollout 末尾。
- **更多 agent**（ADR-0009）：Claude Code、Codex、pi 已接上。按顺序再加 omp（复用 pi 的扩展模板）、opencode（先有 phroura 自己的会话索引，helper 读不了 SQLite）、agy（先写 ADR 放宽不变量 6）、dsh（一个进程多个对话）；Gemini 只识别，agy 落地时决定去留。
- **首次启动的窗口可能超出屏幕**：默认 1440×900 不看工作区，1024×768 上标题栏被裁到屏幕外。按工作区收窄默认尺寸算完。
- **应用内自动更新**（ADR-0022）：发布版换成 `mygo build -upload` 和 mygo 的更新器，要签名密钥、公开仓库或自备服务器和新的 ADR；界面和重启复用开发通道（ADR-0036）。
- **公开发布前**（ADR-0022）：补 README、LICENSE、第三方许可证（mygo、ghostty、字体、图标、移植自 Orca 的 Chat 噪声规则）；决定要不要代码签名，没有签名时 SmartScreen 会警告。

## 维护这份文件

- 每条写缺什么、做到哪一步算完，一两行。不写经过、日期和实现细节，实现看代码和 ADR。
- 有了新的待办、或者 ADR 落地时留了没做完的部分，就加一条；做完就删。
- 只剩真机验证、观感待看的不列，写进对应 ADR 的状态。
- 控制在 40 行以内。
