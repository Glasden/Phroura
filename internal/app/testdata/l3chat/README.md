# 提示框面板的第 3 级环境

`TestChatPanelLive`（`internal/app/chatpanel_live_test.go`）对真实的 agent 跑 Chat 的提示框面板（ADR-0124）：窗口无头，经本机 sshd 连上，部署这棵树构建的 helper，serve 用私有的 HOME；agent 跑在这里的脚本起的私有 tmux server 里。`PHROURA_L3_CHAT` 指向脚本写出的 JSON，不设就跳过。

前提同 `TestIntegration`：本机 sshd 认 `~/.ssh/phroura_test_ed25519`（见 `spikes/01-mainlink/README.md`），tmux 3.8 在 `/usr/local/bin`。

## Claude Code

S7 的模拟模型（`spikes/07-spawn/claude`），隔离的 HOME 和 `CLAUDE_CONFIG_DIR`，装着 Phroura 的 hook（指向测试部署的 helper，`PHROURA_SOCK` 指向固定的 `~/.phroura-l3-chat/run`）。不装 hook 加 `nohook`。

```sh
env -u CLAUDE_CONFIG_DIR -u CODEX_HOME -u PI_CODING_AGENT_DIR -u TMUX -u TMUX_PANE \
  S7_ROOT=<空目录> python3 -I internal/app/testdata/l3chat/prep_claude.py up <dir>/claude.json
PHROURA_L3_CHAT=<dir>/claude.json go test -count=1 -run TestChatPanelLive -v ./internal/app
S7_ROOT=<同一目录> python3 -I internal/app/testdata/l3chat/prep_claude.py down
```

## agy

假 HOME 只把 `antigravity-oauth-token`、`installation_id` 链到真实的 `~/.gemini/antigravity-cli`，brain 等都留在假 HOME 里，用完删掉，真实的 `~/.gemini` 不写。用本机账号的真实模型，会消耗额度。`L3_AGY_ROOT` 要短（agy 的 socket 在下面），可以是符号链接（serve 按文件身份比记录路径，第 3 级就经链接跑过）。脚本把 agy 切到会问命令权限的默认模式（Shift+Tab 轮到底栏没有模式名）。

```sh
mkdir -m 700 /tmp/<短名>
env -u TMUX -u TMUX_PANE L3_AGY_ROOT=/tmp/<短名> python3 -I internal/app/testdata/l3chat/prep_agy.py up <dir>/agy.json
PHROURA_L3_CHAT=<dir>/agy.json go test -count=1 -run TestChatPanelLive -v ./internal/app
L3_AGY_ROOT=/tmp/<短名> python3 -I internal/app/testdata/l3chat/prep_agy.py down && rm -rf /tmp/<短名>
```

`PHROURA_L3_SHOTS=<目录>` 时，每次提示框退回嵌入终端，测试把那一刻的屏幕存进去。
