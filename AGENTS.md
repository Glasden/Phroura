# Phroura

Windows 上的个人终端，专为"SSH 到云服务器、在上面用 Claude Code / Codex 做 vibe coding"优化。终端自己持有 SSH 连接；服务器上部署一个 helper，让 agent 能主动调用终端的能力：网页预览、截图、隐私输入、通知、会话状态。

## 文档

已经定下来的东西都在文档里，做了什么、还缺什么看代码和 `docs/PROGRESS.md`：

- `docs/protocol.md`：helper ↔ 终端的协议规格（两条通道、方法、权限分级、错误码、CLI）。实现任何一端之前先读；改协议先改它。
- `docs/adr/`：已做的决定，从 `docs/adr/README.md` 的索引看起。已采纳的 ADR 不要推翻，要改就写新的 ADR。
- `docs/DESIGN.md`：视觉与交互规范（布局、token、字体、动效、组件、焦点规则、i18n）。写界面之前先读。
- `docs/PROGRESS.md`：待办和待验证的 spike。判断某件事做没做，看它。
- `docs/skills/delegate/`：`phroura spawn` 的参考 skill。`phroura setup` 不安装它，用户自己拷过去改（ADR-0016）；改 spawn 的退出码和用法时要一起改。
- mygo 的文档随 Go 模块一起下载，在 `$(go env GOMODCACHE)/github.com/egoist/mygo@<版本>/docs/`。常用的几篇：终端 `plugins/terminal.md`、WebView `ui/web-view.md`、无窗口测试 `ui/testing.md`、自动化 `plugins/automation.md`、线程 `ui/views.md`。mygo 迭代很快，以锁定版本的源码为准，不要凭印象写 API。

## 系统结构

```
Windows：phroura.exe（mygo 原生 UI；左栏会话、中栏终端、右栏预览）
 └─ 一条 SSH 连接（x/crypto/ssh），上面复用：
     ├─ PTY 会话   tmux attach -t =ph-<项目>-<n>     左栏一行 = 服务器上一个 tmux session（ADR-0002）
     ├─ SFTP       文件浏览和预览、粘贴上传、部署 helper
     ├─ exec       phroura serve --stdio             通道 B：终端 → 服务器（端口、tmux、路径解析、git、secret）
     ├─ streamlocal ~/.phroura/run/phroura.sock      通道 A：agent → 终端（预览、截图、隐私输入、通知、状态）
     └─ direct-tcpip                                 端口隧道，给右栏的网页预览用
服务器（Linux amd64/arm64）：~/.phroura/bin/phroura，静态 Go 二进制；既是 agent 调用的 CLI，也是 serve
```

## 目录

| 路径 | 内容 |
|---|---|
| `cmd/phroura/` | 终端应用入口，目标平台 windows/amd64。`rsrc_windows_amd64.syso` 是应用图标和版本信息，由 `scripts/appicon/build.py` 生成，不要手改 |
| `cmd/phroura/e2e/` | 正式终端在 Windows 上的场景：连接、部署、恢复标签、左栏列表、预览、权限卡片、隐私值、断线重连、命令面板、终端搜索、右栏自动显示和 worktree、派发子 agent、窗格组和它的显示模式、子 agent 自动分屏和结束时关标签、子代理设置（总开关、预设的展开收起、可见性、自动关闭）、关闭窗口和托盘、再次启动。连专用的服务器账号，账号里没有 `~/.phroura-e2e` 就拒绝运行；怎么准备、怎么跑见它的 `doc.go` |
| `cmd/phroura-helper/` | helper 入口，目标平台 linux/amd64、linux/arm64，`CGO_ENABLED=0`；部署到服务器后叫 `phroura` |
| `cmd/drive/` | mygo automation socket 的命令行客户端（元素树、等文字、点击、输入、截图），手动驱动 `-e2e` 构建和参考界面窗口；和被驱动的程序在同一台 Windows 上运行 |
| `internal/drive/` | automation 的客户端库：元素树、选择器、输入、截图，以及起被测程序（独立的 socket、收集日志、关窗）。`cmd/drive` 和 e2e 场景都用它 |
| `internal/drive/drivetest/` | 场景的步骤（等日志、等元素、点击、按键、失败时留下截图和元素树），两处 e2e 场景共用 |
| `internal/proto/` | 通道 A/B 的消息类型、错误码、NDJSON 编解码。协议在代码里只有这一份实现 |
| `internal/sshx/` | 单次 SSH 拨号：读 `~/.ssh/config`、ssh-agent、known_hosts、keepalive、口令缓存，错误分成可重试和不可重试（`Retryable`） |
| `internal/conn/` | 连接管理：首次连接与断线重连的状态机、退避、停止条件（ADR-0005）。不依赖界面，重连后的恢复由调用方做 |
| `internal/pty/` | 服务器上带 PTY 的命令，作 mygo 终端的 `Options.Conn` |
| `internal/tunnel/` | 本机回环端口到服务器回环地址的隧道，按"主机 + 端口"建。连接级的资源，由 app 持有，通道 A 借用 |
| `internal/deploy/` | helper 的部署（protocol §3）和"加入 PATH"。内嵌的构建在 `helperbin/bin/`，由 `scripts/build-helpers.sh` 生成、不进仓库；缺了照样能编译和测试，终端只检查不上传 |
| `internal/chana/` | 通道 A 的终端侧：服务器上的 run 目录、token、streamlocal 监听，hello 和各方法的处理。展示交给 `Previewer` 这类接口 |
| `internal/chanb/` | 通道 B 的终端侧：经 exec 起 `serve --stdio`、hello、自动订阅，serve 退出时退避重启并恢复订阅。快照经回调交给调用方 |
| `internal/localsettings/` | 本机 `settings.json` 的纯存储：可选覆盖值、未知字段保留、防抖原子写入；默认值由 app 提供 |
| `internal/panes/` | 窗格组的纯逻辑：分割树、成员与焦点、显示模式、并排的网格、尺寸计算和布局清洗，不依赖界面 |
| `internal/app/` | 控制器：conn.Manager、会话标签和终端、通道 A、隧道、预览页，把状态写进 `view.Model`。窗口系统经 `Platform` 接口注入，测试用假的 |
| `internal/ui/` | 界面：三栏、表单、确认卡片。逻辑要能在 Linux 上用 `ui.NewTester` 跑 |
| `internal/ui/widget/` | 基础组件（DESIGN §9），只读主题 token。根 view 一律经过 `widget.Frame`：它设主题，并每帧建 toast 层，没有它弹出层和对话框的进出场不播放 |
| `internal/ui/uitest/` | 无窗口界面测试的夹具：经 `widget.Frame`、注册内嵌字体、深浅两种模式 × 三种语言；设了 `PHROURA_SHOTS` 就把截图写进那个目录 |
| `internal/ui/view/` | 窗口的各个视图（标题栏、三栏、抽屉、卡片、状态条、设置页），只画 `Model`，用户的决定经 `Model.Do` 送出。参考界面截图和它们的夹具也在这里；`e2e/` 是参考界面窗口在 Windows 上的场景（焦点、按键、全部画面的截图） |
| `internal/ui/locales/` | 界面文字的目录（`en.json` 为源、`zh-Hans.json` 必须完整）和生成的 `catalog_gen.go` |
| `internal/ui/fonts/` | 内嵌的字体子集和 OFL 许可证，由 `scripts/fonts/build.py` 生成，不要手改 |
| `internal/ui/appicon/` | 应用图标的 SVG 源文件（DESIGN §9.18），手画的，待机和点亮两套，加上任务栏按钮的圆点角标 |
| `internal/ui/icons/` | 内嵌的 Lucide 图标子集、lobe-icons 的单色 agent 标志和两份许可证。名单在 `names.txt`、`brands.txt`，其余由 `scripts/icons/build.py` 生成，不要手改 |
| `internal/archtest/` | 只有测试：仓库级的依赖规则（不变量 1、5、7），以及适配器之外不许按 agent 名字写分支（ADR-0009），现有的泄漏登记成只减不增的表 |
| `internal/helper/` | helper 的 CLI 与 serve |
| `spikes/<编号>-<名字>/` | 技术验证，结论写进该目录的 README 和对应 ADR。不按产品标准维护，移植进正式代码时要重新审视 |
| `scripts/` | 开发和构建脚本 |
| `.github/workflows/` | `ci.yml` 是每次推送的检查，`release.yml` 由 tag 触发、建 draft Release；推到 `ci-*` 分支走一遍发版流程但不建 Release（ADR-0022） |

## 命令

| 命令 | 用途 |
|---|---|
| `go test ./...` | 单元测试和无窗口界面测试，Linux 上就能跑 |
| `go vet ./...`、`GOOS=windows go vet ./...`、`gofmt -l .` | 提交前必须干净 |
| `PHROURA_IT_SSH=1 go test ./...` | 再加上连本机 sshd 的集成测试（真的 streamlocal、direct-tcpip、tmux）；密钥的准备见 `spikes/01-mainlink/README.md` |
| `bash scripts/build-helpers.sh` | 构建两个架构的 helper 到 `internal/deploy/helperbin/bin/`，之后编译的终端会内嵌它们；`build-windows.sh` 会先调用它 |
| `go generate ./internal/ui/locales` | 改了界面文字的目录后重新生成 `catalog_gen.go`，和目录一起提交；测试会查它是否最新 |
| `python3 scripts/fonts/build.py` | 重新生成内嵌字体（要先装固定版本的 fontTools，见脚本开头） |
| `python3 scripts/icons/build.py` | 改了 `internal/ui/icons/names.txt` 或 `brands.txt` 后重新生成图标（只用标准库）；测试会查产物和名单是否一致 |
| `python3 scripts/appicon/build.py` | 改了 `internal/ui/appicon/` 的 SVG 后重新生成应用图标（要先装固定版本的 CairoSVG，见脚本开头） |
| `PHROURA_SHOTS=docs/screens go test ./internal/ui/view -run 'TestReferenceScreens/.*/(dark\|light)-zh-Hans'` | 界面有意改动后刷新 `docs/screens/` 的参考截图，看过再提交（DESIGN §12） |
| `bash scripts/build-windows.sh [-e2e]` | 终端的 Windows 产物（`phroura.exe`、`ghostty-vt.dll`）到 `dist/phroura/`；`-e2e` 带上 automation 插件、`drive.exe` 和场景 `e2e.exe`，本机数据放在 `Phroura E2E` 名下、不碰已安装的终端，`-data <目录>` 再换到指定目录。场景在桌面会话里、那个目录下跑：`e2e.exe -test.v -config <ssh_config> -host <别名>` |
| `bash scripts/build-release.sh` | 发布的产物（安装包、zip、`SHA256SUMS`）到 `dist/release/`，用 `mygo build`，版本取自 `mygo.json`；要先装 NSIS |
| `bash scripts/build-view-e2e.sh` | 参考界面的 Windows 窗口（`view-e2e.exe -e2e.screen <画面> [-e2e.term]`）和它的场景 `e2e.exe` 到 `dist/view-e2e/`。在桌面会话里、那个目录下跑 `e2e.exe -test.v`，做 DESIGN §12 第 4 级的检查；跑的时候别碰窗口 |

## 验证阶梯

按改动选够用的最低一级；汇报时说清跑到了哪一级、哪些没跑。

1. **单元和协议测试**（Linux，秒级）：`go test ./...`。协议编解码以 `docs/protocol.md` 里的 JSON 示例作为测试向量。
2. **无窗口界面测试**（Linux）：`ui.NewTester` 点击、输入、断言文字。改了外观就用 `tt.Image()` 导出 PNG 自己看一眼，不能只靠断言。
3. **SSH 集成**：测试里起进程内的 x/crypto/ssh 服务端；需要真 sshd、tmux 的用例，连一台真实的 Linux 主机。
4. **Windows 真机**：GUI 只能在登录着的桌面会话里运行，经 SSH 启动的进程没有桌面。构建时带 `-tags e2e` 打开 mygo 的 automation 插件，经它的 socket 读元素树、发输入、截取 PNG。
5. **端到端**：Windows 上的 Phroura 连到真实的 Linux 服务器，跑真实的 tmux、Claude Code 和 helper。

## 不变量

每一条都写明为什么、由什么守护。标"待加"的检查在 `docs/PROGRESS.md` 里有对应的待办。

1. **服务器上的路径一律用 `path`，不用 `path/filepath`。** 终端跑在 Windows 上，`filepath.Join` 会拼出反斜杠。守护：`internal/archtest` 的 `TestServerPathImports`，处理服务器路径的新包要加进它的目录表。
2. **协议在代码里只有 `internal/proto` 一份实现。** 改协议的顺序：先改 `docs/protocol.md`，再改 proto，再改两端。新增方法、新增可选字段不升协议版本，不兼容的变更才升。终端内嵌并自动部署 helper，两端始终由同一个提交构建。守护：`internal/proto` 的测试向量取自 protocol.md 的示例，新方法要补上它的示例。
3. **secret 值、SSH 私钥和口令、通道 A 的 token，不进任何日志、错误信息、活动日志和 agent 能看到的输出。** 隐私输入框存在的意义就是让值不经过对话上下文。守护：sshx 和 helper 的测试检查口令、私钥、token 不进错误和输出；`internal/app` 的 `TestSentinel*` 扫描终端的日志、活动日志和 toast。
4. **影响本机的 agent 动作必须经过权限分级（protocol §5.3），不为图方便加 `auto` 例外；agent 动作不抢键盘焦点、不切换标签页（§5.6）。** 服务器上的 agent 可能被仓库内容或网页提示注入。守护：`internal/ui/view` 的 `TestRequestsDoNotTakeOver`（请求来时焦点、标签和布局不动）和 `TestCardArming`；`internal/chana` 的 `TestPermissionLevelsAndFloors`（级别和下限）、`TestPreviewTargetsCannotBypassConfirmation`（各种 URL 写法不落到 auto）；`internal/app` 的 `TestPermissionRequestsDoNotTakeOver` 和 `TestPermissionUnknownRoutesDoNotUseDisplayFallback`（解析不到会话时不借用显示中会话的授权）。`agent.spawn` 批准后的复核由 `internal/chana` 的 `TestSpawnRouteHolds`、`TestSpawnDisabledWhileCardWaits`、`TestSpawnSettingsRecheckedBeforeLaunch`、`TestSpawnSettingsReadUnderPolicyLock` 守着，子代理的可见性不放宽任何级别（ADR-0018），由 `TestSpawnVisibilityUsesVerifiedPane` 守着。用户开着"产生变更时显示变更预览"时的例外见 ADR-0014，由 `TestAutoChangesDoNotTakeOver` 守着；开着"子 agent 自动分屏"时的例外见 ADR-0017，由 `internal/app` 的 `TestAutoSplitDoesNotTakeFocus`、`TestSpawnNeverChangesLayoutByDefault` 守着。子 agent 的会话结束时关标签的例外见 ADR-0019，由 `internal/app` 的 `TestEndedChildLeavesTheKeyboard`、`TestEndedChildLeavesWhatIsTyped` 守着。图片的自动放大只响应用户的操作，`TestAgentFilesDoNotTakeOver` 和 `TestAutoZoomFirstPick` 守着。服务器上的改名不移动键盘，`internal/ui/view` 的 `TestRenameOnTheServerLeavesTheKeyboard` 和 `internal/app` 的 `TestPaneSnapshotRenameKeepsTheKeyboard` 守着，真机场景是 `cmd/phroura/e2e` 的 `TestRenameLeavesTheKeyboard`。
5. **本地只监听回环地址（127.0.0.1、::1）。** 隧道绑到局域网，等于把服务器上的开发服务开放给同网的人。守护：`internal/tunnel` 的 `TestListenLocalLoopbackOnly` 和 `internal/archtest` 的 `TestLocalListenersOnlyInTunnel`。
6. **`phroura hook` 永远以退出码 0 退出、stdout 不输出任何内容、1 秒内结束。** Claude Code 会把部分 hook 的 stdout 加进对话上下文；hook 报错或卡住会打断 agent。守护：helper 的 `TestHook`，以及 `cmd/phroura-helper` 起真实进程的 `TestHookProcess`（stdin 不关闭、socket 不回复）。
7. **helper 不假设服务器上装了什么。** 静态链接，只依赖 Go 标准库和 `/proc`；tmux、git 是可选依赖，缺了就降级，不能整体失败。守护：`internal/archtest` 的 `TestHelperDependencies`（依赖闭包只许标准库和 helper 自己的包）；`internal/helper` 的 `TestNoTmuxServe`、`TestNoTmuxHookAndStatus`（PATH 里没有 tmux 时 serve、hook、status 照常）。
8. **主线程不做阻塞 I/O。** mygo 的 view、事件监听、`OpenLink` 这类回调都跑在主线程上。SSH、SFTP 调用放进 goroutine，结果用 `Window.Update` 回到主线程。终端界面卡住是致命的。守护：代码评审，暂无自动检查。
9. **颜色只从主题 token 取，`internal/ui/theme` 以外不写颜色字面量。** 对比度和"窑红只表示需要你处理"（DESIGN §5）只有在颜色集中管理时才守得住；组件用 `theme.Of(c)`。守护：`internal/ui/theme` 的 `TestNoColorLiteralsOutsideTheme`（`spikes/` 除外）和 `TestContrast`。

## 常见任务的固定顺序

- **新的协议方法**：`docs/protocol.md`（参数、结果、错误、权限级别、CLI 映射）→ `internal/proto` 的类型和测试向量 → 终端侧处理 → helper 侧 CLI → 如果 agent 需要知道，再改 protocol 附录 C 的 agent 说明。
- **新的 agent**（ADR-0009）：`docs/protocol.md`（kind、hook 映射、setup 的文件）→ `proto.Agents` 一条 → helper 的 `agent_<kind>.go` 适配器 → `view.AgentInfo` 一条（标志先在锁定版本的 lobe-icons 里找，名字写进 `internal/ui/icons/brands.txt` 再生成；没有才用 Bot）→ 夹具。三张表由一致性测试绑在一起，漏改哪张都会失败。
- **读取 agent 的内部数据**（会话记录、hook 输入）：按 agent 写适配器，某一条解析失败只跳过这一条。格式随 agent 版本变化，测试夹具用真实文件的脱敏片段。
- **界面改动**：先读 `docs/DESIGN.md`，颜色和尺寸只取自主题 token，界面文字只取自 `internal/ui/locales`。改完导出截图看效果。
- **新的设计决定**：写 ADR（提议 → 已采纳）；结论依赖实测的，先做 spike，ADR 状态写"待验证"。
- **发版**（ADR-0022）：改 `mygo.json` 的 `version` → `CHANGELOG.md` 加同名一节 → 提交 → 推送 `v<版本>` tag → 看过 draft Release 后发布。
- **平台相关代码**：放进 `_windows.go` / `_unix.go` 文件，不在业务逻辑里写 `runtime.GOOS` 判断；快捷键经"主修饰键"抽象。

## 协作

- 文档和提交信息用中文；代码、标识符、CLI 输出用英文（CLI 输出给 agent 读，英文最稳）。
- 主干 `main`：单提交的修复和文档直接进 main；要分几个提交的功能开分支做，rebase 合并，保持线性历史。提交信息写成 `模块：做了什么`，原因写在正文。

## 已知的坑

- mygo 要求 Go ≥ 1.27.3。本地 Go 较旧时，靠 go.mod 的 `go` 行自动下载新工具链（`GOTOOLCHAIN=auto`）；不要设成 `local`。
- helper 要构建 linux/amd64 和 linux/arm64 两个架构。交叉编译 Windows 版不需要 cgo：libghostty-vt 在运行时加载。用 mygo 的打包命令时由它放进产物；直接 `go build` 时要把 `ghostty-vt.dll` 放在 exe 旁边。
- mygo 里在同一位置交替出现的元素（比如连接前的占位和终端）要用不同的 key（`c.Key(...)`）。否则后出现的沿用前一个的状态，`AutoFocus` 只在元素创建那一帧生效，就不会触发。
- 没有 key 的元素按它在父元素里的序号定身份，所有 overlay 共用一个父元素。前面的 overlay 一出现或消失（比如从菜单项打开对话框，菜单在下一帧关掉），后面的弹出层、对话框就整个重建，状态和焦点都丢。`internal/ui/widget` 用 `keyOverlay` 在打开时给 `PopoverBase`、`DialogBase`、下拉的列表加稳定的 key；只能在打开时加，关着时它们一个元素也不建，key 会落到下一个元素上。
- 最后一个窗口关闭后 `App.Run` 立刻返回、进程退出。要等网络的清理放在 `App.Run` 返回之后做，不要从 `OnClosed` 起 goroutine。
- WebView2 把 HTTP 4xx 当作导航失败（触发 `OnDidFailLoad`），页面却照样显示。判定加载失败前，先确认服务器有没有响应。
- tmux 把 `new-session` 的 `-s`、`-c` 和 `rename-session` 的新名字当格式展开，`#(cmd)` 会执行。名字经 `proto.TmuxLiteral`，目录用 `runIn`，不要直接传。
- tmux 3.4 打印时把后面跟字母、`_`、`{` 的 `$` 写成 `\$`，别的版本不写，运行中的 server 也可能和 PATH 上的 tmux 不是一个版本，不能看版本号。读 `-F`、`display-message -p` 里可能带路径或名字的输出，分隔符用 `proto.NewTmuxSep`，读回先过 `proto.TmuxPrinted`。
- attach tmux 用 `tmux -u`：sshd 给 exec 的环境未必有 UTF-8 locale，没有时中文和 agent 的符号会显示成下划线。
- SSH 首次连接只对 `*sshx.HandshakeError`（认证开始前就失败）重试；断线重连另外还重试 TCP 连不上和超时（ADR-0005）。认证失败、主机密钥失败永不自动重试：重试只会被服务器的 fail2ban 之类封掉。
- 直接 `go build ./cmd/phroura` 时，内嵌的是 `internal/deploy/helperbin/bin/` 里现有的 helper，可能是旧提交构建的，连上服务器就会把它部署过去。要拿去用的 exe 一律经 `scripts/build-windows.sh` 构建。
- mygo 锁定到具体的 commit 伪版本；升级 mygo 单独一个提交，并重读变化的文档。
- view 在主线程读 state，别的 goroutine 改 state 用 `Window.Update`。
- 终端插件没有自定义 OSC 的回调：私有序列要在 `Options.Conn` 的 reader 层自己解析并剥离。
- tmux 不转发里层 shell 的 OSC 7，所以在 tmux 里 `Terminal.Dir()` 拿不到目录。改用 serve 的 `path.resolve`，它读 `pane_current_path`。
- `ListenUnix` 不展开 `~`；sshd 默认 `StreamLocalBindUnlink no`。要先用 SFTP `RealPath(".")` 拿到 home，删掉残留的 socket，再监听。
- agent 的 Bash 工具执行命令时，stdout 是管道而不是 PTY，打印出来的转义序列到不了终端。这就是通道 A 走 socket 而不走 OSC 的原因。
- `x/crypto/ssh` 不读 `~/.ssh/config`；Windows 的 ssh-agent 是命名管道 `\\.\pipe\openssh-ssh-agent`。
- sshd 默认 `MaxSessions 10`，每个 PTY、SFTP、exec 各占一个名额。轮询放进常驻的 serve，不要每查一次就开一个 exec。
- 术语：**会话**指 tmux session，即左栏一行；**agent 会话**指 Claude Code / Codex 自己的对话记录，可以恢复，两者经 hook 关联。**终端**指 Windows 上的应用，**helper** 指服务器上的 `phroura` 二进制。

## 维护这份文件

- 只写从代码里推断不出来的东西。agent 重复犯同一个错时才加一条；能改成 lint 或测试的规则，加上检查后就删掉文字。
- 控制在 150 行以内。某个目录的局部规则写在该目录自己的 AGENTS.md。
- 进度不写在这里，写进 `docs/PROGRESS.md`。
