# ADR-0071 OpenCode 的终端和 Chat 共用服务端会话

OpenCode 2.3.0 的共享会话和通道 B 接入已在 ora1 验证。Windows 真机连接 ora1 的视图切换和 SSH 重连已通过第 5 级验证。见 [spike](../../spikes/27-opencode-chat/README.md)。

## 决定

- OpenCode 负责执行和保存对话。tmux 中的原生 TUI 和 Phroura Chat 都使用它的服务。Chat 继续使用原生消息列表、输入框和通道 B。OpenCode 的历史由 API 提供，取代 ADR-0009 为该 agent 计划的本地历史索引。
- 在设置的 OpenCode 页启用插件，或运行 `phroura setup --agent opencode`，然后重新打开 OpenCode。插件安装到配置目录的 `plugins/phroura/tui.js`，由 OpenCode 自己发现。普通 `opencode` 使用 OpenCode 管理的后台服务，`opencode --server` 支持远端主机上的回环服务。TUI 打开一个会话后，Phroura 给相应的 tmux 窗格提供 Chat 入口（停在首页时的入口见 ADR-0076）。
- Chat 的读取、发送和中断按 tmux 窗格与 OpenCode 会话 ID 绑定。TUI 插件报告当前打开的会话，serve 核对窗格和前台进程。用户在 TUI 内换会话之后，旧 Chat 的请求不能向新会话发送。服务凭据留在服务器内。
- API 提供历史和实时事件。未结束的文本增量只在活连接上可见，断线期间漏掉的文本在该段完成时从完整文本补齐。显示更新替换受影响的行，已经读取的历史继续留在列表里。
- 桌面首版使用 OpenCode 2.3 API，处理活动会话的历史、流式文字、运行状态、发送和中断。工具审批、提问和斜杠命令在原生 TUI 操作。

## 验证

- 在独立数据和 tmux socket 中通过 TUI、API 各提交一轮，中途切换 TUI 与 API 的观察者，断流后在同一回合重连，并核对两侧最终消息与历史。
- 使用同目录的两个窗格检查绑定，验证前台切换以及旧绑定上的发送与中断请求。用 Phroura Chat 验证首轮和重连后的显示。
- 2026-11-17，`TestOpenCodeChatReconnect` 在 Windows 真机连接 ora1 通过。模拟模型分段输出，生成中从 Chat 切到 TUI 再切回 Chat。只切断 Windows 测试窗口的 SSH 传输，远端继续生成。重连后仍在同一个 OpenCode 会话、tmux 会话、TUI 和服务进程中，Chat 在生成结束前收到了新片段，最终补齐断线期间的文字。两条用户消息和两条回复各显示一次。
