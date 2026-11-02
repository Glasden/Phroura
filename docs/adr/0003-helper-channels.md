# ADR-0003 服务器上部署 helper：agent → 终端走 streamlocal 反向 socket，终端 → 服务器走常驻的 serve；协议规格见 docs/protocol.md

- 状态：待验证（S3 余下的部分：Codex 命令超时（protocol 附录 E-3），要等确认流程的 `wait`。S1 主链路已通过，见 `spikes/01-mainlink/README.md`；Codex 和 Claude Code 沙箱的结论见 `spikes/03-agent-sandbox/README.md`）
- 日期：2026-10-31

## 背景

glaterm 的差异化在于"agent 能主动操作终端的界面"：启动 dev server 后自己打开网页预览，改完 UI 自己截图检查，需要密钥时弹出隐私输入框，等待确认时让左栏亮起角标。这需要服务器上的 agent 到 Windows 上的终端之间有一条双向的、可靠的通道。

最直接的想法是用自定义 OSC 转义序列，但有三个问题：

- Claude Code、Codex 的 Bash 工具执行命令时，stdout 是管道，打印出来的序列进的是 agent 的上下文，到不了终端；
- 改写 `/dev/tty` 依赖控制终端，在 tmux 里还要包装才能透传，并且会和 agent 界面的输出交错；
- 只能单向发送，拿不到结果。

终端这一侧也需要从服务器拿数据：监听的端口、tmux 会话、路径解析、agent 的会话记录、git 变更。每次都开一个 exec 会撞上 sshd 的 `MaxSessions`，也没法推送事件。

## 决定

- **helper**：服务器上部署一个静态 Go 二进制 `~/.glaterm/bin/glaterm`。终端内嵌 linux/amd64、linux/arm64 两个构建，连接时按 `uname -m` 选择，按 sha256 判断是否需要更新，上传后原子替换（protocol §3）。
- **通道 A（agent → 终端）**：终端用 `ssh.Client.ListenUnix` 在服务器上开一个反向转发的 Unix socket，路径固定为 `~/.glaterm/run/glaterm.sock`，配合每次连接重新生成的 token 认证。agent 调用 `glaterm <命令>`，一次调用就是一个连接上的一次请求。
- **通道 B（终端 → 服务器）**：终端经 exec 通道启动常驻的 `glaterm serve --stdio`，所有查询和订阅都走它，事件由它主动推送。
- **消息格式**：两条通道都用 NDJSON 上的 JSON-RPC 2.0，消息类型和错误码在代码里只有 `internal/proto` 一份实现。
- **权限分级**：只展示东西的动作直接执行；影响本机的动作要用户确认；隐私输入和选文件本身就是表单。需要用户操作的请求带 requestId，可以用 `glaterm wait` 继续等待，CLI 被 agent 的命令超时杀掉也不会丢（protocol §5.3、§5.4）。
- **CLI 输出用英文**，给 agent 读。
- **OSC 备用通道这一版不实现**，开放的前提见 protocol 附录 D。
- 完整规格以 `docs/protocol.md` 为准，本 ADR 只记录方向性的选择。

## 后果

- agent 能拿到每个请求的结果，用户的确认、填写、取消都能回传给它。
- 依赖 sshd 允许 streamlocal 转发（默认 `AllowStreamLocalForwarding yes`）。被禁用时通道 A 不可用，其余功能照常。
- agent 的沙箱会拦截 Unix socket。Codex 的 `read-only`、`workspace-write` 一律拦（seccomp 对 `connect` 返回 `EPERM`，S3 实测），用户要用 `prefix_rule` 让 glaterm 命令在沙箱外执行，或打开沙箱网络，否则每次都要批准；Claude Code 的沙箱生效时同样拦，要用 `excludedCommands` 或 `allowAllUnixSockets` 放行（S3 实测）。配置写法见 protocol 附录 C。helper 对被拒的 connect 单独报错，免得 agent 当成不在 glaterm 里。
- 服务器上同一个用户的进程都能读到 token，所以同 uid 的进程和 agent 同等可信；防的是其他用户。
- 两端由同一个提交构建、一起部署，协议版本通常一致。

## 考虑过的其他方案

- **只用 OSC**：见背景中的三个问题。
- **由 serve 在服务器本地创建 socket，再经 stdio 中继给终端**：不依赖 sshd 的 streamlocal 设置，但 helper 要多写中继和多路复用。如果 S1 发现常用服务器禁用了 streamlocal，就改走这条路，写新的 ADR。
- **做成 MCP server**：工具定义有类型，但每次对话都占上下文，而且只有支持 MCP 的 agent 能用。CLI 加 skill 文档更轻，以后可以在 CLI 外面再包一层 MCP。
- **每次查询都开一个 exec**：会撞上 `MaxSessions`，也没法推送事件。
