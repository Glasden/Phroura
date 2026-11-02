# ADR-0002 会话保活交给服务器上的 tmux，左栏的一个会话就是一个 tmux session

- 状态：已采纳（"新建和恢复"一条的执行方式已被 ADR-0006 取代；"推荐的 tmux 配置"一条的写入方式已被 ADR-0007 取代）
- 日期：2026-10-31

## 背景

云端 vibe coding 的头号痛点是断线：SSH 一断，正在跑的 agent 也跟着断。用户本来就在服务器上用 tmux 保活。左栏要展示"项目 → 会话"，还要支持一键新建、一键恢复，需要一个能查询、能在断线后重新挂载的会话实体。

## 决定

- **会话就是 tmux session。** 左栏的一行对应服务器上的一个 tmux session，由 glaterm 创建的统一命名为 `gt-<项目>-<n>`。用户自己建的 session 也会列出来。
- **挂载**：标签页在带 PTY 的 session 通道里执行 `tmux attach -t =<名字>`（`=` 表示精确匹配）。断线重连后重新执行 attach。
- **新建和恢复**：经通道 B 的 `tmux.newSession` 执行，命令以 argv 数组传入，由 serve 负责转义。恢复 agent 会话就是新建一个 session 并运行 `claude --resume <id>` / `codex resume <id>`（protocol §6.5、§6.7）。
- **会话结构**：由 serve 轮询 `tmux list-panes -a` 并推送 `tmux.changed`。会话的运行状态（运行中、等待确认、空闲）由 agent 的 hook 经通道 A 的 `session.status` 上报。
- **glaterm 建的 session 关闭 tmux 状态栏**（`status off`），因为这些信息已经显示在左栏。
- **推荐的 tmux 配置**由终端提示用户写入：
  ```
  set -s extended-keys on
  set -as terminal-features 'xterm*:extkeys'
  set -g allow-passthrough on
  set -g set-clipboard on
  set -g focus-events on
  ```

## 后果

- 保活、多客户端挂载、会话查询都直接复用 tmux，不用自己写守护进程。
- tmux 夹在中间，会改写一部分终端能力：
  - Kitty 键盘协议要靠 `extended-keys` 才能透传（影响 Claude Code 的 Shift+Enter）；
  - 里层 shell 的 OSC 7 不会转发出来，相对路径要靠 serve 读 `pane_current_path` 来解析；
  - 图片和私有 OSC 序列需要 `allow-passthrough`。
- 窗格的环境变量在创建时就固定了，所以通道 A 的 socket 用固定路径，不随连接变化（ADR-0003）。
- 服务器上没有 tmux 时，会话相关的功能降级为普通 shell，没有保活。

## 考虑过的其他方案

- **dtach、abduco、shpool**：只负责 detach、不重绘，对终端协议更透明；但用户已经在用 tmux，而且它们没有可查询的会话结构。
- **自己写远端守护进程持有 PTY**：用 mygo 终端插件的镜像功能（`NewMirror`、`History`、`Snapshot`），断线后能整屏恢复，对终端协议完全透明，体验最好，但复杂度高。v2 再议，届时写新的 ADR。
- **tmux control mode（`-CC`）集成**：可以像 iTerm2 那样把 tmux 窗口映射成原生标签，工作量大，收益主要在多窗口布局，和本项目的场景关系不大。
