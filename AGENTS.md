# Phroura

Windows 上的个人终端，专为"SSH 到云服务器、在上面用 Claude Code / Codex 做 vibe coding"优化。终端自己持有 SSH 连接；服务器上部署一个 helper，让 agent 能主动调用终端的能力：网页预览、截图、隐私输入、通知、会话状态。

术语：**会话**指 tmux session，即左栏一行；**项目**是用户加的服务器文件夹，会话按起始目录归进去，列表只存在本机（ADR-0032）；**agent 会话**指 Claude Code / Codex 自己的对话记录，可以恢复，两者经 hook 关联。**终端**指 Windows 上的应用，**helper** 指服务器上的 `phroura` 二进制。

## 文档

- `docs/protocol.md`：helper ↔ 终端的协议规格。实现任何一端之前先读；改协议先改它。
- `docs/adr/`：已做的决定，从 `README.md` 的索引看起。已采纳的不推翻，要改就写新的 ADR。
- `docs/DESIGN.md`：视觉与交互的规则和取舍。写界面之前先读；手机端另加 `docs/DESIGN-mobile.md`。
- `docs/PROGRESS.md`：还没做完的事。判断某件事做没做，看它。
- `docs/skills/delegate/`：`phroura delegate` 的参考 skill，`phroura setup` 不安装（ADR-0016、0027）；改委派命令（`delegate`、`send`、`await`、`show`、`close`）的退出码和用法时一起改。
- mygo 的文档在 `$(go env GOMODCACHE)/github.com/egoist/mygo@<版本>/docs/`，常用 `plugins/terminal.md`、`ui/web-view.md`、`ui/testing.md`、`plugins/automation.md`、`ui/views.md`。mygo 迭代很快，以锁定版本的源码为准，不凭印象写 API。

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
| `cmd/phroura/`、`cmd/phroura-helper/` | 终端入口（windows/amd64）；helper 入口（linux，`CGO_ENABLED=0`），部署后叫 `phroura` |
| `cmd/phroura/e2e/` | 正式终端的真机场景，连专用的服务器账号，准备和运行见 `doc.go` |
| `cmd/drive/`、`internal/drive/` | mygo automation 的客户端，手动或在 e2e 里驱动窗口 |
| `internal/proto/` | 通道 A/B 的消息、错误码、编解码 |
| `internal/sshx/`、`conn/`、`pty/`、`tunnel/` | SSH 拨号；连接状态机（ADR-0005）；PTY；回环端口隧道 |
| `internal/deploy/` | 部署 helper。内嵌的构建 `helperbin/bin/` 不进仓库，缺了照样能编译和测试 |
| `internal/chana/`、`chanb/` | 通道 A、B 的终端侧 |
| `internal/fsx/`、`localsave/` | 服务器文件的有界访问；下载落盘 |
| `internal/localsettings/`、`localstate/` | 本机的 `settings.json`（偏好）、`state.json`（最近连接、布局） |
| `internal/panes/`、`textsafe/` | 窗格组的纯逻辑；不可信文本的清洗 |
| `internal/app/` | 控制器，把状态写进 `view.Model`；窗口系统经 `Platform` 接口注入，测试用假的 |
| `internal/ui/` | `view/` 视图（只画 `Model`，决定经 `Model.Do` 送出）、`widget/` 组件、`theme/` token、`locales/` 文字、`uitest/` 无窗口夹具、`fonts/`、`icons/`、`appicon/` |
| `internal/archtest/` | 仓库级的依赖规则，只有测试 |
| `internal/helper/` | helper 的 CLI 与 serve |
| `mobile/` | 手机端（ADR-0047）：`core/` 纯 Dart 的连接和协议客户端，`app/` Flutter 应用；命令、生成物和结构见 `mobile/README.md` |
| `spikes/` | 技术验证，不按产品标准维护，移植时要重新审视 |

## 命令

| 命令 | 用途 |
|---|---|
| `go test ./...` | 单元和无窗口界面测试，Linux 上就能跑 |
| `go vet ./...`、`GOOS=windows go vet ./...`、`gofmt -l .` | 提交前必须干净 |
| `PHROURA_IT_SSH=1 go test ./...` | 加上连本机 sshd 的集成测试；密钥见 `spikes/01-mainlink/README.md` |
| `bash scripts/build-windows.sh [-e2e]` | Windows 产物到 `dist/phroura/`，先构建 helper。`-e2e` 带 automation、`drive.exe`、场景，本机数据放在 `Phroura E2E` 名下，运行时 `-data <目录>` 再换 |
| `bash scripts/build-view-e2e.sh` | 参考界面窗口和场景到 `dist/view-e2e/`（DESIGN §12 第 4 级） |
| `bash scripts/build-release.sh` | 发布产物到 `dist/release/`，要 NSIS |
| `PHROURA_SHOTS=docs/screens go test ./internal/ui/view -run 'TestReferenceScreens/.*/(dark\|light)-zh-Hans'` | 界面有意改动后刷新参考截图，看过再提交 |

生成物不手改，改了源就重新生成、一起提交（测试会查是否最新）：`locales/*.json` → `go generate ./internal/ui/locales`；`icons/names.txt`、`brands.txt` → `python3 scripts/icons/build.py`；`appicon/*.svg` → `python3 scripts/appicon/build.py`；字体 → `python3 scripts/fonts/build.py`。后两个要先装脚本开头写的固定版本依赖。

## 验证阶梯

按改动选够用的最低一级；汇报时说清跑到了哪一级、哪些没跑。

1. **单元和协议测试**（Linux）：协议编解码以 `docs/protocol.md` 的 JSON 示例作为测试向量。
2. **无窗口界面测试**（Linux）：`ui.NewTester`。改了外观就用 `tt.Image()` 导出 PNG 自己看，不能只靠断言。
3. **SSH 集成**：进程内的 x/crypto/ssh 服务端；要真 sshd、tmux 时连真实的 Linux 主机。
4. **Windows 真机**：GUI 只能在登录着的桌面会话里运行，经 SSH 启动的进程没有桌面。带 `-tags e2e` 经 automation socket 读元素树、发输入、截图。
5. **端到端**：Windows 上的 Phroura 连真实服务器，跑真实的 tmux、Claude Code 和 helper。

## 不变量

1. **服务器上的路径一律用 `path`，不用 `path/filepath`。** 终端跑在 Windows 上，`filepath.Join` 会拼出反斜杠。守护：`TestServerPathImports`，处理服务器路径的新包要加进它的目录表。
2. **协议在 Go 里只有 `internal/proto` 一份实现；`mobile/core` 是 Dart 的第二份，只含手机用到的子集（ADR-0047）。** 顺序：`docs/protocol.md` → proto → 两端 → Dart 客户端。新增方法和可选字段不升版本，不兼容的才升；终端内嵌并自动部署 helper，两端始终由同一个提交构建；手机不部署 helper，未知字段一律忽略。守护：proto 和 `mobile/core` 的测试向量都取自 protocol.md，新方法要补示例。
3. **secret 值、SSH 私钥和口令、通道 A 的 token，不进任何日志、错误信息、活动日志和 agent 能看到的输出。** 隐私输入框存在的意义就是让值不经过对话上下文。守护：`TestSentinel*`，sshx 和 helper 的测试。
4. **影响本机的 agent 动作必须经过权限分级（protocol §5.3），不为图方便加 `auto` 例外；agent 动作不抢键盘焦点、不切换标签页（§5.6）。** 服务器上的 agent 可能被仓库内容或网页提示注入。例外只有用户开着的设置：变更预览（ADR-0014）、子 agent 自动分屏（ADR-0017）、子 agent 结束时关标签（ADR-0019）、打开会话时显示 Chat（ADR-0054）；子代理的可见性不放宽任何级别（ADR-0018）。守护：`internal/chana` 的 `TestPermissionLevelsAndFloors`、`TestPreviewTargetsCannotBypassConfirmation`、`TestSpawn*`；`internal/ui/view`、`internal/app` 里名字带 `DoNotTakeOver`、`TheKeyboard` 的测试和 `TestCardArming`。
5. **本地只监听回环地址（127.0.0.1、::1）。** 隧道绑到局域网，等于把服务器上的开发服务开放给同网的人。守护：`TestListenLocalLoopbackOnly`、`TestLocalListenersOnlyInTunnel`。
6. **`phroura hook` 永远以退出码 0 退出、stdout 不输出任何内容、1 秒内结束。** Claude Code 会把部分 hook 的 stdout 加进对话上下文；hook 报错或卡住会打断 agent。守护：`TestHook`、`TestHookProcess`。
7. **helper 不假设服务器上装了什么。** 静态链接，只依赖 Go 标准库和 `/proc`；tmux、git 缺了就降级，不能整体失败。守护：`TestHelperDependencies`、`TestNoTmux*`。
8. **主线程不做阻塞 I/O。** mygo 的 view、事件监听、`OpenLink` 这类回调都跑在主线程上。SSH、SFTP 调用放进 goroutine，结果和对 state 的修改都经 `Window.Update` 回到主线程。终端界面卡住是致命的。守护：代码评审。
9. **颜色只从主题 token 取，`internal/ui/theme` 以外不写颜色字面量。** 对比度和"窑红只表示需要你处理"（DESIGN §5）只有集中管理才守得住。守护：`TestNoColorLiteralsOutsideTheme`、`TestContrast`。

## 常见任务的固定顺序

- **新的协议方法**：`docs/protocol.md`（参数、结果、错误、权限级别、CLI 映射）→ proto 的类型和测试向量 → 终端侧 → helper 侧 CLI → agent 需要知道的话改 protocol 附录 C。
- **新的 agent**（ADR-0009）：`docs/protocol.md` → `proto.Agents` → helper 的 `agent_<kind>.go` → `view.AgentInfo`（标志先在锁定版本的 lobe-icons 里找，没有才用 Bot）→ 夹具。漏改哪张表，一致性测试都会失败。
- **读取 agent 的内部数据**：按 agent 写适配器，某一条解析失败只跳过这一条。格式随 agent 版本变化，夹具用真实文件的脱敏片段。
- **界面改动**：先读 `docs/DESIGN.md`，颜色和尺寸只取自主题 token，文字只取自 locales。改完导出截图看效果。
- **新的设计决定**：写 ADR（提议 → 已采纳）；结论依赖实测的先做 spike，ADR 状态写"待验证"。
- **发版**（ADR-0022）：改 `mygo.json` 的 `version` → `CHANGELOG.md` 加同名一节 → 提交 → 推送 `v<版本>` tag → 看过 draft Release 后发布。推到 `ci-*` 分支走一遍流程但不建 Release。
- **平台相关代码**：放进 `_windows.go` / `_unix.go`，不写 `runtime.GOOS` 判断；快捷键经"主修饰键"抽象。

## 协作

- 文档和提交信息用中文；代码、标识符、CLI 输出用英文（CLI 输出给 agent 读，英文最稳）。
- 主干 `main`：单提交的修复和文档直接进 main；要分几个提交的功能开分支做，rebase 合并，保持线性历史。提交信息写成 `模块：做了什么`，原因写在正文。

## 已知的坑

**构建**

- mygo 要求 Go ≥ 1.27.3。靠 go.mod 的 `go` 行自动下载工具链（`GOTOOLCHAIN=auto`），不要设成 `local`。mygo 锁定到 commit 伪版本，升级单独一个提交，并重读变化的文档。
- 直接 `go build ./cmd/phroura` 内嵌的是现有的 helper，可能是旧提交的，连上服务器就会部署过去，还要自己把 `ghostty-vt.dll` 放在 exe 旁边。要拿去用的 exe 一律经 `scripts/build-windows.sh`。

**mygo**

- 同一位置交替出现的元素（连接前的占位和终端）要用不同的 `c.Key(...)`。否则后者沿用前者的状态，`AutoFocus` 只在元素创建那一帧生效，就不触发。
- 没有 key 的元素按它在父元素里的序号定身份，所有 overlay 共用一个父元素：前面的 overlay 一变，后面的弹出层、对话框就重建，状态和焦点都丢。`internal/ui/widget` 的 `keyOverlay` 只在打开时加 key，关着时它们不建元素，key 会落到下一个元素上。
- 根 view 一律经过 `widget.Frame`：它设主题，并每帧建 toast 层，没有它弹出层和对话框的进出场不播放。
- 最后一个窗口关闭后 `App.Run` 立刻返回、进程退出。要等网络的清理放在它返回之后，不要从 `OnClosed` 起 goroutine。
- WebView2 把 HTTP 4xx 当作导航失败（触发 `OnDidFailLoad`），页面却照样显示。判定失败前先确认服务器有没有响应。
- 终端插件没有自定义 OSC 的回调：私有序列要在 `Options.Conn` 的 reader 层解析并剥离。

**tmux**

- `new-session` 的 `-s`、`-c` 和 `rename-session` 的新名字会按格式展开，`#(cmd)` 会执行。名字经 `proto.TmuxLiteral`，目录用 `runIn`，不要直接传。
- tmux 3.4 打印时把后面跟字母、`_`、`{` 的 `$` 写成 `\$`，运行中的 server 可能和 PATH 上的不是一个版本，不能看版本号。读 `-F`、`display-message -p` 里可能带路径或名字的输出，分隔符用 `proto.NewTmuxSep`，读回先过 `proto.TmuxPrinted`。
- attach 用 `tmux -u`：sshd 给 exec 的环境未必有 UTF-8 locale，没有时中文和 agent 的符号会显示成下划线。
- tmux 不转发里层 shell 的 OSC 7，`Terminal.Dir()` 拿不到目录，改用 serve 的 `path.resolve`（读 `pane_current_path`）。

**SSH**

- 首次连接只对 `*sshx.HandshakeError`（认证开始前就失败）重试；断线重连另外重试 TCP 连不上和超时（ADR-0005）。认证、主机密钥失败永不自动重试，否则会被 fail2ban 之类封掉。
- sshd 默认 `MaxSessions 10`，每个 PTY、SFTP、exec 各占一个名额。轮询放进常驻的 serve，不要每查一次就开一个 exec。

## 维护这份文件

- 只写从代码里推断不出来的东西：不抄文件清单、测试名单、功能列表。agent 重复犯同一个错时才加一条；能改成 lint 或测试的，加上检查后就删掉文字。
- 控制在 14 KB 以内（看字节不看行数，一行可以很长）。进度写进 `docs/PROGRESS.md`。
