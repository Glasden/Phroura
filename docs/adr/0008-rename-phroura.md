# ADR-0008 产品改名为 Phroura

- 状态：已采纳
- 日期：2026-11-02

## 背景

glaterm 是项目起步时用的工作名。接下来要做应用图标、关于页和 Windows 安装产物，这些地方都要用正式的名字。改名越晚越贵：到 2026-11-02，名字已经出现在 284 个文件里，还写进了服务器上的目录、shell 和 tmux 的配置、agent 的 hook 和说明文档，tmux 会话名的前缀也来自它。

候选名 Phroura 在 2026-11-02 做过一轮检查（GitHub、GitLab、npm、PyPI、crates.io、pkg.go.dev、Homebrew、winget、Microsoft Store、Docker Hub、AUR 等，加上域名和读音）：

- 没有同名的活跃产品。完全同名的只有一个 0 星的学生作业（钓鱼网址检测）。最接近的是 phrourion：同词根的终端 git 看板，自称 "terminal watch post"，2026-09 创建，1 星。
- phroura.com 已被注册，并配置了邮箱；.dev、.app、.io 查不到注册记录（没到注册商确认）。
- 商标库（USPTO、EUIPO、WIPO、CNIPA）要 JS 或验证码，没查成。

## 决定

- **产品名 Phroura**，取自古希腊语 φρουρά：守望、看守，也指派驻在外的守备队。三层意思都对得上：helper 是派驻在服务器上的守备队；终端是用户守望 agent 的地方；权限分级和隐私输入挡在 agent 和本机之间。这个词出现在《阿伽门农》第 2 行：守望人在屋顶守了一整年，等报信的烽火。"等 agent 举火叫你"对应窑红只表示"需要你处理"（DESIGN §1 原则 2），图标从这里取材。
- **两种写法**：界面和文档里的产品名写 "Phroura"，首字母大写；技术名一律小写 `phroura`，包括 CLI、二进制、目录和 Go 模块。环境变量写 `PHROURA_*`。品牌名不翻译（DESIGN §10 第 7 条）。
- **对照表**：

  | 原来 | 现在 |
  |---|---|
  | Go 模块 `glaterm`，`cmd/glaterm`、`cmd/glaterm-helper` | `phroura`，`cmd/phroura`、`cmd/phroura-helper` |
  | 终端 `glaterm.exe`，产物目录 `dist/glaterm/` | `phroura.exe`，`dist/phroura/` |
  | Windows 用户数据目录 `%AppData%\glaterm` | `%AppData%\Phroura` |
  | 内嵌字体家族 `glaterm Sans`、`glaterm Mono` | `Phroura Sans`、`Phroura Mono` |
  | 服务器上的 `~/.glaterm/`（`bin/glaterm`、`run/glaterm.sock`、`run/token`、`logs`、`shots`、`uploads`） | `~/.phroura/`（`bin/phroura`、`run/phroura.sock`，其余同名） |
  | secret 的临时目录 `/dev/shm/glaterm-<uid>/` | `/dev/shm/phroura-<uid>/` |
  | tmux 会话名前缀 `gt-` | `ph-` |
  | 环境变量 `GLATERM_*`（`GLATERM_SOCK`、`GLATERM_TAB` 等） | `PHROURA_*` |
  | 标记块 `# >>> glaterm >>>`、`# glaterm:begin` / `# glaterm:end` | `# >>> phroura >>>`、`# phroura:begin` / `# phroura:end` |
  | Claude Code 的 hook `$HOME/.glaterm/bin/glaterm hook claude`、skill 目录 `~/.claude/skills/glaterm/` | `$HOME/.phroura/bin/phroura hook claude`、`~/.claude/skills/phroura/` |

- **协议版本不升。** 方法、字段和错误码都没变；变的只是路径、环境变量和命令名这些约定。两端由同一个提交构建、一起部署（AGENTS.md 不变量 2）。
- **不写迁移代码。** 旧版只部署在一台服务器上（开发机）。改名后用一次性的 `scripts/cleanup-glaterm.py` 清理一次（见"后果"；默认只列出要做的事，加 `--apply` 才执行，改动的文件先留 `.glaterm-cleanup.bak` 备份），用完可以删掉这个脚本。新版首次连接时会照常部署 helper，首次设置卡片会重新提示。
- **文档的范围。** ADR 0001–0007 已经采纳，正文不改（本目录 README 的规则），其中的 glaterm、`gt-`、`~/.glaterm` 按上表理解。ADR 索引、`docs/protocol.md`、`docs/DESIGN.md`、`docs/PROGRESS.md`、AGENTS.md 和 `spikes/` 一并改名。历史提交信息不动。
- **不在这次改动内的**：仓库目录名和远端仓库名，由用户另行决定。

## 后果

- **旧版留在服务器上的东西要先清理，再删 `~/.glaterm`。**
  - 旧版写的 Claude hook 和 Codex notify 都指向 `~/.glaterm/bin/glaterm`，二进制删掉以后会执行失败。
  - Codex 的 notify 只有一个位置，旧条目不清掉，新版的首次设置会报冲突。
  - 要清理的有：
    - shell 启动文件里的 PATH 标记块；
    - tmux 配置里的标记块；
    - Claude Code 的 hook 和 skill 目录；
    - Codex 的 notify 和说明；
    - `~/.glaterm/`，以及 `/dev/shm/glaterm-<uid>/`。
- **旧版建的 tmux 会话名以 `gt-` 开头，新版会把它们显示成"外部"会话**，要用 `tmux rename-session` 改成 `ph-` 开头。这些会话里已经启动的 shell 沿用旧的 PATH，加入新的 PATH 标记块以后，要新开 shell 或重新 source 启动文件，才能找到 `phroura`。
- **Windows 本机**：`%AppData%\glaterm` 里的设置和 `state.json` 不会自动搬过去，要手动复制到 `%AppData%\Phroura`。
- **拼写**：听到读音很难拼对，ph 和 ou 两处都猜不出来，容易写成 frura、froura。英语多读 /ˈfruːrə/，希腊语重音在最后一个音节。这只影响口头传播，对个人使用无碍。
- **公开发行之前**要手动查一遍商标库，并决定是否需要 phroura.com 以外的域名。
- 界面上出现产品名的地方（窗口标题、设置页的面包屑）变了，`docs/screens/` 的参考截图要刷新。

## 考虑过的其他方案

- **保留 glaterm**：不用改，但要在出图标和安装产物之前定下正式名，现在是代价最小的时候。
- **写迁移代码，让新版识别并接管旧版的目录、标记块和 hook**：只服务于一台服务器，却要长期留在产品里，还要为它写测试。手动清理一次更省。
- **会话名前缀用 `phr-` 或 `pr-`**：`phr-` 多占一个字符，会话名的长度上限是按前缀算的；`pr-` 容易让人想成 pull request。
- **界面里也写全小写的 phroura**：glaterm 是工作名，全小写还说得过去；正式的产品名首字母大写，和 Windows 上一般应用名的写法一致。
