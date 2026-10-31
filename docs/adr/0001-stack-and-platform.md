# ADR-0001 技术栈和平台：mygo 原生 UI 加官方终端插件；SSH 用 x/crypto/ssh 在进程内建立并复用；只做 Windows

- 状态：已采纳
- 日期：2026-10-31

## 背景

glaterm 是用户自己用的终端，场景很具体：在 Windows 本机上，SSH 到云服务器（基本是一台，偶尔连别的），在 tmux 里用 Claude Code、Codex 做 vibe coding。痛点都出在"终端只是一个哑管道"上：看不到服务器上的文件和网页，截图和文件粘贴不过去，密钥只能贴进对话，端口转发要手动配。

所以终端需要：自己掌握 SSH 连接，以便复用 SFTP 和端口转发；在终端旁边有文件、代码、diff、网页的预览区；能和服务器上的 agent 双向通信。

## 决定

### 界面和终端

- 用 mygo 的原生 UI（`ui` 包，在 GPU 上自绘，不经过 webview）。三栏布局：左栏会话，中栏终端，右栏预览。
- 终端用 mygo 的官方插件 `plugins/terminal`（libghostty-vt），通过 `Options.Conn` 接到 SSH 的 session 通道上。它现成提供：Kitty 键盘协议、`OpenLink`（已能识别路径和 `:line:col`）、`OnPaste`（Windows 上能拿到文件列表和截图）、搜索、快照。
- 右栏：代码预览和 diff 用 `ui/editor`（`View`、`DiffView`），图片用 `ui.Image`，网页用 `ui.WebView`（嵌在原生布局里，已在文档中确认可行）。外部页面一律以 `PageOptions.Untrusted` 加载。
- mygo 锁定到具体的 commit 伪版本，升级单独一个提交。

### SSH

- 用 `golang.org/x/crypto/ssh` 在进程内建立连接。同一条连接上复用：PTY 会话、SFTP（`github.com/pkg/sftp`）、exec、streamlocal 反向转发、direct-tcpip 隧道。
- 自己实现 `~/.ssh/config` 的子集（Host 别名、HostName、User、Port、IdentityFile、ProxyJump），用 `knownhosts` 校验主机密钥。Windows 上的 ssh-agent 走命名管道 `\\.\pipe\openssh-ssh-agent`。

### 平台

- 只做 Windows x64（Windows 10 1809 及以上，依赖 WebView2 运行时）。
- 为以后可能的移植守住三条纪律，移植成本估计多出 10%～15%：
  1. 服务器上的路径用 `path`，不用 `filepath`（AGENTS.md 不变量 1）；
  2. 平台相关代码按文件后缀隔离；
  3. 本地只监听回环地址。

## 后果

- 启动快、内存小，界面完全可控；代价是 mygo 很新，API 还在变，要锁版本、读锁定版本的源码。
- mygo 要求 Go ≥ 1.27.3，本地 Go 较旧时靠 `GOTOOLCHAIN=auto` 自动下载。
- 依赖 libghostty-vt 原生库，在运行时加载，不需要 cgo；由 mygo 的打包命令放进产物。
- 界面逻辑能在 Linux 上用 `ui.NewTester` 无窗口测试；真实的 GUI 必须在 Windows 桌面会话里验证（AGENTS.md "验证阶梯"）。
- 不支持 macOS、Linux 桌面。

## 考虑过的其他方案

- **WebView 套壳（Tauri、Electron）加 xterm.js**：NyaTerm 1.x 就是这条路。终端渲染、输入法、键盘协议都受浏览器限制；NyaTerm 2.0 已经改用原生的 GPUI 重写。
- **调用系统的 `ssh.exe`**：Windows 的 OpenSSH 不支持 ControlMaster，SFTP、端口转发、反向 socket 都要各开连接，也拿不到通道级的控制。
- **跨平台从第一天做起**：唯一的用户只用 Windows，多出来的测试和适配没有收益。
