# ADR-0006 一键新建和恢复用可配置的启动命令，在会话的登录 shell 里像用户输入一样执行

- 状态：已采纳（"启动命令可配置"一条里的默认命令已被 ADR-0009 取代）
- 日期：2026-11-01

## 背景

左栏的项目行有一键新建 Claude Code、Codex 会话的按钮，"历史"里可以一键恢复（DESIGN §9.13）。ADR-0002 定的做法是经 `tmux.newSession` 把 `claude`、`claude --resume <id>` 这样的参数列表交给 tmux 直接运行。

用户的开发机上，agent 实际是这样启动的：

- 交互式 bash 里的 `codex` 是 `.bashrc` 里的函数。不带参数时它恢复当前目录最近的会话，而不是新建；它用 dtach 让 codex 在后台常驻，还默认加上 `--yolo`。
- `claude` 在交互式 bash 里是账号切换工具 claudeswitch 的函数，在几个账号槽位之间轮换，自己也管理常驻会话；非交互时 PATH 里的 `~/bin/claude` 是同一个工具的 shim。每个槽位有自己的 `CLAUDE_CONFIG_DIR`，会话记录分散在 `~/.claude` 和 `~/.claude-profiles/*` 下面。

这暴露出四个问题：

1. 写死的 `claude`、`codex` 不一定是用户要的启动方式：可能要加参数、指定账号、绕开包装器。
2. tmux 直接运行命令时，shell 不读交互式配置：别名和函数不生效，`~/.profile` 里加的 PATH 也可能没有，装在 `~/.local/bin` 的 agent 会报找不到命令。agent 一退出会话就关了，DESIGN §9.2 的"agent 已结束"无从出现。
3. 包装器自己保活时，agent 进程被托管到后台，不在 tmux 窗格的进程树里：glaterm 认不出窗格里在跑 agent，端口也对不上窗格；agent 继承的是第一次启动时的 `TMUX_PANE`，从别的窗格连回去以后，通道 A 的请求会路由到原来的窗格。
4. `sessions.list` 写死读 `~/.claude/projects`、`~/.codex/sessions`，换了配置目录就找不到记录；恢复命令也是写死的。

## 决定

- **启动命令可配置。** 设置页的 agent 分组里，每个 agent 有四项：是否显示在项目行、启动命令、恢复命令、会话记录目录（DESIGN §11.2）。默认是 `claude`、`codex`；恢复命令默认是启动命令加 `--resume {id}`、`resume {id}`。设置存在本机，第一版对所有主机通用。
- **在会话的登录 shell 里像用户输入一样执行。** 新会话照常起用户的登录 shell，serve 再用 `tmux send-keys` 把启动命令或恢复命令连同回车发进去（protocol §6.5，`tmux.newSession` 的 `input`）。用户平时手敲能用的命令，这里同样能用；agent 退出后 shell 还在。
- **自己保活的包装器由用户绕开。** glaterm 不识别具体的包装器。设置页的说明提示：包装器如果自己保活会话，用 `command` 跳过同名函数，比如 `command codex --yolo`。
- **认 agent 靠进程树。** 窗格里有没有 agent，由 serve 从 `pane_pid` 往下按 protocol §5.2 的规则找，写进 tmux 快照里窗格的 `agent` 字段。不看 `pane_current_command`：前台进程是包装器时，它不是 agent 的名字。
- **会话记录目录和恢复命令由终端决定。** `sessions.list` 的 `roots` 参数是设置里的目录，加上 hook 报来的 `transcriptPath` 所在的配置目录；结果带上记录所在的 `root`，不再带拼好的恢复命令，由终端按设置拼。拼出的命令会在 shell 里执行，所以 `{id}` 只换成合乎协议字符集的会话 ID（protocol §6.7），serve 和终端各查一次。
- 本 ADR 取代 ADR-0002 里"新建和恢复"一条的执行方式（参数列表交给 tmux 直接运行）。用 tmux session 保活、经 `tmux.newSession` 新建的其余部分不变；不带启动命令的新建（普通 shell）照旧。

## 后果

- 用户的别名、函数、PATH 和账号切换工具照常生效，新建和恢复的行为和手敲一致。
- 启动命令会显示在屏幕上、留在 shell 历史里，所以设置页写明不要在里面放密钥。
- send-keys 发出的字节先进 PTY 的输入缓冲，shell 读完配置后才读到。启动脚本很慢、会读 stdin 或清空输入缓冲时，命令可能被吞掉。实现 `tmux.newSession` 时用一个慢启动的 rc 实测，必要时改成等窗格出现提示符再发。
- 用户填了自己保活的包装器时，glaterm 认不出 agent，会话按普通 shell 显示。这是看得见、能自己改正的退化，不影响保活。
- 有多个配置目录时，恢复要回到记录所在的那个目录执行。恢复命令要不要、怎么带上 `root`，做 `sessions.list` 时实测（protocol 附录 E）。
- hook 要写进每个配置目录各自的配置文件（protocol 附录 B）。

## 考虑过的其他方案

- **参数列表交给 tmux，外面包一层 `bash -lc`**：PATH 有了，但非交互 shell 仍然不认别名和函数，agent 退出后会话照样关掉。
- **`$SHELL -lic '<命令>; exec $SHELL -l'`**：别名和函数能用，退出后也留下 shell；但命令不进历史，`exec` 换掉了原来的 shell，各家 shell 对 `-i -c` 的处理也不一致。和"像手敲一样"相比没有明显的好处。
- **识别常见的包装器、自动绕开**：包装器千差万别，猜错了更难排查；让用户在设置里写清楚更可控。
- **设置按主机分开存**：第一版一个窗口只连一台服务器（DESIGN §9.14），先通用；以后支持多台再按主机存。
