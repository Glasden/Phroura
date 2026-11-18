# ADR-0079 Pi 和 OpenCode 的 Chat 选择当前窗格的模型

状态：已采纳。日期：2026-11-18。

## 决定

桌面的 Pi、OpenCode 和手机上的 Pi 共用通道 B 的 `chat.models`、`chat.model`。当前值从正在运行的 agent 读，打开选择器时才取目录。选择器保留读取时的绑定，helper 和插件在应用前核对，换窗格、换对话或选择已过期时重新读取。确认来自 agent 当场回读的完整模型和强度。切换不会清空 Chat 草稿，也不需要产生新消息。

- Pi 扩展从当前会话的模型范围取目录，没有限定时列可用模型。每个型号的强度取自 Pi 的模型元数据。只换型号时沿用原生选择器的默认行为，选择强度时核对实际生效值。扩展沿用发送的进程、代次、会话和活动叶节点约束，并与发送互斥。会话文件首次建立前也能选择。
- OpenCode 已有会话从当前项目读取型号与变体。helper 按会话 ID 调用服务端的切换接口，然后核对持久值和原生 TUI 的当前选择。用户在终端选了新型号或变体、尚未提交时，TUI 和服务端可以不同；这时写入和从 Chat 发送都提示先到终端处理。终端原生提交后可以继续使用 Chat。服务端和 TUI 分别由不同进程持有，用户同时操作时仍可能改变结果，客户端不自动重试。
- OpenCode 首页的身份按 ADR-0076。插件可以直接修改当前模型的 variant，沿用 OpenCode 原生的变体偏好语义。型号入口打开当前 TUI 的原生模型菜单，收到打开确认后桌面切到终端。这样首轮使用首页所选的 Build/Plan、型号和变体。
- `agent.models` 仍供预设编辑器使用。Pi 的 scope 和 OpenCode 的项目目录随运行会话变化，Chat 的目录跟随前台窗格。

## 依据与验证

Pi 1.5.2 的 `setModel` 和 `setThinkingLevel` 可以修改同一个 TUI；不能使用的强度会被 Pi 调整。OpenCode 2.3.2 的 TUI 插件可以读 prompt 模型并设置变体，型号命令打开原生菜单。已有会话的模型切换接口返回 204 时，TUI 仍可能持有旧选择。模型服务收到的下一轮请求是验证两种入口是否一致的依据。

复现使用 [Pi 真实会话夹具](../../spikes/26-pi-chat/probe.py) 和 [OpenCode 模型切换夹具](../../spikes/28-opencode-home-chat/model_product_smoke.py)。两者以隔离的 tmux 和配置运行正式 helper 与原生 TUI，由回环模拟模型记录请求。

2026-11-18 在 ora1 验证通过。Pi 首次落盘前可以选模型；TUI 和 Chat 连续发言时，模型服务两次都收到 `smart` 和 `reasoning_effort=low`，第二轮包含第一轮的消息。OpenCode 首页保留草稿，原生菜单换为 `Second Model`、回 Chat 选 `review-deep` 后，首条请求使用了该型号和变体。已有会话从两端发言也得到相同选择，恢复默认后请求里不再带自定义变体。两边选择冲突及过期绑定的写入均被拒绝。Windows 桌面通过 SSH 连接 ora1 的 `TestPiChatLive` 和 `TestOpenCodeHomeModelPicker` 也已通过。

升级终端和 helper 后，在设置里重新启用 Pi 或 OpenCode 的集成以更新受管理的插件，也可以在服务器上分别执行 `phroura setup --agent pi`、`phroura setup --agent opencode`。重新打开对应 TUI 后使用选择器。
