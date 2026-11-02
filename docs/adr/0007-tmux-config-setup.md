# ADR-0007 推荐的 tmux 配置由终端代为写入，状态以服务器上 tmux 的有效值为准

- 状态：已采纳
- 日期：2026-11-02

## 背景

ADR-0002 定了 5 行推荐的 tmux 配置，"由终端提示用户写入"。首次设置卡片（DESIGN §9.13）照字面做成了"复制 + 我已写好"，用起来有三个问题：

- 和同一张卡片上的另外两项不一致。"加入 PATH"和"为 agent 启用 glaterm"同样改用户自己维护的文件（`~/.bashrc`、`settings.json`），却是一键完成。
- "我已写好"只记在本机，不以服务器为准。2026-11-02 在开发机上看到：`~/.tmux.conf` 存在，但正在运行的 tmux 里 `extended-keys`、`focus-events` 都是 off，`terminal-features` 里没有 `extkeys`，5 项有 3 项没生效；而只要点过"我已写好"，卡片就不再提示。
- 写进文件只对新起的 tmux 服务器生效，用户写完还得自己 source 或重启 tmux。

## 决定

- `glaterm setup` 增加 `--tmux` 目标（protocol §7.6）。检查同时看配置文件和正在运行的 tmux 的有效值；写入在配置文件里追加或替换 `# glaterm:begin` … `# glaterm:end` 标记块，写完对正在运行的 tmux 服务器逐条执行这 5 项，不 source 用户的整个文件。
- 配置文件：`~/.tmux.conf` 存在就用它；否则用已存在的 XDG 路径（`$XDG_CONFIG_HOME/tmux/tmux.conf`、`~/.config/tmux/tmux.conf`）；都没有就新建 `~/.tmux.conf`。符号链接、原子写入、权限位沿用 setup 写 agent 说明的规则。
- 不覆盖用户的选择：标记块外已经把这几项设成别的值（例如 `set -g set-clipboard off`），报告冲突并列出选项，不写，由用户自己决定。
- 写入只在用户点按钮后执行，自动做的只有只读的检查。"我已写好"去掉，状态以服务器为准。
- ADR-0002 "推荐的 tmux 配置由终端提示用户写入"一条由本 ADR 取代。

## 后果

- 写入后正在运行的 tmux 立即生效，作用于这台服务器上的所有 tmux 会话，包括不是 glaterm 建的。扩展按键和焦点事件只在程序请求时才起作用；passthrough 和剪贴板放宽了窗格里的程序对终端的能力，这是用户在卡片上看到 5 行原文后点按钮同意的。
- 冲突只看配置文件本身的 `set`、`set-option` 行，不跟进 `source-file`、不解释 `if-shell`。漏判时标记块在文件末尾，会盖掉前面的设置；有效值检查能发现写入后仍没生效的情况，那时状态还是"需要处理"。
- helper 依旧不假设装了 tmux（AGENTS.md 不变量 7）：没有 tmux 时这一项报告 `skipped`，卡片不显示它。
- 测试不能碰真实的 tmux 服务器和 `~/.tmux.conf`：helper 的测试注入假的 tmux 可执行文件和临时 HOME。

## 考虑过的其他方案

- **保持复制粘贴**：见背景。
- **终端经 SFTP 写文件（像 PATH 那样），再经 serve 执行 `tmux set`**：同一套冲突判断要分在两处实现。helper 里已经有 tmux 调用和标记块的写入，放进 setup，一次 exec 就能完成检查、写入和生效。
- **source 用户的整个配置文件让它生效**：会把用户的其他配置再执行一遍（`set -a` 追加、`bind` 等），副作用不可控。
