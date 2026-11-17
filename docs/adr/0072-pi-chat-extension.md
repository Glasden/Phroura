# ADR-0072：Pi 的 Chat 通过进程内扩展收发

状态：已采纳（Windows E2E 连接 ora1 上的 Pi 1.5.2 通过，手机真机待验证）

## 背景

ADR-0023 定义的 Chat 和终端共用 tmux 里的 agent 进程。Pi 已有受 `phroura setup` 管理的 `phroura.ts`，能上报会话、运行和等待状态。Pi 的扩展 API 可以给正在运行的 TUI 提交用户消息，也能读会话树。官方 `pi --mode rpc` 可以用于单独的纯 Chat 会话，进程的 stdin 关闭时它会退出。

在 ora1 用 Pi 1.5.2、独立的 tmux socket 和模拟模型验过原型。扩展从 Unix socket 接收的多行文字会在原 TUI 出现，也原样进入记录。切换树分支可以只改活动叶节点，JSONL 字节完全不变。`/new` 在同一 PID 内改变会话 ID，重载时扩展上下文也会替换。

## 决定

- 沿用 `phroura setup` 安装和更新扩展。已有的 hook 仍负责状态事件。扩展在持久 TUI 会话里提供私有 Unix socket，serve 核对对端用户和 PID，握手版本见协议附录 B。新旧扩展不匹配时历史仍可读，发送显示无法确认。
- 复用 `chat.subscribe`、`chat.rows` 和 `chat.history`。Pi 的记录按 `id`、`parentId` 选择分支。活跃订阅带 tmux 会话名，serve 读取该窗格的活动叶节点。离线记录取最后写入的叶节点。分支回退或切换用 `reset` 重新发最近一页，分页跟随同一分支。手机的回合摘要暂不包含 Pi，完整对话从会话列表打开。
- 桌面和手机都经通道 B 的 `chat.send` 发送文字。serve 核对前台、窗格和记录，扩展提交前核对会话、加载代次和活动叶节点，等待、忙或 TUI 有草稿时拒绝。`pi.sendUserMessage` 返回 `void`，只有观察到本次提交对应的用户消息才确认发送。结果不明时保留草稿，客户端不自动重发。
- 首版显示历史、读运行和等待状态、发送文字。斜杠命令、扩展对话框及其他复杂交互留在原 TUI。附件、流式增量、中断和模型选择另做。临时会话（`--no-session`）只用终端。
- ADR-0069 的 Pi 状态页在手机读不到对话时作为回退。有可读记录时进入 Chat。ADR-0069 的 hook 落盘仍给快照补状态。

## 验证结果

- `spikes/26-pi-chat/probe.py` 在 ora1 用独立配置、tmux socket 和模拟模型启动 Pi 1.5.2，经真实 `phroura setup` 安装扩展，经 `serve` 发出首条多行消息。两个同目录窗格相互隔离。TUI 有草稿或等确认时报拒绝，消息被其他扩展拦截时返回 `unknown`。切换分支无需文件写入就会刷新 Chat，`/reload` 和 `/new` 后拒绝过期请求。
- Go 和 Dart 的协议、历史和客户端测试覆盖历史重置与重接、发送成功、未知结果保留草稿。
- `TestPiChatLive` 在 Windows 桌面会话运行独立的 E2E 实例，走真实 SSH、tmux、helper 和 Pi 1.5.2，模型用独立回环夹具。第一条中文多行消息能从空 Chat 发出，切回终端显示同一消息和回复。切换分支时记录内容不变，Chat 随活动分支刷新。`/new` 后同一窗格的 Chat 读写新记录。终端有草稿时发送被拒绝，两边草稿都保留。Pi 等待确认时 Chat 禁用发送并保留草稿，终端关闭对话框后恢复发送。
