# ADR-0036：开发通道：从开发机发布签名构建，终端经 SFTP 取回，由人点安装

状态：已采纳（2026-11-11，Windows 真机验证过安装和重启）

## 背景

项目在快速迭代，作者每天用正式版。升级至今靠手工：开发机上 `PHROURA_VERSION=main-<哈希> bash scripts/build-windows.sh`，scp 到 Windows，等窗口退出，改名替换，核对哈希。步骤多、容易错：关窗检测写错过，窗口在托盘里时 `CloseMainWindow` 不起作用，什么时候要重新 setup 每次都得人判断。

ADR-0022 把应用内自动更新留到仓库公开以后：mygo 的更新源要公开的 GitHub 仓库或自备的 HTTPS 服务器。但锁定版本的 `mygo.Updater` 有 `SetSource`，可以换掉取文件的地方，签名照样按内置公钥校验，校验和替换都由 mygo 做。而终端本来就开着一条到开发机的 SSH 连接，构建也在开发机上。

## 决定

**开发通道只给作者自己用，和发布版的更新是两回事。** 只有 `scripts/publish-dev.sh` 构建出来的程序带这个通道，它经链接参数设 `internal/version.Channel=dev`；发布构建和 `build-windows.sh` 的构建都没有。以后发布版要做自动更新时，另写 ADR，复用这里的界面和重启逻辑，换成 GitHub 或 HTTPS 的来源。

**发布：开发机上一条命令。** `scripts/publish-dev.sh`：

1. 只发布已提交的 `main`：工作区不干净、HEAD 不是本地 `main` 就拒绝。没提交的改动要装，仍走手工流程。
2. 在临时 worktree 里检出 HEAD，写一份临时的 `mygo.json`：版本 `<mygo.json 的版本>-main.<git rev-list --count HEAD>`，`updates` 里填公钥、`url` 为 `https://updates.phroura.invalid/dev`（占位，永远解析不到），`deltas: 0`。仓库里的 `mygo.json` 不动，发布构建不受影响。
3. 用 `MYGO_UPDATER_PRIVATE_KEY` 跑 `mygo build -platform windows/amd64 -skip-installer`；helper 用同一个版本号构建，`internal/version.Version` 写成 `<版本>+<短哈希>`（semver 的构建元数据，mygo 比较版本时忽略它），`phroura ping` 照样分辨得出是哪个提交。
4. 把归档放进服务器上的 `~/.phroura/updates/windows-amd64/`，清单 `update-windows-amd64.json` 最后写，先写临时文件再改名。旧版本的归档留一个，其余删掉。
5. 发布说明：上一次发布的提交到 HEAD 之间的提交标题。

线性的 `main` 上提交数单调递增，所以版本号也单调递增。密钥对由 `mygo keygen` 生成，放在开发机仓库外的 `~/.config/mygo/update-keys/`；公钥也不进仓库，脚本从那里读，别人 fork 了用自己的。

**取回：经现有的 SSH 连接。** 带开发通道的终端调 `mygo.Updater.SetSource`，用的来源经 SFTP 读 `~/.phroura/updates/windows-amd64/`：`Manifest` 读清单，`Open` 只取 URL 的文件名，不合预期格式（只允许清单和 `phroura-<版本>-windows-amd64.tar.gz`）就拒绝，读取有大小上限。签名由 mygo 按内置公钥校验，签名不对、版本不比当前新，都不安装，所以连到别的服务器、或者服务器上有人往目录里放东西，都换不掉本机的程序，也不能降级。

**检查和安装。** 连上服务器、serve 就绪后检查一次，之后连接期间每 30 分钟检查一次，设置里还能手动检查。所有 SFTP 调用都在 goroutine 里，结果经 `Window.Update` 回主线程（不变量 8）。有新版时给一个安静的入口：显示版本和发布说明，按钮"安装并重启"。不弹窗、不抢焦点、不用窑红，具体位置按 DESIGN 定。**只自动检查，不自动安装**：点了才 `Install`，显示进度，完成后 `App.Relaunch`。tmux 会话在服务器上，重启只是重新 attach。新版连上后，现有的 setup 检查会重跑，hook 变了就由它提示重新 setup。

**安装位置。** 更新器要能在安装目录的上一级建临时目录（`Enabled` 就是这样探测的）。Windows 上它逐个替换归档里有的文件：运行中的 exe 和 dll 先改名挪开，下次启动时删掉；归档里没有的文件留着不动。正式版现在放在 `D:\Program Files\phroura`，它的上一级普通用户不能写，所以第一次要手工装到 `%LOCALAPPDATA%\Programs\phroura`（ADR-0022 安装包的位置），之后就由开发通道更新。装在上一级不可写的地方时，关于页写明要装到哪里。

## 后果

- 正式版的构建方式从 `go build` 换成 `mygo build`，和发布版一样：production，`IsPackaged` 为真，单实例锁的键多了标识符（ADR-0022）。第一次切换要先关掉旧版。数据目录不变。
- 信任：私钥在开发机上，同一账号下的 agent 也读得到，所以服务器上的 agent 能造出一个签名有效的新版。这和现在由 agent 在服务器上构建、用户安装的信任关系一样，安装那一步留给人点就是为此。这也是开发通道不能进发布版的原因：开源后别人连的是自己的服务器，让服务器能换掉本机程序违背不变量 4 的初衷。
- 不能降级。回退靠手工：服务器上留着上一个版本的归档，解开后手工替换。
- 只有提交过的 `main` 能发布，装没提交的改动仍走手工流程。
- Windows 真机（2026-11-11，第 4 级，`phroura-e2e` 账号、测试密钥、`-data`）：没发布时显示"还没有发布过"；发布新构建后点"立即检查"出现提议；关窗设置为默认的"询问"时点"安装并重启"，约 2 秒装完，新进程等旧进程收尾（`waited for the last instance to end`）后连上，helper 跟着升级，关于页显示已是最新；运行中的 `phroura.exe`、`ghostty-vt.dll` 替换成功，目录里别的文件留着，挪开的旧文件在新版启动时清掉；篡改过的归档（版本更新、签名不符）安装失败，文件不变。关窗设置为"托盘"时没有单独测：重启走退出流程，`OnBeforeQuit` 对两种设置一样放行。
- 测试构建要带 automation 时，发布脚本前加 `MYGO_INSPECTOR=1 GOFLAGS=-tags=e2e`：`mygo build` 默认加 `mygo_noinspector`，automation 插件不会监听。
- 单元测试覆盖 SFTP 来源：文件名校验、大小上限、清单缺失时不算出错。

## 考虑过的其他方案

- **CI 给每次推送发 prerelease，走 GitHub 的更新源**：仓库私有，取更新要在本机存 token；每次推送多 3 到 8 分钟、多耗分钟数。仓库公开后这就是发布版的路子，到时再定。
- **终端触发服务器拉源码、构建**：构建环境本来就在开发机上，脚本已经有了；让 serve 管构建，违背"helper 不假设服务器上装了什么"（不变量 7）。
- **把手工流程写成脚本**（scp 加 Windows 上的替换脚本）：不用改程序，但要有到 Windows 的远程执行通道，只有作者的环境有，程序运行时也替换不了。
- **不签名，相信 SSH 连接**：那么连上的任何服务器都能换掉本机的程序。
- **检查到就自动安装**：省一次点击，但会让服务器上的东西不经人手就进到本机。
