# ADR-0022：CI 和发版：tag 触发，draft Release，产物由 `mygo build` 构建

状态：已采纳（2026-11-06）

## 背景

之前没有 CI，也没有发布物：验证靠本机，正式版是 `go build` 出来的 exe，手工拷到 Windows。

mygo 自带发版能力：NSIS 安装包（Linux 上也能做）、签名的自动更新、上传 GitHub Release。而仓库的 syso 特意不写 `MyGoIdentifier`，构建也绕开了 `mygo build`（DESIGN §9.18）。两者要选一个接法。

仓库现在是私有的，账号是 Free 套餐：每月 2000 分钟，Windows runner 按 2 倍计费。

## 决定

**发布的产物由 `mygo build` 构建，开发和 e2e 的构建不变。** `scripts/build-release.sh` 先用同一个版本号构建 helper，再 `mygo build -platform windows/amd64`。mygo 看到 `cmd/phroura` 里有自己的 syso 就不再写资源，所以图标和版本资源不变；它经链接参数写入名字、版本和标识符，mygo 由此认为这是打包过的程序，syso 依然不写 `MyGoIdentifier`，否则 `go build` 的产物也会被当成打包过的。`scripts/build-windows.sh` 留给开发和 e2e。

**发布什么。** 三个文件放进 Release：

- 安装包 `phroura-setup-<版本>-amd64.exe`：按用户安装到 `%LOCALAPPDATA%\Programs\phroura`，不要管理员权限，有开始菜单和卸载项；图标是 `internal/ui/appicon/icon.png`，由 `scripts/appicon/build.py` 生成；
- 便携包 `phroura-<版本>-windows-amd64.zip`：`phroura.exe` 和 `ghostty-vt.dll`，内容和安装包一样；
- `SHA256SUMS`。

数据目录仍是 `%AppData%\Phroura`，由 `appName` 决定，和怎么安装无关。

**名字。** `mygo.json` 里 `name` 是 `phroura`，`windows.displayName` 是 `Phroura`：exe 和目录用小写，开始菜单和"已安装的应用"显示 Phroura，和 ADR-0008 的写法一致。标识符 `io.github.glasden.phroura`，是卸载项的注册表键，发布后不改。

**版本号只有一处：`mygo.json` 的 `version`。** 构建脚本读它，传给 helper 和终端；`internal/version` 的默认值 `dev` 只属于开发构建。发版的顺序：改 `version`，`CHANGELOG.md` 加同名一节，提交，打 `v<版本>` tag 并推送。tag 和 `version` 不一致时流程在构建之前失败；`CHANGELOG.md` 没有这一节时 CI 的构建步骤失败，所以提交时就会发现。Release 的说明取自这一节，不用 GitHub 生成的：主干开发没有 PR 可列。

**发布由人确认。** tag 触发的流程走完只建 draft Release，看过再点发布。流程：核对 tag → CI（含 Windows 上的 `go test`）→ 在 Windows runner 上安装、启动、核对版本、关窗、卸载（`scripts/smoke-windows.ps1`）→ 建 draft。

**CI。** 每次推到 main 和每个 PR：gofmt、两个平台的 vet、连本机 sshd 和 tmux 的 `go test`、发布构建。放在一个 job 里，省重复的环境准备。只改文档的提交不跑；`docs/protocol.md` 除外，它是协议的测试向量。Windows 上的测试只在发版时跑，因为分钟数按 2 倍算，而平台相关的代码有 `GOOS=windows go vet` 和真机 e2e 守着。那里不跑只在 Linux 上成立的部分：helper 本来就只在服务器上运行；`deploy`、`fsx` 和跳过的几组测试把本地文件当成假的服务器，用 POSIX 路径，或者监听 Unix socket。

**彩排。** 推到 `ci-*` 分支走完整个发版流程，只是不建 Release，产物留在这次运行的 artifact 里。改发版流程时用它，不用打 tag。

**这一轮不做的。** 代码签名：要花钱，现在只有作者自己用，SmartScreen 会警告。应用内自动更新：mygo 的更新源要求公开仓库或自备服务器，还要做界面和保管签名密钥，等仓库公开时再做。

## 后果

- 发布的 exe 和 e2e 测的 exe 构建方式不同：发布版是 production（没有 mygo 的界面检查器，`IsDev` 为假），并且认为自己是打包过的。这些差异只有 Windows 上的冒烟和真机使用能看到，e2e 场景覆盖不到。
- exe 文件属性里的版本仍是 syso 写的 `0.0.0.0`（DESIGN §9.18）；"已安装的应用"和程序内显示真实版本。
- 从 `go build` 的旧版换到发布版时，两者的单实例锁不互通（`singleInstanceKey` 多了标识符），升级前要先关掉旧版，这本来就要（ADR-0021）。
- 实测（2026-11-06）一次 CI 约 3 到 8 分钟，看 Go 缓存能复用多少。缓存里也有上次的测试结果，日常推送复用没改到的部分；发版加 `-count=1` 全部重跑，折算约 20 分钟（Windows 按 2 倍）。免费额度按最慢的算也够每天 8 次推送，不够时先去掉 CI 里的发布构建。仓库公开后不计分钟。
- 彩排在 Windows Server 2025 runner 上走通了安装、启动、核对版本、关窗、卸载；同一份产物在 Windows 11 真机上连隔离账号，helper 部署、通道 A、通道 B、tmux 都正常。建 draft 这一步彩排不走，要到第一个真实的 tag 才验证。
- Release 目前放在私有仓库，下载要登录。公开前要补 README、LICENSE 和第三方许可证（`docs/PROGRESS.md`）。

## 考虑过的其他方案

- **继续 `go build`，只发 zip**：改动最小，发出去的和 e2e 测的是同一种构建。但没有安装包和开始菜单，以后要接自动更新还得再换一次。
- **在 Windows runner 上构建**：mygo 不需要 cgo，Linux 能交叉编译，也能做安装包，分钟数便宜一半。用硬件令牌或云服务签名时才需要 `signtool`。
- **`mygo build -upload`**：它要求配了 `updates`，也就要有签名密钥。接自动更新时再换成它，现在用 `gh release`。
- **版本号取自 tag，不写进仓库**：mygo 要从 `mygo.json` 读版本，CI 里临时改文件会让本地构建和 CI 不一样。
- **发布自动公开**：省一次点击，但第一批版本还没有经过别人的机器，draft 留一道人工确认。
