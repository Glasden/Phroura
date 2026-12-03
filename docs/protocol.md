# Phroura helper ↔ 终端 协议规格

- 状态：草案 v1
- 日期：2026-10-31
- 协议版本号：`1`

本文定义 Windows 上的 Phroura 终端与服务器上的 `phroura` helper 之间的全部交互。两边按本文可以独立开发、独立测试；文中的 JSON 示例同时作为测试向量。

---

## 0. 范围与术语

### 0.1 两条通道

| 通道 | 方向 | 传输 | 用途 |
|---|---|---|---|
| **A** | agent → 终端 | SSH streamlocal 反向转发的 Unix socket | agent（或 hook）通过 `phroura` 命令请求终端做事：预览、截图、隐私输入、通知、状态上报…… |
| **B** | 终端 → 服务器 | SSH exec 通道上常驻的 `phroura serve --stdio` | 终端向服务器查询和订阅：端口、tmux 会话、路径解析、agent 会话记录、git 变更、写入 secret…… |

浏览器控制（ADR-0035）另有一个接口：终端经 SSH 反向转发开在服务器回环上的 CDP 端点（§5.7），由 agent-browser 连接，地址经通道 A 的 `browser.attach` 取得。它说的是 Chrome DevTools Protocol，不是本文的 JSON-RPC。

### 0.2 不在本协议内

- 终端字节流（tmux attach 的 PTY 会话）。
- 文件浏览、读取、粘贴上传，以及文件浏览和查看器里的新建、重命名、移动、改权限、保存、上传到目录（ADR-0059）：直接用 SFTP，本文只约定目录（§2）。要递归的删除和复制在通道 B（§6.24）。
- 终端本地 UI 的布局与外观；本文只约束 agent 能观察到的行为（§5.6）。

### 0.3 术语

| 术语 | 含义 |
|---|---|
| 终端 | Windows 上的 Phroura 应用，持有 SSH 连接。 |
| helper | 服务器上的 `phroura` 单文件二进制，路径固定为 `~/.phroura/bin/phroura`。既是 agent 调用的 CLI，也是通道 B 的 `serve`。 |
| 会话 | 一个 tmux session。左栏的"会话"与之一一对应，命名约定 `ph-<项目>-<n>`。 |
| 项目 | 用户在终端里加的服务器文件夹，只存在终端本机（ADR-0032）。会话按起始目录归进最深的那个项目，协议里没有项目，agent 也改不了项目列表。 |
| 标签页 | 终端中栏里挂载某个 tmux 会话的视图。 |
| origin | 发起通道 A 请求的来源：调用 helper 的进程所在的 tmux 窗格、工作目录、所属 agent（§5.2）。 |
| origin key | 用于限流和待处理请求归属的标识：能解析到会话时用会话名；否则依次用 tmux socket + pane、tab、agent 的 pid + cwd、origin 的 pid + cwd。各字段按元组区分，不能因分隔符碰撞合并来源。权限用途的会话名只能来自已验证的当前路由；缺少快照、快照已过期或 origin 匹配不到时，一律使用后续的未知来源标识，不借用当前显示的会话。tmux 来源必须同时提供非空 socket 和 pane，且 socket 与当前快照精确相等。 |

---

## 1. 总览

```
Windows 本机：Phroura 终端                          服务器
┌──────────────────────────────┐                ┌─────────────────────────────────────────┐
│ 中栏标签页 ◄─ session(pty) ──┼── SSH 连接 ────┼─► tmux attach -t =ph-web-1              │
│ 右栏文件   ◄─ sftp ──────────┼────────────────┼─► sftp-server                           │
│ 通道 B     ◄─ exec ──────────┼────────────────┼─► phroura serve --stdio（常驻，推事件） │
│ 通道 A     ◄─ streamlocal ───┼────────────────┼── ~/.phroura/run/phroura.sock           │
└──────────────────────────────┘                │        ▲ connect                        │
                                                │  phroura preview 5173  ← agent 调用     │
                                                └─────────────────────────────────────────┘
```

连接建立顺序（每次 SSH 连接或重连都完整执行）：

1. SSH 连接、认证。
2. 部署或更新 helper（§3）。
3. 启动通道 B：exec `~/.phroura/bin/phroura serve --stdio`，完成 `hello`（§6）。
4. 建立通道 A：写 token、删除残留 socket、`ListenUnix`（§5.1）。
5. 通道 B 上订阅 `ports.subscribe`、`tmux.subscribe`。
6. 各标签页重新 `tmux attach`。

---

## 2. 服务器目录布局

```
~/.phroura/                         0700
  bin/phroura                       0755  helper
  claude-plugin/                    0700  Claude Code 的 Phroura 插件（§7.6 的插件目标，ADR-0038），setup 建，serve 随 helper 更新
  launch.json                       0600  桌面同步过来的启动设置（§6.26，ADR-0068），serve 写
  coordinator.md                    0600  协调者会话追加的说明（§6.26，ADR-0130），serve 在 `launch.start` 带 `role` 时写
  roles.json                        0600  当过协调者的对话（§6.5，ADR-0130），serve 写
  presets.json                      0600  桌面发布过来的子代理预设（§6.30，ADR-0093），serve 写；手机代接和无人代接照它定级别（ADR-0097）
  steer.json                        0600  setup 把 Codex 的提交和弦写进哪个 `config.toml`、在什么时刻（§7.6，ADR-0098），setup 写；serve 据此判断进程要不要重开
  prices.json                       0600  用户自己写的价目，覆盖或补充内嵌的（§6.35，ADR-0101），Phroura 不写
  stats/                            0700  会话数据的账本和统计进程的状态（§6.35，ADR-0101），永久保留
    records-<YYYY-MM>.jsonl         0600  从 agent 记录里读出的逐请求账本，只追加；过去的月份压成 `.jsonl.gz`
    otel-<YYYY-MM>.jsonl            0600  OTel 接收端收下的逐请求账本，同上
    receiver-<YYYY-MM>.jsonl        0600  接收端什么时候在听，同上
    cursor.json                     0600  每份记录读到了哪里
    roots.json                      0600  要扫的 agent 配置目录，serve 写
    otel.json                       0600  接收端的端口和 token，setup 写（§7.6）
  shell/                            0700  Chat 的快捷终端（§6.41，ADR-0134），serve 写
    history.jsonl                   0600  运行过的命令和目录，最多 2000 条
    out/<作业>-<时刻>-<随机>.txt          0600  转述时存下的完整输出，7 天后清理
  run/                              0700
    phroura.sock                    0600  通道 A 的 socket，由 sshd 创建
    token                           0600  通道 A 的认证 token，每次连接重新生成
    phone.sock                      0600  手机的 serve 代接派活的 socket（§5.8，ADR-0093），serve 创建
    phone.token                     0600  它的 token，serve 每次开始代接时重新生成
    unattended.sock                 0600  无人代接的 socket（§5.9，ADR-0097），常驻的 `serve --unattended` 创建
    unattended.token                0600  它的 token，每次起来时重新生成
    stats.sock                      0600  统计进程的 socket（§6.35，ADR-0101），常驻的 `serve --stats` 创建
    stats.token                     0600  它的 token，每次起来时重新生成
    claims/<requestId>              0600  转交给手机的一批由哪边处理（§5.8），1 小时后清理
    statusline/<sessionId>          0600  `phroura statusline` 上次报出的值（§7.5），7 天后清理
    statusline/agy-<conversation_id> 0600  `phroura statusline agy` 上次成功上报的连接身份和状态（§7.5），7 天后清理
    context/<sessionId>             0600  `phroura context` 上次报出的值（§7.5），7 天后清理
    commands/<sessionId>            0600  `phroura commands` 上次写下的命令清单（§7.5，ADR-0131），7 天后清理
    usage/claude-<摘要>             0600  `phroura statusline` 写下的 Claude 额度用量（§7.5，ADR-0043），7 天后清理
    usage/claude-session-<sessionId> 0600 Claude 的每个会话上次报的额度用量（§7.5，ADR-0095），7 天后清理
    usage/agy-<摘要>                0600  agy 的额度用量：`phroura statusline agy` 写（§7.5，ADR-0090），问 agy 问到时 serve 也写（§6.33，ADR-0114），7 天后清理
    chat/<pane_pid>.lock            0600  serve 往窗格发送、发键时持有的锁，也记着上次按清空键的时刻（§6.20，ADR-0050）
    chat/<pane_pid>.input           0600  serve 最后一次往窗格发送、填框、发键的时刻（§6.20，ADR-0093），进程没了就删
    chat/<pane_pid>.sent            0600  serve 经提交和弦发进窗格的最近几条文字，读 Codex 屏幕上截短的待发项时换回全文（§6.20，ADR-0098），进程没了就删
    hookstate/<pid>.json            0600  Codex、pi 的 hook 报的最后一条状态（§7.5，ADR-0069），进程没了就删
  uploads/<YYYYMMDD>/                     粘贴上传、file.pick 的默认落点，7 天后清理
  shots/                                  preview.screenshot 的默认落点，7 天后清理
  spawn/<id>/                       0700  子 agent 的结果目录（§6.12），结束 24 小时后清理
  logs/serve.log                          serve 的日志，滚动保留 5 MB

/dev/shm/phroura-<uid>/             0700  属主必须是当前 uid（§6.10）
  secrets/<scope>/<NAME>            0600  secret 值，文件内容即值本身，无换行包装
  secrets/<scope>/<NAME>.meta.json  0600  元数据：why、createdAt、expiresAt
```

- `<scope>` 为 tmux 会话名经过清洗后的结果（只保留 `[A-Za-z0-9._-]`，其它字符替换为 `_`），或字面量 `global`。
- 所有目录由终端（SFTP）或 serve 创建；创建目录必须先于在其中写任何文件。

---

## 3. 部署与版本

1. 终端内嵌两个 helper 构建：`linux/amd64`、`linux/arm64`（`CGO_ENABLED=0` 静态链接）。
2. 连接后 exec `uname -s -m`：`Linux x86_64` → amd64，`Linux aarch64` → arm64（`amd64`、`arm64` 的写法也认）；其它系统和架构视为不支持，关闭依赖 helper 的功能并在 UI 提示。
3. **检查**：经 SFTP 取得 home，exec `~/.phroura/bin/phroura version --json`。输出的 `sha256`、`version`、`protocol` 都和内嵌构建一致，就不上传。helper 不存在、跑不起来、输出不对，或者有一项不一致，就上传：
   1. 在 `bin/` 里建自己的临时文件 `.phroura.tmp-<随机>`，以它的修改时间作为服务器的当前时间，删掉比这早一小时以上的 `.phroura.tmp-*`（看修改时间）和 `.phroura.old-*`（看名字里的时间，见第 3 步）。更新的可能是另一个终端正在用；用服务器的时间比较，两边的时钟差多少都不影响；
   2. 写入，`chmod 0755`；
   3. 用 `posix-rename@openssh.com` 覆盖 `bin/phroura`（原子操作，正在运行的 helper 不受影响）。服务器没有这个扩展时，先把旧文件改名为 `.phroura.old-<服务器时间的 Unix 秒数>-<随机>`（改名不更新修改时间，所以时间写在名字里），再把临时文件改名过去，最后删掉旧文件；第二步失败就把旧文件改名回来。这条路径不是原子的：连接恰好在两次改名之间断开时，helper 会暂时缺失，下次连接时检查失败，重新部署。

   不另存 sha256 文件：两个终端交错部署时，它和二进制可能对不上，判断就会出错；helper 报告的哈希总是它自己的。
4. **确认**：上传后再 exec 一次 `version --json`，三项都一致才算部署成功。没有内嵌构建的开发版终端只检查、不上传，只要求 `protocol` 一致。uname、建立 SFTP 和每次 exec 都有超时，SFTP 操作和上传 30 秒没有进展（上传以服务器确认写入的字节计）就放弃；失败时界面显示"helper 部署失败"，可以重试（DESIGN §9.10）。
5. **PATH**：终端提供"加入 PATH"和撤销，由 `phroura setup --path` 执行（§7.6，ADR-0010）：向 `~/.bashrc`、`~/.zshrc`（存在者）追加以下标记块，已存在则跳过；撤销时删掉这个块：
   ```sh
   # >>> phroura >>>
   export PATH="$HOME/.phroura/bin:$PATH"
   # <<< phroura <<<
   ```
   在此之前创建的 tmux 窗格看不到新 PATH，所以 agent 文档和 hook 配置一律提供绝对路径 `$HOME/.phroura/bin/phroura` 作为后备。
6. **版本协商**：`hello` 交换整数 `protocol`。新增方法、新增可选字段不升版本；接收方必须忽略未知字段，未知方法返回 `-32601`。只有不兼容变更才升版本。helper 由终端部署，两边版本通常一致；不一致时返回 `protocol_mismatch`，终端应重新部署 helper。

---

## 4. 消息格式（A、B 通用）

### 4.1 分帧

- NDJSON：每条消息是一行 UTF-8 JSON，以 `\n` 结尾，消息内部不得含有未转义的换行。
- 单条消息上限 **1 MiB**，超出时接收方返回 `too_large` 并可关闭连接。

### 4.2 JSON-RPC 2.0

请求、响应、通知遵循 JSON-RPC 2.0，不使用批量（batch）。

```jsonc
// 请求
{"jsonrpc":"2.0","id":1,"method":"preview.open","params":{"url":"http://localhost:5173/"}}
// 成功响应
{"jsonrpc":"2.0","id":1,"result":{"previewId":"pv_3"}}
// 错误响应
{"jsonrpc":"2.0","id":1,"error":{"code":3002,"message":"remote port 5173 is not listening","data":{"reason":"port_not_listening"}}}
// 通知（没有 id，不需要响应）
{"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_7","kind":"input","method":"secret.request"}}
```

### 4.3 通用约定

- **路径**：协议里出现的路径一律是服务器上的**绝对 POSIX 路径**。相对路径、`~` 由 helper 在发送前解析。终端处理远端路径必须用 Go 的 `path` 包，不得用 `filepath`。
- **行列号**：从 1 开始。
- **时间**：RFC 3339 UTC 字符串，如 `2026-10-31T12:00:00Z`。
- **时长**：参数名不带单位时为**秒**；毫秒参数名以 `Ms` 结尾。
- **ID**：终端生成的 ID 是带前缀的字符串：`rq_`（请求）、`pv_`（预览）、`tn_`（隧道）、`w_`（文件监听）、`cs_`（Chat 订阅，§6.13）、`sa_`（子代理快照的订阅，§6.25）、`sp_`（子 agent，`crypto/rand` 至少 64 位，匹配 `^sp_[0-9a-f]{16,64}$`；文档里的示例都是缩短的）。serve 生成的有 `gj_`（git 作业，§6.8 `git.run`）、`fj_`（文件作业，§6.24 `fs.run`）、`sj_`（命令作业，§6.41 `shell.run`）。
- **文本长度**：按 Unicode 字符计。超出上限返回 `invalid_params`，不静默截断。`agent.spawn` 的 `prompt` 例外，按 UTF-8 字节计，因为上限来自 argv（§5.5）。

### 4.4 错误码

`error.message` 为英文、给人读；`error.data.reason` 为稳定的机器可读字符串，可附带其它字段。CLI 按下表映射退出码（§7.3）。

| code | reason | 含义 | CLI 退出码 |
|---|---|---|---|
| -32700 | `parse_error` | JSON 无法解析 | 1 |
| -32600 | `invalid_request` | 不是合法的 JSON-RPC 请求 | 1 |
| -32601 | `method_not_found` | 未知方法 | 1 |
| -32602 | `invalid_params` | 参数缺失、类型错误或越界 | 2 |
| -32603 | `internal_error` | 实现内部错误 | 1 |
| 1001 | `unauthorized` | 未 hello 或 token 不对 | 3 |
| 1002 | `protocol_mismatch` | 协议版本不兼容；`data.expected` 为对方版本 | 3 |
| 1003 | `not_ready` | 终端在线，但该能力暂不可用（WebView 未就绪、通道 B 断开、浏览器控制打开后还没重启等） | 1 |
| 2001 | `denied` | 用户拒绝 | 4 |
| 2002 | `cancelled` | 用户或 `request.cancel` 取消了待处理请求；通道 B 的 `chat.search`、`sessions.search` 被后来的搜索取代（§6.28） | 4 |
| 2003 | `expired` | 待处理请求超过有效期仍无人处理 | 5 |
| 2004 | `policy_denied` | 设置中禁用了该方法；`agent.spawn` 的调用方不允许派发时也用它，`data.cause` 为 `recursion` 或 `unresolved`；设备都不在、无人代接遇到要确认的一批时 `data.cause` 为 `unattended`（§5.9）；总开关关闭时 `agent.spawn`、`agent.presets` 都返回它，`data.cause` 为 `off`（§5.3）；浏览器控制的开关关着时 `browser.*` 也是，`data.cause` 同样为 `off` | 4 |
| 2005 | `rate_limited` | 超出限流；`data.retryAfter` 为建议等待秒数 | 1 |
| 2006 | `busy` | 同一会话已有待处理的用户操作，`data.requestId` 为它的 ID；通道 B 的 `git.run`：同一仓库已有作业在跑，`data.job` 为它的作业号（§6.8）；`fs.run`：这个 serve 的文件作业已经到了上限（§6.24）；`shell.run`：这个 serve 的命令作业已经到了上限，`shell.forward`：作业还在跑（§6.41） | 1 |
| 2007 | `limit_reached` | 子 agent 数量到了硬上限（§5.3）；`data.limit` 为 `alive`、`running` 或 `rate`，`data.max` 是生效的上限，`rate` 时 `data.retryAfter` 是建议等待的秒数 | 1 |
| 3001 | `not_found` | 文件、请求、隧道、仓库等不存在 | 6 |
| 3002 | `port_not_listening` | 远端端口在等待时限内仍未监听 | 6 |
| 3003 | `tunnel_failed` | 建立隧道失败（本地端口不可用、direct-tcpip 被拒） | 1 |
| 3004 | `load_failed` | 页面加载失败；`data.detail` 为引擎给出的原因 | 1 |
| 3005 | `transfer_failed` | SFTP 上传或下载失败 | 1 |
| 3006 | `too_large` | 消息或文件超出上限 | 1 |
| 3007 | `ambiguous` | 匹配到多个候选（如多个 scope 下有同名 secret） | 2 |
| 4001 | `unsupported` | 该环境不支持此功能 | 1 |

---

## 5. 通道 A：agent → 终端

### 5.1 传输建立

**终端侧（每次连接）：**

1. 通过 SFTP 确保 `~/.phroura/run/` 存在且为 0700；用 `RealPath(".")` 得到 home 的绝对路径（`ListenUnix` 不展开 `~`）。
2. 生成 32 字节随机 token，base64url 编码后写入 `~/.phroura/run/token`，0600。
3. 删除残留的 `~/.phroura/run/phroura.sock`（sshd 默认 `StreamLocalBindUnlink no`，不删会绑定失败）。
4. `client.ListenUnix("<home>/.phroura/run/phroura.sock")`。sshd 默认 `StreamLocalBindMask 0177`，生成的 socket 为 0600。
5. 失败（如服务器 `AllowStreamLocalForwarding no`）时，通道 A 标记为不可用，UI 提示；其余功能照常。
6. accept 循环：每个连接独立处理，连接内请求按顺序执行，允许流水线发送。

**helper 侧（每次 CLI 调用）：**

1. socket 路径：环境变量 `PHROURA_SOCK`，否则 `$HOME/.phroura/run/phroura.sock`。token 路径：同目录下的 `token`。
2. connect 超时 2 秒。`ENOENT` / `ECONNREFUSED` / 超时 → 输出 `phroura: not connected`，退出码 3。
   connect 返回 `EPERM`（agent 的沙箱：Codex 的 seccomp 对 Unix socket 也返回它；文件权限不对是 `EACCES`，照常报 `permission denied`）同样退出码 3，但输出 `phroura: not connected: socket blocked (operation not permitted), probably by a sandbox: run phroura outside the sandbox`。终端可能就在，agent 应改在沙箱外执行，不能当成不在 Phroura 里（附录 C）。
3. 发送 `hello`，之后发送实际请求；拿到最终响应后关闭连接。`hello` 5 秒内没有响应，或连接在响应前断开，同样按"未连接"处理（退出码 3）：socket 由 sshd 持有，只要 SSH 会话还在，它就接受连接，即使后面的终端已经无法响应（比如笔记本合盖了）。

**改连手机（ADR-0093）：**

- `presets`、`spawn`、`delegate`、`send`、`wait`、`cancel` 连桌面的 socket 得到上面第 2、3 条的"未连接"时（不含 `EPERM`：桌面可能就在），改连手机代接的 socket（§5.8），流程相同。路径：环境变量 `PHROURA_PHONE_SOCK`，否则 `$HOME/.phroura/run/phone.sock`；token 是同目录下的 `phone.token`。
- 手机代接也是"未连接"时，`presets`、`spawn`、`delegate`、`send` 再改连无人代接（§5.9，ADR-0097）：路径是环境变量 `PHROURA_UNATTENDED_SOCK`，否则 `$HOME/.phroura/run/unattended.sock`，token 是同目录下的 `unattended.token`；它拒绝 hello（`not_ready`，文件说关）也算未连接。`wait`、`cancel` 不问它。三处都连不上就照旧退出码 3，输出桌面的那句。别的命令不改连：桌面不在时预览、通知这些照旧不可用。
- 改连在发出任何请求之前判定，同一个请求不会两边都发。一次命令定了哪边就一直用哪边。例外：在桌面上等一个请求时收到过 `request.offered`（§5.4），而桌面的连接在最终响应之前断了，就改连手机，对同一个 requestId 调 `request.wait`，不报 `connection lost`。
- 单独的 `wait`、`cancel` 先问桌面：桌面没连上，或回 `not_found`，再问手机。

**连接级规则：**

- 连接上第一条消息必须是 `hello`，否则返回 `unauthorized` 并关闭连接。
- 终端在 hello 后 **5 秒**内没有收到下一条请求时可关闭空闲连接。
- 不需要用户操作的方法，终端必须在 **5 秒**内响应；带 `wait` 的方法另计。

### 5.2 `hello` 与 origin

origin 由 helper 从自身环境计算，**只在 hello 中发送一次**。会话名、标签页由终端用通道 B 的 tmux 快照解析，helper 不调用 tmux（在 agent 沙箱里可能连不上 tmux socket）。

```jsonc
// → 终端
{"jsonrpc":"2.0","id":0,"method":"hello","params":{
  "protocol": 1,
  "helper": "0.1.0",
  "token": "q3V…",
  "origin": {
    "pid": 48211,                       // helper 的父进程（调用它的 shell）
    "cwd": "/home/u/proj/web",          // helper 的工作目录
    "tmux": {                           // 不在 tmux 中时为 null
      "pane": "%3",                     // $TMUX_PANE
      "socket": "/tmp/tmux-1000/default"// $TMUX 按逗号分割的第一段
    },
    "tab": null,                        // $PHROURA_TAB，终端给非 tmux 标签页注入
    "agent": {                          // 沿 /proc/<pid>/stat 父进程链识别；识别不到时为 null
      "kind": "claude",                 // "claude" | "codex" | "gemini" | "pi" | "other"
      "name": "claude",                 // 匹配到的进程名
      "pid": 47002,
      "cwd": "/home/u/proj"             // 该进程的 /proc/<pid>/cwd，通常就是项目根目录
    },
    "via": "cli"                        // "cli" | "hook"；桌面转交给手机代接的连接是 "offer"（§5.8）
  }
}}

// ← helper
{"jsonrpc":"2.0","id":0,"result":{
  "protocol": 1,
  "terminal": "0.1.0",
  "methods": ["ping","preview.open","preview.screenshot","file.open", "…"], // 当前可用的方法
  "session": {                          // 终端解析出的会话；解析不到时为 null
    "name": "ph-web-1",
    "tab": "t_2",                       // 挂载该会话的标签页；未挂载为 null
    "visible": true                     // 该会话的终端是否显示在某个窗格组里（ADR-0015、0017）
  }
}}
```

`visible` 和路由用可见集合，所有组显示中的成员都算：标签模式是选中的成员，并排是每个格子，总览没有终端，一个也不算。窗口里有几台服务器时，画在中栏的都算，不管它那台是不是当前那台（ADR-0089）。系统通知和"已读"只算用户看着的：当前那台焦点组选中的成员，焦点组是总览时没有。分屏时显示在别的组、并排时没选中的格子里的会话照样发通知（§5.5），宁可多发一条。

agent 的 kind 包含 `claude`、`codex`、`gemini`、`pi`、`agy`、`other`；上面的既有示例只列原有值。agy 的记录路径是 `<根>/antigravity-cli/brain/<小写 UUID>/.system_generated/logs/transcript_full.jsonl`，根默认 `~/.gemini`。匹配形状为 `^(/.+)/antigravity-cli/(brain/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/\.system_generated/logs/transcript_full\.jsonl$`：第一个捕获组是配置根，第二个是记录的身份段 `brain/<id>`；不接受桌面版的 `antigravity/`、`antigravity-ide/`。

agent 识别规则（实现可扩展，至少包含）：

| kind | 匹配条件（进程名或运行目标） |
|---|---|
| `claude` | 进程名为 `claude`，或运行目标含 `@anthropic-ai/claude-code` |
| `codex` | 进程名为 `codex` 或以 `codex-` 开头 |
| `gemini` | 进程名为 `gemini`，或运行目标含 `@google/gemini-cli` |
| `pi` | 进程名为 `pi` |
| `agy` | 进程名为 `agy`，取窗格里最上层的那个；运行命令时再起的同名子进程不替代它 |

先按进程名认，所有 agent 都不匹配时才看运行目标。运行目标是 argv[0] 加上解释器跑的脚本，也就是第一个不以 `-` 开头的参数；`--` 之后的、含空白的（如 `sh -c` 的命令）不算。别的参数都不看：子 agent 的 prompt 可能在 argv 里（ADR-0016），提到别的 agent 不能改变它的 kind。代价是选项的值分开写（`node --require x cli.js`）或脚本路径带空白时认不出，这时算没有 agent，不会认成别的。

沿父进程链向上最多走 32 层，遇到 tmux server 或 pid 1 停止。

识别到的 agent 进程如果是几个会话共用的（目前只有 Codex 的 app-server daemon：kind 为 `codex`，第一个参数是 `app-server` 或任一参数是 `--managed-daemon`），它的环境属于第一个启动它的窗格，不属于当前会话。这时 `tmux`、`tab` 一律为 null，会话解析不到，而不是解析成别的会话（ADR-0009）。终端默认用 `codex --no-daemon` 启动 Codex，避开 daemon。

### 5.3 权限分级

每个方法有一个默认级别（§5.5 总表），用户可在设置中逐方法改为 `auto` / `confirm` / `disabled`。改动受**下限**约束：

- 实际级别 = 用户为该方法设的级别（没设就用默认级别），再按当前情形抬到不低于下限；用户设成 `disabled` 时一律是 `disabled`。级别从低到高是 `auto` < `confirm` < `disabled`，`input` 级方法只有 `input` 和 `disabled` 两档。
- 下限为 `confirm` 的情形（这些动作会影响本机，或者把本机的内容交给服务器，AGENTS.md 不变量 4）：
  - `file.download` 的所有情形；
  - `preview.open`、`tunnel.open` 的目标不是回环地址时；
  - `preview.screenshot` 截取的页面既不是本会话打开的、也不是经本连接的隧道加载的服务器页面时（两者的定义见该方法）；
  - `browser.attach` 的所有情形：agent 的标签和用户的预览共用登录状态（ADR-0035）；
  - agent 的标签第一次到局域网里的某个 host 时（§5.7 的"地址"）。
- `input` 级方法（`secret.request`、`file.pick`、`clipboard.write`、`browser.handoff`）的下限是 `input`。
- 其余情形的下限是 `auto`，比如 `tunnel.close` 关闭别人的隧道：默认 `confirm`，用户可以改成 `auto`。

| 级别 | 含义 |
|---|---|
| `auto` | 直接执行。只能是展示类或不影响本机安全的动作。 |
| `confirm` | 需要用户在确认卡片上点"允许"。卡片显示 origin（会话名、agent、目录）、动作、关键参数。按钮：**允许** / **本会话总是允许** / **所有会话总是允许**（ADR-0136）/ **拒绝**。 |
| `input` | 需要用户填写、选择或动手（secret、选文件、复制）。弹出的卡片本身就是授权。 |
| `disabled` | 直接返回 `policy_denied`。 |

- **授权记忆**：选"本会话总是允许"时记录 `(会话名, 方法, grantKey)`，会话重命名时随之改名，会话被关闭或从 tmux 快照消失时清除，终端进程退出时全部丢弃，不持久化。选"所有会话总是允许"时（ADR-0136）记录 `(ssh 别名, 方法, grantKey)`，ssh 别名是这条连接用的 ssh config 别名：写进本机设置、持久化，对这台服务器上所有已验证的会话有效，会话改名、关闭、重连、终端重启都不影响，只有用户在设置里移除才失效；卡片过期后才到的点击不写入，点了也不再记本会话的。两种授权在每个用到授权的地方等价，下文说"本会话的授权"都包括所有会话的。会话身份按 tmux socket、session ID 和快照中的创建时间核对；同一身份改名时迁移授权和待处理请求，同名而身份不同视为新会话。重连后的第一份快照也要核对，无法确认身份时清除旧授权，旧待处理卡片按会话已关闭结束。解析不到已验证会话时两种都不提供、也不使用。`grantKey` 由方法定义（如 `preview.open` 为目标 host）。关闭、改名 RPC 成功后，只有当前快照里同名会话的 socket、session ID、创建时间与发起时不同（已是另一个会话），才忽略这次响应；快照里已经没有这个名字、或发起时还没收到它的快照，照常处理。失败的响应总是提示用户。
- **限流**：每个会话（解析不到会话时按 origin key）：展示类 `auto` 方法每分钟最多 30 次（滚动 60 秒窗口）；`hello`、`ping`、`session.status`、`agent.model`、`agent.context`、`request.wait`、`request.cancel`、`browser.attach` 豁免。需要用户操作的请求同时最多 1 个，第二个返回 `busy`，`data.requestId` 指向已有请求。权限路由的快照、标签挂载、卸载、重新 attach 或连接切换发生变化时，递增路由版本并复核锁外取得的解析结果；纯显示状态变化不递增。
- **总开关**（ADR-0018）：设置里关掉子代理时，`agent.spawn`、`agent.presets` 一律返回 `policy_denied`，`data.cause` 为 `off`，message 含 `sub-agents are turned off in the terminal's settings`，先于别的任何判断。待处理的 `agent.spawn` 卡片立刻结束，原调用同样返回它；批准后的复核也查。已经开始启动的一批跑完。它不是方法级的 `disabled`，不改用户存的级别。`join`、`children`、`close`、`hook` 不连终端，不受影响。
- **浏览器控制的开关**（ADR-0035）：默认关。关着时 `browser.attach`、`browser.handoff` 一律返回 `policy_denied`，`data.cause` 为 `off`，message 含 `browser control is turned off in the terminal's settings`，先于别的任何判断，WebView2 也不带调试端口启动。运行中关掉时，已有的端点立刻作废（§5.7），待处理的 `browser.*` 卡片结束、原调用同样返回它，agent 的标签都交给用户。调试端口只能在 WebView2 启动时决定，所以打开后要重启终端才生效：重启之前 `browser.attach` 返回 `not_ready`，message 含 `restart Phroura to turn browser control on`。它和子代理的总开关一样不改用户存的级别。
- **`agent.spawn` 的可见性**（ADR-0018）：用户可以按调用方的 kind 规定它能看到哪些预设。kind 取已验证窗格在快照里的 `agent.kind`（§6.5），不用 origin 自报的；没配规则的调用方（没有 agent 的窗格、解析不到）看全部。被藏的预设 `agent.presets` 不列，`agent.spawn` 返回和不存在相同的 `not_found`。预设也可以整条停用，效果相同。批准后的复核按请求时的调用方再算。这是给合作的 agent 的引导，不是权限边界，不因调用方的 kind 放宽任何级别。
- **`agent.spawn` 的级别**（ADR-0016）：方法级设成 `disabled` 时一律 `disabled`；否则每条取预设的 `level`，预设没设就取方法的级别。一批里有一条要确认，整批就要确认。这一条的级别是 `auto` 而 `agent.checkCwd`（§6.12）说 `cwd` 不在父会话的仓库或它的 worktree 内、它的位置也不在本机设置允许过的列表里（ADR-0066）时，抬到 `confirm`。列表里的条目是仓库（和 `agent.checkCwd` 的 `repo`，即 common dir，精确相等）或目录（和规范化后的 `cwd` 精确相等，不含子目录，不看那里是不是仓库），按连接用的 ssh 别名分服务器。带 `prev` 的一条（委派的续接，ADR-0027）还有一条下限：用户 120 秒内在 `prev` 的会话里输入过（往它的终端里打了字或粘贴，或从它的 Chat 发送过；只 attach、滚动、点击、焦点进出不算，ADR-0109），抬到 `confirm`，因为人可能正在接手，续接会关掉那个会话、丢掉他打了一半的字。输入的时刻取终端自己记的和 serve 的 `tmux.lastInput`（§6.31）中较晚的：后者含别的客户端，比如手机从 Chat 发的、另一台桌面在终端里打的（ADR-0093；桌面经 `tmux.noteInput` 把终端里的输入报给 serve，ADR-0109）。终端自己记的只算真的发给了程序的键和粘贴（§6.31 的"终端这边"）。`tmux.lastInput` 在权限锁外调用，同 `agent.checkCwd`；调用失败时只看终端自己记的。这条下限防的是误关正在写的会话，不是权限边界。除此之外没有下限。卡片的按钮是**允许** / **拒绝**，没有两种"总是允许"，免确认用预设的 `auto`。一批里有一条因为上面的目录下限要确认时，多一个**总是允许这个仓库**：允许这一批，并把这些条的位置（有 `repo` 时记仓库，否则记 `cwd` 本身）连同服务器的 ssh 别名写进本机设置，卡片逐一列出这些位置；卡片过期后才到的点击不写入。以后这台服务器上任何会话在那里起子 agent 都不再因为目录确认；只免目录这一条，其余下限照旧，也不进下面的授权记忆。不出卡片的那批在启动前按当时的列表再判断一次，列表的发布和这次判断共用一把锁。
- **`agent.spawn` 的复核**：批准之后、启动之前再看一次，级别按此刻的设置算。方法或任何一条的预设这时是 `disabled`、或者预设已经没了，就返回 `policy_denied`，待处理的卡片也一样。卡片批准的沿用用户看到的内容，等待期间路由变了不影响，只要调用方还是同一个会话。免确认的没有人看过：此刻的级别不再是 `auto` 就返回 `policy_denied`，不补弹卡片；它的级别还靠检查时的路由和 `sameRepo`，从判定到启动之间路由版本变了，或者调用方窗格的目录变了，也返回 `policy_denied`（`data.cause` 为 `unresolved`），不启动。
- **`agent.spawn` 的硬上限**：与级别无关，按整条终端连接计（origin 是自报的，按 origin 计可以绕过），范围是这条连接的通道 B 看到的 tmux server。超出返回 `limit_reached`，整批不启动。
  - `alive` ≤ 12：快照里带 `spawn` 的会话，包括进程已退出、窗格还留着等用户回看的。
  - `running` ≤ 8：其中 `spawn.state` 是 `starting`、`running` 或 `waiting` 的（§6.12）。回合结束后 TUI 还开着的 `idle` 不算。用户可以在设置里调小（1 到 8，ADR-0018），此时上限是设置的值，一批超过它也是 `limit_reached`，message 写明上限。
  - `rate`：滚动 60 秒内启动 ≤ 16 条，按条计，一批最多 8 条（§5.5）所以不会自相矛盾。
  - `alive`、`running` 从最新的快照算，终端重启不清零。`rate` 的窗口只在终端进程内。收到请求时先判一次，超了就不弹卡片；批准之后在同一把锁里再判一次并预留，启动失败的立刻释放，启动成功的保留到快照里出现这些会话为止，否则快照追上之前的第二批会多算出名额；启动后 30 秒还没出现的（马上被关掉、连接断了）不再计入，否则要占到终端退出。启动用通道 B 的 ctx，不用 CLI 的，CLI 被杀不留下启动到一半的一批。
- **`agent.spawn` 的调用方**：第一版不许递归。调用方的会话已是子会话（快照里带 `spawn`）时返回 `policy_denied`，`data.cause` 为 `recursion`；解析不到已验证的会话时 `data.cause` 为 `unresolved`。这是尽力而为：登记来自 tmux 选项，没有沙箱的子 agent 能改掉它，真正的底线是硬上限。

### 5.4 需要用户操作的请求

`confirm` 级和 `input` 级的请求都走同一套生命周期：

1. 终端以 `crypto/rand` 生成不可预测的 `requestId`（`rq_` 加至少 64 位随机量；示例中的短 ID 仅为便于阅读），**立即**在当前连接上发送通知：
   ```json
   {"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_7","kind":"confirm","method":"file.download"}}
   ```
   `kind` 为 `"confirm"` 或 `"input"`。helper 收到后立即向 stderr 打印 requestId（§7.2），这样 CLI 即使被 agent 的命令超时杀掉，agent 也能从部分输出里看到 ID。
2. 终端最多等待请求参数中的 `wait` 秒（默认 `0`，上限 `600`）：
   - 用户在时限内完成 → 返回该方法的正常结果或错误（`denied` / `cancelled`）；
   - 超时 → 返回统一的待处理结果：
     ```json
     {"pending": true, "requestId": "rq_7"}
     ```
3. 待处理请求保存在终端内存中，直到：完成、被取消、过期（`confirm` 10 分钟，`input` 30 分钟，过期后返回 `expired`）、或 SSH 连接结束。连接结束时清空该连接的请求和结果、关闭卡片并记录活动；仍在等待响应的 CLI 连接直接断开，报 `connection lost`，退出码 1。重连后查询旧 requestId 返回 `not_found`。
4. 完成后结果保留 **10 分钟**，供 `request.wait` 取回。
5. CLI 被杀或其通道 A socket 断开**不会**取消请求；请求继续等待用户或执行，结果仍可取回。这不包括第 3 条的 SSH 连接结束。
6. 会话身份消失时，关闭尚未批准的待处理卡片，对应的原调用返回 `cancelled`（`data.cause` 为 `session_closed`）。已经开始执行的动作不回滚；该会话的请求与保留结果不再可查询。
7. 请求结束原因由通道原子裁决，先生效者保留；后到的断线、会话关闭或归档回调不得改写已有结果。每张卡片只记录一条结束活动。
8. 桌面把要确认的一批转交给手机代接（§5.8）、对方回了待处理时，在当前连接上再发一条通知：
   ```json
   {"jsonrpc":"2.0","method":"request.offered","params":{"requestId":"rq_7"}}
   ```
   CLI 据此在桌面断线时改去手机等（§5.1）。手机那边先有了结论时，桌面把它当作这个请求的结果，CLI 照常从桌面拿到。

### 5.5 方法

总表：

| 方法 | 默认级别 | 用途 |
|---|---|---|
| `ping` | — | 检查终端是否在线 |
| `preview.open` | `auto`；目标非回环地址时 `confirm` | 建隧道并在右栏打开网页 |
| `preview.screenshot` | `auto`；截取的既不是本会话打开的、也不是经隧道加载的服务器页面时 `confirm` | 截图并存到服务器 |
| `file.open` | `auto` | 右栏打开文件，可定位到行 |
| `diff.open` | `auto` | 右栏打开 git 变更 |
| `tunnel.open` | `auto`；目标非回环地址时 `confirm` | 只建隧道 |
| `tunnel.list` | `auto` | 列出隧道 |
| `tunnel.close` | `auto`；关闭的不是本会话 agent 建的隧道时 `confirm` | 关闭隧道 |
| `secret.request` | `input` | 弹出隐私输入框 |
| `file.pick` | `input` | 请用户从本机选文件并上传 |
| `file.download` | `confirm` | 把服务器文件下载到本机 |
| `request.wait` | — | 等待并取回待处理请求的结果 |
| `request.cancel` | — | 取消待处理请求 |
| `clipboard.write` | `input` | 在复制卡片上给出文本，用户点"复制"才写入本机剪贴板 |
| `notify` | `auto` | 通知 |
| `session.status` | `auto` | 上报会话状态 |
| `agent.model` | `auto` | 上报 agent 此刻的模型设置（ADR-0037） |
| `agent.context` | `auto` | 上报 Claude 自己算出的上下文窗口和自动压缩阈值（ADR-0038） |
| `agent.spawn` | `confirm`；预设可单设 `auto`（§5.3） | 在服务器上起子 agent 会话 |
| `agent.presets` | `auto` | 列出启动预设 |
| `agent.spawnOffer` | — | 只在手机代接的 socket 上：桌面把要确认的一批转交给手机（§5.8） |
| `browser.attach` | `confirm`（下限 `confirm`） | 为本会话建 CDP 端点，让 agent-browser 操作右栏里 agent 的标签（§5.7） |
| `browser.handoff` | `input` | 请用户接管 agent 的标签（比如登录），用户交还后返回 |

"回环地址"仅指字面 host 为 `localhost`（忽略 ASCII 大小写和一个尾点）、规范十进制 IPv4 的 `127.0.0.0/8` / `0.0.0.0`、IPv6 的 `::1` / `::`（后两者按 `127.0.0.1` / `::1` 连接）。不查询 DNS；`127.0.0.1.nip.io`、IPv4-mapped IPv6（如 `::ffff:127.0.0.1`）、十六进制/缩写 IPv4、带尾点的 IP 和无法确定的写法均按非回环处理，不能绕过确认。实际加载地址仍须通过浏览器兼容的 URL 校验；不支持的写法返回 `invalid_params`。

---

#### `ping`

```jsonc
// params
{}
// result
{"time": "2026-10-31T12:00:00Z"}
```

---

#### `preview.open`

在右栏打开网页。目标是服务器回环地址时，自动建立或复用隧道。

```jsonc
// params
{
  "url": "http://localhost:5173/admin", // 必填。helper 会把 "5173"、":5173"、"localhost:5173" 规范成完整 URL
  "title": "Admin",                     // 可选，右栏标签标题，≤40 字符
  "reload": true,                       // 可选，默认 true。已有同 URL 的预览时：true 重新加载，false 只复用该标签、不重新加载（都不切到前台，§5.6 第 2 条）
  "wait": 0,                            // 可选，0–600。目标需要确认时等用户的秒数（§5.4）
  "portWait": 30                        // 可选，0–300，默认 0。远端端口未监听时最多等这么久
}

// result
{
  "previewId": "pv_3",
  "localUrl": "http://localhost:5173/admin",
  "tunnel": {                           // 目标不是回环地址时为 null
    "id": "tn_1",
    "remotePort": 5173,
    "localPort": 5173,
    "created": true                     // false 表示复用了已有隧道
  },
  "warnings": []                        // 例如 "local port differs from remote (5173 -> 51234); hard-coded callback URLs may break"
}
```

终端行为：

1. scheme 不是 `http` / `https` → `invalid_params`。原始 URL、百分号解码后的 URL、规范化加载地址中任一包含通道 A token（忽略大小写）时也返回 `invalid_params`，错误不回显 URL，且不创建卡片或预览。
2. **回环目标**：复用该远端端口已有的隧道，没有就新建。本地端口优先用相同端口号，被占用时换随机端口并加 warning。本地监听 `127.0.0.1`，可用时同时监听 `::1`；`localUrl` 的 host 保持 `localhost`，以免改变 cookie 和 origin 语义。
3. **非回环目标**：`confirm`，`grantKey` 为 host；确认后直接从本机加载，不经过隧道；`localUrl` 等于原 URL 的加载形式（移除 userinfo、host 规范成 ASCII，保留路径、查询和片段），`tunnel` 为 null。授权 host 不含端口、方括号，ASCII 小写并去掉一个尾点；IDN 用加载地址的 punycode host。
4. `portWait > 0` 且 direct-tcpip 连不上远端端口时，每 500 ms 重试一次，超时返回 `port_not_listening`。
5. 页面在右栏以**不受信任页面**加载（`PageOptions.Untrusted`），不能调用 Go 绑定。
6. 等页面加载完成最多 15 秒后再响应；超时也返回成功，并加 warning `page still loading`；连接被拒等加载错误 → `load_failed`。
7. 展示位置和焦点遵循 §5.6。

---

#### `preview.screenshot`

截取右栏预览并保存到服务器，返回路径。agent 读取这张图片，就能检查自己做的 UI。

```jsonc
// params
{
  "previewId": "pv_3",                  // 三选一：已有预览
  "url": "http://localhost:5173/admin", // 三选一：先按 preview.open 的规则打开，再截图
                                        // 三选一：两者都不给 = 该会话最近一个预览
  "delayMs": 500,                       // 可选，0–10000，默认 500。加载完成后再等多久才截图
  "out": "/home/u/proj/.phroura/shot.png", // 可选，绝对路径；默认 ~/.phroura/shots/<YYYYMMDD-HHMMSS>-<previewId>.png
  "wait": 0                             // 需要确认时使用（§5.4）
}

// result
{
  "path": "/home/u/.phroura/shots/20261031-203000-pv_3.png",
  "width": 2560,                        // 设备像素
  "height": 1600,
  "scale": 2.0,                         // 设备像素比
  "url": "http://localhost:5173/admin"  // 截图时页面的实际 URL
}
```

- **选哪个预览**：`previewId` 是 `preview.open` 返回过的 ID，指向它打开或复用的那个标签；标签已关闭，或者 ID 来自已经结束的连接，返回 `not_found`。`url` 先按 `preview.open` 打开（`reload` 为 true，`portWait` 为 0，标题用默认的），再截它，权限也按 `preview.open` 先判一次；打开之后，截图本身的级别照常判（见下面的"级别"），是 `auto` 或者有授权（本会话或所有会话的，§5.3）就直接截，否则不在这次调用里再出一张卡片，返回 `policy_denied`，消息和 `data.previewId` 里都带上刚打开的预览 ID（CLI 只打印消息），agent 用这个 ID 再截一次，那次照常确认。两者都不给时，取 origin 解析到的会话里最近一次由 agent 打开或复用的、还开着的预览；会话解析不到或没有这样的预览，返回 `not_found`。三者都不改变用户选中的标签（§5.6）。
- **本会话打开的**：该标签由同一个已验证会话的 agent 打开，而且页面还在 agent 打开它时的源（scheme、host、端口）上。用户开的标签、别的会话的标签、未归属的标签都不算；标签的归属跟着会话改名走，但不跟着页面跳到别的源：agent 自己的页面重定向到用户登录着的网站，或者本机的别的服务，就不再算本会话的。
- **经隧道加载的服务器页面**：截图时页面的实际 URL 是回环地址（§5.5 的定义，按原样判断：`localhost.` 算，带尾点的 IP 不算），而且端口是本连接某条隧道的本地端口。别的回环端口是用户这台电脑上的服务（比如本机的 Jupyter、管理后台），不算，照常确认。
- **授权的范围**：两种"总是允许"都按页面实际 URL 的 host（小写、去掉尾点）记；回环地址的再加端口，如 `127.0.0.1:8888`，因为每个端口是本机的一个服务。一个 host 的授权不覆盖别的 host。
- **截图前后再看一次**：授权看的是当时页面所在的地方。页面之后自己跳走了（比如隧道上的页面重定向到用户登录着的网站或本机的别的服务），截图前、以及截完之后各看一次：页面的授权范围或者上面两项情形和授权时不同，而且新的地方本身也不是 `auto`、也没有授权（本会话或所有会话的）时，返回 `policy_denied`，截下来的图丢掉不写。结果里的 `url` 是截完之后页面的 URL，去掉 userinfo；含通道 A 的 token 时再去掉 query 和 fragment，还含就整个留空。
- 页面还在加载时，等它加载完再开始算 `delayMs`，最多等 15 秒，之后按当时的样子截。加载失败（右栏显示的是失败提示）返回 `load_failed`。
- `out` 必须是绝对路径、以 `.png` 结尾，所在目录必须已经存在，否则 `invalid_params` / `not_found`；`out` 是目录时 `invalid_params`；文件已存在时覆盖：先写进同目录的临时文件（`0600`），再改名替换，`out` 是符号链接时替换的是链接本身。服务器不支持 SFTP 的 `posix-rename` 扩展时只能先删旧文件再改名，这一步失败会丢掉旧文件；SSH 已断时临时文件只能尽力清理。默认目录 `~/.phroura/shots/` 不存在时由终端创建，文件名里的时间是终端的本地时间。
- v1 只截可见视口（`WebView.CapturePage`）。整页截图、指定视口尺寸留给 v2。
- 页面不在可见的标签里（标签在后台、右栏收起、会话不可见）时照样截图，不切换标签、不展开右栏：终端把它临时挂在不透明的界面元素下面，按右栏的尺寸排版，截完拆掉（S2，`spikes/02-background-web`）。窗口被别的窗口挡住不影响截图；窗口最小化时截不出图，CapturePage 等满 5 秒后返回 `not_ready`（2026-11-03 在 Windows 上实测）。
- `scale` 是 PNG 的宽度除以视口的 DIP 宽度；`width`、`height` 是 PNG 的设备像素尺寸。
- 窗口一次只挂一个页面截图：别的截图正在截时最多等 10 秒，等不到返回 `not_ready`。CapturePage 在 5 秒内没有结果时返回 `not_ready`。写文件最多 10 秒，超时返回 `transfer_failed`。CLI 的超时按这些上限之和再加 `delayMs` 和 `wait` 算，终端为一次调用做的事在调用结束前停下。
- 级别：截取的预览是"本会话打开的"，或者页面是"经隧道加载的服务器页面"时为 `auto`（见上面两条）；否则为 `confirm`，因为页面可能含有用户的私人内容。
- 图片通过 SFTP 写入：先写临时文件，再 rename 到目标路径。

---

#### `file.open`

在右栏打开文件；路径是目录时，打开文件浏览器并定位到该目录。

```jsonc
// params
{"path": "/home/u/proj/src/app.ts", "line": 42, "column": 7}  // line、column 可选
// result
{}
```

- helper 发送前先 `stat`，文件不存在时在本地直接报 `not_found`，不发请求。

---

#### `diff.open`

在右栏打开 git 变更视图。终端通过通道 B 的 `git.changes` / `git.fileVersions` 取数据。

```jsonc
// params
{
  "repo": "/home/u/proj",   // 必填。helper 用 `git rev-parse --show-toplevel` 从 cwd 解析
  "path": "src/app.ts",     // 可选，相对 repo；省略 = 全部变更
  "base": "HEAD",           // 可选，默认 HEAD
  "staged": false,          // 可选，true = 定位到已暂存的改动，见下
  "commit": "a1b2c3d",      // 可选，看这一个提交改了什么（相对它的第一个父提交）
  "head": "feat"            // 可选，比较 base 到 head 两个提交，不看工作区
}
// result
{"files": 5}                // 变更文件数
```

- `commit`、`head` 的写法规则同 `base`（§6.8），不存在 → `not_found`（ADR-0031）。`commit` 和 `base`、`head`、`staged` 互斥；`head` 要同时给 `base`，和 `staged` 互斥；违反时 `invalid_params`。
- 带 `commit` 或 `head` 时终端取数据用 `git.changes` 的 `head`，仍是只读的显示：级别不变，不切标签、不动焦点（§5.6）。
- `staged: true` 让终端选中"已暂存"那一组里的文件（给了 `path` 时是它在那一组的那一条），不再是一个只看暂存区的视图（ADR-0031）：基准是 HEAD 时 Git 标签按暂存区分组（§6.8 的 `split`），用户在同一个列表里看得到未暂存的。基准不是 HEAD 时没有分组，`staged` 不起作用。

---

#### `tunnel.open` / `tunnel.list` / `tunnel.close`

```jsonc
// tunnel.open params
{"remotePort": 8000, "remoteHost": "localhost", "localPort": 8000, "wait": 0}  // remoteHost 默认 localhost，localPort 可选
// tunnel.open result
{"id": "tn_2", "remoteHost": "localhost", "remotePort": 8000, "localPort": 8000, "created": true, "warnings": []}

// tunnel.list params
{}
// tunnel.list result
{"tunnels": [{
  "id": "tn_2", "remoteHost": "localhost", "remotePort": 8000, "localPort": 8000,
  "createdBy": "agent",     // "agent" | "user"
  "session": "ph-web-1",    // 创建它的会话；用户建的为 null
  "connections": 2          // 当前活跃连接数
}]}

// tunnel.close params（二选一）
{"id": "tn_2"}
{"remotePort": 8000}
// tunnel.close result：关掉的隧道
{"id": "tn_2"}
```

- `tunnel.open`：`remoteHost` 是回环地址时为 `auto`，否则 `confirm`（`grantKey` 为规范化后的 `remoteHost`）。
- `remoteHost` 是字面 IP 或主机名（ASCII 字母、数字、连字符组成的标签，不查询 DNS），ASCII 小写并去掉一个尾点；`0.0.0.0`、`::` 按 `127.0.0.1`、`::1` 连接。默认 `localhost`：和 `preview.open`、隧道面板用同一条隧道，服务器在 `127.0.0.1` 和 `::1` 之间换了监听地址也能跟上。结果里的 `remoteHost` 是规范化后的写法。
- 同一个"规范化 host + 远端端口"已有隧道时直接复用（`created: false`），不论是谁建的；`localPort` 和已有隧道的本地端口不同时加 warning。新建时本地端口优先用 `localPort`（没给就用远端端口号），被占用就换随机端口并加 warning，和 `preview.open` 一样。
- 建立前先试连一次远端端口，连不上返回 `port_not_listening`。
- `tunnel.list` 列出这条连接上的全部隧道，包括用户建的。
- `tunnel.close` 按 `remotePort` 关闭时，匹配到多条（比如 `localhost:8000` 和 `10.0.3.12:8000`）返回 `ambiguous`，`data.ids` 是候选的 ID；改用 `id`。没有匹配返回 `not_found`。"本会话 agent 建的"指隧道由 agent 建立、记下的会话就是这次调用解析到的已验证会话；记下的会话跟着改名走，会话消失后隧道不再属于任何会话，之后同名的新会话也不算。其余情形默认 `confirm`，不提供两种"总是允许"（没有 `grantKey`）。
- **生命周期**：agent 建的隧道在远端端口停止监听（通道 B `ports.changed`）**10 分钟**后自动关闭，时长可配置。
- **重连**：SSH 重连期间保留本地监听和隧道 ID，所以 WebView 里的 URL 重连后仍然有效。断线期间进来的连接直接关闭。

---

#### `secret.request`

弹出隐私输入框，让用户填写一个或多个值。值写入服务器 `/dev/shm`，**结果中永远不包含值**。

```jsonc
// params
{
  "names": ["OPENAI_API_KEY"],          // 必填，1–10 个，每个匹配 ^[A-Z_][A-Z0-9_]{0,63}$
  "why": "调用 embedding 接口跑测试",   // 必填，≤500 字符，按纯文本展示给用户
  "multiline": false,                   // 可选，证书、私钥类用多行输入
  "scope": "session",                   // 可选，"session"（默认，存在该 tmux 会话名下）| "global"
  "ttl": 86400,                         // 可选，60–604800，默认 86400
  "file": "/home/u/proj/.env",          // 可选，服务器上的绝对路径：值合并写进这个 dotenv 文件（ADR-0132），和 scope、ttl、multiline 互斥
  "wait": 60                            // 可选（§5.4）
}

// result（完成时）
{
  "requestId": "rq_7",
  "secrets": [{
    "name": "OPENAI_API_KEY",
    "scope": "ph-web-1",
    "path": "/dev/shm/phroura-1000/secrets/ph-web-1/OPENAI_API_KEY",
    "expiresAt": "2026-11-01T20:30:00Z"
  }],
  "usage": "phroura secret run OPENAI_API_KEY -- <command>"
}
```

写进文件（`file`，ADR-0132）时：

```jsonc
// params
{"names": ["S3_USER", "S3_ACCESS_KEY", "S3_SECRET_KEY"], "why": "部署脚本从这个文件读对象存储的凭据", "file": "/home/u/proj/.deploy/s3.env", "wait": 60}

// result（完成时）
{
  "requestId": "rq_8",
  "file": "/home/u/proj/.deploy/s3.env",
  "secrets": [
    {"name": "S3_USER", "path": "/home/u/proj/.deploy/s3.env", "kept": true},
    {"name": "S3_ACCESS_KEY", "path": "/home/u/proj/.deploy/s3.env"},
    {"name": "S3_SECRET_KEY", "path": "/home/u/proj/.deploy/s3.env"}
  ],
  "usage": "values are in /home/u/proj/.deploy/s3.env (mode 600); do not cat, echo, or print the file"
}
```

- `file`：绝对路径，`path.Clean` 不改变它，不是 `/`，最多 4096 字节，合法 UTF-8，不含控制字符。和 `scope`、`ttl`、`multiline` 同时给返回 `invalid_params`。
- 结果的 `file` 是写入的路径；`secrets` 每项的 `path` 都是它，没有 `scope`、`expiresAt`；用户选了沿用、没有改写的名字带 `kept: true`。

终端行为：

1. 表单显示：醒目的"**agent 发起的请求**"标识、origin（会话名、agent 类型、目录）、每个 name、`why`（纯文本，不渲染 markdown 和链接）。用户可以修改 scope 和 TTL，输入框掩码显示。
2. agent 不能预填值。
3. 同名 secret 已存在且未过期时，表单提供"沿用已有值"和"更新"两个选项。
4. 用户提交后，通过通道 B 的 `secret.store` 写入（§6.10）。通道 B 不可用时返回 `not_ready`。
5. 用户关闭表单 → `cancelled`。
6. 有 `file` 时（ADR-0132）：表单不提供作用范围和有效期，改为显示写入的完整路径，注明权限 600、不会过期；解析不到会话也能保存。表单出现后用通道 B 的 `secret.envInspect` 看文件（§6.10）：已有非空值的名字同第 3 条提供"沿用"和"更新"；文件被 git 跟踪、或在仓库里却没被忽略时警告值可能随提交进仓库；目标不是普通文件或超过上限时说明原因，不能保存。用户提交后经 `secret.envWrite` 一次写完整份文件，值不能含换行和回车。沿用的名字已经不在文件里时不写，重新看一次文件，表单留着。

---

#### `file.pick`

请用户从本机选文件，上传到服务器后返回路径。

```jsonc
// params
{
  "why": "需要设计稿来还原页面",         // 必填，≤500 字符
  "multiple": false,                     // 可选
  "accept": [".png", ".jpg", ".pdf"],    // 可选，扩展名列表
  "dest": "/home/u/proj/assets",         // 可选，绝对路径目录；默认 ~/.phroura/uploads/<YYYYMMDD>/
  "wait": 60
}

// result
{
  "requestId": "rq_8",
  "files": [{"name": "design.png", "path": "/home/u/proj/assets/design.png", "size": 482133}]
}
```

- 终端先显示卡片（含 `why` 和"选择文件"按钮），**用户点按钮后**才弹系统文件对话框；不自动弹出模态对话框，以免抢焦点。
- 文件名冲突时追加 `-1`、`-2`……；单次总大小超过 200 MB 时需要额外确认。
- 参数：`why` 1–500 字符；`accept` 最多 20 项，每项是点加 1–16 个 ASCII 字母、数字、`_`、`+`、`-`（如 `.png`），只用来设对话框的文件类型，终端不强制；`dest` 是绝对路径（helper 把相对路径按工作目录解析）。
- `dest` 必须是已经存在的目录，helper 发送前先检查，终端上传前再查一次，不存在返回 `not_found`；终端不替 agent 建目录。默认目录不存在时由终端创建，日期取终端本机的日期。
- 文件逐个上传，以独占方式新建目标文件（已存在就换下一个后缀），不覆盖服务器上已有的文件。上传期间卡片留着显示进度，用户可以取消；上传失败时卡片显示原因、删掉这次已经传上去的文件，用户可以重新选择。全部传完才算用户完成了请求；请求在上传期间被取消或过期时，同样删掉已经传上去的文件。
- `files` 按用户选择的顺序排列，`name` 是服务器上的文件名（可能带了后缀），`size` 是字节数。

---

#### `file.download`

把服务器上的文件下载到本机下载目录。

```jsonc
// params
{"path": "/home/u/proj/dist/report.pdf", "open": false, "wait": 0}
// result
{"localPath": "C:\\Users\\me\\Downloads\\report.pdf", "size": 12345}
```

- 级别 `confirm`，不能改为 `auto`（§5.3 的下限）。
- `open: false` 时可以"本会话总是允许"或"所有会话总是允许"，`grantKey` 是远端文件所在的目录（`path.Dir(path)`）。授权只覆盖同一目录下的文件，不含子目录。
- `open: true` 时，卡片要写明"下载后用本地程序打开"，**每次都需要确认**，不提供授权记忆。
- **可执行类扩展名**：
  - **永远不自动打开**：只保存，并在结果中加 `"warnings": ["executable files are never opened automatically"]`。
  - **每次都需要确认**：不论 `open` 的值，都不提供授权记忆，已有的目录授权也不覆盖它们。
  - 黑名单至少包含 `.exe .com .bat .cmd .ps1 .psm1 .vbs .vbe .js .jse .wsf .wsh .msi .msp .scr .hta .lnk .url .reg .cpl .jar .appx .msix .appinstaller`。
- **网络来源标记**：保存后给文件写上网络来源标记（NTFS 的 `Zone.Identifier` 数据流，`ZoneId=3`），这样用户以后双击打开时，Windows 会照常给出 SmartScreen 等提示。经 SFTP 下载的文件默认没有这个标记。写不上（比如目标不是 NTFS）时不报错。
- v1 不支持下载目录（`unsupported`）。

---

#### `request.wait` / `request.cancel`

```jsonc
// request.wait params
{"requestId": "rq_7", "timeout": 60}   // requestId 可选：省略 = 来源匹配（规则见下文）的最近一个未完成的请求；timeout 0–600，默认 60
// request.wait result：与原方法完成时的结果完全相同；超时仍未完成时返回
{"pending": true, "requestId": "rq_7"}

// request.cancel params（requestId 可选，省略的规则同 request.wait）
{"requestId": "rq_7"}
// request.cancel result
{}
```

- requestId 不存在或结果已过保留期 → `not_found`。显式指定 ID 或省略 ID 时，来源匹配规则相同：调用者与请求的原始来源 key 相同（不看会话解析，依次取完整的 tmux socket + pane、tab、agent 的 pid + cwd、origin 的 pid + cwd），或者调用者当前解析到的已验证会话与请求所属的已验证会话相同且都非空；会话改名时迁移请求归属，原始来源 key 不变。不匹配时同样返回 `not_found`，不透露请求是否存在；这是防止跨来源误用的隔离规则，不是认证：origin 本身由客户端自报。
- 请求被取消、拒绝、过期时，`request.wait` 返回对应的错误。
- `request.wait` 的完成结果与原方法完全相同，不加 method 字段。CLI 按结果字段选择输出格式（如有 previewId 就按 preview 输出），无法识别时原样输出 JSON。
- `request.cancel` 对已完成的请求不改变结果，返回 `{}`；请求已开始执行时同样不再取消，避免把已发生的副作用报告为取消。

---

#### `clipboard.write`

把一段文本放到终端的复制卡片上，用户点"复制"才写入本机剪贴板。用于替代在 agent 的 Bash 工具里无法生效的 OSC 52；不经用户的点击，agent 改不了剪贴板，因为服务器上的 agent 可能被注入，悄悄换掉用户接下来要粘贴的内容。

```jsonc
// params
{"text": "postgres://…", "label": "数据库连接串", "wait": 0}  // text ≤256 KiB；label 可选，卡片上展示
// result：用户点了"复制"、已经写入
{}
```

- `input` 级，走 §5.4 的生命周期：`wait` 默认 `0`，终端立即返回待处理结果，卡片留到用户处理或 30 分钟后过期。用户点"复制"后写入剪贴板，结果为 `{}`；点"忽略"返回 `denied`。设置里只能把它禁用，不能改成不经用户。
- 卡片显示 origin、label、字符数和正文，让用户看清要复制的是什么：正文保留每一行和缩进，长行折行而不截断行尾，看不见的字符（双向控制符、零宽字符、控制字符、开头的 BOM）显示成码位并按全文提示个数，以换行结尾时写明末尾有几个换行；默认显示前 6 行、最多 240 个字符，截掉了就可以展开看前 4000 个字符，再往后写明还有多少字符没显示（DESIGN §9.5）。“复制”写入的是完整的原文。正文不进活动流、日志和系统通知：卡片关闭后活动流里只留 label、字符数和结果；会话不可见时的待处理通知（DESIGN §9.6）正文写 label，没有 label 时写"供你复制的文本"。
- 写入失败（别的程序一直占着剪贴板）时卡片留着，写明原因，用户可以再点一次；请求不因此结束。写入成功后卡片关闭，显示一条提示："已复制“<label>”（N 个字符）"，没有 label 时只写字符数。
- 参数：`text` 是非空的合法 UTF-8，按 UTF-8 编码不超过 256 KiB（262144 字节）；`label` 可选，不超过 100 字符；`wait` 为 0–600。超出返回 `invalid_params`。`text` 包含通道 A 的 token（忽略大小写）时也返回 `invalid_params`，错误不回显正文，也不出卡片。N 按 Unicode 字符计。
- 限流：没有单独的限额。每张卡片都要用户动手，同一会话同时最多 1 个待处理请求（§5.3），第二个返回 `busy`。

---

#### `notify`

```jsonc
// params
{"body": "测试全部通过", "title": "ph-web-1", "level": "success"}  // level: info | success | warning | error，默认 info；body ≤1000 字符
// result
{"shown": "system"}   // "system" | "inapp" | "suppressed"
```

- 终端窗口在前台、且该会话是焦点组显示的成员（ADR-0015，只有一个组时就是显示中的标签）→ 应用内提示；否则 → Windows 系统通知。别的组里显示着也发系统通知：宁可多发，不漏。
- 同一会话 5 秒内的多条通知合并显示。
- 参数：`body` 必填，1–1000 字符；`title` 可选，不超过 100 字符；都不能是空白。`shown` 是终端实际的去向：`inapp`、`system`；`suppressed` 表示终端决定不显示，目前没有这种情形，留给以后的勿扰设置，CLI 照样按成功处理。
- 解析不到会话的通知照样显示，系统通知的标题是"Phroura"。

---

#### `session.status`

上报会话状态，驱动左栏会话行的状态标记（DESIGN §9.2）。主要由 hook 调用（附录 B）；agy 的可选状态栏也调用它（§7.5），与 hook 同等对待：改状态、等批准发通知、算作“有人告知”。Claude 的状态栏只报模型设置和用量，不改状态。

```jsonc
// params
{
  "state": "waiting",           // "running" | "waiting" | "idle" | "ended" | "error"
  "message": "需要确认：执行 rm -rf dist",   // 可选，≤200 字符
  "agent": {                    // 可选，hook 会填写
    "kind": "claude",
    "sessionId": "8f3c2a…",
    "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a….jsonl",
    "cwd": "/home/u/proj"
  }
}
// result
{}
```

- `turnEnd`：可选布尔，只能和 `"idle"` 同用（否则 `invalid_params`），表示 agent 刚跑完一轮（附录 B 里 Claude Code 的 `Stop`、Codex 的 `agent-turn-complete`）。例：`{"state": "idle", "turnEnd": true}`。这时 `message` 是这一轮回复的开头（hook 截到 200 字符），终端只拿它写系统通知的正文，取前几句（DESIGN §9.6），不显示在会话行上。
- `background`：可选对象，只能和带 `turnEnd` 的 `idle` 同用（否则 `invalid_params`）：这一轮结束时 agent 留在后台还在跑的东西各有几个（ADR-0044）。`subagents`、`workflows`、`other` 三个可选的整数，各 0–999，超出范围是 `invalid_params`（hook 把更大的数截到 999）；都是 0 时 hook 不带这个字段。例：`{"state": "idle", "turnEnd": true, "background": {"subagents": 2, "workflows": 1}}`。Claude 和 agy 的 `Stop` 给（附录 B）；agy 的 `fullyIdle` 为 false 时只给 `other: 1`，为 true 时不带 `background`。终端为会话记下最近一条带 `turnEnd` 的 `idle` 里的值，不带就是没有；之后不带 `turnEnd` 的 `idle`（包括自述的）不动它，会话的状态不再是 `idle` 时清掉。它只用来在左栏空闲的会话行上写“后台 N”（N 是三个数的和，DESIGN §9.2）：不改状态，不发通知，不标“有更新”。新增可选字段，不升协议版本。
- `end`：可选字符串，只能和带 `turnEnd` 的 `idle` 同用（否则 `invalid_params`），说这一轮不是以回复结束的，hook 这时不带 `message`：`interrupted` 是用户取消的，`error` 是出错、撞到上限之类停下的，`parked` 是 agent 自己停下来、等它留在后台的东西把它叫醒接着做（agy 的 swarm 协调者以 `swarm_wait` 结束一轮，ADR-0127），别的取值是 `invalid_params`。目前只有 agy 的 `Stop` 给（见下面 agy 的映射，ADR-0118、ADR-0122、ADR-0127）。终端照常把它当作回合结束（记下 `background`、算进 5 秒内的合并），`interrupted` 和 `error` 还标“有更新”。`interrupted` 不发回合结束的系统通知：是用户自己停的。`error` 照发，正文写“没有回复就停下了”：拿上一轮的回复或“已回复”去写都不对。`parked` 既不发通知也不标“有更新”：它没有回复，也没做完，swarm 每来一条留言协调者就醒一次、停一次。例：`{"state": "idle", "turnEnd": true, "end": "interrupted"}`。新增可选字段，不升协议版本。
- 终端更新该会话的状态标记；`waiting` 时，如果用户没看着该会话（§5.2），额外发系统通知（可配置）。带 `turnEnd` 的 `idle` 同样发（单独可配置，子会话不发，`end` 为 `interrupted` 的不发）；上一条 `turnEnd` 之后一直是 `idle`、又在 5 秒内来的算同一回合，不再发。会话不在前台时，带 `turnEnd` 的 `idle`、或者从 `running` 变成的 `idle`，标出"有更新"（DESIGN §9.2）；终端不按 `agent.kind` 区别对待。终端为每个会话记下报过 `agent.transcriptPath` 的 agent 进程（hello 的 `origin.agent` 的 kind 和 pid）；这些进程之后发来的 `idle`，不带 `transcriptPath`、`agent.sessionId` 又和记下的不同的，整条忽略：hook 都带记录路径，这种状态只会来自 agent 的内部线程（Codex 生成标题的线程也触发 notify，附录 B）。只忽略 `idle`，`running`、`waiting`、`ended` 都照常处理；别的进程、没有 `origin.agent` 的状态也照常处理，所以 agent 没报 `ended` 就退出、同一会话里又起了别的 agent，或者会话的另一个窗格里有别的 agent 时，它们的状态不受影响。
- 记录 `agent.sessionId` 与 tmux 会话的对应关系，供左栏会话行的标题和"恢复"使用；`ended` 时清除。用来恢复之前按 §6.7 的规则校验。
- `agent.model`：可选，agent 这段对话开始时用的模型 ID，目前只有 Claude 的 `SessionStart`（`source` 为 `startup`）给（附录 B）。1–128 字节，合法 UTF-8，不含控制字符，否则 `invalid_params`；hook 读到不合格的值就省略这个字段。例：`{"state": "idle", "agent": {"kind": "claude", "sessionId": "8f3c2a", "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "model": "claude-opus-5-5"}}`。终端只拿它给这条记录的 Chat 打底（§6.13 的"新记录开头的模型设置"），和其它字段一样是不可信文本。新增可选字段，不升协议版本。
- **自述状态**（ADR-0034）：终端还经通道 B 拿到 agent 的自述状态（适配器读内部文件、serve 读屏得出，或者 Codex、pi 的 hook 落在服务器上的最后一条）：快照里会话当前窗口当前窗格的 `agent`（§6.5），和 `chat.prompt` 结果里的 `agent`（§6.14）。它和 hook（含 agy 的状态栏）报的状态合成一份，后到的为准：
  - 一次观察的时刻，`chat.prompt` 取终端发出请求的时刻，快照取事件到达的时刻。会话已有一条比这个时刻新的 hook 状态时，这次观察不用：hook 到终端要 250–440 ms（S11），观察可能是它之前读的。
  - 自述没有 `state`、但有 `sessionId`、`transcriptPath` 时，只更新已有条目的会话、记录和进程，不改状态、来源和时间，不新建条目，也不算有人告知过状态。
  - 否则观察到的 `state` 成为会话的状态，种类、对话 ID、记录路径跟着更新。状态没变时保留原来的 `message`，变了就清掉。hook 报的 `error` 不被自述的 `idle` 改掉：出错之后 agent 本来就是空闲的。
  - 自述状态只改状态标记，**不标"有更新"、不算回合结束**；对有等待类 hook 的 agent（Claude、Codex、pi）也**不发系统通知**，这些仍只由 hook 触发，自述先到、hook 后到时照常通知（`waiting` 的通知看的是上一条状态是不是已通知过的 `waiting`）。没有等待类 hook 的 agent（`SelfWaitingNotify`，agy 在未启用状态栏包装时只有读屏知道 `waiting`）例外：已知会话（不是首次连接收到的第一份快照）由同一类 agent 的自述从别的状态转移到 `waiting` 时，同样按设置和可见性发一次"等待你处理"的系统通知，并记为已通知，随后若状态栏又报同一次 `waiting` 不重复发（ADR-0090 §4）。
  - 有状态的自述带 `transcriptPath` 时和 hook 一样提供 Chat 的入口，所以重启终端、SSH 重连之后不用等下一个 hook；没有状态的自述仍只更新已有条目。
  - 有状态、不带 `sessionId` 和 `transcriptPath` 的自述，对声明了 `ChatBeforeRecord` 的 agent（agy、OpenCode）表示对话还没开始：它的对话从第一条消息开始，之前没有记录（ADR-0062、ADR-0076）。这个 agent 进程（kind 和 pid）没报过记录时，终端提供一个还没有记录的 Chat，不订阅，可以发第一条；之后 hook 或快照报出的记录由同一个 Chat 接着读。同一个进程报过记录之后，读不到会话不算回到没有对话：Chat 留在原来的记录上，读不到本身也不收回发送的授权（授权照这一节别的规则：CLI 的状态、重连之后，要这条记录由 hook 或自述再报一次）；换了进程才算。OpenCode 例外：它的"有状态、没有会话"是插件明确答的首页（§6.5），同一个进程报过会话之后也算回到没有对话，开着的 Chat 换成还没有记录的 Chat（ADR-0076）。还没有记录时没有记录可绑，发送的授权绑在报出状态的这个进程上，不是它的自述带来的状态（比如 CLI 报的、不带路径的 hook）会解开它，等下一次自述。没有状态的自述照旧不提供入口。
  - Codex 也声明 `ChatBeforeRecord`，但它没有自述状态（声明 `HookState`），判定不同：快照里窗格认出了 Codex 进程（kind 和 pid），这个进程没报过记录（它的 hook 没报过带路径的状态，快照里它的落盘也没给过路径），就表示对话还没开始（ADR-0082）。入口、接着读记录、换进程的规则同上。还没有记录时 Codex 的发送不等状态，只靠 serve 的检查放行（§6.15：前台是 Codex、输入框是空的，`ChatComposer`）；终端不知道它的配置目录，不查 hook 的安装。从终端的历史列表恢复出的会话，里面第一个 Codex 进程报出记录之前，Chat 读被恢复的那份记录，不显示空会话。
  - 自述状态和 hook 一样可以授权 Chat 的发送和中断，并且不再要求这个配置目录的 hook 是装好的最新版：那个要求是为了保证提示框一来就知道，自述已经保证了。`phroura status` 报的状态仍然不行。
  - 判断同一条记录的不同路径写法时，先确认 kind 相同；两边都取得到记录身份段就比身份段（Claude、Codex、pi 是文件名，agy 是 `brain/<id>`），否则比整条路径，不能只比 agy 共用的文件基名。
  - 自述说的是当前窗格的 agent 进程；快照里这个 agent 没有了，状态按原来的规则在宽限后清掉。
  - Codex、pi 快照里的状态来自它们 hook 的落盘（§6.5，ADR-0069），同样按这一节的规则合并。它不会比终端从 hook 收到的新，用处在终端重启、重连之后和手机上。
- Chat 只用当前 SSH 连接收到的、hook（含与 hook 同等对待的 agy 状态栏）为当前 `transcriptPath` 报出的状态，或上面的自述状态，授权发送和中断。无路径的 `idle` 只有在种类、进程和 `sessionId` 都与上一条已绑定记录的 `idle` 一致时才保留授权。恢复或重连 Chat 时，Codex 的标题线程通知可能先于主会话的 hook 到达，不能凭它开启发送。无路径的 `waiting` 仍会阻止发送。

agy 的 hook 事件映射如下（只订阅这两个；载荷和子 agent 的过滤见 §7.5）：

| 事件 | state | 说明 |
|---|---|---|
| `PreInvocation` | `running` | 每次模型调用前都有；重复的由终端按“状态没变”略过 |
| `Stop` | `idle`，带 `turnEnd: true` | `fullyIdle` 为 false 也算回合结束，并给 `background: {"other": 1}`；为 true 时不带 `background`，终端照规则清掉。排队消息紧接着开始下一回合也照常报，不消抖。载荷不带回复，`message` 取记录末尾这一轮的回复（规则见 §7.5 的 `phroura hook agy`）；没有就不带，终端的通知写“已回复”。`terminationReason` 是 agy 文档列出的、不以回复结束的几种时改给 `end`，不带 `message`：`USER_CANCELED` 给 `interrupted`，不读记录，终端不发通知；`ERROR`、`MAX_INVOCATIONS`、`MAX_FORCED_INVOCATIONS`、`MAX_TOKEN_BUDGET_EXCEEDED`、`TERMINAL_CUSTOM_HOOK` 给 `error`，终端的通知写“没有回复就停下了”，记录只用来认下面的 `parked`；`NO_TOOL_CALL`（正常结束）、别的值和没有这个字段的照上面读记录。除了取消，记录里这一轮停在 `swarm_wait` 上（规则见 §7.5）都给 `parked`，不带 `message`，终端不通知（ADR-0127）；agy 1.5.18 这样停下的 `Stop` 报的是 `TERMINAL_CUSTOM_HOOK`（ADR-0128） |

agy 的 `Stop` 在后台还有任务时的 params 示例（沿用现有类型，不另加方法）：

```jsonc
// params
{"state": "idle", "turnEnd": true, "background": {"other": 1}}
// result
{}
```

agy 的状态栏映射如下；`idle` 不带 `turnEnd`，回合结束仍由 `Stop` 报。`conversation_id` 为空或状态不认识时不报。

| `agent_state` | `tool_confirmation_pending` | state |
|---|---|---|
| `idle` | | `idle` |
| `working`、`tool_use` | 否 | `running` |
| `tool_use` | 是 | `waiting` |
| 其余 | | 不报 |

提问时 pending 为空，状态栏不能认出 `question`，由读屏补。状态栏上报与 hook 一样按后到的为准；两个状态栏进程前后脚到达造成的短暂乱序不另处理，下一条 hook 或自述会纠正。

- origin 解析不到会话时静默忽略，仍返回成功。终端还不认识会话时例外：刚连上、或者 serve 重新启动后，通道 B 的第一份 tmux 快照到达之前，解析不到不说明会话不存在，回 `not_ready`。helper 的去重缓存只在成功后写（§7.5），这样终端丢掉的报告不会被当成报过，下一次照报。`agent.model`、`agent.context` 同样如此。

---

#### `agent.model`

由 `phroura statusline` 调用（§7.5，ADR-0037），报告 agent 此刻的模型设置：Claude Code 交给状态栏命令的输入是它自己算好的值，新对话在第一条消息之前也有。agy 的 `phroura statusline agy` 只报 `window`（ADR-0090 第 4 条）。

```jsonc
// params
{
  "agent": {
    "kind": "claude",
    "sessionId": "8f3c2a",
    "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"
  },
  "model": {"id": "claude-opus-5-5", "name": "Opus 5.5", "effort": "high", "window": 1000000, "speed": "standard"}
}
// result
{}
```

- `agent.kind` 必须是已知的 agent kind（不能是 `other`），`transcriptPath` 必填、是绝对路径，`sessionId` 可选；三者的长度和字符同 `session.status` 的 `agent`。`model` 按 §6.13"模型设置的格式"，至少有一个字段；状态栏的输入里没有 ultracode，helper 不给 `ultracode`。`window` 是状态栏的 `context_window.context_window_size`（ADR-0038）。`speed` 是状态栏的 `fast_mode`：`true` 为 `fast`，`false` 为 `standard`（ADR-0103）。不合格回 `invalid_params`。
- 终端按 origin 解析会话（同 `session.status`，解析不到时静默忽略，仍返回成功），为每个会话记下最近一次的 `transcriptPath` 和 `model`，替换之前的。会话的 Chat 正在读这条记录（路径相同，或 agent 相同且记录身份段相同；Claude、Codex、pi 的身份段是文件名，agy 是 `brain/<id>`，两边都取得到时比身份段，否则比整条路径）时按字段合并进当前值；Chat 之后换到这条记录、或重建时也合并（§6.13"状态栏的模型设置"）。
- 它只改 Chat 显示的模型设置：不改会话状态，不发通知，不标"有更新"，不提供 Chat 的入口，不授权发送。和其它字段一样是不可信文本。
- hello 的 `origin.via` 为 `"hook"`。新增方法，不升协议版本。

#### `agent.context`

由 `phroura context` 调用（§7.5，ADR-0038），报告 Claude 自己算出的上下文窗口和自动压缩阈值。Phroura 插件的模块（§7.6）在 Claude 进程里向 `$.session.usage({breakdown: 'summary'})` 要来这些值：阈值取决于设置、环境变量、服务端下发的配置和实验开关，在外面算不出来。用量不走这里，Chat 从记录里读（§6.13 的 `context`）。

```jsonc
// params
{
  "agent": {"kind": "claude", "sessionId": "8f3c2a"},
  "context": {"window": 1000000, "compactWindow": 400000, "autoCompact": true, "threshold": 367000,
              "categories": [{"name": "System prompt", "tokens": 3100, "kind": "used"}, {"name": "System tools", "tokens": 14200, "kind": "used"}, {"name": "Memory files", "tokens": 9800, "kind": "used"}, {"name": "Messages", "tokens": 138500, "kind": "used"}, {"name": "Free space", "tokens": 201400, "kind": "free"}, {"name": "Autocompact buffer", "tokens": 33000, "kind": "buffer"}]}
}
// result
{}
```

- `agent.kind` 目前只能是 `claude`；`sessionId` 必填，长度和字符同 `session.status` 的 `agent`。没有 `transcriptPath`：模块拿不到路径，Claude 的记录文件名就是会话 ID。
- `context.window`：模型的完整窗口（`$.session.usage()` 的 `context.window`，和状态栏的 `context_window_size` 是同一个数）。`compactWindow`：压缩窗口（breakdown 的 `rawMaxTokens`），等于模型窗口，或设置、环境变量等给的更小的值。`autoCompact`：自动压缩开没开（`isAutoCompactEnabled`）。`threshold`：用量到多少时自动压缩（`autoCompactThreshold`）。
- `window`、`compactWindow`、`autoCompact` 必填；`autoCompact` 为 `true` 时 `threshold` 必填，为 `false` 时必须省略。三个数都是 1–100000000 的整数，写法同 §6.13 的"模型设置的格式"。彼此的大小不校验：算法是 Claude 的，会变。不合格回 `invalid_params`。
- `categories`：可选，上下文的构成（breakdown 的 `categories`），给会话数据标签的圆环（ADR-0101，DESIGN §9.11.10）。模块每项只取 `name`、`tokens`、`kind`，按 Claude 给的顺序。`name` 是 Claude 的原文（如 `System prompt`、`Messages`、`Free space`），1–64 字节，按不可信文本显示，终端认得的名字换成 locales 里的说法；`tokens` 是 0–100000000 的整数；`kind` 是 `used`、`free`、`buffer`、`deferred` 之一，终端按 `kind` 分，不按名字。`kind` 认不得的项丢掉；多于 24 项、某项格式不对时整个 `categories` 丢掉，其余照收，不回 `invalid_params`：名字和分类是 Claude 的，会变，不能让它拖垮上面的窗口和刻度。
- 终端按 origin 解析会话（同 `session.status`，解析不到时静默忽略，仍返回成功），为每个会话记下最近一次报告，替换之前的；会话改名时跟着改，会话没了就删，同 `agent.model` 记下的值。会话的 Chat 正在读的记录是 Claude 的、文件名去掉 `.jsonl` 等于 `sessionId` 时用它，Chat 换记录或重建时重新对照。`/clear`、`/resume` 换了会话 ID，模块随即重报（§7.6），所以不按 agent 进程沿用。
- 它只用来画圆环。Chat 的上下文圆环：窗口取这里的 `window`，没有时取模型设置的 `window`；刻度取 `threshold`；设置里选了按压缩窗口画时整圈是 `compactWindow`（ADR-0038）。会话数据标签的圆环另用 `categories`（ADR-0101）。不改会话状态，不发通知，不标"有更新"，不提供 Chat 的入口，不授权发送。
- hello 的 `origin.via` 为 `"hook"`。新增方法，不升协议版本。

#### `agent.spawn`

（ADR-0016）父 agent 在服务器上起子 agent，每个一个 tmux 会话，用户看得见它工作。这个方法只负责启动，批准并启动后就返回；等结果用 `phroura join`（§7.7），不走 §5.4。

```jsonc
// params
{
  "children": [{
    "kind": "codex",              // 必填
    "preset": "impl",             // 可选，默认 "default"
    "cwd": "/home/u/wt/auth",     // 必填
    "name": "auth",               // 可选，显示名，^[A-Za-z0-9._-]{1,32}$，省略时是 <kind>-<n>
    "resume": "8f3c2a…",          // 可选，续接这个 agent 会话；只查 §6.7 的 id 格式，不要求它在 sessions.list 里（exec 的会话不在）
    "prompt": "实现登录接口…",     // 必填
    // 以下只有委派（§7.8）才有
    "round": 2,                   // 委派的轮次，从 1 起；没有就是普通的子 agent，其余几个也不能有
    "prev": "sp_0f9e",            // round 大于 1 时必填：上一轮
    "msgKey": "9c1d…",            // 可选，send 的幂等键
    "writes": ["internal/auth/**"],          // 可选，可写范围
    "checks": ["go test ./internal/auth"]    // 可选，验收命令：由父 agent 自己的 CLI 运行，终端和 serve 从不执行
  }],
  "wait": 60                      // 可选，等用户的秒数（§5.4）
}
// result
{"children": [{"id": "sp_1a2b", "session": "ph-auth-1", "name": "auth", "mode": "exec",
               "presetFp": "3f2a…", "model": "gpt-6.1-sol", "effort": "high"}],   // 后三个：编译这一条时用的预设，没写的省略
 "wait": "background"}            // 调用方的等待方式（§7.8）
```

- `children` 1 到 8 条，总大小 ≤ 512 KiB（单条消息上限见 §4.1），超出返回 `invalid_params`。一张卡片列出全部，一次批准。逐条启动；某一条启动失败时，结果里这一条换成 `{"name": "auth", "error": {"reason": "…", "message": "…"}}`，其余照常，方法本身成功。
- `prompt` 的 UTF-8 编码 ≤ 120 KiB（`tui` 模式的 prompt 进 argv，系统对单个参数的上限是 131071 字节），超出返回 `invalid_params`（§4.3）。含通道 A 的 token 时返回 `invalid_params`，规则同 `clipboard.write`。
- `kind` 未登记、`cwd` 不是绝对路径（CLI 负责解析）、`name` 不合规则或和同一父会话的存活子 agent 重复、带 `resume` 而预设没有续接命令，都返回 `invalid_params`；这个 `kind` 下没有这个预设（包括停用的、对这个调用方藏起来的，消息都是 `spawn preset not found; run phroura presets`）、`cwd` 不存在返回 `not_found`；`tui` 模式下这个 agent 没有声明支持（`proto.AgentSpec.Spawn`）返回 `unsupported`；通道 B 断开返回 `not_ready`。
- 级别、硬上限见 §5.3。确认卡片显示：会话名（终端验证过的，不用 origin 自报的 cwd）、预设名、kind、模式、完整的最终命令行、预设带的系统提示词（字数和前几行，可展开）、`cwd` 所在的 worktree 和是否已有别的会话在用、prompt 的前几行（隐形字符显示码位、可展开，规则同 `clipboard.write`）。委派另显示每条的可写范围（`writes`，没有时写只读）和验收命令（`checks`，没有时不写，ADR-0077）：`writes` 也在 prompt 的末尾，但长的 prompt 展开后也看不到那里，`checks` 不在 prompt 里。
- 活动日志只记预设名、kind、`cwd`、prompt 的长度和哈希前缀，不记正文；委派另记名字、轮次和 `checks` 的条数，不记命令。
- **委派**（ADR-0027）：字段规则见 §7.8 和 §6.12。`prev` 的会话还在快照里时，它必须是调用方的子会话（`spawn.id` 是 `prev`、`spawn.parent` 是调用方、`spawn.name` 和这一条的 `name` 相同），否则 `invalid_params`；名字唯一性的检查不算它。批准之后终端经 `agent.launch` 的 `replace` 先关掉它再启动。它已经不在快照里时不用关，照常启动。卡片上这一条写明续接哪个委派、第几轮，以及会先关掉哪个会话。
- `presetFp` 是这个预设里影响命令行的字段（kind、模式、基底、model、effort、档位、权限、系统提示词、参数）的规范 JSON 的 sha256 前 16 位十六进制；`model`、`effort` 是预设里写的值。CLI 拿它们和上一轮的 `meta.json` 比，报告预设的变化。
- `wait` 是调用方作为协调者时的等待方式：按已验证会话在快照里的 `agent.kind` 查 `proto.Agents` 的这项能力（Claude Code、agy 是 `background`，ADR-0065），查不到 kind 或没有声明时是 `poll`。最坏是多花几个回合，不会一直阻塞。
- 会话名由终端生成：`ph-<cwd 末段>-<n>`，一批之内也不重复。左栏里父会话活着就归在它下面，父会话没了按自己的起始目录归进项目（ADR-0032）。
- 要确认的一批，手机代接在时同时转交给手机，先答的算（§5.8，ADR-0093）。
- agent 不参与布局：子会话进左栏并归在父会话下面。只有用户打开了"子 agent 自动分屏"（默认关，DESIGN §2.3，ADR-0017）时，终端才在父会话旁边开一个组，不移动键盘焦点和任何组选中的成员。

---

#### `agent.presets`

列出本机设置里、这个调用方看得到的启动预设（§5.3），不含命令。`level` 是生效的级别：预设没设时是方法的级别；按 `cwd` 在父会话的仓库内算，§5.3 的两条抬升（仓库外的 `cwd`、续接的下限）不在里面。预设按（`kind`、`name`）区分，同 key 的用户预设覆盖内置的。`description` 是用户写给 agent 看的调用说明，单行，最多 200 字。总开关关闭时返回 `policy_denied`（`data.cause` 为 `off`）。

```jsonc
// params
{}
// result
{"presets": [
  {"name": "default", "kind": "codex", "mode": "tui", "level": "confirm", "description": ""},
  {"name": "impl", "kind": "codex", "mode": "exec", "level": "auto", "description": "实现任务"}
]}
```

---

#### `browser.attach`

为调用方的会话准备浏览器控制的 CDP 端点（§5.7），返回 agent-browser 连接用的地址。`phroura browser` 每条命令都先调它（§7.9），agent 不直接用。

```jsonc
// params
{"wait": 60}                                  // 可选，0–600。需要确认时等用户的秒数（§5.4）

// result
{
  "cdpUrl": "ws://127.0.0.1:41873/devtools/browser/Zk3x9…", // 服务器回环上的端点，路径最后一段是 token
  "session": "phroura-5f0c2a91d4e7b836",      // 给 agent-browser 的会话名（AGENT_BROWSER_SESSION）
  "created": true                             // false：本会话已有端点，原样返回
}
```

- **调用方**：要解析到已验证的会话（同 §5.3 的授权记忆），否则返回 `policy_denied`，`data.cause` 为 `unresolved`：标签、授权和接管卡片都挂在会话上。
- **级别**：`confirm`，下限也是 `confirm`（§5.3），`grantKey` 固定为 `*`：一个会话允许一次（选"所有会话总是允许"时这台服务器允许一次，ADR-0136），不按网站逐个问（局域网的 host 另外确认，§5.7）。卡片写明"允许这个会话的 agent 操作浏览器标签"，并说明这些标签和用户的预览共用登录状态。
- **幂等**：本连接上这个会话已有端点时直接返回它，`created` 为 false；不出卡片、不计入限流，级别也不再判（建端点时用户已经允许过）。端点在这些时候作废：SSH 连接结束；会话被关闭或从快照消失；浏览器控制的开关被关掉（§5.3）。作废之后的下一次调用重新判级别、建新的端点，地址和 token 都是新的。两种"总是允许"按 §5.3 的授权记忆在重连后仍然有效。
- **`session`**：`phroura-` 加 16 位小写十六进制，由会话身份（tmux socket、session ID、创建时间，§5.3）算出：会话改名、重连都不变，同一个 tmux 会话的几个窗格共用一个 agent-browser daemon 和同一组标签。重连后 daemon 还连着旧地址，带新地址的下一条命令让它改连（S19）。
- **`cdpUrl`**：host 总是 `127.0.0.1`，端口是终端为这条 SSH 连接申请的反向转发端口（§5.7），本连接的所有端点共用，按 token 区分。token 是每个端点新生成的 32 字节随机量（base64url），和通道 A 的 token 无关。它瞒不住 agent（`agent-browser get cdp-url` 会打印），也不必瞒，它只对这个会话的端点有效；要守的是不进 helper 和终端的正常输出、错误信息、日志和活动记录（不变量 3）。经 `request.wait` 取回这个结果时，CLI 只打印 `browser control allowed for this session; run phroura browser again`；`--json` 时输出去掉 `cdpUrl` 的结果。
- 服务器拒绝反向转发（`AllowTcpForwarding` 为 `no` 或 `local`）→ `unsupported`，message 为 `the server does not allow remote port forwarding (AllowTcpForwarding)`。
- 开关打开了、终端还没重启（WebView2 没有调试端口）→ `not_ready`（§5.3）。

---

#### `browser.handoff`

请用户接管 agent 的标签：登录、过验证码、做该由用户决定的事。用户交还后返回。

```jsonc
// params
{"why": "登录 GitHub 后交还，我接着改仓库设置", "wait": 60}   // why 必填，1–500 字符；wait 0–600

// result：用户交还了标签
{"handedBack": true}
```

- `input` 级，走 §5.4。卡片显示 origin、`why`（纯文本，不渲染 markdown 和链接）和标签当前的 host，按钮 **接管** / **忽略**。点"接管"把标签交给用户（§5.7 的控制权），在右栏显示它，焦点进网页：这是用户自己点的，不算 §5.6 的抢焦点。之后卡片换成 **交还**；用户点它，或者点标签上的"交还"，标签回到 agent 驱动，请求返回 `{"handedBack": true}`。点"忽略"返回 `denied`，标签仍归 agent。
- **哪个标签**：本会话的 agent 标签里最近一次收到客户端命令的那个。本会话没有 agent 标签时返回 `not_found`，message 为 `this session has no browser tab; open one with phroura browser open <url>`。
- 标签已经在用户手里（用户自己接管的）时，卡片一开始就是"交还"。
- 等待期间标签被关掉：返回 `cancelled`，`data.cause` 为 `tab_closed`。过期（`input` 30 分钟，§5.4）返回 `expired`，标签仍归用户，直到用户交还。端点作废时按 §5.4 第 3、6 条结束。
- 交还之后，agent 拿到的是用户操作过的页面：登录状态和页面上的一切它都读得到。卡片上写明这一点。

### 5.6 终端行为约束

1. **路由**：origin.tmux.pane → 通道 B tmux 快照中的会话 → 挂载该会话的标签页。没有 tmux 时用 origin.tab。会话存在但没有挂载在任何标签页时，内容挂到该会话名下，左栏的会话行标出"有更新"，用户切过去时再展示。完全解析不到会话时，放进右栏的"未归属"区。
2. **不抢焦点**：`auto` 方法不得移动键盘焦点、不得切换当前标签页、焦点组和任何组显示的成员、不得改变分割、不得把窗口拉到前台。
3. **不覆盖用户内容**：右栏按标签组织。agent 打开的内容带 agent 标记；用户"钉住"的标签不会被 agent 内容替换，agent 内容另开新标签。
4. **留痕**：每个 agent 动作在活动日志中记录：时间、origin、方法、参数摘要、结果。secret 值和剪贴板全文不进日志。确认卡片的显示目标也经过 token 清洗；卡片关闭后进入活动流的 URL 只保留 scheme、host、path，不保留 query、fragment 或 userinfo。
5. **请求排队**：多个会话同时有待处理的用户操作时，按到达顺序排队展示，每个会话最多 1 个（§5.3）。

### 5.7 浏览器控制的 CDP 端点

agent-browser（或别的 CDP 客户端）用 `browser.attach` 给的地址连到终端里的网关。网关对客户端装成一个只有本端点标签的浏览器，命令和事件逐条过滤后转给 WebView2 的调试端口（ADR-0035，S19）。调试端口本身不出本机。本节约束客户端能观察到的行为；放行的方法以网关的放行表为准，这里写规则和必须拒绝的。

```
服务器：agent-browser ──ws──► 127.0.0.1:<端口>/devtools/browser/<token>
                                  ║ SSH tcpip-forward（终端申请，只绑 127.0.0.1）
终端：                         网关 ──ws──► WebView2 的调试端口（本机回环）
                                  └─ 标签：右栏里带 agent 标记的网页，由终端建
```

**传输**

- 终端第一次需要时为这条 SSH 连接申请一次 `tcpip-forward`，只绑 `127.0.0.1`，端口由 sshd 分配；连接结束时随之消失，重连后重新申请。服务器回环端口这台机器上谁都能连，token 是唯一的门。
- 每条转发来的连接，网关自己读 HTTP/1.1 的开场请求（最多 8 KiB、5 秒；SSH 通道没有 deadline，不用 net/http）。只接受 `GET /devtools/browser/<token>` 的 WebSocket 升级，token 按常量时间比较；别的路径、错的 token、不是升级的请求一律 `404`，响应不回显路径。
- 消息是 WebSocket 文本帧里的 CDP JSON，单条最多 64 MiB（截图、PDF），超出时关闭连接。每个端点同时最多 8 条客户端连接，超出的返回 `503`。
- 每条客户端连接，网关另开一条到调试端口的连接（不带 `Origin`）。CDP 的会话按连接算，会话 ID 原样透传，只有命令 ID 由网关重新编号。

**目标**

- 客户端只看得到本端点的标签：`Target.getTargets` 的结果和 `Target.targetCreated`、`targetInfoChanged`、`targetDestroyed`、`targetCrashed`、`attachedToTarget`、`detachedFromTarget` 都按它过滤。别的目标 ID 在 `Target.attachToTarget`、`closeTarget`、`getTargetInfo` 里得到 `No target with given id found`，和不存在一样。`Target.attachToTarget` 只接受 `flatten: true`。
- `Target.createTarget` 不转发：终端在右栏建一个带 agent 标记的标签，归本端点的会话，把它的目标 ID 回给客户端，`url` 按下面"地址"的规则加载。不切换用户选中的标签、不展开右栏（§5.6）。每个端点最多 8 个标签，超出时报错。
- `Target.closeTarget` 关掉对应的右栏标签；用户关掉标签时，客户端收到 `Target.targetDestroyed`。

**方法**

- 按方法逐条放行，没列的一律拒绝。拒绝是 CDP 的 error 对象，`code` 为 -32000，message 以 `Phroura: ` 开头并写明原因。
- 必须拒绝的：碰本机文件的（`DOM.setFileInputFiles`、`Page.setDownloadBehavior`、`Page.setInterceptFileChooserDialog`、`Input.dispatchDragEvent`）；碰别的标签或整个 profile 的（`Network.getAllCookies`、`getCookies`、`setCookie`、`setCookies`、`deleteCookies`、`clearBrowserCookies`、`clearBrowserCache`、`loadNetworkResource`，`Storage.*`、`Browser.grantPermissions`、`Browser.getWindowForTarget`、`Target.createBrowserContext`、`SystemInfo.*`）；让标签留给用户时不好用的（`Security.setIgnoreCertificateErrors`、`Emulation.setScriptExecutionDisabled`、`Input.setIgnoreInputEvents`、`Page.crash`）。cookie 属于整个 profile，agent 的标签和预览共用它（ADR-0035），第一版不经网关读写；页面脚本读得到的照样读得到。
- 回空结果、不到浏览器的，免得 agent-browser 的固定流程失败：`Browser.close`、`Browser.setDownloadBehavior`、`Browser.setContentsSize`（会改窗口大小）、`Target.activateTarget` 和 `Page.bringToFront`（会抢前台，§5.6）、不带会话的 `Target.setAutoAttach`（会附着到用户的标签）。带会话的 `Target.setAutoAttach` 照常转发，它只覆盖这个标签自己的 frame 和 worker。
- 上传、下载第一版不做，以后经 SFTP 换成服务器上的路径。

**地址**

命令里的 URL（`Target.createTarget`、`Page.navigate` 的 `url`）先由网关判断；标签的每一次导航，不论谁发起（CDP、点链接、表单提交、重定向、页面脚本），在终端里再过一遍。

- scheme 只放行 `http`、`https` 和 `about:blank`。别的（`file:`、`data:`、`javascript:`、`edge:`……）在命令里报错，在导航时取消。地址含通道 A 的 token 时同样处理（同 `preview.open`）。
- **回环地址**（§5.5 的定义）：命令里的按 `preview.open` 处理，先为它的端口建立或复用隧道，再按 `localUrl` 加载，所以 agent 照常写服务器上的端口（`http://localhost:5173`）；本地端口和远端不同时，页面地址是本地端口（同 `preview.open` 的 warning，不传给客户端）。命令以外的导航只放行本连接隧道的本地端口：别的回环端口是用户这台电脑上的服务，取消。
- **局域网**：私有网段（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`fc00::/7`）、链路本地（`169.254.0.0/16`、`fe80::/10`）、`100.64.0.0/10`，以及不带点的主机名和以 `.local`、`.lan`、`.internal`、`.home.arpa` 结尾的主机名。一个会话第一次到某个 host 要确认：`confirm`，下限 `confirm`，`grantKey` 为 host（规范同 `preview.open`），卡片写明 host 并说明这是用户的局域网。命令里的直接报错 `Phroura: <host> is on the user's local network; asked the user (rq_…): run phroura wait rq_… then open it again`，同时建一个待处理请求（§5.4，`method` 为 `browser.navigate`，用户允许后结果是 `{"host": "<host>"}`）；同一会话已有待处理请求时不建新的，命令里报错 `Phroura: <host> is on the user's local network; the user has another request of this session to answer first (rq_…)`。命令以外的导航取消，同样出卡片，已有待处理请求时不再出。用户选"允许"时本端点的标签可以去这个 host，选"本会话总是允许"或"所有会话总是允许"时按 §5.3 记授权，重连后的新端点也可以去，后者对这台服务器上任何会话的端点都有效。这个请求不是可配置的方法，设置里没有它的级别。按字面判断，不查 DNS：解析到局域网地址的域名不在此列（与 §5.5 相同的限制）。
- **公网地址**：放行。
- **页面的请求**：页面自己发的请求（脚本的 `fetch`、图片、WebSocket）不经过导航，照样会到达用户本机和局域网的服务，和任何网页一样。网关只保证客户端借它读不到这些响应：请求地址按上面"命令以外的导航"的规则不可达（不是隧道端口的回环、没允许过的局域网 host）时，这个请求的 `Network.*` 事件不给客户端，`Network.getResponseBody` 报错；`Fetch` 暂停的这类请求由网关替客户端失败（`BlockedByClient`），事件也不给；`Fetch.continueRequest` 把请求改到不可达的地址时报错。否则 CDP 读响应体能绕过页面的 CORS。

**控制权**

每个 agent 标签有两种状态：agent 驱动、用户驱动。新标签由 agent 驱动。

| | agent 驱动 | 用户驱动 |
|---|---|---|
| 客户端发给这个标签（和它的 frame、worker）的命令 | 按上面的规则 | 报错 `Phroura: the user has control of this tab; wait for it to be handed back` |
| 标签的事件 | 转发 | 不外传，交还后不补发 |
| 客户端开着的 `Network`、`Fetch` | 照常 | 交给用户时网关替它关掉，交还时按原参数开回 |
| 用户的指针和键盘 | 网页上盖一层挡住，留"接管"按钮 | 正常 |

- 用户随时可以接管、随时交还；`browser.handoff` 只是请求。
- 关掉 `Network` 是为了用户输入的密码不进 agent-browser 的请求日志：登录表单的请求体在 `Network.requestWillBeSent` 里。`Fetch` 必须关，否则客户端装的拦截会卡住用户的请求。接管期间的请求 agent-browser 看不到。
- 用户驱动期间出现的、等调试器的子目标（新的 frame、worker），网关替客户端让它们继续运行。

**焦点和后台**：agent 的点击、按键经 CDP 送进页面，不移动终端的键盘焦点，不切换标签（§5.6）。后台的 agent 标签照常排版、盖在显示中的内容下面，所以照样能点、能截图（同 `preview.screenshot`）。

**端点作废**（`browser.attach`）：客户端连接断开；端点建的标签留在右栏、交给用户，由用户关。新的端点看不到它们。

### 5.8 手机代接（ADR-0093）

桌面不在线，或者桌面开着而人不在时，派活由手机批准和启动。手机也不在时由无人代接只启动免确认的一批（§5.9）。手机不经 SSH 转发，由它的 serve 在服务器上直接监听另一个 socket；桌面的 `phroura.sock`、`token` 不受影响，桌面认领 `run/` 时也不碰这里的文件。

**监听。** 手机连上 serve 后调 `spawns.accept`（§6.32），serve 才开始代接：

1. 确保 `~/.phroura/run/` 存在且为 0700，属主是当前用户、不是符号链接。
2. 生成 32 字节随机 token，base64url 编码，写 `run/phone.token`（0600，同目录临时文件再 rename）。
3. 删除残留的 `run/phone.sock`，监听它，权限 0600。
4. accept 循环。连接级规则同 §5.1：第一条必须是 `hello`（token 是 `phone.token`），hello 后 5 秒空闲可关，不需要用户操作的方法 5 秒内响应。

- 后调 `spawns.accept` 的 serve 接管，同"后连的终端抢走 socket"（另一台手机连上来时）。先前那个 serve 每 2 秒比一次 `phone.sock` 的 inode，被换掉就关掉监听，发 `spawns.state`（`listening` 为 false，`reason` 为 `replaced`），之后不再碰这两个文件。
- `spawns.stop` 或 serve 退出时关掉监听；inode 还是自己的才删 `phone.sock`、`phone.token`。
- 监听失败（目录不安全、服务器不让监听）时 `spawns.accept` 回 `internal_error`，手机显示代接不可用，别的照常。

**方法。** 只接 `hello`、`agent.presets`、`agent.spawn`、`request.wait`、`request.cancel`、`agent.spawnOffer`，别的回 `method_not_found`。hello 结果的 `methods` 只列这几个；`session` 按 serve 自己的 tmux 快照解析（§5.6 的路由，没有标签页：`tab` 为 null，`visible` 为 false）。

**预设和级别。** 每个请求现读 `~/.phroura/presets.json`（§6.30）。没有、读不出或不合格时 `agent.presets`、`agent.spawn` 回 `not_ready`，message 是 `no presets published on this server; connect Phroura on the desktop once`。求值链同 §5.3：

1. 文件的 `off` 为 true：`policy_denied`，`data.cause` 为 `off`，message 同 §5.3 的总开关。
2. 文件的 `disabled` 为 true（桌面上方法级是 `disabled`）：`agent.presets` 回空列表，`agent.spawn` 回 `policy_denied`，message 是 `this method or preset is disabled`。文件的 `listDisabled` 为 true 时 `agent.presets` 同样回 `policy_denied`，`agent.spawn` 不受影响。
3. 预设按（kind、name）在文件里找，对调用方的可见性按文件的 `visibility`，规则同 §5.3。找不到、看不到回 `not_found`，消息同桌面。
4. 级别：文件里这一条的 `level`（ADR-0097：文件只由通道 B 的 `presets.set` 写，能改它的 agent 也能换掉 helper，§8）。
5. 下限：目录下限按文件的 `places`（桌面允许过的）加上手机交来的 `places`，条目的匹配同 §5.3 的允许列表，不分服务器（两份都只属于这台服务器）；续接的下限同 §5.3，输入的时刻取 `tmux.lastInput` 的算法（§6.31），120 秒。

- **执行指纹**：`hex(sha256(kind ‖ mode ‖ command ‖ resume ‖ delegateCommand ‖ delegateResume ‖ systemPayload))` 的前 16 个字符，`‖` 是一个 NUL 字节，字段取自文件的这一条。serve 拿它在 `spawns.answer` 的复核里看卡片放出之后预设有没有改过。卡片上照旧带着它（`fp`）：ADR-0097 之前的手机读卡片时缺了这个字段会断线，新版不看。和 `presetFp` 无关。例：kind `codex`、mode `tui`、command `codex`，其余为空时是 `764831e2936bfc3a`。
- `agent.presets` 的 `level` 是上面第 4 步的结果，不含下限。
- 调用方（含递归）、硬上限、批准后的复核、名字、`presetFp` 和委派的字段、token 的检查，规则同 §5.3、§5.5，状态取 serve 自己的 tmux 快照，token 是 `phone.token`。上限由这个 serve 自己算，不和桌面的相加，60 秒的启动条数因此两边各算。启动前最后一次按当时的文件判断级别和位置，这次判断和 `presets.set` 共用 `~/.phroura` 的文件锁（同 ADR-0066 对桌面的要求）：`presets.set` 返回之后改掉的级别、撤销的位置，不会让路上的自动启动漏过去。
- 启动走 serve 自己的 `agent.launch`（§6.12）。命令按 §5.5 取文件里的字段：委派有 `delegateCommand` 时用它，续接把 `{id}` 换掉。

**卡片。** 要确认的一批，serve 建待处理请求（§5.4 的生命周期，requestId 的形式相同），经 `spawns.pending` 把卡片发给手机，用户在手机上答，经 `spawns.answer` 回来。serve 随手机的连接退出，所以不会有发不出去的卡片。

**桌面转交的一批。** 桌面为 `agent.spawn` 弹卡而代接在时，经自己的 serve（`spawns.offer`，§6.32）把这一批转交过来。那个 serve 连 `phone.sock`，hello 的 `origin` 用原调用的，`via` 换成 `offer`，然后调：

```jsonc
// agent.spawnOffer params：params 是原来的 agent.spawn params，wait 省略或为 0
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "parent": {"id": "$3", "created": "2026-11-04T09:40:00Z"}, "params": {"children": [{"kind": "codex", "preset": "impl", "cwd": "/home/u/proj", "name": "auth", "prompt": "实现登录接口…"}]}, "quiet": true}
// result：要确认，卡片放在手机上了
{"pending": true, "requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70"}
// result：手机这边免确认，已经认领并启动了，同 agent.spawn 的结果
{"children": [{"id": "sp_1a2b", "session": "ph-proj-3", "name": "auth", "mode": "tui"}], "wait": "background"}
```

- 按经 `phone.sock`、以这个 origin 打 hello 的同一批处理，调用方照样按快照验证；requestId 用参数里的，必须是 `rq_` 加 32 位小写十六进制，这个 serve 20 分钟内登记过的 requestId（换过代接实例也算）回 `invalid_params`。
- `parent` 是桌面解析到的父会话（tmux 的 `session_id` 和快照里的 `created`）。手机按自己的快照解析出的父会话必须是同一个，否则回 `policy_denied`（`data.cause` 为 `unresolved`）：窗格在转交途中挪到别的会话时，卡片不归到新会话名下。没有 `parent` 的转交同样拒绝。
- 只有 `via` 是 `offer` 的连接能调它，这种连接也只能再调 `request.wait`、`request.cancel`。
- `quiet` 为 true（桌面最近 60 秒有用户输入）时 `spawns.pending` 带上它，手机只放卡片、不发系统通知。

**认领。** 转交过的一批，两边在启动或拒绝之前都先认领 `~/.phroura/run/claims/<requestId>`：`O_CREAT|O_EXCL|O_NOFOLLOW` 建文件，0600，写一行 JSON `{"by": "phone", "allow": true, "at": "2026-11-22T08:01:12Z"}`（`by` 是 `phone` 或 `desktop`）。`claims/` 不存在时建成 0700；它的属主或权限不对、是符号链接，或者建文件失败时，认领算失败，这一边不启动也不拒绝，卡片以 `failed` 结束（失败关闭）。

- 认领到的照办。认领不到时读文件：另一边已经处理了，结束自己的卡片，不启动。手机这边对 `agent.spawnOffer` 的 `request.wait` 回的是认领到时的结论：手机认领了允许，回启动的结果；认领了拒绝，回 `denied`；桌面认领了，回 `cancelled`。
- CLI 在手机上 `request.cancel` 一张转交来的卡时，手机先认领拒绝（`by` 为 `phone`，`allow` 为 false），桌面的卡片随之结束；认领不到按文件里的结论。
- 认领文件写不完整（建了文件但没写成、关闭出错）时，建它的一边算认领失败；读到缺 `by`、`allow`、`at` 任一项或 `at` 不是时间的文件，按读不出处理。
- 没转交过的一批（经 `phone.sock` 直接来的、桌面上不用确认的）不认领。
- serve 开始代接时清理 1 小时前的认领文件。
- 转交的内容和认领文件 agent 都碰得到。伪造它们只能让手机按手机自己的规则处理一批（agent 本来就能直接连 `phone.sock`），或者让卡片提前结束；哪边启动，都是那边的用户点了允许或那边的规则放行的。

**桌面这边。**

- 只转交要弹卡的 `agent.spawn`。卡片照常弹，转交在后台做，不耽误卡片；没有代接（`phone.sock` 连不上）就不转交。`spawns.offer` 回待处理后给 CLI 发 `request.offered`（§5.4），再用 `spawns.wait` 等手机那边的结论。
- 用户在桌面上答时，先 `spawns.decide`（认领加撤回）：认领到了，手机收起卡片（`spawns.ended` 的 `reason` 是 `desktop`），桌面照常启动或拒绝；认领不到，桌面的卡片写"已在手机上处理"，等 `spawns.wait` 的结论。
- `spawns.offer` 回 `none` 时，只有 `reason` 是 `absent`（没有代接）或 `busy`（这一批没进手机）桌面才不认领、直接按本地的决定；别的 `none`（`not_ready`、`internal_error` 等）手机可能已经认领并在启动，照样先 `spawns.decide`。
- `spawns.wait` 回的是手机认领到的结论（允许并启动了、拒绝了）时，桌面结束自己的卡片，写"已在手机上允许"或"已在手机上拒绝"，把它当作这次 `agent.spawn` 的结果交给 CLI 或留给 `request.wait`，自己不再启动。回的是没有结论（手机那边过期、连接断了）时，桌面的卡片照旧等。
- 桌面的卡片因别的原因结束（过期、会话关闭、总开关、设置变了、CLI 取消）时，`spawns.decide` 认领拒绝，手机的卡片随之结束；认领不到就按手机的结论。桌面断线时它的请求随连接清空（§5.4），手机的卡片照旧，CLI 改去手机等（§5.1）。
- 预览、下载、隐私输入这些卡片作用在桌面那台电脑上，不转交。

**留痕。** 手机没有活动流，serve.log 记一行，内容同 `agent.spawn` 活动日志的摘要（§5.5：预设名、kind、`cwd`、prompt 的长度和哈希前缀，不记正文），加上在哪边、怎么批的。

### 5.9 无人代接（ADR-0097）

桌面和手机都不在时，免确认的派活由服务器上一个常驻进程启动。它不属于任何 SSH 连接，只启动免确认的一批，不放卡片、不挂起，也没有回答卡片的方法，所以不需要和谁配对。

**进程。** `~/.phroura/bin/phroura serve --unattended [--tmux-socket <路径>]`，不读 stdin、不写 stdout，日志写 serve.log。

1. 确保 `~/.phroura/run/` 安全，同 §5.8 第 1 步。
2. 生成 32 字节随机 token，base64url 编码，写 `run/unattended.token`（0600，同目录临时文件再 rename）。
3. 删除残留的 `run/unattended.sock`，监听它，权限 0600。
4. accept 循环，连接级规则同 §5.8。每 2 秒比一次 `unattended.sock` 的 inode：被换掉或删掉就关掉监听、退出，不碰这两个文件；别的原因退出时 inode 还是自己的才删它们。同样每 2 秒读一次 `presets.json`，说关（同下）就先拒绝之后的 hello，再读一次：这时已经重新打开就照常接，仍是关就按"别的原因"退出。启动时说关就不监听、直接退出。这样关掉它的 serve 先删了文件、它后监听的情况收得住；刚决定退出时又被打开，打开它的 serve 的检查碰到拒绝，会另拉起一个。

**谁拉起、谁关掉。** serve 在 `presets.set` 处理完（写了或内容没变）和 `spawns.accept` 成功之后检查一次，在后台做，不耽误回复，同一个 serve 同时只做一次；检查不跟着发起它的连接，设备发完马上断开、serve 正在退出也照样做完；连接和 hello 每次至多等 10 秒：

- 读 `presets.json`（§6.30 的读法）。没有、不合格，或者 `off`、`disabled`、`unattendedOff` 有一个为 true（ADR-0097 第 2 条）：删掉 `run/unattended.sock` 和 `run/unattended.token`，在跑的那个下次比 inode 时退出；不拉起。
- 否则连 `unattended.sock` 打 hello（token 读 `unattended.token`，`origin` 只带自己的 `pid`，`via` 为 `cli`）。回了、`terminal` 和自己的版本相同，就不动。
- 否则拉起一个新的：执行自己的可执行文件 `serve --unattended`，有 `--tmux-socket` 时照带；新会话（`setsid`），stdin、stdout、stderr 接 `/dev/null`，不占 SSH 的通道；环境同自己。新的接管 socket，旧的随之退出。起不来记 serve.log，不报给桌面或手机。
- 所以服务器重启或进程没了之后，要等任一台设备连上一次才有它。

**方法。** 只接 `hello`、`agent.presets`、`agent.spawn`，别的回 `method_not_found`；hello 结果的 `methods` 只列这三个，`session` 同 §5.8。hello 时现读 `presets.json`：没有、不合格，或者 `off`、`disabled`、`unattendedOff` 有一个为 true 时回 `not_ready`（message `the unattended stand-in is off`）并关闭连接，CLI 按未连接处理（§5.1）。

**规则。** 同经 `phone.sock` 直接来的一批（§5.8 的预设和级别、下限、调用方、硬上限、名字、复核、token 的检查、启动），区别只有：

- 目录下限只按文件的 `places`。
- 求值链走完之后，一批里只要有一条的级别是 `confirm`（预设是 `confirm`，或者被目录下限、续接下限抬上去的），整批不启动，回 `policy_denied`，`data.cause` 为 `unattended`，message 是 `no Phroura device is online to approve this spawn; only presets that start without a card can run until the desktop or phone connects`。不建待处理请求、不发通知。
- 上限由这个进程自己算，不和桌面、手机的相加。
- `agent.presets` 照 §5.8 列，`level` 是文件里的。

**留痕。** serve.log 记一行，内容同 §5.8 的留痕，写明是无人代接启动的或因为要确认而没启动。

---

## 6. 通道 B：终端 → 服务器

### 6.1 启动与生命周期

- 终端通过 exec 通道运行 `~/.phroura/bin/phroura serve --stdio`，**不分配 PTY**。stdin/stdout 走 NDJSON JSON-RPC，stderr 只写日志。终端的 attach 用了非默认的 tmux socket 时（开发和测试），加 `--tmux-socket <路径>`，serve 的 tmux 命令一律带 `-S <路径>`。
- 第一条消息必须是 `hello`，否则按 §4.4 回 `unauthorized` 并退出。通道 B 不用 token：exec 通道本身就要求 SSH 认证。
- 每个 SSH 连接一个 serve 实例。stdin 收到 EOF 时退出（SSH 断开会自然触发），退出前释放 inotify 监听。
- `serve --unattended` 是无人代接的常驻进程（§5.9），不走通道 B，不属于任何连接。
- `serve --stats` 是统计进程（§6.35），同样不走通道 B，不属于任何连接。
- serve 意外退出时，终端按 1s、2s、4s… 退避重启（上限 30s），重新 `hello` 并恢复全部订阅。
- 终端等每个请求的回复都有期限（一般 15 秒，`chat.send` 这些方法按各自的说明更长），等不到就关掉这个 serve，按上一条重启：serve 一次只答一个请求，一个请求等不到，说明后面的请求都卡在它后面。不挡后面请求的调用例外，超时只放弃这一次、不关通道 B：`git.changes`、`git.worktrees`（serve 不让它们排队，§6.8，ADR-0126；请求在时限内都没能写出去时照旧重启，那说明 serve 已经不读输入了），以及 `tmux.noteInput`（§6.31）。
- 方向：终端发请求；serve 回响应，并主动发**通知**（事件）。serve 不向终端发请求。

### 6.2 `hello`

```jsonc
// → serve
{"jsonrpc":"2.0","id":0,"method":"hello","params":{"protocol":1,"terminal":"0.1.0"}}
// ← 终端
{"jsonrpc":"2.0","id":0,"result":{
  "protocol": 1,
  "helper": "0.1.0",
  "user": "u", "uid": 1000, "home": "/home/u", "hostname": "dev-box",
  "arch": "amd64",
  "shmDir": "/dev/shm/phroura-1000",
  "tmux": {"available": true, "version": "3.4"},
  "git": {"available": true, "version": "2.43.0"}
}}
```

- `protocol` 和自己的不一致时，serve 回 `protocol_mismatch`（`data.expected` 为自己的版本）并退出，终端应重新部署 helper（§3 第 6 条）。
- `tmux`、`git` 的 `version` 取自 `tmux -V`、`git --version` 输出里的版本号；命令不存在或运行失败时 `available` 为 false，`version` 省略。
- `shmDir` 是 §2 的 `/dev/shm/phroura-<uid>`，hello 时不创建。
- git 的写操作（`git.run`）要 2.25 以上：`--pathspec-from-file` 从这一版起才有。终端据 `git.version` 决定显示不显示写的入口。

hello 之后，serve 立即执行一次清理（§6.11），并在后台检查统计进程（§6.35）。

### 6.3 方法与事件总表

| 方法 | 用途 | 事件 |
|---|---|---|
| `ports.subscribe` | 订阅远端监听端口 | `ports.changed` |
| `tmux.subscribe` | 订阅 tmux 会话结构 | `tmux.changed` |
| `tmux.newSession` / `tmux.killSession` / `tmux.renameSession` | 新建、关闭或重命名会话 | — |
| `tmux.search` | 用窗格的 copy-mode 搜索它的历史（ADR-0013） | — |
| `agent.checkCwd` / `agent.launch` | 核对子 agent 的目录；建它的会话和结果目录（§6.12，ADR-0016） | — |
| `path.resolve` | 把终端输出里点到的文本解析成文件路径 | — |
| `sessions.list` | 读取 agent 的会话记录 | — |
| `git.changes` / `git.fileVersions` | git 变更列表和单文件新旧内容 | — |
| `git.worktrees` | 仓库的 worktree 列表，各自改动与相对默认分支合入状态 | — |
| `git.log` / `git.refs` | 提交历史；分支列表（ADR-0031） | — |
| `git.ignored` | 判断当前目录下被 git 忽略的条目 | — |
| `git.run` / `git.cancel` | 暂存、取消暂存、丢弃、提交，worktree 增删，分支的切换和增删，抓取、拉取、推送，作为后台作业执行；取消作业（ADR-0031、0091） | `git.job` |
| `fs.watch` / `fs.unwatch` | 监听目录变化 | `fs.changed` |
| `fs.run` / `fs.cancel` | 递归删除文件浏览里选中的条目，作为后台作业执行；取消作业（§6.24，ADR-0059） | `fs.job` |
| `secret.store` / `secret.delete` / `secret.list` | 管理 secret | — |
| `secret.envInspect` / `secret.envWrite` | 隐私输入写进 dotenv 文件：先看文件，再合并写入（§6.10，ADR-0132） | — |
| `chat.subscribe` / `chat.unsubscribe` / `chat.history` | 把 agent 的会话记录解析成 Chat 视图的行（§6.13，ADR-0023） | `chat.rows` |
| `chat.prompt` | 读会话的屏幕，定位 agent 的提示框，并带回 agent 自己记的状态；手机要时带回提示框的内容和令牌（§6.14，ADR-0023、0034、0050） | — |
| `chat.ready` | Chat 发送和中断前确认窗格的前台是这个 agent、不在模式里、agent 自己记的状态允许（§6.15，ADR-0023、0034） | — |
| `chat.send` / `chat.interrupt` | 在服务器上完成检查、粘贴和提交，agent 运行中也能插话；在服务器上打断（§6.20，ADR-0050、0098） | — |
| `chat.sendNow` / `chat.withdraw` | 让 agent 的 TUI 立即发出排着的话；把排着的话撤回客户端的输入框（§6.34，ADR-0098） | — |
| `chat.keys` | 屏幕还是令牌说的那一屏时，往提示框发白名单里的键（§6.21，ADR-0050） | — |
| `chat.fill` | 屏幕还是令牌说的那一屏时，把一句话填进提示框自带的输入栏并提交（§6.29，ADR-0083） | — |
| `chat.commands` | Chat 输入框弹层的 `/` 命令和 skill 清单：每项的类别、参数和运行中怎么处理（§6.39，ADR-0131） | — |
| `chat.files` | Chat 输入框弹层的 `@` 文件候选：在 agent 的工作目录下按查询模糊匹配（§6.40，ADR-0131） | — |
| `shell.run` / `shell.cancel` | Chat 的快捷终端：在 agent 的工作目录里按用户的环境运行一条命令，作为后台作业执行；取消作业（§6.41，ADR-0134） | `shell.job` |
| `shell.complete` | 快捷终端的补全：这个目录用过的命令、PATH 里的命令名（§6.41，ADR-0134） | — |
| `shell.forward` | 把结束的命令作业整理成转述给 agent 的文字，输出长时存成文件（§6.41，ADR-0134） | — |
| `chat.model` | 切换目标 agent 的模型和思考强度，或打开 OpenCode 首页的原生模型菜单（§6.23） | — |
| `chat.models` | 读取 Codex 模型目录，或读取当前 Pi、OpenCode TUI 的选择和可选项（§6.16） | — |
| `chat.image` | 取 Chat 里一条工具结果或用户消息带的图片，分块（§6.17，ADR-0039、0041） | — |
| `chat.turnChanges` | 列一个回合改过的文件从回合开始前到现在的增删行数（§6.18，ADR-0040） | — |
| `chat.turnFile` | 取一个回合改过的一个文件在回合开始前和现在的内容（§6.18，ADR-0040） | — |
| `usage.read` | 读各 agent 账号的额度用量，给状态条和设置的额度页显示（§6.19，ADR-0043、0096） | — |
| `usage.probe` | 额度页打开时运行 agent 自己的查询命令，读它账号的额度和 credits（§6.33，ADR-0096） | — |
| `turns.subscribe` / `turns.unsubscribe` | 订阅各 agent 最近几个回合的摘要，给手机的会话列表和通知（§6.22，ADR-0053） | `turns.changed` |
| `subagents.subscribe` / `subagents.unsubscribe` | 订阅一个对话的子代理、工作流和委派轮次的快照，不读记录行，给标签条的胶囊和右栏的子代理面板（§6.25，ADR-0067） | `subagents.changed` |
| `swarm.subscribe` / `swarm.unsubscribe` / `swarm.history` | 订阅 agy 的 swarm 留言板；往前取更早的留言（§6.38，ADR-0110） | `swarm.posts` |
| `launch.set` / `launch.get` / `launch.start` | 桌面同步启动设置；读出有效的启动设置；在目录里起一个 agent 或恢复它的一段对话，命令和会话名由 serve 定（§6.26，ADR-0068） | — |
| `agent.models` | 预设编辑器里模型和思考强度的选项：读这台服务器上一个 agent 能选的模型（§6.27，ADR-0073） | — |
| `chat.search` / `sessions.search` | 在一个 Chat 订阅的记录里搜；在所有对话的记录里搜，给手机的搜索（§6.28，ADR-0074） | — |
| `presets.set` | 桌面把编译好的子代理预设发布到服务器，给手机代接用（§6.30，ADR-0093） | — |
| `tmux.lastInput` / `tmux.noteInput` | 用户最后一次在一个会话里输入的时刻；桌面报终端里的输入。给续接的下限（§6.31，ADR-0093、0109） | — |
| `spawns.accept` / `spawns.stop` / `spawns.answer` | 手机开始、停止代接派活；答复代接的卡片（§6.32，ADR-0093） | `spawns.pending`、`spawns.ended`、`spawns.state` |
| `spawns.offer` / `spawns.wait` / `spawns.decide` | 桌面把要确认的一批转交给手机代接、等它的结论；桌面这边先答时认领并撤回（§6.32，ADR-0093） | — |
| `stats.subscribe` / `stats.unsubscribe` | 订阅一个 agent 会话的逐请求数据，给会话数据标签；`summary` 只要合计和摘要数，给 Chat 的信息栏（§6.36，ADR-0101、0104） | `stats.changed` |
| `stats.summary` | 按时间范围和分组合计账本（§6.37，ADR-0101） | — |

### 6.4 `ports.subscribe`

```jsonc
// params
{"intervalMs": 1500}            // 可选，500–10000，默认 1500
// result：当前快照
{"ports": [Port]}
// 事件
{"jsonrpc":"2.0","method":"ports.changed","params":{
  "added": [Port],
  "removed": [{"port": 5173, "host": "127.0.0.1"}]
}}
```

```jsonc
// Port
{
  "port": 5173,
  "host": "127.0.0.1",          // 监听地址：127.0.0.1 / 0.0.0.0 / ::1 / ::
  "family": "ipv4",             // "ipv4" | "ipv6"
  "pid": 51234,                 // 进程不属于当前用户时以下字段为 null
  "process": "node",
  "cmdline": "node /home/u/proj/web/node_modules/.bin/vite --port 5173",
  "cwd": "/home/u/proj/web",
  "tmuxPane": "%3",             // 沿父进程链匹配到某个 tmux 窗格的 pane_pid；匹配不到为 null
  "since": "2026-10-31T12:00:00Z"
}
```

- 实现：读 `/proc/net/tcp` 与 `/proc/net/tcp6` 中状态为 `0A`（LISTEN）的行，通过 `/proc/<pid>/fd` 的 socket inode 找到 pid。
- 进程信息只填当前用户的进程；`cmdline` 取 `/proc/<pid>/cmdline` 的前 4096 字节，参数间的 NUL 换成空格。`since` 是这个 serve 第一次看到该端口的时间。
- `ports.changed` 只在端口增删时发；同一端口换了进程不算变化。再次 `ports.subscribe` 替换之前的订阅。
- 终端的用法仅供参考，不属于协议：隧道面板列出进程属于当前用户的端口，agent 建的隧道据此在端口停止监听后计时关闭（§5.5）；终端不据此自动建隧道（ADR-0094）。

### 6.5 `tmux.subscribe` / `tmux.newSession` / `tmux.killSession` / `tmux.renameSession`

```jsonc
// tmux.subscribe params
{"intervalMs": 2000}            // 可选，500–10000，默认 2000
// tmux.subscribe result
{"socket": "/tmp/tmux-1000/default", "sessions": [TmuxSession]}
// 事件：快照有任何变化时发送完整快照
{"jsonrpc":"2.0","method":"tmux.changed","params":{"socket": "/tmp/tmux-1000/default", "sessions": [TmuxSession]}}
```

- `socket`：tmux server 的 `socket_path`，没有会话时省略。窗格 ID 只在一个 tmux server 里唯一，终端用它核对通道 A 的 `origin.tmux.socket`（§5.2）：两边都有且不相等时，这个窗格不属于快照里的任何会话。
- 订阅的响应写出之后才开始轮询，`tmux.changed` 不会先于它到达；再次订阅替换原来的订阅，以新的间隔重新计时。

```jsonc
// TmuxSession
{
  "name": "ph-web-1",
  "id": "$3",
  "path": "/home/u/proj",       // session_path：会话的起始目录，Phroura 建的会话就是项目目录
  "created": "2026-10-31T10:00:00Z",
  "attached": 1,                // 当前挂载的客户端数
  "windows": [{
    "id": "@2", "name": "claude",
    "active": true,             // window_active
    "panes": [{
      "id": "%3",
      "pid": 4700,              // pane_pid
      "cwd": "/home/u/proj",    // pane_current_path
      "command": "claude",      // pane_current_command
      "agent": {"kind": "claude", "pid": 4712},  // 窗格进程树里的 agent，见下；没有为 null
      "active": true            // pane_active：窗口里的当前窗格
    }]
  }]
}
```

- `spawn`：可选，这个会话是 `agent.launch` 建的子会话时才有：`{"id": "sp_1a2b", "parent": "$3", "name": "auth", "preset": "impl", "state": "starting", "reason": "no_signal"}`。`preset` 可选，取自 `@phroura-preset`，只作显示。委派（ADR-0027）另有 `round`、`verdict` 和 `unread`，取自结果目录：`verdict` 按 §7.8 的表算，check 只读 `checks.json`，还没有时声明 `done` 显示为 `claimed`；`unread` 为 `true` 表示这一轮结束超过 60 秒，既没有 `announced`，也没有等待进程持有它的租约（`LOCK_SH|LOCK_NB` 拿得到），父 agent 的唤醒可能丢了。终端据此在父会话那一行显示"有未读结果"。前三个取自它的 tmux 用户选项，`state`、`reason`（可选）是 serve 按 §6.12 算的。`parent` 是父会话的 tmux session ID，父会话改名不受影响。终端用它把子会话归到父会话下面、计算硬上限（§5.3）、标记需要处理的会话，以及显示 `exec` 模式的左栏状态（§6.12）。
- `unclaimed`：可选的正整数，0 时省略（ADR-0129）。父会话是这个会话、子会话已经不在了（被关掉或被自动关闭，ADR-0018、0019）的委派里，当前一轮 `unread` 的个数，规则同 `spawn.unread`。子会话还在的委派照旧由它自己的 `spawn.unread` 表示，不重复计。只算父会话的 tmux server 就是这次快照的 server（`parentSocket`、`serverPid`、`serverStart` 都对得上，规则同 §6.12 的"父会话"）的轮次。终端把它加到这个会话那一行的"有未读结果"上（DESIGN §9.2 的"有更新"）。serve 按结果目录的修改时间缓存，结束了的轮次不每次重算。新增可选字段，不升协议版本。
- `role`：可选，现在只有 `"coordinator"`（协调者会话，ADR-0130）。会话里有能当协调者的 agent（`proto.Agents` 的 `CoordinatorWait` 是 `background`、有 `CoordinatorFlag`；现在只有 Claude Code），并且这个 agent 满足下面一条时给：
  - 会话有用户选项 `@phroura-role`、值是 `coordinator`，并且从 `pane_pid` 到 agent 进程这一串里，有一个进程的 argv（`/proc/<pid>/cmdline`，读不了当作没有）里有一项等于 `CoordinatorFlag`（Claude 是 `--append-system-prompt`）。启动命令的包装器丢掉了参数时说明也没送到，不给。
  - 它的 `sessionId` 记在 `roles.json` 里（下面）。这一条不要求 `@phroura-role`：Claude 恢复时沿用对话第一次请求时的系统提示词，不管在哪个会话里恢复、带没带参数（S41）。

  会话里几个窗格有 agent 时，任一个满足就给。用户在同一个 tmux 会话里退出协调者、手动再开一个 agent，两条都不满足就不再给。
  - **记下**：快照里一个会话有 `role`、给出它的那个 agent 有 `sessionId` 时，serve 把 `{"agent": "claude", "id": "<sessionId>", "role": "coordinator", "at": "<RFC 3339，UTC，精确到秒>"}` 加进 `~/.phroura/roles.json`。`/clear` 换出的新对话照样加上：进程是同一个，argv 还带着参数（S41）。文件是一行 JSON `{"version": 1, "conversations": [...]}`，按加入的先后排，同一 `agent` 和 `id` 只有一条，`at` 是第一次记下的时刻；超过 512 条时去掉最前面的。只在多了一条时写：同目录临时文件再 rename，0600；`~/.phroura` 或文件是符号链接、属主不是当前用户时不写（同 `launch.json`，§6.26），写不了下次快照再试。读的时候文件不存在、不是当前用户拥有的常规文件（不跟随符号链接）、超过 128 KiB、`version` 不是 1 或解析不了，都当作空；`agent` 不是已知的 kind、`id` 不过 `ValidAgentSessionID`、`role` 不认识的条目跳过。serve 按文件的修改时间缓存。
  - 新增可选字段，不升协议版本；手机忽略。
- 窗格的 `agent`：serve 从 `pane_pid` 沿子进程往下找，按 §5.2 的识别规则取离窗格最近的一个 agent 进程（按层广度优先，同一层取 pid 小的）。不用 `pane_current_command` 判断：前台进程是包装器（账号切换工具、shim）时，它不是 agent 的名字（ADR-0006）。
- `agent` 的 `state`、`sessionId`、`transcriptPath`（都可选，ADR-0034）：这个 agent 的自述状态和当前对话，serve 按适配器从 agent 的内部文件读会话、读文件或屏幕得出状态，读不到的字段各自省略。`{"kind": "claude", "pid": 4712, "state": "waiting", "sessionId": "8f3c2a1b-…", "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a1b-….jsonl"}`。
  - `state` 是 `idle`、`running`、`waiting` 之一（§5.5 的同名状态）。它和 hook 报的状态说的是同一件事，来源不同：hook 是事件，会漏（终端没连着、Esc 关掉提示框、打断一轮都不触发 hook）；这里是 agent 进程此刻自己写的，或 serve 在当前屏幕上认出的。终端按"后到的为准"合并两者，见 §5.5 的"自述状态"。
  - `sessionId` 是合法的对话 ID（`proto.ValidAgentSessionID`）才给。`transcriptPath` 是这段对话的记录文件，新对话在第一条消息之前文件还不存在，照样给路径。它和 hook 报的 `transcriptPath` 一样按不可信处理（§6.13）。
  - **Claude**（2.1.322 实测，S18）：读 `<配置目录>/sessions/<pid>.json`。配置目录取进程环境里的 `CLAUDE_CONFIG_DIR`（读 `/proc/<pid>/environ`），没有就是进程环境的 `HOME` 下的 `.claude`。文件必须是常规文件、不超过 64 KiB，里面的 `pid` 等于这个进程、`procStart` 等于 `/proc/<pid>/stat` 的 starttime（第 22 个字段）才算数：pid 会被复用，崩溃的进程留下的文件不能算到新进程头上。`status` 的 `idle`、`busy`、`waiting` 对应 `idle`、`running`、`waiting`，`shell` 也报 `idle`，别的值不给 `state`。`shell` 是一轮结束了、还有没结束的后台 Bash（2.1.323 实测）：输入框能直接接下一句，Esc 不停后台命令；Claude 自己的会话列表把它显示成工作中，按它报会让这一轮一直算没结束，后台跑着开发服务器时就是几小时。后台命令结束时 Claude 先写回 `idle`，再自己开一轮处理那条通知。`waiting` 包括权限框、提问框和 TUI 自己的对话框（`/model`、`/resume`、`/config` 这些不触发任何 hook 的）。`transcriptPath` 是 `<配置目录>/projects/<目录名>/<sessionId>.jsonl`，目录名是文件里的 `cwd` 把字母数字以外的字符都换成 `-`；这个文件不存在时，在 `projects/*/` 下找同名文件（恢复的对话可能记在别的目录名下），恰好一个就用它，找的结果按进程和对话 ID 记住，不每次都找；都没有就用算出来的路径。目录名超过 200 字节时 Claude 会截断加哈希，算不出来，只用找到的。
  - `waiting`（可选，ADR-0050）：`state` 是 `waiting` 时 agent 自己记的在等什么：`permission`（权限框）、`question`（提问框）、`dialog`（TUI 自己的对话框，比如用户在终端里开的 `/model`）、`subagent`（agy 的子代理在等批准，父代理的输入框照常能用；只来自屏幕，ADR-0110）。Claude 取会话文件的 `waitingFor`：`permission prompt`、`input needed`、`dialog open` 依次对应这三个，别的值省略这个字段。`state` 不是 `waiting` 时不给。
  - `blocked`（可选，ADR-0110）：`waiting` 是 `subagent` 时，在等批准的子代理，每个一项，如 `{"type": "self", "role": "Writer2", "tool": "Bash", "detail": "mkdir -p notes && echo hello > notes/hello.txt"}`，至多 16 项，读法见下面 agy 的屏幕表。`type`、`role`、`tool` 最长 128 字节，`detail` 最长 256 字节，都是屏幕上的不可信文字：合法 UTF-8、不含控制字符，超长的在 rune 边界截断；`type`、`tool` 空的项丢掉，`role`、`detail` 可以省略。终端按 `(type, role)` 把它们对到 §6.13 `agents` 里在跑的子代理、swarm 成员上。`waiting` 不是 `subagent` 时不给。
  - `steer`（可选，ADR-0098）：这个进程能不能在运行中经 `chat.send` 插话（§6.20），只给 `proto.Agents` 的 `ChatSteer` 为真的 agent（Claude、Codex、agy），别的省略。`ready`：进程认得 Phroura 的提交和弦；`restart`：和弦写进配置时进程已经在跑，要重开 agent（只有 Codex，它不重读 `config.toml`）；`setup`：配置里没有和弦或者被占了，要在设置里启用（§7.6 的 `keys` 目标）。serve 按进程环境（`/proc/<pid>/environ`）里的配置目录读：Claude 是 `CLAUDE_CONFIG_DIR`，没有就是 `HOME` 下的 `.claude`，读其中的 `keybindings.json`；Codex 是 `CODEX_HOME`，没有就是 `HOME` 下的 `.codex`，读其中的 `config.toml`。按 §7.6 `keys` 目标的规则认：Claude 的 `Chat` 上下文里 `ctrl+x ctrl+y` 是 `chat:queueSubmit`，单独的 `ctrl+x` 没有绑定，别的上下文里这两个键都没有绑定（提示框的上下文里绑了动作，和弦落在框上就会执行它）；Codex 的 `tui.keymap.composer.submit` 含 `ctrl-x ctrl-y`、`queue` 含 `ctrl-x ctrl-t`，`tui.keymap` 下别的动作没有 `ctrl-x` 开头的键。Codex 认得出和弦时再比 `steer.json`（§2）里这个 `config.toml`（真实路径）的写入时刻和进程的启动时刻（`/proc/<pid>/stat` 的 starttime 加 `/proc/stat` 的 `btime`，到秒）：早于写入时刻报 `restart`；没有记录（用户自己写的和弦）报 `ready`。文件不存在、读不了、超过 1 MiB、不合法或者写法认不出都报 `setup`。解析结果按文件的路径、大小、修改时间和 inode 缓存。Claude 热加载 `keybindings.json`，刚写入的几秒里进程还不认（S34），`chat.send` 按完和弦核对不到会报 `keys`。 agy（ADR-0100）不写配置，只用它的默认键 `alt+m`（`prompt.submit_alternate`），没有 `restart`：读进程环境 `HOME` 下的 `.gemini/antigravity-cli/keybindings.json`，文件不存在是默认键位，报 `ready`；存在时要是一个 JSON 对象，值都是字符串数组，`prompt.submit_alternate` 没写或者含 `alt+m`、别的动作都不含 `alt+m` 才报 `ready`，否则（包括读不了、超过 1 MiB、不合法）报 `setup`。键名去掉空白、不分大小写比较。这时的 `setup` 没有设置项可以启用，客户端说明是 agy 的键位改了，运行中不能发。agy 热不热加载这个文件没实测：按了 `alt+m` 输入框没空，`chat.send` 报 `keys`（§6.20）。
  - Claude 的会话文件随版本变化。读不到、对不上或字段不认识时省略对应字段。Codex 的快照状态来自 ADR-0069 的 hook 落盘。
  - **pi**（ADR-0072）：按 agent 的 PID 从受管扩展读取状态和当前记录（附录 B）。校验 Unix socket 对端的用户和 PID，成功时取 `state`、`sessionId`、`transcriptPath`；`state` 是 `waiting` 时 `waiting` 为 `question`，扩展只在 pi 的 `ui_prompt` 对话框开着时等待，同 hook 落盘的说法。扩展不可用时，快照退回 ADR-0069 的 hook 落盘。
  - **OpenCode**（ADR-0071）：按窗格问 TUI 插件（附录 B 之外的私有 socket，同样校验对端），取 `state` 和当前打开的 `sessionId`，不给 `transcriptPath`。插件答了但没有打开会话（TUI 的首页）时不给 `sessionId`，立即生效；首页的按键层没有对话框、菜单、补全，并且有焦点输入框时给 `state: "idle"`（还没开始的对话，§5.5，ADR-0076），否则也不给 `state`。插件没答（超时、socket 不在、回复不合规）时，5 秒内沿用这个窗格上次读到的结果：TUI 忙着画回复或被短暂挂起时，终端不会因此以为 agent 离开了对话、拆掉 Chat 的订阅；超过 5 秒才不给。
  - **agy**（1.5.9 实测，S25，ADR-0061）：会话取 agy 进程 `/proc/<pid>/fd` 中指向 `<根>/antigravity-cli/presence/<id>.lock` 的链接；去掉内核加的 ` (deleted)` 后缀，根要过 `ValidSessionRoot`，记录路径由根和 id 按 §5.2 拼出并校验。不用 db 的 fd：`/clear` 后旧库还可能开着；presence 锁随 `/clear`、`/resume` 立即切换。第一条消息前没有锁，不带会话，只给状态（终端据此提供还没有记录的 Chat，§5.5）。状态只在认得出屏幕时给；输入框取夹着光标所在行的那两条整行宽（字符数等于窗格列数）的 `─` 之间的区域，首行以 `>` 加空格开头：

  | 屏幕 | state |
  |---|---|
  | 光标可见、在输入框里；输入框上沿正上方紧挨着一块行，去掉行首空白后都以 `┃` 开头（往上到第一行不是这样的为止，最多 16 行）；块里第一行去掉 `┃` 和两边空白后是 `<type> needs approval for <Tool>`，最后一个去掉 `┃` 和空白后不空的行是 `ctrl+k approve · alt+j manage`（1.5.16，S38，ADR-0110：子代理在等批准） | `waiting`，`subagent` |
  | 光标可见、在输入框里；从输入框的上沿往上，到空行、另一条整行宽的线、屏幕顶或 10 行为止，有一行是"第 0 列一个盲文字符（U+2800 到 U+28FF）、两个空格、接着非空白"（转圈行；它和上沿之间可以隔着 `└ Tip` 行、`▸` 开头的排队消息行和 `  ⎿  Sending to agent...` 行） | `running` |
  | 光标可见、在输入框里，上面没有转圈行 | `idle` |
  | 光标可见、屏幕上没有输入框；按下面光标隐藏的几行认得出等待的种类，§6.14 定位得到提示框、它正处于输入栏的编辑态（§6.14 agy 的 `form` 一段的 (a)），光标在当前项那一行下面、底栏上面（1.5.18：Write-in 的输入栏改显示终端自己的光标，ADR-0124 第 3 级实测） | `waiting`，种类同那几行 |
  | 光标隐藏；最后一条整行宽的线后面没有第二条；线下第一个非空行以 `Requesting permission for:` 开头 | `waiting`，`permission` |
  | 同上，以 `Question N/M:` 开头 | `waiting`，`question` |
  | 光标隐藏；底栏是改文件框的那条（`↑/↓ Navigate · f full diff`，可以带 ` · ctrl+r Review`，放不下时按段折成几行，§6.14 agy 的 `last`），底栏紧上面一行是空行，下面至多两个非空行（最后一行是状态栏；两行时上面那行是在框里按过 Esc 后出现的、以 `Esc disabled during file edits` 开头的提示），它上面从 1 起连续编号的选项上方最近的问话恰好是 `Accept this file edit?` 或 `Allow creation of this file?`，上面没有提问框的 `Question N/M:`，选项里没有 `Write-in...`、`Your answer:`（1.5.16，ADR-0110 §8 第 3 级实测：默认和计划模式下改文件、建文件之前的批准框；长 diff 会把顶线顶出屏幕，有没有顶线都一样） | `waiting`，`permission` |
  | 光标隐藏；屏幕上没有整行宽的线，底栏是在上一种框里按 `f` 看完整 diff 时的那一条（恰好是 `n/N next/prev diff · / search · ←/→ cycle file · c comment · d delete comment · esc back`，放不下时按段折成几行），底栏紧上面一行是空行，下面至多一个非空行（状态栏） | `waiting`，`permission` |
  | 光标隐藏；整屏没有整行宽的线（超长内容把顶线滚出了屏幕顶）；存在从 1 起连续编号的选项与提示框按键底栏，含 `tab Amend`、`ctrl+g `、`Yes/No, and tell …` 或永久写配置项 | `waiting`，`permission` |
  | 同上无顶线，存在从 1 起连续编号的选项与按键底栏，含 `Write-in...`、`Your answer:`、`esc Skip`、`esc Back` 或 `space Toggle` | `waiting`，`question` |
  | 其余（`/help`、`/model`、`/config` 之类的无编号面板、信任框、认不出的对话框） | 不报 |

    这一层只看纯文本和光标，不用颜色。`waiting` 的种类按表给 `permission`、`question`；其余不报。后台任务在跑时，输入框下沿之下还有任务行（`  ● [时:分:秒] <命令> running`）和第三条整行宽的线，再下面才是底栏；取夹着光标所在行的两条线，不受第三条线影响，`idle`、`running` 和空输入框的判断不变。批准框、提问出现时这些任务行不画，表里“最后一条整行宽的线后面没有第二条”的条件照旧成立。转圈行和输入框上沿之间可以隔着 `└ Tip: …` 一行、每条排队消息一行（`▸ <文字>`）和正在送出的那一批下面的 `  ⎿  Sending to agent...`（1.5.15，ADR-0100）；转圈行正上方可以紧贴历史里以 `> ` 开头的用户消息行，中间没有空行，不要求转圈行上方是空行。轮询 tmux 快照时，对声明了按屏幕读状态的能力、不在 copy-mode、没有结束的窗格，按 pane id 各截一次；纯文本、列数、光标位置和可见性一次 tmux 调用取回，有超时，超时当作读不到。只有轮询快照截屏，端口和 spawn 复用的快照不截。`chat.ready`（含 `interrupt`）、`chat.send`、`chat.interrupt`、`chat.prompt`、`chat.keys`、`chat.fill` 每次调用都在同一次 tmux 读取中取光标位置与可见性并复用当次屏幕得出 `agent.state`（ADR-0090 §1、§3）。

    **子代理等批准**（1.5.16，S38，ADR-0110）。表里第一行认出时另给 `blocked`。托盘在输入框下沿之下、下一条整行宽的线之前，每个子代理一行：去掉行首空白后以 `● Agent(` 开头，括号按配对找到收尾（`Agent(worker: Swarm Worker (adddoc))`），括号里第一个 `: ` 之前是 `type`、之后是 `role`；收尾之后同一行里有 `  Blocked · ` 的才算在等批准，它后面到下一个 ` · ` 之前（没有就到行尾）是 `tool`。一行一项，按屏幕上的顺序。提示块里第一个去掉行首空白后以 `┃ ● ` 开头的行是 `<Tool>(<detail>`，结尾的 `)` 有就去掉（块里只露出一个，太长时被截断）；块头的 `<Tool>` 和这一行的相同时，它给第一个 `type`、`tool` 都和块头相同的项作 `detail`。托盘里一项都没认出时，用块头给一项，只有 `type`、`tool` 和 `detail`。
    这一块不是提示框：`chat.prompt` 不把它当作提示框（`open` 为 `false`）；`chat.ready`、`chat.send`、`chat.interrupt`、插话（§6.15、§6.20）把 `waiting`/`subagent` 当作它下面的输入框：越过这一块再按上表找转圈行，有就是 `running`，没有就是 `idle`。
  - **Codex、pi**（ADR-0069）：它们不记自己的状态，声明了 `HookState`：serve 读它们的 hook 落在 `run/hookstate/` 的最后一条状态（§7.5）。每次轮询快照时列出这个目录，最多看 64 个名字是 `<数字>.json` 的条目；文件必须是当前用户拥有的常规文件、权限 0600、不超过 4 KiB，目录 0700，都不跟随符号链接，否则当作没有。一份文件用在一个窗格上要同时满足：`kind` 等于窗格 agent 的 kind；`pid` 等于窗格 agent 的 pid 或是它的子孙（hook 往上找到的是离自己最近的 agent 进程，serve 往下找到的是离窗格最近的，Codex 可能是 node 包装加二进制两个进程）；`/proc/<pid>/stat` 的 starttime 等于 `procStart`。几份都满足时用 `at` 最新的。取它的 `state`、`waiting`、`sessionId`、`transcriptPath`，再按 §7.5 的规则校验一次。`pid` 已经不存在、或者 starttime 和 `procStart` 不同的文件，serve 删掉：删之前取同一把目录锁，锁被 hook 占着就留到下一次，不等。
    它和别的自述不同：它就是 hook 报过的最后一条，hook 漏掉的转移（Codex 回合因 API 错误结束、Esc 关掉提示框）照样漏掉，不会比终端从 hook 收到的新。所以 `chat.ready`、`chat.send`、`chat.interrupt` 不读它，Codex 照旧靠 `ChatComposer` 放行。客户端照 §5.5 的自述规则合并它。
  - `state` 可以缺而 `sessionId`、`transcriptPath` 在。终端此时只更新已有条目的会话、记录和进程，不改状态、来源和时间、不新建条目；不影响“有没有人告知过状态”的判断（§5.5）。
- 快照里的会话按名字排序，窗口、窗格按 tmux 的顺序。tmux server 没在运行（还没有任何会话）时快照为空，不算错误。
- 名字、命令这些字段来自 tmux 和进程，终端按不可信文本显示（DESIGN §3.2 第 7 条）。

```jsonc
// tmux.newSession params
{
  "name": "ph-web-2",                           // 必填；已存在 → invalid_params
  "cwd": "/home/u/proj",                        // 必填
  "command": ["htop"],                          // 可选，argv 数组，由 serve 负责 shell 转义，tmux 直接运行它；省略 = 登录 shell
  "input": "command claude --resume 8f3c2a",    // 可选，见下；和 command 互斥
  "env": {"PHROURA_TAB": "t_5"},                // 可选
  "options": {"status": "off"},                 // 可选，会话级 tmux 选项
  "cols": 120, "rows": 40                       // 可选，见下
}
// tmux.newSession result
{"name": "ph-web-2"}

// tmux.killSession params
{"name": "ph-web-2"}
// 可选的 id、created 取自快照，给了就只关这个身份的会话，不看名字；身份对不上时返回 not_found。
// 终端自动关闭子会话时用（ADR-0018）：快照之后这个名字可能已经是另一个会话
{"name": "ph-web-2", "id": "$5", "created": "2026-11-06T01:00:00Z"}
// tmux.killSession result
{}

// tmux.renameSession params
{"name": "ph-web-2", "newName": "web-login"}
// tmux.renameSession result
{"name": "web-login"}
```

- `name`：1 到 64 个字符，不含 `.`、`:`（tmux 不允许）、`$`、`\`、空白和控制字符，否则返回 `invalid_params`。拒绝 `$`、`\` 是因为 tmux 存下的名字和要它建的不一样（所有版本把 `\` 存成两个，3.5 之前把 `$` 存成 `\$`），之后按名字就找不到。各个字符串参数（`name`、`input`、`env` 和 `options` 的值）不能含格式字符（Unicode Cf）、U+2028/U+2029 和 U+FFFD：解码时非法的 UTF-8 会变成 U+FFFD，拒绝它才拒绝得了非法字节。Phroura 自动起的名字是 `ph-<项目>-<n>`（ADR-0002），项目名里不合规则的字符换成 `_`，完整的规则见 §6.26 的 `launch.start`。
- `cwd`：绝对路径，或以 `~/` 开头（serve 展开）；目录不存在时返回 `not_found`。
- `env` 的键必须匹配 `^[A-Za-z_][A-Za-z0-9_]*$`；`options` 的键必须匹配 `^@?[a-z][a-z0-9-]{0,63}$`（tmux 选项名或 `@` 开头的用户选项），在会话建好后逐个 `set-option -t =<name>:` 设置（tmux 3.4 不认不带冒号的 `=<name>`）；`input` 发到 `=<name>:`，即这个会话当前窗口的当前窗格。
- tmux 把以 `;` 结尾的参数当作命令的分隔：serve 传给 tmux 的每个参数，结尾的 `;` 都写成 `\;`，tmux 读回字面的 `;`。以 `;` 结尾的 `input`、选项值照原样到达，不会截断成另一条 tmux 命令。例外只有 `agent.launch`（§6.12）的单独一个 `;` 参数，它就是用来分隔命令的。
- tmux 把 `new-session` 的 `-s`、`-c` 和 `rename-session` 的新名字当格式展开，而格式里的 `#(cmd)` 会执行 `cmd`：一个叫这个名字的目录或会话不能就这样传进去。名字经 `proto.TmuxLiteral`：`#` 写成 `##`，紧贴 `[` 的一串 `#` 除外，tmux 会原样保留它们，翻倍了读回来就是另一个名字，之后按名字定位都会落空；目录不传 `-c`，tmux 客户端直接在那个目录里运行，新会话从客户端的目录开始。
- `input`：会话照常起登录 shell，serve 再把这一行当作用户输入发进去（`tmux send-keys -l` 发文字，再发 `Enter`），一键新建和恢复 agent 都用它（ADR-0006）。内容是用户在设置里写的启动命令或恢复命令，终端原样转发、不做转义；必须是一行，含换行或其它控制字符时返回 `invalid_params`。同时给了 `command` 和 `input` 也返回 `invalid_params`。
- 会话建好就返回，不等 `input` 里的程序起来。serve 建好后叫轮询 goroutine 立刻查一次，新会话很快在 `tmux.changed` 里出现，不用等下一个间隔。`tmux.changed` 只由这个 goroutine 发，快照才不会倒退。
- `cols`、`rows`：可选，1 到 10000 的整数，超出返回 `invalid_params`（tmux 对过大的值报错，对 10001 又悄悄改成 10000）；0 等于没给。新会话的窗口尺寸（`new-session -x -y`）。终端新建时给目标窗格的尺寸，界面还没布局时不给；没有 client 挂着的会话不给就是 tmux 默认的 80×24。
- `tmux.killSession` 的 `name` 可以是不合 newSession 规则的已有会话名（比如用户自己建的带空格的会话），但不能为空、超过 256 个字符，或含 `.`、`:`、控制字符：这几种会被 tmux 当作窗口、窗格的目标，关掉别的会话，返回 `invalid_params`。会话不存在时返回 `not_found`。
- `tmux.renameSession`：`name` 按 killSession 的规则，`newName` 按 newSession 的 `name` 规则，不合规则返回 `invalid_params`；`name` 不存在返回 `not_found`，`newName` 已被别的会话占用返回 `invalid_params`，两者相同时什么也不做、直接成功。挂载着这个会话的客户端跟着改名，不会断开；新名字在下一次 `tmux.changed` 里出现。
- 挂载会话时，终端在带 PTY 的 session 通道里执行 `tmux attach -t =<name>`（`=` 前缀表示精确匹配）。
- 服务器没有 tmux 时，这几个方法返回 `unsupported`。

#### `tmux.search`

终端的搜索条（DESIGN §9.12）。tmux 把终端切到备用屏，历史输出只在 tmux 里，所以在窗格的 copy-mode 里搜（ADR-0013）。

```jsonc
// tmux.search params
{"session": "ph-web-1", "action": "find", "text": "error"}
// tmux.search result
{"active": true, "found": true, "total": 12, "selected": 1}
```

- `session`：按 killSession 的 `name` 规则，不合规则返回 `invalid_params`；不存在返回 `not_found`。搜的是 `=<session>:`，即这个会话当前窗口的当前窗格；`find` 时记下这个窗格，之后的 `next`、`previous`、`end` 都对它做，用户中途换了窗格也不会动到别的窗格。
- `action`：下面四个之一，其它值返回 `invalid_params`。`text` 只属于 `find`，别的动作带了也不看。
  - `find`：进 copy-mode（已经在就留在里面），同步到窗格的最新内容（`refresh-from-pane`），回到历史底部，再朝更早的方向搜 `text`（`search-backward-text`）。`text` 是字面文字，不是正则：1 到 256 个字符，不含控制字符、格式字符（Unicode Cf）、U+2028/U+2029 和 U+FFFD，否则返回 `invalid_params`。大小写规则跟 tmux：全是小写时不分大小写，含大写时区分。同一次搜索里改了 `text` 就再调一次 `find`。
  - `next`：跳到更早的一个命中（`search-again`），到头回绕（tmux 的 `wrap-search`，默认开）。
  - `previous`：跳到更新的一个命中（`search-reverse`）。tmux 换方向时第一下停在同一个命中上，serve 再跳一次，调用方看到的总是换了一个。
  - `end`：退出 copy-mode（`cancel`）。窗格不在任何模式里、或者已经关掉时什么也不做，直接成功。
- 结果：
  - `active`：窗格现在在 copy-mode 里。`next`、`previous` 时窗格已经不在（用户在里面按了 `q`、换了窗格的内容），或者用户换到了别的窗格（serve 先让原来的窗格退出 copy-mode），返回 `false`，其余字段为零，serve 不会替它再进去。
  - `found`：光标停在一个命中上。`find` 没搜到时为 `false`，窗格仍留在 copy-mode 里，等下一次 `find` 或 `end`。
  - `total`：最近一次 `find` 那一刻窗格历史里的命中数，按屏幕上的行逐行数，所以跨折行的命中不计。`find` 没搜到时为 0；光标停在命中上而一个也没数到时（只有跨折行的命中，或者 serve 重启过）为 1。
  - `selected`：光标所在命中的序号，1 是最新的；算不出来时为 0（比如它正是一个跨折行的命中）。调用方只显示 `total`。
- 搜索期间窗格的画面停在 copy-mode 里，里面的程序照常运行，输出继续进历史；`end` 之后回到最新。高亮颜色是 tmux 的 `copy-mode-match-style`、`copy-mode-current-match-style`，经终端的调色板显示。
- tmux 早于 3.2（没有 `refresh-from-pane`）或服务器没有 tmux 时返回 `unsupported`，别的 tmux 失败返回 `internal_error`，错误信息是固定的英文短句。
- 窗格的内容和 `text` 只在 serve 进程里用来数命中，不进日志、错误信息和结果（不变量 3）。

### 6.6 `path.resolve`

Ctrl+点击时，终端把 `OpenLink` 拿到的文本连同窗格一起发给 serve。

```jsonc
// params
{"text": "src/app.ts:42:7", "pane": "%3", "cwd": null}   // pane 与 cwd 至少给一个
// result（找到）
{"path": "/home/u/proj/src/app.ts", "line": 42, "column": 7, "kind": "file"}  // kind: "file" | "dir"
// result（没找到）
{"path": null}
```

- **识别的格式**：`file`、`file:line`、`file:line:col`、`file(line,col)`、`file#Lline`、`file#Lline-Lend`（取起始行，`-` 后的 `L` 可省）；git diff 风格的 `a/`、`b/` 前缀会去掉再试。
- **解析顺序**（取第一个存在的）：
  1. 绝对路径或 `~` 开头 → 直接使用；
  2. 窗格的 `pane_current_path`；
  3. 窗格进程树中 agent 进程（§5.2 的规则）的 cwd；
  4. 第 2 步目录所在的 git 仓库根目录；
  5. 参数中的 `cwd`。
- `text` 最多 4096 字符、不含控制字符；`pane` 形如 `%3`；`cwd` 是绝对路径。不合规则返回 `invalid_params`。
- 只返回存在的普通文件或目录，其余（设备、socket 等）当作没找到。

### 6.7 `sessions.list`

读取服务器上各 agent 自己的会话记录，供左栏展示"项目 → 会话"、会话行的标题（DESIGN §9.2）和一键恢复。

```jsonc
// params：全部可选
{
  "agents": ["claude", "codex"],
  "since": "2026-10-01T00:00:00Z",
  "limit": 200,
  "roots": {                                     // 各 agent 的配置目录，省略的 agent 用默认值
    "claude": ["~/.claude", "~/.claude-profiles/*"],  // 默认 ["~/.claude"]
    "codex": ["~/.codex"]                        // 默认 ["~/.codex"]
  }
}
// result
{"sessions": [{
  "agent": "claude",
  "id": "8f3c2a…",
  "cwd": "/home/u/proj",
  "title": "修复登录页跳转…",   // 见下面各 agent 的规则；没有时为 ""
  "startedAt": "2026-10-30T08:00:00Z",
  "updatedAt": "2026-10-31T11:40:00Z",
  "root": "/home/u/.claude-profiles/alt2",      // 记录所在的配置目录，展开后的绝对路径
  "transcriptPath": "/home/u/.claude-profiles/alt2/projects/-home-u-proj/8f3c2a….jsonl"
}]}
```

- `roots` 由终端给：设置页 agent 分组里的"会话记录目录"，加上 hook 报来的 `transcriptPath` 所在的配置目录（ADR-0006）。serve 展开开头的 `~` 和路径里的 `*`（按 `path.Match` 逐段匹配），不存在的目录跳过。
- 不返回恢复命令：终端按设置里的恢复命令拼，`{id}` 换成 `id`（ADR-0006）。
- `id` 必须匹配 `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`（Claude Code 和 Codex 的会话 ID 都是 UUID）。拼出的恢复命令会在 shell 里执行，而 `id` 来自文件名、记录内容或 hook，按不可信处理：serve 跳过 `id` 不合规则的记录；终端拼命令前再查一次，hook 报来的 `agent.sessionId` 也一样，不合规则就不提供恢复。
- `since` 按 `updatedAt` 过滤；结果按 `updatedAt` 从新到旧排，最多 `limit` 条（默认 200，上限 1000），编码后整条响应超过单条消息上限（§4.1）时从旧的一端截掉。
- `title` 去掉控制字符、连续空白并成一个空格，截断到 80 字符。终端照样按不可信文本显示。
- `role`：可选，这个对话记在 `roles.json` 里时给它的角色，现在只有 `"coordinator"`（§6.5，ADR-0130）。客户端据此把它恢复成协调者会话（`launch.start` 带 `role`，§6.26）。
- 按 agent 写适配器，目前四个：
  - **Claude Code**：`<root>/projects/*/*.jsonl`（子目录里的子代理记录不算），`id` 是文件名去掉 `.jsonl`。`cwd` 和 `startedAt` 取开头第一条带它们的记录（目录名的编码有损，不可靠）；`updatedAt` 取结尾最后一条带 `timestamp` 的记录，没有就用 mtime。`title` 依次取（同 Claude Code 自己的顺序）：用户 `/rename` 起的名字，结尾里最后一条 `type: "custom-title"` 的 `customTitle`；Claude 写的标题，结尾里最后一条 `type: "ai-title"` 的 `aiTitle`；`type: "summary"` 的 `summary`；开头里第一条用户消息（`type: "user"`，不是 `isMeta`、`isSidechain`，内容是字符串或第一个 `text` 块，不以 `<` 开头）。Claude 在回合结束时把 `custom-title`、`ai-title` 再写一遍到结尾，一个长回合里它们会被挤出结尾的窗口；带图的第一条消息一行就能超过开头的窗口。所以结尾里两种标题都没有时，从文件开头往下逐行找第一条 `custom-title` 或 `ai-title`（优先前者）和第一条用户消息，最多读 2 MiB，两样都找到就停：Claude 第一次写标题是在第一条消息和随它附带的内容之后，实测都在开头 1.7 MiB 以内（2026-11-23）。开头读不到 `cwd` 的文件跳过。读到的记录（头尾两段）的 `entrypoint` 全以 `sdk-` 开头（`claude -p`、SDK，交互式是 `cli`）的也跳过，和 Codex 的 `exec` 一样：对话归发起它的程序，列出来的话每派发一次就多一行。其中也有别的 `entrypoint` 的照常列出：用户自己的对话被脚本续接过，还是用户的。默认的恢复命令是 `claude --resume <id>`。
  - **Codex**：`<root>/sessions/**/rollout-*.jsonl`，首行 `type: "session_meta"` 的 `payload` 里有 `id`、`cwd`、`timestamp`（作 `startedAt`）；`updatedAt` 用 mtime。`payload.source` 是对象（子代理）、为 `"exec"` 或 `"mcp"`、或带 `parent_thread_id` 的跳过。`title` 依次取：`<root>/session_index.jsonl` 里该 `id` 最后一条的 `thread_name`；`<root>/history.jsonl` 里该会话（`session_id`）第一条的 `text`。这两个索引各只读结尾最多 1 MiB。默认的恢复命令是 `codex --no-daemon resume <id>`（§5.2）。
  - **pi**：`<root>/sessions/*/*.jsonl`，首行 `type: "session"` 里有 `id`、`cwd`、`timestamp`（作 `startedAt`），首行不是它或缺 `id`、`cwd` 的文件跳过。`updatedAt` 取结尾最后一条带 `timestamp` 的记录，没有就用 mtime。`title` 依次取：最后一条 `type: "session_info"` 的 `name`（先找结尾，再找开头）；开头里第一条 `type: "message"`、`message.role` 为 `user` 的消息的第一个 `text` 块。默认的恢复命令是 `pi --session <id>`。
  - **agy**（ADR-0061）：候选是 `<root>/antigravity-cli/brain/<小写 UUID>/.system_generated/logs/transcript_full.jsonl`，id 取路径，`updatedAt` 取 mtime，`startedAt` 取首行的 `created_at`。首行开头必须是 `{"step_index":<n>,"source":"USER_EXPLICIT","type":"USER_INPUT"`（`<n>` 是步骤下标，键序固定，按前缀比，不要求整行落在读取窗口内），否则跳过并记住不用再读：子 agent 的记录以 `SYSTEM_MESSAGE` 开头；fork 的首行是 `USER_INPUT`，照常列。工作流的代理（ADR-0110，1.5.16）首行也是 `USER_INPUT`，但 `<USER_REQUEST>` 里的正文以 agy 给它们固定加的一句结尾：一个空行，接着 `When you are done, call the finish tool with your result.`。这样的也跳过并记住；这一句不在开头的读取窗口里时照常列。cwd 依次取 `<root>/antigravity-cli/cache/conversation_metadata.json` 的 `conversations.<id>.summary.WorkspaceURIs` 第一项（只认 `file://` URI，去前缀、解百分号后必须是绝对路径）；`cache/last_conversations.json`（`{工作区: 会话 id}`）里值等于 id 的工作区；`history.jsonl` 中 `conversationId` 等于 id 的最后一行的 `workspace`，后两者也在 `<root>/antigravity-cli/` 下。标题依次取 `<root>/antigravity-cli/annotations/<id>.pbtxt` 的 `title`、索引的 `Title`、`Preview`、第一条用户消息（按 §6.13 提取）。agy 在第一条消息之后不久生成的标题、用户在 `/resume` 里按 F2 改的名字都立刻写进 annotations（1.5.17 实测）；`conversation_metadata.json` 只在 agy 启动时重写，进行中的会话在里面没有标题。annotations 是 protobuf 文本格式（`title:"…" plan_execute:true`），只取顶层的 `title` 字符串，按这种格式的转义解开；文件名不是小写 UUID 加 `.pbtxt`、超过 64 KiB、读不出标题的都当作没有，退到后面几种。它在每次列出时读（按文件缓存），不跟记录一起缓存，所以改名不用等下一个回合就能列出。cwd 和后三种标题在读记录时一起取；找不到 cwd 的这次不列，也不缓存。一次扫描各索引只读一次，沿用按文件缓存；`conversation_metadata.json` 整读，上限 4 MiB，超过或解析失败当作没有，退到后两份；`history.jsonl` 读结尾的窗口。默认恢复命令是 `agy --conversation <id>`。

- 这些都是 agent 的**内部格式**，随版本变化。适配器只读记录文件开头和结尾各最多 64 KiB 和文件 mtime（Claude Code 结尾里没有标题时另读开头最多 2 MiB，见上）；某一行解析失败只跳过这一行，整个文件读不出需要的字段就跳过该文件，不让整个调用失败。
- 按 `(路径, mtime, size)` 缓存解析结果；agy 缺 cwd 的记录除外，索引之后可能补全它。
- "项目"是用户在终端里维护的文件夹列表（ADR-0032），serve 不返回项目列表；终端把对话按 `cwd` 归进最深的项目。

### 6.8 `git.changes` / `git.fileVersions`

```jsonc
// git.changes params
{"repo": "/home/u/proj", "base": "HEAD"}
// git.changes result
{
  "root": "/home/u/proj", "branch": "main", "head": "a1b2c3d…",   // head：完整哈希；还没有提交时为 null
  "files": [
    {"path": "src/app.ts", "status": "M", "oldPath": null, "staged": false, "additions": 3, "deletions": 1},
    {"path": "src/new.ts", "status": "?", "oldPath": null, "staged": false, "additions": 20, "deletions": 0}
  ]
}
// status: M 修改 / A 新增 / D 删除 / R 重命名 / ? 未跟踪

// git.fileVersions params
{"repo": "/home/u/proj", "path": "src/app.ts", "base": "HEAD", "staged": false}
// git.fileVersions result
{"old": "…", "new": "…", "binary": false, "truncated": false}
```

可选的参数和字段（ADR-0031）：

```jsonc
// git.changes params：比较两个提交，不看工作区；这里是 feat 从 main 分叉之后的改动
{"repo": "/home/u/proj", "base": "main", "head": "feat", "mergeBase": true}
// git.changes result：这里是工作区相对分叉点（给了 base 和 mergeBase，没给 head），停在一次没做完的 rebase 上
{
  "root": "/home/u/proj", "branch": "feat", "head": "c3d4e5f…",
  "upstream": "origin/feat", "ahead": 2, "behind": 0,
  "operation": "rebase",
  "fetchedAt": "2026-11-10T02:00:00Z",
  "compared": {"base": "a1b2c3d…", "head": null},
  "files": [
    {"path": "src/app.ts", "status": "U", "oldPath": null, "staged": false, "additions": 9, "deletions": 2}
  ]
}
// git.fileVersions params：一个提交里的一个文件，相对它的第一个父提交
{"repo": "/home/u/proj", "path": "src/app.ts", "head": "c3d4e5f", "staged": false}
// git.changes params：按暂存区分开（split），给"已暂存""未暂存"两组
{"repo": "/home/u/proj", "split": true}
// git.fileVersions params：未暂存那一组的一个文件，old 是暂存区的版本
{"repo": "/home/u/proj", "path": "src/app.ts", "staged": false, "split": true}
// git.fileVersions result：带两侧的版本号，可以做 hunk 级的操作
{"old": "…", "new": "…", "binary": false, "truncated": false, "oldId": "9f86d081…", "newId": "2c26b46b…", "hunks": true}
```

- 不是 git 仓库 → `not_found`；服务器没有 git → `unsupported`。
- `base` 省略时为 `HEAD`。只接受提交名（分支、标签、哈希、`HEAD~1`、`@{u}` 这类），以 `-` 开头、含 `:` 或空白的返回 `invalid_params`；不存在 → `not_found`。仓库还没有提交、`base` 省略或为 `HEAD` 时以空树作 base：`head` 为 null，所有文件按新增算。
- `files` 里 `(path, staged)` 唯一：同一文件既有暂存又有未暂存的改动时出现两条，`staged: true` 的是暂存区相对 base，另一条是工作区相对 base。未跟踪文件 `staged: false`。
- `files` 最多 2000 条，超出时截断，结果带 `"truncated": true`（未截断时省略）。
- `old` 为 base 版本，`new` 为工作区版本（`staged: true` 时为暂存区版本）；新增文件的 `old` 为 null，删除文件的 `new` 为 null。`path` 相对仓库根目录，不能是绝对路径或含 `..` 段。
- 每侧内容上限 384 KiB，超出时 `truncated: true`、该侧为 null；两侧编码后整条响应仍超过单条消息上限（§4.1）时，两侧都为 null、`truncated: true`。非 UTF-8 或含 NUL 的内容视为二进制：`binary: true`、内容为 null。工作区里的符号链接按链接文本比较（git 存的也是它），不跟随。
- serve 跑 git 不经 shell，关掉 pager、外部 diff、textconv 和 fsmonitor，不加可选锁；整个请求最多 5 秒，从 serve 收到请求算起。
- **回复的顺序**（`git.changes` 和下面的 `git.worktrees`，ADR-0126）：`hello` 处理完以后，这两个方法不进逐个处理的队列，serve 读到就开始处理，前面有慢的请求（等图片的 `chat.send`）也不用等；读完才回复，回复可能排在先来或后来的请求的回复之前或之后，终端按 `id` 对回复。它们是终端轮询得最勤的请求，负载高时一个就要读满 5 秒，排队会挡住后面所有的请求。终端等不到回复只放弃这一次，不关通道 B（§6.1）。这两个方法合计同时最多处理 32 个，再来的立即回 `rate_limited`。`git.fileVersions` 照旧按顺序处理。
- **受控配置视图**（ADR-0121，本节和 §6.12 的所有读共用）：每次读先在 `~/.phroura/run/gitview/view-<boot_id>-<PID 命名空间>-<serve 的进程号>-<随机名>/`（`gitview` 0700，路径上的 `.phroura`、`run`、`gitview` 都不能是符号链接）建一个影子 git 目录，这一次的 git 命令都带 `GIT_DIR=<影子>`、`GIT_WORK_TREE=<工作树根>`、`GIT_OBJECT_DIRECTORY=<真实的对象库>`，读完就删，serve 启动时清掉同一次开机、同一 PID 命名空间里建它的进程已经不在的和一天以前的；视图不跨过写作业，写完要读就新开。影子里 common dir 的条目都链回原仓库，只有 `HEAD` 复制、`config` 生成（linked worktree 另有一层：它自己 git 目录的条目链回去，`HEAD` 复制，`commondir` 指向影子）。生成的 `config` 取仓库层（`config --local --includes --list -z`，开着 `extensions.worktreeConfig` 时接上 `--worktree` 那一层）里白名单内的键：仓库格式和 `extensions`、读工作区要用的 `core.*`、`index.*`、改名检测、`remote.<名>.fetch`、`remote.<名>.url`（值换成占位）、`branch.<名>.remote/merge`、子模块的路径和 ignore；过滤器、驱动、hook、fsmonitor、pager、颜色、别名、凭据、签名、URL 改写一律不进。全局和系统层照常读，其中的过滤器经影子枚举后照下面的办法用 `-c` 清空，其中有部分克隆的设置时同样不运行。全局配置里按仓库位置或远端地址生效的条件 include 在视图里按影子判断，通常不生效。所以仓库配置在读的途中被改也不影响这一次读。报路径的布局命令（`worktree list`、`rev-parse --git-dir`、`--git-common-dir`、`--absolute-git-dir`）不读工作区内容，在影子外跑；建影子要的布局和配置快照也在影子外取。影子建不起来时这一次读不运行 git，按各方法现有的错误返回，不退回不受控的运行。读工作区的 `status`、`diff` 一律带 `--ignore-submodules=dirty`：只比子模块检出的提交，不在子模块里起 git，子模块里未提交的改动不计入。
- 嵌套在工作区里的 linked worktree（未跟踪的目录，它的 `.git` 是内容以 `gitdir:` 开头的文件）不算这个工作区的改动，不进 `files`：差异显示不了目录，它的改动属于它自己的工作区（`git.worktrees`）。
- **`head`**（两个方法都有）：给了就比较提交 `base` 到提交 `head`，不看工作区和暂存区，`new` 取自 `head`。这时 `base` 省略表示 `head` 的第一个父提交，`head` 没有父提交时以空树为基准，这就是"这个提交改了什么"。写法规则同 `base`，不存在 → `not_found`。`files` 里都是 `staged: false`，没有 `?` 和 `U`；`git.fileVersions` 同时给 `staged: true` → `invalid_params`。
- **`mergeBase: true`**（两个方法都有）：把基准换成 `base` 和另一侧的合并基（`git merge-base`，有几个时取第一个）；另一侧是 `head`，没给 `head` 时是 `HEAD`。要同时给 `base`，否则 `invalid_params`；没有共同祖先 → `not_found`。
- **`compared`**：给了 `head` 或 `mergeBase` 时才有，是实际比较的两端的完整哈希。`base` 为 null 表示空树，`head` 为 null 表示工作区。
- **冲突**：索引里有未合并条目的路径只出一条，`status` 为 `U`、`staged: false`，增删行数是工作区相对基准的。`git.fileVersions` 对它照常给基准和工作区两侧，工作区那一侧带着冲突标记。
- **工作区的状态**，不管有没有 `head` 都带：
  - `upstream` 是当前分支的上游的短名；没设上游或 HEAD 游离时省略。`ahead`、`behind` 是 HEAD 有而上游没有、上游有而 HEAD 没有的提交数；上游设了但那个引用已经不在时，`upstream` 照常给，这两个省略。只比本地已有的引用，serve 不联网。
  - `fetchedAt` 是上次 fetch 的时间：这个 worktree 的 git 目录和 common dir 里 `FETCH_HEAD` 较新的 mtime；没有这个文件时省略。
  - `operation` 是没做完的操作，没有时省略。serve 只看这个 worktree 的 git 目录里的标记，不解析 `git status` 的文字，按这个顺序取第一个：`rebase`（有 `rebase-merge`，或有 `rebase-apply` 而没有 `rebase-apply/applying`）、`am`（有 `rebase-apply/applying`）、`merge`（`MERGE_HEAD`）、`cherry-pick`（`CHERRY_PICK_HEAD`）、`revert`（`REVERT_HEAD`）、`bisect`（`BISECT_LOG`）。
- **`split: true`**（两个方法都有，ADR-0031 阶段 2）：按暂存区把改动分成两段，给 Git 标签的"已暂存""未暂存"两组和它们的按钮用。只能和省略的或为 `HEAD` 的 `base` 一起给，同时给 `head` 或 `mergeBase` 返回 `invalid_params`。这时 `staged: true` 的仍是暂存区相对 HEAD；`staged: false` 的已跟踪文件换成**工作区相对暂存区**，`status` 取工作区那一列（`M`、`D`），增删行数也按这一段算；未跟踪和冲突的照旧。`git.fileVersions` 给了 `split`、`staged: false` 时，`old` 是暂存区的版本（`:0:<path>`），暂存区里没有它（未跟踪、冲突）时为 null。仓库还没有提交时，HEAD 按空树算。仓库配置的过滤器在受控配置视图里不存在，全局的被清空（上面），守 ADR-0031 的"读不执行仓库配置的程序"，给不给 `split` 都一样；代价是 stat 信息过期的过滤文件（比如被 touch 过的 LFS 文件）会显示成改动，暂存它时真正的过滤器运行，git 发现没有变化，刷新后这一条消失。
- **`oldId`、`newId`**（`git.fileVersions` 的结果）：两侧各自的版本号，是 serve 返回的那份字节的 SHA-256 十六进制，那一侧为 null 时省略。终端不解析，hunk 操作时原样交回 `git.run`，serve 据此确认这段时间里两侧都没变。
- **`hunks: true`**（`git.fileVersions` 的结果）：可以对这个文件做 hunk 级的操作（`git.run`），否则省略，终端只给文件级的。条件全满足才给：给了 `split`；两侧都有文本（不为 null）；两侧都不含 `\r`；路径的 `filter`、`ident`、`working-tree-encoding` 属性都没设（`check-attr`，只读，不执行程序）；`staged: false` 的那一段另外要求 git 写回工作区时不会把 LF 换成 CRLF。后几条不满足时，暂存区里存的字节可能不等于工作区的：换行转换、过滤器（含 LFS）、关键字展开、编码转换都会让由显示的文本拼出的补丁静默地写错（`spikes/17-git-write` G-hunk）。读进暂存区时 `text`、`eol` 和 `core.autocrlf` 只把 CRLF 换成 LF，文本里没有 `\r` 时什么也不做，所以按块暂存、取消暂存（`apply --cached`，不经过转换）不看它们；按块丢弃是 `apply` 写工作区，写出时会按它们把每一行的 LF 换成 CRLF，整个文件都变（`core.autocrlf=true` 实测）。所以未暂存那一段还按 git 的 `convert.c`（`convert_attrs`、`output_eol`）判断：`text`、`crlf`（旧写法）、`eol` 三个属性加配置 `core.autocrlf`、`core.eol`（`config -z --get-regexp '^core\.(autocrlf|eol)$'`），结论是 `text`/`auto` 遇上 CRLF 的换行规则时不给；`text=auto` 时 git 还会看内容，这里一律按会转换算。读不出属性或配置也不给。属性和配置按 serve 自己的环境读，作业在登录 shell 的环境里跑（下面的"环境"），两者的 `HOME`、`XDG_CONFIG_HOME`、`GIT_CONFIG_GLOBAL` 不同时结论可能不一致，和 `filter` 那几项一样是已知的限制。

#### `git.worktrees`

只读的通道 B 查询，由终端的差异视图、文件浏览和自动显示变更调用（DESIGN §9.8、§9.11.5、§9.11.8，ADR-0014），不涉及通道 A 的权限确认，也没有 agent CLI 映射。

```jsonc
// git.worktrees params
{"repo": "/home/u/proj/src"}   // 绝对路径，可以是任一 worktree 里的任何目录
// git.worktrees result
{
  "current": "/home/u/proj-feat",   // repo 所在 worktree 的根目录
  "worktrees": [
    {"path": "/home/u/proj", "branch": "main", "head": "a1b2c3d…", "main": true, "changes": 0, "state": "9f86d081…", "base": "main", "baseAhead": 0, "baseBehind": 0},
    {"path": "/home/u/proj-feat", "branch": "feat", "head": "c3d4e5f…", "main": false, "changes": 3, "state": "2c26b46b…", "createdAt": "2026-10-30T08:00:00Z",
     "upstream": "origin/feat", "ahead": 1, "behind": 0, "base": "main", "baseAhead": 1, "baseBehind": 0},
    {"path": "/home/u/proj-old", "branch": "", "head": "e5f6a7b…", "main": false, "changes": null, "state": null}
  ]
}
```

- 不是 git 仓库 → `not_found`；服务器没有 git → `unsupported`；`repo` 不是绝对路径或含 NUL → `invalid_params`；列出失败 → `internal_error`。
- `worktrees` 按 `git worktree list` 的顺序，第一项是主 worktree（`main: true`）。裸仓库本身、标记为 `prunable` 的和目录已经不存在的条目不列；因此裸仓库的 linked worktree 全都是 `main: false`。最多 32 条，超出时截断，结果带 `"truncated": true`（未截断时省略）。`current` 不在截断后的列表里时照常返回。
- `branch` 是分支短名，HEAD 游离时为 `""`；`head` 是完整哈希，还没有提交时为 null。
- `changes` 是这个工作区里改动的路径数（`git status --porcelain=v1 -z --untracked-files=all --ignore-submodules=dirty` 的条数，重命名算一条，不含上面 §6.8 说的嵌套 linked worktree）。子模块只比检出的提交，不进子模块跑 `status`：子模块自己配置的过滤器不会被执行，子模块里未提交的改动也不计入。每棵树的 `status` 在它自己的受控配置视图里跑（§6.8）；全局或系统配置里有名字带 `=` 的过滤器时没法用 `-c` 覆盖（`-c` 在第一个 `=` 处切开），遇到时这一条不运行 `status`，`changes`、`state` 为 null，主 worktree 遇到时整个调用 `internal_error`；仓库配置里的过滤器不进视图，名字怎样都不影响。`state` 是这些改动的不透明指纹：对每条状态记录加上该路径的 lstat 结果（大小和 mtime，最多 2000 条，取不到就只算记录）求 SHA-256 的十六进制。终端只比较它是否相等，不解析。同一文件被再次修改时 `state` 也会变，被 git 忽略的文件变化不影响它。没有改动时 `changes` 为 0，`state` 是空输入的指纹。
- 某个 worktree 的状态在时限内读不出来时，用下面说的同一份的旧读数；没有能用的读数时，那一条的 `changes` 和 `state` 都为 null，其余照常返回，不让整个调用失败。
- `upstream`、`ahead`、`behind` 是这个 worktree 检出的分支相对上游的状态，含义和省略规则同 `git.changes`（ADR-0031）。它们取自同一次 `git status` 的分支行（`-b`），不多跑进程；状态读不出来时和 HEAD 游离时省略。
- `base`、`baseAhead`、`baseBehind`（都可选，ADR-0091）：相对仓库默认分支（按 `git.refs` 的 `default` 规则取 `origin/HEAD`、唯一远端 `HEAD`、本地 `main` 或本地 `master`）的状态。`base` 为默认分支短名；`baseAhead`、`baseBehind` 是 `git rev-list --left-right --count <默认分支>...<head>` 算出的当前提交领先、落后默认分支的提交数。没有默认分支、`head` 为 null（还没有提交）时省略；时限内算不出时用下面说的同一份旧读数里的，也没有就省略。
- `createdAt` 是 linked worktree 的创建时间：它的 git 目录（工作区的 `.git` 文件指出）里 `commondir` 文件的 mtime。这个文件只有 `git worktree add` 写，`git worktree move`、`repair` 和平常的提交都不碰它。主 worktree 和取不到时省略。
- **读数的复用**（ADR-0126）：一个 worktree 来自 `status` 和 `rev-list` 的字段（`changes`、`state`、`upstream`、`ahead`、`behind`、`baseAhead`、`baseBehind`）是一份读数。serve 在自己的进程里按 worktree 记下最近的一份和它开始读的时刻；路径、`branch`、`head`、默认分支都对得上才算同一份，对不上就当作没有。重读时 `status -b` 报的本地分支和列表里的 `branch` 不一样（读的当中切了分支），算这次读失败。`status` 读失败时整份读数不更新；只是 `rev-list` 失败时，`status` 的字段照常更新，`baseAhead`、`baseBehind` 沿用同一份旧读数里的。`repo` 所在的 worktree（`current`）的读数是 2 秒内开始读的就直接用；其余 worktree 的读数在这个仓库的重读间隔内就直接用。重读间隔 = 其余 worktree 的条数 × 这个仓库每次重读的平均耗时（指数移动平均，新值占 0.25，从拿到名额起算，含建视图、`rev-list` 和 `status`），限在 2 到 60 秒之间，也就是 4 路并发下全部重读一遍的估计耗时的 4 倍：服务器闲时和以前一样几乎每次都读，负载高时自动放慢。同一个 worktree 同一时间只读一次，后来的请求等这一次的结果。
- 重读不跟着请求结束：整个 serve 同时最多跑 4 个，等名额最多 5 秒，拿到名额后最多 5 秒。请求只等到收到后 5 秒，还没读完的条目用同一份的旧读数，没有就是 null；没读完的接着读，存下来留给之后的请求。读失败的保留旧读数，在它再次变旧之前不重试。列表没截断时，不在列表里的 worktree 的读数删掉；最多记 64 个仓库，多了删最久没被查过的。`root`、worktree 列表、默认分支和 `createdAt` 每次请求照旧现读。
- git 的环境隔离和输出上限同 `git.changes`。路径来自服务器，终端按不可信文本显示。

#### `git.ignored`

只读的通道 B 查询，由终端文件浏览调用，不涉及通道 A 的权限确认，也没有 agent CLI 映射。

```jsonc
// git.ignored params
{"dir": "/home/u/proj/src", "names": ["dist", "app.log", "main.go"]}
// git.ignored result
{"ignored": ["dist", "app.log"]}
```

- `dir` 是绝对路径；`names` 为这一层的 1–2000 个条目名，每个为非空、有效 UTF-8 的单个路径段，不含 `/`、NUL，不是 `.` 或 `..`。不符合时返回 `invalid_params`。
- `dir` 不在 git 工作区里 → `not_found`；服务器没有 git → `unsupported`；查询失败或超过整个请求 5 秒的时限 → `internal_error`；结果超过单条消息上限 → `too_large`。
- 语义同 `git check-ignore`：已跟踪的文件不算忽略。serve 用 lstat 判断是否为目录，目录按带结尾 `/` 的路径查询，以支持只匹配目录的规则；符号链接按文件查询、不跟随。读取期间消失或无法 lstat 的条目跳过。`.git` 本身不报告。`ignored` 只包含输入的条目名，按输入顺序去重；没有匹配时为 `[]`。
- 不经 shell，关掉 pager、fsmonitor、外部 diff 和 textconv，不加可选锁（`GIT_OPTIONAL_LOCKS=0`），在受控配置视图里跑（§6.8）。名字用 `check-ignore --stdin -z` 传入，不放进命令行参数；每个路径加 `./` 前缀，避免带冒号等名字被解释成特殊路径。沿用 `git.changes` 的环境隔离和输出上限。

#### `git.log`

只读的通道 B 查询，由终端的历史视图和提交图调用（ADR-0031），不涉及通道 A 的权限确认，也没有 agent CLI 映射。

```jsonc
// git.log params
{"repo": "/home/u/proj", "all": true, "limit": 100}
// 下一页
{"repo": "/home/u/proj", "all": true, "skip": 100, "limit": 100}
// 一个提交的全文
{"repo": "/home/u/proj", "rev": "c3d4e5f", "limit": 1, "body": true}
// git.log result
{
  "commits": [
    {"hash": "c3d4e5f…", "parents": ["a1b2c3d…"], "subject": "历史视图", "author": "U", "time": "2026-11-10T02:00:00Z",
     "refs": [{"name": "feat", "kind": "branch", "head": true}], "local": true},
    {"hash": "a1b2c3d…", "parents": [], "subject": "init", "author": "U", "time": "2026-11-09T08:00:00Z",
     "refs": [{"name": "main", "kind": "branch"}, {"name": "origin/main", "kind": "remote"}, {"name": "v0.1.0", "kind": "tag"}]}
  ],
  "more": false,
  "state": "5f2b9c1e…"
}
```

- `rev` 是起点，省略时为 `HEAD`，写法规则同 `git.changes` 的 `base`，不存在 → `not_found`。`all: true` 时起点是全部本地分支、全部远端跟踪分支和每个 worktree 的 HEAD，这时不能给 `rev`（`invalid_params`）。
- `limit` 1–200，默认 100；`skip` 0–10000，默认 0。`more` 说这一页之后还有没有。整条响应超过单条消息上限（§4.1）时从末尾去掉提交，`more` 为 true。
- 顺序：一个提交总排在它所有的父提交之前，其余按提交者时间从新到旧（`--date-order`）。`parents` 按 git 的顺序，第一个是第一父提交。
- 仓库还没有提交时 `commits` 为 `[]`、`more` 为 false。
- `state` 是这次遍历的起点的不透明指纹（起点提交的哈希排序后求 SHA-256 的十六进制）。终端只比较它是否相等：翻页拿到的和第一页的不同，说明引用动过，要从头重读。
- `subject` 是提交信息的第一行，最多 512 字节；`author` 是作者名（不套用 mailmap），最多 128 字节；超出的在字符边界截断。`time` 是提交者时间。`body: true` 时每条多一个 `body`：提交信息去掉第一行之后的部分，最多 16 KiB，截断时带 `"bodyTruncated": true`。输出按 UTF-8 取，无效的字节换成 U+FFFD。这些都来自仓库，终端按不可信文本显示。
- `refs` 是指向这个提交的引用，没有时为 `[]`：`kind` 为 `branch`（本地分支的短名）、`remote`（远端跟踪分支，如 `origin/main`；`<远端>/HEAD` 不列）或 `tag`（带注释的 tag 算在它指向的提交上）。`head: true` 标出 `repo` 所在 worktree 检出的分支，其余省略。一个提交最多 16 个，多出的不列，带 `"refsTruncated": true`。哪个 worktree 停在哪个提交不在这里重复，终端用 `git.worktrees` 的 `head` 对出来。
- `local: true` 表示没有任何远端跟踪分支包含这个提交，也就是还没推送；其余省略。仓库没有远端跟踪分支时一律省略。serve 最多数 2000 个这样的提交，超出时结果带 `"localTruncated": true`，数到的之外不标。
- 不是 git 仓库 → `not_found`；服务器没有 git → `unsupported`；查询失败或超过整个请求 5 秒的时限 → `internal_error`。这个顺序在没有 commit-graph 的很大的仓库上要先走完整个历史，可能超时。
- 不经 shell，沿用 `git.changes` 的环境隔离和输出上限。`log` 一律带 `--no-show-signature`：`log.showSignature` 会让它运行 gpg。不联网，不写对象库。

#### `git.refs`

只读的通道 B 查询，给终端的基准选择器和分支列表用（ADR-0031），不涉及通道 A 的权限确认，也没有 agent CLI 映射。

```jsonc
// git.refs params
{"repo": "/home/u/proj-feat"}
// git.refs result
{
  "default": "origin/main",
  "branches": [
    {"name": "feat", "hash": "c3d4e5f…", "time": "2026-11-10T02:00:00Z", "head": true, "upstream": "origin/feat", "ahead": 1, "behind": 0, "worktree": "/home/u/proj-feat"},
    {"name": "main", "hash": "a1b2c3d…", "time": "2026-11-09T08:00:00Z", "worktree": "/home/u/proj"}
  ],
  "remotes": [
    {"name": "origin/main", "hash": "a1b2c3d…", "time": "2026-11-09T08:00:00Z"}
  ],
  "remoteNames": ["origin"]
}
```

- `branches` 是本地分支，`remotes` 是远端跟踪分支（`<远端>/HEAD` 不列），各自按最后一次提交的提交者时间从新到旧，各最多 500 条，超出时截断，结果带 `"truncated": true`（未截断时省略）。没有时为 `[]`。
- `head: true` 标出 `repo` 所在 worktree 检出的分支。`worktree` 是检出了这个分支的 worktree 的根目录，没有哪个 worktree 检出它时省略。`upstream`、`ahead`、`behind` 的含义和省略规则同 `git.changes`。
- `remoteNames` 是仓库配置的远端的名字（`git remote`，只读配置），按名字排序，最多 32 个，没有时省略。终端用它给第一次推送列远端，并从远端跟踪分支的名字里分出远端那一段（远端名可以带 `/`）。不带远端的地址：地址里可能有用户名和口令（不变量 3）。名字不合 `proto.ValidGitBranch` 的不列。
- `default` 是仓库的默认分支，给"和默认分支的分叉点"这个基准用：`origin` 的 `HEAD` 指向的远端跟踪分支，没有 `origin` 而只有一个远端时用那个远端的；取不到时依次取存在的本地分支 `main`、`master`；都没有就省略。
- 错误、时限、环境隔离同 `git.log`。名字来自仓库，终端按不可信文本显示。

#### `git.run` / `git.cancel`

Git 标签里写的那一半（ADR-0031 阶段 2 到 4）：暂存、取消暂存、丢弃、提交；增删 worktree；切换、新建、删除分支；抓取、拉取、推送。只由用户在面板里的点击或按键发出，自动的调用（轮询、刷新、自动显示、agent 的 `diff.open`）从不发它；不涉及通道 A，没有 agent CLI 映射。和上面的读方法不同，写按**用户自己的 git 环境**执行：hook、过滤器、签名、凭据助手、`core.sshCommand` 照常运行，结果和用户在 shell 里敲同一条命令一样（§8）。抓取、拉取、推送是仅有的联网调用，serve 从不自己发起（不做自动 fetch）。

```jsonc
// git.run params：文件级
{"repo": "/home/u/proj", "op": "stage", "paths": ["src/app.ts", "src/new.ts"]}
{"repo": "/home/u/proj", "op": "unstage", "paths": ["src/app.ts"]}
{"repo": "/home/u/proj", "op": "discard", "paths": ["src/app.ts"], "untracked": ["tmp/out.log"]}
// 提交；没有暂存的改动时带上 paths：先暂存它们再提交
{"repo": "/home/u/proj", "op": "commit", "message": "修复登录跳转\n\n正文"}
{"repo": "/home/u/proj", "op": "commit", "message": "修复登录跳转", "amend": true}
{"repo": "/home/u/proj", "op": "commit", "message": "整理", "paths": ["src/app.ts", "src/new.ts"]}
// hunk 级：一个文件里的一块
{"repo": "/home/u/proj", "op": "stage", "path": "src/app.ts",
 "hunk": {"oldStart": 3, "oldEnd": 5, "newStart": 3, "newEnd": 7},
 "versions": {"old": "9f86d081…", "new": "2c26b46b…"}}
// worktree 增删（ADR-0091）
{"repo": "/home/u/proj", "op": "worktree.add", "worktree": "feat-auth", "base": "main"}
{"repo": "/home/u/proj", "op": "worktree.remove", "worktree": "/home/u/proj/.phroura/worktrees/feat-auth", "branch": "wt/feat-auth", "head": "9f86d081", "deleteBranch": true}
// 分支（阶段 3）：切换；从远端跟踪分支建同名的本地分支并切过去；删除
{"repo": "/home/u/proj", "op": "switch", "branch": "fix/login"}
{"repo": "/home/u/proj", "op": "branch.create", "branch": "feat/x", "base": "origin/feat/x", "track": true, "switch": true}
{"repo": "/home/u/proj", "op": "branch.delete", "branch": "fix/login", "head": "a1b2c3d4"}
{"repo": "/home/u/proj", "op": "branch.delete", "branch": "fix/login", "head": "a1b2c3d4", "force": true}
// 同步（阶段 4）：抓取、拉取（只快进）、推送到上游；第一次推送时设上游
{"repo": "/home/u/proj", "op": "fetch"}
{"repo": "/home/u/proj", "op": "pull"}
{"repo": "/home/u/proj", "op": "push"}
{"repo": "/home/u/proj", "op": "push", "remote": "origin"}
// git.run result：作业已经接下，在后台执行
{"job": "gj_1"}

// git.cancel params
{"job": "gj_1"}
// git.cancel result
{}

// 事件：作业结束时发一次
{"jsonrpc":"2.0","method":"git.job","params":{
  "job": "gj_1", "repo": "/home/u/proj", "op": "commit", "state": "done",
  "exit": 0, "env": "login", "elapsedMs": 830,
  "output": "[STARTED] Preparing lint-staged...\n…",
  "commit": {"hash": "c3d4e5f…", "files": 3}
}}
{"jsonrpc":"2.0","method":"git.job","params":{
  "job": "gj_2", "repo": "/home/u/proj", "op": "commit", "state": "failed",
  "exit": 128, "reason": "sign", "env": "login", "elapsedMs": 1032,
  "output": "error: gpg failed to sign the data:\n…\nfatal: failed to write commit object\n"
}}
{"jsonrpc":"2.0","method":"git.job","params":{
  "job": "gj_3", "repo": "/home/u/proj", "op": "worktree.add", "state": "done",
  "exit": 0, "env": "login", "elapsedMs": 140,
  "worktree": {"path": "/home/u/proj/.phroura/worktrees/feat-auth", "branch": "wt/feat-auth"}
}}
{"jsonrpc":"2.0","method":"git.job","params":{
  "job": "gj_4", "repo": "/home/u/proj", "op": "branch.delete", "state": "done",
  "exit": 0, "env": "login", "elapsedMs": 35,
  "output": "Deleted branch fix/login (was a1b2c3d).\n",
  "branch": {"name": "fix/login", "hash": "a1b2c3d4e5f6…"}
}}
{"jsonrpc":"2.0","method":"git.job","params":{
  "job": "gj_5", "repo": "/home/u/proj", "op": "push", "state": "failed",
  "exit": 128, "reason": "auth", "env": "login", "elapsedMs": 412,
  "output": "git@example.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n…",
  "push": {"remote": "origin", "branch": "feat", "ref": "refs/heads/feat"}
}}
```

**参数**

- `repo`：绝对路径，worktree 里的任何目录；不是 git 仓库 → `not_found`。文件级、提交、hunk、分支和同步命令在它所在 worktree 的根目录里执行，路径都相对这个根；`worktree.add` 与 `worktree.remove` 在仓库主工作树里执行。
- `op`：`stage`、`unstage`、`discard`、`commit`、`worktree.add`、`worktree.remove`、`switch`、`branch.create`、`branch.delete`、`fetch`、`pull`、`push` 之一，其它值返回 `invalid_params`。每个 `op` 只收下面写给它的字段，多给了别的也返回 `invalid_params`。
- `paths`、`untracked`：每项是一个文件的路径，规则同 `git.fileVersions` 的 `path`（相对、不含 `..` 段、不含 NUL），两个合起来 1–2000 项，按字面匹配，不是通配。终端传的是用户点击那一刻列出的文件，文件夹的按钮展开成它下面列出的文件，不传目录：丢弃的确认对话框列出的就是要动的全部。重命名要连旧路径一起给。
- `path`、`hunk`、`versions`：hunk 级操作，和 `paths` 互斥，只有 `stage`、`unstage`、`discard` 有。`hunk` 是 `split` 比较（§6.8）里 `old`、`new` 两段文本的行范围：行按 `\n` 切开（所以以 `\n` 结尾的文本末尾多一个空行，空文本是 0 行），从 0 起、左闭右开，`0 ≤ start ≤ end ≤ 行数`。`versions` 是终端显示这块时 `git.fileVersions` 给的 `oldId`、`newId`，两个都要有。
- `message`：提交信息，去掉首尾空白后不能为空，最多 65536 个字符，不含 NUL；只有 `commit` 有，`commit` 必须有。`amend`：可选，`true` 时修改上一次提交。`commit` 的 `paths` 可选，`untracked`、hunk 不能给。
- **新增 worktree**（`worktree.add`，ADR-0091）：`worktree` 必填，合法的名称（匹配 `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`，不含 `..`，不以 `.` 或 `.lock` 结尾），先幂等确保 `<common-dir>/info/exclude` 含 `/.phroura/`（写临时文件后原子替换，不原地追加，与它硬链接的其他文件不受影响；其后有可能匹配 `.phroura` 的否定规则时再追加一行），在 `<主工作树>/.phroura/worktrees/<worktree>` 建树，git 以 `--git-dir` 绑定到预先解析的公共目录，不从受管目录重新发现仓库；建好后核对新树属于这个仓库（公共目录一致、登记反指回它），不符或认不出是哪次登记时不删任何东西，报告留下的目录和分支；git 报错但目标目录已建好（例如 `post-checkout` 失败）时不删，报告留下的位置；建好后 `.phroura/` 仍未被忽略（上层 `.gitignore` 有否定规则）时在 `output` 末尾给一行 `warning:`、成功事件带 `worktree.warning`，不改 `.gitignore`；`branch` 可选（合法的本地分支名，默认 `wt/<worktree>`，和 `detach` 互斥）；`base` 可选（同 `git.changes` 的提交名，建分支或 `detach` 时省略取 `HEAD`）；`detach` 可选布尔。不能与 `paths`、`untracked`、hunk 字段、`message`、`amend`、`force`、`deleteBranch` 同给。
- **移除 worktree**（`worktree.remove`，ADR-0091）：`worktree` 必填，可以是合法的托管名（仅匹配 `<主工作树>/.phroura/worktrees/<worktree>`，不含控制字符与 `..`）或规范绝对路径（不以 `/` 结尾、不含控制字符、空段、`.`、`..`，匹配仓库登记的某个 linked worktree）；不能移除主工作树。`branch` 可选（期望当时检出的分支名）、`detach` 可选布尔（仅在未传 `branch` 且 `deleteBranch` 为假时使用，`true` 表示期望当前为游离 HEAD；两者都省略表示不限制分支身份）与 `head` 可选（期望当前 HEAD 提交哈希，7–64 位十六进制字符）；给了任一期望值而实际目标已变化时在移除前拒绝（`reason: "changed"`）。`worktree.add` 和 `worktree.remove` 开始写之前还核对仓库公共目录仍是受理作业时的那个目录，同一路径换成别的仓库也报 `changed`。`force` 可选布尔；目标树里还套着其他 Git 仓库或 linked worktree（包括忽略目录深处）时，带不带 `force` 都拒绝（无 `reason`），在输出中列出最多四个相对路径。本仓库已登记的子模块由 Git 按原规则处理。检查有界，无法完成时拒绝移除。从这些检查到 git 删完树，serve 持有委派认领锁（`~/.phroura/spawn/worktree-claims` 目录上的 flock），与 `phroura delegate` 的建树、复用和写认领互斥，拿不到锁就失败。未传 `force` 时在移除前依次检查：有活跃会话（pane 的工作目录或会话的起始目录）落在该树或它下面的树时以 `reason: "busy"` 拒绝；有尚未开始的委派认领了该树（`phroura delegate` 等审批期间写下的认领，读不出来的认领也算）时以 `reason: "busy"` 拒绝；有未提交或未跟踪改动以 `reason: "dirty"` 拒绝；有未合入默认分支且未推送到远端的本地提交，或勾 `deleteBranch` 时待删分支尚未合入默认分支（无默认分支时回落主工作树 HEAD），均以 `reason: "unmerged"` 拒绝。`deleteBranch` 可选布尔，移除 worktree 后顺带按预检确认过的提交哈希删除它检出的本地分支（`update-ref --no-deref -d`，不跟随符号引用；引用在移除途中前进、另一棵 worktree 仍检出或正在 rebase、bisect 这个分支时保留分支并报告警告，某棵 worktree 的状态读不出来（包括登记目录缺 `HEAD`、`worktrees/` 下的登记不是目录或没出现在 `worktree list` 里）按在用处理；删除后发现另一棵 worktree 刚检出它时以零旧值 `update-ref --no-deref` 放回原哈希，这一步不受 `git.cancel` 影响，放不回时警告给出重建命令；没有提交的分支、主工作树所在分支和默认分支不删），并仅在刚移除的是托管 worktree 时清理空的 `.phroura/worktrees` 与 `.phroura`。不能与 `paths`、`untracked`、hunk 字段、`message`、`amend`、`base` 同给，`detach` 也不能与 `branch` 或 `deleteBranch` 同给。
- **切换分支**（`switch`，阶段 3）：`branch` 必填，是这个仓库现有的本地分支（规则同 `worktree.add` 的 `branch`，`proto.ValidGitBranch`：不以 `-` 开头、不含空白和控制字符、满足 `check-ref-format --branch`），不存在 → `reason: "changed"`。只切到本地分支：远端跟踪分支用 `branch.create` 带 `switch`，不靠 git 按名字猜（`--no-guess`）。工作区的改动由 git 带过去，会被覆盖时 git 拒绝，serve 不加 `--merge`、`--discard-changes`、`--force`。这个分支已经检出在别的 worktree 里时 git 拒绝，终端不提供（`git.refs` 的 `worktree`）。有没做完的操作（`git.changes` 的 `operation`）时不切 → `reason: "operation"`，`branch.create` 带 `switch` 时也一样。
- **新建分支**（`branch.create`）：`branch` 必填，新分支的名字（同上）；`base` 可选，起点（同 `git.changes` 的 `base`，省略时为 `HEAD`），serve 先解析成提交哈希再交给 git；`track` 可选布尔，`true` 时 `base` 必须是远端跟踪分支的短名（如 `origin/feat/x`，`refs/remotes/<base>` 存在，否则 `reason: "changed"`），新分支把它设为上游，这时交给 git 的是 `refs/remotes/<base>` 而不是哈希；`false` 或省略时显式不设上游，不受 `branch.autoSetupMerge` 影响。`switch` 可选布尔，`true` 时建好就切过去（一条 `git switch -c`）。同名分支已存在时 git 拒绝。
- **删除分支**（`branch.delete`）：`branch` 必填，本地分支；`head` 可选，终端显示时它指向的提交（7–64 位十六进制，前缀匹配），现在不是它 → `reason: "changed"`，不删 agent 刚提交上去的东西。`force` 可选布尔，省略时用 `-d`：git 因为没合并而拒绝时（serve 只读地核对：这个分支有上游且上游的引用在时看它是否已合进上游，否则看是否已合进 `HEAD`，和 git 的判断一致，不读 git 的话），作业以 `reason: "unmerged"` 失败，终端再出危险样式的确认，确认后带 `force` 重发，用 `-D`。检出在某个 worktree 里的分支 git 拒绝删除。成功时事件的 `branch` 带它删除前的哈希，界面写出来，误删了能 `git branch <名字> <哈希>` 找回：输出里有这个分支的 `Deleted branch <名字> (was <缩写>).`（英文环境）时按它解析，否则是开始删之前最后读到的。不删远端分支。已知的限制：删除按名字执行，预检之后、git 拿到锁之前别的进程把这个分支推进了（它没检出在任何 worktree 里，否则 git 拒绝），删掉的是新的提交；认得出 git 的那句输出时恢复哈希仍是对的。
- **抓取**（`fetch`）：没有别的字段。`git fetch` 不带参数，按用户的配置取当前分支的远端（没有时 `origin`），`fetch.prune` 之类照用户的。
- **拉取**（`pull`）：没有别的字段。只快进：`--ff-only`，并用 `--no-rebase` 盖住 `pull.rebase`，所以不会产生合并提交，也不会变基。HEAD 游离 → `reason: "detached"`；当前分支没有上游、或上游不在远端上（`branch.<名字>.remote` 为 `.`）→ `reason: "upstream"`；有没做完的操作（`git.changes` 的 `operation`）→ `reason: "operation"`。和上游分叉、快进不了时 git 拒绝，serve 随后只读地数领先落后，两边都不为 0 时 `reason: "diverged"`：合并、变基交给 agent 或终端（ADR-0031）。
- **推送**（`push`）：不带 `remote` 时推到上游，目的地就是界面上写的那个：远端是 `%(upstream:remotename)`，远端的引用是 `%(upstream:remoteref)`（`for-each-ref`，只读），交给 git 的是显式的 `refs/heads/<分支>:<远端的引用>`，不经 `push.default`、`branch.<名字>.pushRemote` 和远端的 `push` 规则，也不会顺带推别的分支；要按这些配置推的用户在终端里推。HEAD 游离 → `reason: "detached"`；没有上游、上游不在远端上、远端的名字不合 `proto.ValidGitBranch`，或远端的引用不在 `refs/heads/` 下 → `reason: "upstream"`：推送只推到分支。带 `remote` 时是第一次推送：`remote` 是这个仓库现有的远端名（规则同 `branch`，不在 `git remote` 里 → `reason: "changed"`），推到同名的远端分支并设为上游（`-u`）。不做强制推送；被拒（远端有本地没有的提交）时原样显示 git 的话。有没做完的操作时照常推。
- **凭据**：抓取、拉取、推送在没有终端的会话里运行（见下面的"作业"），要口令的地方直接失败：没有 agent 缓存的带口令密钥、不认识的主机密钥（`StrictHostKeyChecking` 要问）、没有凭据助手的 HTTPS（`GIT_TERMINAL_PROMPT=0`）。serve 按输出判断出是认证失败时 `reason: "auth"`，判断不出就不给；不管有没有原因，终端对失败的同步作业都提供"在终端里运行"（ADR-0031 的退路）。已知的限制（`spikes/17-git-write` G-auth）：远端的 sshd 允许口令登录时，没有终端的 ssh 在公钥失败后会以空口令试三次（`NumberOfPasswordPrompts`），开着 fail2ban 的服务器可能因此封掉这台机器的地址；ssh 默认没有连接超时，远端不可达时要两分钟左右才失败，期间可以取消。两者都要改 ssh 的参数才能避免，那会盖掉用户自己的 `core.sshCommand`，所以不做。
- 不合规则返回 `invalid_params`，不建作业。

**命令表**。`op` 和参数决定 argv，终端传不了别的参数。每条都是 `git --no-pager --literal-pathspecs -c core.quotePath=false -C <根目录>` 加下表：

| op | 情形 | 命令 | stdin |
|---|---|---|---|
| `stage` | `paths` | `add -A --pathspec-from-file=- --pathspec-file-nul` | 路径，NUL 分隔 |
| `unstage` | `paths` | `reset -q --pathspec-from-file=- --pathspec-file-nul` | 路径 |
| `discard` | `paths` | `restore --worktree --pathspec-from-file=- --pathspec-file-nul` | 路径 |
| `discard` | `untracked` | 不跑 git，见下 | |
| `commit` | | `commit -F -`；`amend` 时 `commit --amend -F -` | 提交信息 |
| `commit` | `paths` | 先按 `stage` 那一行暂存，成功了再按上一行提交 | |
| `stage` | hunk | `apply --cached --whitespace=nowarn -` | serve 拼的补丁 |
| `unstage` | hunk | `apply --cached --whitespace=nowarn -` | 补丁 |
| `discard` | hunk | `apply --whitespace=nowarn -` | 补丁 |
| `worktree.add` | | `--git-dir=<公共目录> worktree add -b <分支> -- <路径> <基准>`；已有分支省去 `-b`；`detach` 时换 `--detach` | |
| `worktree.remove` | | `--git-dir=<公共目录> worktree remove [--force] -- <路径>`；`deleteBranch` 时再跑 `--git-dir=<公共目录> update-ref --no-deref -d refs/heads/<分支> <哈希>`（分支没有提交或仍被别的 worktree 使用时不删） | |
| `switch` | | `switch --no-guess -- <分支>` | |
| `branch.create` | | `branch --no-track -- <分支> <基准的哈希>`；`track` 时 `branch --track -- <分支> refs/remotes/<基准>` | |
| `branch.create` | `switch` | `switch --no-track -c <分支> -- <基准的哈希>`；`track` 时 `switch --track -c <分支> -- refs/remotes/<基准>` | |
| `branch.delete` | | `branch -d -- <分支>`；`force` 时 `branch -D -- <分支>` | |
| `fetch` | | `fetch` | |
| `pull` | | `pull --no-rebase --ff-only` | |
| `push` | | `push -- <远端> refs/heads/<分支>:<远端的引用>` | |
| `push` | `remote` | `push -u -- <远端> refs/heads/<分支>:refs/heads/<分支>` | |

- 表和 helper 里的命令表由测试绑定，改一边另一边就失败（做法同 ADR-0011）。
- **丢弃未跟踪的文件**：serve 先用只读的 `ls-files -z --others --exclude-standard` 确认每一项现在仍是未跟踪、没被忽略的普通文件或符号链接，有一项不是就整个不做（`reason: "changed"`）；然后在根目录里逐个删掉，不跟随符号链接。删空的目录留着。
- **hunk**：serve 自己拼补丁，终端不传补丁文本。`versions` 是终端**显示这一块时**正文的那一版，不是点下去那一刻最新读到的：丢弃先弹确认框，框开着时正文可能已经重读，这时给旧版本，serve 说 `changed`，而不是把旧的行号套到新的文本上。serve 先按 §6.8 的 `split` 比较读出这个文件现在的两侧，算出 SHA-256 和 `versions` 对比，有一侧不一样就不做（`reason: "changed"`），终端重读后再给用户看。对得上时由两侧和行范围算出被改的那一方应当变成的全文：

  | op | 比较 | 被改的一方 | 变成 |
  |---|---|---|---|
  | `stage` | 未暂存（`old` 暂存区，`new` 工作区） | 暂存区 | `old` 的这块换成 `new` 的这块 |
  | `discard` | 未暂存 | 工作区 | `new` 的这块换成 `old` 的这块 |
  | `unstage` | 已暂存（`old` HEAD，`new` 暂存区） | 暂存区 | `new` 的这块换成 `old` 的这块 |

  补丁是被改的一方现在的内容到这份全文，前后各带最多 3 行上下文，不用 `--unidiff-zero`，最后一行没有换行时照 git 的写法标出，路径按 git 的 C 风格加引号。三种都正向应用，不用 `-R`。`hunks` 不为真的文件（§6.8）返回 `invalid_params`。两侧比对之后、`apply` 之前仍有一个小窗口，和 `git add -p` 一样；`apply` 自己会再核对上下文，对不上就失败、不动东西。
- **修改上一次提交**：serve 先只读地查 HEAD 是否已在某个远端跟踪分支上，在就不做（`reason: "pushed"`），因为不做强制推送。

**作业**

- `git.run` 校验参数、确认仓库存在后立即返回作业号，命令在 worker 里执行；通道 B 的请求是逐个处理的，hook 可能跑几分钟。作业号匹配 `^gj_[0-9]+$`，在一个 serve 里不重复。
- 同一个仓库（按 `git rev-parse --git-common-dir`，所以同一仓库的几个 worktree 算一个）同时只跑一个作业，再来的返回 `busy`，`data.job` 是在跑的那个。一个 serve 同时最多 4 个作业，再多的也返回 `busy`。
- 每个作业最多 10 分钟，到时杀掉，`reason: "timeout"`。`git.cancel` 杀掉作业，事件的 `state` 为 `canceled`；作业号不存在或已经结束 → `not_found`。杀的做法：向作业的会话里的进程发 SIGTERM，2 秒后还在的发 SIGKILL；强杀之后继续扫、继续杀，直到会话里没有进程，最多 1 秒（hook 可能一直 fork）。发信号时先扫 `/proc` 找会话的成员，有成员才向会话首进程的进程组整组发（会话里还有进程时这个号不会被复用，整组发也盖住发信号途中 fork 出来的）；不在这个组里的成员（hook 里开了作业控制）逐个发，先拿 pidfd（Go 的 `os.FindProcess`）再复核它的会话号，PID 复用了就不会发错。git 恰好在取消的同时退出时也照样清理会话。
- 作业在新会话里运行（setsid），没有控制终端，stdin 只有上表写的内容，没有时是 `/dev/null`：要终端的 hook、pinentry、ssh 的口令都因此直接失败，而不是挂住或者跑到别处（G-hook）。git 正常退出后不杀会话里剩下的进程（hook 自己放到后台的），再等 1 秒就不再读它们的输出。
- serve 退出（断线）时杀掉正在跑的作业，不发事件。重连后终端按重新读到的状态显示，不续作业。被杀的 git 可能留下 `index.lock`，下一次操作会报出来，界面原样显示 git 的话。

**环境**

- serve 在**第一次** `git.run` 执行之前取一次用户登录 shell 的环境变量，缓存到 serve 退出；同时到来的作业等同一次。不在连接时、不在自动的路径上取：这要以交互方式跑一次用户的 rc，可能拉起 gpg-agent、ssh-agent 这类守护进程。
- 做法（G-env）：`$SHELL` 的文件名是 `bash`、`zsh` 或 `fish` 时，运行 `$SHELL -l -i -c '"$PHROURA_ENV_EXE" __env'`，在新会话里（setsid，没有控制终端），stdin 是 `/dev/null`，stderr 丢弃。起点是 serve 自己的环境，加上 `PHROURA_ENV_EXE`（helper 自己的绝对路径）、`PHROURA_ENV_MARK`（每次随机）和 `PHROURA_RESOLVING_ENVIRONMENT=1`，rc 可以据最后一个跳过某些段落。`phroura __env` 把环境写到 stdout：`BEGIN:<mark>\0`，每个变量一项、NUL 结尾，`END:<mark>\n`，标记挡住 rc 自己的输出。serve 读到结束标记就算拿到，不等 EOF（rc 放到后台的进程会一直占着输出），最多读 1 MiB；之后给 shell 1 秒，再向会话号等于 shell 的 pid 的进程（扫 `/proc`）发 SIGKILL。
- 结果去掉 `PWD`、`OLDPWD`、`SHLVL`、`_` 和上面三个 `PHROURA_` 变量，其余原样保留。
- **回落**：10 秒内没拿到、shell 没输出环境就退出了（rc 里 `exec` 了 tmux 或别的 shell、`exit`）、`$SHELL` 不是上面三个，都用 serve 自己的环境，同样清理会话。作业事件的 `env` 写 `serve`，界面据此提示"hook 找不到命令时，在终端里运行"；回落的原因只写进 serve 的日志。
- 执行命令时，在这份环境上去掉会改变仓库定位和路径解释的变量（`GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY`、`GIT_ALTERNATE_OBJECT_DIRECTORIES`、`GIT_COMMON_DIR`、`GIT_NAMESPACE`、`GIT_CEILING_DIRECTORIES`、`GIT_DISCOVERY_ACROSS_FILESYSTEM`、`GIT_PREFIX`、`GIT_LITERAL_PATHSPECS`、`GIT_GLOB_PATHSPECS`、`GIT_NOGLOB_PATHSPECS`、`GIT_ICASE_PATHSPECS`、`GIT_QUARANTINE_PATH`、`GIT_CONFIG_PARAMETERS`），加上 `GIT_TERMINAL_PROMPT=0`、`GIT_EDITOR=:`、`GIT_SEQUENCE_EDITOR=:`。其余的（包括用户自己设的 `GIT_SSH_COMMAND`、`GIT_AUTHOR_NAME`）照用户的来。
- 服务器没有 git、或 git 的版本读不出来或低于 2.25 时，`git.run` 返回 `unsupported`；终端在 hello 报的版本低于 2.25 时就不显示写的入口（不变量 7）。

**事件 `git.job`**

- 每个作业结束时发一次，不发进行中的。`state`：`done`（主 git 操作以 0 退出）、`failed`、`canceled`。
- `exit` 是 git 的退出码，没运行到 git（`changed`、`pushed`、`dirty`、`operation`、`upstream`、`detached`，以及 `worktree.remove` 的 `unmerged`）或被杀时省略；`branch.delete` 的 `unmerged`、`pull` 的 `diverged`、同步的 `auth` 是 git 跑过之后判断的，带 git 的退出码。`commit` 带 `paths` 时，暂存那一步失败就以它的退出码结束，不再提交；`worktree.remove` 一旦主 `worktree remove` 以 0 退出即视为移除完成（`state: "done"`、`exit: 0`、带 `worktree`），若后续可选 `deleteBranch` 失败或在间隙被 `git.cancel` 中断，仍保持 `state: "done"` 与 `exit: 0`，`worktree` 不带 `branchDeleted`、带 `worktree.warning`。主 `worktree remove` 已自行退出时，取消只清理它留下的后台进程，不改它的退出码。
- `reason`：只在 `failed` 时可能有，终端据它给提示，没有就只显示输出。
  - `changed`：校验时发现要动的东西变了，什么都没做。
  - `pushed`：要修改的提交已经推送了。
  - `busy`：移除 worktree 时仍有活跃会话或 pane 停留在该目录，且未传 `force`。
  - `dirty`：移除 worktree 时工作区有未提交或未跟踪改动，且未传 `force`。
  - `unmerged`：移除 worktree 时有未合入默认分支且未推送到远端的本地提交，或要求删除的分支尚未合入默认分支，且未传 `force`；`branch.delete` 不带 `force` 时分支没合进上游（没有上游时是 `HEAD`），git 拒绝了。
  - `operation`：有没做完的 rebase、merge 之类，不切分支、不拉取。
  - `upstream`：拉取或推送时当前分支没有上游，或上游不在远端上。
  - `detached`：HEAD 游离，没有可拉取、推送的分支。
  - `diverged`：拉取时本地和上游分叉了，快进不了。
  - `auth`：抓取、拉取、推送时认证失败。serve 按输出判断，有下面任何一句就算：`Permission denied (publickey`、`Permission denied (keyboard-interactive`、`Host key verification failed`、`read_passphrase: can't open /dev/tty`、`incorrect passphrase`（这几句是 OpenSSH 的，不随语言变），`terminal prompts disabled`、`could not read Username`、`could not read Password`、`Authentication failed`（git 的，服务器的语言不是英文时可能认不出）。
  - `timeout`：超过 10 分钟被杀。
  - `sign`：提交时签名要口令而失败。serve 按输出判断：有 `[GNUPG:] FAILURE sign`、`gpg failed to sign the data` 或 `incorrect passphrase supplied to decrypt private key`（ssh 格式的签名）。前一个是 gpg 的状态行、后一个是 ssh-keygen 的话，都不随语言变。终端提示签名要输入口令，并给"在终端里运行"（ADR-0031 的退路）。
- `env`：`login` 或 `serve`，这个作业用的环境（见上）；没运行到 git 时省略。`elapsedMs`：从开始执行（取环境之后）到结束。
- `output`：stdout 和 stderr 按到达的顺序合在一起，只留末尾 64 KiB，在 UTF-8 字符边界截断，无效的字节换成 U+FFFD；截掉了前面的带 `"outputTruncated": true`。它来自 hook 和 git，是不可信文本，也可能带凭据：终端清洗后只显示在面板里，不进活动日志；serve 不把它写进日志，日志只记 `op`、`state`、退出码和耗时。没有输出时省略。
- `commit`：提交成功时才有。`hash` 是新提交的完整哈希；`files` 是它相对第一个父提交改了几个路径（根提交相对空树）。提交的是执行那一刻的暂存区，agent 可能同时在动它，所以终端显示这两个数，不显示点击时算的。
- `branch`：`switch`、`branch.create`、`branch.delete` 成功时才有。`name` 是切到的、建好的或删掉的分支，`hash` 是它那时指向的提交（删除时是删除前的），完整哈希。
- `push`：`push` 的作业算出了目的地就带，成功失败都有：`remote`、本地的 `branch`、远端的引用 `ref`（完整的 `refs/heads/…`），带了 `remote` 参数的那种另有 `setUpstream: true`。终端的"在终端里运行"据此拼同一条 `git push`，名字先按 `proto.ValidGitBranch` 检查再做单引号转义。
- `worktree`：`worktree.add` 或 `worktree.remove` 成功时可有。`path` 是该 worktree 的规范绝对路径，`branch` 是当时检出的分支短名（游离或无分支时省略）；`worktree.remove` 删掉了分支时带 `branchDeleted: true`，没删时省略；分支删除失败时带提示 `warning`，已知提示以 `worktree removed, but branch <分支> was not deleted (` 或 `worktree removed, but branch <分支> was deleted while another worktree checked it out and could not be restored;` 开头，终端据此选用本地化提示，其他内容用通用警告；`worktree.add` 建好后 `.phroura/` 仍未被忽略时也带 `warning`（同一句也写进 `output`），终端以通知显示。失败时 git 自己的输出在前，helper 补充的说明（例如留下的 worktree 位置）写在其后。

### 6.9 `fs.watch` / `fs.unwatch`

```jsonc
// fs.watch params
{"path": "/home/u/proj", "debounceMs": 300, "ignore": [".git", ".phroura", "node_modules", "dist"]}  // 后两项可选
// 只监听这一层（文件浏览、文件查看器用，DESIGN §9.11.5）
{"path": "/home/u/proj/src", "recursive": false}
// fs.watch result
{"watchId": "w_1", "mode": "inotify"}   // "inotify" | "poll"
// 事件
{"jsonrpc":"2.0","method":"fs.changed","params":{"watchId": "w_1", "paths": ["src/app.ts"], "overflow": false}}
// 监听结束（见下）时多一个 "ended": true

// fs.unwatch params
{"watchId": "w_1"}
// fs.unwatch result
{}
```

- `path` 是存在的目录（不跟随符号链接），否则 `not_found`。`debounceMs` 10–10000，默认 300。`ignore` 是文件或目录名，每个最多 255 字节，路径里任何一段等于它就忽略，最多 256 个；省略时为 `[".git", ".phroura", "node_modules", "dist"]`，给了就整个替换默认值。
- 同一目录可以有多个监听，互不影响；每个 serve 最多 32 个监听，超出返回 `too_large`。`fs.unwatch` 不存在的 `watchId` → `not_found`。
- `paths` 相对 `path`，单个事件最多 1000 条，超出时 `overflow: true`，由终端整体刷新。新出现的子目录立即加入监听，并发一条 `overflow: true`：子目录里在加入前出现的文件可能漏报。
- 符号链接不跟随，指向的目录不监听。没有读权限的子目录跳过，它里面的变化不报告，不让整个监听失败。
- inotify 超出 `max_user_watches` 时，退回到每 2 秒轮询一次 `git status`，`mode` 为 `"poll"`。运行中才退回轮询时发一条 `overflow: true`，之前返回的 `mode` 不变。不在 git 仓库里的目录轮询时比较文件的元数据，最多 20000 项：开始时超出返回 `too_large`，运行中超出则结束监听。
- 被监听的目录本身被删除或移走，或轮询超出上限时，发一条 `overflow: true, ended: true` 的 `fs.changed`，这个监听随之结束，`watchId` 失效。
- `recursive` 可选，默认 `true`，即上面各条的行为。为 `false` 时只监听 `path` 这一层：
  - 只报告 `path` 下直接条目的新建、删除、移入移出、内容和属性变化，`paths` 是条目名（不含 `/`）；子目录里面的变化不报告，新出现的子目录不加入监听，也不为它发 `overflow`。
  - 只占一个 inotify 监听。退回轮询时不跑 `git status`，每 2 秒比较这一层条目的元数据，最多 20000 项，超出的处理和上面相同。
  - `ignore` 照样按条目名生效；计入每个 serve 32 个监听的上限。

### 6.10 `secret.store` / `secret.delete` / `secret.list`

```jsonc
// secret.store params
{"scope": "ph-web-1", "name": "OPENAI_API_KEY", "value": "sk-…", "why": "…", "ttl": 86400}
// secret.store result
{"path": "/dev/shm/phroura-1000/secrets/ph-web-1/OPENAI_API_KEY", "expiresAt": "2026-11-01T20:30:00Z"}

// secret.delete params
{"scope": "ph-web-1", "name": "OPENAI_API_KEY"}   // 省略 name = 删除整个 scope
// secret.delete result
{"deleted": 1}

// secret.list params
{}
// secret.list result：只有元数据，不含值
{"secrets": [{"scope": "ph-web-1", "name": "OPENAI_API_KEY", "why": "…", "createdAt": "…", "expiresAt": "…"}]}
```

- `scope`：会话名（§6.5 newSession 的 `name` 规则）或 `global`。`name`：环境变量名 `^[A-Za-z_][A-Za-z0-9_]*$`，最多 256 字符。`value`：最多 65536 字符，不含 NUL。`why`：最多 4096 字符，不含控制字符。`ttl`：秒，1 到 2592000（30 天），省略为 86400。不合规则返回 `invalid_params`。
- 目录名由 scope 得出：`[A-Za-z0-9_-]` 以外的字符换成 `_`。换完和另一个已有 scope 的目录相同时拒绝写入，返回 `invalid_params`；元数据里记着原来的 scope，读和删都按它核对。
- 同名再次 `secret.store` 覆盖值和元数据（`createdAt` 也更新）。
- `secret.list` 不列已过期的；`secret.delete` 删不存在的返回 `{"deleted": 0}`，省略 `name` 时连 scope 目录一起删。

写入规则（安全相关，必须遵守）：

1. **校验 shm 目录**：`/dev/shm` 和 `/tmp` 一样所有人可写，可能被其它用户抢先创建同名目录或符号链接。对 `/dev/shm/phroura-<uid>` 做 `lstat`：必须是目录、属主为当前 uid、权限 0700、不是符号链接。不存在则以 0700 创建；校验失败则拒绝写入，返回 `internal_error`，并在 serve 日志和终端 UI 中告警。
2. **写文件**：用 `O_CREAT|O_EXCL|O_NOFOLLOW`、0600 写临时文件，再 `rename` 到目标；同时写 `.meta.json`。
3. **日志**：value 不得出现在任何日志中。

#### `secret.envInspect` / `secret.envWrite`（ADR-0132）

`secret.request` 带 `file` 时（§5.5），终端用这两个方法把值合并写进 dotenv 文件，不经 `/dev/shm`。

```jsonc
// secret.envInspect params
{"path": "/home/u/proj/.deploy/s3.env", "names": ["S3_USER", "S3_ACCESS_KEY", "S3_SECRET_KEY"]}
// secret.envInspect result：只有名字，不含值
{"exists": true, "present": ["S3_USER"], "git": "ignored"}

// secret.envWrite params
{"path": "/home/u/proj/.deploy/s3.env", "set": [{"name": "S3_ACCESS_KEY", "value": "…"}, {"name": "S3_SECRET_KEY", "value": "…"}], "keep": ["S3_USER"]}
// secret.envWrite result
{"path": "/home/u/proj/.deploy/s3.env", "created": false}
```

- `path`：同 §5.5 `secret.request` 的 `file`。名字（`names`、`set` 的 `name`、`keep`）用上面 `secret.store` 的 `name` 规则。`names` 1–10 个、不重复；`set` 和 `keep` 合起来 1–10 个、互不重复，`set` 可以为空（全部沿用时照样重写一遍，让权限回到 0600）。`value`：最多 65536 字符，合法 UTF-8，不含 NUL、`\n`、`\r`。不合规则返回 `invalid_params`。
- **哪一行属于哪个名字**：文件按 `\n` 分行，行尾的 `\r` 算在行里。一行去掉开头的空格和制表符，再去掉可选的 `export` 和紧跟的至少一个空格或制表符，剩下的以 `NAME` 开头、后面是可选的空格或制表符和 `=`，这一行就属于 `NAME`。`=` 之后去掉首尾的空格、制表符和 `\r`，剩下的不是空串、`""`、`''` 时算**有值**。以 `#` 开头的行不属于任何名字。
- **`envInspect`**：`exists` 说目标在不在；`present` 是 `names` 里在文件中有值的，按 `names` 的顺序。`git` 看目标最近的一个存在的上级目录所在的仓库：`tracked`（目标在索引里）、`ignored`（`check-ignore` 认为它被忽略）、`untracked`（都不是）；不在仓库里、git 不可用或 5 秒内没读完时省略。git 的读和 §6.8 一样在受控配置视图里跑，不执行仓库配置的任何程序（ADR-0121），也和 `git.changes` 一样在后台回复，不挡住后面的请求。目标存在却不是普通文件（包括符号链接）返回 `unsupported`，超过 256 KiB 返回 `too_large`，读不了返回 `internal_error`。
- **`envWrite`**：
  1. 目标同上，必须是普通文件或不存在。不存在时以 0700 建出缺的上级目录；已有的上级必须是目录，路径中间的符号链接照常跟随，只拒绝最后一段是链接。
  2. 读出原文件（超过 256 KiB 返回 `too_large`）。`keep` 里每个名字都要有值，否则返回 `not_found`，不写。
  3. `set` 里的每个名字：属于它的每一行换成"原行开头的空白和 `export ` 部分 + `NAME=` + 值"，原行以 `\r` 结尾的保留 `\r`；没有一行属于它的，按 `set` 的顺序追加 `NAME=值\n`，原文非空、不以 `\n` 结尾时先补一个 `\n`。别的行逐字节不动。值原样写入，不加引号、不转义。结果超过 256 KiB 返回 `too_large`。
  4. 在目标所在目录以 `O_CREAT|O_EXCL|O_NOFOLLOW`、0600 建临时文件，写入并 `fsync`。改名前再 `lstat` 目标：和第 2 步读的不是同一个（原来没有现在有了、原来有现在没了，或者 inode、大小、修改时间有一个不同）就删掉临时文件，返回 `busy`；否则 `rename` 替换。所以结果总是 0600、属主是 serve 的用户，要么整份写进、要么不动。
  5. `created` 说目标原来不存在。
- 同一个 serve 里的 `envWrite` 串行执行。值和文件内容不进任何日志和错误信息，错误信息是固定的英文短句（同上面的写入规则第 3 条）。

### 6.11 清理

serve 在 `hello` 后执行一次，之后每 10 分钟执行一次：

- 删除已过期的 secret；
- 删除对应 tmux 会话已不存在的 scope（`global` 除外）。只在 tmux 列出了会话、或明确报告没有 tmux 服务器时删；tmux 不可用、超时、权限错误时一律保留；
- 删除 `uploads/`、`shots/` 中 mtime 超过 7 天的普通文件，以及 mtime 超过 7 天的空目录；不跟随符号链接；
- 删除 `shell/out/` 中 mtime 超过 7 天的普通文件，不跟随符号链接，不删目录本身（§6.41）；
- 删除 `run/statusline/`（包括 `agy-<conversation_id>`，内容是连接的身份和上次成功报的状态）、`run/context/`、`run/commands/`、`run/usage/` 中 mtime 超过 7 天的普通文件，不跟随符号链接，不删目录本身；
- 删除 `run/hookstate/` 中 pid 已经不存在、或 starttime 和 `procStart` 对不上的文件（每次快照也删，§6.5）；
- 删除 `run/chat/` 中名字里的 pid 已经不存在、并且 mtime 超过 1 小时的锁文件；删之前先用 `LOCK_EX|LOCK_NB` 拿锁，拿不到就留着（§6.20）；
- 只在 `hello` 后这一次：`claude-plugin/` 存在时把插件文件更新成内嵌的版本，规则同 §7.6 插件目标的写入，所以插件的模块总是和 helper 同一个版本。不存在时不建：插件是用户在 setup 里启用的；
- 滚动 `logs/serve.log`：每行是 `<RFC 3339 时间> <helper 自己的定长消息>`，不含参数、路径和服务器上其它程序的输出；超过 5 MiB 时改名为 `serve.log.1`，覆盖旧的；
- 删除 `spawn/` 下已结束、会话也不在了（按 §6.12 的身份比较）超过 24 小时的目录。还开着的会话不删，用户可能留着窗格回看，它的 `join`、`close` 还要用。结束时间取 `exit.json` 的 `at`，没有就取目录里最新文件的 mtime：目录本身的 mtime 不随文件追加变化。tmux 不可用或 `socket` 不同时判断不了，按还开着算，有 `exit.json` 且超过 7 天才删。总量超过 64 MiB 时从最旧的已结束目录删起，先删会话不在了的。没有 `meta.json` 且超过 1 小时的目录是建到一半的，也删掉。

已知限制：断线期间没有 serve 进程，不会清理。兜底措施：`secret run` 拒绝使用已过期的值；`/dev/shm` 在服务器重启时清空。

### 6.12 `agent.checkCwd`、`agent.launch` 和结果目录

（ADR-0016）终端批准 `agent.spawn` 之前调 `agent.checkCwd`，批准之后调 `agent.launch`。启动命令由终端从本机设置取出，agent 碰不到。

```jsonc
// agent.checkCwd params
{"cwd": "/home/u/wt/auth/../auth", "parentCwd": "/home/u/proj"}  // parentCwd 是已验证会话的窗格目录，不用 origin 自报的
// agent.checkCwd result
{"cwd": "/home/u/wt/auth", "sameRepo": true, "worktree": "/home/u/wt/auth", "repo": "/home/u/proj/.git", "sessions": ["ph-proj-2"]}
```

- serve 对两个路径做 `Clean` 和 realpath，比较 git common dir。两边都在 git 仓库里、common dir 相同时 `sameRepo` 才是 `true`；不是仓库、没有 git、查询超时或失败都是 `false`（不变量 7）。`worktree` 是 `cwd` 所在工作树的根，没有就省略。`repo` 是 `cwd` 所在仓库 common dir 的 realpath，和 `worktree` 一样在不是工作树、没有 git、查询超时或失败时省略；终端用它认用户允许过的仓库（§5.3，ADR-0066），与 `parentCwd` 无关。`sessions` 是窗格目录在这个工作树（没有工作树时是 `cwd`）里的会话，卡片用它警告并发写。`cwd` 不存在返回 `not_found`。
- 查询：`cwd` 的工作树根和 common dir 合成一次 `git rev-parse --show-toplevel --git-common-dir`，和 `parentCwd` 的 `git rev-parse --git-common-dir` 同时跑，共用 5 秒的取消期限。前一个查询前面再加 `--is-inside-work-tree`，第一行不是 `true` 就当不在工作树里（2.25 以前的 git 在工作树外对 `--show-toplevel` 什么都不印）；输出不以换行结尾、行数和查询的项数对不上（路径里带换行）都算查询失败。负载高时一个 git 进程就可能等上一秒（ADR-0126），挨个跑三次、只给 2 秒时常常超时，`auto` 的预设就因为 `sameRepo` 为 `false` 弹出卡片。
- **回复的顺序**：同 §6.27，serve 收下后接着处理后面的请求，查完才回复。serve 处理到它时已有 16 个在查，就立即回 `rate_limited`。
- 终端在权限锁外调用（`situationOf` 不能阻塞），回来后复核路由版本（§5.3）。卡片和 `agent.launch` 都用它返回的 `cwd`。

```jsonc
// agent.launch params
{
  "id": "sp_1a2b",
  "session": "ph-auth-1",              // 规则同 tmux.newSession 的 name
  "cwd": "/home/u/wt/auth",            // agent.checkCwd 规范化过的
  "kind": "codex",
  "preset": "impl",
  "mode": "exec",                      // "exec" | "tui"
  "input": "codex exec --skip-git-repo-check -o \"$PHROURA_RESULT_FILE\" - < \"$PHROURA_PROMPT_FILE\"",  // 预设命令，续接时是替换了 {id} 的 resume；含义同 tmux.newSession 的 input
  "prompt": "实现登录接口…",
  "system": "只改列出的文件。",         // 可选，≤ 64 KiB，写进 system.md（ADR-0018）；已按这个 agent 要求的形式编码
  "parent": "$3",                      // 父会话的 tmux session ID
  "parentName": "ph-web-1",
  "parentSocket": "/tmp/tmux-1000/default",
  "resume": "8f3c2a…",                 // 可选，续接的 agent 会话；agentSessionId 的初值
  "name": "auth",
  "cols": 120, "rows": 40,             // 可选，规则同 tmux.newSession
  // 以下只有委派（§7.8）才有，都原样写进 meta.json
  "round": 2, "prev": "sp_0f9e", "msgKey": "9c1d…",
  "writes": ["internal/helper/chat_ready*.go"], "checks": ["go vet ./internal/helper"],
  "presetFp": "3f2a…", "model": "gpt-6.1-sol", "effort": "high",
  "replace": {"tmuxId": "$5", "created": "2026-11-04T09:40:00Z"}   // 可选，启动前先关掉的上一轮会话
}
// agent.launch result
{"id": "sp_1a2b", "session": "ph-auth-1", "tmuxId": "$7", "created": "2026-11-04T10:00:00Z"}
```

serve 依次做：

1. 校验参数：任何字段含服务器上发布的通道 A token 或 `phone.token` 时返回 `invalid_params`，不管是哪边批准的（子 agent 的 prompt 会进它自己的对话，不变量 3）；`cwd` 现在解析出来的必须还是它自己（批准之后目录被换成了别的，就返回 `not_found`，不启动），拼好整行：`<helper> __spawn <id> started; <命令>; <helper> __spawn <id> exited <退出码变量>`。`<helper>`、`<id>` 经过 shell 转义。整行超过 4095 字节返回 `invalid_params`，不建会话：shell 没就绪时 tty 的规范模式会截断它，截断的前缀照样执行（`spikes/08-preset-flags`）。`<命令>` 去掉结尾的空白和 `;`；结尾是 `&`、`|`、`\` 或开头是 `exec ` 时返回 `invalid_params`（`&` 在 zsh、fish 下不是语法错误，尾部会立刻跑；`\` 把尾部变成命令的参数；`exec` 让 shell 自己变成作业）。`tui` 模式再追加适配器的参数（Claude、Codex 是 `-- "$(cat "$PHROURA_PROMPT_FILE")"`，agy 是 `-i "$(cat "$PHROURA_PROMPT_FILE")"`：它起来就提交这条，开头是 `-`、`/` 也照原文发给模型，S26）。退出码变量按 `tmux show -gv default-shell`（`default-command` 非空时取它的第一个词）选：`sh`、`bash`、`dash`、`zsh`、`ksh` 用 `$?`，`fish` 用 `$status`，其它返回 `unsupported`；fish 低于 3.4 时 `tui` 模式返回 `unsupported`（它不认 `$(...)`，下面的检查也查不出）。整行要通过 `tmux.newSession` 的 `input` 校验，再让同一个 shell 只解析不执行：`<shell> -n -c '<整行>'`（zsh 加 `-f`，fish 加 `--no-config`，超时 2 秒）。退出码非 0 返回 `invalid_params`（message 是固定文字，不转发 shell 的诊断），否则未闭合的引号会让会话停在续行状态、吞掉之后的输入。shell 不在或超时就跳过这项检查（不变量 7）。两种写法查不出来，是已知的限制：以注释结尾的预设尾部不跑，命令结束后读出来是 `interrupted`；`exec` 写在别的位置（`cd x && exec …`），shell 变成作业，结束后读出来是 `closed`。
   有 `replace` 时，按（这个 serve 的 socket、`tmuxId`、`created`）在 tmux 现有的会话里找它：找到就 `kill-session`，关的那一刻经 `if-shell -F` 在 tmux 里再比一次 `created`，id 被复用了就不关；最多等 5 秒直到 `list-sessions` 里没有它，还在就返回 `internal_error`，不启动；找不到说明已经没了，接着做。关掉的会话不随后面的失败回滚。
2. 建 `~/.phroura/spawn/<id>/`（0700，`O_EXCL`、`O_NOFOLLOW` 加 rename，写法同 §6.10），写 `prompt.md`（0600），有 `system` 时写 `system.md`（0600，内容原样，不加来源行）。`prompt.md` 开头固定一行来源说明：`[phroura] This task was sent by the agent in session <parentName>, not typed by the user here.`。带 `round` 时再按下面的"事实"写 `base.json`，算不出来（没有 git、不是仓库、超时）也写，带上原因：它的耗时算在这一步里，子 agent 要在它之后才开始。
3. 一次 tmux 调用建好会话并写选项，分开调用时轮询会看到没有选项的新会话：tmux 客户端在 `<cwd>` 里运行（§6.5）：`new-session -d -s <session> -x -y -e … -P -F '#{session_id} #{session_created} #{pid} #{socket_path}' ; set-option -t =<session>: status off ; set-option … @phroura-spawn <id> ; set-option … @phroura-parent <parent> ; set-option … @phroura-name <name> ; set-option … @phroura-preset <preset>`。环境变量：`PHROURA_SPAWN`、`PHROURA_PROMPT_FILE`、`PHROURA_RESULT_FILE`，有 `system` 时还有 `PHROURA_SYSTEM_FILE`（`proto.Agents` 声明了 `SpawnSystemInPrompt` 的 kind 除外，见下面的 `prompt.md`）。这里的 `;` 是单独的参数，用来分隔 tmux 命令，不按 §6.5 转义；值仍然按 §6.5 转义。
4. 原子写 `meta.json`（tmp 加 rename）。
5. 叫轮询 goroutine 立刻查一次（§6.5）。子会话的第一个 hook 不会因为终端的快照还没更新而丢。
6. 把整行当作用户输入发进会话的登录 shell（同 `tmux.newSession` 的 `input`），返回。

第 2 到 6 步任何一步失败都回滚：按 `session_id` 关掉已建的会话，删掉目录，返回 `internal_error`。`cwd` 不存在返回 `not_found`；会话名已存在返回 `invalid_params`；服务器没有 tmux 返回 `unsupported`。这个方法不开新的 SSH 通道，不占 `MaxSessions` 的名额。

结果目录：

```
~/.phroura/spawn/<id>/
  meta.json       serve 写，之后不变：id、kind、preset、mode、parent、parentSocket、resume、name、session、tmuxId、socket、created、cwd、serverPid、serverStart，委派另有 round、prev、msgKey、writes、checks、presetFp、model、effort
  prompt.md       serve 写；__spawn exited 时删除
  system.md       serve 写，只在 agent.launch 带 system 时有；__spawn exited 时删除
                  没有系统提示词参数的 kind（`SpawnSystemInPrompt`，目前只有 agy，ADR-0065）不写 system.md、不设 PHROURA_SYSTEM_FILE：
                  不带 resume 时把 system 放进 prompt.md 的开头（`proto.SpawnPromptWithSystem`：一行
                  "[phroura] Standing instructions for this whole conversation, from the user's preset:"、空行、
                  system、空行，再接平常的内容）；带 resume 时丢掉，它在对话的第一条消息里。这时 system 和
                  prompt 加起来超过 120 KiB 是 invalid_params（两者进同一个参数，Linux 单个参数上限 128 KiB）
  events.ndjson   __spawn 和 hook 追加，每行小于 4 KiB，O_APPEND；见下
  replies/<e>.md  tui 模式的回复，hook 写，tmp 加 rename；<e> 是事件 id；超过 256 KiB 截断，事件行标 truncated
  result.md       exec 模式的结果，由预设命令写到 $PHROURA_RESULT_FILE；怎么读见下面的"result.md 的解读"
  exit.json       __spawn exited 写：{"code": 0, "at": "…"}
  以下只有委派（meta.json 带 round）才有，见"事实"和 §7.8：
  base.json       serve 在启动前写，事实的起点
  end.json        这一轮结束后第一个观察者写，O_EXCL
  checks.json     报告结果的 CLI 跑完 check 后写，O_EXCL；await --recheck 用 tmp 加 rename 替换
  announced       认领标记，O_EXCL：第一个报告这一轮的 CLI 的 caller（见下），{"conversation": "…", "task": "…", "at": "…"}，不知道时是 {}；旧版本建的是空文件
  needs_user      最近一次为之返回过的阻塞（那一行事件的 at），只往后改
  quiet           最近一次为之提醒过的安静（那段安静开始前最后一行事件的 e，§7.8，ADR-0125），每段安静写一次
  delegate-receipt.json  delegate、send 启动成功后写，卡片待处理时由之后的 wait 补写（§7.8），O_EXCL：{"wait": "background|poll", "caller": {…}}。wait 只给重试的 send 照原来的方式回执用，不是事实，没有时按调用方的能力表，认不出就 poll；caller 是发起这一轮的命令（见下），不知道时省略
  brief.md        delegate、send 启动成功后写，卡片待处理时由之后的 wait 按交接记录补写（§7.8），O_EXCL：这一轮父 agent 写的简报正文（头部之后的部分；send 不含 --changes 附加的那段），原样，最多 64 KiB，超出的截掉。只给 Chat 显示（ADR-0045），不是事实
  result.json     报告这一轮结果的 CLI（delegate、send、await）写，tmp 加 rename：它打印的信封（§7.8 的 --json 形状，没有 claim.reply 和 next）。同一轮再报告（点名的 await、--recheck）就替换。只给 Chat 显示，不是事实的来源
  review.json     只有复核（ADR-0129，§7.8"复核"）：启动它的 CLI 在启动成功后写，O_EXCL，内容是登记目录的 launch.json 加上 "registration"（登记 id）；读的一方要它的集成树路径（集成失败时是第一块的 `root`）等于这一轮 `meta.json` 的 `cwd`，不等就当作没有
  review-end.json 只有复核：第一个报告这一轮的 CLI 在跑 check 之前写，O_EXCL：{"at": "…", "fingerprints": {"<树的绝对路径>": "<指纹>"}}
```

**复核的登记**（ADR-0129，§7.8"复核"）放在结果目录旁边，同样只由 CLI 读写，serve 只为 Chat 读（§6.13）：

```
~/.phroura/spawn/reviews/<登记 id>/      目录 0700，文件 0600，都是 tmp 加 rename 或 O_EXCL
  registration.json  登记时写，之后不变：{"id", "name", "round", "prev", "msgKey", "preset", "kind", "parentSocket", "parent", "serverPid", "serverStart",
                     "blocks": [{"name": "store", "id": "sp_…"}], "checks": […] 或 null, "body": "…", "caller": {…}, "created": "…"}
  launched           抢到启动权的进程写，O_EXCL：{"pid": 1234, "at": "…"}
  launch.json        启动前写：{"blocks": [{"name", "id", "round", "root", "start", "verdict", "shared", "othersWrites", "fingerprint", "carried", "since", "prior"}],
                     "excluded": [{"name", "id", "reason"}], "integration": {"path", "start", "applied", "error", "fingerprint", "mark"}, "reviewed": ["store"]}
  facts.md           给复核者的事实超过 48 KiB 时的全文
  void.json          作废时写，O_EXCL：{"reason": "…", "at": "…"}
```

- `<登记 id>` 是 `rv_` 加 16 到 64 位小写十六进制。`registration.json` 的 `round` 是复核将要开始的那一轮，复验时 `prev` 是复核当前一轮的 id；`blocks` 是各块的名字和登记轮，按名单的顺序；`checks` 为 null 表示启动时取并集；`body` 是复核简报的正文，`checks`、路径和原因也一样，通道 A 的 token 先换成 `[redacted]`（`launch.json`、`review.json` 同此）；caller 的规则同回执，含 token 时不写。`parent` 这几项同 `meta.json`，认父会话的规则同 §6.12 的"父会话"。
- `integration.mark` 是建树时生成的随机值（32 位小写十六进制），同时写进这棵 worktree 的 git 管理目录（`<公共目录>/worktrees/<名>/phroura-review`），删树之前核对：同名的复核删掉后在原路径重建的树不是这一份，不删。
- 一个登记有了 `launched` 或 `void.json` 就不再是待启动的。有 `launched`、没有 `launch.json`、启动权的锁也没人拿着时，启动进程在调用 `agent.spawn` 之前就没了：下一个等待进程写 `void.json`（`launch interrupted`），照"启动没成"交出进了复核的块。目录随 `spawn/` 的清理在 24 小时后删除；之后还有轮次的 `review.json` 指向它也不要紧，`review.json` 自己带着合成要用的一切。
- 读的一方对每个文件做大小上限（`registration.json`、`launch.json` 各 256 KiB，`facts.md` 1 MiB）和形状检查，不合格的登记当作不存在。

委派的字段（`round`、`prev`、`msgKey`、`writes`、`checks`、`presetFp`、`model`、`effort`）只在 `round` ≥ 1 时出现，`round` 大于 1 时必须有 `prev`；`writes`、`checks`、`msgKey` 的规则见 §7.8，`presetFp` 是 16 位十六进制，`model`、`effort` 规则同预设的同名字段（ADR-0018）。不合规则返回 `invalid_params`。这几个字段只给 CLI 读，serve 只据 `round` 决定写不写 `base.json`、`end.json`，从不执行 `checks`。`O_EXCL` 的文件都先写临时文件再 `link` 成目标名，目标已存在就放弃：读的一方要么看不到，要么看到完整的内容。

**caller**（ADR-0045）：运行 CLI 的那个 agent 对话和它的后台任务，是调用方 harness 的一项能力，由适配器从环境里读，核心只当不透明的字符串比较。`conversation` 是这个对话的记录在 `chat.subscribe` 里的标识（Claude 是记录文件名去掉 `.jsonl`，取自 `CLAUDE_CODE_SESSION_ID`；agy 是 `brain/<id>` 的 `<id>`，取自 `ANTIGRAVITY_CONVERSATION_ID`）；`task` 是 harness 给这次命令的后台任务 id（Claude 是 `readlink /proc/self/fd/1` 匹配 `/tasks/<id>.output` 时的 `<id>`；前台运行时也有，只是记录里找不到它；agy 没有，它的命令跑在伪终端上）。两个都匹配 `^[0-9A-Za-z_-]{1,64}$`，不匹配的省略；都没有时不写 `caller`（`announced` 写 `{}`）。`at` 是这个 CLI 开始运行的时刻（RFC 3339，UTC，带小数秒），有 `conversation` 时才写（ADR-0052）：记录里永远不出现 `task` 时（Claude Code Mode 的代码里跑的命令、前台运行的命令），Chat 靠它把这一轮放到发起它的那次调用附近。读的一方把不是 JSON 的 `announced`（旧的空文件）当作没有 `caller`。复核启动时替进了复核的块建的 `announced` 是 `{"review": "<复核名>", "at": "…"}`（ADR-0129），`review` 的规则同委派名；它没有 `conversation`，Chat 按回执的 caller 选这一轮。`brief.md`、`result.json`、`caller` 写不了（沙箱、权限）只少显示，不影响委派，stderr 不另提示。

每次派发一个新目录，所以 `result.md` 不会是旧的：`codex exec -o` 失败时既不创建也不动已有文件。

- `<id>` 处处校验 `^sp_[0-9a-f]{16,64}$`，文档里的示例是缩短的。没有 `meta.json` 的目录是还没建完的，`join`、`children` 跳过。
- **身份**：子会话是（`socket`、`tmuxId`、`created`），不看名字。`close` 和存活判断都按这三个；`tmux` 的 `$N` 在 server 重启后从头编号，只比 ID 不够。
- **父会话**：`children`、`join --name` 只读文件，从 `$TMUX`（`socket,server 的 pid,session 的数字`）认调用方，三段都要和 `parentSocket`、`serverPid`、`parent` 一致。`serverPid` 取自建子会话时的 `#{pid}`，父子在同一个 server 上；没有这个字段的目录是加字段之前建的，只比另外两段。pid 也会复用（机器重启之后），所以再比 `/proc/<pid>/stat` 的启动时间：`serverStart` 是 serve 建子会话时读到的。两边都只在这个 pid 上的进程名以 `tmux` 开头时才算读到；沙箱的 PID 命名空间里它可能是别的进程或者不存在，这时不比，只看 pid，不会把自己的子 agent 藏起来。

**事件。** 每行：

```jsonc
{"e": "1a2b3c", "at": "2026-11-04T10:00:03Z", "via": "hook", "event": "Stop", "state": "idle", "turnEnd": true,
 "sessionId": "01a1…", "turnId": "01a1…", "transcript": "/home/u/.codex/sessions/…", "reply": true, "truncated": false, "bgWork": false}
```

- `via` 是 `spawn`（`__spawn`）、`hook` 或 `serve`（见"状态"）。`event` 是 agent 原生的事件名（`SessionStart`、`UserPromptSubmit`、`Stop`、`StopFailure`、`Interrupt`、`SubagentStart`、`SubagentStop`、`agent-turn-complete` 等），只用来排查，`__spawn` 的是 `started`、`exited`。`turnId` 是 Codex 的 `turn_id`、Claude 的 `prompt_id`（`SessionStart` 没有）、agy 的 `u<下标>`（这个回合的 `USER_INPUT` 在记录里的 `step_index`，见下面的"agy 读记录补全"）。下面几个没有时省略：`phase` 是适配器标出的角色，折叠和文件超限的规则只看它，不看原生事件名，所以接别的 harness 不用改核心：`start`（开始回合，`UserPromptSubmit`；agy 是 `invocationNum` 为 0 的 `PreInvocation`）、`interrupt`（Codex 的 `Interrupt`）、`subagent_start`、`subagent_stop`；回合结束看 `turnEnd`。`fallback` 是这一行的回复只在回合还没有回复时补上（Codex 的 notify）。`bgWork` 是 Claude 的 `Stop` 带了非空的 `background_tasks`（不看 `session_crons`，循环任务永远不会清空），agy 的 `Stop` 的 `fullyIdle` 为 false。`continues` 是这个 `UserPromptSubmit` 接着当前回合，不是新任务（Claude 的后台任务结束时客户端自己提交的 `<task-notification>`；agy 被后台任务、子 agent 的回信唤醒的回合），由适配器判断。`failed` 和 `error` 是回合因 API 错误结束（Claude 的 `StopFailure`），`error` 是错误文字，截到 1 KiB。
- `started` 另外带 `shell`（调用者即 shell 的 pid）、`shellStart`（它在 `/proc/<pid>/stat` 的 starttime）、`pidns`（`/proc/self/ns/pid` 的链接值）；`exited` 带 `code`，挂起时带 `suspended: true`。
- `hook` 在 `PHROURA_SPAWN` 非空时写这个目录，仍受不变量 6 约束（不输出、1 秒内结束、退出码 0）。先写目录再连终端，两者的失败互不影响。先把回复文件 rename 好，再追加事件行，读的一方才不会看到 `reply: true` 而文件还没有。下面三种不写：
  - 已有 `exit.json`：子 agent 退出后 shell 还在，用户在这个窗格里再起的 agent 继承同一个环境变量，它的事件不算这个子 agent 的。
  - hook 的进程祖先里没有 `started` 记的 `shell`：`new-session -e` 是会话级的环境，同一会话别的窗口里的 agent 也继承它，不挡住的话，子 agent 还卡在启动对话框时，别人的事件会先抢走绑定。
  - hook 的 agent 进程是几个会话共用的（§5.2）：这个环境变量不属于这个窗格。
- **agy 读记录补全**（ADR-0065，S26）：agy 的 hook 不带回复，唤醒的回合和新回合的载荷也一样，所以适配器在所有守卫通过之后、写事件之前读一次记录末尾（同下面的 1 MiB 窗口，按行，认不出的行跳过；记录读不到就什么都不补）。`invocationNum` 为 0 的 `PreInvocation`：找 `step_index` 等于载荷 `initialNumSteps` 减 1 的最后一行（`/rewind` 会重用下标），是 `USER_INPUT` 就是新回合，`turnId` 为 `u<下标>`；是别的行是唤醒，标 `continues`、不带 `turnId`；找不到就按新回合、不带 `turnId`。`/rewind` 之后重打的消息会重用被回退的下标，`turnId` 和那个旧回合相同，折叠因此不开新回合、把它当作旧回合被重新打开（同"结束"里的规则），`join` 拿到的是新回复，这是已知的限制。用户回合的 `USER_INPUT` 在 hook 之前已经写好，唤醒回合的 `SYSTEM_MESSAGE` 写在下标 `initialNumSteps` 处，不影响判断。`Stop`：`turnId` 取最后一行 `USER_INPUT` 的 `u<下标>`（唤醒回合的结束因此归回原来的回合），回复取它之后最后一条 `content` 是非空字符串、没有 `tool_calls` 的 `PLANNER_RESPONSE`，同别的 kind 写成回复文件。
- `exec` 模式只写 `SessionStart`：它只用来记下 `agentSessionId`，不参与状态和回复。hook 没批准时 `codex exec` 一个 hook 都不跑，也不报错，这时 `agentSessionId` 是 `meta.json` 的 `resume`，不是续接就是空的。
- 带 `agent_id` 的子代理事件只写 `SubagentStart`、`SubagentStop`（带 `agentId` 用来配对；都不带 `transcript`，前者的路径是子代理自己的）和报 `waiting` 的事件（`PermissionRequest`、Codex 的 `PreToolUse`）。子代理的 `UserPromptSubmit` 带父的 `session_id`，写了会多算回合。
- hook 只追加，不判断回合。`running` 和 `waiting` 与上一行相同就不追加（`SubagentStart`、`SubagentStop` 除外），免得工具调用多的回合写爆文件。文件超过 1 MiB 后只追加 `UserPromptSubmit`、带 `turnEnd` 的、`Interrupt`、`SubagentStart`、`SubagentStop` 和 serve 的 `state`；超过 8 MiB 后 hook 一行也不写，读的一方也只读这么多，再往后的回合看不到。回合号要从头数，所以 `tui` 模式整个文件都读，不像 `exec` 只读头尾。
- `__spawn` 只供那一行命令使用，不进 `--help`。它只写文件，不连 socket，不输出、不阻塞，退出码永远是 0。子会话的左栏状态两种模式都来自快照的 `spawn`，不来自 `session.status`（`starting`、`running` 显示运行中，`waiting` 显示等你，`exited` 和 `tui` 的 `idle` 显示空闲并在变成它的那一次标"有更新"，`reason` 是 `child_error`、`turn_failed` 时显示错误，`no_signal` 见下）：Ctrl+C 时尾部不跑，靠 `__spawn` 上报就会停在运行中；回合是否定下来、有没有后台任务也只有折叠知道，一条 hook 说不清。代价是比 hook 晚一轮快照。
- `__spawn exited` 要认出挂起：退出码是 147 到 150，或者 shell 还有别的子进程处于 T 状态（Ctrl+Z；fish 下退出码是 0，只能靠后者）。这时 shell 接着往下跑了，作业其实还在，所以只追加带 `suspended` 的事件，不写 `exit.json`，不删 `prompt.md`。`fg` 之后不会再跑一次尾部。

**状态。** 由读的一方按同一条规则算，serve（快照的 `spawn.state`、`spawn.reason`）、`join`、`children` 共用一份实现。按顺序取第一条成立的：

1. 有 `exit.json`：`exited`。三个例外：
   - `code` 是 130：`interrupted`。子进程自己处理了 Ctrl+C 再退出，尾部照跑。
   - `code` 是 129 或 143，且 shell 已不在：`closed`。作业先收到信号、shell 还跑完了尾部时才有；`tmux kill-session` 的实测里没出现过，保留无害。
   - `exec` 模式，`result.md` 解读成打断（见下）：`interrupted`。`claude -p` 收到 Ctrl+C 自己退出，退出码是 0。
2. 有 `started`，且 shell 已不在：`closed`。"不在"是 `/proc/<shell>` 返回 `ENOENT`、starttime 不符，或状态是 Z（僵尸的目录和 starttime 都还在）。
3. 有 `started`，shell 还在，相隔至少 1 秒的两次读取都没有子进程。Z 状态的子进程不算（fish 会留一个）；`children` 读不出来不等于没有，这时跳过这一条。第二次读完再看一遍第 1、2 条：两次读取之间作业可能刚好正常结束，或 shell 刚好没了。
   - 有过带 `suspended` 的 `exited` 事件：用户 `fg` 之后作业结束了，尾部已经跑过，不会再有 `exit.json`。`exec` 模式的 `result.md` 解读成打断时算 `interrupted`，否则 `exited`，退出码未知。
   - 否则 `interrupted`。Ctrl+C 让 shell 放弃了整行，尾部不会再跑。
4. 没有 `started`，`created` 已过 30 秒：`failed`，原因 `launch_failed`。迟到的 `started` 会让它回到后面的规则。
5. 没有 `started`：`starting`。
6. shell 有 T 状态的子进程：`running`，`reason` 是 `suspended`。Ctrl+Z 挂起的作业要用户 `fg` 才继续。
7. `exec` 模式：`running`。
8. `tui` 模式：最新回合按下面折叠的结果，是 `starting`、`running`、`waiting`、`idle` 或 `interrupted`。

读的一方和 `started` 记下的 `pidns` 不同、读不了自己的 `/proc/self/ns/pid`，或 `/proc/<shell>` 返回 `ENOENT` 以外的错误时（agent 的沙箱），`/proc` 不可信，跳过第 1 条的 129、143 例外和第 2、3、6 条，改用 serve 记下的状态：serve 在沙箱外，它按第 2、3、6 条算出的结果一变，就往 `events.ndjson` 追加一行 `{"e": "…", "at": "…", "via": "serve", "event": "state", "state": "closed", "reason": "session_closed"}`，回到运行中也追加。沙箱里的读者取最新这一行，别的读者不用它、照常按规则算。这是 Ctrl+C 和关窗格能传到沙箱里的唯一途径：终端离线时没有 serve，也就没有这一行，所以 `join` 在 stderr 说明这里判断不了进程，并建议带 `--timeout`。`exit.json` 和 hook 事件不受影响。

第 3 条的已知限制：shell 自己就是作业时（内建循环、`read`、只跑内建的函数），约 1 秒后被读成 `interrupted`；极短命令的循环有小概率两次都读到空；双 fork 或 `setsid` 的命令会立刻读成 `exited`，实际还在跑。真实 agent 是 shell 的长期子进程，不受影响。

**`result.md` 的解读。** `exec` 模式读结果时，kind 的适配器可以声明解读方式，没有声明或内容不是预期的形状就按原文。写到一半的信封不算别的形状：整体解析不了，但按 JSON 读得到顶层的 `type` 是 `result`，或者正好断在这个值上，结局已经丢了，可能本来是失败，算 `child_error`。Claude 的预设写 `--output-format json`：`type` 是 `result` 时，`is_error` 为假取 `result` 字段作回复，`is_error` 为真且 `terminal_reason` 以 `aborted_` 开头算打断，别的 `is_error` 为真算 `child_error`（文字写到 stderr）。其中的 `session_id` 优先作 `agentSessionId`。agy 的预设也写 `--output-format json`（ADR-0065）：一行 JSON，有 `status` 时 `conversation_id` 作 `agentSessionId`，`status` 为 `SUCCESS` 取 `response` 作回复，别的 `status` 算 `child_error`，文字取 `error`（空时取 `status`）；解析不了而以 `{"conversation_id"` 开头的算写到一半。回复的上限（§7.7）是对解读出来的回复，不是对文件：先截断的话 JSON 解析不了，打断会被读成成功。有适配器的 kind 最多读 16 MiB，文件更大时读不出判定，算 `child_error`。

**`tui` 模式的折叠。** 只看 `via` 为 `hook` 的行：

- 绑定：第一个带 `transcript` 的事件绑定 `sessionId`，之后别的 `sessionId` 的事件忽略。
- 回合：`UserPromptSubmit` 开始新回合，回合号从 1 起，只在这里加一；带 `continues` 的不开新回合，它的 `turnId` 归到最近一个带 `bgWork` 结束的回合，没有就归到当前回合。`turnId` 已经属于某个回合的再来一次不开新回合，也不算取代。第一个回合开始之前都是 `starting`。`SessionStart`（任何 `source`）、Claude 的 `idle_prompt` 不改变回合状态。Claude 的定时任务提交的 prompt 和手打的分不出来，算新回合，这是已知的限制，默认的第 1 回合不受影响。
- 回合内：`waiting` 就是 `waiting`，`running` 就是 `running`。用户批准之后，要等工具跑完的 `PostToolUse` 才回到 `running`，长命令期间还是 `waiting`，这是已知的限制，所以 `approval` 只是提示。
- 结束：带 `turnEnd` 的第一个事件结束回合，`bgWork` 的按下一条。之后再来的 `Stop` 替换回复，按 `turnId` 归到它所属的回合（Codex 同一个 `turnId` 偶尔发两次，Claude 的后台任务结束后还有一个 `Stop`）。notify 只在还没有回复时补上。当前回合有 `turnId`，而结束事件的 `turnId` 不属于任何回合时，是另一个回合的结束，它的开始没写进文件（hook 写失败）：这一行既不结束当前回合，也不替换回复，交付别的任务的回复比多等更糟。回合没有 `turnId` 时分不出来，归到当前回合。结束之后这一回合又来了 `running` 或 `waiting`（子代理的除外），是用户自己的 `Stop` hook 拦下来让它接着干：回合重新打开，等下一个结束，那个结束说过的一律不算了（回复、失败、后台任务的计时）。`at` 不晚于那个结束的行不算，它是几个 hook 同时写时排在后面的，那时候回合还没结束。安静 1 秒之内没等到这些事件的话，`join` 已经交付了中间的回复，再 `join` 一次读到最新的，这是已知的限制，`Stop` 本身看不出会不会被拦。
- 后台任务：带 `bgWork` 的 `Stop` 先不结束回合，最多等到这一回合第一个带 `bgWork` 的 `Stop` 之后 60 秒。其间来了不带 `bgWork` 的 `Stop`，回合照常结束。到时间还没有，或者来了不带 `continues` 的 `UserPromptSubmit`、进程退出、会话没了，回合就以当时最新的回复结束，`background` 为 `true`（循环任务、长驻进程不会再有事件，不能一直等）。时间按事件行里的算，是文件和当前时间的纯函数，`join` 重跑不会重新计时。之后来的 `Stop` 照常替换回复，再 `join` 一次读到最新的。委派的一轮不按这 60 秒结算，见 §7.8 的"结算"（ADR-0125）。
- 失败：`StopFailure` 结束回合，结局是失败，原因 `turn_failed`。已经有回复的回合不受影响（后台任务结束后那一下失败了，之前的回复还是对的）。之后同一回合来了 `Stop`，结局改成正常。
- 定下来：`turnEnd` 之后 1 秒没有新事件才算有结局，真实模型下 notify 比 `Stop` 晚 0.26 到 0.34 秒。新回合开始、进程退出或会话没了时不用等。时间取到这一行为止最晚的 `at`：解析不了或倒退的不算数，几个 hook 同时写，行的顺序不一定是时间的顺序。
- 回复：都没有回复文件时，目标回合是最新回合才按它的 `turnId` 读 transcript 末尾，否则读到的是后面回合的内容，算 `no_reply`。
- 取代：新回合开始时上一回合既没有 `turnEnd` 也没有 `Interrupt`，先按它的 `turnId` 查 transcript（见"没有事件的结局"），查到就用，否则它的结局是 `interrupted`。这样 Codex 失败的回合，用户接着打字之后也不会读成被打断。
- 打断：回合开始之后收到 Codex 的 `Interrupt` 算 `interrupted`。
- 没有事件的结局：`running` 或 `waiting` 超过 5 秒没有新事件时，适配器读 transcript 末尾（1 MiB 以内，认不出的行跳过），之后每隔 5 秒再读，直到来了新的 hook 或进程没了（进程没了再读最后一次），认不出一律还算运行中，误判成结束比多等更糟。已经有结论了也接着读：用户的 `Stop` hook 可能跑得比要求的安静还久，拦下来时 transcript 又有了新内容，长期运行的 serve 和新起的 `join` 不能因此得出不同的结论。结论要求安静多久，就只认安静够了之后的那一次读取；之前读到的不留用，这几秒里可能又写进了打断。来了新的 hook，读到的结论一律作废，它可能是上一回合的。
  - Claude 看最后一条 `user` 或 `assistant` 行（`last-prompt`、`mode` 这类记账行跳过）。`user` 行带 `interruptedMessageId` 算 `interrupted`，被打断时没有 hook；回合开头落到 1 MiB 之外、窗口里还没有带 `promptId` 的行时，这一行仍算这个回合的。`assistant` 行的 `stop_reason` 是 `end_turn`，且最后一条 hook 和 transcript 的修改时间都过去了 30 秒算结束，回复取这一行：`Stop` 的 hook 可能丢（超时、崩溃），不能一直等；等 30 秒是因为用户自己的 `Stop` hook 可能拦下来让它接着干，所以从 `end_turn` 写下来的时候算，不从回合开始算。回合有 `turnId`，窗口里却认不出这个 `end_turn` 属于哪个回合时，不算结束；回合没有 `turnId` 时只能看末尾。
  - Codex 按这一回合的 `turn_id` 找：`task_complete` 带 `error` 算失败，原因 `turn_failed`（API 失败时没有 hook），带 `last_agent_message` 算结束；`turn_aborted` 算 `interrupted`。
  - agy 按这一回合的 `turnId` 找：从 `step_index` 为这个下标的最后一行 `USER_INPUT` 起，到下一行 `USER_INPUT` 之前；窗口里没有这一行时认不出。最后一行是 `content` 非空、没有 `tool_calls` 的 `PLANNER_RESPONSE` 算结束，回复取它，安静的要求同 Claude（30 秒）。agy 的记录里没有打断的痕迹（Esc 之后只留着那行 `USER_INPUT`），所以不读成 `interrupted`；被打断的这一轮要等用户接着打字开新回合，按"取代"定。
- 子代理：这一回合里开始的 `SubagentStart`（`UserPromptSubmit` 之后、`Stop` 之前的行）到 `Stop` 时还没有 `agentId` 相同的 `SubagentStop`，表示回合结束时子代理还没跑完，它们的结果不在这条回复里（Codex 要到下一条 prompt 之前才交给模型）。再等也不会有新的 `Stop`，所以 `join` 照常返回，在 stderr 注明，`--json` 的 `subagents` 为 `true`。委派的一轮等子代理结束再结算，见 §7.8 的"结算"（ADR-0125）。同一个 `turnId` 的第二个 `Stop` 是罕见的竞态（相隔约 0.1 秒），由上面的"结束"和"定下来"吸收。notify 比 `Stop` 晚，不改这个判断；回合只有 notify、没有 `Stop` 时才按 notify 的时刻算。
- `no_signal`：`started` 之后 60 秒还没有 `UserPromptSubmit`：仍是 `starting`，`reason` 为 `no_signal`（§7.7）。Claude 的 `SessionStart` 能绑定会话，但首条 prompt 没提交时之后什么都没有，所以绑定不算。Codex 的 hook 没批准时 notify 照报，它开始不了回合（标题线程也走它），也不算，它带的回复也不用。Codex 续接的对话还开在别的窗格时也是这样：它弹对话框要先关掉那边，按 `r` 重试之后 prompt 留在输入框里，要用户按回车。计时只用文件里的时间，`join` 重跑不会重新计时。终端据此把会话标成需要处理，不发任何按键。

**结局一览。** serve、`join`、`children` 都按这张表。`spawn.state` 和左栏看最新回合，`join` 看目标回合（§7.7）：

| 情形 | `spawn.state` | `spawn.reason` | 算进 `running` 上限 | `join` |
|---|---|---|---|---|
| 没有 `started`，或还没有回合 | `starting` | 60 秒后 `no_signal`（`tui`） | 是 | 5，`running` 或 `no_signal` |
| 启动超时 | `failed` | `launch_failed` | 否 | 1 |
| 运行中 | `running` | 挂起时 `suspended` | 是 | 5，`running` 或 `suspended` |
| 等批准 | `waiting` | | 是 | 5，`approval` |
| 回合正常结束 | `idle` | | 否 | 0；没有回复时 1，`no_reply` |
| 回合失败 | `idle` | `turn_failed` | 否 | 1，`turn_failed` |
| `exec` 正常退出 | `exited` | | 否 | 0；回复为空时 1，`no_reply` |
| `exec` 非 0 退出，或 `result.md` 解读成错误 | `exited` | `child_error` | 否 | 1，`child_error` |
| `tui` 的进程退出了，回合没有结局 | `exited` | `child_exited` | 否 | 1，`child_exited` |
| 打断（第 1 条的例外、第 3 条、折叠的结果） | `interrupted` | `interrupted` | 否 | 4，`interrupted` |
| 会话没了 | `closed` | `session_closed` | 否 | 4，`session_closed` |

**事实（facts）。**（ADR-0027）委派的每一轮在开始前和结束后各给工作树拍一张快照，`base.json` 和 `end.json` 同一个格式，§7.8 的 `changed`、`outsideWrites`、`commits` 都从两张快照和 git 算出来。只记路径和哈希，不记内容。

```jsonc
{"at": "2026-11-08T10:00:00Z", "root": "/home/u/proj", "format": "sha1",
 "head": "a1b2c3d…", "branch": "main",                  // 分离 HEAD 时 branch 为空，没有提交时 head 为空
 "dirty": {"docs/DESIGN.md": "5e1c…", "old.txt": "-"},  // git status 报告的每个路径 → 工作树里此刻内容的 blob 哈希，没有文件是 "-"，读不了或超过 8 MiB 是 "?"
 "partial": false, "late": false, "error": ""}           // error 非空时只有 at 和 error：not a git repository、git is unavailable、timed out
```

- `root` 是 `cwd` 所在工作树的根（`rev-parse --show-toplevel`），路径都相对它，用 `/` 分隔。`format` 是仓库的对象格式（`rev-parse --show-object-format`），哈希在 Go 里按它算，等同 `git hash-object --no-filters`，不写对象库；符号链接算链接本身的文字，和 git 存的一样。
- `dirty` 来自 `status --porcelain=v2 -z --untracked-files=all --ignore-submodules=all`：改过的、暂存的、未跟踪的，改名的两个路径都算；忽略的文件和子模块里的改动不算。
- **谁写**：`base.json` 由 serve 在 `agent.launch` 的第 2 步写。`end.json` 在这一轮结束（§7.8 的结论不再是 `working`、`needs_user`）后由第一个观察者写：终端连着时是 serve，它照常轮询结果目录，跟着的一轮在它看到结束之前会话就没了，也在不再跟之前写；没连着时是正在等或正在看的 CLI，标 `late: true`。两者都用 `O_EXCL`，先写成的算数。
- **结算的回复**（ADR-0125）：`tui` 模式的 `end.json` 另带 `reply`，是结算时第 1 回合那条回复所在事件的 `e`（§7.8 的"结算"），没有回复时省略。此后 serve 和 CLI 都从 `replies/<reply>.md` 取这一轮的回复，算 STATUS、结论和 `subagents`，不再用此刻折叠出的回复。同时另带 `settlement`，是结算时的结局：`exit`、`reason`（§7.7 `join` 的退出码和原因）、`background`、`subagents`、`replyTruncated`，回复不来自事件（取自会话记录，§6.12 的"回复"）时另有 `transcriptReply`，是那段回复的原文（上限同回复）。有 `settlement` 时两边按它出结论，不再折叠：被打断、没有回复这类没有 `reply` 的结局，之后来了新事件也不变。两个字段同样是结果目录里的不可信内容：`reply` 不是事件的 `e` 那种 32 位小写十六进制，或者 `replies/` 里没有这个文件，`settlement` 不是对象、`exit` 不是 `join` 的退出码（0–5）时，当作没有这两个字段，按此刻折叠；`transcriptReply` 超过回复的上限时截断。`base.json`、`exec` 模式的 `end.json` 没有这两个字段（`exec` 的回复就是 `result.md`）。旧版本写的、两个都没有的 `end.json` 照旧按此刻折叠。
- **改动**：候选路径是两张快照 `dirty` 的并集，加上两个 `head` 不同时 `diff --name-only -z --no-renames <开始> <结束>` 的结果。一个路径在某一刻的内容：在那张快照的 `dirty` 里就取它，否则取那个 `head` 里的 blob（`ls-tree -r -z`，没有就是 `-`）。开始和结束不同的路径算改动：开始是 `-` 为 `A`，结束是 `-` 为 `D`，否则 `M`；有一边是 `?` 的照样列出，`partial` 为 `true`。
- **行数**：开始时不脏的已跟踪路径用 `diff --numstat -z --no-renames <开始的 head> -- <路径>…`（拿工作树比）；新增的未跟踪文件在 Go 里数换行（numstat 没给出的新增路径也这样，比如提交之后又被移出了索引），前 8000 字节里有 NUL 算二进制；二进制和开始时就脏的路径（开始时的内容没有存）为 `null`。行数拿的是此刻的工作树，所以 numstat 前后各核对一次：此刻这个路径的内容和结束快照里的不同（结束之后又被改过，比如 check 改写了它，或者算的时候有人在写）或者读不了时，它的行数也是 `null`，不算 `partial`，改动本身照样算。
- **提交**：`commits` 是 `rev-list --count <开始>..<结束>`；开始的 `head` 不是结束的祖先（reset、rebase）时 `rewritten` 为 `true`。
- **越界**：`outsideWrites` 是改动里不匹配任何一条 `writes`（§7.8 的 glob）的路径。`writes` 相对委派的 `cwd`，先把路径换算成相对 `cwd` 的，在 `cwd` 之外的一律越界；只读委派的任何改动起初都算越界；结果信封再按 §7.8 扫描同树且时间重叠的别的委派，将其范围内的路径移到 `othersWrites`，并记录 `sharedWith` 和 `shared`。这一步只读结果目录的 `meta.json`、`base.json`、`end.json`，不执行命令。
- **上限**：一张快照最多 2000 个路径，比较时候选路径也最多 2000 个（排序后取前面的）；整次最多 3 秒，包括读文件算哈希，单次读卡住也按时返回，那个路径记 `?`；超了就停下、`partial` 为 `true`；单个文件超过 8 MiB 不读，记 `?`。
- **读文件**：经工作树根的 `os.Root`，不读出根之外。路径中间某一段是符号链接时，git 认为它不在工作树里，记 `-`；末级是符号链接时算链接的文字；FIFO、设备等记 `?`。
- **不执行仓库配置的程序**：子 agent 可能改过 `.git/config` 和 `.gitattributes`，而 serve 在沙箱外运行。每次调用都是 `git --no-pager --no-optional-locks --literal-pathspecs -c core.fsmonitor=false -c core.hooksPath=/dev/null -c core.untrackedCache=false -c core.quotePath=false`，在这棵树的受控配置视图里跑（§6.8，`GIT_DIR` 是影子、`GIT_WORK_TREE` 是 `<root>`），环境带 `GIT_OPTIONAL_LOCKS=0`、`GIT_TERMINAL_PROMPT=0`、`GIT_NO_LAZY_FETCH=1`、`LC_ALL=C`；建视图时在影子外读的仓库层和 worktree 层配置（`config --local`/`--worktree --includes --list -z`）里看有没有 `extensions.partialclone` 和 `remote.<名>.promisor`，视图建好后经视图枚举 `filter.*`、`extensions.partialclone`、`remote.*.promisor`（只剩全局和系统层的；后两样有就按部分克隆算），过滤器每个都加上 `-c filter.<名字>.clean= -c filter.<名字>.smudge= -c filter.<名字>.process= -c filter.<名字>.required=false`；是部分克隆（`extensions.partialclone` 有值或某个 remote 的 `promisor` 为真）时不再运行 git，`error` 为 `partial clone`：缺失的对象会触发抓取，执行 `core.sshCommand` 之类并写对象库，旧版 git 不认 `GIT_NO_LAZY_FETCH`。`diff` 一律带 `--no-ext-diff --no-textconv`；`status` 不进子模块。哈希在 Go 里算，不调 `hash-object`。所以它不写索引、不跑过滤器、fsmonitor 和 hook，`git` 本身不在或不是仓库时整个快照只有 `error`（不变量 7）。
- 仓库配置在采集途中被改不影响这一次采集：视图建好后 git 只读影子里生成的配置（ADR-0121，S39 实测）。全局和系统层不在视图里，按采集开始时的枚举清空过滤器；它们不随 agent 变，agent 能改 `~/.gitconfig` 时已经不受沙箱约束。

### 6.13 `chat.subscribe` / `chat.unsubscribe` / `chat.history`

**OpenCode（ADR-0071）。** 订阅用 `agent: "opencode"`、tmux 会话名 `session` 和 TUI 当前的 `agentSessionId`，省略 `path`、`after`、`file`。serve 核对当前窗格与服务会话，按 OpenCode API 返回的顺序把消息映射为 Chat 行。订阅只读，不往窗格里输入，窗格在 copy-mode 里也能订阅；发送和中断在 copy-mode 时仍报 `inMode`。`chat.rows` 的 `file` 是此次订阅内的记录标识，`start`、`end`、行的 `offset` 和 `chat.history` 的 `before` 在该订阅内表示逻辑位置。`start` 为零表示前面没有历史。新订阅从最新一页开始。

```json
{"subscriptionId":"cs_1","agent":"opencode","session":"ph-demo-1","agentSessionId":"ses_7b1"}
```

`chat.rows` 可带 `state`（`idle`、`running` 或 `waiting`）。OpenCode 的 `replace: true` 表示用这批 `rows` 替换从 `start` 起的行，并把当前末尾更新为 `end`。客户端保留 `start` 之前的行。断线期间漏掉的文本在服务端发出该段的完整文本后补齐。例子里的 `start: 3` 指已有回复被替换。

```json
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId":"cs_1","file":"ses_7b1","replace":true,"state":"running","start":3,"end":4,"rows":[{"offset":3,"kind":"text","text":"正在检查代码。"}]}}
```

把 agent 的会话记录解析成 Chat 视图的行（ADR-0023）。解析放在 serve，不显示的内容不传过 SSH。输出和传输无关。终端只给显示着的 Chat 订阅。没有对应的 CLI，agent 调不到。

```jsonc
// chat.subscribe params：第一次打开
{"subscriptionId": "cs_1", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "maxRows": 200}
// 断线或 serve 重启之后，从上次的位置续
{"subscriptionId": "cs_2", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "after": 48213, "file": "2049:1837"}
// Pi 当前窗格的活动分支。打开已保存的记录时省略 session
{"subscriptionId": "cs_5", "agent": "pi", "path": "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_01a19c9d-1766-75ab-a86b-f21ddd0dc837.jsonl", "session": "ph-web-1"}
// chat.subscribe result
{}
// 事件。reset 表示丢掉已有的行，从这里重新开始
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "reset": true, "file": "2049:1837", "start": 31024, "end": 48213, "rows": []}}
// 之后的 start 等于上一条的 end
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 48213, "end": 49007, "rows": []}}
// 只改变会话信息、没有显示行时也发事件
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 49007, "end": 49500, "rows": [], "meta": {"cwd": "/home/u/proj", "branch": "main"}}}
// 只改变模型设置、没有显示行时也发事件
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 49500, "end": 49800, "rows": [], "model": {"id": "claude-opus-5-5", "name": "Opus 5.5", "effort": "high", "ultracode": false}}}
// Codex 的 ultra 是思考强度
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_4", "start": 1200, "end": 1600, "rows": [], "model": {"id": "gpt-6-astra", "effort": "ultra", "speed": "priority"}}}
// Codex 的记录给出窗口大小
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_4", "start": 1600, "end": 2100, "rows": [], "model": {"id": "gpt-6-astra", "effort": "ultra", "window": 475000}, "context": {"used": 31583}}}
// 只改变上下文用量、没有显示行时也发事件
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 49800, "end": 50100, "rows": [], "context": {"used": 72970}}}
// 只改变子代理和工作流的状态、记录没有往前走时也发事件：start 等于 end
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"subagents": [{"id": "a88e9e908d2e49469", "toolId": "toolu_04", "type": "general-purpose", "label": "Survey the store module", "model": "haiku", "state": "running"}, {"id": "a0d2e7c27f780bee3", "toolId": "toolu_05", "parent": "a88e9e908d2e49469", "type": "Explore", "label": "Find the callers", "state": "done"}]}}}
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"subagents": [{"id": "a52f27d21c0e8d448", "toolId": "repl_00000000-0000-4000-a000-000000000004", "scriptToolId": "toolu_08", "type": "general-purpose", "label": "Mobile B: the conversation page", "model": "opus", "state": "running"}]}}}
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"workflows": [{"run": "wf_912a8f4d-604", "name": "review-chat-polish", "state": "running", "phases": ["Review", "Verify"], "agents": [{"id": "a373c7db0ab1faf60", "label": "review:state-layout", "phase": "Review", "model": "sonnet", "state": "done"}, {"id": "ae4e0851c6fdc7afe", "label": "verify:state-layout", "phase": "Verify", "model": "sonnet", "state": "running"}]}]}}}
// 工作流结束后带汇总里的合计；失败和被停的带 error
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"workflows": [{"run": "wf_76eeb818-783", "name": "s21-probe", "summary": "S21 probe workflow", "state": "failed", "error": "Error: s21 script error", "phases": ["One", "Two"], "agents": [{"id": "a096b592052c92a32", "label": "one:a", "phase": "One", "model": "sonnet", "state": "done"}], "tokens": 202, "toolCalls": 1, "durationMs": 5214, "file": "/home/u/.claude/projects/-home-u-proj/8f3c2a/workflows/wf_76eeb818-783.json"}]}}}
// 这个对话发起的委派（ADR-0045）：工作中，task 对上发起它的那次 Bash 结果的 ref
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "delegations": {"rounds": [{"id": "sp_3f9a1c0d2b4e6f70", "name": "chat-ready", "round": 1, "task": "byqmd2h63", "kind": "codex", "preset": "impl", "model": "gpt-6.1-sol", "effort": "high", "mode": "tui", "session": "ph-telescopefish-3", "cwd": "/home/u/proj", "writes": ["internal/helper/chat_ready*.go", "docs/protocol.md"], "checks": ["go test ./internal/helper -run ChatReady", "go vet ./internal/helper"], "brief": "# chat-ready\n在 serve 里实现 protocol §6.15 的 chat.ready。\n", "briefBytes": 6812, "briefPath": "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/brief.md", "verdict": "working", "startedAt": "2026-11-12T10:02:11Z", "seconds": 252}]}}}
// 结束、检查跑完、被取走之后：reported 对上带回它的那条 task 提示的 ref
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52000, "end": 52000, "rows": [], "delegations": {"rounds": [{"id": "sp_3f9a1c0d2b4e6f70", "name": "chat-ready", "round": 1, "task": "byqmd2h63", "reported": "byqmd2h63", "calledAt": "2026-11-12T10:02:10.512Z", "kind": "codex", "preset": "impl", "model": "gpt-6.1-sol", "effort": "high", "mode": "tui", "session": "ph-telescopefish-3", "cwd": "/home/u/proj", "writes": ["internal/helper/chat_ready*.go", "docs/protocol.md"], "checks": ["go test ./internal/helper -run ChatReady", "go vet ./internal/helper"], "verdict": "unmet", "startedAt": "2026-11-12T10:02:11Z", "settledAt": "2026-11-12T10:13:13Z", "seconds": 662, "claim": {"status": "done", "summary": "Added chat.ready with the pgrp check; 14 targeted tests pass."}, "checkResults": [{"cmd": "go test ./internal/helper -run ChatReady", "exit": 0, "seconds": 14.2, "timedOut": false, "tail": "ok  \tphroura/internal/helper\t14.2s"}, {"cmd": "go vet ./internal/helper", "exit": 1, "seconds": 3.1, "timedOut": false, "tail": "internal/helper/chat_ready.go:88: unreachable code"}], "changes": {"files": [{"path": "internal/helper/chat_ready.go", "status": "A", "added": 180, "deleted": 0}, {"path": "internal/helper/chat_ready_test.go", "status": "A", "added": 29, "deleted": 0}, {"path": "docs/protocol.md", "status": "M", "added": 3, "deleted": null}], "dirtyAtStart": 1}, "replyPath": "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/replies/e7.md"}]}}}
// 子目录里的委派，同一工作树里还有并行的委派（ADR-0077）：路径相对 root，越界的、落在别人范围里的排在前面，带全部文件的合计
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52000, "end": 52000, "rows": [], "delegations": {"rounds": [{"id": "sp_8c21d4e5f6a7b809", "name": "web-login", "round": 1, "kind": "codex", "preset": "impl", "mode": "tui", "session": "ph-web-2", "cwd": "/home/u/proj/packages/web", "writes": ["src/login/**"], "verdict": "claimed", "startedAt": "2026-11-18T09:00:05Z", "settledAt": "2026-11-18T09:12:40Z", "seconds": 755, "claim": {"status": "done", "summary": "Login form wired to the new API."}, "changes": {"files": [{"path": "packages/web/vite.config.ts", "status": "M", "added": 2, "deleted": 1}, {"path": "packages/api/src/auth.ts", "status": "M", "added": 40, "deleted": 6}, {"path": "packages/web/src/login/form.tsx", "status": "A", "added": 120, "deleted": 0}], "more": 1, "outside": ["packages/web/vite.config.ts"], "othersWrites": ["packages/api/src/auth.ts"], "sharedWith": ["api-auth"], "shared": true, "added": 170, "deleted": 7, "root": "/home/u/proj"}}]}}}
// 记录文件没了、被换掉或变短，订阅随之结束
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "ended": true}}
// 记录文件还不存在（新会话在第一条消息之前）：不带 file 的 reset，文件出现后再发一条带 file 的
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_3", "reset": true, "start": 0, "end": 0, "rows": []}}

// chat.unsubscribe params
{"subscriptionId": "cs_1"}
// chat.unsubscribe result
{}

// chat.history params：要 before 之前的行，before 通常是最靠前的 start
{"subscriptionId": "cs_1", "before": 31024, "maxRows": 200}
// chat.history result：start 为 0 表示到文件开头了
{"start": 20455, "rows": []}
// chat.history params：要从 after 起往后的行（从搜索结果跳到对话中间，往下接着看，ADR-0074）
{"subscriptionId": "cs_1", "after": 31024, "maxRows": 200}
// chat.history result：end 是读到的最后一条记录之后的位置
{"start": 31024, "end": 36100, "rows": []}
```

```jsonc
// ChatRow（上面的 rows 里每一项）
{"offset": 31024, "at": "2026-11-07T10:33:25.373Z", "kind": "user", "text": "跑一下测试", "images": 1}
{"offset": 31890, "at": "2026-11-07T10:33:47.170Z", "kind": "thinking", "text": "…", "durationMs": 21797}
{"offset": 33012, "at": "2026-11-07T10:33:47.186Z", "kind": "text", "text": "先看失败的用例。", "fromThinking": true}
{"offset": 33500, "at": "2026-11-07T10:33:48.002Z", "kind": "toolUse", "toolId": "toolu_01", "tool": "Bash", "title": "Run the test suite", "summary": "go test ./...", "text": "go test ./..."}
{"offset": 41200, "at": "2026-11-07T10:33:59.410Z", "kind": "toolResult", "toolId": "toolu_01", "text": "FAIL …", "error": true, "truncated": true}
{"offset": 42000, "kind": "toolUse", "toolId": "toolu_02", "tool": "Write", "summary": "src/app.go", "text": "file_path: src/app.go\ncontent: package app\n", "bytes": 12}
{"offset": 43000, "kind": "toolResult", "toolId": "toolu_02", "text": "File created", "added": 1, "removed": 0, "patch": "@@ -0,0 +1,1 @@\n+package app"}
{"offset": 44000, "kind": "toolUse", "toolId": "exec-00000000-0000-4000-a000-000000000001", "tool": "exec_command", "summary": "go test ./...", "text": "go test ./...", "command": true}
{"offset": 44000, "index": 1, "kind": "toolResult", "toolId": "exec-00000000-0000-4000-a000-000000000001", "text": "ok demo\n"}
{"offset": 45100, "kind": "toolResult", "toolId": "toolu_03", "text": "[image]", "images": 1}
{"offset": 45600, "kind": "toolResult", "toolId": "toolu_06", "text": "Workflow launched in background.", "ref": "wf_912a8f4d-604"}
{"offset": 45700, "kind": "toolResult", "toolId": "toolu_07", "text": "Command running in background with ID: byqmd2h63. …", "ref": "byqmd2h63"}
{"offset": 51000, "kind": "notice", "notice": "task", "text": "Agent \"Survey the store module\" finished", "toolId": "toolu_04", "ref": "a88e9e908d2e49469", "task": {"status": "completed", "result": "The store keeps sessions in …", "tokens": 18210, "toolUses": 23, "durationMs": 48211}}
{"offset": 52000, "kind": "notice", "notice": "task", "text": "Background command \"Delegate chat-ready\" completed (exit code 0)", "toolId": "toolu_07", "ref": "byqmd2h63", "task": {"status": "completed"}}
{"offset": 46000, "kind": "toolUse", "toolId": "exec-00000000-0000-4000-a000-000000000002:0", "tool": "apply_patch", "summary": "/home/u/proj/src/app.go", "text": "/home/u/proj/src/app.go", "nested": true}
{"offset": 46000, "index": 1, "kind": "toolResult", "toolId": "exec-00000000-0000-4000-a000-000000000002:0", "added": 1, "removed": 1, "patch": "@@ -1,1 +1,1 @@\n-package main\n+package app"}
{"offset": 47800, "index": 1, "kind": "notice", "notice": "interrupted"}
{"offset": 47900, "at": "2026-11-14T05:39:26.144Z", "kind": "notice", "notice": "wake"}
{"offset": 47920, "at": "2026-11-25T04:38:21.287Z", "kind": "notice", "notice": "recap", "text": "PRD v0.9 和复用评估已写好放在 .docs/，要等公司回答 6 个问题后定稿。下一步请你把后台的配置截图发我。"}
{"offset": 47950, "at": "2026-11-21T12:21:54Z", "kind": "notice", "notice": "toPlanner", "text": "Status report:\n\n1. Done: step 1 and step 2, tests pass.\n2. Remaining: step 3."}
{"offset": 47970, "at": "2026-11-21T12:25:46Z", "kind": "notice", "notice": "toExecutor", "text": "Execution is on track. Pick up at step 3:\n\n1. Add the dialog."}
{"offset": 48000, "kind": "toolUse", "toolId": "toolu_08", "tool": "REPL", "title": "Read the config and run the tests", "text": "const conf = await file('conf.txt').text();\nawait $`go test ./...`", "script": true}
{"offset": 48100, "kind": "toolResult", "toolId": "toolu_08", "text": "(dispatched #1)"}
{"offset": 49000, "kind": "toolUse", "toolId": "repl_00000000-0000-4000-a000-000000000003", "tool": "Bash", "summary": "go test ./...", "text": "go test ./...", "nested": true}
{"offset": 49100, "kind": "toolResult", "toolId": "repl_00000000-0000-4000-a000-000000000003", "text": "ok demo"}
{"offset": 53000, "kind": "toolUse", "toolId": "s53", "tool": "write_file", "title": "Write the implementation plan", "summary": "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/implementation_plan.md", "text": "ArtifactMetadata: {\"RequestFeedback\":true,\"Summary\":\"Move the login form to the new API in three steps\",\"UserFacing\":true}\nContent: # Plan\n\n1. Move the form.\n\nPath: /home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/implementation_plan.md\ntoolSummary: Write the implementation plan", "bytes": 26, "agentDir": true, "artifact": {"path": "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/implementation_plan.md", "summary": "Move the login form to the new API in three steps", "feedback": true}}
{"offset": 31500, "at": "2026-11-29T10:37:09.006Z", "kind": "user", "text": "/demo 看看 @src/app.go", "invokes": [{"name": "demo"}], "files": ["src/app.go"]}
```

| `kind` | 含义 | 字段 |
|---|---|---|
| `user` | 用户消息 | `text`；`images`：图片的个数，图片本身不传，用 `chat.image`（§6.17，省略 `toolId`）取。Claude 的文字去掉开头那串图片占位 `[Image #N]`，只去 `imagePasteIds` 里的；可选的 `invokes`、`files` 是这条消息调用的命令和 skill、引用的文件，见下面"用户行的命令、skill 和文件"（ADR-0131） |
| `text` | agent 的正文，可以渲染 Markdown | `text`；`fromThinking`：记录里是思考块，适配器判断它是正文（ADR-0023）。内容是改写过的，界面不声称是模型的原话 |
| `thinking` | 思考 | `text`；`durationMs` |
| `toolUse` | 工具调用 | `toolId`、`tool`；`summary`：一行摘要，可以空；`text`：输入，纯文本，Bash 只放命令，ExitPlanMode 的非空字符串 `input.plan` 只放计划原文（空或不是字符串时按通用工具输入显示）；可选的 `title` 取任意工具 `input.description` 的非空字符串，和 `summary` 一样取第一个非空行、折叠空白，最多 200 个 rune，空或不是字符串时省略；可选的 `bytes` 给 Write 或下文 agy 的写文件工具，是写入内容字符串截断前的字节数（Claude 取 `input.content`），空内容为 0，没有字符串内容时省略；可选的 `agentDir`、`artifact` 只给 agy 写、改文件的调用，见下文 agy 的来源 |
| `toolResult` | 工具结果，按 `toolId` 和调用配对 | `toolId`；`text`：输出，可以空；`error`；可选的 `images` 是结果里能用 `chat.image`（§6.17）取的图片的个数，图片本身不传，为 0 时省略（ADR-0039）：Claude 数 `tool_result.content` 数组里 `type` 为 `image`、`source.type` 为 `base64` 的块（`text` 里照旧写 `[image]`），Codex 数 `*_output` 的 `output` 数组里 `type` 为 `input_image`、`image_url` 以 `data:` 开头的元素；可选的 `added`、`removed` 和 `patch` 只在用户记录恰好一个 `tool_result` 块时取顶层 `toolUseResult`，多个或无法确认数量时都省略；没有对象或没有数组 `structuredPatch` 时都省略。`added`、`removed` 总是一起给，统计所有 hunk 的 `lines` 字符串里以 `+`、`-` 开头的行；空数组且 `type` 为 `create` 时，按字符串 `content` 的 `\n` 分行（结尾换行不多算，空内容为 0），`added` 为行数、`removed` 为 0，没有字符串内容时都省略。`patch` 是统一差异正文，无 `---`/`+++` 文件头：每个 hunk 为 `@@ -oldStart,oldLines +newStart,newLines @@`，后接原样的 `lines`，用 `\n` 连接；新建文件是 `@@ -0,0 +1,N @@`，每行内容前加 `+`。hunk 字段缺失或类型不对时省略 `patch`，行数按能数的数；正文超过 64 KiB 时省略 `patch`，只保留行数；`patch` 总是完整的，和 `truncated` 无关 |
| `notice` | 提示 | `notice`：`interrupted`（用户中断）、`apiError`、`compacted`（上下文被压缩）、`command`（本地命令的输出）、`task`（后台任务的通知）、`turnEnd`（回合结束，带 `durationMs`）、`info`、`recap`（agent 在用户离开后写的回顾，见下面"Claude 的 recap"，ADR-0119）、`skipped`（这一行太大，没有解析）、`wake`（agent 空闲时，它留在后台的东西有了消息，开启一个回合；Claude Code Mode 不带 `text`，agy 是 swarm 留言板的新留言，见下面各自的来源）、`toPlanner` 和 `toExecutor`（agy Orchestrator 的交接：执行模型交回规划模型审阅，`text` 是执行模型的汇报；规划模型交出计划、执行模型接着做，`text` 是计划；都可以没有 `text`，不开回合，见下面 agy 的来源，ADR-0112）；`text` 可选。`task` 可选地带 `toolId`（发起这个任务的调用）、`ref`（任务的 id）和 `task` 对象（见下，ADR-0045） |

`toolUse` 的可选布尔字段 `command` 表示 Codex 实际执行的命令，`text` 是命令正文，配对结果的 `text` 是命令输出。可选布尔字段 `nested` 表示 Codex 程序化工具脚本里实际执行的一次改文件或看图（`FileChange`、`ImageView`，见下文的来源），或 Claude Code Mode 的代码里实际执行的一次工具调用。可选布尔字段 `script` 标记分页记录中只引用命令、终端轮询、改文件和看图的外层程序化工具脚本，以及等待这类运行时的 `wait`；Claude 的 `REPL`、`Poll` 调用也带它。

共有字段：`offset` 是产生这一条的记录行在文件里的字节位置；`index` 是同一行产生多条时的序号，从 0 开始，为 0 时省略，`offset` 和 `index` 合起来是这一条的身份；`at` 取自记录行，可选；`truncated` 表示 `text` 被截断，或者这一记录行后面的条目被丢掉了。新增 `kind`、`notice` 和字段不升版本，终端跳过不认识的。所有文字都来自 agent 和它读到的内容，是不可信文本。

`toolResult` 的可选字段 `ref` 是这次调用启动的东西在 `agents` 里的 id（ADR-0044）：Claude 取顶层 `toolUseResult.runId`，只在同一个对象的 `taskType` 是 `local_workflow`（`Workflow` 工具的结果）、并且值匹配 `agents` 里 `run` 的格式时带。终端靠它把这一行和 `agents.workflows` 里的一项对上；子代理不用它，`agents.subagents` 的项自己带 `toolId`。Claude 的结果顶层 `toolUseResult.backgroundTaskId` 是字符串、匹配 `^[0-9A-Za-z_-]{1,64}$` 时（在后台运行的 `Bash`），`ref` 是它：这次调用启动的后台任务，终端用它对上 `delegations` 里一轮的 `task`（ADR-0045）。两者都有时取 `runId`。

`task` 提示的 `toolId`、`ref` 和 `task` 对象（ADR-0045）：`toolId` 最长 128 字节，`ref` 匹配上面的格式，不合格的省略。`task` 对象的字段都可选，没有一个时省略整个对象：`status` 是任务怎么结束的，1–32 个 `[a-z_]`（Claude 见过 `completed`、`failed`、`killed`），终端不认识的照普通结束显示；`result` 是任务自己报告的结果（原生子代理最后的回复），最多 4096 字节，在 rune 边界截断，截过时 `resultTruncated` 为 `true`；`tokens`、`toolUses`、`durationMs` 是非负整数的用量。`text` 照旧是一行摘要。

**用户行的命令、skill 和文件**（ADR-0131，S44）。`user` 行的两个可选字段，终端据此把正文里对应的写法画成标签；不认识它们的终端照旧只显示 `text`：

- `invokes`：这条消息调用的命令和 skill，按出现的顺序、去重，最多 8 项。每项 `{"name": "demo"}`，`name` 不带前缀，规则同 §6.39 的 `name`；Codex 的 skill 另带 `"prefix": "$"`，省略是 `/`。
- `files`：这条消息引用的文件或目录，按出现的顺序、去重，最多 32 项。每项是路径原文：1–4096 字节、合法 UTF-8、没有控制字符，可以是相对路径，目录以 `/` 结尾。不核对存不存在。

来源：

- **Claude**（2.1.332）：
  - 内容去掉首尾空白后以 `<command-name>` 或 `<command-message>` 开头、`<command-name>` 不空时，**先按命令行解包，再看 `origin`**。`text` 是 `<command-name>` 的内容，`<command-args>` 不空时加一个空格接上；`invokes` 是去掉开头 `/` 的命令名。MCP prompt 的命令名是 `<server>:<prompt> (MCP)`，按 §6.39 换成 `mcp__<server>__<prompt>`，`text` 里也写换过的，免得正文里找不到标签对应的写法。用户敲的命令和 skill 那一行带 `origin: {"kind": "human"}`，先看 `origin` 的话，这一行会把标签原文当正文显示。
  - skill 展开的正文是另一条 `isMeta` 的用户记录，照旧不出行。
  - `files` 取正文里的 `@` 引用：在开头或空白之后的 `@`，后面是 `"…"`（中间没有 `"`）时取引号里的，否则取到下一个空白为止。去掉行号后缀（`#L10-20`、`#10-20`），后缀不进 `files`。以 `agent-` 开头的（子代理）、去掉后缀后为空的不算。
  - Claude 提交时把这些引用读成 `attachment` 记录，那些行照旧不出行，内容不传。
  - 打错的命令（`/dem`）只多一行 `type` 为 `system`、`subtype` 为 `informational` 的记录（"Unknown command: /dem. Did you mean /demo?"）。它给 `notice: "info"`，`text` 取 `content`。
- **Codex**：`UserMessage.content` 里 `type` 为 `skill`、`name` 是字符串的项，按出现的顺序作 `invokes`，带 `prefix: "$"`。`<skill>` 正文在 `response_item` 里，照旧不传。Codex 的 `@` 只是文字，不给 `files`。
- **agy**（1.5.20）：
  - `<ADDITIONAL_METADATA>` 里每段 `<SKILL>` 的开头是 `The user has explicitly invoked the (<名字>) skill`，括号里的名字作 `invokes`。
  - 以 ` is a [File]:` 或 ` is a [Directory]:` 结尾的一行，下一行是绝对路径时作 `files`，目录补 `/`。agy 只给从它自己的弹层选中的项写这一行，Chat 粘贴的 `@路径` 没有（S44）。
  - `<USER_REQUEST>` 照旧是正文。

**Claude 的工具字段来源**（2.1.319）：`title`、`bytes` 来自 assistant 的 `tool_use.input`；增删行数和差异来自 user 记录顶层的 `toolUseResult`。Edit 的结果带 `structuredPatch`，Write 的结果带 `type`（`create` 或 `update`）、`structuredPatch` 和 `content`；Bash 等任意工具的 `input` 可以带 `description`。这些是没有文档的记录格式，Claude Code 升级后要回归；只解码用到的字段，不读取 `originalFile`，只在新建文件时解码结果的 `content`。

**Claude Code Mode 的记录来源**（2.1.325，实验功能，`CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1`）：Claude 写一段 JavaScript，由 Claude Code 执行，一段代码里调用多次工具。每一行照样独立解析：

- 代码本身是一次 `REPL` 调用：`input.code` 是代码，`input.description` 照常作 `title`。`text` 只放 `code`（同 Bash 只放命令），带 `script`。代码在后台跑时（auto、bypass 模式）它的结果只有 `(dispatched #N)`，返回值在 `queue-operation` 行和 `poll_events` 附件里，不传；同步跑时（其他模式）结果是 `<repl-output>` 包着的返回值，代码读到的图片也在这里。模型等后台代码用的 `Poll` 调用同样带 `script`。
- 代码里的每次工具调用另写一组记录行，assistant 的 `tool_use` 和 user 的 `tool_result` 的顶层都带 `isVirtual: true`，`id` 形如 `repl_<UUID>`。这组行在调用结束时才一起写（2.1.325 实测）：还在跑的调用（子代理、几分钟的命令）在记录里只看得到外层的 `REPL` 调用，结束时代码可能早已返回，这组行就落在后面的回合里。结果里没有 `backgroundTaskId`，所以代码里跑的 `phroura delegate` 对不上 `task`（见 `delegations` 的 `calledAt`）。照普通调用解析，`toolUse` 带 `nested`。调用成功时 `tool_result.content` 是空字符串，结果的 `text` 改从顶层 `toolUseResult` 取：有字符串 `stdout` 的（Bash）取 `stdout`，`stderr` 不空时换行接上；`type` 为 `text` 的（Read）取 `file.content`；`type` 为 `image` 的写 `[image]`，图片本身在 `REPL` 的结果里；有字符串 `mode` 的（Grep）取字符串 `content`，没有 `content` 时和带数组 `filenames` 的（Glob）一样每行一个文件名；别的形状留空，超过 `text` 的上限时截断并设 `truncated`。失败时 `content` 照常有文字、`is_error` 为真。改文件的 `added`、`removed`、`patch` 照常来自 `toolUseResult`。
- 代码抛错时多一组同样带 `isVirtual` 的 `REPL` 调用，`id` 形如 `repl-error-<UUID>`，`input` 是空对象，结果是错误信息、`is_error` 为真。它带 `nested`，不带 `script`。
- 终端在同段有带 `command` 或 `nested` 的行时，省略结果不是错误的 `REPL`、`Poll` 调用（Codex 的包装调用另要求结果第一行是 `Script completed`）。代码失败由 `repl-error` 那一行显示。
- 后台的代码有了消息（返回值、后来的输出）时把它交给模型：模型正在工作就随下一次请求带上，记录里只有一行 `attachment.type` 为 `poll_events` 的附件（`envelopes` 是给模型的事件），不产生行；模型已经空闲时 Claude Code 自己开一个回合，先写一条 `type` 为 `user`、`isMeta` 为真、`turnOrigin` 为 `system` 的记录（`message.content` 是空数组），再写同样的附件。前一条给 `notice: "wake"`，不带 `text`，终端把它当作回合的开头，同 `task` 提示（ADR-0052）。`turnOrigin` 是别的值的 meta 记录不是它。

**Claude 的 recap**（2.1.322–2.1.332，ADR-0119）：Claude 在用户离开一阵（终端失焦）后写的回顾。`type` 为 `system`、`subtype` 为 `away_summary` 的记录给 `notice: "recap"`，`isSidechain` 为真的跳过。`text` 取 `content`（不是字符串就跳过这一行）：去掉首尾空白，再去掉末尾的提示，即最后一个 ` (` 起到结尾、以 `recaps in /config)` 结尾的那一截（2.1.322 写作 ` (disable recaps in /config)`，2.1.329 起是 ` (turn off recaps in /config)`，每个进程只有头几条带），去掉后再去一次首尾空白；剩下空的不给行。手动 `/recap` 的输出照旧是 `command`。终端把 `recap` 画成回顾卡片，不开回合、不算最终回复。Codex 的回顾不在记录里，见 `chat.rows` 的 `recap`。

**Codex TUI 的记录来源。** 每一行独立解析，历史分页、追加和重连采用相同的规则：

- `event_msg` 中的 `item_completed.item`：`UserMessage` 给用户输入（文字及图片个数），`AgentMessage` 给正文（含中途说明），`Reasoning` 给可显示的 `summary_text`。`UserMessage.content` 的 `local_image` 和 `image` 各算一张图。文字中的 `[Image #N]` 只有在 `text_elements` 的字节范围、占位内容和实际文字都对应时才去掉，最多去掉图片个数个。占位后的一个空格在开头或已有分隔空白时也去掉。旧会话分别用 `user_message`、`agent_message`、`agent_reasoning`。`response_item` 的消息和思考不传，避免重复显示，也避开注入给模型的上下文。
- 直接工具取 `response_item` 的 `function_call`、`custom_tool_call` 和对应的 `*_output`，用 `call_id` 配对。`exec_command` 的输入和摘要取 `cmd`，其他调用取 `arguments` 或 `input`。同一直接工具的 `item_completed` 不再产生一组调用和结果。工具输出只取文字部分，命令退出码保留在原输出中。
- Codex 0.167.0 的程序化工具调用由 `custom_tool_call` 的 `exec` 承载。分页记录的 `item_completed.item` 中，`CommandExecution` 的 `id` 形如 `exec-<UUID v4>` 时，是脚本内实际执行的一条命令。按完成记录的位置生成一组同 ID 的 `toolUse` 和 `toolResult`。命令来自 `command` 参数数组，已知 shell 的命令参数取原文，输出来自 `aggregated_output`。未成功的状态或非零退出码标记为失败。外层脚本和 `wait` 的结果仍按各自的 `call_id` 配对，内层命令不用外层输出。
- 分页记录的 `item_completed.item` 中，`FileChange` 的 `id` 形如 `exec-<UUID v4>` 时，是脚本内实际执行的一次 `apply_patch`（ADR-0039）。`changes` 对象的每个键是一个文件，按键的字典序编号（从 0 起）后各生成一组 `toolUse` 和 `toolResult`：`toolId` 为 `<id>:<序号>`，`tool` 为 `apply_patch`，`summary` 和 `text` 是文件路径（`update` 带非空字符串 `move_path` 时是新路径），带 `nested`。路径按 `cwd` 的规则校验（干净的绝对路径、合法 UTF-8、无控制字符、最长 4096 字节），不合格的键跳过，序号仍然占用。结果的 `added`、`removed`、`patch` 按变更的 `type` 取：`add` 按字符串 `content` 算，同 Claude 的新建文件；`delete` 也按 `content`，`patch` 是 `@@ -1,N +0,0 @@` 后接每行前加 `-` 的内容，`removed` 为行数、`added` 为 0（空内容时都为 0、没有 `patch`）；`update` 的 `unified_diff` 本身就是 hunk，原样作 `patch`，以 `+`、`-` 开头的行计数（`---`、`+++` 开头的文件头行不计，也不进 `patch`）。没有字符串内容的省略这三个字段，`patch` 超过 64 KiB 同样只留行数。`item.status` 不是 `completed` 时结果设 `error`，`text` 取 `stderr`。结果不带别的文字。
- 同样形如 `exec-<UUID v4>` 的 `ImageView` 生成一组 `tool` 为 `view_image` 的 `toolUse`（`summary`、`text` 是 `path`；`file://` URL 解成路径，解不了或不是干净的绝对路径时用原文按摘要的规则截断）和空的 `toolResult`，带 `nested`。图片本身在外层脚本的结果里（见 `images`）。
- 外层 `exec` 脚本里可辨认的 `tools.<name>(...)` 用于生成显示名。只引用一种工具时显示该名称，单次命令有字面量 `cmd` 时也带摘要。引用多种工具时摘要列出工具名。带 `ordinal` 的分页记录中，仅引用 `exec_command`、`write_stdin`、`apply_patch`、`view_image` 的脚本，以及带程序化运行时 `cell_id` 的 `wait`，标记为 `script`。终端在同段有带 `command` 或 `nested` 的行时，省略已成功完成且标记为 `script` 的包装调用。旧记录及没有这类行的段仍可查看包装调用。
- `task_complete`（也接受 `turn_complete`）给 `turnEnd`，带 `error` 时给 `apiError`，可用的 `duration_ms` 随提示传出。`turn_aborted` 给 `interrupted`。结束事件里的 `last_agent_message` 不重复显示。`compacted` 给 `compacted`，不重放其中的历史。
- `at` 取自外层 `timestamp`。`meta` 来自 `session_meta.payload` 的 `cwd` 和 `git.branch`，使用下文的格式校验。`model` 取自 `turn_context` 和 `thread_settings_applied`，见下文。

**agy 的记录来源**（1.5.9 实测，S25，ADR-0061）。只读 `transcript_full.jsonl`，不读截断版 `transcript.jsonl` 和字节切片 `chunks/`；位置仍是字节偏移，文件变短或换 inode 照常重订。按行、无状态映射：

| 记录的 `type` | chat 行 |
|---|---|
| `USER_INPUT` | `user`：取 `<USER_REQUEST>` 和 `</USER_REQUEST>` 之间的文字，外面的 `<ADDITIONAL_METADATA>`、`<USER_SETTINGS_CHANGE>` 丢掉。`images` 按顺序数 `media` 数组里 `mime_type`（不分大小写）是 `image/png`、`image/jpeg`、`image/gif`、`image/webp` 的对象，别的类型（agy 也收 BMP、TIFF、SVG）、不是对象或 `uri` 不是字符串的项不算，最多 20（ADR-0063）。文字和图片都没有就跳过。正文以 agy 给工作流代理加的那一句结尾时（同 §6.7），去掉这一句和它前面的空行（ADR-0110） |
| `PLANNER_RESPONSE` | 依次是 `thinking`、`text`、每个 `tool_calls` 一行 `toolUse`；**有正文而没有 `tool_calls`** 时再补一行 `turnEnd`。正文和调用都没有的（模型空回包，后面跟着 `ERROR_MESSAGE` 和重试）不补 |
| `GENERIC` | `toolResult`：文字取 `content`，去掉开头连续的 `Created At: `、`Completed At: ` 行（通常重复成四行）。置错误的情形：`status` 为 `ERROR`、`INVALID`；或剩下的第一行是 `Command exited with code N` 而 N 不为 0。`RUNNING` 表示转成了后台任务，不是进行中。`images` 按 `USER_INPUT` 同样的规则数 `media`（工具读到的图片，如 `read_file` 读的 PNG，ADR-0090 第 7 条）。剩下的文字以 `Workflow "`、`Tool is running as a background task with task id: ` 开头，或者以 `Encountered error in ` 开头、第一行里有 ` execution: workflow execution failed` 时，带 `ref: s<自己的 step_index>`：这是 `run_workflow` 的结果，对上 `agents.workflows` 的 `run`（ADR-0110）。转到后台的命令也会这样带上，`agents` 里没有这个 `run` 时终端不用它 |
| `SYSTEM_MESSAGE` | `content` 是一段固定的说明加 `<SYSTEM_MESSAGE>` 包着的正文；看正文第一行 `[Message] timestamp=… sender=<x> priority=… content=…` 里的 `sender`（只认这一行里 `content=` 之前的那一个，后面是不可信的文字）：以 `/task-<N>` 结尾是 `task` 通知；裸 UUID 是 `task` 通知（子代理的回信，ADR-0110 取代原来的 `wake`），在子代理自己的记录里是 `user`（见下面"agy 子代理的记录"）；`system`、正文以 `[swarm] ` 开头的是 `wake` 通知（swarm 的留言板有了新留言，协调者和成员被叫醒，ADR-0110）；没有这个头时看正文的开头（ADR-0112）：`Reminder: `、`[plan review due] ` 是只写给模型的话，不出行；`[plan review] ` 是 Orchestrator 的执行模型交回规划模型审阅，给 `toPlanner`，`text` 取 `<report>` 那一行之后到最后一个 `</report>` 之前；`Plan mode is off: ` 是规划模型交出计划、执行模型接着做，给 `toExecutor`，`text` 取 `<plan>` 那一行之后到最后一个 `</plan>` 之前；标签找不到时不带 `text`。别的 `system` 或没有这个头是 `info` 通知（比如重启后"后台任务已停"、`[board] …`）。`task` 和 `wake` 开一个没有用户消息的回合，`info`、`toPlanner`、`toExecutor` 不开 |
| `ERROR_MESSAGE` | `apiError` 通知，文字取 `error` 字段，没有就取 `content` 去掉 `Error: ` |
| `CHECKPOINT` | `compacted` 通知 |
| 其余、解析不了的行 | 跳过这一行 |

- `task` 通知的文字是头里 `content=` 之后的第一行（`Task id … finished …`）加结果的第一行，限长；它的工具 id 取 `s<N>`，正是启动这个任务的那次调用（`task-N` 的 N 是那一步结果行的 `step_index`）。另带 `ref: s<N>` 和 `task`（ADR-0110）：那一行以 ` finished with result:`、` failed with result:`、` was canceled with result:` 结尾时，`task.status` 分别是 `completed`、`failed`、`killed`，别的不给；结果是那一行之后到以 `Log: file://` 开头的那一行（或 `</SYSTEM_MESSAGE>`）之前的文字。`completed` 而结果以 `Workflow "` 开头、有一行恰好是 `Output:` 时，`task.result` 只取这一行之后的部分（工作流脚本的输出）；`failed` 时去掉开头的 `Encountered error in tool execution: `；别的照原文。最多 4096 字节，截过标 `resultTruncated`。
- 子代理回信的 `task` 通知（ADR-0110）：`ref` 是发信的子代理（`sender` 的 UUID，对上 `agents.subagents` 的 `id`），`task.result` 是回信的全文（规则同上，最多 4096 字节），不带 `toolId` 和 `task.status`：回信不等于结束，子代理可以接着写。
- **工具调用和结果按步骤下标配对**，记录里没有 call id。一个带 k 个调用的 `PLANNER_RESPONSE` 在 `step_index` 为 p 时，它的第 i 个调用（从 0 数）的结果是 p+1+i 那一步（本机 132 个带调用的步骤全部成立，并行、取消都不破坏它）。所以 `toolUse` 的 id 取 `s<p+1+i>`，`toolResult` 的 id 取 `s<自己的 step_index>`。
- `toolUse` 行的字段：工具名照记录原样；标题取参数里的 `toolSummary`；摘要按工具取（两套名字、两套参数名都认，同时有就取前一个）：

  | 工具 | 归类 | 摘要取自 |
  |---|---|---|
  | `read_file`、`view_file` | 读 | `Path`、`AbsolutePath` |
  | `write_file`、`write_to_file` | 写 | `Path`、`TargetFile`；字节数取 `Content`、`CodeContent` 的长度 |
  | `edit_file`、`replace_file_content`、`multi_replace_file_content` | 改 | `Path`、`TargetFile` |
  | `run_command` | 运行 | `CommandLine` 的第一行 |
  | 其余 | 其他 | 没有 |

  正文是参数逐项列出的通用格式。改文件的增删行数写在**结果行**上，取自结果文字里的 `(+a/-r lines)`，两个数同时给。按工具名归类的表有三处（终端的工具分类、helper 的回合摘要、手机端的回合），三处都加上这些名字，记录里的名字不改写。

- **产物和 agy 自己的文件**（ADR-0090 第 6 条、ADR-0110 §8）。上表"写""改"两类的 `toolUse` 行另有两个可选字段，都只看这一行自己的参数和记录的路径，不读别的文件：
  - `agentDir`：摘要的路径是干净的绝对路径，并且在这份记录所在的 `brain/` 之下（记录路径里 `/brain/` 及之前的部分，任何对话的目录都算）时为 `true`，否则省略。这类文件是 agy 的计划书、草稿和产物，不在工作区：Chat 的变更卡片、`turns.subscribe` 的 `files` 都不算它（ADR-0039 的卡片只说仓库的改动）。
  - `artifact`：这次写、改的是给用户看的产物文档时带，`{"path", "summary", "feedback"}`。`ArtifactMetadata.UserFacing` 显式为 `false` 的、文件名以 `.` 开头或以 `.metadata.json` 结尾的（agy 自己写的旁注文件）都不算；其余满足任一条件就算：参数里的 `ArtifactMetadata` 是对象（`UserFacing` 缺省、`null` 都算；不是对象的当作没有）；或者摘要路径的上一级目录正好是这份记录所属对话的目录（`brain/<id>`）。`path` 是摘要的路径，要是干净的绝对路径、合法 UTF-8、不含控制字符和格式字符（Unicode 的 Cf 类：零宽字符、方向控制符，文件查看器不打开这样的路径）、不含 U+FFFD（记录里的路径没能原样解码）、最长 4096 字节，不合格的整个省略 `artifact`。`summary` 取 `ArtifactMetadata.Summary` 的非空字符串，空白折叠成一个空格、最多 300 个 rune，没有就省略；`feedback` 在 `ArtifactMetadata.RequestFeedback` 为 `true` 时为 `true`，否则省略。结果是不是错误不影响这两个字段，终端自己看配对的结果。

- 行的 `at` 取 `created_at`（秒精度）；回合摘要也按适配器取这个时间。
- 工具结果和用户行的图片见上表和 §6.17（ADR-0063 取代第一版的“恒为 0”，ADR-0090 第 7 条取代“`logs/media/` 下的不取”）；“上一轮”见 §6.18；子 agent 的记录不提供。
- **agy 子代理的记录**（ADR-0110）。子代理、swarm 成员的记录和主对话在同一个 `brain/` 下，`path` 的检查相同。serve 订阅时读首行：是 `SYSTEM_MESSAGE` 的就按子代理的记录映射，`sender` 是裸 UUID 的 `SYSTEM_MESSAGE`（父代理交代的事，和后来给它的话）给 `user` 行，文字同通知的文字，别的同上表；不带 `agents`、`delegations`。工作流代理的记录首行是 `USER_INPUT`，按主对话映射。终端从主对话的 `agents` 里的 `id` 拼出路径（同一个根下的 `brain/<id>/.system_generated/logs/transcript_full.jsonl`），只在用户点开时订阅，是只读的。
- Esc 中断只留下用户消息，没有中断标记；`/rewind` 不删旧行，新的步骤复用旧下标，serve 只给有效的行（见下面的“agy 的回退”）；`/fork` 的记录只有 fork 之后的步骤，之前历史在父会话。Esc 后才结束的后台任务，`task` 通知可能到下一条用户消息才写，排在消息前面，成为只有通知的回合。桌面、手机和 helper 都按 `user`、`task`、`wake` 三种开头划分回合。

**agy 的回退**（ADR-0106，S33 和本机记录实测）。`/rewind` 之后 agy 不删记录里的旧行，回退后的第一条新消息复用被回退那条用户消息原来的 `step_index`，后面的步骤接着往后编（实测 `…, 6, 7, 6, 7`）。serve 据此只把**有效的行**当作这段对话：

- 一行顶层的 `step_index` 是非负整数时是它的步骤号；没有、格式不对或超过 16 MiB 的行没有步骤号，总是有效，也不引起回退。
- 按文件顺序看：`type` 为 `USER_INPUT`、步骤号不大于此前有效行里最大的步骤号的一行是一次回退：此前有效行里步骤号不小于它的都变成无效，它自己有效。别的类型的行步骤号变小不算回退：本机较早的记录里有 `PLANNER_RESPONSE` 晚于它自己的一个结果行写入的情形（步骤号 `5, 4, 6`），不是回退。
- 订阅开始时（给不给 `after` 都一样）serve 从文件开头读一遍，只取每行的步骤号和 `type`，建出有效行的表，之后随追加的行更新。给了 `after` 续订时，表建到 `after` 为止，之后的行照下一条在读到时处理。
- `reset`、追加的行、`meta`、`model`、`context` 只从有效行算；`chat.history`（往前和用 `after` 往后）跳过无效行，规则和上限不变，无效行的字节也计入扫描量；`chat.search` 只匹配有效行；`chat.image` 的 `offset` 是无效行时回 `not_found`。
- 订阅中读到一次回退时，这一批里还没发出的行不再单独发，改发一条带 `file` 的 `reset`：`end` 是回退那一行的末尾，往回取有效行，规则同订阅时的 `reset`（`meta`、`model`、`context` 重新算）；`agents`、`delegations`、`queue` 带这个订阅当前的值（同第一次 `reset`：没有时省略，`queue` 空的也带）。之后照常追加。
- `turns.subscribe`（§6.22）的回合摘要同样只从有效行算：第一次读一份记录时先从文件开头建表（只取步骤号和 `type`），往回读的那段跳过无效行，无效行的字节也计入 4 MiB；之后随追加的行更新表，读到一次回退时，这份记录的摘要按新的表重新读（同第一次，从末尾往回），被回退的回合和它的文件、增删行数、步数都不再出现。
- `chat.turnChanges`、`chat.turnFile` 不看订阅，照样读给出的行；`sessions.search` 按整个文件搜。

**配对。** 调用和结果可能隔很远，往前翻历史时还可能先拿到结果。serve 逐行解析、不做配对，由终端按 `toolId` 合并。

**pi（ADR-0072）。** transcript 订阅的可选 `session` 给 pi、Codex 和 Claude（Codex 只用来读待发队列和回顾，Claude 只用来读输入框里的提示词推荐，见下面 `chat.rows` 的 `queue`、`suggestion`、`recap`，ADR-0098、0119），用于 `=<session>:` 当前窗格，按 `chat.ready` 的会话名规则检查。适配器沿 JSONL 条目的 `id`、`parentId` 取当前分支。带 `session` 时，serve 向该窗格的 pi 扩展确认记录路径和活动叶节点。扩展不可用时，已有的订阅保留上次确认的分支，无已知分支时用文件最后写入的叶节点。切到另一分支时，以 `reset` 替换现有行；历史分页随订阅显示同一分支。此类记录断线重订时重新建立分支，从最新一页重读。持久会话在第一条消息之前已有预定的记录路径，照常等文件出现。

**参数。**

- `subscriptionId` 由终端生成，匹配 `^cs_[0-9A-Za-z_-]{1,64}$`。这个 serve 上已有同名的活订阅时回 `invalid_params`。
- `agent` 必须支持 Chat（`proto.Agents` 的 `Chat`），否则回 `unsupported`。
- `path` 通常来自 hook，按不可信处理。不是干净的绝对路径回 `invalid_params`。还要符合这个 agent 的记录目录布局（Claude 是 `<配置目录>/projects/<目录>/<文件>.jsonl`）；打开时不跟随最后一段的符号链接、不在 FIFO 上阻塞，必须是当前用户拥有的常规文件。不满足时回 `not_found`，错误信息不带路径。文件还不存在（它或它上面的目录没有）不算不满足：Claude 第一条消息之后才建记录文件，`SessionStart` 的 hook 在那之前就报了路径。这时订阅照样成功，见下面的 `chat.rows`。配置目录本身也可能是 hook 报来的，这条检查能拦住的是 `~/.ssh/id_rsa` 这类不是记录的文件；解析结果只给终端，不回到 agent。
- **Claude 子代理的记录**（ADR-0044）。`path` 还可以是主对话旁边一个原生子代理自己的记录：`<配置目录>/projects/<目录>/<会话>/subagents/agent-<id>.jsonl`（直接分派的），或 `<配置目录>/projects/<目录>/<会话>/subagents/workflows/<run>/agent-<id>.jsonl`（工作流里的）；`<id>`、`<run>` 的格式同下面"Claude 的 `agents` 来源"，其余检查（干净的绝对路径、不跟随符号链接、当前用户拥有的常规文件）不变。终端从主对话的 `path` 和 `agents` 里的 id 拼出它，只在用户点开一个代理时订阅，是只读的。这种订阅和主对话的不同：
  - 行只取 `isSidechain` 为真的记录（主对话正相反），映射规则相同。
  - 工作流代理开头由 harness 包的两条用户消息不照原样给：文字以 `[Workflow harness — user request]` 开头的整条不要（它转述的是主对话里用户的话）；以 `[Workflow harness — computed task]` 开头的只留第一行之后的正文，每行去掉开头的两个空格，去掉之后是空的也不要。
  - 不带 `agents`、`model`、`context`；`meta` 照常。
  - `chat.history`、`chat.image` 照常。`chat.turnChanges`、`chat.turnFile` 的 `record` 不接受这种路径，回 `not_found`。`chat.send`、`chat.interrupt` 按会话的窗格发，和订阅无关；终端在这种视图里不提供输入框。
- Codex 的活跃记录目录布局是 `<配置目录>/sessions/YYYY/MM/DD/rollout-<记录名>.jsonl`，日期段是 4、2、2 位十进制数字。
- `after` 和 `file` 要么都给要么都不给。`after` ≥ 0。`maxRows` 省略或为 0 时取默认值 200，其它值要在 1–1000 之间，只限制 `reset` 那一条和 `chat.history`。

**`chat.rows`。**

- 没有给 `after`：先发一条带 `reset` 和 `file` 的事件，带文件末尾的行，空文件也发。
- 文件还不存在：给没给 `after` 都先发一条不带 `file` 的 `reset`，`start`、`end` 为 0，`rows` 为空（不带 `file` 的 `reset` 只能是这样）。之后每 250 ms 看一次，文件出现后按 `path` 的规则打开，发一条带 `file` 的 `reset`，从这里往下照常；打开时不满足规则就发 `ended`。一直不出现就一直等，直到 `chat.unsubscribe`。终端不从不带 `file` 的 `reset` 续：下次订阅不给 `after`。
- 给了 `after`：文件还是 `file` 那一个、`after` 不超过文件大小且正好是行首时，直接从 `after` 续，不发 `reset`，有新内容才发事件。否则当作没给，发 `reset`。
- `file` 是文件的身份（设备号和 inode），对终端不透明，只用来原样传回。
- 只处理以 `\n` 结尾的完整行。没写完的行留到下次，`end` 不越过它。不产生行的记录也计入位置；没有改变 `meta`、`model` 或 `context` 时不单独发事件，所以重连时可能重新扫描一小段。
- 可选的 `meta` 是到 `end` 为止最后一条带会话信息的记录给出的值。Claude 跳过 `isSidechain` 为真的记录，取顶层 `cwd` 和 `gitBranch`。agy 的记录不带会话信息，由 serve 自己查（见下面的“agy 的 `meta`”）。`cwd` 必须是干净的绝对路径（`path.IsAbs(p)` 且 `path.Clean(p) == p`）、合法 UTF-8，不含 NUL 和控制字符，最长 4096 字节；不合法的记录当作不带会话信息。
- `meta.branch` 原样取记录中的分支，Claude 在分离头指针时写 `HEAD`。没有该字段或为空字符串时省略。含控制字符、不是合法 UTF-8 或超过 256 字节时，整条记录当作不带会话信息。`cwd` 和 `branch` 总是来自同一条记录。
- 带 `file` 的 `reset` 取本次向后扫描范围里最新的 `meta`，范围里没有则省略，表示不知道。之后只在和这个订阅上一次发出的值不同时带 `meta`，省略表示没变；只改变 `meta` 的记录也可以发 `rows` 为空、`start < end` 的事件，`start` 仍等于上一条事件的 `end`。
- **agy 的 `meta`**（ADR-0090 第 4 条，ADR-0106）：只给主对话记录的订阅，不来自记录行。
  - `cwd`：订阅带 `session`、这个会话当前窗格的前台 agent 是 agy、并且按 §6.5 读出的记录等于订阅的 `path` 时，取这个 agy 进程的工作目录（`/proc/<pid>/cwd`）；否则取 agy 自己的索引里这段对话的工作区，读法同 §6.7 `sessions.list` 的 agy 一条；都没有就不给 `meta`。
  - `branch`：从 `cwd` 往上找 `.git`，规则同 `path.resolve` 找仓库根（`.git` 是目录时要有 `HEAD`，不是目录的都算）。`.git` 是目录时读它下面的 `HEAD`；是文件时内容要是一行 `gitdir: <路径>`（相对路径相对 `.git` 所在的目录），读那个目录下的 `HEAD`。`HEAD` 是 `ref: refs/heads/<名字>` 时取 `<名字>`，是 40 或 64 个十六进制字符（分离头指针）时取 `HEAD`，同 Claude；别的省略。`.git` 文件和 `HEAD` 各读最多 4 KiB，必须是常规文件，读不了就省略 `branch`。不运行 git。
  - 格式校验同上，不合格就不给。带 `file` 的 `reset` 时查一次；之后 serve 最多每 2 秒再查一次（按工作目录和 `HEAD` 文件的身份、大小、修改时间缓存），和上一次发出的不同时照上面的规则发。工作目录和分支不进日志。
- 不带 `file` 的 `reset`、`ended` 事件和 `chat.history` 结果不带 `meta`。会话信息和其他字段一样是不可信文本，终端显示前要清洗；这是新增可选字段，不升协议版本。
- 可选的 `model` 是记录到 `end` 为止说的 agent 的模型设置。六个字段各自取到 `end` 为止最后一条给出它的记录，没有记录给出的字段省略；跳过 `isSidechain` 为真的记录：
  - `id`：模型 id；`name`：显示名。
  - `effort`：思考强度。Claude 支持 `low`、`medium`、`high`、`xhigh`、`max`、`auto`；Codex 支持 `none`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`、`ultra`、`persistent`。
  - `ultracode`：Claude 的布尔开关，开着为 `true`；`false` 是明确关着，省略是不知道。Codex 省略这个字段。
  - `speed`：速度（ADR-0103）。Claude 是 `fast`、`standard`（快速开关）；Codex 是 `standard`、`priority`、`ultrafast`（服务等级，同 §6.16 目录的 `tiers`）。省略是不知道。
  - `window`：上下文窗口的大小，单位 token（ADR-0038）。Claude、agy 的记录不给，只来自状态栏（§5.5 `agent.model`），Phroura 插件报的那个（§5.5 `agent.context`）只给圆环用、不进模型设置；Codex 见下面的来源，是 Codex 自己的可用窗口（模型窗口的 95%）。
  - `window` 是一个模型的：它属于写下它时生效的模型。按记录的先后，给出另一个 `id`（和之前的 `id` 不同，之前没有 `id` 不算）而同一条记录没给 `window` 时，之前的 `window` 作废，直到下一条给出它的记录。Codex 在回合开始时先写 `task_started`（带窗口）、再写这个回合的 `turn_context`（带 `id`），所以回合开始就换了模型时，这个回合的窗口要等到第一条 `token_count`；回合之间用 `/model` 换的，等到下一回合的 `task_started`。向后扫描的 `reset` 按同样的先后判断，得出的值和从扫描范围的开头向前读到 `end` 相同。
- 可选的 `agents` 是这个对话里 agent 自己分派的子代理、工作流和 swarm 现在的样子（ADR-0044、0110），只有读得出它们的 agent 才带，现在是 Claude 和 agy。它不来自记录行，来自记录旁边的文件，所以和 `start`、`end` 无关：
  - `subagents`：直接分派的子代理，按开始的先后排。`id`；`toolId` 是分派它的那次工具调用，终端用来对上 `toolUse` 行；嵌套的带 `parent`（父代理的 `id`），它的 `toolId` 在父代理的记录里；Code Mode 的代码分派的另带 `scriptToolId`，是外层 `REPL` 调用的 `toolId`：代码里的调用要到结束才写进记录（见上面的 Code Mode），在那之前终端只对得上它，记录里有外层调用时一直放在那里（ADR-0052）；`type` 是代理的类型，`label` 是分派时写的描述，`model` 是分派时指定的模型，没有的省略；`state` 见下；`startedAt`、`endedAt` 是它开始和结束的时刻（ADR-0067），`endedAt` 只在 `done`、`failed`、`stopped` 时有，读不到时省略。
  - `workflows`：工作流，按开始的先后排。`run` 是它的 id，对上 `toolResult` 行的 `ref`；`name`；`state`；`phases` 是阶段的标题，运行中只有已经有代理开始的阶段，结束后是完整的；`agents` 是已经开始的代理，按开始的先后排，各有 `id`、`label`、`phase`（`phases` 里的一个，没有的省略）、`model`、`state`。结束后另有 `summary`、`tokens`、`toolCalls`、`durationMs`，失败和被停的有 `error`（错误的第一行）。`startedAt`、`endedAt` 同子代理（ADR-0067），`endedAt` 只在工作流本身是 `done`、`failed`、`stopped` 时有。`file` 是汇总文件（见下面的 `workflows/<run>.json`）的绝对路径，读到这个文件时才带（ADR-0046）：serve 自己拼出的路径，不取自记录里的文字；终端只拿它给结果卡的"完整结果"打开文件查看器。新增可选字段，不升协议版本。
  - `swarms`（ADR-0110，现在只有 agy）：这个对话当协调者的 swarm，至多一项。`id` 是 swarm 的 id；`toolId` 是第一次加成员的那次调用；`title`；`goal` 是一句话的目标；`state`；`posts` 是留言板上的条数（第一次没解析的部分按行数算，见 §6.38 的"读法"）；`last` 是最新一条留言 `{"seq", "agent", "time", "text"}`，`text` 只取第一行；`members` 是成员，按加入的先后排，各有 `name`、`id`（成员自己的对话，打开它的记录用）、`role`（`worker`、`monitor`、`narrator`……照 agent 自己的写法）、`model`、`state`。`startedAt`、`endedAt` 同工作流，`endedAt` 只在 `done` 时有。swarm 的成员同时是协调者的子代理，它们只列在 `members` 里，不再出现在 `subagents` 里。
  - `state` 是 `running`、`done`（结束了，不表示任务做成了）、`failed`（因错误结束）、`stopped`（用户或 agent 停掉的）、`interrupted`（文件没说结束，而这个对话已经没有活着的 agent 进程，或者 agy 的进程是后来重开的），`idle`（只用在 swarm 和它的成员上：没结束，停下来等留言，ADR-0110）。工作流自己的 `failed` 是脚本出错；一个代理 `failed` 不等于工作流 `failed`。
  - 上限：`subagents` 200 项、`workflows` 20 项、每个工作流的 `agents` 200 项、`phases` 50 项、`swarms` 1 项、每个 swarm 的 `members` 200 项，超出的丢最早开始的；swarm 的 `title`、成员的 `role`、`model` 最长 128 字节，成员的 `name` 和 `last.agent` 最长 64 字节，`goal` 最长 1024 字节，`last.text` 最长 256 字节，同样是合法 UTF-8、不含 NUL 和控制字符，超长的截断；`posts` 是非负整数，`last.seq` 是正整数，`last.time` 同 `startedAt`；成员的 `name`、`id` 或 `state` 不合格时丢掉这个成员，`last` 的 `seq` 或 `agent` 不合格时省略 `last`，`time` 不合格时只省略 `time`；`id`、`run`、`parent` 匹配 `^[0-9A-Za-z_-]{1,64}$`；`toolId`、`scriptToolId` 最长 128 字节，`type`、`model`、`name`、`phases` 的每一项最长 128 字节，`label` 最长 256 字节，`summary`、`error` 最长 1024 字节，都是合法 UTF-8、不含 NUL 和控制字符，超长的在 rune 边界截断；`tokens`、`toolCalls`、`durationMs` 是非负整数；`startedAt`、`endedAt` 是 UTC 的 RFC 3339 时刻，写成 `Z` 结尾、精确到秒（`2026-11-17T05:58:02Z`），`endedAt` 不早于 `startedAt`，不合格的省略。`file` 必须是干净的绝对路径、最长 4096 字节、合法 UTF-8、不含控制字符，不合格时省略，不截断。一项的 `id`、`run` 或 `state` 不合格时丢掉这一项，别的字段不合格时省略那个字段。
  - 总大小：整个 `agents` 编码后最多 512 KiB。超出时服务器先去掉已结束（不是 `running`、`idle`）的工作流的 `agents` 列表；还放不下，就在三个列表里按 `startedAt` 从最早开始的整项去掉（没有 `startedAt` 的算最早），`running`、`idle` 的最后才去，直到放得下。一帧 `chat.rows` 连同行编码后超过 960 KiB 时，`agents`、`delegations` 不放进这一帧，紧接着用一条 `rows` 为空的事件发（`start`、`end` 都是这一帧的 `end`）。带 `file` 的 `reset` 也一样（ADR-0129）：reset 里省略它们，表示"没有"，紧接着的那一条和它不同，所以带上当前的值。两样的上限（512 KiB、256 KiB）保证单独的那一条放得下。
  - 发送：serve 最多每秒看一次。带 `file` 的 `reset` 带当前的值，一项都没有时省略。之后只在和这个订阅上一次发出的值不同时带，带的是完整的当前值，终端整个替换；省略表示没变。没有新的记录行时单独发一条 `rows` 为空、`start` 等于 `end`（都等于上一条的 `end`）的事件。给了 `after` 续订时 serve 不知道终端有什么：第一次读到的值总发一次，一项都没有时发各列表都空的值，好让终端换掉断线前留下的（ADR-0129 复核时发现：只发非空的，断线期间清空的值在终端上一直留着）。不带 `file` 的 `reset`、`ended` 事件和 `chat.history` 结果不带 `agents`。
  - 读这些文件出错（没有目录、格式变了、超过大小）不影响行：读不懂的那一项丢掉，全读不懂就不带 `agents`。和其他字段一样是不可信文本；这是新增可选字段，不升协议版本。

```jsonc
// 开始和结束的时刻（ADR-0067）：结束的才有 endedAt
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"subagents": [{"id": "a0d2e7c27f780bee3", "toolId": "toolu_05", "type": "Explore", "label": "Find the callers", "model": "haiku", "state": "done", "startedAt": "2026-11-17T05:58:02Z", "endedAt": "2026-11-17T06:01:10Z"}], "workflows": [{"run": "wf_912a8f4d-604", "name": "review-chat-polish", "state": "running", "phases": ["Review"], "agents": [{"id": "a373c7db0ab1faf60", "label": "review:state-layout", "phase": "Review", "model": "sonnet", "state": "running"}], "startedAt": "2026-11-17T06:02:40Z"}]}}}
// agy 的 swarm（ADR-0110）：成员不在 subagents 里
{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"swarms": [{"id": "72cc4f01-c09a-4000-a02a-3f6e97ecec25", "toolId": "s5", "title": "Document add.py and mul.py", "goal": "Write one-sentence descriptions for src/add.py and src/mul.py.", "state": "done", "posts": 6, "last": {"seq": 6, "agent": "coordinator", "time": "2026-11-24T13:09:42Z", "text": "[done] Both docs/add.md and docs/mul.md are written and verified."}, "members": [{"name": "adddoc", "id": "d767f10e-a7d0-4de3-88f5-0a691ba39082", "role": "worker", "model": "gemini-4-carbon-medium", "state": "stopped"}, {"name": "monitor", "id": "1f52a0e7-60d4-47c8-859a-cb52accd0906", "role": "worker", "model": "gemini-4-carbon-medium", "state": "idle"}], "startedAt": "2026-11-24T13:07:31Z", "endedAt": "2026-11-24T13:09:42Z"}]}}}
```

- **Claude 的 `agents` 来源**（2.1.322，spike S21 实测；都是没有文档的格式，升级后要回归）。记录是 `<配置目录>/projects/<目录>/<会话>.jsonl` 时，旁边的 `<会话>/` 目录里：
  - `subagents/agent-<id>.meta.json`（每个不超过 64 KiB）是一个直接分派的子代理：`agentType`、`description`、`toolUseId`、`parentAgentId`、`model` 分别给 `type`、`label`、`toolId`、`parent`、`model`，`enclosingToolUseId`（2.1.325 的 Code Mode）给 `scriptToolId`。有布尔值为真的 `stoppedByUser` 是 `stopped`；有为真的 `finished` 时，同名的 `agent-<id>.jsonl` 最后一条 `assistant` 记录（只看结尾 64 KiB）的 `isApiErrorMessage` 为真时是 `failed`，否则是 `done`；两个都没有是 `running`。`finished` 会消失再出现（嵌套的内层结束后外层被唤醒再跑一轮），每次都按当前内容判断。开始的先后取同名 `.jsonl` 第一行的 `timestamp`，没有就用 `meta.json` 的修改时间；这个时间读到一次就记着，代理还在跑时它的记录不再打开。它也是 `startedAt`。`endedAt` 取同名 `.jsonl` 结尾 64 KiB 里最后一条带 `timestamp` 的记录（判断 `failed` 时本来就读这一段），没有就用 `meta.json` 的修改时间，只在算出来是 `done`、`failed`、`stopped` 时给；`finished` 消失、代理又跑起来时就没有了。
  - `subagents/workflows/<run>/journal.jsonl` 是一个工作流，只追加；它的 `result` 行带着代理的整段结果（实测一行几十 KiB，8 个代理的 journal 470 KiB），所以不设总长上限，按增量读：每次只读上次之后新写的部分，一次最多 16 MiB，剩下的下一次接着读；没写完的最后一行等写完再算；超过 4 MiB 的一行跳过；文件变短或换了一个就从头读。`started` 行（`agentId`、`label`、`phase`）是一个开始了的代理，之后同一个 `agentId` 的 `result` 行是 `done`，`failed` 行是 `failed`，都没有是 `running`。代理的 `model` 取同目录 `agent-<id>.meta.json` 的 `model`。`name` 取 `workflows/scripts/` 下以 `-<run>.js` 结尾的文件名去掉这个后缀，没有这个文件就省略。`startedAt` 是工作流排序用的时间：它的代理里最早的那条记录第一行的 `timestamp`，一个都读不到时是第一次读到 journal 时它的修改时间。
  - `workflows/<run>.json`（不超过 16 MiB，更大的当作没有；它带着所有代理的结果和日志，实测 8 个代理 500 KiB，用到的只有下面几个字段）在工作流结束时才出现。有它时：`status` 的 `completed`、`failed`、`killed` 给 `done`、`failed`、`stopped`，别的值当作没有这个文件；这时还是 `running` 的代理改成 `stopped`；`phases[].title` 给 `phases`，后面接上 journal 里出现过而它没有的阶段；`workflowName`（空着时保留脚本文件名给的）、`summary`、`totalTokens`、`totalToolCalls`、`durationMs` 给 `name`、`summary`、`tokens`、`toolCalls`、`durationMs`，`error` 的第一行给 `error`，这个文件的修改时间给 `endedAt`。
  - `interrupted`：上面算出来是 `running`，而 `<配置目录>/sessions/` 下没有一个文件的 `sessionId` 是这个对话、并且按 §6.5 的规则（`pid`、`procStart` 对得上活着的进程）算数。`/clear` 之后进程的 `sessionId` 换了，旧对话里没结束的代理也算这一种。
  - 目录项按固定的格式认：`agent-` 加 1–64 个 `[0-9a-z]`，`<run>` 是 `wf_` 加 1–60 个 `[0-9a-z-]`。别的名字（包括写到一半的 `.meta.json.tmp.*`）跳过。打开每个文件都不跟随符号链接，必须是当前用户拥有的常规文件。
- **agy 的 `agents` 来源**（1.5.16，S38，ADR-0110；都是没有文档的格式，升级后要回归）。只给主对话（首行是 `USER_INPUT`），`<sys>` 指它的 `brain/<id>/.system_generated/`。打开每个文件都不跟随符号链接，必须是当前用户拥有的常规文件；目录里名字不对的项跳过。
  - **父记录的索引**。serve 按增量读这个对话的记录（规则同 Claude 的 journal：只读新写的部分，一次最多 16 MiB，没写完的最后一行等写完，文件变短或换了 inode 从头读），只看有效行（同下面"agy 的回退"），记下四样：`invoke_subagent` 的结果行里出现的 `"conversationId": "<UUID>"`（每个 UUID 记第一次的 `step_index`）；`run_workflow` 的调用和它的结果行；`sender=<本对话 id>/task-<N>` 的通知；`action` 为 `add` 的 `swarm` 调用的结果行（正文是 JSON，取 `conversation_id`）。调用和结果按 §6.13 的步骤下标配对（第 p 步的第 i 个调用，结果在 p+1+i 步）。
  - **持有对话的进程**：一个 agy 进程（按 §5.2 认），它的 `/proc/<pid>/fd` 里有链接指向 `<根>/antigravity-cli/presence/<id>.lock`（§6.5 的反向）。它的启动时刻是 `/proc/<pid>/stat` 的 starttime 加 `/proc/stat` 的 `btime`，到秒。没有这样的进程就是"没有进程"；扫描超时时沿用这个订阅上一次的结果。一行"在进程启动之后写过"，指它的 `created_at` 不早于启动时刻所在的那一秒；文件同理，用修改时间。
  - **子代理**：`<sys>/subagents/<UUID>.json`（不超过 64 KiB）一个一项，`conversationId` 要和文件名相同，作 `id`；`subagentDescriptor.typeName`、`role` 给 `type`、`label`。`toolId` 是父记录索引里这个 UUID 的 `s<step_index>`；索引里没有时取子代理收到的第一条消息（`brain/<UUID>/.system_generated/messages/` 下 `timestamp` 最早的 `.json`，不超过 64 KiB）的 `sourceMetadata.tool.stepIndex`，它的 `conversationId` 要等于父对话；都没有就不带。不用 `spawnStepIndex`：同一批派出的几个子代理它相同。`model` 取子记录结尾 64 KiB 里最后一个带 `model` 的 `PLANNER_RESPONSE`。`startedAt`、`endedAt` 取子记录首尾行的 `created_at`。嵌套的：子对话自己的 `<sys>/subagents/` 照样读，带 `parent`（分派它的子代理的 `id`），`toolId` 在那个子代理的记录里，最多往下四层。目录被 `/rewind` 删掉一项，这一项就没了，不等记录裁剪。
  - **子代理的状态**，按顺序取第一条成立的：json 的 `state` 是 `SUBAGENT_STATE_KILLED`，`stopped`；子记录最后一步是 `ERROR_MESSAGE`，`failed`；最后一步是不带 `tool_calls` 的 `PLANNER_RESPONSE`，`done`；持有最外层父对话的进程在、子记录最后一行在它启动之后写过，`running`；其余 `interrupted`。被 `send_message` 或留言叫醒的子代理在原记录里接着写，按新行重新判断。状态栏的 `subagents` 不用：被停的、被打断的它也报 `completed`。
  - **工作流**：父记录索引里每个有结果行的 `run_workflow` 一项，按调用的先后排。`run` 是结果行的 `s<step_index>`（N），`name` 取参数 `Description`，`startedAt` 取结果行的 `created_at`。结果行：
    - `DONE`、文字以 `Workflow "` 开头：同步跑完，`done`；日志就在文字里（`Logs:` 到 `Output:` 之间），`endedAt` 同 `startedAt`。
    - `ERROR`：同步失败，`failed`，`error` 取文字第一行去掉 `Encountered error in step execution: `。
    - `RUNNING`、文字以 `Tool is running as a background task with task id: <本对话 id>/task-<M>` 开头：转到后台。日志读 `<sys>/tasks/task-<M>.log`：每次大小、修改时间或 inode 变了就**整份重读**（agy 运行中整份重写它），不超过 4 MiB，超过当作读不到。结束看父记录里 `task-<M>` 的通知（`task.status`，见上面的 `task` 通知）：`completed` 是 `done`；`failed` 是 `failed`，`error` 取结果的第一行，结果里有 `the agent's trajectory was not found` 时改为 `interrupted`（退出 agy 时在跑的工作流，续上后随下一条用户消息补写这条通知）；`killed` 是 `stopped`。`endedAt` 取通知头里的 `timestamp=`。还没有通知：持有对话的进程在、日志在它启动之后写过是 `running`，否则 `interrupted`。
    - 别的：不是工作流，跳过。`<sys>/tasks/` 里不对应任何 `run_workflow` 的 `task-*.log` 是后台命令的日志，不读。
  - **工作流的日志行**：`- [phase] <名>` 是一个阶段，进 `phases`；匹配 `^- \[agent:([^\]]{1,128})\] (.+?): (running|done|error)(?:, turn [0-9]+)?(?: \(([0-9a-f-]{36})\))?(?:: .*)?$` 的是一个代理，第二组是 `label`，第四组是 `id`，`phase` 是它前面最近的一条阶段行；`running` 是 `running`，`done` 是 `done`，`error` 是 `failed`。还没有 `id` 的代理行（刚开始的一瞬间）不列。工作流 `stopped` 时，日志里写着 `the agent ended without calling finish` 的代理和还在 `running` 的改成 `stopped`；`interrupted` 时，写着 `the agent's trajectory was not found` 的和还在 `running` 的改成 `interrupted`。别的行是脚本自己打印的，不用。代理的 `model` 取它记录（`brain/<id>/…/transcript_full.jsonl`）结尾 64 KiB 里最后一个带 `model` 的 `PLANNER_RESPONSE`，读不到省略。`file` 是 `<sys>/steps/<N>/output.txt`，有这个文件时带。没有 `summary`、`tokens`、`toolCalls`、`durationMs`。
  - **swarm**：`<sys>/swarm/swarm.json`（不超过 64 KiB）的 `backend` 是 `local` 时这个对话有一个 swarm，`id` 取它的 `swarm_id`（要合格），`startedAt` 取它的 `created_at`；别的 backend 不带。`members.json`（不超过 1 MiB）给 `title` 和成员，`plan.json`（不超过 1 MiB）给 `goal`（`goal.line`），`title` 为空时用 `goal.title`。`board.jsonl` 按增量读（同 §6.38），每行 `{"seq", "agent", "text", "time", "kind"?}`，给 `posts` 和 `last`；`time` 是 agy 所在机器的本地时间、不带时区（`2026-11-24 13:07:36`），按 serve 的本地时区换成 UTC。`toolId` 是父记录索引里第一个 `swarm` `add` 的结果行。
    - **成员**：`members` 里 `role` 不是 `coordinator` 的项，`name` 是键，`id` 取 `conversation_id`，`model` 取 `applied_model`，没有就 `model`。按父记录索引里 `add` 的先后排，对不上的按名字排在后面。成员的状态（同 agy 自己的 `board.StateOf`）：`killed` 为真、`phase` 是 `KILLED`，或者协调者 `subagents/` 里它的 json 是 `KILLED`，是 `stopped`；成员记录最后一步是 `ERROR_MESSAGE`，`failed`；最近一轮停下了，`idle`：最后一步是不带 `tool_calls` 的 `PLANNER_RESPONSE`，或者最后一个带调用的 `PLANNER_RESPONSE` 里有 `swarm_wait`、它之后各个调用的结果都写了、`swarm_wait` 的结果行是 `DONE`；否则按子代理的进程规则得 `running` 或 `interrupted`。成员按 `conversation_id` 从 `subagents` 里去掉。
    - **swarm 的状态**，按顺序取第一条成立的：留言板最后一条的 `agent` 是 `coordinator`、`text` 以 `[done]` 开头，`done`，`endedAt` 是它的 `time`；持有协调者对话的进程不在，或者它启动之后协调者的记录、成员的记录、`members.json` 和 `board.jsonl` 都没再写过，`interrupted`；有成员是 `running`，或协调者自己最近一轮没停下（判法同成员的 `idle`），`running`；其余 `idle`。
- 可选的 `delegations` 是这个对话发起或取回的委派轮次（ADR-0045，§6.12、§7.8），只给订阅的是主对话、并且适配器认得出记录的对话标识（§6.12 的 caller，现在是 Claude 和 agy）时带。和 `agents` 一样不来自记录行，和 `start`、`end` 无关：
  - 是一个对象，`rounds` 是轮次的数组，按 `meta.json` 的 `created` 排，最多 20 轮，超出的丢最早的。选进来的是轮次目录里回执的 `caller.conversation` 或 `announced` 的 `conversation` 等于这个对话的标识的轮次，`round` ≥ 1 的才算。
  - 每轮：`id`（`sp_…`）、`name`、`round`，`kind`、`preset`、`model`、`effort`、`mode`、`session`（子会话名）、`cwd`、`writes`、`checks` 取自 `meta.json`；`task` 是回执里 `caller.task`、并且 `caller.conversation` 是这个对话时才带（发起这一轮的那次命令的后台任务，对上 `toolResult` 的 `ref`）；`reported` 同样取自 `announced`（第一个报告它的命令，对上 `task` 提示的 `ref`）。`calledAt` 是回执里 `caller.at`，条件同 `task`，解析不了的省略，换成 UTC 写（ADR-0052）：没有一行 `toolResult` 的 `ref` 是 `task` 时，终端把这一轮放在记录里时间不晚于它的最后一次 `toolUse` 处。
  - `brief` 是 `brief.md` 开头的至多 4096 字节，在行尾截断（一行就超过时在 rune 边界）；`briefBytes` 是文件的字节数，大于 `brief` 时 `briefPath` 是这个文件的绝对路径，给文件查看器打开。没有 `brief.md` 时三个都省略。
  - `verdict` 是 §7.8 的结论，按 CLI 同样的规则从这一轮的第一个回合和 `checks.json` 算（`working`、`needs_user` 也在内）。声明 `done`、有 `checks`、还没有 `checks.json` 时算出来是 `claimed`，终端据 `checks` 和 `checkResults` 显示"等待验收"或"正在验收"。`checking` 是这一轮已经结束、有 `checks`、没有 `checks.json`、并且有等待进程持有它的租约（§7.8）；`unread` 同快照里的（§6.5）。
  - `startedAt`、`settledAt`、`seconds` 同信封的 `facts`；`claim` 是 `{status, summary}`，从回复解析，回复本身不带；`checkResults` 是 `checks.json` 的结果，每条的 `tail` 只留末尾至多 2048 字节，从整行开始。
  - 有 `result.json` 时另带：`changes` 是 `{files, more, outside, commits, rewritten, shared, partial, dirtyAtStart}`，`files` 是信封 `facts.git.changed` 的前 50 项（`path`、`status`、`added`、`deleted`，同信封），`outsideWrites` 里的排在最前，接着是 `othersWrites` 里的，其余照原来的顺序；`more` 是没列出的个数；`outside` 是 `outsideWrites` 的前 50 项，顺序同 `files`；`dirtyAtStart` 是开始时已经脏的文件的个数。`changes` 另有几个可选字段（ADR-0077），都按 `result.json` 和 `base.json` 算：`outsideMore` 是 `outsideWrites` 没列进 `outside` 的个数；`othersWrites`、`othersMore` 同 `outside`、`outsideMore`，取自信封的 `othersWrites`；`sharedWith` 是信封的 `sharedWith`，最多 20 个；所以 `files` 里每个越界的、落在别的委派范围里的文件都在相应的列表里。`added`、`deleted` 是 `changed` 全部文件（不只列出的）的增删行数之和，只算知道行数的文件，一个都不知道时省略；终端两个都有才显示合计。`root` 是 `base.json` 的 `root`，即这些路径相对的工作树的根，终端打开文件时拿它拼路径，没有时退回 `cwd`。为 0 和空的省略。其余：`gitError` 同信封；`presetChanged` 同信封，空的省略；`userTurns` 同信封。
  - `replyPath` 是这一轮第一个回合的回复所在文件（`replies/<e>.md` 或 `result.md`）的绝对路径，有回复时才带，给文件查看器打开。
  - 复核（ADR-0129，§7.8"复核"）：复核的轮次另带 `reviews`，是 `review.json` 里这一轮审的和携带的块名，按名单的顺序；报告过（有 `result.json`）之后另带 `review`，取自 `result.json` 里信封的 `review`，只留 `{"verdict", "blocks": [{"name", "verdict", "findings": <条数>}], "cross": <条数>, "integration": {"applied", "error"}, "gates": [{"name", "ok"}]}`，发现的文字不带。块的轮次另带 `reviewedBy`（复核名）：它的 `announced` 是复核替它建的，或者有待启动的登记把它列为登记轮。块名和复核名同委派名的规则，`verdict` 是合成结论里的值，不合格的字段省略。都是新增可选字段，不升协议版本，手机忽略。
  - 上限：`name` 同委派名；`kind`、`preset`、`model`、`effort`、`mode`、`session` 最长 128 字节；路径（`cwd`、`briefPath`、`replyPath`、`changes.root`）是干净的绝对路径、最长 4096 字节；`changes.sharedWith` 的每项同委派名，不合格的丢掉；`files`、`outside`、`othersWrites` 的路径相对工作树的根，不以 `/` 开头、没有 `..` 这一级，不合格的丢掉并分别计入 `more`、`outsideMore`、`othersMore`；各轮的这三个列表编码后合起来最多 96 KiB（每项按路径编码后的字节数加固定的开销算，`<`、`>`、`&` 算 6 个字节），从最后建的一轮往前算，放不下的那一轮和更早的只留个数（列表清空，个数计入 `more` 等），超过的整个 `delegations` 不合格；`writes`、`checks` 同 §7.8 的规则；`claim.summary` 同 `MaxDelegationSummaryChars`；`checkResults` 最多 16 条；文字都是合法 UTF-8，`brief`、`tail` 里只许换行和制表符这两种控制字符。一轮的 `id`、`name`、`round` 或 `verdict` 不合格时丢掉这一轮，别的字段不合格时省略。
  - 总大小（ADR-0129）：整个 `delegations` 编码后最多 256 KiB。超出时从最早建的一轮起依次去掉各轮 `checkResults` 的 `tail`，再去掉 `brief`（留下 `briefBytes`，`briefPath` 照常给），还放不下就从最早建的一轮起整轮去掉，直到放得下。
  - 发送同 `agents`：serve 最多每秒看一次，变了才带完整的当前值，终端整个替换；没有新的记录行时单独发一条 `rows` 为空、`start` 等于 `end` 的事件。读不到的轮次丢掉，全都读不到就不带。不带 `file` 的 `reset`、`ended` 事件、`chat.history` 结果和子代理记录的订阅不带它。结束了的轮次 serve 按文件的大小和修改时间缓存，不每秒重算。
  - 都是不可信文本：简报是父 agent 写的，`claim` 和 `tail` 来自子 agent 和它跑的命令。终端清洗后显示，不进日志。
- **Claude 的后台任务通知**（2.1.322，spike S21、S22）：文字以 `<task-notification>` 开头的用户消息，和 `attachment.type` 为 `queued_command`、`commandMode` 为 `task-notification` 的排队消息（看 `attachment.prompt`），都给 `notice: "task"`，`text` 照旧取 `<summary>`。`<tool-use-id>` 给 `toolId`，`<task-id>` 给 `ref`，`<status>` 给 `task.status`；`<result>` 给 `task.result`：从第一个 `<result>` 到最后一个 `</result>` 之间（结果是子代理写的，里面可能出现同样的标签），去掉首尾空白；`<usage>` 在最后一个 `</result>` 之后（没有结果时在 `<summary>` 之后）找，`<subagent_tokens>`、`<tool_uses>`、`<duration_ms>` 给 `tokens`、`toolUses`、`durationMs`。普通的后台命令没有 `<result>` 和 `<usage>`。
- **Claude 的模型设置来源**（2.1.319，spike S12 实测）：
  - `type` 为 `api-request` 且 `querySource` 为 `repl_main_thread`：`params.model` 给出 `id`，`params.output_config.effort` 给出 `effort`。这是这次请求实际用的强度，`auto` 时是它当时解析成的级别；其它 `querySource` 不用。`params.speed` 是 `fast` 时给出 `speed: "fast"`，`params` 里没有 `speed` 时给出 `standard`，别的值不给（2.1.331，S37）。
  - `type` 为 `attachment`、`attachment.type` 为 `model`：`attachment.identity.modelId` 给出 `id`，`attachment.identity.marketingName` 给出 `name`。
  - `type` 为 `attachment`、`attachment.type` 为 `ultra_effort_enter` 时给出 `ultracode: true`，为 `ultra_effort_exit` 时给出 `false`。
  - 本地命令输出：非 sidechain 的 `user` 记录里 `<local-command-stdout>…</local-command-stdout>` 的内容，或 `subtype` 为 `local_command` 的 `system` 记录里同样的内容，即适配器变成 `notice: "command"` 行的那些。取标签里的正文，去掉 ANSI 转义序列（`ESC [` 到第一个 `@`–`~` 之间的字节为止）和首尾空白后按开头匹配：
    - `Set model to ` 后紧跟反引号：第一对反引号之间的文字给出 `name`，不给 `id`。正文以 ` · Fast mode ON` 结尾时同时给出 `speed: "fast"`，以 ` · Fast mode OFF` 结尾时给出 `standard`（S37）。
    - 去掉开头的 `↯` 和空白后以 `Fast mode ON` 开头：给出 `speed: "fast"`；正文含 ` · model set to ` 后紧跟反引号时（当前型号不支持快速，Claude 顺带换成 Opus），第一对反引号之间的文字给出 `name`。以 `Fast mode OFF` 开头：给出 `standard`。`Fast mode unavailable: …` 不给字段（S37）。
    - `Set effort level to <级别>`：取到下一个空格、`(` 或 `:` 为止的词，是六个合法值之一时给出 `effort`；正文含 ` · Ultracode off`（中间是 U+00B7）时同时给出 `ultracode: false`，含 ` · Ultracode on` 时给出 `true`。
    - `Effort level set to auto` 或 `Effort set to auto` 开头：给出 `effort: "auto"`。
    - `Kept effort level as <级别>`：同上取级别。
    - `Ultracode on (this session only)` 开头：给出 `ultracode: true`；`Ultracode off.` 开头：给出 `false`。
    - 其它输出（包括 `Kept model as …`、报错）不给出任何字段。
  - 这些是记录和命令输出的长相，没有文档，Claude Code 升级后要回归。认错的后果只是终端显示得不对，下一次请求后纠正。
- **Codex 的模型设置来源**（0.167.0）：`type` 为 `turn_context` 时，`payload.model` 给出 `id`，`payload.effort` 给出 `effort`。`event_msg` 中的 `thread_settings_applied` 从 `payload.thread_settings` 的 `model` 和 `reasoning_effort` 取值，切换成功后无需等下一回合。两种记录都省略 `name`。`thread_settings_applied` 的 `payload.thread_settings.service_tier` 给出 `speed`：`priority`、`ultrafast` 原样，`default` 给出 `standard`，别的值（`flex`）不给（0.170.0，S37，ADR-0103）；每次切换和每个回合开始前都写一行。`event_msg` 中 `token_count` 的 `payload.info.model_context_window`、`task_started` 的 `payload.model_context_window` 给出 `window`；`info` 为 `null` 的 `token_count` 不给。
- **模型设置的格式**：`id`、`name` 是合法 UTF-8，不含 NUL 和控制字符，`id` 1–128 字节，`name` 1–64 字节；`effort`、`speed` 是对应 agent 上面列出的值之一；`window` 是 1–100000000 的整数（JSON 里写成整数，不带小数点和指数）。`chat.rows` 之外，`agent.model` 也按这一条校验，不合格时整个调用 `invalid_params`。不合格式的值当作那条记录没有给出这个字段，同一条记录给出的其它字段照常。
- **模型设置的发送**：和 `meta` 同一套规则，带 `file` 的 `reset` 带本次向后扫描范围里合并出的值，每个字段取范围里最新的那条，一个字段都没有时省略。之后只在和这个订阅上一次发出的值不同时带 `model`，带的是完整的当前值，省略表示没变；只改变 `model` 的记录也可以发 `rows` 为空、`start < end` 的事件。不带 `file` 的 `reset`、`ended` 事件和 `chat.history` 结果不带 `model`。给了 `after` 续订时 serve 不知道之前的值，之后带的只是续订以来给出的字段，所以终端对不带 `reset` 的事件按字段合并：带了的字段覆盖，省略的保留已有的值；`reset` 才整个替换。和其他字段一样是不可信文本；这是新增可选字段，不升协议版本。
- **新记录开头的模型设置**（终端）：新对话在第一条消息之前，记录里还没有模型设置（Claude 的 `model` 附件和 `api-request` 都随第一条消息写入）。终端给 Chat 换记录时，如果新旧记录由同一个 agent 进程报出（§5.5 记下的 `origin.agent` 的 kind 和 pid 相同，如 Claude 的 `/clear`、`/resume`），把旧记录的当前值带过来作为底子：模型和思考强度属于进程，换对话不变，ultracode 也一样（2.1.322 实测）。hook 报了 `agent.model` 的，底子的 `id` 取它，`id` 变了就丢掉带来的 `name` 和 `window`。`reset` 先恢复成底子再按字段合并本次的 `model`，记录自己给出的字段总是覆盖底子；底子跟着这条记录，换记录才重新决定。
- **状态栏的模型设置**（终端，ADR-0037）：用户启用了状态栏（§7.6）时，`agent.model`（§5.5）报 agent 此刻的设置。它和记录给出的值按到达先后逐字段合并，后到的覆盖：状态栏说的是此刻的设置，记录说的是请求和命令的结果，两者都会随设置变化而更新。`reset` 先恢复底子，合并本次的 `model`，再合并这条记录最近一次的状态栏值（重建发生时，状态栏的值不比记录旧）。状态栏没有 ultracode，ultracode 只来自记录和底子。
- 可选的 `context` 是记录到 `end` 为止说的上下文用量（ADR-0038），目前只有一个字段 `used`：最近一次请求的上下文 token 数，0–100000000 的整数，格式不合的当作没给。它只取到 `end` 为止最后一个压缩点之后的记录；压缩点之后还没有用量记录时是"不知道"。跳过 `isSidechain` 为真的记录。
  - **Claude 的来源**（2.1.322，Claude 给状态栏算 `total_input_tokens` 的同一套规则）：`type` 为 `assistant`、`message.model` 不是 `<synthetic>`（API 错误等合成的消息，用量全是 0）、`isUnmetered` 不为 `true`、`message.usage` 是对象的记录。`usage.iterations` 是数组时，从后往前找第一个 `type` 不是 `advisor_message`、`compaction` 的元素；它的 `type` 是 `message` 或 `fallback_message`，且 `input_tokens`、`output_tokens`、`cache_creation_input_tokens`、`cache_read_input_tokens` 都是非负整数时改用它。`used` 是选中的那份用量的 `input_tokens + cache_creation_input_tokens + cache_read_input_tokens`；顶层用量缺的字段按 0，有却不是非负整数的整条不给。同一条消息按内容块分成几行写、每行带同样的用量，取哪行都一样。压缩点是 `compact_boundary`（产生 `notice: "compacted"` 的记录）。
  - **Codex 的来源**（0.167.0）：`event_msg` 中 `token_count` 的 `payload.info.last_token_usage.total_tokens`（Codex 的 `tokens_in_context_window`）；`info` 为 `null` 的不给。压缩点是 `compacted`。
  - **agy 的来源**（1.5.14，S33，ADR-0090 第 4 条）：`type` 为 `PLANNER_RESPONSE` 的行，`input_tokens + cache_read_tokens + output_tokens`（S33 实测等于状态栏 `context_window.current_usage` 的三项之和）。三个字段都没有的行不给；有却不是非负整数的整行不给；缺的按 0。压缩点是 `CHECKPOINT`（`compacted`）。只看有效的行（见“agy 的回退”）。
  - **发送**：同 `model`，带 `file` 的 `reset` 带本次向后扫描范围里的值（范围里最后一个压缩点之后没有用量记录时省略，表示不知道）；之后只在和这个订阅上一次发出的值不同时带。经过压缩点时"上一次发出的值"变成不知道，所以压缩之后的第一个用量一定发出。不带 `file` 的 `reset`、`ended` 事件和 `chat.history` 结果不带 `context`。
  - **终端的合并**：`reset` 整个替换，没带就是不知道。不带 `reset` 的事件先处理行、再处理 `context`：`chat.rows` 带来的 `notice: "compacted"` 行清掉已有的 `used`，`context` 带了的字段覆盖、省略的保留（续订时 serve 不知道之前的值）。`chat.history` 拿到的旧行不清。
  - 和其它字段一样是不可信文本；新增可选字段，不升协议版本。
- 可选的 `queue` 是 agent 的 TUI 里还没送到模型的话（ADR-0098），只有 Claude 主对话的订阅和带 `session` 的 Codex、agy 订阅给。终端照它在 Chat 里显示待发的几条；`chat.sendNow`、`chat.withdraw`（§6.34）操作的就是这个队列：

  ```jsonc
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52000, "end": 52310, "rows": [], "queue": {"items": [{"text": "顺便把 README 也改了", "when": "step", "withdrawable": true}], "sendNow": true}}}
  // Codex：一条插话，一条排到这一轮之后
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_4", "start": 9100, "end": 9100, "rows": [], "queue": {"items": [{"text": "先别改测试", "when": "step"}, {"text": "做完以后跑一遍 lint", "when": "turn", "withdrawable": true}]}}}
  // 都送到了，或者撤回了
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52310, "end": 52800, "rows": [], "queue": {"items": []}}}
  ```

  - `items` 按送达的先后排，最多 32 项，多出的丢掉最晚的。每项的 `text` 是这句话，合法 UTF-8，最多 4096 字节，在 rune 边界截断，截过时 `truncated` 为 `true`（屏幕上只看得到截短的、换不回全文时也是）；`when` 是 `step`（插话：当前工具调用结束后插进这一轮；agy 是立即送达，正在跑的命令转到后台）或 `turn`（这一轮结束后作为新的一轮），终端不认识的按 `step` 显示；`withdrawable` 为 `true` 时 `chat.withdraw` 能把它拉回来，省略为 `false`。`sendNow` 为 `true` 时 `chat.sendNow` 能让 TUI 立即发出，省略为 `false`。
  - 发送：订阅后的第一条事件带 `queue`（空的也带），之后只在变化时带完整的当前值，省略表示没变。队列变了而没有新行时发 `rows` 为空的事件，Codex、agy 的 `start` 等于 `end`（它们从屏幕读，不对应记录的位置）。`ended` 事件和 `chat.history` 结果不带。和别的文字一样是不可信文本。
  - **Claude 的来源**（2.1.330，S34）：记录里 `type` 为 `queue-operation` 的行，按 `operation`：`enqueue` 在末尾加一项，`content` 是原文；`remove`（以 `queued_command` 插进了这一轮，`reason` 是 `absorbed_mid_turn`）去掉 `content` 相同的第一项；`dequeue`（作为一轮开头的用户消息发出，不带 `content`）去掉最早的一项；`popAll`（用户按 ↑ 拉回了输入框，每条一行、带原文）去掉 `content` 相同的第一项。对不上的行跳过，跳过 `isSidechain` 为真的行。订阅时（给不给 `after` 都一样）从文件末尾往前最多 1 MiB 里的这些行重建，之后随追加的行更新；起点恰好在行首时那一行是完整的。重建时只算 `timestamp`（RFC 3339）不早于这个对话的进程启动时刻（§6.5 `steer` 的算法，到秒，同一秒的算）的行：旧进程带着没送出的项退出、新进程续开同一记录时，那些项不再显示，撤回也不会对着它按 ↑（这时 ↑ 是翻历史）；行没有能解析的 `timestamp`、或者读不到启动时刻时照算。最多记 256 项，多的从最早的挤掉、只记挤掉了几个：之后的 `dequeue`，以及按内容对不上的 `remove`、`popAll`，先抵掉这个数。harness 自己入队的照样记在队列里（`dequeue` 要按先后对），只是不显示：`content` 以 `<task-notification>` 开头的，以及按下面"Claude Code Mode 的记录来源"认作 harness 事件的。都是 `step`；用户的项 `withdrawable`（撤回要用的键被改绑时都不是，§6.34）；有用户的项、这个进程的 `ctrl+x ctrl+s` 没被改掉（§6.34）时 `sendNow`。按 §6.5 的规则找这个对话的进程（会话文件的 `sessionId` 是它，`pid`、`procStart` 对得上）：它的状态是 `idle`（含 `shell`）或者没有这样的进程时队列清空，之前的行不再算：空闲时 TUI 不排队，残留只能是进程没了留下的。
  - **Codex 的来源**（0.170.0，S34）：只在屏幕上（TUI 的队列在内存里，`queue_1.sqlite` 是 `codex queue` 用的）。订阅带 `session` 时读这个会话当前窗格的屏幕：窗格的 agent 是 Codex，并且它在 §6.5 的 hook 落盘里报的 `transcriptPath` 等于订阅的 `path`（没有落盘时不比）才读，否则 `items` 为空。按 §6.15 的"Codex 的运行行"看到在运行时每 500 ms 读一次，否则每 2 秒一次；不在运行时队列是空的。从输入框首行往上到运行行为止：以 `• Messages to be submitted after next tool call` 开头的一行下面是插话（`step`，撤不回），以 `• Queued follow-up inputs` 开头的一行下面是排到这一轮之后的（`turn`，`withdrawable`）。每项以 `  ↳ ` 开头，下面缩进四格、不是 `shift+← edit last queued message` 的行是它的续行，用换行接上；空行和 `shift+←` 那一行不算。以 `…` 结尾的按截短的处理。屏幕上的字和 `run/chat/<pane_pid>.sent`（§6.20）里的某条去掉所有空白后相同，或者截短的（以 `…` 结尾）去掉 `…` 后是它的前缀时，换成那条的全文：去掉空白后相同的几条取最近的；截短的前缀对上几条、它们去掉空白后不全相同时不换（分不清是哪一条）。对不上的给屏幕上的字，截短的带 `truncated`。有插话、屏幕上没有排到这一轮之后那一块的标题行（不看读没读出项）、Esc 没被改绑时 `sendNow`；撤回要用的键被改绑时项都不 `withdrawable`（§6.34）。屏幕上有 §6.20 带提交和弦的序列第 8 步列的底栏、或者运行行和输入框之间有认不出的行（§6.15）时 `items` 为空。屏幕不进日志。
  - **agy 的来源**（1.5.15，S35）：只在屏幕上，同 Codex：订阅带 `session` 时读这个会话当前窗格的屏幕，窗格的 agent 是 agy、并且按 §6.5 读出的记录等于订阅的 `path` 才读，否则 `items` 为空。按 §6.5 的屏幕表是 `running` 时每 500 ms 读一次，否则每 2 秒一次；不是 `running` 时队列是空的（提示框开着时 agy 不画队列）。从输入框上沿往上到转圈行为止，以 `▸ ` 开头的行各是一项，去掉 `▸ `；最后一项去掉末尾的 ` (alt+m to send immediately)`。紧跟在某一项下面、是 `  ⎿  Sending to agent...` 的一行说明它和它上面的项是正在送出的一批（`step`，撤不回），这一行下面的项是排到这一轮之后的（`turn`）。`└ Tip: …` 一行不算；别的认不出的行出现在这一段里时 `items` 为空。以 `...` 结尾的（多行的只露首行、长的截到一行）按截短的处理，换全文的规则同 Codex（截短的去掉末尾的 `...` 再比前缀）。有 `turn` 项、`alt+m` 没被改绑（§6.5 `steer` 是 `ready`）时 `sendNow`。`turn` 项在下面的条件都成立时 `withdrawable`：没有 `step` 项（↑ 落在正在送出的一批上会怎样没实测），每一项都有全文（截短的都换回来了：↑ 一次拉回全部，撤回的结果要带全文），撤回要用的键没被改绑（§6.34）。屏幕不进日志。
- 可选的 `suggestion` 是 agent 在它自己的输入框里给的提示词推荐（ADR-0119），只有带 `session` 的 Claude 订阅给。`text` 是推荐的那句话，空的对象表示现在没有。终端在输入框空着时把它当占位文字显示，用户按 Tab（手机点"填入"）才填进框，不自动发出：

  ```jsonc
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52800, "end": 52800, "rows": [], "suggestion": {"text": "run the full test suite"}}}
  // 新的回合开始了、用户在终端里打了字，或者 Claude 收回了它
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 52800, "end": 53100, "rows": [], "suggestion": {}}}
  ```

  - `text` 合法 UTF-8，不含控制字符，最多 1024 字节；更长的当作没有。
  - 发送同 `queue`：订阅后的第一条事件带（空的也带），之后只在变化时带完整的当前值，省略表示没变；只有它变了时发 `rows` 为空的事件，`start` 等于 `end`。`reset` 带当前值，`ended` 事件和 `chat.history` 结果不带。和别的文字一样是不可信文本。
  - **Claude 的来源**（2.1.332，ADR-0119）：只在屏幕上，不进任何文件。读订阅的 `session` 的当前窗格：窗格里的进程是 Claude，并且它自述的当前记录（适配器读进程的内部文件，ADR-0034；`/clear`、`/resume` 换了记录，下一次读就跟上）等于订阅的 `path`，否则为空；同一份记录在几个窗格里开着时，只看这个窗格的进程。只在这个进程的状态是 `idle`、不是 `shell` 时每 2 秒读一次，别的状态为空、不读；读屏之后再核对一次它的状态，读的时候已经不是 `idle` 了也为空。按 §6.15 的"Claude 的输入框"找到输入框：认不出、框里有不是暗色也不是彩色的可见字（草稿）、是 `!` 模式时为空。各格的样式按 `capture-pane -e` 的输出从前一格延续，跨行也一样（tmux 不在续行开头重发 SGR）。框里各行去掉两格前缀，只留暗色（SGR 2）或有前景色的可见字，去掉行尾空白；框里第一个可见的格是反显的、紧跟着的一格是暗色的可见字（不是空格）时，它是 Claude 画在第一个字上的光标，这个字照算，别处的反显格按它自己的颜色算。行与行之间，前一行最后一个字和后一行第一个字都是东亚宽度为 W 或 F 的字（占两列：汉字、假名、emoji 等）时直接接上，否则接一个空格；最后去掉首尾空白。下面这些开头是 Claude 自己的占位，不算推荐：`Try "`、`Message @`、`Taking your message back`、`Press up to `、`Press Enter to edit `、`Resend your message to try again`、`Run /rewind to go back`。这个订阅的 `queue` 不空、记录里最后一个回合以 API 错误结束时也为空：Claude 这时不生成推荐，框里的暗字是它的提示。判断最后一个回合怎么结束要往回读记录，用的是这次事件读行（含找最后一个换行）之后剩下的那部分 8 MiB 预算，读行本身不受它影响；剩下的预算内判断不了就当作以 API 错误结束，为空。
- 可选的 `recap` 是 agent 只画在 TUI 里、记录里没有的回顾（ADR-0119），只有带 `session` 的 Codex 订阅给。`text` 是正文，可选的 `next` 是它说的下一步，空的对象表示现在没有。Claude 的回顾在记录里，是 `notice: "recap"` 的行（见上面"Claude 的 recap"），不走这里：

  ```jsonc
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_4", "start": 9100, "end": 9100, "rows": [], "recap": {"text": "在给 Chat 加回顾卡片，桌面端画好了，手机端还没开始；测试都过了，没有提交。", "next": "看过截图后决定是否提交。"}}}
  // 新的回合开始了，回顾不再紧挨着输入框
  {"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_4", "start": 9100, "end": 9420, "rows": [], "recap": {}}}
  ```

  - `text`、`next` 合法 UTF-8，不含控制字符，各最多 4096 字节，在 rune 边界截断，截过时 `truncated` 为 `true`。
  - 发送同 `suggestion`。
  - **Codex 的来源**（0.172.0，ADR-0119）：只在屏幕上：recap 在一个不落盘的临时线程里生成，结果只画在 TUI 里。和待发队列是同一次读屏、同样的窗格条件；运行中（§6.15 的"Codex 的运行行"）为空。从输入框首行往上：跳过空行，接下来的一行要么以 `  ↳ Recap: ` 开头，要么以 11 个空格开头、再往上每一行都以 11 个空格开头（空行也不行），直到以 `  ↳ Recap: ` 开头的那一行；中间遇到别的行、或者到了屏幕顶，就为空。这一块就是 recap：第一行去掉 `  ↳ Recap: `，其余行去掉 11 个空格；去掉标记和缩进后第一个以 `Next: ` 开头的行（第一行也算）起是 `next`（去掉 `Next: `），之前是 `text`；各自按 `suggestion` 的规则把行接起来。`text` 为空就为空。窗格窄于 13 列时 Codex 换一种排法，不认。只看纯文本。
- `end` 之前的内容已经发完。重连时用收到的最后一个 `end` 作为 `after`。
- `path` 指向了别的文件、文件被删、变短或读出错时，发一条 `ended: true` 的事件，订阅结束，ID 失效。终端可以不带 `after` 重新订阅，可以用同一个 ID。
- result 回 `{}`，所有内容都走事件，同一个订阅的事件严格按序。终端在调用之前就登记 ID，不存在事件抢在 result 之前到达的问题。

**`chat.history`。**

- 只能在活订阅上调用，读的是订阅打开的那个文件；ID 不存在回 `not_found`。文件还没出现时按空文件算。
- `before` 必须是行首，且不超过文件大小，否则回 `invalid_params`。为 0 时回 `{"start": 0, "rows": []}`。
- `after`（可选，ADR-0074）：从这条记录起往后读。给了 `after` 时 `before` 省略或为 0，否则回 `invalid_params`。`after` 同样必须是行首、不超过文件大小。只读此刻完整的记录，`maxRows`、768 KiB、8 MiB 的限制同往前读；同一记录行的多条不拆开。结果多一个 `end`：读到的最后一条记录之后的位置，`start` 等于 `after`；到了末尾时 `end` 等于 `start`、`rows` 为空。`rows` 可能为空而 `end` 大于 `start`，表示这一段没有要显示的内容，接着从 `end` 要。往前读的结果不带 `end`；结果里没有 `end` 说明 serve 不认识 `after`，客户端不能把它当成到了末尾。OpenCode 的订阅和 Pi 的分支订阅回 `unsupported`。
- `rows` 按文件顺序。可能为空而 `start` 大于 0，表示这一段没有要显示的内容，接着从 `start` 要就行。

**上限。**

- 单条的 `text` 最多 256 KiB，单条编码后最多 384 KiB，所有新字段都计入；带 `patch` 时若编码超限先丢掉整个 `patch`（保留行数），仍超限则从 `text` 尾部截断并设 `truncated`。保留开头，看全文回终端。
- 一条事件或 `chat.history` 结果里的 `rows` 编码后最多 768 KiB，所以 `rows` 本身不会超过 §4.1 的 1 MiB；同一条事件里的 `agents`（最多 512 KiB）、`delegations`（最多 256 KiB）另算，连同行放不下时改用紧接着的另一条事件（§6.13 `agents` 的"总大小"）。同一记录行的多条不拆开，放不下时留前面的，并给最后一条设 `truncated`。
- 同一记录行最多处理 1024 个块，多的丢弃，给最后一条设 `truncated`。
- 超过 16 MiB 的记录行不解析，产生一条 `notice: "skipped"`，位置照常前进。
- 一次事件或 `chat.history` 扫描的原始内容到 8 MiB 就不再开始新的一行，这也是 `reset` 那一条能往回看的范围。
- 每个 serve 最多 16 个订阅，超出回 `too_large`。`chat.unsubscribe` 不存在的 ID 回 `not_found`。

**实现。** serve 每 250 ms 看一次文件大小，只依赖 `/proc` 和标准库（不变量 7）。记录内容不进日志、不写磁盘、不进错误信息（不变量 3）。某一行解析失败只跳过这一行。

### 6.14 `chat.prompt`

Chat 视图用它做两件事（ADR-0023、0034、0090）：定位 agent 的提示框在屏幕上的哪几行，以及拿到 agent 自己记或读屏得出的状态（§6.5 的 `agent.state`），比 2 秒一次的快照快。serve 读会话窗格当前的屏幕，按 agent 的适配器判断。不带 `content` 时屏幕的文字不出 serve，只回行号。手机没有终端，带 `content` 拿提示框的内容（见本节末尾，ADR-0050）。桌面对有 `ChatKeys` 的 agent 也带 `content`：结果有 `form` 时 Chat 自己画面板，没有时仍按行号显示自己终端视图里的那几行（ADR-0124）。桌面终端只在 Chat 显示着、并且有事要看时调用：会话在 `waiting`、Chat 刚发出东西或按了中断的 2 秒内、模型切换命令还没有看到结果时（ADR-0024），每 300 ms 一次；认出过的提示框没了而状态还是 `waiting`、或者还没有任何来源说过 agent 在做什么时，每秒一次。其余时候不调用，状态靠 hook 和 2 秒一次的快照。同一个 Chat 同一时间只有一个调用，Chat 收起、没事可看或会话改名时，还没发出的调用不再发。没有对应的 CLI，agent 调不到。

```jsonc
// chat.prompt params
{"session": "ph-web-1", "agent": "claude"}
// chat.prompt result：提示框占第 11 到 22 行（从 0 起）
{"open": true, "first": 11, "last": 22, "cols": 120, "rows": 40}
// 没有提示框
{"open": false, "last": 30, "cols": 120, "rows": 40}
// 屏幕上没有字
{"open": false, "last": -1, "cols": 120, "rows": 40}
// 窗格在 copy-mode 这类模式里，屏幕上不是程序画的内容
{"open": false, "last": 39, "cols": 120, "rows": 40, "inMode": true}
// 窗格里的 agent 自己说在等，提示框已经画出来
{"open": true, "first": 5, "last": 18, "cols": 100, "rows": 30, "agent": {"kind": "claude", "pid": 4712, "state": "waiting", "sessionId": "8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b", "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b.jsonl"}}
// agent 自己说空闲：不论屏幕上有什么字样都不算提示框
{"open": false, "last": 12, "cols": 100, "rows": 30, "agent": {"kind": "claude", "pid": 4712, "state": "idle"}}
```

- `session`：按 killSession 的 `name` 规则，不合规则回 `invalid_params`，不存在回 `not_found`。读的是 `=<session>:`，即这个会话当前窗口的当前窗格。
- `agent`（参数）：要有提示框的适配器（目前有 `claude`、`agy`），否则回 `unsupported`。
- `cols`、`rows`：窗格的尺寸，和读屏取自同一次 tmux 调用。终端拿它和自己的终端尺寸比，不一样时（尺寸正在变，或者有别的客户端）行号对不上，按整屏显示。
- `last`：最后一个有文字的行（去掉空白后不为空），没有时为 `-1`；提示框下方还有固定状态栏的 agent（`agy`）在 `open` 为 `true` 时把 `last` 收束到提示框底部的按键说明行，排除最底下的状态栏，避免状态栏内容进内嵌区域或改动 `token`（ADR-0090 §1）。不论 `open` 都给。
- `open`、`first`、`id`：看到了提示框，它从 `first` 到 `last`。`first` 只在 `open` 时给。`id` 可选，只在 `open` 时由 serve 按窗格进程、`agent` 身份与等待种类以及提示框的完整题干和选项骨架（题干各行保留行首空白和中间的空行、横线行，命令里只差缩进、空行或一行横线的两个框也不同；适配器认出了各部分的框只对选项上的光标标记、勾选状态、Claude 页签行上的勾、权限框 `Tab` 附言标签与自带输入栏已填文字做归一化；`waiting` 为 `dialog` 的对话框不论有没有编号行都只取标题行，使框内搜索打字保持稳定；不出屏幕原文；适配器认不出骨架的框取屏幕上每一行的文字原样，从第一个到最后一个非空行（中间的空行算在内），光标标记和像底栏的行都算在内：光看一帧屏幕，分不出光标标记和题干里像选项的行（比如命令引用的列表、某一项说明里自己的编号、带编号的题头），也分不出底栏和正文里像底栏的行。摘要只取文字，只用反显标出当前项的框里移动光标 `id` 不变，和内容完全相同的两个框一样分不出）算出 64 个小写十六进制字符的 SHA-256 摘要：同一提示框内移动光标、勾选、搜索过滤或打开自带输入栏时 `id` 不变（认不出骨架的框里移动文字的光标标记除外：算作换了框，桌面要重新进入）；两次轮询之间换成另一个独立提示框（两次都为 `open: true`）时 `id` 改变，桌面终端据此重置 500 ms 防误触计时并收回嵌入终端的键盘焦点（DESIGN §9.20）。多选和单选（agy 底栏有没有 `space Toggle`）算不同的框，选项文字一样也不同。屏幕本身分不清的三种情况，打开自带输入栏会让 `id` 变一次：单选题的选项文字自己以 `[ ]`、`[x]` 开头（打开后和多选页画得一样），窗格矮到题干滚出了顶部，或 agy 的底栏在选择页被截断（选择页按屏幕原样算，编辑页照常按骨架算）；编辑页里勾选照样归一化（多选题勾选后再打开输入栏，`id` 不变），两道只差选项文字里一个 `[x]` 的方括号单选题因此在编辑页 `id` 相同：新框总是从选择页出现，两题之间 agy 至少要跑一次模型，桌面在这段时间里读到过一次没有框，下一个框就按新框重新计时（DESIGN §9.20），只有这整段时间一次屏都没读到（比如别的客户端答掉前一题、又打开了后一题的输入栏）才会按同一个框处理，同下面内容完全相同的两个框；客户端照新框处理，只是多等一次 500 ms、要重新进框，不会把键送进别的框。反过来，内容完全相同、两次读屏之间又没读到空隙的两个相继提示框（同一条命令紧接着又问一次）从屏幕上分不出，`id` 相同：桌面这时按同一个框处理，按键保持结束后连按的回车可能答到后一个。
- `inMode`：窗格在 tmux 的某个模式里（`pane_in_mode`），屏幕上显示的不是程序画的内容。这时 `open` 为 `false`，终端按整屏显示。为 `false` 时省略。
- `agent`（结果，可选）：这个窗格的 agent（§6.5 的规则：从 `pane_pid` 往下最近的一个），种类和参数的 `agent` 相同才给，字段和快照里的一样，带它自己记的 `state`、`sessionId`、`transcriptPath`。窗格里没有这种 agent 时省略。进程扫描失败不算错误，也省略。在模式里时照样给：状态和屏幕无关。
- **agent 自己说了状态时，`open` 由它定**（ADR-0034）。`state` 是 `waiting`，并且屏幕上看不到 agent 的输入框，才 `open`；`state` 是 `idle`、`running` 时 `open` 一律为 `false`。这样提示框的每一页都算（`AskUserQuestion` 最后的 Submit 页没有任何固定字样），TUI 自己的对话框也算，不用逐个认字样。
- **agent 没说状态时**（旧版本、读不到），按下面的字样判断，和以前一样。
- **Claude 的定位**（2.1.319–2.1.322，S10、S12、S18 实测）：
  - 开始：最上面一条顶线，三种之一：（a）去掉行尾空白后全是 `─`，个数不少于 `cols - 1`；（b）去掉行尾空白后以至少 8 个连续的 `▔` 开头，并以 `▔` 结尾（确认框和 TUI 自带选择器用的，右端可能嵌字，S12 实测）；（c）只在 `state` 是 `waiting` 时：以 `▔` 结尾、长度不少于 `cols - 1` 的行（顶线的左边被一条提示盖住时只剩右端，S18 实测）。不论哪种都取最上面的一条，不取最近的一条，`AskUserQuestion` 的选项之间还有一条。找不到时 `first` 为 0，即整屏：提示框超过屏高时顶上的线已经滚出去了。
  - 结束：`last`，提示框下面可能全是空行。
  - **输入框**（只在 `state` 是 `waiting` 时看）：屏幕上最后一条（a）那样的线，和它上面最近的一条（a）那样的线或嵌了标签的线（§6.15 Claude 的输入框，2.1.323 实测），紧接着上面那条的一行以 `❯` 或 `!` 开头。agent 写下 `waiting` 比提示框上屏早约 350 ms（S18），这段时间屏幕上还是输入框，不能把它当提示框嵌进去。提示框开着时 Claude 不画输入框。
  - 没说状态时：从 `first` 到 `last` 之间有 `Do you want`、`Would you like`、`Enter to select`、`Esc to cancel`、`Exit plan mode?`、`Switch model?`、`Change effort level?`、`Ready to submit your answers?` 之一，才算 `open`。空闲时的输入框也夹在两条 `─` 之间，但没有这些字样；它上面的对话里出现这些字也不算。
  - 这些都是屏幕的长相，没有文档，Claude Code 升级后要回归。认错的后果是终端显示得多一些、或者晚一点收起，不会替用户按键。
- **agy 的定位**（1.5.14，S33 实测，ADR-0090 §1）：
  - `state` 为 `waiting`（或未拿到 `agent.state`）时：找屏幕上最后一条整行宽（字符数等于 `cols`）的 `─` 线，其下方第一个非空行以 `Requesting permission for:` 或 `Question N/M:` 开头时 `open` 为 `true`。整屏没有整行宽的 `─` 线（超长命令或问题把顶线顶出了屏幕顶）时：若按 §6.5 的无顶线规则认出了权限框或提问框（或已知 `state` 为 `waiting` 且看到了提示框底部的按键说明行），则 `first` 为 0、`open` 为 `true`。
  - 改文件框（`Accept this file edit?` 或 `Allow creation of this file?`，见下面 agy 的 `form`）和在它里面按 `f` 看完整 diff 的画面（§6.5 的两行）也是 `open`：线下第一个非空行是文件路径或 diff，不看这一行；有顶线时 `first` 同上（顶线上面的类目头是 `Pending edit`、`Create file`），顶线被顶出屏幕时和看完整 diff 的画面（没有顶线）`first` 为 0。
  - 开始（`first`）：取这条整行宽 `─` 线；若紧贴它上面一行是非空的类目头（不以空白、`>`、`●`、`?`、`⎿` 开头，也不是分隔线，如 `Command`、`Question`），把上一行一并算进 `first`。
  - 结束（`last`）：从屏末往上找提示框底部的按键说明行（两格缩进；命令批准框和提问框的底栏画在一行里，放不下的在右边截掉，不折行，见下面 agy 的 `form` 一段；1.5.16 的改文件框和完整 diff 折行，见本条后半），由 ` · ` 连接 agy 固定按键提示段，如 `↑/↓ Navigate`、`tab Amend`、`ctrl+g edit/expand command`、`→ Next`、`← Back`、`space Toggle`、`enter Select`、`enter Submit`、`enter Submit All`、`enter Write-in`、`enter Confirm`、`esc Skip`、`esc Back`、`esc Cancel`，或编辑态单段 `enter Submit`。有产物待审时 agy 在提问框、命令批准框和改文件框的底栏末尾加一段 `ctrl+r Review`（1.5.16；按过 `Tab` 的编辑态底栏 `enter Submit` 没有），它算底栏的一段，认框时先去掉再按下面的规则看。1.5.16 新加的两种框的底栏只认整条：改文件框的 `↑/↓ Navigate · f full diff`（可以带 ` · ctrl+r Review`），看完整 diff 时的 `n/N next/prev diff · / search · ←/→ cycle file · c comment · d delete comment · esc back`；`f full diff` 和看完整 diff 的那几段不单独算按键说明。这两种底栏放不下时按段折成几行（24–80 列实测：每行两格缩进，一段不拆到两行，完整 diff 在 24 列可以一段一行），从下往上连着的几行（至多六行）合起来恰好是整条、紧上面一行是空行（或者上面没有行）时就是底栏，`last` 取最后一行；命令批准框和提问框的底栏仍在窗格边截掉（1.5.16 实测 30–60 列，同 1.5.14）。若底行紧上方已是完整的按键说明行（上面这种折行不算），则底行视为状态栏予以排除；底行像按键说明、紧上方是上面这种整条底栏时，同样取上面的整条底栏），取其末行为 `last`。整条底栏上面紧挨着又是一行完整的按键说明时，整条底栏是用户的状态栏，取上面那行。
- 服务器没有 tmux 时回 `unsupported`，别的 tmux 失败回 `internal_error`，错误信息是固定的英文短句。读回的屏幕超过 1 MiB 回 `internal_error`。
- 屏幕的内容不进日志和错误信息（不变量 3 的做法）；只有带 `content` 时，提示框那几行才进结果。

**内容（`content`，ADR-0050、0124）**：手机和桌面的面板显示提示框、作答时用。

```jsonc
// chat.prompt params
{"session": "ph-web-1", "agent": "claude", "content": true}
// chat.prompt result：认得出的权限框
{"open": true, "first": 11, "last": 22, "cols": 80, "rows": 24,
 "agent": {"kind": "claude", "pid": 4712, "state": "waiting", "waiting": "permission"},
 "screen": {
   "token": "e209c419d4b9019715b5a95764d10abc9a354fd0edab96fd7ea278c5691af1e0",
   "lines": [
     [{"text": "────────…"}],
     [{"text": " Bash command", "bold": true}],
     [],
     [{"text": "   echo s10 > bash.txt"}],
     [{"text": "   Write a marker", "dim": true}],
     [],
     [{"text": " Do you want to proceed?"}],
     [{"text": " ❯ 1. Yes", "fg": 4}],
     [{"text": "   2. Yes, and don't ask again for echo commands in /home/u/proj"}],
     [{"text": "   3. No, and tell Claude what to do differently ("}, {"text": "esc", "bold": true}, {"text": ")"}],
     [],
     [{"text": " Esc to cancel · Tab to amend", "fg": "#999999"}]
   ],
   "form": {
     "question": "Do you want to proceed?",
     "options": [
       {"label": "Yes", "current": true, "keys": ["1"]},
       {"label": "Yes, and don't ask again for echo commands in /home/u/proj", "keys": ["2"]},
       {"label": "No, and tell Claude what to do differently (esc)", "keys": ["3"]}
     ],
     "cancel": ["Escape"]
   }
 }}
// 认得出的多选题（screen.form）：数字键只勾选，Tab 进下一页
{"question": "Which features do you want?",
 "options": [
   {"label": "Auth", "detail": "logins", "current": true, "checked": false, "keys": ["1"]},
   {"label": "Search", "detail": "full text", "checked": true, "keys": ["2"]},
   {"label": "Chat about this", "keys": ["5"]}
 ],
 "multi": true, "next": ["Tab"], "cancel": ["Escape"]}
```

- `content`：可选布尔。为 `true` 并且结果的 `open` 为 `true` 时才有 `screen`，其余情况（没有提示框、在模式里、屏幕没字）和不带时一样。读屏换成带样式的 `capture-pane -e`，仍是同一次 tmux 调用；定位只看文字，结果和不带时相同。
- `lines`：从 `first` 到 `last` 的每一行，一行是一个段的数组，空行是 `[]`。段的 `text` 必填、不为空；`fg`、`bg` 可选，0–255 的整数是调色板序号，`"#rrggbb"` 是真彩色，省略是默认色；`bold`、`dim`、`italic`、`underline`、`reverse` 只在为真时出现。serve 只解析 SGR，别的转义序列丢掉，剩下的控制字符去掉；样式相同的相邻段合并，行尾没有背景色的空白去掉。tmux 打印宽字符只占一个字符（§6.15），客户端按自己的字体排，不按格子对齐。整个 `screen` 编码后超过 512 KiB 时从上往下丢行，`cut` 是丢掉的行数，省略为 0：选项在下面，丢上面的影响最小。
- `token`：serve 对窗格的 `pane_id`、`pane_pid`、agent 的 pid、`cols`、`rows`、`first` 和 `lines`（文字和样式，按 512 KiB 丢行之前的全部）算的 SHA-256，64 个小写十六进制字符。客户端不解释，只原样交给 `chat.keys`。这几样任何一样变了它就变。提示框刚出现时可能还会重排一次（S24 C1：退出计划框的滚动提示 `↓` 约半秒后换了一行），所以客户端在提示框开着时要接着重读，用最新的令牌，内容变了就把新的给用户看。
- `form`（可选）：适配器从 `lines` 认出的选择列表。认不出就省略，客户端只能显示 `lines`。
  - `question`：选项上面最近的一段问话，可省略。`options`：1–20 项，按屏幕上的顺序。`label` 是去掉编号和光标标记的文字；`detail` 是这一项下面缩进的说明，几行用 `\n` 接起来，可省略；`current` 为真表示光标在这一项上；`checked` 只在多选时出现，表示勾没勾；`keys` 是在这一屏上选中这一项要按的键（§6.21 的键名），1–20 个，能整个交给一次 `chat.keys`。`multi` 为真表示多选：按键是勾选或取消，不提交。`next` 是做完这一页、往下走的键（下一题或确认页），可省略，多选时才有。`cancel` 是关掉这个框的键，可省略：有 `form` 而没有 `cancel` 表示没有能关掉这个框的键（agy 的改文件框、建文件框），客户端不自己补 Esc，也不提供先关框、再发消息的回答方式。`next`、`cancel` 各 1–20 个键。
  - 文字都是 agent 和屏幕给的不可信文本，长度各不超过 2000 个字符，超过截断加 `…`。批准的是什么（命令、文件、差异）写在框的上半截，不在 `form` 里，客户端要让用户能看到 `lines`。
  - `input`（可选，ADR-0083）：框自带的输入栏，用户写的一句话经 `chat.fill`（§6.29）填进去，作为这个框的回答。`kind`：`answer` 是提问的回答，`deny` 是拒绝并说明（权限框的 `No`），`revise` 是否掉计划并说要改什么；客户端按它写按钮上的字，不认识的值当作没有 `input`。`submit` 为真表示填完就提交这一页，为假（多选）表示填完还要照 `next` 往下走，总是给出。`text` 是输入栏里已经有的字（终端里有人打过，或者上一次填了没提交），空的时候省略，规则同 `label`，字里的空行照样保留；有 `text` 时 `chat.fill` 报 `draft`。`checked` 只在多选时给出：输入栏那一项有没有勾上，有字却没勾时 `next` 不会把字交上去。输入栏本身不在 `options` 里；`deny` 对应的 `No` 照常是一项。

```jsonc
// 认得出的单选提问（screen.form）：输入栏不在 options 里
{"question": "Which database should I use?",
 "options": [
   {"label": "Postgres", "detail": "relational", "current": true, "keys": ["1"]},
   {"label": "SQLite", "detail": "embedded", "keys": ["2"]},
   {"label": "DuckDB", "detail": "analytics", "keys": ["3"]},
   {"label": "Chat about this", "keys": ["5"]}
 ],
 "input": {"kind": "answer", "submit": true},
 "cancel": ["Escape"]}
// 权限框：No 照常是一项，另有补充说明的输入栏
{"question": "Do you want to proceed?",
 "options": [
   {"label": "Yes", "current": true, "keys": ["1"]},
   {"label": "Yes, and always allow access to /home/u/proj from this project", "keys": ["2"]},
   {"label": "No", "keys": ["3"]}
 ],
 "input": {"kind": "deny", "submit": true},
 "cancel": ["Escape"]}
// 多选：终端里有人在输入栏打过字
{"question": "Which features do you want?",
 "options": [
   {"label": "Auth", "detail": "logins", "current": true, "checked": false, "keys": ["1"]},
   {"label": "Search", "detail": "full text", "checked": false, "keys": ["2"]},
   {"label": "Chat about this", "keys": ["5"]}
 ],
 "multi": true, "input": {"kind": "answer", "submit": false, "text": "Exports", "checked": true},
 "next": ["Tab"], "cancel": ["Escape"]}
```
- **Claude 的 `form`**（2.1.319–2.1.323 的夹具，S24 在 2.1.323 上用假模型和真实模型实测；输入栏是 2.1.328，S31）：从 `lines` 里找编号连续、从 1 开始、数字在同一列的选项行（`❯ ` 占两个空格的位置）：去掉开头空白后是可选的 `❯` 加空格，再是数字、`.`、空格和文字；`❯` 所在的那一项是 `current`。后面又从 1 开始的列表取代前面的（退出计划框上面的计划正文），但新列表的数字缩进到前一个列表的标签列或更深时不给 `form`：那可能是某一项的说明（模型给的文字）里的编号，按数字选中的是屏幕上的另一项。分隔线上面的每一项都以 `[ ]` 或 `[✔]` 开头时是多选，`checked` 按方括号里有没有勾，`label` 去掉这一截；只有一部分项这样开头时是单选，方括号算标签的字；文字开始的那一列叫标签列。一项下面、缩进不浅于标签列、本身没有编号的行是它的 `detail`，遇到空行、分隔线、编号行或更浅的行为止：多选最后那个没有编号的 `Submit` 比标签列浅，不算。Ink 折行：一行的宽度（宽字符按 2 算）够到 `cols - 1`，下一行就是它的续行，接在后面；断开处的最后一个词是不超过 15 个字符的窄字符词时补一个空格（按词折行丢了空格），否则直接接上（路径、URL 这类比一行还长的词，或者中文）。中间隔着一条整行的 `─` 的选项（提问框最后的 `Chat about this`）照样算在列表里。框自带的输入栏（2.1.328，S31）给成 `input`，不列在 `options` 里：（a）单选里，后面隔着一条整行的 `─` 还有编号项（`Chat about this`）的那一项，`kind` 是 `answer`，`submit` 为真；（b）多选里最后一个编号项，它下面是比标签列浅、没有编号的 `Submit` 或 `Next` 行，`answer`，`submit` 为假；（c）最后一个编号项、说明的最后一行是 `shift+tab to approve with this feedback` 时（退出计划框的 `Tell Claude what to change`），`revise`，`submit` 为真；（d）选项下面的第一个非空行（底栏，按 ` · ` 分段）里有一段恰好是 `Tab to amend` 时，标签恰好是 `No` 的那一项另给 `deny`，`submit` 为真，这一项照常列在 `options` 里；光标停在不能补充说明的项上（如 `Yes, and always allow…`）时底栏没有这一段，不给 `input`。（e）底栏恰好是 `Esc to cancel`，`current` 是第一项、标签以 `Yes, ` 开头，或者是最后一项、标签以 `No, ` 开头而不恰好是旧版本的 `No, and tell Claude what to do differently (esc)` 时，是权限框按过 Tab、补充说明正在编辑（`Yes, and tell Claude what to do next`、`No, and tell Claude what to do differently` 是空的，其余是已经打的字）：不给 `form`。（f）`current` 就是（a）到（c）的输入栏时，它有焦点，按数字会把数字打进去：单选和计划框里其余各项的 `keys` 从输入栏用 `Up`、`Down` 移过去再按 `Enter`，没有 `current`；多选不给 `form`（`Tab` 也只把光标移到 `Submit` 行）。（e）（f）的框客户端只显示屏幕。（a）到（c）的标签是占位文字（`Type something.`、`Type something`、`Tell Claude what to change`）时输入栏是空的，否则标签和续行（用 `\n` 接，（c）去掉那行提示）就是 `text`。输入栏的续行可以隔着空行：空行后面还有缩进到标签列、又不是编号行、分隔线、`Submit`/`Next` 行的行时，空行算字里的空行，末尾的空行不算。只有分隔线上面的每一个编号项都带 `[ ]`、`[✔]` 才算多选，否则方括号只是标签的字。按 §6.29 的规则要用方向键到达、而 `current` 不知道时不给 `input`。认不出的（2.1.319–2.1.323 的权限框写成 `No, and tell Claude what to do differently (esc)` 的一项、只调用 `ExitPlanMode` 没写计划文件的计划框）不给 `input`，客户端退回 Esc 加 `chat.send`。没有认出输入栏时（旧版本），标签恰好是 `Type something`、`Type something.`、`Tell Claude what to change` 的项照旧不列；认出了就只按位置去掉输入栏，别的项照常列出。除了（f），其余项的 `keys` 仍按自己在屏幕上的编号。`question` 是第一项上面最近的一个非空、不是分隔线的行。`keys`（S24 的 A1）：前 9 项是 `["<编号>"]`，单选按了就选中并确认，多选按了只切换勾选、不移光标；第 10 项起没有一键的数字，给从 `current` 移过去的 `Up`、`Down` 再加 `Enter`（回车做数字键做的事），不知道光标在哪就不给 `form`。多选给 `next: ["Tab"]`：进下一题，最后一题之后是 "Review your answers" 页，它是普通的单选（`Submit answers`、`Cancel`）。`cancel` 是 `["Escape"]`。认不出（没有编号行、编号不连续或不在同一列、超过 20 项、除掉输入栏后没有项）就不给 `form`。
- 这些是屏幕的长相，没有文档，Claude Code 升级后和定位一起回归。认错的后果是 `form` 缺失或不全；`chat.keys` 只在令牌对上时按键，不会按到用户没看到的框上。
- **agy 的 `form`**（1.5.14，S33 实测，ADR-0090 §1）：必须先定位到底部的按键说明区（未画完、看不到底栏时不给 `form`；底栏从下往上找第一行像按键说明、离左边恰好两格的行：agy（1.5.14，实测 60、44、30、24 列）把底栏画在一行里，放不下的在窗格右边截掉，词中也截，所以只认一行，下面一行是状态栏，不会是底栏的续行（1.5.16 的改文件框和完整 diff 除外，它们按段折行，见 agy 的 `last`）；这一行宽到 `cols - 1` 时最后一段只要是某条说明的开头就算（只剩一段完整的说明和它后面的 `·` 也算），框到这一行为止，但不给 `form`，`id` 也按认不出骨架的框算（屏幕原样）：截掉的可能正是区分单选和多选的 `space Toggle`，客户端按认不出的框处理（原样显示，给方向键、`Tab`、Esc 和回车，不给数字键）；Write-in 编辑态的 `enter Submit · esc Back` 截断时照常认（至少要有完整的 `enter Submit`），单选多选编辑起来一样，截断不丢 `form` 要的东西；它下面紧挨着又一行像按键说明的是用户的状态栏，取上面那行；画完整的一帧里真实底栏总在最下面。真实底栏还没画出来的那一帧（抓屏碰上 agy 正在重画），题干里像按键说明的行会被当作框底，`last`、`id`、令牌和 `form` 都按这一帧，是已知的限制：瞬时的，画完的下一帧就纠正，手机作答前按新抓的屏幕核对令牌；提示框的 `last` 同样取到这一区，找不到就到最后一个非空行），再从其上方找数字固定在第 2 列（选中项前缀 `> ` 占两格空白的位置）、编号从 1 起连续且恰有一项带 `> ` 的最后一组选项行（选项续行与底栏之间除编辑态输入区外不得夹杂其它正文行，防止待批命令里的编号清单被误当成选项），续行拼接与截断规则同 Claude。已处于行内输入编辑态时不给 `form`：（a）底栏变为无导航的 `enter Submit`（权限框按过 `Tab` 打开 `    >` 附言，或提问框打开了 `Your answer:`：`enter Submit · esc Back`）；（b）非导航底栏下当前项或 `Write-in...` 下方出现 `    >` 或 `Your answer:`。其余时候：
  - **改文件框**（1.5.16，ADR-0110 §8 第 3 级实测）：底栏是改文件框的那条（见 agy 的 `last`），问话恰好是 `Accept this file edit?` 或 `Allow creation of this file?`，上面没有提问框的 `Question N/M:`，选项里没有 `Write-in...`、`Your answer:` 时，按这一段，不按下面的权限框和提问框；同时还有权限框的表头或底栏（`Requesting permission for:`、`tab Amend`、`ctrl+g`）时是一个框画在另一个上面，不给 `form`。恰好两项，而且第 1 项那一行到第 2 项之前、第 2 项那一行到底栏之前的非空行（去掉 `> 1. `、`  2. ` 这样的编号，按空白拼起来）恰好是下面两对之一时才给 `form`：第 1 项 `Yes, accept this change`、第 2 项 `No, reject this change`（改文件），或第 1 项 `Yes, allow creation`、第 2 项 `No, deny creation`（建文件），`keys` 是 `["1"]`、`["2"]`；别的样子（多一项、少一项、字不同、还没画全或被截断）都不给 `form`。没有 `input`。不给 `cancel`：改文件框里 Esc 不起作用，屏幕在底栏下面提示只能按 1 或 2（这一行不是底栏）；建文件框里 Esc 会中断这一轮（`Interrupted · What should Antigravity CLI do instead?`）。拒绝也会中断这一轮（`User declined the tool call`）。底栏是改文件框的那条而没有给出 `form` 时，`chat.keys` 什么键都不放行。按 `f` 看完整 diff 时 `open` 为 `true`、不给 `form`，`chat.keys` 只放行 `Escape`（回到框，不动这次改动）和 `Up`、`Down`。
  - **权限框**（带 `Requesting permission for:`、`Run this command?`、`tab Amend` 或 `ctrl+g`，或既不是提问框也不是改文件框）：**凡标签或续行含 `(Persist` 或 `Persist to settings.json`（不区分大小写，即写配置文件永久放行的第 3 项）的选项一律不放进 `options`，也不生成它的按键；而且只放行三种：`No, cancel` 或以 `No, and tell Antigravity CLI ` 开头的拒绝、以 `Yes, and always allow in this conversation ` 开头的本对话放行（只看开头：后面跟的命令可以是任何字）、第 1 项不含 `always` 的一次放行，其余（包括还没画全、被截断而看不出是哪种的项）一律按永久放行处理；第 3 项不论这一行写着什么都不放行、不作拒绝填框的入口，因为命令批准框的第 3 项就是落盘那一项，一个框正画在另一个上面时这一行可能还是别的字**（ADR-0061 §7，不变量 4）；保留的各项仍按自己在屏幕上的编号给键（前 9 项是 `["<屏幕编号>"]`，如第 4 项 `No, cancel` 的 `keys` 是 `["4"]`；第 10 项起用 `Up`/`Down` 加 `Enter`）。权限框的表头（`Requesting permission for:`；`Run this command?` 只在没有 `Question N/M:` 时算，有时它是题干）、底栏或像批准框的选项（以 `Yes, and always allow` 开头、或带 `(Persist` 且后面不是字母；这样的落盘项在任何框里都不给；窄窗格在词中折行，这两种另按去掉全部空白比对，去掉空白后 `(persist` 后面是 `ent`、`enc` 的不算）配上问题框的 `Write-in...`、`Your answer:`、`Question N/M:` 或问题框底栏（`esc Skip`、`space Toggle`、`enter Select`）时，是一个框正画在另一个上面，编号不是屏幕上任何一个框的键：不给 `form`，按未认出处理。底栏含 `tab Amend` 且存在标签为 `No, cancel` 的项、知道 `current` 时，另给 `input: {"kind": "deny", "submit": true}`，`No, cancel` 照常留在 `options` 里。`cancel` 为 `["Escape"]`。
  - **提问框（`ask_question`）**：末项标签恰好为 `Write-in...` 时不列进 `options`，知道 `current`（或单选且编号不超过 9）时改为给出 `input: {"kind": "answer", "submit": true}`。底栏含 `space Toggle` 且其余每一项都以 `[ ]` 或 `[x]` 开头时判为多选（`multi: true`），`checked` 按方括号内是否为 `x`/`X`/`✔` 给出，`label` 去掉方括号前缀：前 9 项切换键为 `["<屏幕编号>"]`，第 10 项起从 `current` 用 `Up`/`Down` 移过去按 `Space`（agy 多选里 `Enter` 在普通项上直接提交整题，`Space` 才是切换勾选），`next` 在光标停在 `Write-in...` 上时为 `["Up", "Enter"]`（此时直接按 `Enter` 会打开 `Write-in...` 编辑栏而不提交），其余位置为 `["Enter"]`。其余情况（如底栏为 `enter Select` 的单选题，即便选项文字本身以 `[ ]` 开头）判为单选：前 9 项按键为 `["<屏幕编号>"]`，第 10 项起用 `Up`/`Down` 加 `Enter`。以 `Yes, and always allow` 开头、又不以 `Yes, and always allow in this conversation ` 开头的项，在提问框里也不给（它可能是权限框还没画全、`(Persist` 还没出现的第 3 项）；这一条和上面的 `(Persist` 都另按去掉全部空白、不分大小写比对（约 30 列以下 agy 会在词中折行；本对话放行的例外只认没有折断的原文，折断了就不给）；整项去掉空白后含 `persisttosettings.json` 的也不给。`cancel` 为 `["Escape"]`。

```jsonc
// agy 不带 content 的 chat.prompt result：带提示框摘要 id，供桌面区分连续出现的两个独立框
{"open": true, "id": "3b9c8e1102a4f56c7d8e9f00112233445566778899aabbccddeeff0011223344", "first": 12, "last": 24, "cols": 120, "rows": 40, "agent": {"kind": "agy", "pid": 5120, "state": "waiting", "waiting": "permission"}}
// agy 权限框（screen.form）：第 3 项 Persist to settings.json 不列出，第 4 项保留原编号键 "4"
{"question": "Run this command?",
 "options": [
   {"label": "Yes, run command", "current": true, "keys": ["1"]},
   {"label": "Yes, and always allow in this conversation for commands that start with 'touch'", "keys": ["2"]},
   {"label": "No, cancel", "keys": ["4"]}
 ],
 "input": {"kind": "deny", "submit": true},
 "cancel": ["Escape"]}
// agy 多选提问（screen.form）：Write-in... 转为 submit 为真的 input，Enter 提交本题
{"question": "Question 1/2: Which features?",
 "options": [
   {"label": "Auth", "current": true, "checked": true, "keys": ["1"]},
   {"label": "Export", "checked": false, "keys": ["2"]}
 ],
 "multi": true, "input": {"kind": "answer", "submit": true},
 "next": ["Enter"], "cancel": ["Escape"]}
```

### 6.15 `chat.ready`

Chat 视图发送和中断之前，确认会话窗格这时能把文字交给 agent（ADR-0023 发送的条件 2）。终端发送靠往自己的 PTY 粘贴再按回车，文字落到哪里由窗格决定：agent 退出后落进 shell 会被执行；窗格在 copy-mode 里时，tmux 把文字当按键执行，`q` 退出模式后剩下的字又落进 agent。tmux 快照两秒一次，而且只说明进程树里有 agent，所以每次发送前现查。终端只在用户按发送、中断时调用，不轮询。没有对应的 CLI，agent 调不到。Codex 的菜单和终端草稿不改变 hook 的 `idle` 状态，所以发送还要确认当前是空的 Codex 输入框。

Pi 的前台检查相同，随后读取扩展的状态和草稿，读不到回 `unknown`。桌面和手机可以直接用 §6.20 发送，serve 在发送时检查目标窗格。

```jsonc
// chat.ready params
{"session": "ph-web-1", "agent": "claude"}
// 中断时带 interrupt
{"session": "ph-web-1", "agent": "claude", "interrupt": true}
// 发送途中，粘贴了第 2 个图片路径之后，等输入框里出现 2 个图片占位
{"session": "ph-web-1", "agent": "claude", "images": 2}
// chat.ready result：可以发
{"ready": true}
// 窗格的进程树里没有这个 agent，或窗格已经退出
{"ready": false, "reason": "noAgent"}
// agent 在，但前台是别的进程组（被 Ctrl+Z 挂起，或 shell 在前台跑别的命令）
{"ready": false, "reason": "background"}
// 窗格在 tmux 的某个模式里（pane_in_mode），比如 copy-mode
{"ready": false, "reason": "inMode"}
// 无法确认是空的 Codex 输入框，例如终端还有草稿或菜单开着
{"ready": false, "reason": "composer"}
// agent 的输入框里留着字，再粘贴会接在它后面；终端可以先清掉再查一次
{"ready": false, "reason": "draft"}
// agent 自己说在等回答（提示框或对话框开着），这时回车就是回答
{"ready": false, "reason": "waiting"}
// 要发送，agent 自己说在运行
{"ready": false, "reason": "running"}
// 要中断，agent 自己说没在运行
{"ready": false, "reason": "idle"}
// 带 images 时：输入框里的图片占位还不到这么多个（agent 还在读图），或者认不出输入框
{"ready": false, "reason": "images"}
```

- `session`：按 `chat.prompt` 的规则，读的也是 `=<session>:`，即这个会话当前窗口的当前窗格：attach 着的客户端粘贴进的就是它。不合规则回 `invalid_params`，不存在回 `not_found`。
- `interrupt` 省略或为 `false` 时检查发送，为 `true` 时检查中断。`agent` 必须支持对应能力（`proto.Agents` 的 `ChatSend` 或 `ChatInterrupt`），否则回 `unsupported`。Claude、agy、Codex 支持两者（Codex 的中断看下面的"Codex 的运行行"，ADR-0098）。
- `images`（可选）：发送途中用，这次发送已经粘贴进去的图片路径个数，省略或 0 时是发送前的检查。给了就不查 `composer` 和 `draft`（框里本来就是这次贴的东西，GIF 的说明还会把 agy 的光标藏起来；ADR-0063），改为数输入框里的图片占位：至少有这么多个才 `ready`，不够、或者认不出输入框都报 `images`。只有 `proto.Agents` 的 `ChatImageWait` 为真的 agent 能给（Claude、agy），否则回 `unsupported`；和 `interrupt` 一起给、负数或超过 20（一条消息的附件上限，ADR-0025）回 `invalid_params`。
- `reason`：只在 `ready` 为 `false` 时给。几种情况同时成立时按 `inMode`、`noAgent`、`background`、`waiting`/`running`/`idle`、`composer`、`draft`、`images` 的顺序报第一个。终端不认识的值按不能发处理，`ready` 为 `true` 又带了 `reason` 也一样。
- **agent 的自述状态**（ADR-0034、0061、0090）：前台确认之后，按 §6.5 读这个 agent 的 `state`；声明按屏幕读状态的 agent（agy）在发送和中断时都取本次屏幕；agy 的 `waiting` 为 `subagent` 时按它下面的输入框算（§6.5，ADR-0110）。读到了才检查：发送要 `idle`，否则报 `waiting` 或 `running`；中断要 `running`，否则报 `waiting` 或 `idle`。按屏幕读状态的 agent 在中断时若屏幕认不出状态（如未信任目录框、`/model` 面板），同样报 `idle`，绝不放行 `Escape`（未信任目录框上按 `Escape` 会让 agy 直接退出，S33）。不按屏幕读状态的 agent 读不到（不记、版本不认识）就不检查，照旧只靠终端那边的 hook 状态。这一步在服务器上、紧挨着粘贴之前，比终端手里的状态新：终端的状态最多晚一次轮询，hook 还可能漏。
- **判断**：一次 tmux 调用读 `#{pane_pid} #{pane_in_mode} #{pane_dead}`。在模式里报 `inMode`；窗格已退出报 `noAgent`。然后从 `pane_pid` 往下按 §6.5 找最近的 agent（和快照的 `agent` 同一套规则，只扫这个窗格），找不到或种类不是 `agent` 报 `noAgent`。扫描中消失的进程跳过；它前面的进程读不到命令行时，后面找到的 agent 不能确定是最近的，回 `internal_error`。最后比较 `/proc/<pane_pid>/stat` 的 `tpgid`（窗格终端的前台进程组）和 agent 的 `pgrp`，相等才 `ready`，否则报 `background`。agent 经包装器启动时，包装器和 agent 通常在同一个进程组，包装器自己调 `tcsetpgrp` 把 agent 放到前台时也相等。
- **Codex 的输入框**（0.167.0 实测）：发送时，同一次 tmux 调用取窗格尺寸、光标位置和可见性，以及带样式的当前屏幕。适配器必须认出光标行的加粗输入标记和灰显占位文字才放行。看不到光标、存在草稿、开着菜单或认不出样式都回 `composer`。屏幕不进日志、错误信息和结果。
- **Codex 的运行行**（0.170.0 实测，S34，ADR-0098）：Codex 不记自己的状态，发送、中断、立即发送和撤回要知道它在不在运行时看屏幕。光标可见，按上一条认出光标处的输入框（空的，或者 §6.20 的"输入框里是这次的字"），从输入框首行往上，跳过空行和待发队列的几行（§6.13 Codex 的 `queue` 来源里的两种标题行、`↳` 项和续行、`shift+←` 那一行），以及紧挨在运行行下面、以 `  └ ` 开头的说明行和它下面缩进四格的续行（0.172.0 压缩时是 `  └ Making room to continue.`，S44 第 3 级），第一个非空行是"`• `、不空的标题、空格、`(`、用时、` • esc to interrupt)`"，后面是行尾或者 ` · ` 接别的（后台终端的提示），就是在运行。用时是 `<秒>s`、`<分>m <秒>s` 或 `<时>h <分>m <秒>s`（有时就有分，`1h 2s` 不认）；标题随 Codex 的进展变（默认 `Working`），不比内容。认不出就算不在运行。认出了运行行，它和输入框之间却有别的行（不是空行、两种标题行、标题下面的 `↳` 项和续行、`shift+←` 那一行、运行行下面的说明行和续行，或者项不在标题下面）时，整个屏幕当作认不出：发送、中断、立即发送、撤回都不按键，报 `composer`（同认出了提示框），订阅的 `queue` 为空。发送时在运行报 `running`（§6.20 带了 `running` 参数的除外）。带 `interrupt` 时：认不出光标处的空输入框报 `composer`（可能开着提示框，Esc 在批准框上是拒绝），不在运行报 `idle`，否则 `ready`。只看纯文本，屏幕不进日志。
- **agy 的输入框**（1.5.9 实测，S25，ADR-0061）：发送只在肯定认出空输入框时放行，使用整屏带 SGR 的行、列数和光标位置、可见性；任一条件不满足回 `composer`：

  - 光标可见，`cursor_x` 为 2（tmux 从 0 数，即 `> ` 之后的第一格），`cursor_y` 是输入框的首行；
  - 取夹着光标所在行的两条整行宽的 `─`，中间只有这一行（历史里的分隔线比窗格窄，120 列时 60、60 列时 57，不会被认成边线）；后台任务行及其下面的第三条整行宽的线在输入框下沿之外，不影响空输入框的判断；
  - 首行以有色、非粗体的 `>` 开头（历史里用户消息的回显是粗体的 `>`）；
  - `>` 之后没有默认前景色的可见字符（草稿和粘贴折叠出的 `[Pasted text #N …]` 是默认前景色）；有色的文字只能是占位提示，所以它不能以 `/` 或 `@` 开头（认出的斜杠命令也是有色的，光标可以被 Home 放回第 2 列）；
  - 下沿之下没有补全的弹层（紧跟的候选行和 `Navigate` 提示行）；
  - 上面没有转圈行（§6.5 的 `running`）。
  颜色只分"默认前景"和"有色"、"粗体"和"非粗体"，不比颜色值（随主题变）。带 SGR 的行逐行从默认样式解析（tmux 的行尾不复位，跨行延续的样式会被当成默认色，方向是不放行）；Claude 现有的样式行解析提成共用的，加上粗体。
  有草稿不清：agy 不声明 `ChatClear`，提示回终端处理。手动键入 `!` 的 shell 模式首行是粗体的 `!`，不能认成输入框；粘贴的 `!x` 照常交给模型，`!` 不进保留前缀。

- **Claude 的输入框**（2.1.322、2.1.323 实测）：发送时同样取光标位置和带样式的屏幕（不看 `cursor_flag`：2.1.322 自己画反显的光标，它是 0；2.1.323 是 1）。从光标行往上找到以 `❯` 加一个不换行空格开头的那一行，它上面一行和输入框下面一行都得是整行的 `─`；中间各行去掉两格前缀就是输入框的内容。上面那行可以嵌一段标签（Ink 的边框文字，只画在上边框）：两边各至少一个 `─`，标签以空格开头和结尾，整行仍是窗格的宽度，U+1100 以后的字符按一格或两格算（tmux 打印宽字符只占一个字符）。2.1.323 开着 ultracode 时右端是 ` ultracode `，会话有名字时右端是名字，翻历史时左起第四格是 ` History 3/12 `；2.1.319 起就有这些标签。内容里有不是灰显（SGR 2）的可见字符，就报 `draft`（反显（SGR 7）的一格后面紧跟灰显的字时，它是 Claude 画在占位文字上的光标，不算字：2.1.330 排了消息之后占位是 `Press up to edit queued messages`，首字母反显、其余灰显；有字时光标是字后面反显的空格，或者字中间反显、后面不灰显的一格）：还没出字就被打断的那句话会被 Claude 放回输入框，用户也可能在终端里打过字，这时粘贴会接在后面。只有灰显的字是 Claude 给的建议，算空。认不出输入框（别的输入模式、样式变了）不报，照旧放行：宁可接在后面，也不新添一种发不出去的情况。例外是 `!` 模式（ADR-0050）：两条线中间第一行以 `!` 开头时报 `composer`，不论里面有没有字，这时发出去的文字会被当成 shell 命令执行。读回的屏幕不是窗格那么多行时也报 `composer`：排除不了 `!` 模式。光标在窗格外只是找不到输入框（不报草稿），`!` 模式照样按整屏查。
- **Claude 的图片占位**（`images`，2.1.322、2.1.323 实测，ADR-0042）：按上一条找到输入框，把各行去掉两格前缀、去掉灰显（SGR 2）的字，行与行之间用一个空格接起来（占位里有空格，可能折在两行），数 `[Image #<数字>]` 出现了几次。粘贴有效图片的路径后，Claude 先读完图片才在光标处插入占位，期间输入框里什么都不显示（6 MB 的截图约 2.4 秒）；文件不是有效图片时，路径立刻作为文字插入。所以不等占位就粘贴正文、按回车，正文会先发出去，图片晚到，落进下一条的输入框。认不出输入框时报 `images`，和上一条相反：放行的后果是丢图，宁可让发送停下、交给用户在终端里处理。
- **agy 的附件行**（`images`、`draft`，1.5.9 实测，ADR-0063）：单独粘贴的图片路径不留在输入框里，变成输入框上边线紧上方的一行。从光标所在行往上，找第一条下一行以 `>` 开头的整行宽的 `─`，就是上边线（GIF 的说明把光标藏在下边线上时也这样找）。看它紧上方的一行（去掉样式和行尾空格）：以 `  ▸ 📎 <N> media attached` 开头、后面是空白或行尾时是 N 个（一个时后面跟着 `(file, 123 B, image/png)`，窄窗格在右边截断）；是 `  (ctrl+o to collapse)`（Ctrl+O 展开了）时往上最多 64 行找 `  ▾ 📎 <N> Media(s) attached`，中间每行都以四个空格开头、不空；都不是时 0 个。找不到上边线、上边线在屏幕第一行（看不到上面）、以 `  ▸ 📎` 或 `  ▾ 📎` 开头却读不出数、是被窄窗格截短的 `  (ctrl+o to collapse)`（去掉末尾的 `…` 后是它的前缀，至少到 `  (ctrl`）、展开的形状对不上，都算认不出。没有附件时这一行一般是空行，中断之后可以是历史的最后一行（`  ⎿  Interrupted …`）；已发消息下面的 `  ▸ 📎 1 image(s) …` 不会紧挨着上边线。附件行在粘贴后 40～60 ms 内出现（8.6 MB 的 PNG 也一样），等它是为了确认 agy 收下的是附件：文件不存在、扩展名它不认时路径留作文字。发送前（不带 `images`）认出空输入框之后，附件行有附件或认不出都报 `draft`：用户在终端里贴了还没发的附件会随这条一起发出。agy 没有 `ChatClear`，回终端发出或按 Esc（Backspace、Ctrl+U、`/clear` 都去不掉它）。
- **终端怎么等**：附件的路径以 agent 收作图片的扩展名结尾（`AgentSpec.ChatImageNames`，不分大小写：Claude 是 `.png`、`.jpg`、`.jpeg`、`.gif`、`.webp`，agy 另有 `.bmp`、`.tif`、`.tiff`、`.svg`，它的附件行把这些一起数；不看本机解码的结果，缩略图可能比上传完成得晚）并且 agent 有 `ChatImageWait` 时，粘贴它的路径之后不再固定等 50 ms，而是每 150 ms 调一次 `chat.ready`，`images` 是到这里为止粘贴的图片个数，直到 `ready`，再走下一步。报 `images` 就接着等，从粘贴起最多 20 秒；别的原因、调用失败或超时，余下的粘贴和回车都不做，状态行提示用户去终端看输入行；正文还没粘贴的话放回 Chat 的输入框（框里没有新写的字时）。
- **清掉草稿**：`proto.Agents` 的 `ChatClear` 是这个 agent 清空输入框的按键（Claude 是 Ctrl+C：有字时清空，可以用 Ctrl+Y 找回；空的时候按一次只出一行提示）。终端收到 `draft` 时发一次这个按键，等 200 ms 再查一次，仍是 `draft` 就按发不出去处理。同一个会话 3 秒内只清一次：连按两次 Ctrl+C 会让 Claude 退出。没有 `ChatClear` 的 agent 收到 `draft` 按 `composer` 处理。
- 查完到文字到达之间 agent 仍可能退出、切换窗格或改变输入目标。终端在粘贴后、按回车前再次检查自己手里的状态。
- 服务器没有 tmux 时回 `unsupported`；别的 tmux 失败、读不了 `/proc` 回 `internal_error`，错误信息是固定的英文短句。

### 6.16 `chat.models`

Chat 的模型选择器打开时读取模型目录。没有对应的 CLI。Codex 绑定订阅；第一条消息之前没有订阅，按窗格读（ADR-0082）。Pi、OpenCode、agy 读取当前前台窗格，见 ADR-0079 和下面的 agy 一节（ADR-0090）。

```jsonc
// chat.models params
{"subscriptionId": "cs_1", "session": "ph-web-1"}
// chat.models result
{"models": [{"id": "gpt-6.1-sol", "name": "GPT-6.1-Sol", "efforts": ["low", "medium", "high", "xhigh", "max", "ultra"], "defaultEffort": "low", "tiers": ["priority", "ultrafast"]}]}
// Codex 第一条消息之前：按窗格读，带状态行上的当前型号
{"session": "ph-web-2", "agent": "codex"}
{"models": [{"id": "gpt-6.1-sol", "name": "GPT-6.1-Sol", "efforts": ["low", "medium", "high", "xhigh", "max", "ultra"], "defaultEffort": "low", "tiers": ["priority"]}], "current": {"id": "gpt-6.1-sol", "name": "GPT-6.1-Sol", "effort": "high", "speed": "priority"}}
// Pi：活动记录可以尚未落盘
{"session": "ph-web-1", "agent": "pi", "transcriptPath": "/home/u/.pi/agent/sessions/proj/one.jsonl"}
{"models": [{"id": "local/smart", "name": "Smart", "efforts": ["off", "high"]}], "current": {"id": "local/smart", "name": "Smart", "effort": "high"}, "binding": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
// OpenCode 首页按 TUI 的 PID 绑定，只读当前值时不取目录
{"session": "ph-web-1", "agent": "opencode", "agentPid": 123, "currentOnly": true}
```

- Pi 和 OpenCode 给 `agent` 并省略 `subscriptionId`。Pi 带活动记录的绝对路径。OpenCode 在已有会话带 `agentSessionId`，首页带 `agentPid`。成功时给完整的 `current` 和 由 64 个小写十六进制字符组成的 `binding`，后者绑定本次读到的窗格、对话和选择。Pi 还绑定扩展代次与叶节点。`currentOnly: true` 只要当前值，`models` 为空数组。无法验证时可以带 `reason`。已有 OpenCode 会话里 TUI 有尚未提交的模型选择，与服务端持久值不同时用 `modelConflict`，这时仍给 TUI 当前的选择作 `current`，连同 `binding` 和（不是 `currentOnly` 时）目录，客户端可以按 §6.23 采用它（ADR-0080）。
- 进程内目录只投影 `provider/model` 标识、名称和该模型的档位。标识至多 256 字节，显示名最多 64 字节，档位最多 32 个，每项至多 64 字节。标识和档位不得有空白、控制字符或格式控制符。最多返回 512 个模型，在预算内优先保留当前项。Pi 优先列出当前 scope，未设 scope 时读取可用目录。OpenCode 按 location 取目录，变体使用项目定义的 ID。首页在插件能换型号时（附录 B）列出完整目录，否则只列当前型号（ADR-0080）。当前值缺少 effort 表示 OpenCode 的默认变体。
- Codex 的 `subscriptionId` 必须是存在的 Chat 订阅。不存在或已结束回 `not_found`，其它 agent 回 `unsupported`。`session` 按 `chat.ready` 的格式校验，serve 只查这个 tmux 会话当前窗格，按 §6.15 确认前台是 Codex。没有可用的前台 Codex 时返回空 `models`。
- Codex 第一条消息之前没有记录和订阅，可以给 `agent: "codex"` 并省略 `subscriptionId`（ADR-0082），不能带 `transcriptPath`、`agentSessionId`、`agentPid`，可以带 `currentOnly`。serve 同样只查当前窗格、确认前台是 Codex，没有就返回空 `models`、不带 `current`。配置目录取这个 Codex 进程环境（`/proc/<pid>/environ`）里的 `CODEX_HOME`，必须是绝对路径；没有就是它环境里 `HOME` 下的 `.codex`；两者都没有时只试下面的内置目录。目录的来源和规则同订阅的形式。
- 按窗格读时结果可以带 `current`，取自屏幕上的状态行：光标可见、输入框是空的（§6.15 的 `ChatComposer`）时，输入框那一行下面 3 行之内第一行非空的文字，去掉行首空格，取第一个 ` · ` 之前的部分（没有就是整行）。它以空格加 `fast`、`ultrafast` 或 `flex` 结尾时，这是速度（S37）：先去掉它，`fast` 记作 `priority`，`ultrafast` 原样，`flex` 不记；没有这个词是 `standard`。剩下的以最后一个空格分开名字和等级。等级是 §6.13 的 Codex 等级之一、名字等于目录里某一项的 `name` 或 `id` 时，`current` 是那一项的 `id`、`name`（目录有的话）、这个等级和速度（`flex` 时不带 `speed`，ADR-0103）。读不出来（状态行里没有型号、输入框不空、目录读不到、对不上）就省略。不给 `binding`、`reason`：切换由前台的 Codex 判断，不需要绑定。`currentOnly` 时照样读目录来对名字，只是 `models` 为空数组。状态行的写法见附录 B。
- 首选订阅记录对应的 Codex 配置目录下的 `models_cache.json`。它必须是当前用户拥有的常规文件，末段不得是符号链接。缓存不可用时，如果服务器 PATH 中的 `codex` 或 `$HOME/.local/bin/codex` 与前台进程的可执行文件是同一个文件，就在隔离目录里运行 `debug models --bundled`，限时 2 秒。该调用只取内置目录。找不到目录时返回空 `models`。使用自定义目录 `model_catalog_json` 的会话由前台 Codex 判断选择是否可用。
- 目录最多读取 4 MiB。只返回 `visibility` 为 `list` 的项目，按 `priority` 从小到大排序，相同优先级保留目录顺序，最多 64 项。`id` 为 1–128 字节的 ASCII 字母、数字及 `._:/-`，首字节必须是字母或数字，作为 `/model` 的单个参数使用。`name` 是最多 64 字节的不可信显示文字，可省略。`efforts` 按目录顺序返回受支持的等级，去重且至少有一项；`defaultEffort` 只有在 `efforts` 里时才返回。`ultra` 在列表里和其它等级并列。`tiers` 是标准以外这个模型支持的服务等级，取法和格式同 §6.27（`service_tiers[].id`，按目录顺序，0–8 项，每项 1–32 字节的 `[a-z_]`），一档都没有或读不到时省略（ADR-0103）；终端只认 `priority`、`ultrafast`。
- 不把目录的其它字段、外部命令输出或路径写进日志和错误。终端显示前清洗 `name`，按协议验证模型 ID 和等级后再生成 `/model` 命令。

```jsonc
// OpenCode 首页，插件能换型号时列出完整目录（ADR-0080）
{"session": "ph-web-1", "agent": "opencode", "agentPid": 123}
{"models": [{"id": "local/smart", "name": "Smart", "efforts": ["fast"]}, {"id": "local/deep", "name": "Deep", "efforts": []}], "current": {"id": "local/smart", "name": "Smart", "effort": "fast"}, "binding": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
// 已有会话里两端不一致：仍给 TUI 当前的选择
{"session": "ph-web-1", "agent": "opencode", "agentSessionId": "ses_7b1", "currentOnly": true}
{"models": [], "current": {"id": "local/deep", "name": "Deep"}, "binding": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", "reason": "modelConflict"}
```

**agy**（ADR-0090 第 2 条，ADR-0100 第 7 条）。和 Pi、OpenCode 一样读当前前台窗格，三条 `Orchestrator` 预设在目录里合成一项，选中它时另有 Planner、Executor 两组候选；结果另带 TUI 的模式。

```jsonc
// agy：有记录时带记录
{"session": "ph-web-3", "agent": "agy", "transcriptPath": "/home/u/.gemini/antigravity-cli/brain/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b/.system_generated/logs/transcript_full.jsonl"}
{"models": [{"id": "gemini-4-neon", "name": "Gemini 4 Neon", "efforts": ["low", "medium", "high", "xhigh"]}, {"id": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen", "efforts": ["low", "medium", "high", "xhigh"]}, {"id": "orchestrator", "name": "Orchestrator", "efforts": []}, {"id": "claude-opus-5-5", "name": "Claude Opus 5.5", "efforts": ["low", "medium", "high"]}, {"id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "efforts": ["low", "medium", "high"]}, {"id": "gpt-oss-120b", "name": "GPT-OSS 120B", "efforts": ["medium"]}], "current": {"id": "gemini-4-neon", "name": "Gemini 4 Neon", "effort": "high"}, "binding": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", "mode": "auto", "orchestrator": {"planners": [{"id": "gemini-4-neon", "name": "Gemini 4 Neon", "efforts": ["low", "medium", "high", "xhigh"]}, {"id": "claude-opus-5-5", "name": "Claude Opus 5.5", "efforts": ["low", "medium", "high"]}], "executors": [{"id": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen", "efforts": ["low", "medium", "high", "xhigh"]}, {"id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "efforts": ["low", "medium", "high"]}]}}
// 第一条消息之前没有记录，按进程认；只读当前值，处在 Orchestrator 时带两个角色
{"session": "ph-web-3", "agent": "agy", "agentPid": 4321, "currentOnly": true}
{"models": [], "current": {"id": "orchestrator", "name": "Orchestrator", "planner": {"id": "gemini-4-neon", "name": "Gemini 4 Neon", "effort": "medium"}, "executor": {"id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "effort": "high"}}, "binding": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "mode": "plan"}
// 目录还没读过：先回 unknown，serve 在后台读，下一次就有
{"models": [], "reason": "unknown"}
```

- **目标**：给 `agent: "agy"`，省略 `subscriptionId`。有记录时带 `transcriptPath`（§5.2 的 agy 记录路径），第一条消息之前没有记录，改带 `agentPid`（§6.5 快照里这个窗格的 agy 进程），两者恰好给一个，不带 `agentSessionId`。serve 按 §6.15 只查这个会话的当前窗格，前台要是 agy；带 `agentPid` 时它要等于前台 agy 的 pid，带 `transcriptPath` 时这个进程按 §6.5 读出的记录要是它（读不出会话的也算不符）。对不上回空 `models` 和 `reason: "changed"`。
- **目录**：按 §6.27 的 agy 规则读 `agy models`（同样的限时、输出上限、合成系列、名字去掉档位括号），可执行文件另要和前台 agy 进程的 `/proc/<pid>/exe` 是同一个文件（设备号和 inode 相同），否则不跑、当作读不到；家目录取这个进程环境（`/proc/<pid>/environ`）里的 `HOME`，配置根是它下面的 `.gemini`。读到的非空目录按配置根加可执行文件（设备号、inode、大小、修改时间）在 serve 的内存里记 10 分钟，这期间不再跑。读目录时绝不往窗格发键。目录不在内存里时，`currentOnly` 和打开选择器都不等它：serve 在后台开始读（同一个键同时只读一份），这次回空 `models`、不带 `current`，`reason: "unknown"`；客户端照常过 3 秒再读。
- **合成 `Orchestrator`**：目录里名字是 `Orchestrator` 或以 `Orchestrator (` 开头的项（agy 1.5.15 有三条，id 以 `gemini-pro-orchestrator` 开头）合成一项 `{"id": "orchestrator", "name": "Orchestrator", "efforts": []}`，放在第一条出现的位置，别的项按 §6.27 的顺序。
- **`orchestrator`**：目录里有 `Orchestrator` 时给。`planners`、`executors` 各是目录里的若干项（同一项原样带 `id`、`name`、`efforts`），按下面的来源取，去掉重复，各至多 16 项：
  - serve 驱动过这个配置根、这个可执行文件的 `Switch Model` 面板（§6.23）时，用那次在面板上逐个看到的名字，按面板的顺序，对得上目录里某项 `name` 的才要。记在内存里，同目录的生存期。
  - 没驱动过时从目录推：合成前的 `Orchestrator (<X>)` 各取一个 `<X>`，名字以空格加 `<X>` 结尾的项是 Planner；`id` 以 `claude-opus` 开头的也是 Planner。`id` 以 `-hydrogen` 结尾或以 `claude-sonnet` 开头的是 Executor。
  - 当前配着的 Planner、Executor（下面读当前值的第 3 步）对得上目录里的项时一定在里面。
- **`efforts`**：agy 的项可以是空数组（单档的型号和 `Orchestrator`），没有 `defaultEffort`。
- **`current`**，按顺序：
  1. **底栏**：窗格的最后一行去掉行尾空白，取最后一处两个以上空格之后的文字（底栏靠右；左边是 `? for shortcuts`、`esc to cancel` 之类的提示）。按 ` · ` 分段；第一段是 `auto`、`plan`、`accept-edits` 之一时是模式，去掉。剩下的：`Orchestrator · <名字> · <档位>` 是协调者，Planner 是这个名字和档位；`<名字> · <档位>` 是普通型号；只有 `<名字>` 时，名字以空格加括号括起的档位结尾（`GPT-OSS 120B (Medium)`）就把括号拆成档位，否则没有档位。档位比较不分大小写，回小写。这一行是 Phroura 的状态栏包装打出来的（§7.5，格式相同）或者用户自己的状态栏时照样按这个读：名字对不上目录里的项（`Orchestrator` 除外）就当没读到。
  2. **普通型号**：名字等于目录里某一项的 `name`，档位为空或在它的 `efforts` 里时，`current` 是 `{"id", "name", "effort"}`。
  3. **协调者**：再读 `<配置根>/antigravity-cli/settings.json`（当前用户拥有的常规文件，末段不跟随符号链接，最多 256 KiB）的 `orchestrator.planner`、`orchestrator.executor`，各是 `<名字> (<档位>)` 形式的字符串；没有这一项、读不了或格式不对时，取 agy 的缺省 `Gemini 4 Neon (XHigh)`、`Gemini 4 Hydrogen (XHigh)`。Planner 以底栏为准，Executor 取文件的。`current` 是 `{"id": "orchestrator", "name": "Orchestrator", "planner": {…}, "executor": {…}}`，两个角色各是 `{"id", "name", "effort"}`：名字对得上目录里的项时带它的 `id`，对不上省略 `id`，档位不认识时省略 `effort`。
  4. 底栏没读到（窗格太窄截掉了、TUI 还没画出来）时不带 `current`，回 `reason: "unknown"`。记录里的型号不用来补：协调者模式下记录只写 Planner 的单模型名（S33），会把协调者冲掉。
- **`mode`**（可选）：底栏第一段的模式；没有时看输入框（§6.5 的认法）里的灰色占位：以 `Auto mode:`、`Plan mode:`、`Accept-edits mode:` 开头的分别是 `auto`、`plan`、`accept-edits`。都没有时省略（`default` 不报）。客户端只在 `plan`、`accept-edits` 时显示（ADR-0100 第 7 条），不认识的值不显示。
- **`binding`**：有 `current` 时给。serve 对下面这串字节算 SHA-256，64 个小写十六进制字符：`agy`、窗格的 `pane_id`、前台 agy 的 pid、它的 starttime（`/proc/<pid>/stat` 第 22 个字段）、§6.5 读出的会话 ID（没有为空）、`current` 的 `id`、`effort`，协调者时再加两个角色的 `name`、`effort`，各项之间用 `\n` 分隔。模式不算在里面。
- 目录项、名字和底栏文字都是不可信文本，终端显示前清洗。命令输出、路径、屏幕和设置文件的内容不进日志和错误。

### 6.17 `chat.image`

取 Chat 里一条工具结果（ADR-0039）或一条用户消息（ADR-0041）带的图片，也就是 agent 当时收到的那张。图片可能超过 §4.1 的单条上限，所以分块取。没有对应的 CLI，agent 调不到。

```jsonc
// chat.image params：第一块
{"subscriptionId": "cs_1", "offset": 45100, "toolId": "toolu_03", "image": 0}
// 接着要后面的部分
{"subscriptionId": "cs_1", "offset": 45100, "toolId": "toolu_03", "image": 0, "from": 524288}
// 用户消息的图片：省略 toolId，offset 是那条 user 行的
{"subscriptionId": "cs_1", "offset": 31024, "image": 0}
// chat.image result：data 是从 from 起最多 512 KiB 的字节，标准 base64（带填充）；这里的 data 截短了
{"mediaType": "image/png", "size": 612330, "from": 0, "data": "iVBORw0KGgo="}
```

- `subscriptionId` 必须是这个 serve 上的活订阅，读的是订阅打开的那个文件；不存在、已结束或文件还没出现回 `not_found`。
- `offset` 是 `chat.rows` 里那条 `toolResult` 或 `user` 的 `offset`，必须是行首且小于文件大小，否则回 `invalid_params`；从这里到下一个 `\n` 是一条完整的记录行（没写完的行回 `not_found`），超过 16 MiB 回 `too_large`。`toolId` 给出时是那条结果的 `toolId`，1–128 字节（和行里 `toolId` 的上限相同），取这条结果的图片；省略（或为空字符串）时取这一行用户消息的图片。`image` 是第几张（从 0 起），按那一行 `images` 的数法数。`from` 省略为 0，≥ 0。
- **工具结果的图片**，适配器在这一行里找：Claude 是 `type` 为 `user` 的记录，`message.content` 里 `tool_use_id` 等于 `toolId` 的 `tool_result`，它的 `content` 数组里 `source.type` 为 `base64` 的 `image` 块，`source.media_type` 是类型；Codex 是 `response_item` 里 `type` 为 `function_call_output` 或 `custom_tool_call_output`、`call_id` 等于 `toolId` 的记录，`output` 数组里 `image_url` 以 `data:` 开头的 `input_image`，`data:<类型>;base64,` 之后是数据。不读服务器上的同名文件。找不到这一条、没有第 `image` 张、数据不是合法的 base64 或解码后为空，都回 `not_found`。远程地址的图片不取，也不计数。
  - agy（ADR-0090 第 7 条，ADR-0106）的图片不在记录里，在文件里：这一行要是 `type` 为 `GENERIC`、`step_index` 等于 `toolId` 去掉开头的 `s` 的记录，按 `toolResult` 行 `images` 的数法数 `media`，取第 `image` 张的 `uri`。`uri` 去掉开头的 `file://`（没有也收）后要是干净的绝对路径，最后一段匹配 `^[0-9A-Za-z][0-9A-Za-z._-]{0,254}$`，往上依次是 `media`、`logs`、`.system_generated`、`<id>`，`<id>` 等于订阅的记录所在对话的目录名。serve 不打开 `uri` 这个路径，而是打开订阅的记录旁边的 `media/<最后一段>`：配置目录经过符号链接或假的 HOME 时，`uri` 的前缀可能和订阅的路径不同。最后一段不跟随符号链接，必须是当前用户拥有的常规文件。不满足或不存在回 `not_found`，超过 20 MiB 回 `too_large`；类型按文件开头的字节认（同下面 Codex 的 `local_image`），不看 `mime_type`，认不出回 `unsupported`。每块只读文件头和这一块的字节，路径不进日志和错误信息。
- **用户消息的图片**，按 `user` 行 `images` 的数法数到第 `image` 张：
  - Claude 是 `type` 为 `user` 的记录，`message.content` 数组顶层（不进 `tool_result`）`type` 为 `image` 的块，按出现的顺序；排队的消息（`type` 为 `attachment`、`attachment.type` 为 `queued_command`、`commandMode` 为 `prompt` 或 `task-notification`）看 `attachment.prompt` 数组。这一块 `source.type` 为 `base64` 时取 `source.data`，`source.media_type` 是类型；别的来源回 `not_found`。
  - Codex 是 `event_msg` 里的用户消息：`item_completed` 的 `item.type` 为 `UserMessage` 时，`item.content` 里 `type` 为 `image` 或 `local_image` 的块按出现的顺序；旧记录的 `user_message` 先数 `images` 再数 `local_images`，只数字符串元素。`image` 取 `image_url`（旧记录是字符串本身），以 `data:` 开头时按上面的 data URL 解，别的回 `not_found`。`local_image` 取 `path`（旧记录是字符串本身）：记录里只有路径，serve 读服务器上的这个文件（ADR-0041）。路径必须是合法 UTF-8、无控制字符、最长 4096 字节、以 `/` 开头且 `path.Clean` 后不变；打开后必须是常规文件（符号链接按目标算）。不满足、不存在、读不了都回 `not_found`，超过 20 MiB 回 `too_large`；类型按文件开头的字节认（PNG、JPEG、GIF、WebP），认不出回 `unsupported`。每块只读文件头和这一块的字节。
  - agy 是 `type` 为 `USER_INPUT` 的记录，按 `user` 行的数法数 `media`，取那一项的 `uri`：agy 把用户发的图片复制到这段对话的 `brain/<id>/.user_uploaded/` 下，`uri` 是这个副本的绝对路径（没有 `file://`）。所在目录不叫 `.user_uploaded` 时回 `not_found`；别的规则和读法同 Codex 的 `local_image`。读到的类型以文件开头的字节为准，不看 `mime_type`（ADR-0063）。
  - 这一行不是用户消息、没有第 `image` 张、数据不是合法的 base64 或解码后为空，都回 `not_found`。
- `mediaType` 只能是 `image/png`、`image/jpeg`、`image/gif`、`image/webp`（大小写不敏感，返回小写），别的回 `unsupported`。解码后超过 20 MiB 回 `too_large`。
- `from` 必须小于 `size`，否则回 `invalid_params`。`data` 是第 `from` 到 `min(from + 524288, size)` 个字节；终端从 0 开始，每次用上一块的 `from` 加它的长度接着要，直到 `size`。块之间 `mediaType` 或 `size` 变了就放弃这张。
- serve 每次重新读这一行（和 Codex 的 `local_image` 文件），不缓存。图片和记录的其它内容一样不进日志、不写磁盘、不进错误信息（不变量 3），`local_image` 的路径也不进；对终端是不可信数据，解码前按 DESIGN §9.11.4 的上限检查尺寸。

### 6.18 `chat.turnChanges` / `chat.turnFile`

右栏的"上一轮"（ADR-0040）：一个回合改过的文件，从回合开始前的内容到现在的内容。两个方法和 `git.changes`、`git.fileVersions` 对应：一个列文件和增删行数，一个给一个文件的两边。回合开始前的内容从记录推出来，不读 git，也不写任何东西。没有对应的 CLI，agent 调不到。

```jsonc
// chat.turnChanges params：files 是回合改过的文件，changes 是改它的那些调用的 toolResult 行，按记录的顺序
{"agent": "claude", "record": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "file": "2049:1837", "files": [{"path": "/home/u/proj/main.py", "changes": [{"offset": 45100, "toolId": "toolu_03"}, {"offset": 46020, "toolId": "toolu_05"}]}, {"path": "/home/u/proj/style.css", "changes": [{"offset": 47800, "toolId": "toolu_07"}]}, {"path": "/home/u/proj/logo.png", "changes": [{"offset": 48100, "toolId": "toolu_08"}]}, {"path": "/home/u/proj/notes.md", "changes": [{"offset": 48900, "toolId": "toolu_09"}]}]}
// chat.turnChanges result：和 files 一一对应，顺序相同
{"files": [{"path": "/home/u/proj/main.py", "status": "modified", "additions": 3, "deletions": 3}, {"path": "/home/u/proj/style.css", "status": "added", "additions": 28, "deletions": 0}, {"path": "/home/u/proj/logo.png", "status": "modified", "binary": true}, {"path": "/home/u/proj/notes.md", "status": "unknown"}]}
// chat.turnFile params：一个文件，path 和 changes 同上
{"agent": "codex", "record": "/home/u/.codex/sessions/2026/11/12/rollout-2026-11-12T09-00-00-0199.jsonl", "file": "2049:2210", "path": "/home/u/proj/main.py", "changes": [{"offset": 9120, "toolId": "exec-0199a1b2-0000-4000-a000-000000000001:0"}]}
// chat.turnFile result：old 是回合开始前，new 是现在，null 是不存在；binary、truncated 同 git.fileVersions
{"old": "def greet():\n    return \"Hello, world\"\n", "new": "def greet(name=\"world\"):\n    return f\"Hello, {name}\"\n", "binary": false, "truncated": false}
// 推不出回合开始前的内容
{"old": null, "new": "x = 1\n", "binary": false, "truncated": false, "unknown": true}
```

- `agent` 必须是支持 Chat 的 agent，否则回 `unsupported`。`record` 是 `chat.subscribe` 的 `path`，检查相同：绝对路径、`path.Clean` 后不变、是这个 agent 的记录（适配器认可的路径），否则回 `not_found`。`file` 是 `chat.rows` 给的文件标识；记录不存在、或现在打开的文件标识不同（被换掉了），回 `not_found`。
- `files` 1–200 个，`path` 不重复；每个 `path` 是绝对路径、`path.Clean` 后不变；`changes` 1–256 条，`offset` ≥ 0，`toolId` 1–128 字节。不合规回 `invalid_params`。`chat.turnFile` 的 `path`、`changes` 规则相同。
- 每条 change 是一条记录行：`offset` 是 `chat.rows` 里那条 `toolResult` 的 `offset`，读法同 §6.17（行首、小于文件大小、到下一个 `\n` 是完整的一行，最长 16 MiB）。和 §6.17 不同，一条 change 找不到或不合规只让这个文件成为 `unknown`，不让整个调用失败。
- **Claude**：`type` 为 `user`、`message.content` 里恰好一个 `tool_result` 且它的 `tool_use_id` 等于 `toolId` 的记录，顶层 `toolUseResult` 是对象、`filePath` 等于 `path`。回合开始前的内容是**第一条** change 的 `toolUseResult.originalFile`：字符串是当时的内容，`null` 是当时不存在。没有这个字段、类型不对、或第一条不符合上面的条件，就是 `unknown`；后面的 change 不读。
- **Codex**：`type` 为 `event_msg`、`payload.type` 为 `item_completed`、`payload.item.type` 为 `FileChange` 的记录；`toolId` 按最后一个 `:` 分成 `item.id` 和序号，序号是 `item.changes` 的键按字典序排好后的第几个（从 0 起，同 §6.13 的 `<id>:<序号>`）。那一项的键等于 `path`，或者它是带 `move_path` 的 `update` 且 `move_path` 等于 `path`。每条都要读，从现在的内容开始从最后一条往前撤销：`add` 之前不存在；`delete` 之前是它的 `content`；`update` 之前是把 `unified_diff` 反着打到之后的内容上（之后的内容不存在就推不出）。反着打时从后往前处理每个 hunk：hunk 的新侧（上下文行和 `+` 行，按 `\ No newline at end of file` 处理行尾）应当从 hunk 头的新起始行开始逐行吻合，换成旧侧（上下文行和 `-` 行）；对不上时在全文里找和新侧吻合、离那一行最近的位置，距离相同的有两处以上、或者一处也没有，就是 `unknown`。任何一条找不到、不合规、`status` 不是 `completed`，也是 `unknown`。改名之前对旧路径的改动算旧路径的，不跟着改名追。
- **agy**（ADR-0090 第 7 条，ADR-0106）：每条 change 的行是 `type` 为 `GENERIC`、`step_index` 等于 `toolId` 去掉 `s` 的结果行，`status` 为 `DONE`。调用本身在步骤号为 p 的 `PLANNER_RESPONSE` 里，是它的第 i 个调用（p+1+i 等于结果的步骤号，同 §6.13 的配对）：serve 从结果行往前找这一行，最多 256 行、16 MiB；没找到时再往后找最多 16 行（较早的记录里有调用晚于结果写入的）。两个方向遇到 `USER_INPUT`（有没有步骤号都算）都停在它前面：那边是别的回合，或者 `/rewind` 收回的、步骤号相同的那一轮；遇到超过 16 MiB 的行也停，认不出它是不是用户消息。调用的工具名、路径参数（`Path`、`TargetFile`，前一个优先）要和 `path` 对得上。从现在的内容开始，从最后一条往前撤销：
  - `edit_file`（`Target`、`Replacement`）：结果文字（去掉开头的 `Created At: `、`Completed At: ` 行）的第一行是 `Made N replacement` 或 `Made N replacements` 开头时，撤销到这一步时的内容里 `Replacement` 恰好在 N 处开始（互相重叠的也各算一处），就把这 N 处都换回 `Target`；重叠时分不出换的是哪几处（`X` 换成 `aa` 后 `aXa` 成了 `aaaa`），也是 `unknown`。`Replacement` 为空、次数不对、结果不是这句，都是 `unknown`。
  - `replace_file_content`（`TargetContent`、`ReplacementContent`）：同上，N 为 1；`AllowMultiple` 为真时 `unknown`。
  - `multi_replace_file_content`（`ReplacementChunks` 数组，每块 `TargetContent`、`ReplacementContent`）：从最后一块往前，每块的 `ReplacementContent` 恰好出现一次就换回，否则 `unknown`。
  - `write_file`（`Content`、`Overwrite`）、`write_to_file`（`CodeContent`、`Overwrite`）：撤销到这一步时的内容要等于写入的内容，否则 `unknown`。`Overwrite` 不为真时，之前不存在；为真时记录里没有旧内容：它前面还有这个文件的 change、而且前一条也是这两种写入时，之前就是前一条写入的内容，否则 `unknown`。
  - 别的工具、找不到调用、参数不是字符串，都是 `unknown`。
- **现在的内容**按 `path` 读服务器上的文件，跟随符号链接（agent 改的是链接指向的文件）：不存在为 `null`；不是普通文件就是 `unknown`。
- **大小和二进制**：同 `git.fileVersions`。一边超过 384 KiB 时这一边不给内容，`truncated` 为真；不是合法 UTF-8 或含 NUL 字节时不给内容，`binary` 为真。`chat.turnFile` 的结果编码后超过 `git.fileVersions` 的上限时，两边都不给，`truncated` 为真。
- **`status`**：`added`（之前不存在、现在存在）、`deleted`（之前存在、现在不存在）、`modified`（两边都存在且内容不同）、`unchanged`（两边相同，或两边都不存在）、`unknown`（推不出回合开始前的内容）。比较内容时每边读到 16 MiB 为止，超过的算不同。
- **`additions`、`deletions`**：按行比较两边，和 `git diff --numstat` 同一口径：按 `\n` 分行，最后一行没有 `\n` 也算一行，只差结尾换行的一行算改了；一边不存在就是空。两个字段总是一起给，只在两边都不是二进制、都没有超过 384 KiB、`status` 不是 `unknown` 时给；比较的代价超过上限（编辑距离超过 4096 行）时也省略。`binary` 只在为真时出现。
- `chat.turnFile` 的 `unknown` 只在为真时出现，这时 `old` 为 `null`，`new` 照常给。
- serve 每次重新读记录行和文件，不缓存。文件内容和记录的其它内容一样不进日志、不写磁盘、不进错误信息（不变量 3）。

### 6.19 `usage.read`

（ADR-0043）终端读各 agent 账号的额度用量，显示在状态条和设置的额度页上（DESIGN §9.21、§11.7，ADR-0096）。每个配置目录一项，同一账号的几个目录由终端合成一个（ADR-0095、0099）。数据只取现成的：Claude 和 agy 的来自 `phroura statusline` 写下的文件（§7.5），Codex 的来自记录。不读凭据，不调用量接口。没有对应的 CLI，agent 调不到。运行 agent 自己的命令才问得到的（agy 的分组和 credits）见 §6.33。

```jsonc
// usage.read params
{"records": ["/home/u/.codex/sessions/2026/11/12/rollout-2026-11-12T09-00-00-0199.jsonl"]}
// usage.read result
{"usage": [
  {"agent": "claude", "home": "/home/u/.claude", "at": "2026-11-12T05:48:24Z",
   "limits": [{"window": 300, "used": 1, "resetsAt": "2026-11-12T10:30:00Z"}, {"window": 10080, "used": 41, "resetsAt": "2026-11-16T19:00:00Z"}]},
  {"agent": "codex", "home": "/home/u/.codex", "at": "2026-11-12T05:40:02Z",
   "limits": [{"window": 10080, "used": 12.5, "resetsAt": "2026-11-16T08:20:00Z"}],
   "credits": {"balance": 9591.35}, "account": "5c1f0e7a92d4b836"},
  {"agent": "agy", "home": "/home/u/.gemini", "at": "2026-11-12T05:47:10Z",
   "limits": [{"window": 300, "used": 0, "resetsAt": "2026-11-12T09:41:22Z"}, {"window": 10080, "used": 8.1, "resetsAt": "2026-11-18T10:14:39Z"}]}
]}
```

**参数。** `records` 可选，是 Codex 的记录路径，最多 16 条。它们来自 hook 和 `sessions.list`，按不可信处理。每条是干净的绝对路径，1–4096 字节，合法 UTF-8，不含 NUL 和控制字符，彼此不重复，否则回 `invalid_params`。不符合 Codex 的活跃记录目录布局（§6.13）的、打不开的（规则同 `chat.subscribe`：不跟随最后一段的符号链接、不在 FIFO 上阻塞、必须是当前用户拥有的常规文件）、读不出用量的，跳过，不报错。

**Codex 的读法。**

- 读记录的最后 1 MiB，文件更小就读全部；不是从文件开头读起时丢掉第一段不完整的行。从后往前找第一行满足下面各条的：顶层 `type` 为 `event_msg`，`payload.type` 为 `token_count`，`payload.rate_limits` 是对象，它的 `limit_id` 为 `"codex"`、`null` 或者没有，并且能取出至少一个窗口。不是 JSON 的行跳过。
- 窗口取自 `rate_limits.primary`、`rate_limits.secondary`，`null` 或不是对象的跳过：`window_minutes` 作为 `window`，`used_percent` 作为 `used`，`resets_at`（Unix 秒）作为 `resetsAt`。格式见下面的结果，三项有一项不合格这个窗口就不要。两个窗口的 `window` 相同时只留 `primary`。不按位置认窗口：Pro 套餐只有 `primary`，是 7 天的。
- `credits` 取自同一行的 `rate_limits.credits`（ADR-0096）：它的 `unlimited` 为 true 时是 `{"unlimited": true}`；否则 `has_credits` 为 true、`balance`（十进制数字的字符串，也接受数）能读成 0–1e12 的有限数时是 `{"balance": <数>}`；`has_credits` 不是 true、字段缺了或格式不对时不带，账号没有 credits。
- `at` 取这一行顶层的 `timestamp`（RFC 3339），不合格就取文件的 mtime。
- `account` 取自同一条记录的第一行（ADR-0099）：读文件开头最多 64 KiB，第一行顶层 `type` 为 `session_meta`，`payload.creator_account_id` 和 `payload.creator_user_id` 都是 1–256 字节、不含 NUL 的字符串时，`account` 是 `creator_account_id`、一个 NUL 字节、`creator_user_id` 依次拼起来的字节的 SHA-256 的前 16 个小写十六进制字符。第一行超过 64 KiB 时（`base_instructions` 很长）只看读到的部分里 `base_instructions` 之前的完整字段，同 `sessions.list`。取不到就不带。原值不交给终端，终端只比较两项是否相同。
- `home` 是记录路径推出的配置目录（§6.7 的 `TranscriptRoot`）。同一个配置目录的几条记录按窗口合并（ADR-0095）：几个会话各写自己最近一次响应里的数，开始早、结束晚的响应会用旧数写下新时间。窗口取 `at` 最新的那份有的，`at` 也取它的；每个窗口和其余几份里 `window` 相同的比，`resetsAt` 晚一分钟以上的是新窗口、用它，早一分钟以上的不要，相差一分钟以内的取 `used` 大的。`credits` 取 `at` 最新的那份的；另一份的 `at` 和它相差一分钟以内、也有 `balance` 而且更小时，取更小的（余额只减不增，并行会话的读数会互相盖，ADR-0096）。比的是两个余额各自读到的时刻：合并时取了较早那份的余额，再和别的合并时按那份的时刻算，不按合并后的 `at`，否则读数一分钟内接连来时旧余额会一直留着。结果里不带余额的时刻，终端把 serve 合并好的一项当作它 `at` 时读到的。`account` 取 `at` 最新的那份的，它没有时取另一份的。每次交的记录不一样，终端对前后几次读到的同一个配置目录也这样合并。

**Claude 的读法。** 读 `run/usage/` 下名字是 `claude-` 加 16 个小写十六进制字符的文件，最多 64 个，每个最多 4 KiB，其余的名字不看。目录或文件是符号链接、不是当前用户拥有的、权限不是 0700 和 0600 的不读，目录不存在就是没有。内容是一个 JSON 对象 `{"home": …, "at": …, "limits": […]}`，字段同下面的结果。不合格的、文件名和 `home` 的摘要（§7.5）对不上的，整个文件跳过。`account` 由 serve 补上（ADR-0111）：`home` 是 `~/.claude` 时读 `~/.claude.json`（Claude 没设 `CLAUDE_CONFIG_DIR` 时的位置），其余读 `<home>/.claude.json`，读法同 §6.27 的 Claude 目录（拥有者、末段不跟随符号链接），最多 16 MiB；顶层 `oauthAccount.accountUuid` 是非空字符串时按 `proto.ClaudeStatsAccount` 取摘要，和账本里 Claude 行的 `account` 是同一种，终端靠它把本周期的范围对到账本上。读不到就不带。原值不交给终端。

**agy 的读法**（ADR-0090 第 4 条）。读 `run/usage/` 下名字是 `agy-` 加 16 个小写十六进制字符的文件，由 `phroura statusline agy` 写（§7.5），`usage.probe` 问到时 serve 也写（§6.33，ADR-0114）；个数、大小、权限、内容和校验的规则同 Claude，`agy-` 和 `claude-` 的文件各自最多 64 个。

**结果。**

- `usage` 里每种 agent 的每个配置目录最多一项，最多 32 项，按 Claude、Codex、agy 的顺序，同种的按 `home` 排序。一个也没有时是空数组。
- `agent` 是 `claude`、`codex` 或 `agy`。`home` 是配置目录：干净的绝对路径，1–4096 字节，合法 UTF-8，不含控制字符，终端按不可信文本显示。`at` 是这份数据的时间，RFC 3339，UTC，精确到秒。
- `limits` 有 1–4 项，按 `window` 从小到大排，`window` 不重复。`window` 是窗口的长度，单位分钟，1–525600 的整数。`used` 是已用的百分比，0–100 的数：读到的大于 100 时写成 100，负数、不是数的窗口不要。`resetsAt` 是窗口重置的时刻，RFC 3339，UTC，精确到秒，由正整数的 Unix 秒换算而来。它可能已经过去：serve 照样返回，终端按已重置显示。
- `credits` 可选，账号的 credits（ADR-0096）：`{"balance": <数>}`，0–1e12 的有限数；或者 `{"unlimited": true}`。两样都有、都没有时不合格。目前只有 Codex 带。
- `account` 可选：账号的摘要，16 个小写十六进制字符（ADR-0099）。同种 agent 的两项都有 `account` 时，相同就是同一个账号，不同就不是；有一项没有时，终端按重置时刻认（ADR-0095）。Codex 和 Claude 带（ADR-0099、0111）。
- `groups` 可选：账号的额度按模型分组时，每组一项，1–4 项。`name` 是组名，1–64 字节，合法 UTF-8，不含控制字符，是 agent 的原文，终端按不可信文本显示；`limits` 的规则同上面的 `limits`。有 `groups` 时，`limits` 和第一组的 `limits` 相同。`usage.read` 目前不返回它，§6.33 才有。
- `credits`、`groups`、`account` 不合格时整项不合格。终端只丢掉不合格的项，其余照用。所有的数都是不可信的，只用来显示，不影响任何权限。
- 不把路径和记录内容写进日志和错误信息。

### 6.20 `chat.send` / `chat.interrupt`

在服务器上替客户端发送和打断（ADR-0047 第 4 条、ADR-0050）。对于基于 PTY 的 agent，桌面的 Chat 往自己的 PTY 粘贴、按回车（ADR-0023），检查和按键之间隔着一个往返。手机没有终端，由 serve 做完整个序列，检查和按键之间只有几毫秒。Claude、Codex 的桌面和手机都走这里（ADR-0098）：运行中的插话要在粘贴之后读屏确认、再按键，这几步之间只能隔几毫秒。Pi 的桌面和手机都调用这一方法，由 serve 把文字交给当前 TUI 的扩展（ADR-0072）。没有对应的 CLI，agent 调不到。

OpenCode 的这两个方法带 `agentSessionId`，由 serve 核对当前窗格与对话后调用 OpenCode API。`chat.send` 首版接受文字。请求成功提交到 OpenCode 后才回 `sent`，结果未知时保留草稿，由用户查看历史再决定是否重试。

```json
{"session":"ph-demo-1","agent":"opencode","agentSessionId":"ses_7b1","text":"请检查测试。"}
```

OpenCode 的 `chat.send` 不带 `agentSessionId` 是 TUI 首页的第一条消息（ADR-0076），这时必须带 `agentPid`：客户端放行这次发送所依据的自述里的 TUI 进程（§6.5 快照的 `pid`）。别的情况不带 `agentPid`；`chat.interrupt` 仍然必须带 `agentSessionId`。serve 拿窗格锁（同下面序列的第 1 步），窗格前台的 OpenCode 不是 `agentPid` 报 `changed`；再重读这个窗格的插件（不用 §6.5 的 5 秒沿用）：插件答的是这个窗格、没有会话、`state` 是 `idle`，才把文字交给插件（附录 B）；有会话、没有状态报 `changed`，插件没答报 `unknown`，模式、前台的检查同 `chat.ready`。插件在 TUI 里再查一遍，替换首页输入框里的文字并用 TUI 自己的提交键提交：会话由 TUI 按它选的 agent 和模型新建。插件看到 TUI 切到这次提交新建的会话才确认，serve 这时回 `sent: true`；插件回 `changed` 照报，别的情况报 `unknown`。客户端随后从快照拿到新会话（§6.5），再订阅它。

```json
{"session":"ph-demo-1","agent":"opencode","agentPid":48213,"text":"看看这个仓库的结构。"}
```

```jsonc
// chat.send params
{"session": "ph-web-1", "agent": "claude",
 "text": "跑一下测试\n然后提交",
 "attachments": ["/home/u/.phroura/uploads/20261113/shot.png"],
 "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b.jsonl"}
// chat.send result：发出去了
{"sent": true}
// Pi 需要带当前会话记录，即使文件还没写出来
{"session": "ph-web-1", "agent": "pi", "text": "跑一下测试",
 "transcriptPath": "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_01a19c9d-1766-75ab-a86b-f21ddd0dc837.jsonl"}
// 没发，窗格里什么都没动
{"sent": false, "reason": "running"}
// 停在半路：附件路径已经贴进 agent 的输入框，没有按回车
{"sent": false, "reason": "images", "pasted": true}
// chat.interrupt params
{"session": "ph-web-1", "agent": "claude"}
// chat.interrupt result
{"sent": true}
{"sent": false, "reason": "idle"}
```

```jsonc
// 运行中插话（ADR-0098）；Codex 还可以是 "turn"，排到这一轮之后
{"session": "ph-web-1", "agent": "codex", "text": "先别改测试", "running": "step"}
// TUI 收下了，进了它的待发队列
{"sent": true, "queued": true}
// 运行中，这个进程认不得提交和弦（没装、被占了），或者按了没收下
{"sent": false, "reason": "keys"}
// Codex 在和弦写进配置之前就启动了，要重开
{"sent": false, "reason": "restart"}
// 开面板的命令，或者 Codex、agy 不认识的命令（ADR-0131）
{"sent": false, "reason": "command"}
// Codex 运行中的插话里有 $skill，要改用 running: "turn"（ADR-0131）
{"sent": false, "reason": "turn"}
```

**参数。**

- `session`、`agent`：按 `chat.ready` 的规则，作用于 `=<session>:`，即这个会话当前窗口的当前窗格。`agent` 必须有 `proto.Agents` 的 `ChatSend`（`chat.interrupt` 是 `ChatInterrupt`），带附件还要 `ChatAttachments`，否则回 `unsupported`。
- `text`：可选，合法 UTF-8，不超过 256 KiB。serve 先按 proto 的发送文字规则整理（桌面换到 `chat.send` 之前也用同一个函数）：`\r\n`、`\r` 换成 `\n`；去掉 `\n`、`\t` 以外的控制字符（C0、DEL、C1），尤其是 ESC，它能提前结束括号粘贴，后面的字就当按键执行了；去掉末尾的空白。整理后跳过开头的空白，第一个字符在 agent 的 `ChatTerminalPrefixes` 里时报 `command`，什么都不做（Codex 的 `!` 留给终端，S16；Claude 的 `!`：粘贴进空输入框就切到 shell 模式，回车即执行，S24）；以 `/` 开头、或者含 Codex 的 `$skill` 时，再按下面的"命令和 skill"检查（ADR-0131）；最后一个词以 `ChatCompletionPrefixes` 里的字符开头时末尾加一个空格，关掉补全（S16）。声明了行尾反斜杠补空格标志的 agent，正文整理后以反斜杠结尾时补一个空格（agy 否则把回车当成换行，不提交）。agy 没有保留前缀（`/` 按命令名单检查，粘贴的 `!x` 照常交给模型），补全前缀是 `@`，不清草稿。agy 在第一条消息前没有会话和记录，客户端发第一条时不带 `transcriptPath`，serve 照常只发给空闲的空输入框（ADR-0062）。Codex 在第一回合之前也没有记录（它的 hook 到第一回合才发，落盘也就要等到那时），手机发第一条时同样不带，serve 靠 `ChatComposer` 只发给空的输入框（ADR-0069）；桌面照旧走 `chat.ready` 加自己粘贴，参数里本来就没有记录（ADR-0082）。
- `attachments`：可选，0–20 个服务器上的绝对路径（ADR-0025 的上限），每个 1–4096 字节、合法 UTF-8、不含控制字符，必须是当前用户能读的常规文件（跟随符号链接）。通常是客户端经 SFTP 传到 `uploads/` 下的文件，serve 不限目录：用户自己在文字里也能写任何路径。
- `text` 整理后为空、又没有附件时回 `invalid_params`。agent 有 `ChatAttachmentsNeedText`（agy：只有附件时按回车什么都不发，附件留在它的输入框上方）时，带附件而 `text` 整理后为空也回 `invalid_params`，什么都不粘贴（ADR-0063）。
- `transcriptPath`：可选，客户端正在显示的记录。agent 自己记的 `transcriptPath`（§6.5）和它不同时报 `conversation`：`/clear`、`/resume` 之后，发出去的话会落在用户没在看的对话里。agent 不记、读不到时不比较。同一个文件的两种写法不算不同：字面不同时按文件身份（`stat` 的设备号和 inode）比，有一边读不到算不同，别处的副本（比如恢复出来的对话）是另一个文件。agent 的配置目录经符号链接时，hook 给的路径和从 `/proc` 解析出的路径写法不同（ADR-0124 第 3 级实测）。serve 别处比较记录路径（`chat.subscribe` 的排队、agy 的型号面板、Claude 的推荐）也这样比。
- `running`（可选，ADR-0098）：agent 在运行时也发，值是送达的时机：`step` 是插话，当前工具调用结束后插进这一轮；`turn` 是排到这一轮之后，作为新的一轮。只有 `proto.Agents` 的 `ChatSteer` 为真的 agent 能带，否则回 `unsupported`；`turn` 还要 `ChatSteerTurn`（只有 Codex：Claude 没有单独的键，agy 只有回车能排到这一轮之后），否则回 `invalid_params`，别的值也回 `invalid_params`。agy 的 `step` 是立即送达：正在跑的命令转到后台，这句话作为新的一条用户消息，模型马上看到（ADR-0100）。不带时运行中照旧报 `running`。agent 这时没在运行就照常发（`turn` 也一样：空闲时没有“这一轮之后”）。运行中只收文字，带附件报 `running`。

**Pi 的发送（ADR-0072）。** 要带当前对话的 `transcriptPath`，只收文字，斜杠开头的命令留在终端。serve 拿同一把窗格锁，检查窗格模式、前台和记录路径，然后向 Pi 扩展提交文字。扩展在提交时再检查窗格、会话、加载代次和叶节点；等待、正在运行或有 TUI 草稿时拒绝。确认观察到对应的用户消息才回 `sent: true`。扩展不可用或发送结果不明时回 `unknown`，客户端保留草稿，避免自动重发。Pi 不走下面的粘贴序列。

**命令和 skill**（ADR-0131，S44）。只对有 `proto.Agents` 的 `ChatCommands` 的 agent（Claude、Codex、agy）。

**命令名。** 整理后的正文以 `/` 开头时，`/` 之后到第一个空白为止是命令名，再跳过空白，剩下的是参数。按名字查附录 F 的内置命令表（含别名）和这个窗格的清单（§6.39 的取法）。清单还没有（这个窗格从没取过）时先按 §6.39 取一次；取不到时只认内置命令表。

**放行的规则：**

- **找到了**：
  - 类别取表或清单的 `kind`，带参数时取 `argKind`（省略同 `kind`）。
  - `run`、`prompt` 放行。`panel`、`view` 报 `command`：会开面板、确认框的命令从这里发出后，serve 分不清"命令收下了、开着它的面板"和"字卡在输入框里"（S44 的 `waiting` 加 `pasted`）；只画在终端里的输出，Chat 也看不到。
  - 有 `picker` 的命令由客户端打开自己的选择器（型号、强度经 §6.23），不经这里发：带不带参数都报 `command`。S44 里经这里发的 `/model` 在有缓存的对话里弹出确认框，只能报 `waiting` 加 `pasted`。
  - 表里参数为 `none` 的命令带了参数报 `command`：Codex 会把整句当成普通消息发给模型（`/compact foo`）。
- **没找到**：
  - Claude 放行：它自己在记录里写一行 Unknown command（§6.13 的 `info`），不会发给模型。
  - Codex、agy 报 `command`。Codex 的 `/` 只有内置命令。agy 会把前缀模糊匹配到别的 skill（`/dem` 执行了 `demo`），完全不认识的才当成普通消息发给模型。agy 正文开头连着几个 `/名字`（叠加 skill）时，每个都要找得到。
- **Codex、agy 补空格**：正文只有命令、没有参数时，末尾补一个空格，命令弹层就不打开。Codex 的弹层开着时提交和弦没有反应（S44）；agy 的 `alt+m` 照样提交，但 1.5.20 把弹层留在空输入框下面，serve 认不出空输入框，确认不了这次提交，之后的发送也都报 `draft`。agy 记录里写的是去掉空格的原文，skill 照常执行（S44 第 3 级）。
- **运行中**（带了 `running`，agent 又在运行）：
  - 按表或清单的 `running` 放行。`now`、`queued` 放行：Claude 的 `now` 立即执行、不进队列，结果没有 `queued`；`queued` 回合结束后执行。`no` 报 `running`。
  - Claude 清单里没有的名字照样放行，同空闲。
  - Codex 的命令只能带 `running: "step"`，带 `turn` 报 `command`。
  - agy 运行中的命令和 skill 一律报 `running`：`alt+m` 会让它们立即生效，`/compact` 会把正在跑的命令转到后台。排到这一轮之后要走回车加尾随空格的另一条路，这一版不做。
- **Codex 的 `$skill`**：
  - 认法：正文里有一个 `$`，它在开头或空白之后，后面紧跟清单里的一个 skill 名，名字后面是空白、标点或结尾，这条消息就含 skill。`$` 后面不是 skill 名的照常发，`$HOME` 只是字。
  - 清单取不到时，`$` 后面跟 `[A-Za-z0-9_:-]` 的都按 skill 算。
  - 运行中带 `running: "step"` 时报 `turn`：插话会丢掉 skill 正文（S44），客户端改用 `turn` 再发。
- **不等离开 `idle`**：类别是 `run` 的命令，按完键、输入框空了就返回，不等 agent 离开 `idle`（下面两个序列的第 7 步）：很多命令不开始回合（同 §6.23）。
- 桌面自己粘贴的那条路径（ADR-0082：Codex 第一条消息之前）在粘贴前按同样的规则检查，名单用 `chat.commands` 的结果。

**序列。** Claude、Codex、agy 的进程认得提交和弦时改走下面带提交和弦的序列。每一步失败都停下，报对应的 `reason`：

1. 一次 tmux 调用读 `#{pane_id} #{pane_pid}`，拿 `run/chat/<pane_pid>.lock` 的排他锁（`flock`，`LOCK_EX|LOCK_NB`，文件不存在就以 0600 建）。拿不到报 `busy`：另一个 serve（手机和桌面各一个）正在往这个窗格发送或发键，两边交替粘贴会把字搅在一起。锁一直持有到返回。
2. 按 `chat.ready` 检查（§6.15，不带 `images`）：`inMode`、`noAgent`、`background`；agent 的自述状态要是 `idle`，`waiting`、`running` 照报；按屏幕读状态的 agent（agy）取本次屏幕，之后才看 `conversation`。读不到 agent 自己的状态时，agent 没有 `ChatComposer` 就报 `unknown`：serve 手里没有 hook 的状态，排除不了开着的提示框；有 `ChatComposer` 的（Codex、agy）照旧靠空输入框排除。然后是 `composer`（包括 Claude 的 `!` 模式）和 `draft`（包括 agy 输入框上方等着的附件，§6.15）。整理后的 `text` 含 `\n`、窗格的 `#{bracket_paste_flag}` 为 `0` 时报 `paste`：没有括号粘贴，每个换行都会提交一次。tmux 不认这个格式（输出为空）时不查，和桌面一样照常粘贴。
3. 报 `draft` 时，agent 有 `ChatClear` 并且锁文件里记的上次清空离现在超过 3 秒，就按一次清空键、把现在的时刻写进锁文件，等 200 ms 回到第 2 步再查一次；仍是 `draft`，或者不能按，就报 `draft`。3 秒的间隔两个 serve 共用：连按两次 Ctrl+C 会让 Claude 退出（S18）。
4. 依次粘贴每个附件路径，再粘贴 `text`。路径的写法同桌面的粘贴上传：只含字母、数字和 `_-./+@%,=:` 的原样写，否则按 shell 的单引号规则引起来，后面加一个空格，每个路径单独粘贴一次。粘贴是 `load-buffer` 读进一个这次调用独有名字的缓冲区，再 `paste-buffer -p -d -b <名字> -t <pane_id>`（第 1 步核对过、加了锁的那个窗格，不按会话名寻址：检查和按键之间用户切了活动窗格，也不会落到别处）：括号粘贴，粘完删掉缓冲区；不加 `-r`，tmux 像终端粘贴一样把 `\n` 换成 `\r`（S24 的 P1 验证）。文字不经 tmux 的命令行。
5. 路径以 agent 收作图片的扩展名结尾（同 §6.15 的"终端怎么等"）并且 agent 有 `ChatImageWait` 时，粘贴之后每 150 ms 数一次输入框里的图片占位（§6.15 的 `images`；agy 是输入框上方的附件行），够这次已经粘贴的图片数才往下走，最多等 20 秒，等不到报 `images`。别的粘贴之后等 50 ms。
6. 每次粘贴之前（第一次除外）和按回车之前，重查第 2 步的前台、模式和 agent 自己记的状态（不再查草稿：框里本来就是这次贴的东西）。按屏幕读状态的 agent（agy）在这里同样要认得出屏幕，认不出报 `composer`、带 `pasted: true`（粘贴之后开了面板、对话框，回车会落在它上面）；例外是贴了 GIF 之后 agy 把光标藏在输入框的下边线上（§6.15 的附件行）：光标不可见、在第 0 列、所在行是整行宽的 `─`，往上第一条整行宽的 `─` 下一行以 `>` 开头，这时照常往下走。
7. `send-keys -t <pane_id> Enter`（同第 4 步的窗格）。agent 能读自己的状态时，接着每 50 ms 读一次，等它离开 `idle` 再返回，最多 2 秒，锁一直拿着：按回车后 Claude 还要几百毫秒才改成 `busy`（S24 C1：从调用 `chat.send` 算起 155–364 ms），这段时间里紧跟着的第二次发送会通过检查、排到这一轮后面。按屏幕读状态的 agent（agy）在这一步改为每 50 ms 轮询屏幕，等离开 `idle`，同样最多 2 秒。读不到状态且不声明按屏幕读状态的 agent（Codex）不等。返回 `{"sent": true}`。

**带提交和弦的序列**（Claude、Codex、agy，ADR-0098、ADR-0100）。serve 按 §6.5 `steer` 的规则现读这个 agent 进程的配置：`ready` 时，空闲和运行中都走这个序列，提交不用回车，用提示框不认的和弦（S34：Claude 的权限框、提问框、计划框和 Codex 的批准框上都没有反应；agy 是单键 `alt+m`，S35：权限框、提问框和它们的输入栏上都没有反应），检查和回车之间冒出来的提示框也不会被答掉；不是 `ready` 时，空闲照旧走上面的序列，运行中报 `keys`（`setup`）或 `restart`。每一步对不上就停，报对应的 `reason`。粘贴（`paste-buffer -t`）和按键都发给第 1 步核对过、加了锁的 `pane_id`，不按会话名寻址。

1. 拿锁，同上第 1 步。
2. 检查。模式、前台同上。然后是状态：Claude 取自述状态，`waiting` 报 `waiting`，`running` 而没带 `running` 参数报 `running`，读不到报 `unknown`；Codex 认不出光标处的空输入框报 `composer`，认出了再看运行行（§6.15），在运行而没带 `running` 参数报 `running`；agy 取本次屏幕（§6.5 的表），`waiting` 报 `waiting`，不报状态报 `composer`，`running` 而没带 `running` 参数报 `running`。然后是 `conversation`。agy 的输入框按 §6.5 认，有字、上方有等着的附件都报 `draft`（agy 没有清空键）。Claude 的输入框按 §6.15 认，认不出和 `!` 模式都报 `composer`（不再"认不出照旧放行"，第 5 步要靠它），有字报 `draft`。`paste` 同上；带了 `running` 参数时窗格必须是括号粘贴（`#{bracket_paste_flag}` 为 `1`），否则不论有没有换行都报 `paste`：没有括号粘贴时粘贴等于逐个按键，检查之后冒出的提示框会把它当作答。运行中带附件报 `running`。
3. 报 `draft` 时，agent 空闲才按上面第 3 步清掉再查；运行中不按任何清空键（Claude 的 Ctrl+C 在运行中是打断这一轮），照报 `draft`。
4. 粘贴，同上第 4、5 步（附件只在空闲时有）。每次粘贴之前（第一次除外）重查第 2 步的模式、前台和状态，不再查草稿。
5. 最后一次粘贴之后每 50 ms 读一次屏，最多 2 秒，等输入框里是这次的字（见下）：TUI 重绘粘贴要时间，只读一次会把还没画出来的字当成对不上。读到时屏幕上没有提示框、Claude 的自述状态不是 `waiting` 才往下走；认出提示框、或者 2 秒到了还对不上，走第 8 步。附件里有不是图片的（路径作为文字插进框里）时，必须认出最后一个附件的路径或这次的字；只有全是图片、没有文字时，才按图片占位的个数够了算（§6.15 的 `images`）。
6. 按提交和弦，一次 `send-keys` 发两个键：Claude 是 `C-x C-y`（`chat:queueSubmit`）；Codex 是 `C-x C-y`（`composer.submit`），带了 `running: "turn"` 并且第 2 步看到在运行时是 `C-x C-t`（`composer.queue`）。agy 是一个键 `M-m`：空闲时是发送，运行中是立即送达（排队方式是 `send-immediately` 时是排进 agy 的队列，S35）。
7. 每 50 ms 读一次屏，最多 2 秒，等输入框空了（Claude 按 §6.15 认出输入框、里面没有不是灰显的字；Codex 是光标处的空输入框；agy 按 §6.5 认出输入框、里面没有字）：TUI 收下了，进了它的队列，或者这一轮恰好结束、直接发成了新的一轮。第 2 步时 agent 空闲的，接着像上面第 7 步那样等它离开 `idle`，共用这 2 秒。返回 `{"sent": true}`。第 2 步时在运行、并且看得到这句话进了队列时带 `queued: true`：Claude 是按和弦之后记录里追加了 `content` 等于这句话的 `enqueue`（按和弦之前记下自述的 `transcriptPath` 的大小，只读之后追加的，最多 1 MiB）；Codex、agy 是屏幕的待发队列里有了它（§6.13 的认法；agy 的 `step`、`turn` 都算）。运行中发的，输入框空了之后再看最多 500 ms（同在这 2 秒里）：Claude 的记录是成批写的，`enqueue` 可能晚于输入框清空落盘（ADR-0098 的第 3 级实测）；这段时间里认出提示框、读屏出错都只是不再等，照样返回 `sent: true`。等的期间认出提示框报 `waiting`，2 秒到了字还在输入框里报 `keys`，都带 `pasted: true`：和弦在提示框上没有反应，字留在 TUI 的输入框里。
8. 第 5 步对不上时，认得出、清得掉的先清掉再报 `waiting`：Codex 提问框的备注栏（底栏以 `tab or esc to clear notes` 开头，上面一行是 `  › ` 加备注）里去掉所有空白后正好是这次的字时按一次 `Tab`（备注栏里 Tab 是清空）；Claude 提问框的 "Type something" 输入栏（§6.29 的认法）里是单行的这次的字时按一次 `C-u`（S31）；agy 提问框的 Write-in 输入栏（`  Your answer:` 下面一行是两个空格加这次的字）或者权限框的附言栏（`No, and tell … what to do differently` 下面一行是 `    > ` 加这次的字）里是单行的这次的字时按一次 `C-u`；agy 的 `keybindings.json`（§6.5 `steer`）里有动作列了 `ctrl+u` 时不按（那可能是用户自己的提交或别的动作），按下面"别的情况"报。按完再读一次屏，确认清掉了才不带 `pasted`。别的情况什么都不按：认出了提示框（Claude 按 §6.14 定位；Codex 认不出光标处的输入框，或者屏幕上有 `Press enter to confirm or esc to cancel`、`enter to submit answer`；agy 按 §6.5 的表是 `waiting`）报 `waiting`，否则报 `composer`，都带 `pasted: true`，字留在原处由用户处理。权限框、计划框和批准框会整段丢掉粘贴，serve 不据此省掉 `pasted`。这一步绝不按回车、Esc 或和弦。

**输入框里是这次的字**（上面第 5 步，§6.34 也用）。把这次的文字和读到的输入框内容都去掉所有空白（换行、空格、制表符）再比：内容以这次的文字结尾就算（前面可以是同一次发送先贴的图片占位和路径），或者内容的最后是 agent 把长粘贴折叠成的占位：Claude 以 `[Pasted text #<数字>` 开头、`]` 结尾，Codex 是 `[Pasted Content <数字> chars]`，agy 是 `[Pasted text #<数字> +<数字> lines]`。屏幕和文字都不进日志。

- Claude：按 §6.15 找到输入框，各行去掉两格前缀、去掉灰显（SGR 2）的字和占位文字上反显的光标（§6.15），接起来。
- Codex：光标可见；从光标所在行往上找第一个以加粗的 `›`（或 Ultra 的 `»`，同空输入框的标记）加空格开头的行，这是首行，它和光标所在行之间的各行都以两个空格开头，连首行最多 20 行；首行去掉两格标记、其余行去掉两格缩进，接起来。首行不能是灰显的占位文字。
- agy：按 §6.5 找到输入框（夹着光标所在行的两条整行宽的线之间），首行去掉 `> `，其余行去掉两格缩进，接起来。agy 把长粘贴折叠成 `[Pasted text #<数字> +<数字> lines]`。

**发出的文字**（ADR-0098）。Codex 的屏幕会截短待发项，serve 在第 7 步收下之后、还拿着锁时，把整理后的文字记进 `run/chat/<pane_pid>.sent`（0600，打开方式同锁文件）：JSON 数组，每项 `{"text": "…", "at": <Unix 纳秒>}`，最多 16 条、合计不超过 1 MiB，超出丢最早的。两个 serve（桌面、手机）共用，读 `queue` 和撤回时用它换回全文。写不进去不影响结果。清理同锁文件：进程没了就删。Codex、agy 记：Claude 的全文在记录里。

**结果。**

- `sent`：按了回车，或者按了提交和弦、TUI 收下了，为 `true`，这时没有 `reason`、`pasted`。
- `queued`（可选，ADR-0098）：`sent` 为 `true` 时，这句话进了 TUI 的待发队列（带提交和弦的序列第 7 步），省略为 `false`：直接发成了一轮，或者看不出来。客户端照 `chat.rows` 的 `queue`（§6.13）显示待发的，不靠它。
- `reason`：`sent` 为 `false` 时给。除了 `chat.ready` 的那些，还有 `busy`、`unknown`、`conversation`、`command`、`paste`；第 5 步等不到是 `images`；带提交和弦的序列另有 `keys`（这个进程认不得提交和弦，或者按了没收下）和 `restart`（Codex 要重开）；`turn` 是 Codex 运行中的插话里有 skill，要改用 `running: "turn"`（见"命令和 skill"）。客户端不认识的值按没发处理。
- `pasted`：`sent` 为 `false` 时，这次已经有东西贴进了 agent 的输入框（没有按回车）为 `true`，省略为 `false`。回错误（比如 `internal_error`）时没有结果，可能已经贴进去一部分，客户端按 `pasted` 为真处理。客户端把文字留在自己的输入框里，提示用户 agent 的输入框里留着东西；再发一次时第 3 步会清掉它（Claude），没有清空键的 agent 报 `composer`，要回终端处理。
- 客户端断开时 serve 退出（§6.1），没做的粘贴和回车都不做，已经贴进去的留在输入框里。每张图片最多等 20 秒，带几张图时整个调用可能超过 20 秒的若干倍，客户端的超时按图片数放宽。
- 残余的竞态：最后一次检查和回车之间只有几毫秒，这时别处开始一轮（终端里有人打字、后台任务的通知叫醒 Claude）才会让回车落到别的东西上；从开始一轮到权限框能收键要 700 ms 以上（S10）。

**`chat.interrupt`。** 同上第 1 步拿锁；按 `chat.ready` 带 `interrupt` 的规则检查（`inMode`、`noAgent`、`background`；agent 自己记的状态要是 `running`，否则报 `waiting`、`idle`；读不到报 `unknown`）；`send-keys -t <pane_id> Escape`（发给已核验并加锁的那个 `pane_id`），返回 `{"sent": true}`。只在 agent 自己说在运行时按：Esc 在提示框上是回答，在目录信任框上是退出。还没有输出就被打断时，Claude 把刚发的那句话放回自己的输入框（S24），下一次 `chat.send` 把它当草稿清掉；客户端要自己留着这句话。 Codex（ADR-0098）按 §6.15 的"Codex 的运行行"检查：在运行、光标处是空的输入框才按，否则报 `idle` 或 `composer`。TUI 的待发队列不空时，Esc 照 TUI 自己的意思（ADR-0098 第 6 条）：Claude 打断当前工具，排着的几条接成一条立即发出；Codex 有插话时打断并立即送出插话，有排到这一轮之后的时打断、把它们退回终端的输入框（下一次发送报 `draft`）。agy（ADR-0100 第 6 条）按屏幕读状态，同 §6.15 的 `interrupt`；队列不空时 Esc 打断这一轮，排着的几条退回 agy 的输入框（下一次发送报 `draft`，S35）。客户端在队列不空时把这一点写在中断按钮的说明里；只想停下的先撤回（§6.34）。

**输入的时刻**（ADR-0093）。`chat.send` 按了回车或提交和弦（Pi、OpenCode 是发送成功）、`chat.sendNow` 按了键、`chat.withdraw` 按了键（§6.34）、`chat.fill` 提交了（§6.29）、`chat.keys` 发了键（§6.21）之后，还拿着锁时把现在的时刻（Unix 纳秒，十进制，一行）写进 `run/chat/<pane_pid>.input`（0600，截断重写，打开方式同锁文件），给 `tmux.lastInput`（§6.31）。写不进去不影响结果。`tmux.noteInput`（§6.31）也写这个文件，不拿锁文件。`chat.interrupt` 不写。清理同锁文件：进程没了就删。锁文件里的清空时刻不动，旧的 serve 照样读得懂。

**错误。** 参数不合格回 `invalid_params`；会话不存在回 `not_found`；服务器没有 tmux 回 `unsupported`；别的 tmux 失败、读不了 `/proc`、锁文件打不开回 `internal_error`，错误信息是固定的英文短句。文字、路径和屏幕不进日志和错误信息；日志只记发了还是没发和 `reason`。

### 6.21 `chat.keys`

往提示框发键，用来作答（ADR-0050）。手机和桌面的提示框面板都用（ADR-0124）。客户端先用 `chat.prompt` 带 `content` 读到提示框和它的令牌，用户确认之后带着令牌来；serve 重新读屏，屏幕还是令牌说的那一屏才按键。没有对应的 CLI，agent 调不到。

```jsonc
// chat.keys params：选第 2 项
{"session": "ph-web-1", "agent": "claude",
 "token": "e209c419d4b9019715b5a95764d10abc9a354fd0edab96fd7ea278c5691af1e0",
 "keys": ["2"]}
// chat.keys result
{"sent": true}
// 屏幕已经不是令牌说的那一屏：框换了、翻页了、被别处答了、窗格尺寸变了
{"sent": false, "reason": "changed"}
```

- `session`、`agent`：按 `chat.ready` 的规则。`agent` 必须有 `proto.Agents` 的 `ChatKeys`（目前有 Claude、agy：要能得出它自己的状态、定位它的提示框），否则回 `unsupported`。
- `token`：64 个小写十六进制字符，否则 `invalid_params`。
- `keys`：1–20 个键名（20 项的列表从一头移到另一头再回车），只能是 `Enter`、`Escape`、`Tab`、`BTab`、`Up`、`Down`、`Left`、`Right`、`Space`、`0`–`9`，其余回 `invalid_params`。键名和 tmux `send-keys` 的写法相同。不收文字：选择框上打的字就是选项的快捷键，而认不出输入栏有没有焦点。要回一句别的话用 `chat.fill`（§6.29，ADR-0083），填进框自带的输入栏；`form` 没有 `input` 时退回：先发 `Escape` 关掉框，等 agent 回到 `idle`，再用 `chat.send`。
- **判断**：拿锁同 §6.20 第 1 步，拿不到报 `busy`。一次 tmux 调用读窗格的元数据和带样式的屏幕（同 `chat.prompt` 带 `content`）。在模式里报 `inMode`；按 §6.15 确认前台，报 `noAgent`、`background`；agent 自己记的状态要是 `waiting`，否则报 `idle`、`running`，读不到报 `unknown`。然后按 `chat.prompt` 的规则定位、算令牌：提示框没开，或者算出的令牌和参数不同，报 `changed`，什么都不按。有禁选提示框项的适配器（`agy` 写 `settings.json` 的永久放行项）再按这一屏校验 `keys`：认出 `form` 时只放行 `form.options`、`form.next`、`form.cancel` 里的键序列；未认出 `form` 时只允许单键（防止编辑态结束后余键跨页落到未重读的选择屏），一律不放行数字键（手机对认不出的框本来就不给数字键，DESIGN-mobile §6.6；数字一按就可能提交，权限框的第 3 项是永久放行），屏幕上存在权限特征（去掉空白后比对，窄窗格在词中折行也认得出；`Run this command?` 和不带括号的 `Persist to settings.json` 在有 `Question N/M:`、`Write-in...` 或 `Your answer:` 时是提问自己的字，不算）或该永久项时再拒绝 `Tab`、`Space` 以及可能落在该项上的确认键，不通过时回 `invalid_params`，什么都不按。
- **按键**：每个键一次 `send-keys -t <pane_id> <键名>`（发给已核验并加锁的那个 `pane_id`，同 §6.29），键之间隔 50 ms（S24 的 A3 验证），按完返回 `{"sent": true}`。几个键之间不再重查：它们是同一个动作（比如移到第 3 项再回车）。按完屏幕会变，下一步要重新读屏拿新的令牌，多选、几个问题、Submit 页都是这样一步一步走。
- `reason` 只在 `sent` 为 `false` 时给，客户端不认识的值按没发处理。报 `changed` 时客户端应该重新读屏，把新的内容给用户看，让用户再确认一次，不能自动重发。
- 错误同 §6.20。屏幕的内容、键名不进日志和错误信息。

### 6.22 `turns.subscribe` / `turns.unsubscribe`

回合摘要，给手机的会话列表、动态和通知用（ADR-0053）：快照（§6.5）里每个带 `transcriptPath`、支持 Chat 的 agent，它的记录里最近几个回合各自怎么开始、怎么结束、回复的开头、做了几步、改了哪些文件。解析放在 serve，不显示的内容不传过 SSH。没有对应的 CLI，agent 调不到。

```jsonc
// turns.subscribe params
{"steps": true}                 // 可选，默认 false，见下面的“两档”
// turns.subscribe result：此刻的全部
{"panes": [PaneTurns]}
// 事件：只带和上次发出的不同的窗格；gone 是不再有摘要的窗格
{"jsonrpc":"2.0","method":"turns.changed","params":{"panes": [PaneTurns], "gone": ["%5"]}}
// turns.unsubscribe params
{}
// turns.unsubscribe result
{}
```

```jsonc
// PaneTurns
{
  "pane": "%3",
  "agent": "claude",
  "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl",
  "lastAt": "2026-11-14T06:12:40Z",
  "turns": [
    {"startedAt": "2026-11-14T05:58:02Z", "origin": "user", "prompt": "跑一下测试，挂了就修", "endedAt": "2026-11-14T06:03:40Z", "end": "done", "durationMs": 338000, "reply": "测试全过了。改了两处：\n\n- `internal/app/send.go` 的超时", "steps": 14, "files": 2, "added": 31, "removed": 6},
    {"startedAt": "2026-11-14T06:05:11Z", "origin": "user", "prompt": "再把文档更新一下", "images": 1, "reply": "先看一下现在的写法。", "steps": 3, "files": 1, "added": 4, "removed": 1, "step": {"tool": "Edit", "summary": "docs/protocol.md", "at": "2026-11-14T06:12:40Z"}}
  ]
}
```

```jsonc
// Turn 的其他样子：出错结束的
{"startedAt": "2026-11-14T07:00:00Z", "origin": "user", "prompt": "继续", "endedAt": "2026-11-14T07:00:31Z", "end": "error", "error": "API Error: 529 Overloaded", "steps": 2}
// 后台任务的通知开始、被用户打断的
{"startedAt": "2026-11-14T07:10:00Z", "origin": "task", "endedAt": "2026-11-14T07:12:09Z", "end": "interrupted", "durationMs": 129000, "steps": 5}
// 开头不在读到的范围里
{"partial": true, "endedAt": "2026-11-14T08:40:00Z", "end": "done", "reply": "迁移跑完了。", "steps": 40}
// swarm 的留言板叫醒、读完留言后以 swarm_wait 停下的（agy）
{"startedAt": "2026-11-26T15:31:54Z", "origin": "wake", "endedAt": "2026-11-26T15:32:16Z", "end": "parked", "steps": 4}
```

- **哪些窗格**：这个 serve 上 `tmux.subscribe` 最近一份快照里，`agent` 带 `transcriptPath`、`kind` 支持 Chat（`proto.Agents` 的 `Chat`）的窗格。Pi 的分支记录由 `chat.subscribe` 提供，暂不纳入回合摘要（ADR-0072）。没有 `tmux.subscribe` 时结果为空，之后随它的快照补上。路径的检查同 `chat.subscribe`（这个 agent 的记录布局、不跟随最后一段的符号链接、当前用户拥有的常规文件）；不满足的、文件还不存在的窗格不给。同一份记录在几个窗格里时各给一份。
- `pane` 是窗格 ID，`agent` 是它的 `kind`。`path` 是这份摘要读的记录，等于快照里这个窗格的 `transcriptPath`：客户端对上了才用，对不上说明摘要还没跟上快照。`lastAt` 是记录里最后一条带时间的行的时间，没有就省略；agent 在等你批准时，它就是那次工具调用写下的时间。
- `turns`：最近的回合，旧的在前，最多 5 个，可以为空。回合的划分同 Chat（DESIGN §9.20）：`user` 行、`task` 提示、`wake` 提示各开始一个回合。字段都是可选的：
  - `origin` 是开始它的那一行：`user`、`task`、`wake`；`startedAt` 是那一行的 `at`。`prompt` 只有 `user` 有：文字的开头，空白折叠成一个空格，最多 200 个 rune，只有图片时省略；`images` 是那一行的 `images`，为 0 省略。
  - `partial` 为 `true`：回合的开头不在读到的范围里（见“读多少”），没有 `origin`、`startedAt`、`prompt`、`images`，计数只数读到的部分。
  - `end` 和 `endedAt` 只在回合结束了时有，判断同 Chat：最后一个不是 `turnEnd` 的行是 `apiError`、而回合没被打断时是 `error`；有 `interrupted` 是 `interrupted`；有 `turnEnd`、或者后面又开始了一个回合是 `done`。都没有、而快照里这个 agent 的 `state` 是 `idle` 时也算 `done`：Claude 不是每个回合都写 `turnEnd`。照这些算作 `done` 的回合，以一串连续的 `toolUse` 收尾、其中有 agy 的 `swarm_wait`，它配对的结果存在且不是错误时改为 `parked`：swarm 的协调者停下来等留言，不是回复，客户端不为它发回合结束的通知（ADR-0127）。`endedAt` 是回合里最后一条带时间的行的时间。`durationMs` 取 `turnEnd`（被打断的取 `interrupted`，出错的取那条 `apiError`）带的，没有省略。`error` 只在 `end` 为 `error` 时有：那条 `apiError` 的 `text`，最多 300 个 rune。
  - `reply`：回合里最后一条 `text` 行的文字，原样（Markdown），最多 600 个 rune，在 rune 边界截断；还没有正文时省略。
  - `steps`：回合里 `toolUse` 行的个数。同一段里有带 `command` 或 `nested` 的行时，结果不是错误的、带 `script` 的外层调用不算，同 Chat 的省略规则。
  - `files`、`added`、`removed`：回合改过的文件，同 Chat 的变更卡片（ADR-0039）：`tool` 是 `Write`、`Edit`、`MultiEdit`、`NotebookEdit`、`apply_patch`，或 agy 的 `write_file`、`write_to_file`、`edit_file`、`replace_file_content`、`multi_replace_file_content` 之一（§6.13）、不带 `script`、`summary` 不空、配对的结果存在且不是错误的调用，按 `summary` 去重数文件；增删是这些结果的 `added`、`removed` 之和，结果不带行数的只算文件。带 `agentDir` 的调用不算（agy 写在自己目录里的计划书和草稿，见 §6.13）。没改文件时三个都省略。
  - `step`：进行中的回合里最后一次算进 `steps` 的工具调用。`tool`、`summary`、`title` 取自那条 `toolUse`（后两个没有时省略），`at` 是它的时间。Claude Code Mode 的 `Poll` 在等前面的代码，代码里的调用要等它返回才进记录：它是这次调用、而回合里它前面有带 `title` 的 `REPL` 时，`tool`、`summary`、`title` 改取最近的那个 `REPL`，`at` 仍是 `Poll` 的。回合结束后省略。
- **两档**：`steps` 为 `false` 时，进行中的回合只带 `origin`、`startedAt`、`prompt`、`images`、`partial`，事件只在回合开始、结束这类变化时发，所以后台的客户端不会每一步都被叫醒；结束了的回合照常带全部字段，客户端从这里拿通知的正文。为 `true` 时进行中的回合也带全部字段，有变化就发。再次订阅替换原来的订阅（可以只是换档），结果是此刻的全部，之后的事件从这份算起。
- **什么时候算**：跟着 `tmux.subscribe` 的轮询，每一轮对每份记录看一次身份（同 `chat.rows` 的 `file`）和大小，变了才读新增的完整行（只处理以 `\n` 结尾的）；快照里 agent 的 `state` 变了也要重新判断 `end`。记录被换掉、变短时重新读。窗格不在了、agent 退了、记录不再满足检查、或者窗格换了一份记录时，它进 `gone`；换了记录的，新记录的摘要可以出现在同一个事件的 `panes` 里。
- **读多少**：第一次从末尾往回读，读到第 5 个回合的开头、或者读满 4 MiB 为止。agy 的记录只算有效的行（§6.13 的“agy 的回退”）。读满了还没找到任何回合的开头，就给一个 `partial` 的回合。之后只读新增的部分，超过 5 个回合时丢掉旧的。按记录的路径和身份缓存，同一份记录只算一次。
- 摘要里的文字（`prompt`、`reply`、`error`、`step` 的 `summary`、`title`）来自 agent 和它读到的东西，是不可信文本，客户端照常清洗；截短只为省流量。这些文字不进日志。
- 服务器没有 tmux 时结果为空，不报错（不变量 7）。新增的方法，不升协议版本。

---

### 6.23 `chat.model`

在服务器上替客户端切换 agent 的模型和思考强度。Claude 和 Codex 由 serve 按 proto 的固定表生成命令（ADR-0056）。Claude 使用 ADR-0024 的 `/model <别名>`、`/effort <级别>`、`/effort ultracode on`、`/effort ultracode off` 和 ADR-0103 的 `/fast on`、`/fast off`，Codex 使用 ADR-0030 的 `/model <id> --reasoning=<等级>`，改速度时末尾加 ` --speed=<档位>`（ADR-0103）。桌面和手机对这两种 agent 都经本方法（ADR-0124；第一条消息之前的 Codex 要靠结果里的 `current` 知道换没换成，ADR-0082）。Pi 和 OpenCode 的桌面选择器以及 Pi 的手机选择器通过本方法操作当前 TUI（ADR-0079），agy 的两端选择器也是（ADR-0090）。该方法只开放给终端客户端。

```jsonc
// chat.model params：Claude 换模型，一次只换一项
{"session": "ph-web-1", "agent": "claude", "model": "opus",
 "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b.jsonl"}
// Claude 换强度
{"session": "ph-web-1", "agent": "claude", "effort": "max"}
// Claude 开 Ultracode
{"session": "ph-web-1", "agent": "claude", "ultracode": true}
// Claude 开快速（ADR-0103）
{"session": "ph-web-1", "agent": "claude", "fast": true}
// Codex：型号和等级一起
{"session": "ph-web-2", "agent": "codex", "model": "gpt-6.1-sol", "effort": "xhigh",
 "transcriptPath": "/home/u/.codex/sessions/2026/11/18/rollout-2026-11-18T15-53-28-01a1ef5c-f423-7dc2-abe1-509822df0464.jsonl"}
// Codex 第一条消息之前：没有记录，结果带状态行上读到的当前型号
{"session": "ph-web-2", "agent": "codex", "model": "gpt-6.2-sol", "effort": "xhigh"}
{"sent": true, "command": "/model gpt-6.2-sol --reasoning=xhigh", "current": {"id": "gpt-6.2-sol", "name": "GPT-6.2-Sol", "effort": "xhigh", "speed": "standard"}}
// Codex 改速度：只在用户改了速度时带 speed（ADR-0103）
{"session": "ph-web-2", "agent": "codex", "model": "gpt-6.2-sol", "effort": "high", "speed": "ultrafast",
 "transcriptPath": "/home/u/.codex/sessions/2026/11/18/rollout-2026-11-18T15-53-28-01a1ef5c-f423-7dc2-abe1-509822df0464.jsonl"}
{"sent": true, "command": "/model gpt-6.2-sol --reasoning=high --speed=ultrafast"}
// Pi 按打开选择器时的绑定修改，成功回当前值
{"session": "ph-web-1", "agent": "pi", "transcriptPath": "/home/u/.pi/agent/sessions/proj/one.jsonl", "binding": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "model": "local/smart", "effort": "high"}
{"sent": true, "current": {"id": "local/smart", "name": "Smart", "effort": "high"}}
// OpenCode 首页请求在同一个 TUI 打开原生模型菜单
{"session": "ph-web-1", "agent": "opencode", "agentPid": 123, "binding": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "nativeMenu": true}
// chat.model result：发出去了，command 是粘贴的命令原文
{"sent": true, "command": "/effort max"}
// 没发，窗格里什么都没动
{"sent": false, "reason": "running"}
// 停在半路：清草稿之后、按回车之前状态变了，命令留在 agent 的输入框里
{"sent": false, "reason": "waiting", "pasted": true}
// agy 普通型号：型号和档位一起；换型号时不给档位，agy 用这个系列的默认档位
{"session": "ph-web-3", "agent": "agy", "transcriptPath": "/home/u/.gemini/antigravity-cli/brain/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b/.system_generated/logs/transcript_full.jsonl", "binding": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", "model": "claude-sonnet-5-5", "effort": "medium"}
{"sent": true, "current": {"id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "effort": "medium"}}
// agy 协调者：两个角色各给型号和档位
{"session": "ph-web-3", "agent": "agy", "agentPid": 4321, "binding": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "model": "orchestrator", "planner": {"id": "claude-opus-5-5", "effort": "low"}, "executor": {"id": "gemini-4-hydrogen", "effort": "xhigh"}}
{"sent": true, "current": {"id": "orchestrator", "name": "Orchestrator", "planner": {"id": "claude-opus-5-5", "name": "Claude Opus 5.5", "effort": "low"}, "executor": {"id": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen", "effort": "xhigh"}}}
// 面板上核对不上：两次 Esc 退回，什么都没改
{"sent": false, "reason": "unknown"}
```

**参数。**

- `session`、`agent`、`transcriptPath`：同 `chat.send`。`agent` 必须有 `proto.Agents` 的 `ChatModel`，否则回 `unsupported`。
- 没有模型目录的 agent（`ChatModelCatalog` 为假，即 Claude）：`model`、`effort`、`ultracode`、`fast` 恰好给一个。`model` 是 `default`、`opus`、`fable`、`sonnet`、`haiku` 之一（别名跟着 agent 指向最新的型号，ADR-0024）；`effort` 是 `auto`、`low`、`medium`、`high`、`xhigh`、`max` 之一；`ultracode` 是布尔值；`fast` 是布尔值，`true` 发 `/fast on`、`false` 发 `/fast off`（ADR-0103，不发不带参数的 `/fast`：它打开一个要作答的面板）。
- Codex 的 `model` 和 `effort` 都要给，不能给 `ultracode`。`model` 按 §6.16 的 Codex 格式，`effort` 是 §6.13 列出的 Codex 等级之一。`speed` 可选，是 `standard`、`priority`、`ultrafast` 之一（proto 的固定表），给了在命令末尾加 ` --speed=<speed>`；客户端只在用户改了速度时给，不给时 Codex 自己保留当前档位、新型号没有这一档时回到标准（ADR-0103）。serve 不查目录，能不能切由前台的 Codex 判断（ADR-0030）。
- 只有 Claude 能带 `fast`，只有 Codex 能带 `speed`，别的 agent 带了回 `invalid_params`。
- Pi、OpenCode 带 §6.16 的窗格目标和 `binding`，写之前重新核对。选择用完整模型 ID 和可选的 `effort`，省略时 Pi 由模型决定，OpenCode 恢复模型默认。OpenCode 首页可以换成 §6.16 首页目录里的任何型号，由插件借 TUI 的最近模型列表完成（附录 B，ADR-0080）；首页目录只有当前型号时，桌面可以单独给 `nativeMenu: true` 打开原生菜单。成功回 `sent: true` 和实际 `current`（打开原生菜单可省略），不生成命令。客户端丢弃已换目标的响应。两端的选择有分歧时，已有会话的文字发送回 `modelConflict`；切换的目标正好是 TUI 当前的选择（`binding` 相符）时，serve 把它写进服务端，两边读回一致回 `sent: true`，即采用终端的选择，别的目标仍回 `modelConflict`。操作结果不明时保留草稿并重读，不自动重试。
- agy 带 §6.16 的目标（`transcriptPath` 或 `agentPid`）和 `binding`，不带 `agentSessionId`、`nativeMenu`、`ultracode`。普通型号给 `model`（目录里的 `id`，不是 `orchestrator`），`effort` 可选：给了要在这个型号的 `efforts` 里；不给时 serve 发 `/model <id>`，agy 用这个系列自己的默认档位（S33：Argon 是 medium），选择器换型号时就这样发，同 Pi 的"不给档位"。协调者给 `model: "orchestrator"`、`planner`、`executor`，各是 `{"id", "effort"}`：`id` 取 §6.16 `orchestrator` 里对应那一组的项，`effort` 在那一项有 `efforts` 时必须给、要在里面（面板上的档位要逐格按到），不带 `name`；普通型号不能带这两个。`id` 是 1–128 字节的 ASCII 字母、数字和 `._-`，首字节是字母或数字；`effort` 是 `low`、`medium`、`high`、`xhigh`、`max` 之一（`proto.Agents` 的 `ChatEfforts`）。格式不对回 `invalid_params`。拿锁之后 serve 按 §6.16 重读（目录用内存里的，不在时回 `sent: false`、`reason: "unknown"`），算出的 `binding` 不同回 `reason: "changed"`；选的不在目录或那一组候选里、档位不在那一项的 `efforts` 里回 `invalid_params`；和当前完全相同时不发键，回 `sent: true` 和 `current`。
- 不合规则回 `invalid_params`。

**Claude、Codex 的命令序列。** 同 `chat.send` 的第 1 到第 4 步和第 6 步：拿同一把锁；按 `chat.ready` 检查（不带 `images`），再查 `conversation`、`composer`、`draft`，清草稿的规则也一样。生成的命令不查 `ChatTerminalPrefixes` 和命令名单（§6.20），不加关补全的空格；它只有一行，不查 `paste`。粘贴命令，重查前台、模式和 agent 自己记的状态后 `send-keys -t <pane_id> Enter`（粘贴和按键都发给第 1 步核对过的窗格），立即返回：斜杠命令不开始回合，Claude 可能一直是 `idle`，也可能弹出确认框改成 `waiting`，所以不等它离开 `idle`。Codex 不带 `transcriptPath` 时（第一条消息之前，ADR-0082）例外：按回车之后每 100 毫秒重读一次窗格，直到状态行读出的当前型号、等级或速度（§6.16 按窗格读的读法和目录）有一样和粘贴之前读到的不同，2 秒后不再发起新的读（已经开始的那一次读完为止）；最后一次读得出时结果带 `current`。

**agy 的序列**（ADR-0090 第 2 条，S33、S35）。同 `chat.send` 的第 1、2 步：拿同一把锁；按 `chat.ready` 检查（不带 `images`），屏幕上 agy 要是空闲（§6.5 的屏幕认法），再查 `conversation`、`composer`、`draft`（agy 没有清空键，有草稿、输入框上方有附件都报 `draft`）。每次按回车之前重查前台、模式和屏幕状态，同 `chat.send` 第 6 步。之后每次读屏都重查进程（启动时刻变了停下）和它所在的对话：拿锁时还没有对话、之后有了，不算换了对话，agy 在第一条消息之前收到 `/model <id>-<effort>` 就会建对话（第 3 级实测；不带参数、打开面板的那一下没单独量过，按同样处理）。

1. **普通型号**：粘贴 `/model <id>-<effort>`（没给 `effort` 时 `/model <id>`），按回车：带参数的斜杠命令不弹补全，0.2 秒内生效，历史里写一行 `⎿  Model set to …`。之后每 100 ms 按 §6.16 读一次底栏，等读出的 `current` 的型号是目标（给了档位时档位也是），最多 2 秒（已经开始的那一次读完为止）；某一次读不了（窗格一时不在可读的样子）就跳过、接着读；换了对话照样读底栏，它是这个进程的；只有出错或者换了进程才停。回 `sent: true`，带最后一次读出的 `current`（读不出省略）。和目标不同说明 agy 没接受，客户端照 `current` 显示。
2. **协调者**：单行的 `/model` 改不了两个角色（S33），在 agy 自己的 `Switch Model` 面板里逐格选，由 agy 校验和落盘。每按一个键之后读屏核对，约 40 ms 一个键，对不上走第 3 步：
   1. 粘贴 `/model`、按回车，等屏幕上同时有 `Switch Model` 和 `Search:`，最多 3 秒。
   2. `send-keys -l Orchestrator`（搜索框不收括号粘贴），等有一行是 `> Orchestrator`、屏幕上有 `Planner`，最多 2 秒。
   3. Planner 型号：认 `▸ Planner ◂ [<名字>] ▸ … <i> of <M>`；按 `Left` 直到 `1 of <M>`（最多 16 次，两端夹紧不回绕），再按 `Right` 逐个看方括号里的名字，直到等于目标 Planner 的 `name`（最多 `M` − 1 次）。看过的名字按顺序记下，作为 §6.16 的面板候选。
   4. `Tab` 到 Planner 的强度：认 `Effort` 后面的档位名（1.5.17 起有焦点的这一格像型号一样加方括号，`◂ ●━━━◉───○ ▸ [medium]`；1.5.15 不加，两种都认），按 `Left`、`Right` 调到目标，最多 8 次；目标没有档位时不调。
   5. `Tab` 到 Executor 型号，同第 3 小步（认 `▸ Executor ◂ [<名字>] ▸ … <i> of <K>`，记下 Executor 的候选）；`Tab` 到 Executor 的强度，同第 4 小步。
   6. 再读一次屏，四格都是目标、屏幕上没有提示框（§6.5 的表不是 `waiting`：面板的字还在上面、下面已经冒出提示框时，回车会答掉它）才按回车。等输入框回来（最多 3 秒），之后同第 1 条每 100 ms 按 §6.16 读一次底栏，等读出的是协调者、两个角色都是目标，最多 2 秒：底栏比面板关上晚一步更新（第 3 级实测）。回 `sent: true` 和最后读到的 `current`；和目标不同照样 `sent: true`，客户端照 `current` 显示。整个过程大约 1 到 2 秒，一直拿着锁。
3. **退回**：第 2 步任何一处对不上（面板没开、没有 `Orchestrator` 这一行、扫完没有目标名字、档位调不到、四格不是目标）就按 `Escape`，约 50 ms 后再按一次（第一次清搜索框，第二次关面板），等输入框回来，回 `sent: false`、`reason: "unknown"`。面板只在按回车时落盘，退回去什么都没改（S33）。这一步绝不按回车。退回之后输入框没回来（屏幕认不出）同样回 `unknown`，带 `pasted: true`，客户端提示去终端看。

**结果。**

- `sent`、`reason`、`pasted` 同 `chat.send`，`reason` 不会是 `command`、`images`、`paste`。
- `command`：Claude、Codex 成功粘贴时给出命令原文。Claude 客户端等记录里出现文字和它相同的用户行（ADR-0024 的结束条件：确认、Esc 取消、直接生效都会写这一条）；Codex 带 `transcriptPath` 时等 §6.13 的 `model` 变成目标型号和等级（给了 `speed` 时 `speed` 也要是它），不带时看 `current`。
- `current`：Pi、OpenCode 切换成功时给出 agent 实际采用的模型和强度；agy 是按 §6.16 读到的当前值，协调者时带两个角色。Codex 不带 `transcriptPath` 时给状态行上读到的当前型号，格式同 §6.16 按窗格读的 `current`；和目标不同说明 Codex 拒绝了这次切换（型号不可用、等级不适用、档位不可用）。读不出来时省略，客户端当作已经换成，第一回合的记录（§6.13）会给出实际的值。

```jsonc
// OpenCode 首页换成目录里的另一个型号（ADR-0080），省略 effort 用模型默认
{"session": "ph-web-1", "agent": "opencode", "agentPid": 123, "binding": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "model": "local/deep"}
{"sent": true, "current": {"id": "local/deep", "name": "Deep"}}
// 已有会话两端不一致，采用 TUI 当前的选择
{"session": "ph-web-1", "agent": "opencode", "agentSessionId": "ses_7b1", "binding": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", "model": "local/deep"}
{"sent": true, "current": {"id": "local/deep", "name": "Deep"}}
```
- 切换可能弹确认框（ADR-0024）。这时 agent 自己记的状态是 `waiting`（Claude 的 `waitingFor` 是 `dialog open`，快照的 `waiting` 是 `dialog`），客户端照提示框读和答（§6.14、§6.21）。

**错误。** 同 `chat.send`。日志只记发了还是没发和 `reason`。

### 6.24 `fs.run` / `fs.cancel`

文件浏览里要递归的写操作（ADR-0059）：删除和复制。只由用户在文件浏览里的点击和按键发出，没有对应的 CLI，通道 A 没有这些方法，agent 调不到。新建、重命名、移动、改权限、保存和上传不在这里，直接用 SFTP（§0.2）。

```jsonc
// fs.run params：删除
{"op": "remove", "items": [
  {"path": "/home/u/proj/tmp", "kind": "dir"},
  {"path": "/home/u/proj/out.log", "kind": "file"},
  {"path": "/home/u/proj/latest", "kind": "link"}
]}
// fs.run params：复制到别的目录
{"op": "copy", "to": "/home/u/proj/backup", "items": [
  {"path": "/home/u/proj/src", "kind": "dir"},
  {"path": "/home/u/proj/notes.md", "kind": "file"}
]}
// fs.run params：创建副本，放在原处，名字被占就加后缀
{"op": "copy", "to": "/home/u/proj", "suffix": true, "items": [
  {"path": "/home/u/proj/notes.md", "kind": "file"}
]}
// fs.run result：作业已经接下，在后台执行
{"job": "fj_1"}

// fs.cancel params
{"job": "fj_1"}
// fs.cancel result
{}

// 事件：进行中，有进展时最多每 500 ms 一次
{"jsonrpc":"2.0","method":"fs.job","params":{"job": "fj_1", "op": "remove", "state": "running", "entries": 1200}}
// 事件：结束时发一次
{"jsonrpc":"2.0","method":"fs.job","params":{"job": "fj_1", "op": "remove", "state": "done", "entries": 48211, "elapsedMs": 2140}}
{"jsonrpc":"2.0","method":"fs.job","params":{
  "job": "fj_2", "op": "remove", "state": "failed", "entries": 3, "elapsedMs": 12, "failed": 2,
  "failures": [
    {"path": "/home/u/proj/out.log", "reason": "changed"},
    {"path": "/home/u/proj/tmp/cache/x", "reason": "permission"}
  ]
}}
// 事件：复制
{"jsonrpc":"2.0","method":"fs.job","params":{"job": "fj_3", "op": "copy", "state": "running", "entries": 310, "bytes": 52428800}}
{"jsonrpc":"2.0","method":"fs.job","params":{
  "job": "fj_3", "op": "copy", "state": "done", "entries": 1842, "bytes": 73400320, "elapsedMs": 950, "skipped": 1,
  "made": ["/home/u/proj/backup/src", "/home/u/proj/backup/notes.md"]
}}
{"jsonrpc":"2.0","method":"fs.job","params":{
  "job": "fj_4", "op": "copy", "state": "failed", "entries": 1840, "bytes": 73400308, "elapsedMs": 940, "failed": 1,
  "failures": [{"path": "/home/u/proj/notes.md", "reason": "exists"}],
  "made": ["/home/u/proj/backup/src"]
}}
```

**参数**

- `op`：`remove` 或 `copy`，其它值返回 `invalid_params`。
- `items`：1–2000 项，是用户在确认框里看到的那几个。`path` 是绝对路径（最多 16384 字节、不含 NUL、合法的 UTF-8），而且已经是规范形式（等于 `path.Clean` 的结果，所以没有 `..` 段和结尾的 `/`），不能是 `/`。`kind` 是终端列出它时的种类：`dir`（目录）、`link`（符号链接）、`file`（其余的：普通文件、FIFO、socket、设备）。
- `to`、`suffix`：只有 `copy` 有，`remove` 带了返回 `invalid_params`。`to` 是目标目录，规则同 `path`（可以是 `/`），`copy` 必须有；它不存在或不是目录时返回 `not_found`，不建作业。`suffix` 为真是"创建副本"。
- 不合规则返回 `invalid_params`，不建作业。`remove` 的 `path` 是 serve 的 home 目录、或者它的祖先时也返回 `invalid_params`：删掉 home 不会是用户在文件浏览里想做的事。

**删除**

- 按 `items` 的顺序逐项做。每一项先 lstat：已经不在了的算删掉了，不算失败（一项在另一项里面时就是这样）；种类和 `kind` 对不上的不删，记一条 `changed`。用户确认的是删一个文件，不能因为它被换成了目录就递归下去。
- 不跟随符号链接：`link` 删的是链接本身，目录里遇到的链接也只删链接。这一项所在的目录照常解析（它的路径里有符号链接是常事，如 `~/proj` 指向数据盘），之后的每一步都相对打开的目录描述符做。递归途中一个子目录在 lstat 之后被换成了别的东西（打开后发现不是同一个）时不进去，记 `changed`。
- 不跨挂载点：子目录和这一项不在同一个文件系统上（设备号不同）时不进去，记 `mount`，它和它的各级父目录留着。这一项本身是挂载点时照常删它里面的东西。
- home 按身份再认一次：serve 启动作业时记下 home 和它各级祖先的设备号和 inode（从打开的 home 逐级向上），递归中打开的任何目录（包括这一项本身）和其中一个相同时不进去、不删，记 `protected`。经符号链接或绑定挂载走到 home 的路径，字符串比对认不出来。
- 尽力而为，不是全有或全无：一个条目删不掉就记下来、接着删别的，和 `rm -rf` 一样。它的各级父目录因此也删不掉，不重复记。
- 这些核对把"被换掉"的窗口收到最后一次 lstat 和 unlink 之间，收不到零：Linux 没有按 inode 删除的调用。和 `rm -rf` 一样，同一个用户的别的进程在这一瞬间换上来的同类条目会被删掉。
- 不经 shell，不执行任何程序；路径按字面用。

**复制**

- 按 `items` 的顺序逐项做，每一项复制成 `to` 里的同名条目（`path` 的最后一段）。`to` 在作业开始时打开一次，照常解析符号链接，之后都相对这个目录描述符做。
- **不覆盖、不合并**：名字被占（包括悬空的符号链接）时这一项失败，记 `exists`。`suffix` 为真时改成换名字：依次试 `-1` 到 `-1000`，文件加在扩展名前（`notes.md` → `notes-1.md`，`.env` → `.env-1`），目录和符号链接加在末尾（`v1.2` → `v1.2-1`）；都被占了记 `exists`。
- **一项要么完整要么没有**：先复制到 `to` 里的临时名字 `.phroura-copy-<作业号>-<序号>`（目录在复制期间是 0700），这一项全部复制完才用不覆盖的改名换成最终的名字（`renameat2` 的 `RENAME_NOREPLACE`；文件系统不支持时退回先 lstat 再改名，中间有一个小窗口）。途中任何一个条目复制不了，这一项就失败：删掉临时的那一份，记那个条目的绝对路径和原因。各项之间互不影响，已经落成的留着。
- **只动自己建的那一份**：建临时份时记下它的身份（设备号和 inode），发布和清理之前都再认一次。临时名字下面换成了别的东西（别的进程把它挪走、又放了别的上来）时不发布、不删，这一项记 `changed`。作业开始前就在那里的同名条目同样不碰。
- 每一项先 lstat，种类和 `kind` 对不上的不复制，记 `changed`；这一项本身是 FIFO、socket、设备时记 `special`。
- **不能复制进自己里面**：`to` 就是这一项、或者在它里面时记 `inside`。按目录的身份（设备号和 inode，从 `to` 逐级向上）判断，不只比字符串。作业开始之后 `to` 才被挪进这一项里面的，递归走到它时认出来，同样记 `inside`，不会去复制正在生成的副本。
- 不跟随符号链接：链接照样建成链接，目标按字面。普通文件用 `O_NOFOLLOW` 打开，打开后再确认是同一个普通文件，不是的记 `changed`。目录里的 FIFO、socket、设备跳过，计入 `skipped`，不算失败。子目录在别的文件系统上时不进去，这一项失败，记 `mount`。
- **保留**：内容、九个权限位、修改时间（目录的在它里面的东西复制完之后设）。**不保留**：所有者（是 serve 的用户）、setuid、setgid、sticky、ACL、扩展属性、稀疏；硬链接各自复制成独立的文件。
- 空间或配额不够记 `space`。没有大小上限，受 10 分钟的时限约束。
- 不经 shell，不执行任何程序；路径按字面用。

**作业**

- `fs.run` 校验参数后立即返回作业号，在 worker 里执行：通道 B 的请求是逐个处理的，删一个 `node_modules` 要好几秒。作业号匹配 `^fj_[0-9]+$`，在一个 serve 里不重复。
- 一个 serve 同时最多 4 个 `fs.run` 的作业（和 `git.run` 的各算各的），再多的返回 `busy`。
- 每个作业最多 10 分钟，到时停下，`state` 为 `failed`、`reason: "timeout"`。`fs.cancel` 让作业在下一个条目之前停下（复制大文件时在下一块之前），事件的 `state` 为 `canceled`；作业号不存在或已经结束 → `not_found`。停下时已经删掉的不会回来；复制停下或超时时，正在做的那一项的临时份删掉，已经落成的各项留着。
- serve 退出时（断线）作业停在半路，不发事件；终端重连后按重新读到的目录显示。复制的作业在 serve 退出前先停下并删掉临时份，最多等 5 秒；serve 被杀掉时临时份会留下，名字以 `.phroura-copy-` 开头。卡在文件系统调用里的作业（挂住的网络盘）取消不了，serve 要等那次调用返回才退出。

**事件 `fs.job`**

- `state`：`running`（进度）、`done`（每一项都做成了；删除时本来就不在的也算）、`failed`（有没做成的，或者超时）、`canceled`。后三种各发一次，之后这个作业号不再出现。
- `entries`：到这一刻删掉或复制好的条目数，文件、链接、目录都算，删除时本来就不在的不算；复制失败的那一项里已经复制又删掉的照样算在内，它只是进度。`bytes`：只有复制有，到这一刻写出的字节数。`running` 只在这两个数变了时才发。
- `elapsedMs`：结束的事件才有。
- `failed`、`failures`：有没做成的才有。`failed` 是总数，`failures` 是前 20 条，`path` 是做不成的那个条目的绝对路径（复制时是源这边的），`reason` 是 `changed`、`mount`、`protected`（是 home 或它的祖先，只有删除有）、`permission`（没有权限，包括父目录不可写）、`busy`（正被占用，如挂载点本身）、`exists`、`inside`、`special`、`space`（这四个只有复制有）、`io`（其它）之一。`path` 是服务器上的名字，按不可信文本显示。
- `skipped`：只有复制有，不为 0 时才有：跳过的 FIFO、socket、设备的个数。
- `made`：只有复制的结束事件有，有落成的才有：落成的各项在 `to` 里的绝对路径，按 `items` 的顺序，最多前 20 条。
- `reason`：整个作业停下的原因，现在只有 `timeout`。

**日志。** serve 的日志只记 `op`、项数、`entries`、`bytes`、`failed`、`skipped`、结束状态和耗时，不记路径。

---

### 6.25 `subagents.subscribe` / `subagents.unsubscribe`

一个对话此刻的子代理、工作流和委派轮次，给窗格标签条上的胶囊和右栏的子代理面板用（ADR-0067）。内容和 `chat.rows` 的 `agents`、`delegations`（§6.13）是同一份，只是不跟着 Chat：中栏显示终端、或者 Chat 没开时也要它。不读记录行，不发行。没有对应的 CLI，agent 调不到。

```jsonc
// subagents.subscribe params
{"subscriptionId": "sa_1", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"}
// subagents.subscribe result
{}
// 事件：两样各自完整的当前值，省略就是没有
{"jsonrpc":"2.0","method":"subagents.changed","params":{"subscriptionId": "sa_1", "agents": {"subagents": [{"id": "a0d2e7c27f780bee3", "toolId": "toolu_05", "type": "Explore", "label": "Find the callers", "model": "haiku", "state": "done", "startedAt": "2026-11-17T05:58:02Z", "endedAt": "2026-11-17T06:01:10Z"}, {"id": "a88e9e908d2e49469", "toolId": "toolu_07", "type": "general-purpose", "label": "Survey the store module", "state": "running", "startedAt": "2026-11-17T06:03:15Z"}]}, "delegations": {"rounds": [{"id": "sp_3f9a1c0d2b4e6f70", "name": "chat-ready", "round": 1, "kind": "codex", "preset": "impl", "mode": "tui", "session": "ph-telescopefish-3", "verdict": "working", "startedAt": "2026-11-17T06:00:41Z", "seconds": 252}]}}}
// 订阅之后第一条什么都没有时也发：两样都省略
{"jsonrpc":"2.0","method":"subagents.changed","params":{"subscriptionId": "sa_2"}}
// subagents.unsubscribe params
{"subscriptionId": "sa_1"}
// subagents.unsubscribe result
{}
```

- `subscriptionId` 匹配 `^sa_[0-9A-Za-z_-]{1,64}$`，由终端生成；同一个 ID 的订阅还在时回 `invalid_params`。一个 serve 最多 16 个（`proto.MaxSubagentsSubscriptions`），和 Chat 的订阅分开算，超出回 `too_large`。
- `agent` 和 `path` 的规则同 `chat.subscribe` 的主对话：agent 不支持 Chat 回 `unsupported`；`path` 不是干净的绝对路径回 `invalid_params`，不符合这个 agent 的记录布局回 `not_found`，错误信息不带路径。子代理自己的记录（§6.13 "Claude 子代理的记录"，agy 首行是 `SYSTEM_MESSAGE` 的记录）也回 `not_found`：子代理不再分派东西给这里看。文件还不存在不算不满足，订阅照样成功，之后照常读旁边的文件。
- **事件。** 订阅的结果发出之后立即读一次，发第一条 `subagents.changed`，什么都没有也发（两样都省略），终端据此知道"读过了，没有"。之后 serve 最多每秒看一次，两样里有一样和这个订阅上一条发出的不同才发。每条都带两样各自完整的当前值，**省略就是没有**，不是"没变"：这里和 `chat.rows` 不同，没有行把事件连起来，终端每次整个替换即可。
- `agents` 同 §6.13 的 `agents`：读法、状态、时刻、上限、规范化都一样，只有读得出的 agent 才带（现在是 Claude 和 agy，ADR-0110）。`delegations` 同 §6.13 的 `delegations`：只在适配器认得出记录的对话标识时带（现在是 Claude 和 agy），选轮次、字段、上限一样。一项都没有的省略。两样分开读，一样读不出不影响另一样。
- 读不到（目录没有、格式变了、超过大小）不是错误，当作没有；订阅不因此结束，也没有 `ended` 事件。订阅一直到 `subagents.unsubscribe`、通道 B 关闭或 serve 退出，之后不会自己恢复：终端在下一个 serve 上重新订阅，从头收第一条。
- `subagents.unsubscribe`：ID 不存在回 `not_found`。返回后不再有它的事件；已经在路上的，终端按 ID 丢掉。
- 慢的磁盘不能拖住通道 B：读放在订阅自己的 worker 里，缓存同 `chat.rows`（按文件的身份、大小、修改时间，结束了的轮次不每秒重算）。
- 内容是不可信文本，同 §6.13。serve 的日志只记 ID 和失败的原因，不记路径和代理的文字。新增的方法，不升协议版本。

### 6.26 `launch.set` / `launch.get` / `launch.start`

启动设置在服务器上的镜像，和按它新建会话（ADR-0068）；协调者会话也由它新建（ADR-0130）。桌面的启动命令、恢复命令和会话记录目录存在本机（ADR-0006），手机拿不到；桌面每次连上 serve 把它们发布到服务器，手机读出来显示，并请 serve 按它新建、恢复。手机不发命令行，命令和会话名由 serve 定。桌面自己新建时仍按本机设置拼命令、调 `tmux.newSession`。没有对应的 CLI，agent 调不到。

```jsonc
// launch.set params：桌面每次 hello 之后发一次，用户改了这几项设置时再发
{
  "agents": [
    {"kind": "claude", "command": "claude", "resume": "claude --resume {id}", "roots": ["~/.claude", "~/.claude-profiles/*"]},
    {"kind": "codex", "command": "command codex --yolo", "resume": "command codex --yolo resume {id}", "roots": ["~/.codex"]},
    {"kind": "pi", "command": "pi", "resume": "pi --session {id}", "roots": ["~/.pi/agent"]},
    {"kind": "agy", "command": "agy", "resume": "agy --conversation {id}", "roots": ["~/.gemini"]}
  ],
  "order": ["claude", "codex"],
  "coordinator": {"system": "This session is a coordinator. Hand implementation, fixes and their review to sub-agents with `phroura delegate` (assign a reviewer with `--review`), following your delegation skill. Do not edit code, read diffs or run the verification yourself; track progress, act on the reviewers' verdicts as the skill says, and report to the user. Do work yourself only when the user asks you to."}
}
// launch.set result
{"changed": true}

// launch.get params
{}
// launch.get result
{
  "agents": [
    {"kind": "claude", "command": "claude", "resume": "claude --resume {id}", "roots": ["~/.claude", "~/.claude-profiles/*"], "source": "terminal", "roles": ["coordinator"]},
    {"kind": "codex", "command": "command codex --yolo", "resume": "command codex --yolo resume {id}", "roots": ["~/.codex"], "source": "terminal"},
    {"kind": "pi", "command": "pi", "resume": "pi --session {id}", "roots": ["~/.pi/agent"], "source": "terminal"},
    {"kind": "agy", "command": "agy", "resume": "agy --conversation {id}", "roots": ["~/.gemini"], "source": "terminal"}
  ],
  "order": ["claude", "codex", "pi", "agy"],
  "at": "2026-11-17T09:00:00Z"
}
// 这台服务器还没被新版桌面连过
{
  "agents": [
    {"kind": "claude", "command": "claude", "resume": "claude --resume {id}", "roots": ["~/.claude", "~/.claude-profiles/*"], "source": "default", "roles": ["coordinator"]},
    {"kind": "codex", "command": "codex --no-daemon", "resume": "codex --no-daemon resume {id}", "roots": ["~/.codex"], "source": "default"},
    {"kind": "pi", "command": "pi", "resume": "pi --session {id}", "roots": ["~/.pi/agent"], "source": "default"},
    {"kind": "agy", "command": "agy", "resume": "agy --conversation {id}", "roots": ["~/.gemini"], "source": "default"}
  ],
  "order": ["claude", "codex", "pi", "agy"]
}

// launch.start params
{"agent": "claude", "cwd": "/home/u/proj"}
{"agent": "codex", "cwd": "~/proj", "resume": "0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b", "cols": 120, "rows": 36}
// 协调者会话（ADR-0130）
{"agent": "claude", "cwd": "/home/u/proj", "role": "coordinator"}
// launch.start result
{"name": "ph-proj-2"}
```

**能启动的 agent。** `proto.Agents` 里带默认启动命令的 kind：Claude Code、Codex、pi、agy（Gemini 只识别，没有）。默认值从桌面的 `view.AgentInfo` 挪进 proto，桌面和 serve 共用一份：

| kind | 启动命令 | 恢复命令 | 会话记录目录 |
|---|---|---|---|
| `claude` | `claude` | `claude --resume {id}` | `~/.claude`、`~/.claude-profiles/*` |
| `codex` | `codex --no-daemon` | `codex --no-daemon resume {id}` | `~/.codex` |
| `pi` | `pi` | `pi --session {id}` | `~/.pi/agent` |
| `agy` | `agy` | `agy --conversation {id}` | `~/.gemini` |

**`launch.set`。**

- `agents`：能启动的 agent 各至多一项，不重复。`command` 必填，1–4095 字节；`resume` 可选，空或省略表示这个 agent 不能恢复，可以不含 `{id}`（同桌面：照原样执行）；两者都要过 `ValidInputLine`（§6.5 `input` 的规则）。`roots` 可选，0–32 项（`MaxSessionRoots`），每项 1–4096 字节、不含控制字符，是绝对路径、`~` 或以 `~/` 开头，可以带 `*`（§6.7）；空数组或省略表示默认值。桌面发的是填上默认值之后的有效值。
- `order`：可选，桌面项目行快捷区里 agent 的先后（不含 shell 和预设），kind 取自 `agents`，不重复。
- `coordinator`：可选，协调者会话的设置（ADR-0130）。`system` 是追加给协调者的说明，合法 UTF-8，不含 NUL，有非空白字符，最多 65536 字节（`MaxSpawnSystemBytes`）；它经命令替换进 argv，末尾的换行到不了 agent；含服务器上发布的通道 A token 或 `phone.token` 时回 `invalid_params`（不变量 3：它会进 agent 的上下文和 argv）。桌面发的是填上缺省之后的有效值；缺省是 `proto.DefaultCoordinatorSystem`，即上面例子里的那段。省略时 `launch.start` 用缺省。
- 任何一项不合格、或者写出的文件会超过 256 KiB（`launch.get` 读的上限）时回 `invalid_params`，什么都不写。
- 写 `~/.phroura/launch.json`：一行 JSON `{"version": 1, "at": "<RFC 3339，UTC，精确到秒>", "agents": [...], "order": [...], "coordinator": {...}}`，`agents`、`order`、`coordinator` 照参数，没给 `coordinator` 时不写这一项。同目录临时文件再 rename，文件 0600；`~/.phroura` 或文件是符号链接、属主不是当前用户时回 `internal_error`，不写。`agents`、`order`、`coordinator` 和文件里的相同时不写（`at` 不变），`changed` 为 `false`。
- 只有桌面调用它，桌面不从服务器读回。几台桌面都连这台服务器时，后写的为准。

**`launch.get`。**

- `agents`：每个能启动的 agent 一项，顺序同 `order`。`source` 为 `terminal` 时各字段取自 `launch.json`，为 `default` 时取上面的默认值；`roots` 在文件里为空时取默认值，`source` 仍是 `terminal`。`resume` 为空时省略。
- `roles`：可选，这个 agent 能开成的角色，现在只有 `"coordinator"`：`proto.Agents` 里它的 `CoordinatorWait` 是 `background`、有 `CoordinatorFlag`（ADR-0130）。手机据此决定给不给"协调者"的入口。
- 文件不存在、读不出、超过 256 KiB、`version` 不是 1，或者不是当前用户拥有的常规文件（不跟随符号链接）时，全部取默认值。文件里不合格的一项，和文件里没有的 agent（桌面比 helper 旧时可能没有），各自取默认值。
- `order`：文件里的 `order` 里还能启动的 kind，接着是其余的、按 `proto.Agents` 的顺序。
- `at`：文件的 `at`，全部取默认值时省略。
- 命令和路径来自用户的设置，客户端照常按不可信文本显示。

**`launch.start`。**

- `agent`：能启动的 kind，否则 `invalid_params`。
- `cwd`：同 `tmux.newSession`（绝对路径，或 `~`、以 `~/` 开头），不是已有的目录回 `not_found`。
- `resume`：可选，要恢复的对话 ID，必须过 `ValidAgentSessionID`（§6.7），否则 `invalid_params`；这个 agent 没有恢复命令时同样回 `invalid_params`。
- `role`：可选，现在只有 `"coordinator"`（ADR-0130），这个 agent 的 `launch.get` 里没有这个角色时回 `invalid_params`。同时带 `resume` 时，这个对话（同一 `agent`、`id`）必须记在 `roles.json` 里（§6.5），否则 `invalid_params`：普通对话不能靠恢复变成协调者（S41），标出来就是错的。
- `cols`、`rows`：同 `tmux.newSession`。
- 命令：按 `launch.get` 的规则取这个 agent 的启动命令；带 `resume` 时取恢复命令，把每个 `{id}` 换成它。结果再过一次 `ValidInputLine`，不过回 `invalid_params`。
- **带 `role` 时**（ADR-0130）：
  1. 说明取 `launch.json` 的 `coordinator.system`，没有或不合格时取 `proto.DefaultCoordinatorSystem`；含通道 A token 或 `phone.token` 时回 `invalid_params`。
  2. 写 `~/.phroura/coordinator.md`：同目录临时文件再 rename，0600，内容相同不写；`~/.phroura` 或文件是符号链接、属主不是当前用户时回 `internal_error`。几个协调者会话共用这一份：说明在进程启动时读进去，之后改了只影响新对话（恢复的对话沿用第一次请求时的那份，S41）。
  3. 命令后面接一个空格、`CoordinatorFlag`、一个空格和 `"$(cat '<coordinator.md 的绝对路径>')"`；恢复时也接（S41：Claude 恢复时沿用对话里的那份、不会出现两份，不接的话恢复后 `/clear` 开出的对话就没有说明了）。路径含 `'`、`\` 或控制字符时回 `internal_error`。
  4. 登录 shell 的检查同 `agent.launch`（§6.12 第 1 步）：按 `default-shell` 选 shell，不认识的回 `unsupported`，fish 低于 3.4 回 `unsupported`（不认 `$(...)`）；整行超过 4095 字节回 `invalid_params`；再用同一个 shell 只解析不执行，不过回 `invalid_params`，shell 不在或超时跳过这一项。
  5. `options` 另加 `@phroura-role`：`coordinator`，和 `status` 在同一次 tmux 调用里写（§6.5 的 `role` 认这个选项）。
- 会话名：`proto.SessionName`（原来的 `view.SessionName`）。文件夹名是 `cwd` 展开、整理后的最后一段，`cwd` 就是家目录时是 `~`；其中的 `.`、`:`、`~`、`/`、`#`、`$`、`\`、空白、控制字符和格式字符换成 `_`，去掉两头的 `_`；剩下为空时，`cwd` 是 `/` 的写 `root`，否则写 `home`。名字是 `ph-<文件夹名>-<n>`，`n` 从 1 起取第一个 tmux 里还没有的；整个名字超过 64 个字符时截短文件夹名。tmux 报会话已存在（另一个客户端同时建了同名的）时 `n` 加一重试，最多 16 次，还不行回 `internal_error`。

  | `cwd` | 已有的会话 | 名字 |
  |---|---|---|
  | `/home/u/proj` | 无 | `ph-proj-1` |
  | `/home/u/proj` | `ph-proj-1` | `ph-proj-2` |
  | `/home/u`（家目录） | 无 | `ph-home-1` |
  | `/` | 无 | `ph-root-1` |
  | `/srv/my app.v2` | 无 | `ph-my_app_v2-1` |
- 然后同 `tmux.newSession`：`input` 是上面的命令，`options` 是 `{"status": "off"}`（和桌面新建的一样，桌面挂上去时没有 tmux 的状态栏），会话建好就返回会话名，不等 agent 起来。
- 不检查 agent 起没起来：客户端看快照里这个会话的窗格有没有认出这个 kind（§6.5），自己定超时。
- 错误：服务器没有 tmux 回 `unsupported`；别的 tmux 失败回 `internal_error`。命令、路径和说明不进日志和错误信息，日志只记 kind、是不是恢复、`role` 和结果。
- 手机这把钥匙以后要限制到手机用得到的方法时（ADR-0047 第 6 条），放行 `launch.start` 和 `tmux.killSession`，不放行带 `input` 的 `tmux.newSession`。

### 6.27 `agent.models`

预设编辑器里模型和思考强度的选项（ADR-0073）：按 kind 读这台服务器上这个 agent 能选的模型。不绑定会话；和 §6.16 的 `chat.models` 不同，不看前台进程。没有对应的 CLI，agent 调不到。

```jsonc
// agent.models params
{"agent": "codex"}
// agent.models result
{"models": [{"id": "gpt-6.2-sol", "name": "GPT-6.2-Sol", "efforts": ["low", "medium", "high", "xhigh", "max", "ultra"], "defaultEffort": "low", "tiers": ["priority", "ultrafast"]}, {"id": "gpt-6-luna", "name": "GPT-6-Luna", "efforts": ["low", "medium", "high", "xhigh", "max"], "defaultEffort": "medium", "tiers": ["priority"]}]}
// agy：同一系列的 id 合成一项
{"models": [{"id": "gemini-4-hydrogen", "name": "Gemini 4 Hydrogen", "efforts": ["low", "medium", "high", "xhigh"]}, {"id": "gemini-pro-orchestrator-g1-pro", "name": "Orchestrator (Argon)"}]}
// claude：别名，加上 Claude Code 缓存里的额外选项
{"models": [{"id": "opus", "name": "Opus"}, {"id": "fable", "name": "Fable"}, {"id": "sonnet", "name": "Sonnet"}, {"id": "haiku", "name": "Haiku"}, {"id": "claude-fable-5-2[1m]", "name": "Fable"}]}
// 取不到
{"models": []}
```

- `agent`：`proto.Agents` 里声明了 `ModelCatalog` 的 kind（`claude`、`codex`、`agy`）。不是登记过的 kind 回 `invalid_params`，登记过而没有声明的回 `unsupported`。
- `models`：0–64 项（`MaxAgentModels`），按下面各 agent 的顺序，`id` 不重复，超出的丢掉。每一项：
  - `id`：预设的 `model` 能写的值（`ValidPresetModel`：1–128 字节的 ASCII 字母、数字和 `._:/@[]-`），不合格的那一项丢掉。
  - `name`：显示名，最多 64 字节、不含控制字符，不合格或和 `id` 相同时省略。是不可信文本，终端清洗后显示。
  - `efforts`：这个模型支持的思考强度，1–16 项，每项 1–16 个小写字母（`ValidPresetEffort`），不重复，不合格的那一档丢掉。不知道时省略，终端按模板的全部档位处理。原样返回 agent 说的（Codex 的 `ultra` 也在），哪些能进预设由终端按模板定（ADR-0018）。
  - `defaultEffort`：在 `efforts` 里时才返回。
  - `tiers`：标准以外这个模型支持的服务等级，0–8 项（`MaxAgentModelTiers`），每项 1–32 字节的 `[a-z_]`，不重复，不合格的那一档丢掉；不知道或一档都没有时省略，终端按模板的全部档位处理。原样返回 agent 的叫法，模板里哪一档对应哪个名字由终端定（ADR-0102）。
- **回复的顺序**：通道 B 的请求逐个处理，这个方法例外：serve 收下后马上接着处理后面的请求，读完才回复，回复可能排在后来请求的回复之后（`agy models` 要联网）。终端按 `id` 对回复，不依赖它的位置。
- **环境**：用 serve 自己的环境，不取 §6.8"环境"那份登录 shell 的环境（那要以交互方式跑一次用户的 rc）。`CODEX_HOME`、`CLAUDE_CONFIG_DIR` 取 serve 环境里的，只认绝对路径；家目录取 serve 的 `HOME`。可执行文件先在 serve 的 `PATH` 里找，找不到再看 `$HOME/.local/bin/` 下的同名文件，要是当前用户能执行的常规文件。外部命令继承 serve 的环境（Codex 的内置目录除外，见下）。
- **`codex`**：先读 `$CODEX_HOME/models_cache.json`（没设或不是绝对路径时 `~/.codex/models_cache.json`），规则同 §6.16：当前用户拥有的常规文件，末段不跟随符号链接，最多 4 MiB，只取 `visibility` 为 `list` 的，按 `priority` 从小到大、同优先级保留目录顺序，`efforts` 取 `supported_reasoning_levels` 的顺序，`defaultEffort` 取 `default_reasoning_level`，`tiers` 取 `service_tiers` 里每项的 `id`、按目录顺序（Codex 只按它判断一个模型能不能用某档，`additional_speed_tiers` 不算）。读不到或一项都没有时，按上面的规则找 `codex`，在隔离目录里运行 `debug models --bundled`（隔离的环境同 §6.16），限时 2 秒，在自己的会话里，结束或超时时连它起的进程一起杀（npm 装的 `codex` 是起原生程序的包装）。一项里个别字段类型不对时只丢那个字段（显示名、默认档位、某一档强度或服务等级），不丢整项。
- **`agy`**：按上面的规则找 `agy`，在家目录里运行 `agy models`，限时 15 秒，在自己的会话里（setsid），结束或超时时连它起的进程一起杀（1.5.10 实测正常退出后不留进程），stdin 是 `/dev/null`，stdout 最多读 1 MiB，stderr 丢弃；退出码非 0、超时、超出上限都算取不到。stdout 里含一个制表符的行是 `<id>\t<显示名>`，其余行（"Fetching available models..."）跳过。id 以 `-low`、`-medium`、`-high`、`-xhigh`、`-max` 结尾、去掉后还剩东西的，按去掉后的系列合成一项：`efforts` 是出现过的档位，按 low、medium、high、xhigh、max 排；`name` 取第一次出现的那行的显示名，去掉末尾的空格加括号（"Gemini 4 Hydrogen (High)" → "Gemini 4 Hydrogen"），括号里不是档位名时不去。不以档位结尾的 id 照原样一项，没有 `efforts`。系列 id 和不带档位的 id 相同时合成一项。顺序按每个系列第一次出现的位置。不写 `defaultEffort`。
- **`claude`**：先是固定的别名 `opus`、`fable`、`sonnet`、`haiku`，名字 Opus、Fable、Sonnet、Haiku（`proto.ClaudeModelAliases`）。再读 `$CLAUDE_CONFIG_DIR/.claude.json`（没设或不是绝对路径时 `~/.claude.json`），读法同 Codex 的缓存（拥有者、末段不跟随符号链接），最多 16 MiB；取顶层 `additionalModelOptionsCache` 数组里每项的 `value` 作 `id`、`label` 作 `name`，排在别名后面，和别名重复的跳过。读不到、不是数组、某一项不合格都只是少了那些项。不写 `efforts`。
- 服务器上没装、读不出、超时都返回空 `models`，不报错。读文件、运行命令的细节（路径、输出、退出码）不进日志和错误信息。
- 终端只在用户打开预设编辑器、或者点"刷新"时调用，结果在这次连接里缓存；调用时限 20 秒。

### 6.28 `chat.search` / `sessions.search`

手机的搜索（ADR-0074）：`chat.search` 在一个 Chat 订阅的记录里搜（会话内搜索），`sessions.search` 在所有对话的记录里搜（主页的搜索）。解析和匹配放在 serve，不显示的内容不传过 SSH。没有对应的 CLI，agent 调不到。

```jsonc
// chat.search params：在订阅 cs_1 的记录里，从最后一条完整的记录往前搜
{"subscriptionId": "cs_1", "text": "useTagFilter", "scope": "conversation", "maxHits": 50}
// 接着往前搜：before 取上一次结果的 start；scope 为 all 时连思考、工具调用和结果一起搜
{"subscriptionId": "cs_1", "text": "useTagFilter", "scope": "all", "before": 31024, "maxHits": 50}
// chat.search result：新的在前；搜过的是 [start, end)，start 为 0 表示到了开头
{"hits": [{"offset": 48213, "index": 1, "at": "2026-11-07T10:40:02.511Z", "kind": "text", "before": "…先看 ", "match": "useTagFilter", "after": " 的依赖数组，选中两个标签时它没有重新计算"}, {"offset": 31890, "index": 0, "at": "2026-11-07T10:33:25.373Z", "kind": "user", "before": "", "match": "useTagFilter", "after": " 是不是漏了依赖？"}], "start": 31024, "end": 52000}
// 工具调用和结果的命中
{"hits": [{"offset": 33500, "index": 0, "at": "2026-11-07T10:33:48.002Z", "kind": "toolUse", "tool": "Read", "before": "src/search/", "match": "useTagFilter", "after": ".ts"}, {"offset": 41200, "index": 0, "at": "2026-11-07T10:33:59.410Z", "kind": "toolResult", "before": "…FAIL src/search/", "match": "useTagFilter", "after": ".test.ts › keeps both tags…"}], "start": 0, "end": 31024}
// 记录还不存在
{"hits": [], "start": 0, "end": 0}

// sessions.search params：最近 30 天里、三种 agent 的对话
{"text": "useTagFilter", "scope": "conversation", "since": "2026-10-19T00:00:00Z", "limit": 20, "roots": {"claude": ["~/.claude", "~/.claude-profiles/*"]}}
// 接着搜同一段：cursor 取上一次结果的 next，其余参数照旧
{"text": "useTagFilter", "scope": "conversation", "since": "2026-10-19T00:00:00Z", "limit": 20, "cursor": "AAAAAGdK3VQ7msoAL2hvbWUvdS8uY2xhdWRlL3Byb2plY3RzLy1ob21lLXUtcHJvai84ZjNjMmEuanNvbmw"}
// 更早的：before 取上一段的 since，不给 since
{"text": "useTagFilter", "scope": "conversation", "before": "2026-10-19T00:00:00Z", "limit": 20}
// sessions.search result：按记录文件的修改时间从新到旧；next 省略表示这一段搜完了，reached 是搜到了哪里
{"conversations": [{"agent": "claude", "id": "8f3c2a", "cwd": "/home/u/proj", "title": "搜索页的标签筛选", "startedAt": "2026-11-07T10:30:00Z", "updatedAt": "2026-11-07T11:02:00Z", "root": "/home/u/.claude", "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "hits": [{"offset": 48213, "index": 1, "at": "2026-11-07T10:40:02.511Z", "kind": "text", "before": "…先看 ", "match": "useTagFilter", "after": " 的依赖数组"}], "more": false}], "next": "AAAAAGdK3VQ7msoAL2hvbWUvdS8uY2xhdWRlL3Byb2plY3RzLy1ob21lLXUtcHJvai84ZjNjMmEuanNvbmw", "reached": "2026-11-07T11:02:00Z"}
// 没有命中
{"conversations": []}
```

**共同的参数**

- `text`：要找的文字，字面的，不是正则。1–256 个字符（rune），不能全是空白，不含控制字符、格式字符（Unicode Cf）、U+2028/U+2029 和 U+FFFD，否则回 `invalid_params`（同 §6.5 `tmux.search` 的 `text`，多了"不能全是空白"）。客户端去掉两头的空白再发。
- `scope`：`conversation`（省略时）或 `all`，别的值回 `invalid_params`。
  - `conversation`：`kind` 为 `user`、`text` 的行（`fromThinking` 的正文也算），比 `text`。
  - `all`：再加 `thinking`（比 `text`）、`toolUse`（依次比 `title`、`summary`、`text`）、`toolResult`（比 `text`）。
  - `notice` 行都不搜。

**匹配**

- 行是 serve 按 §6.13 会发出的那一行：同一个适配器，经过各项限长（`MaxChatTextBytes`、`MaxChatRowBytes` 截断之后的文字）。所以命中的字在客户端拿到的那一行里一定有。`skipped` 的行（太大没有解析）不搜。
- 按 Unicode 的简单大小写折叠比较（Go 的 `strings.EqualFold` 的规则），不做别的规范化：空白、全角半角、Markdown 的记号都照原样。
- 一行最多一条命中：按上面的字段顺序，取第一个含有它的字段里的第一处。
- serve 可以先按记录的原始字节粗筛，再交给适配器精确匹配；粗筛不能漏掉按上面的规则会命中的行（JSON 里的转义、Codex 和 agy 的 `\uXXXX` 都要考虑）。

**命中**（`ChatSearchHit`）

- `offset`、`index`：行的身份，同 §6.13 `ChatRow` 的 `offset`（记录行的起点）和它在这一行里的序号。`at` 是行的时间，没有时省略。`kind` 是行的种类。`tool` 只在 `toolUse` 有，是它的工具名。
- `before`、`match`、`after`：摘录。`match` 是命中的那一段，照记录里的大小写；`before` 是它前面最多 40 个 rune，`after` 是后面最多 80 个 rune，到字段的头尾为止。三段里连续的空白（含换行）折成一个空格，`before` 在字段开头之后被截断时以"…"开头，`after` 在字段结尾之前被截断时以"…"结尾。都是不可信文本，客户端清洗后显示。
- 不给命中在行里的位置：客户端在自己拿到的行里按同样的规则再找一次，用来标出命中的字。

**`chat.search`**

- `subscriptionId`：一个开着的 `chat.subscribe`。不存在、已经结束时回 `not_found`。OpenCode 的订阅和 Pi 的分支订阅回 `unsupported`。记录还不存在时回 `{"hits": [], "start": 0, "end": 0}`。
- `before`：从这里往前搜，必须是行首、不超过文件大小，否则回 `invalid_params`。省略时取此刻最后一条完整记录的末尾，结果的 `end` 就是它。为 0 时回空结果，`start`、`end` 都是 0。
- 一条条记录往前读，命中按 `(offset, index)` 从大到小排。`start` 是这次读到的最前面那条记录的起点，接着搜就以它为 `before`；为 0 表示到了开头。
- `maxHits`：省略或为 0 时 50，其它值要在 1–200 之间。一条记录的命中一起给：放进下一条记录会超过 `maxHits` 时就停在它前面；只有第一条记录本身就超过时截到 `maxHits`，它剩下的命中不再给。
- 一次最多扫 64 MiB 的原始内容、最多 2 秒，到了就停在当时的记录边界，`start` 大于 0、命中可以为空：客户端接着要。
- 同一个订阅上新的 `chat.search` 来了，还在跑的那次停下、回 `cancelled`；`chat.unsubscribe` 也让它回 `cancelled`。

**`sessions.search`**

- 候选和 §6.7 `sessions.list` 同一批：同样的适配器、`roots`（规则、默认值和展开同 §6.7）、跳过子代理和 `sdk-`、`exec` 的规则，同一段对话在几个配置目录里时取最新的那份。`agents` 是 `claude`、`codex`、`agy` 里的几个，省略是三个都搜；给了别的 kind（包括 `pi`）回 `invalid_params`。
- 时间段按记录文件的修改时间算：`since`（含）到 `before`（不含），都是 RFC 3339，可以只给一个或都不给，不合格回 `invalid_params`。候选按修改时间从新到旧、同时间按路径排，一段对话一段对话地搜。
- 每段对话从记录的末尾往前搜，命中按 `(offset, index)` 从大到小，最多 3 条；找到第 4 条就停下，`more` 为 `true`。没有命中的对话不列。列出来的对话带 `sessions.list` 的全部字段（`title` 等的规则同 §6.7），加 `hits` 和 `more`。
- `limit`：最多列几段对话，省略或为 0 时 20，其它值要在 1–100 之间。
- 一次最多 2 秒（不算找候选的时间，那一步受 §6.7 的时限管），到了在两段对话之间停下；已经开始的一段搜完再停。列满 `limit`、时间到了，或者这一段里还有没搜的候选时给 `next`；省略表示 `since` 到 `before` 这一段搜完了。
- `reached`：和 `next` 一起给，是这一页最后搜过的那段对话的记录文件修改时间（RFC 3339）：这一段里比它新的都搜过了。客户端拿它告诉用户搜到了哪天，接着搜仍然用 `cursor`。
- `cursor`：上一次结果的 `next`，原样传回，其余参数要和那次一样；不是 serve 给出的回 `invalid_params`。它记的是搜到了哪个修改时间、哪个路径，期间有对话更新了，可能漏掉或重复一段，客户端按 `(agent, id)` 去重。
- 这个 serve 上新的 `sessions.search` 来了，还在跑的那次停下、回 `cancelled`。
- 查询的文字不进日志。

**回复的顺序**：两个方法都同 §6.27 `agent.models`：serve 收下后马上接着处理后面的请求，搜完才回复，回复可能排在后来请求的回复之后。客户端按请求 id 对回复。

**旧的 helper**：不认这两个方法时回 `method_not_found`；客户端据此说明要先用桌面端连一次服务器（ADR-0047：手机不部署 helper）。

### 6.29 `chat.fill`

把用户写的一句话填进提示框自带的输入栏，作为这个框的回答（ADR-0083）：提问框的 "Type something"、权限框 `No` 的补充说明、计划框的 "Tell Claude what to change"。手机和桌面的提示框面板都用（ADR-0124）。模型收到的是这一次调用的结果，没有单独的"用户拒绝"，Claude 的 Code Mode 下也一样（Esc 加 `chat.send` 在 Code Mode 下只拒绝代码里的那次调用，模型会先对拒绝回话）。客户端先用 `chat.prompt` 带 `content` 读到 `form.input` 和令牌，用户写好之后带着令牌来；serve 在窗格锁里做完到达、确认、粘贴和提交。没有对应的 CLI，agent 调不到。

```jsonc
// chat.fill params
{"session": "ph-web-1", "agent": "claude",
 "token": "e209c419d4b9019715b5a95764d10abc9a354fd0edab96fd7ea278c5691af1e0",
 "text": "用 Redis 吧，\n先只存会话"}
// chat.fill result：填好了，提交了这一页（多选：填好了，离开了输入栏）
{"sent": true}
// 输入栏里已经有字，什么都没按
{"sent": false, "reason": "draft"}
// 字粘贴进去了，没在输入栏里看到，没有提交
{"sent": false, "reason": "unconfirmed", "pasted": true}
```

- `session`、`agent`：按 `chat.ready` 的规则。`agent` 必须有 `proto.Agents` 的 `ChatFill`（目前有 Claude、agy），否则回 `unsupported`。
- `token`：同 §6.21。
- `text`：合法 UTF-8，不超过 16 KiB；按 §6.20 的发送文字规则整理（换行统一成 LF，去掉 LF、Tab 以外的控制字符，去掉末尾空白），不查 `ChatTerminalPrefixes` 和命令名单（§6.20），也不补 `ChatCompletionPrefixes` 的空格：输入栏里的 `!`、`/`、`@` 只是字。整理后为空回 `invalid_params`：空的输入栏上按回车等于取消，什么都没回答（S31）。
- **判断**：同 §6.21：拿锁，报 `busy`；模式、前台、agent 自己记的 `waiting`；定位，算令牌，对不上报 `changed`。令牌对上之后，`form` 没有 `input` 报 `noInput`，`input` 有 `text` 报 `draft`，都什么都没按。
- **序列**，每一步对不上就停，报对应的 `reason`。按键和粘贴都发给核对过的那个窗格（`%<id>`），不按会话名寻址：中途切了活动窗格也不会落到别处。
  1. 按到达输入栏的键（见下面 Claude 的规则），键之间隔 50 ms。
  2. 每 20 ms 读一次屏，最多 1 秒，直到输入栏有焦点、是空的，并且框里第一项上面的行（命令、计划正文、问题）和其余各项的文字、勾选与按键之前一样（只有光标和输入栏变了）：权限框换了一条命令，问题和选项可能一字不差。上面的行比的是去掉空行之后的样子，多问题页签上的 `☐`、`☒` 算同一个字（勾上输入栏时 Claude 会把这一页标成答过）；输入栏变高时上面的行会从顶上滚走，所以按键之后的上面的行可以只是按键之前的末尾那一截，少掉的行数不超过第一项往下多出来的行数。等不到报 `focus`：光标可能已经动了，什么都没填。
  3. 括号粘贴：同 §6.20 第 4 步，但 `paste-buffer` 加 `-r`，保留 LF。不加时 tmux 把 LF 换成 CR，答案里是 `\r`（S31）。
  4. 每 20 ms 读一次屏，最多 1 秒，直到输入栏有焦点、不再是占位文字、显示的字是这句话的开头，框的其余部分仍和按键之前一样；多选还要输入栏那一项勾着。等不到报 `unconfirmed`，`pasted` 为真：字可能留在输入栏里，没有提交。粘贴之后读屏出错也报 `unconfirmed` 加 `pasted`，不回错误。
  5. `input.submit` 为真按 `Enter`；为假（多选）按 `Up` 离开输入栏，那一项仍勾着、字还在，客户端重读后照 `form.next` 往下走。返回 `{"sent": true}`。
- 读屏用和 `chat.prompt` 带 `content` 相同的那一次 tmux 调用，另读 `#{cursor_x} #{cursor_y}`：Claude 隐藏了终端光标，但它停在插入点。
- `reason` 除了 §6.21 的那些，还有 `noInput`、`draft`、`focus`、`unconfirmed`；`pasted` 同 §6.20。客户端不认识的值按没发处理；`changed` 时重读、把新的内容给用户看，不自动重发。
- 错误同 §6.20。文字、屏幕和键名不进日志和错误信息；日志只记发了还是没发和 `reason`。
- **Claude**（2.1.328，S31）：
  - **到达**：`answer` 的单选和 `revise` 在前 9 项里按输入栏自己的数字（空的输入栏上数字只移光标、给焦点）；第 10 项起，以及多选的 `answer`，从 `current` 用 `Up`、`Down` 移过去（多选的数字只切换勾选，光标不动）；`deny` 从 `current` 用 `Up`、`Down` 移到 `No` 那一项，再按 `Tab`。`current` 已经是输入栏那一项时不按键（它已经有焦点，数字会打进去）。不按 `Enter`，也不在有字的输入栏上按数字（那会直接提交那段字，S31）。
  - **焦点**：输入栏那一项的几行（编号行和续行）里有反显（`reverse`）的段，终端光标所在的行也在这几行里。没有焦点时没有反显，光标在 `❯` 那一列。
  - **空**：编号行的标签是占位文字。`answer` 单选是 `Type something.`，多选是 `Type something`；`revise` 是 `Tell Claude what to change`；`deny` 是 `No, and tell Claude what to do differently`（按 Tab 之后 `No` 这一项变成它）。
  - **文字出现**：编号行的标签不是占位文字（`deny` 先去掉开头的 `No, `），把它和续行接起来、去掉所有空白之后，是这句话去掉所有空白之后的前缀，至少一个字。长的话在框里折行，开头还在屏幕上。
- **agy**（1.5.14，S33，ADR-0090 §1；1.5.18 第 3 级复测，ADR-0124）：
  - **到达**：`answer` 在单选、编号不超过 9 且光标不在 `Write-in...` 上时直接按该项的屏幕编号键（立即打开 `Your answer:`）；多选、第 10 项起或光标已在 `Write-in...` 上时，从 `current` 用 `Up`、`Down` 移到 `Write-in...` 再按 `Enter`；`deny` 从 `current` 用 `Up`、`Down` 移到 `No, cancel` 那一项再按 `Tab`。
  - **焦点与空**：agy 隐藏的终端硬件光标停在最后重绘行而非输入点，焦点只认反显（`reverse`）假光标。`answer` 要求 `current` 停在 `Write-in...`，下方出现 `Your answer:`、底栏以 `enter Submit` 开头，且 `Your answer:` 紧下一行有反显段并为空白；`deny` 要求 `current` 停在 `No, and tell Antigravity CLI what to do differently`、底栏为 `enter Submit`，且紧下一行以 `    >` 开头、有反显段、去掉 `    >` 后为空白。框上部的说明与其余选项文字、勾选须与按键前一致。输入栏到下一项为止：这次对话里拒绝过同一条命令时，`No, and tell …` 下面紧跟着两项 `No, and always deny …`（本对话、写配置文件；都不进 `options`，§6.14），它们不算输入栏；按键之后 `form` 的解析在输入栏处停下，读到的选项只到输入栏那一项时，只比它前面的项（1.5.18 实测）。
  - **1.5.18 的 Write-in**：输入栏不再画反显，改显示终端自己的光标。`Your answer:` 下面到下一项或底栏为止一格反显都没有时，焦点和文字都按光标认：光标要可见；空的时候这几行全是空白，光标在 `Your answer:` 紧下一行的第 2 列（两格缩进）；写了字时光标在最后一个有字的行、紧跟最后一个字之后。续行同样缩进两格。
  - **文字出现与提交**：输入行末尾仍有反显光标，去掉空白后的文字是待填内容去掉空白后的非空前缀（1.5.18 的 Write-in：按上一条的光标，去掉空白后的文字等于待填内容去掉空白后的样子；输入栏只有几行高，长的话只显示末尾，写满到底栏上面的空行时是它的后缀也算）；确认后按 `Enter` 提交（单选、多选的 `Write-in...` 与权限框 `deny` 均一次 `Enter` 提交，`submit` 都为真）。
- 这些是屏幕的长相，没有文档，Claude Code 和 agy 升级后和定位、`form` 一起回归。认错的后果是不给 `input`（客户端退回 Esc 加 `chat.send`），或者在 `focus`、`unconfirmed` 停下：不会提交空的回答，也不会在没有焦点时粘贴。

### 6.30 `presets.set`

桌面把这台服务器的子代理预设编译好，发布到服务器，给手机代接和无人代接用（§5.8、§5.9，ADR-0093、0097）；委派的等待进程也读其中的 `quietRemindOff`（§7.8，ADR-0125）。时机同 `launch.set`：每次 hello 之后发一次，用户改了子代理或 agent 的设置时再发；新服务器在选定沿用哪台之前不发（ADR-0086）。没有对应的 CLI，agent 调不到。

```jsonc
// presets.set params
{
  "off": false,
  "disabled": false,
  "listDisabled": false,
  "unattendedOff": false,
  "quietRemindOff": false,
  "maxRunning": 4,
  "places": [{"repo": "/home/u/proj/.git"}, {"dir": "/srv/scratch"}],
  "visibility": {"claude": ["codex/impl", "codex/audit"]},
  "presets": [
    {"kind": "codex", "name": "impl", "mode": "tui", "level": "auto", "description": "实施：边界清晰的实现",
     "command": "codex --no-daemon -m gpt-6.1-sol", "resume": "codex --no-daemon -m gpt-6.1-sol resume {id}",
     "system": "只改列出的文件。", "systemPayload": "\"只改列出的文件。\"",
     "presetFp": "3f2a9c1d0b4e6f70", "model": "gpt-6.1-sol", "effort": "high"},
    {"kind": "codex", "name": "audit", "mode": "tui", "level": "confirm",
     "command": "codex --no-daemon", "resume": "codex --no-daemon resume {id}"}
  ]
}
// presets.set result
{"changed": true}
```

- `off`：子代理的总开关关着（ADR-0018）；这时 `presets` 为空。`disabled`：方法级的 `agent.spawn` 是 `disabled`；这时 `presets` 也为空。`listDisabled`：方法级的 `agent.presets` 不是 `auto`（手机不为列预设弹卡，`confirm` 也按停用算）。三者都可省略，省略为 false；读文件时 `listDisabled` 的值不合格按 true。`unattendedOff`：桌面设置里关了"没有设备在线时也启动免确认的子 agent"（ADR-0097），无人代接按不在处理（§5.9）；可省略，省略为 false，读文件时值不合格按 true。
- `quietRemindOff`（ADR-0125）：桌面设置里关了"后台久无动静时提醒派活的 agent"，委派的等待进程不为安静返回（§7.8 的"取回"）。可省略，省略为 false；读文件时值不合格、文件没有或读不出都按 false：宁可多提醒一次。它不放宽任何权限，agent 改了它也只影响协调者多久被叫醒一次。
- `maxRunning`：可选，1–8，同设置（ADR-0018）。代接按它和硬上限的较小值算。
- `places`：可选，0–256 项，桌面为这台服务器允许过的位置（ADR-0066 的"总是允许"），每项只有 `repo` 或 `dir` 之一，干净的绝对路径，≤ 4096 字节，同 `spawns.accept` 的 `places`（§6.32）。读文件时不合格的项丢掉，带 `null`、两个键都有或有别的键的也算不合格：读不懂的条目可能是更窄的授权，不能当成整个位置。
- `visibility`：可选，同设置：键是调用方的 kind，值是它能看到的 `kind/name`，至多 16 个键、每个至多 64 项，每项的两段分别合 kind 和 `ValidSpawnName` 的规则。
- `presets`：0–64 项，（`kind`、`name`）不重复。每项：`kind` 是登记过的；`name` 合 `ValidSpawnName`；`mode` 是 `tui` 或 `exec`；`level` 是 `auto` 或 `confirm`（桌面此刻的生效级别，预设没设取方法级；停用的不发）；`description` 可选，同 `agent.presets` 的规则；`command` 必填，`resume`、`delegateCommand`、`delegateResume` 可选，都过 `ValidInputLine`、各 ≤ 4095 字节；`system`、`systemPayload` 可选，合法 UTF-8、不含 NUL、各 ≤ 64 KiB；`presetFp` 可选，合 `ValidPresetFp`；`model`、`effort` 可选，分别合 `ValidPresetModel`、`ValidPresetEffort`。字段的意思同终端交给通道 A 的预设（§5.5）。
- 含通道 A 的 token 的预设不发，规则同 §5.5 的派发检查。
- 任何一项不合格、或者写出的文件会超过 1 MiB 时回 `invalid_params`，什么都不写。
- 写 `~/.phroura/presets.json`：一行 JSON，`{"version": 1, "at": "<RFC 3339，UTC，精确到秒>"}` 加上参数的各字段。写法同 `launch.json`（§6.26）：同目录临时文件再 rename，0600，`~/.phroura` 或文件是符号链接、属主不是当前用户时回 `internal_error`，内容和文件里的相同时不写，`changed` 为 false。
- 读（§5.8）：不存在、读不出、超过 1 MiB、`version` 不是 1、不是当前用户拥有的常规文件（不跟随符号链接）时当作没有；单项不合格时丢掉这一项，（`kind`、`name`）重复时留前面那一项；`off` 或 `disabled` 为 true 时不看 `presets`。
- 只有桌面调用它，几台桌面都连这台服务器时后写的为准。手机代接和无人代接照文件里的 `level` 办（ADR-0097）：文件只有通道 B 写得了，能改它的 agent 也能换掉 hook 每次执行的 helper（§8）。
- 处理完（写了或内容没变）之后按 §5.9 检查无人代接。

### 6.31 `tmux.lastInput` / `tmux.noteInput`

用户最后一次在一个会话里输入的时刻，给续接的下限用（§5.3、§5.8，ADR-0093、0109）：`tmux.lastInput` 读它，`tmux.noteInput` 由桌面在用户往终端里输入时报。没有对应的 CLI，agent 调不到。

```jsonc
// tmux.lastInput params
{"session": "ph-auth-1", "id": "$5", "created": "2026-11-04T09:40:00Z"}
// tmux.lastInput result
{"at": "2026-11-22T08:01:12Z"}
// 不知道：没有 serve 往里发过，也没有终端报过
{}
// tmux.noteInput params
{"session": "ph-auth-1"}
// tmux.noteInput result
{}
```

**`tmux.lastInput`**

- 会话按（这个 serve 的 socket、`id`、`created`）核对身份，对不上回 `not_found`。
- 取这个会话各窗格的 `run/chat/<pane_pid>.input`（§6.20）中最晚的：任何一个 serve 往窗格发送、填框、发键时写，`tmux.noteInput` 也写。读不到的跳过，都没有时省略 `at`。
- 不读 tmux 的 `client_activity`、`session_activity`：attach、焦点报告、鼠标的滚轮和点击都会更新它们（tmux 3.8 实测，ADR-0109），分不出打字。
- 服务器没有 tmux 回 `unsupported`。

**`tmux.noteInput`**

- `session` 是会话名，校验同 `tmux.lastInput` 的 `session`。serve 在自己的 tmux 快照里按名字精确匹配，没有这个会话回 `not_found`。
- 把现在的时刻写进这个会话当前窗口的活动窗格的 `run/chat/<pane_pid>.input`，格式和打开方式同 §6.20，不拿 `.lock`（那把锁管的是往窗格里送字）。这个文件正被别人拿着锁时每 10 ms 再试，最多 5 次，仍拿不到就不写，照样回 `{}`；别的原因写不进去回 `internal_error`。
- 服务器没有 tmux 回 `unsupported`。
- **终端这边**：只报用户往终端里输入的。终端写给 PTY 的一次写入，先剥掉开头的焦点报告（`CSI I`、`CSI O`）和鼠标报告（`CSI M` 加三个字节、`CSI <` 的 SGR 形式；不完整的不剥）：什么也不剩不算；剩下的不以 ESC 开头（文字、回车、退格、Ctrl+字母）就算；以 ESC 开头的（方向键、功能键、Alt+字母，也是终端对查询的应答的样子）只在 `OnKey` 1 秒内把一个键放给了程序时算。放给程序的不含 Phroura 拿走的键（终端里的提示卡片、搜索）、终端自己总会拿走的快捷键（mygo `DefaultKeybinds` 里不是 performable 的：复制、粘贴、全选、缩放）、带 Super 的键和终端发不出去的键；performable 的（翻页、没有选区时的 Control+C）可能交给程序，算放给了程序。粘贴在真的贴进终端时算：文字马上算（只有空白也算），文件和图片在上传完、路径贴进去时算。每个会话最多每 10 秒报一次，报这 10 秒里的第一次；没连上 serve 时不报；调用失败时不重试，1 秒后的下一次输入再报，serve 一直回错时也不会每个键都调一次。上报超时只放弃这一次，不关通道 B：serve 一次只答一个请求，排在一个长的 Chat 动作（`chat.send` 等图片最多 20 秒）后面不说明 serve 卡住了。放弃的那条照样会被 serve 处理，之后还可能再排进一条，serve 都按处理时的时刻写，只会比输入晚。请求写出去之前不算结束：对端不再读时这次上报一直挂着，这个会话不再报，直到 SSH 断开。报不报都在后台，不挡打字。终端判断续接时照旧用本地记下的确切时刻（§5.3）；Chat 里经 serve 的动作只记本地，serve 自己写 `.input`。转交卡片的 `quiet`（§5.8"桌面最近 60 秒有用户输入"）不按这里的规则：终端里按任何键都算人在桌前。


### 6.32 `spawns.*`

手机代接派活用的通道 B 方法（§5.8，ADR-0093）。没有对应的 CLI，agent 调不到。

**手机这边。**

```jsonc
// spawns.accept params
{"places": [{"repo": "/home/u/proj/.git"}, {"dir": "/srv/scratch"}]}
// spawns.accept result
{"listening": true}
// spawns.stop params
{}
// spawns.stop result
{}
// spawns.pending 通知的 params
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "session": "ph-proj-2", "agent": "claude", "offered": true, "quiet": false, "expiresAt": "2026-11-22T08:11:00Z",
 "children": [{"name": "auth", "kind": "codex", "preset": "impl", "mode": "tui", "level": "auto", "fp": "6c9ac553ec857621",
   "command": "codex --no-daemon -m gpt-6.1-sol", "resume": "", "delegateCommand": "", "delegateResume": "", "systemPayload": "\"只改列出的文件。\"", "system": "只改列出的文件。", "systemCut": false,
   "run": "codex --no-daemon -m gpt-6.1-sol", "cwd": "/home/u/proj/.phroura/worktrees/auth", "worktree": "/home/u/proj/.phroura/worktrees/auth", "repo": "/home/u/proj/.git", "others": [],
   "prompt": "实现登录接口…", "promptBytes": 21, "round": 1, "replaces": "", "recentInput": false, "outside": false,
   "writes": ["internal/auth/**"], "checks": ["go test ./internal/auth"]}]}
// spawns.answer params
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "allow": true, "allowPlaces": false}
// spawns.answer result
{"places": []}
// spawns.ended 通知的 params
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "reason": "desktop"}
// spawns.state 通知的 params
{"listening": false, "reason": "replaced"}
```

- `spawns.accept`：开始代接（§5.8 的监听），已经在监听时只换掉位置。`places` 0–256 项，每项只有 `repo` 或 `dir` 之一（字符串，不能是 `null`，也不能有别的键），干净的绝对路径，≤ 4096 字节，不合格回 `invalid_params`。只在内存里，不写盘。监听失败回 `internal_error`。旧版手机带来的 `trust` 忽略（ADR-0097 去掉了免确认的钉住）。成功之后按 §5.9 检查无人代接。
- `spawns.stop`：关掉监听，丢掉位置；还没开始启动的不再启动，待处理的卡片以 `cancelled` 结束，正在启动的那批结束时照样发 `spawns.ended`。没在监听也回 `{}`。被接管时同样处理。
- `spawns.pending`：卡片内容同桌面的卡片（§5.5），文字按不可信文本处理过（清掉 token）。`session` 是父会话，`agent` 是调用方的 kind（解析不到时省略）。每条：`level` 是文件里写的；`command`、`resume`、`delegateCommand`、`delegateResume`、`systemPayload`、`system` 是文件里这一条的原样，`run` 是这一条实际要执行的命令行（按 §5.5 选好命令、换掉 `{id}` 之后）；`system`、`systemPayload` 在卡片里各至多 16 KiB，长了在 UTF-8 字符边界截断、`systemCut` 为 true（复核比的是全文）；`prompt` 同样至多 16 KiB，`promptBytes` 是原来的字节数；这样截过之后编码仍超过消息上限（§4.1）时，这一批以 `too_large` 失败，不放卡片：直接来的回给 CLI，转交来的 `spawns.offer` 回 `none`、`reason` 为 `too_large`，桌面的卡片照旧；`fp` 是这一条的执行指纹（§5.8），只为旧版手机带着，新版忽略；`outside` 表示目录下限要确认，卡片给"总是允许这个仓库"，位置是 `repo`，没有时是 `cwd`；`recentInput` 表示续接下限要确认，`replaces` 是会先关掉的会话。`offered` 表示这一批也在桌面上；`quiet` 时手机不发系统通知。`expiresAt` 是这张卡过期的时刻。
- `spawns.answer`：`allow` 为 false 时不看 `allowPlaces`。`allowPlaces` 为 true 时把 `outside` 的位置加进位置，在认领和启动之前生效。结果写明加了哪些，手机照它存进这台服务器的配置。旧版手机带来的 `trust` 忽略，结果不再有 `trusted`。之后的复核、认领、启动同 §5.3、§5.8；复核时文件里这一批任一条的执行指纹和卡片上的不同（用户改了预设），这一批以 `failed` 结束、不启动，agent 要重新发起。请求已经结束回 `not_found`；结束的请求留 10 分钟，同一个 serve 上 requestId 自登记起 20 分钟内不能再用（手机重新 `spawns.accept` 之后也一样），迟到的答复因此落不到新卡上。
- `spawns.ended`：卡片结束时发。`reason` 是 `allowed`、`denied`、`expired`、`cancelled`（CLI 或 `spawns.stop` 取消）、`desktop`（桌面那边处理了）、`session_closed`、`off`、`gone`（预设没了）、`failed`（认领失败、启动出错）之一；手机不认识的值也按结束处理。
- `spawns.state`：监听停止时发，`reason` 是 `replaced`（另一台手机接管）或 `failed`（监听出错）。

**桌面这边。**

```jsonc
// spawns.offer params：origin 同 §5.2（via 是 cli 或 hook），params 同 agent.spawn 的 params（wait 省略或为 0）
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "origin": {"pid": 48211, "cwd": "/home/u/proj", "tmux": {"pane": "%3", "socket": "/tmp/tmux-1000/default"}, "tab": null, "agent": {"kind": "claude", "name": "claude", "pid": 47002, "cwd": "/home/u/proj"}, "via": "cli"},
 "parent": {"id": "$3", "created": "2026-11-04T09:40:00Z"},
 "params": {"children": [{"kind": "codex", "preset": "impl", "cwd": "/home/u/proj", "name": "auth", "prompt": "实现登录接口…"}]}, "quiet": true}
// spawns.offer result：卡片放在手机上了
{"outcome": "pending"}
// 手机认领了允许并启动了，result 同 agent.spawn 的结果
{"outcome": "allowed", "result": {"children": [{"id": "sp_1a2b", "session": "ph-proj-3", "name": "auth", "mode": "tui"}], "wait": "background"}}
// 手机认领了拒绝
{"outcome": "denied"}
// 没有结论：没有代接；这个会话在手机上已经有一张卡时 reason 是 busy
{"outcome": "none", "reason": "absent"}
// spawns.wait params
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70"}
// spawns.wait result：同 spawns.offer，不会是 pending
{"outcome": "none", "reason": "expired"}
// spawns.decide params
{"requestId": "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", "allow": true}
// spawns.decide result
{"claimed": true}
{"claimed": false, "by": "phone", "allow": true}
```

- `spawns.offer`：serve 连 `phone.sock`（token 读 `phone.token`），hello 的 origin 用参数里的、`via` 换成 `offer`，再调 `agent.spawnOffer`（§5.8）。回待处理时这条连接留着给 `spawns.wait`；回启动的结果是 `allowed`；回 `denied` 错误是 `denied`；回别的错误时 `outcome` 为 `none`，`reason` 取错误的 `data.reason`（§4.4，比如 `busy`、`policy_denied`、`not_ready`），连不上、hello 没回是 `absent`。同一个 requestId 已经转交过回 `invalid_params`。`parent` 原样带给 `agent.spawnOffer`。回待处理之后 60 秒内没有 `spawns.wait` 接走的连接关掉，这个 requestId 的认领照旧可以做。
- `spawns.wait`：在留着的连接上 `request.wait`（每次最多 600 秒，到期再等），直到有结论；结论的对应同上，`cancelled`（桌面认领了）为 `none`、`reason` `withdrawn`，连接断了为 `none`、`reason` `lost`。没转交过这个 requestId 回 `not_found`。
- `spawns.decide`：按 §5.8 认领 `run/claims/<requestId>`（`by` 为 `desktop`）。认领到了就另开一条连接 `request.cancel` 这个 requestId，手机的卡片以 `desktop` 结束，然后回 `{"claimed": true}`；认领不到回文件里的 `by`、`allow`（读不出时省略）。认领失败（目录不安全等）回 `internal_error`，桌面这时不启动也不拒绝，卡片以错误结束。
- 桌面的 serve 退出时留着的连接随之断开，手机那边的请求照旧（§5.4 第 5 条）。

### 6.33 `usage.probe`

设置的额度页打开时（ADR-0096，DESIGN §11.7），serve 运行 agent 自己的查询命令，读它账号的额度和 credits。只给 `proto.Agents` 里声明了 `UsageProbe` 的 agent（`agy`）。没有对应的 CLI，agent 调不到。

```jsonc
// usage.probe params
{"agent": "agy"}
// usage.probe result
{"usage": {"agent": "agy", "home": "/home/u/.gemini", "at": "2026-11-22T10:04:25Z",
  "limits": [{"window": 300, "used": 0, "resetsAt": "2026-11-22T15:04:25Z"}, {"window": 10080, "used": 8.13, "resetsAt": "2026-11-28T10:14:39Z"}],
  "groups": [
    {"name": "Gemini Models", "limits": [{"window": 300, "used": 0, "resetsAt": "2026-11-22T15:04:25Z"}, {"window": 10080, "used": 8.13, "resetsAt": "2026-11-28T10:14:39Z"}]},
    {"name": "Claude and GPT models", "limits": [{"window": 300, "used": 0, "resetsAt": "2026-11-22T15:04:25Z"}, {"window": 10080, "used": 0, "resetsAt": "2026-11-29T10:04:25Z"}]}
  ],
  "credits": {"balance": 0}}}
// usage.probe result：没问到
{"reason": "missing"}
```

- **参数**：`agent` 是登记过的 kind，否则回 `invalid_params`；登记过而没有声明 `UsageProbe` 的回 `unsupported`。
- **结果**：问到时 `usage` 是一项，格式同 §6.19 的结果，`at` 是 serve 问完的时刻；没问到时只有 `reason`：
  - `missing`：找不到可执行文件。
  - `apikey`：agent 用的是 API key，没有账号额度。
  - `unsupported`：版本太老，或者读不出版本。
  - `failed`：其余的情况：超时、退出码不是 0、输出超出上限或认不出、没有登录。
  终端收到两样都有、都没有、`usage` 不合格（包括没有 `groups`）或 `reason` 不认得时，按 `failed` 处理。
- **回复的顺序**：同 §6.27，serve 收下后接着处理后面的请求，问完才回复。同一个 agent 同一时间只问一次：正在问的时候再来的请求，等这一次的结果。
- **环境**：同 §6.27：用 serve 自己的环境，可执行文件先在 serve 的 `PATH` 里找，找不到再看 `$HOME/.local/bin/`，家目录取 serve 的 `HOME`。另外从环境里去掉 `TMUX`、`TMUX_PANE`，让 agent 的 hook 找不到会话。命令都在家目录里、在自己的会话里（setsid）运行，结束或超时时连它起的进程一起杀；stdin 是 `/dev/null`，stderr 丢弃，stdout 最多读 256 KiB，超出算失败。
- **agy**：
  1. 运行 `agy --version`，限时 5 秒。stdout 第一行去掉首尾空白后应是 `<主>.<次>.<修订>`（三段十进制数，后面可以跟 `-` 或 `+` 开头的后缀）。低于 1.1.11、或者读不出时报 `unsupported`，不往下跑：更老的版本可能把 `-p "/usage"` 当成一句话，开回合、花额度。
  2. 并行运行 `agy -p /usage --output-format json` 和 `agy -p /credits --output-format json`，各限时 30 秒。`/usage` 退出码是 2 报 `apikey`（1.5.11 起用 API key 时这样退出），其余退出码不是 0、超时、超出上限报 `failed`。`/credits` 失败只是没有 `credits`。
  3. `/usage` 的 stdout 是一个 JSON 对象，`status` 为 `"SUCCESS"`、`num_turns` 为 0、`command.name` 为 `"usage"`，否则报 `failed`。按顺序读 `command.data.groups`，最多取 4 组；`name` 不合格（规则同 §6.19 的 `groups`）的组跳过。组里每个 `buckets`：`window` 是 `"5h"` 的作 300 分钟，`"weekly"` 的作 10080 分钟，别的跳过；`remaining_fraction` 是 0–1 的数时 `used` 取 `(1 − remaining_fraction) × 100`，没有它（只有 `remaining_amount`，不知道总量）的跳过；`reset_time` 是 RFC 3339 时间，换成 UTC、截到秒作 `resetsAt`，不合格的跳过。同一组里同一个窗口只留第一个，按 `window` 从小到大排。一个窗口都没有的组跳过，一组都没有时报 `failed`。`limits` 取第一组的；只有一组时也带 `groups`。不读 `id`、`description`、`response` 和别的字段。
  4. `/credits` 的 stdout 同样核对 `status`、`num_turns` 和 `command.name`（`"credits"`）；`command.data.remaining_credits` 是 0–1e12 的有限数时，`credits` 是 `{"balance": <数>}`。
  5. `home` 是 agy 的配置根 `$HOME/.gemini`（`proto.Agents` 的 `DefaultRoots`）。
- 还没用过的窗口，agy 报 `remaining_fraction` 1，`reset_time` 是"现在加一个窗口"，每次问都不同。serve 照原样返回，终端在用量为 0 时不写重置时刻（DESIGN §11.7）。
- **记下来**（ADR-0114）：问到、而这个 agent 也经 `usage.read` 报额度（`AgentSpec.Usage`，agy）时，serve 先把结果的 `limits`（第一组的）当作它的状态栏报的一次写进 `run/usage/<agent>-<摘要>`，再回复：摘要、内容（`home`、`at` 取结果的）、按窗口合并、60 秒确认一次、写法和权限同 §7.5 agy 的“用量”，不记会话，每次都当没记过的会话说的。`home` 含通道 A 的 token 时不写。等着的请求都取消了也照样写。之后 `usage.read`（§6.19）就读得到，状态条不必等 agy 的状态栏。
- 命令的输出、路径和退出码不进日志和错误信息。
- 终端只在额度页打开、而这个 agent 上次的结果超过 5 分钟或者还没有时，或者用户点"刷新"时调用；结果在这次连接里缓存，调用时限 45 秒。问到之后马上读一次 `usage.read`（正在读就等它读完再读），状态条随即换上这份。

### 6.34 `chat.sendNow` / `chat.withdraw`

操作 agent 的 TUI 自己的待发队列（ADR-0098）：让它立即发出排着的话，或者把排着的话撤回客户端的输入框。都对整个队列，不分条：Claude 的立即发送和 ↑ 一次就是全部，Codex 的 Esc 一次送出全部插话，`shift+←` 只能从最后一条往前拉，agy 的 `alt+m`、↑ 也是一次全部（ADR-0100）。客户端照 `chat.rows` 的 `queue`（§6.13）里的 `sendNow`、`withdrawable` 决定给不给这两个操作。没有对应的 CLI，agent 调不到。

```jsonc
// chat.sendNow params
{"session": "ph-web-1", "agent": "claude",
 "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b.jsonl"}
// chat.sendNow result
{"sent": true}
{"sent": false, "reason": "empty"}
// chat.withdraw params
{"session": "ph-web-1", "agent": "codex"}
// chat.withdraw result：拉回来两条，TUI 的输入框清空了
{"withdrawn": ["做完以后跑一遍 lint", "再更新 CHANGELOG"]}
// 已经送到了，没有可撤回的
{"withdrawn": [], "reason": "empty"}
// 拉回之后冒出了提示框：停下，最后拉回的那条还在 TUI 的输入框里
{"withdrawn": ["做完以后跑一遍 lint"], "left": true, "reason": "waiting"}
```

- `session`、`agent`、`transcriptPath`：同 `chat.send`。`agent` 要有 `proto.Agents` 的 `ChatSendNow`（`chat.withdraw` 是 `ChatWithdraw`），否则回 `unsupported`。
- **检查**（两个方法相同）：每一步对不上就停，报对应的 `reason`，什么都不按。拿 `chat.send` 的窗格锁（`busy`）；模式、前台（`inMode`、`noAgent`、`background`）；agent 在运行：Claude 的自述状态要是 `running`，否则报 `waiting`、`idle`，读不到报 `unknown`；Codex 认不出光标处的空输入框报 `composer`，按 §6.15 的"Codex 的运行行"不在运行报 `idle`；agy 按本次屏幕（§6.5 的表），`waiting` 报 `waiting`，`idle` 报 `idle`，不报状态报 `unknown`，输入框里有字报 `draft`；`conversation`；Claude 按 §6.15 认出输入框（`composer`）、里面没有字（`draft`），屏幕上没有提示框（§6.14 的定位，`waiting`）。要用的键没被改绑（下一条），改了报 `keys`。最后看有没有要操作的，没有报 `empty`。按键都发给核对过、加了锁的 `pane_id`。
- **键**（ADR-0098 第 8 条）：撤回、立即发送按的键是 TUI 的默认键，用户改绑之后同一个键可能是别的动作（比如提交）。serve 按 §6.5 `steer` 读的那份配置查，不能用就报 `keys`、什么都不按，`chat.rows` 的 `queue` 也跟着不给（项都不 `withdrawable`、`sendNow` 为假）。Claude：任何上下文里 `up`、`ctrl+u`、`backspace` 有用户的绑定（包括 `null`）时不能撤回；`ctrl+x ctrl+s` 见下面的立即发送。Codex：`tui.keymap` 下任何动作的键里有 `shift-left`、`ctrl-u`、`backspace` 时不能撤回，有 `esc` 时不能立即发送，`chat.interrupt` 的 Esc 也报 `keys`。键名比较不分大小写，`escape` 当作 `esc`。agy：§6.5 `steer` 读的那份 `keybindings.json` 里 `navigation.up` 写了而不含 `up`、`navigation.up` 以外的动作含 `up`、或者任何动作（包括 `navigation.up`）含 `ctrl+u`、`backspace` 时不能撤回（清空按的就是这两个键）；`steer` 不是 `ready`（`alt+m` 改了）时不能立即发送。
- Claude 的队列按 §6.13 从记录重建：读自述的 `transcriptPath` 末尾最多 1 MiB。
- 结果里的 `reason` 客户端不认识的按没做处理。错误同 §6.20；文字和屏幕不进日志和错误信息，日志只记结果和 `reason`。

**`chat.sendNow`。**

- 要有可发的：Claude 的队列里有用户的项，并且这个进程的 `keybindings.json`（§6.5 `steer` 读的那份）没有在 `Chat` 上下文把 `ctrl+x ctrl+s` 绑成 `chat:sendNow` 以外的动作、也没有在别的上下文绑它（包括 `null`），改了报 `keys`；Codex 的屏幕上有插话的那一块、没有排到这一轮之后那一块的标题行（两块都在时 Esc 会怎样没实测，不按），并且 Esc 没被改绑（见下面的"键"）；agy 的屏幕队列里有 `turn` 项，`alt+m` 没被改绑。
- 按键：Claude 按 `C-x C-s`（`chat:sendNow`）：工具在跑时约 3 秒后 Claude 把它转到后台，排着的作为新的用户消息立即送出；输出中立即打断输出、发出（S34）。Codex 按 `Escape`：打断这一轮并立即送出插话，在跑的命令留在后台。agy 按 `M-m`（输入框是空的）：排着的合成一条立即送出，在跑的命令转到后台（S35）。按完返回 `{"sent": true}`，不等送达，送到后 `queue` 自己会变。
- 残余的竞态：Codex 的 Esc 按下前一瞬冒出的批准框会被拒绝；拒绝不是批准，同 `chat.interrupt`。Claude 的和弦、agy 的 `alt+m` 在提示框上没有反应。

**`chat.withdraw`。** 把能撤回的全部拉回来，按原来的先后放进 `withdrawn`，再清空 TUI 的输入框。客户端用换行把它们接起来（同 Claude 自己拉回时的样子），接在自己输入框已有的字后面。

- 要有可撤回的：Claude 的队列里有用户的项；Codex 的屏幕上有排到这一轮之后的那一块。Codex 的插话撤不回（TUI 自己也拉不回来），只有插话时报 `empty`。agy 要有 `withdrawable` 的项（§6.13），没有报 `empty`：只有正在送出的一批、有换不回全文的截短项、或者同时有正在送出的一批时都是这样，客户端照 `withdrawable` 不给撤回，提示去终端里按 ↑ 改。
- **Claude**：记下记录的大小，按一次 `Up`。每 50 ms 读一次之后追加的记录，最多 2 秒，等 `popAll` 行：`withdrawn` 是这些行的 `content`，harness 入队的按 §6.13 去掉，不读屏。等不到时这一下是翻历史（检查之后、按键之前恰好送达了）：输入框里是上一条消息，照样清空，回空的 `withdrawn` 和 `reason: "empty"`。要等的是检查时队列里用户的项数，只数不是 harness 入队的 `popAll` 行（harness 的有没有都不算）；数够之后再等 300 ms，期间来的照样收进来、重新计时，都在这 2 秒之内：几条 `popAll` 不一定一次写完，记录末尾 1 MiB 也可能没覆盖到更早的 `enqueue`，项数会少算。2 秒内只等到一部分时不清，回等到的这几条、`left: true`、`reason: "composer"`。清空之前读一次输入框：去掉空白后比 `withdrawn` 接起来（去掉空白）长，说明框里还有没等到的字，同样不清，回等到的、`left: true`、`reason: "composer"`；短于或等于（长的显示被折叠）照常清。
- **Codex**：按一次 `S-Left`，每 50 ms 读一次屏，最多 1 秒，等光标处的输入框不再是空的，按 §6.20 "输入框里是这次的字"的 Codex 认法读出里面的字，行之间用换行接；它去掉所有空白后和 `run/chat/<pane_pid>.sent` 里的某条相同时换成那条的全文；对不上、而字里有 `[Pasted Content <数字> chars]` 形状的占位时（长粘贴被折叠，屏幕上没有原文），不清，停下，回之前清掉的、`left: true`、`reason: "draft"`。清空之后再看屏幕，还有排到这一轮之后的那一块就重复，最多 32 次。拉回的总是最后一条，`withdrawn` 最后倒过来排。等不到（这一轮恰好结束，排着的已经发出）就停，回已经拉回的；一条都没有时 `reason: "empty"`。
- **agy**：按之前记下 §6.13 读出的项（都是换回了全文的 `turn` 项）。按一次 `Up`，每 50 ms 读一次屏，最多 1 秒，等 `▸` 项都没了、输入框不空，按 §6.20 agy 的认法读出里面的字，去掉所有空白，和记下的项接起来（去掉所有空白）比：相等就是拉回来了，`withdrawn` 是记下的项，清空；以它开头、后面还有字，说明框里还有别的字，不清，回记下的项、`left: true`、`reason: "composer"`；别的情况都不清，回空的 `withdrawn`、`left: true`、`reason: "composer"`，字留在 agy 的输入框里：可能是翻出了历史（检查之后、按键之前恰好送出了），也可能是拉回的这批被改过，清掉就丢了。不只比首行：长的单行拉回后按窗格宽折行（S35 U1）。清空时每一轮读屏之后，框里剩下的字去掉空白后还得是记下的项接起来的开头，不是就停下，报 `composer`、`left: true`（两轮之间用户打了字）。1 秒内 `▸` 项没消失，或者输入框一直是空的：不清，回空的 `withdrawn`、`left: true`、`reason: "unknown"`。
- **清空**：每轮按一次 `C-u` 和一次 `BSpace` 再读屏，输入框空了就停（Claude 按 §6.15 认，Codex 是光标处的空输入框，agy 按 §6.5 认），最多 256 轮；清不空报 `composer`，带 `left: true`。Ctrl+U 删到行首，退格并上一行，多行、折行都清得掉（S34）。不用 Ctrl+C：运行中 Claude 会打断这一轮，Codex 的 Ctrl+C 落在提示框上是取消请求。
- 任何一步读屏认出了提示框（Claude 按 §6.14 定位；Codex 认不出光标处的输入框，或者屏幕上有 §6.20 带提交和弦的序列第 8 步列的底栏；agy 按 §6.5 的表是 `waiting`）：停下，不再按键，报 `waiting`。已经拉回、还没清掉的照样放进 `withdrawn`，带 `left: true`：字留在 TUI 的输入框里，下一次发送会报 `draft`。按过 `Up` 或 `S-Left` 之后屏幕认不出（包括 Codex 的输入框超过 20 行）、或者认出了提示框，就算这一条还没放进 `withdrawn` 也带 `left: true`：字可能已经拉进了 TUI 的输入框，客户端提示用户去终端看。↑ 落在框上只移动选中项，`C-u`、退格、`S-Left` 不作答（S34）。
- 拉回的字放进结果会让它超过 §4.1 的 1 MiB 时：那条不清，留在 TUI 的输入框里，不再按键，`withdrawn` 只带之前清掉的，`left: true`、`reason: "draft"`（这时 `left` 说的是没放进 `withdrawn` 的那条）。按键之前就算得出会超的，回错误 `too_large`，什么都不按；Claude 的队列有被挤掉的项（§6.13 的 256 项上限）时拿不到全部原文，同样回 `too_large`。Claude 按了 `Up` 之后才发现放不下时不清，回放得下的（可能为空）、`left: true`、`reason: "draft"`。
- 结果：`withdrawn` 总是给，可以是空数组；`reason` 只在没做完、或者没有可撤回的时给；`left` 为 `true` 表示 `withdrawn` 里最后一条还在 TUI 的输入框里，省略为 `false`。按过任何键之后出了错（读屏、tmux 失败）不回错误，回已经放进 `withdrawn` 的、`reason: "unknown"`、`left: true`：清掉的字只在这份结果里。没按过键的错误照常回错误，没有结果，客户端提示用户去终端看输入框。

### 6.35 统计进程（`serve --stats`）

（ADR-0101）服务器上一个常驻进程，把各 agent 的请求记进逐请求的账本 `stats/`：每 60 秒扫一次 agent 的记录，并接收 agent 发来的 OTel 日志。它不属于任何 SSH 连接，设备都不在时照样记。账本给 `stats.subscribe`（§6.36）补 OTel 的数据、给 `stats.summary`（§6.37）做合计；agent 调不到它。

**进程。** `~/.phroura/bin/phroura serve --stats`，不读 stdin、不写 stdout，日志写 serve.log。

1. 确保 `~/.phroura/run/` 安全，同 §5.8 第 1 步。`stats/` 不存在就建成 0700；是符号链接、属主不是自己或权限不是 0700 时记日志、退出。
2. 先用现有的 `run/stats.token` 对现有的 `stats.sock` 打一次 hello（至多 10 秒）：回了、`helper` 和自己的版本相同，说明已经有同版本的进程在跑（两个 serve 几乎同时拉起时会这样），自己退出，两个文件都不碰。这一步和下面两步同一时间只有一个进程在做。否则生成 32 字节随机 token，base64url 编码，写 `run/stats.token`（0600，同目录临时文件再 rename）。
3. 删除残留的 `run/stats.sock`，监听它，权限 0600。连接级的规则同 §5.8。
4. 每 2 秒比一次 `stats.sock` 的 inode：被换掉或删掉就关掉接收端、写完手上的账本行后退出，不碰这两个文件。同样每 2 秒看一次 `stats/otel.json` 的 inode 和 mtime，变了就按新的内容重开接收端，文件没了就关掉。
5. 收到 SIGTERM、SIGHUP 时同样写完手上的账本行再退出；inode 还是自己的才删 socket 和 token。

**谁拉起。** serve 每次 `hello` 之后在后台检查一次，不耽误回复，同一个 serve 同时只做一次；连接和 hello 至多等 10 秒。连 `stats.sock` 打 hello（token 读 `run/stats.token`）：回了、`helper` 和自己的版本相同，就不动；否则拉起一个新的：执行自己的可执行文件 `serve --stats`，新会话（`setsid`），stdin、stdout、stderr 接 `/dev/null`，环境同自己。新的接管 socket，旧的随之退出。起不来记 serve.log，不报给终端。

- 服务器重启或进程没了之后，要等任一台设备连上一次才有它。这期间 OTel 事件丢了（见下面的"覆盖"），记录里的请求下次扫描时补上。
- 没有开关：没接 OTel 时，它只是每分钟扫一次记录。

**方法。** 只接 `hello`、`stats.scan`，别的回 `method_not_found`。

```jsonc
// → stats.sock
{"jsonrpc":"2.0","id":0,"method":"hello","params":{"protocol":1,"helper":"0.1.0","token":"k7Q…"}}
// ←
{"jsonrpc":"2.0","id":0,"result":{"protocol":1,"helper":"0.1.0","otel":{"port":43190,"listening":true}}}
// → 立刻扫一次，扫完才回
{"jsonrpc":"2.0","id":1,"method":"stats.scan","params":{}}
// ←
{"jsonrpc":"2.0","id":1,"result":{"scannedAt":"2026-11-23T13:40:00Z"}}
```

- hello 的 `token` 不对回 `unauthorized` 并关闭连接，`protocol` 不同回 `protocol_mismatch`。`otel` 只在 `stats/otel.json` 合格时带，`listening` 是接收端此刻有没有在听。
- `stats.scan`：正在扫的时候再来的请求等这一次，扫完回 `scannedAt`（RFC 3339，UTC，到秒）。最多等 30 秒，超时回 `not_ready`，扫描照样做完。

**OTel 接收端。** `stats/otel.json`（0600）由 setup 的 `otel` 目标写（§7.6）：`{"port": 43190, "token": "<32 字节随机数的 base64url>"}`。`port` 是 1024–65535 的整数，`token` 是 43 个 base64url 字符。文件不存在、不合格（包括超过 8 KiB，setup 用同一个上限）、是符号链接、属主或权限不对时不开接收端。

- 只听 `127.0.0.1:<port>`（不变量 5），HTTP/1.1。端口被占时记一次 serve.log，之后每 5 秒再试：换版时旧进程最多 2 秒后才放开端口。
- 只接 `POST /v1/logs`（OTLP/HTTP 的日志），别的路径回 404，别的方法回 405。`Authorization` 必须恰好是 `Bearer <token>`（定长比较），否则回 401。`Content-Type` 必须是 `application/json`（可以带参数），否则回 415：helper 只用标准库，不解 protobuf。`Content-Encoding` 可以是 `gzip`。请求体超过 1 MiB（解压后也算）回 413。读一个请求最多 10 秒。同时最多 16 条连接（空闲的 keep-alive 也算），多出的留在内核的接受队列里等。
- 合格的请求一律回 200、`Content-Type: application/json`、正文 `{}`，内容解析不了、写不进账本也是：回别的状态码只会让 agent 重试。
- token 不进日志、错误信息和任何输出（不变量 3）。
- **解析**：按 OTLP 的 JSON 映射读 `resourceLogs[].resource.attributes`（取 `service.name`）和 `resourceLogs[].scopeLogs[].logRecords[].attributes`。属性值取 `stringValue`、`intValue`（JSON 里是字符串或整数）、`doubleValue`、`boolValue`，别的类型当作没有。请求体是合法 JSON 时，一条 logRecord 结构不对、或者要用的数值属性解析不了、超出 int64，只跳过这一条，不钳位。只留下表里的事件，留下的只取表里的属性；提示词、工具参数、错误的原文、邮箱、组织和账号的 ID 都不落盘。

| 事件 | 条件 | 取哪些属性 |
|---|---|---|
| `api_request` | `service.name` 为 `claude-code` | `event.timestamp`、`session.id`、`request_id`、`query_source`、`model`、`speed`、`effort`、`duration_ms`、`ttft_ms`、`input_tokens`、`output_tokens`、`cache_read_tokens`、`cache_creation_tokens`、`cache_creation_5m_tokens`、`cache_creation_1h_tokens`、`cost_usd_micros`、`attempt`；`user.account_uuid` 只用来算摘要 |
| `api_error` | `service.name` 为 `claude-code` | `event.timestamp`、`session.id`、`request_id`、`query_source`、`model`、`status_code`、`duration_ms`、`attempt` |
| `codex.sse_event` | `event.kind` 为 `response.completed` | `event.timestamp`、`conversation.id`、`model`、`model_reasoning_effort`、`duration_ms`、`ttft_ms`、`input_token_count`、`cached_token_count`、`cache_write_token_count`、`output_token_count`、`reasoning_token_count`、`service_tier` |

- **写账本**：每个留下的事件写一行到 `otel-YYYY-MM.jsonl`，格式见下面的"账本"。`event.timestamp` 作 `end`。`api_request`、`codex.sse_event` 有 `duration_ms` 时 `start` = `end` − `duration_ms`；`api_error` 不算 `start`，记 `durationMs`。Claude 的 `input_tokens` 是没命中缓存的输入；Claude 的 `speed` 把标准速度写成 `normal`（记录的 `usage.speed` 写 `standard`），记作 `standard`，读账本时以前收下的 `normal` 也这样算；Codex 的 `input_token_count` 含缓存命中，减掉 `cached_token_count` 才是 `input`（S36）；`service_tier` 按下面 Codex 记录的规则作 `speed`，值是请求的档位（S37），旁路请求没有。
- **账本的上限**：一个月的 OTel 账本（`otel-YYYY-MM.jsonl` 和它的 `.gz`，按磁盘上的字节）加上这一批超过 256 MiB 时，整批不写，涉及几个月就看几个月，每个进程为此只记一次日志。256 MiB 约是"后果"里估算的月用量的 13 倍，只防失控的发送方。一批最多等账本的锁 10 秒。

**覆盖。** 接收端开始听时、之后每 5 分钟，在 `receiver-YYYY-MM.jsonl` 写一行 `{"at": "<现在>", "up": true}`；停止听时写 `{"at": "<现在>", "up": false}`：先关掉监听和已有的连接、放弃还在等锁的批次（已经拿到锁的写完），再写这一行，等账本的锁最多 1 秒，写不成记一次日志，这段覆盖按上一条 `up` 行的 6 分钟到期。写 `up: true` 也最多等 1 秒。每条 `up` 为 true 的行覆盖从它的 `at` 到下一行的 `at`，但最多 6 分钟。这些区间的并集之外，OTel 的数据可能缺了（`stats.summary` 的 `gaps`）。

**扫描记录。** 每 60 秒一次，`stats.scan` 时也扫。

- **哪些配置目录**：`stats/roots.json`（0600），`{"claude": [...], "codex": [...], "agy": [...]}`，都是展开后的绝对路径，每种最多 32 个。serve 每次处理 `sessions.list` 时，把它展开出的、存在的配置目录并进去（同一个目录只记一次，内容变了才写）。默认目录（`~/.claude`、`$CODEX_HOME` 或 `~/.codex`、`~/.gemini`）总是扫。
- **哪些文件**：Claude 是 `<root>/projects/*/*.jsonl` 和旁边 `<会话>/subagents/` 下的 `agent-*.jsonl`、`workflows/*/agent-*.jsonl`；Codex 是 `<root>/sessions/YYYY/MM/DD/rollout-*.jsonl`；agy 是 §6.7 的 `transcript_full.jsonl`，子 agent 的也算。和 `sessions.list` 不同，`claude -p`、SDK、Codex 的 `exec`、子代理和子 agent 的记录都算：它们一样花钱。
- **增量**：`stats/cursor.json`（0600）按路径记每个文件的设备号、inode 和读到的字节位置。每次只读位置之后新写的部分，一个文件一次最多 16 MiB，剩下的下一次接着读；没写完的最后一行等写完再读；超过 4 MiB 的一行跳过。文件变短或换了 inode 就从头读。一次扫描最多读 256 MiB，读不完的下次接着读。账本行写完之后才更新 cursor（同目录临时文件再 rename）。
- **抽取规则改了**：cursor 按文件记抽取规则的版本（`version`），每种 agent 一个版本号（现在 Claude 是 1：`account` 和委派；Codex 是 2：1 是 `speed` 和子代理的 `session_meta`，2 是委派；agy 是 0）。版本落后的文件改记新版本，从头再读一遍，按下面的"去重"决定哪些行再写。记录已经被删的请求保持原样。
- **还没完的请求**：Claude 一个请求的回复分几行写，每行带同一个 `requestId`。文件里出现了它后面的、不属于这个请求的行，或者文件 10 分钟没变，这个请求才算完；cursor 停在第一个没完的请求的第一行，下次从那里读。
- **去重**：进程起来时读入本月和上个月两份 `records-*` 里的 `(agent, id)`，已经有的不再写，除非新抽出的行补上了旧行缺的：旧行没有 `speed` 而新行有；旧行把子代理记成 `main`（`parent` 已经对了）而新行是 `subagent`；新行带了这一轮的 `turn` TTFT 而旧行没有；旧行没有 `account` 而新行有；旧行没有 `origin` 而新行有（ADR-0111）。会话不同的同一个请求（resume、fork 的副本）一律不再写。补写的行在读账本时替换先写的，更早的重复也在读账本时去掉（下面的"合并"）；两个月以前的行不在比较的范围里，重读时照样再写一行。
- **Claude**：`type` 为 `assistant`、带 `requestId` 和对象 `message.usage`、`message.model` 不是 `<synthetic>` 的行属于一个请求，同一 `requestId` 取最后一行的 `usage`。Code Mode 的虚拟行跳过（§6.13）。
  - `id` 是 `requestId`，`session` 是记录名。`requestRef` 指向的 `api-request` 行的 `timestamp` 作 `start`，它的 `querySource` 定 `source`（`repl_main_thread` 是 `main`，其余原样），`params.output_config.effort` 作 `effort`；最后一行的 `timestamp` 作 `end`。`subagents/` 里的记录 `source` 是 `subagent`，`parent` 是所属会话的 ID。
  - token：`usage.input_tokens` 作 `input`，`cache_read_input_tokens` 作 `cacheRead`，`cache_creation.ephemeral_5m_input_tokens`、`ephemeral_1h_input_tokens` 作 `cacheWrite5m`、`cacheWrite1h`（没有分档时 `cache_creation_input_tokens` 作 `cacheWrite`），`output_tokens` 作 `output`，`output_tokens_details.thinking_tokens` 作 `reasoning`，`server_tool_use.web_search_requests` 作 `webSearch`，`speed` 作 `speed`。`usage.iterations` 多于一项时另记 `iterations`（ADR-0101 验证项 4）。
  - **推算 TTFT**：第 0 块（`apiBlockIndex` 为 0）是思考时，`ttft` = 它的 `timestamp` − `thinkingDurationMs` − `start`；是工具调用时减 `toolInputStreamMs`；`ttftKind` 为 `derived`。是正文、或者算出来不是正数时不算。
  - **失败的请求**：`isApiErrorMessage` 为 true 的行记成失败的请求：`id` 取它的 `requestId`，没有就取 `err:` 加行的 `uuid`；`error` 是 `{"status": <apiErrorStatus>, "type": <error>}`，`error` 是 1–64 字节的 `[a-z0-9_]` 时才带 `type`；没有 token。
  - 没有 `api-request` 行的版本：`start` 省略，不推算 TTFT。
  - `account`：`type` 为 `session-owner` 的行的 `accountUuid`，算法同 OTel 的 `user.account_uuid`（`proto.ClaudeStatsAccount`），这一行之后的请求都带上，直到下一条换掉它（Claude 开始和每次恢复时各写一条，重新登录后可能是另一个账号）。只为有效 UTF-8 的非空字符串取摘要，含 U+FFFD 的值也跳过（JSON 解码会用它替换无效的 UTF-8）。没有读到合格的账号就不带。`organizationUuid` 等其余字段不读。原值不写进账本（ADR-0111）。
- **Codex**：`type` 为 `token_usage_record` 的行是一个请求。`id` 是 `payload.response_id`，`session` 是 `payload.session_id`，`end` 是这一行的 `timestamp`，`start` 是它前面最后一条输入（`response_item` 里 `role` 为 `user` 的 `message`，或者 `function_call_output`、`custom_tool_call_output`）的时刻。
  - token：`payload.usage` 的 `input_tokens` − `cached_input_tokens` 作 `input`，`cached_input_tokens` 作 `cacheRead`，`cache_write_input_tokens` 作 `cacheWrite`，`output_tokens` 作 `output`，`reasoning_output_tokens` 作 `reasoning`。
  - 模型和强度取它前面最近的设置（§6.13 的"Codex 的模型设置来源"）。`speed` 取它前面最近一条 `thread_settings_applied` 的 `payload.thread_settings.service_tier`：`priority` 记作 `fast`（和 Claude 共用价目表的 `fast` 倍率），`default` 记作 `standard`，别的值原样（`ultrafast`、`flex`），不合 `speed` 格式的和没有这种行的不写（ADR-0103）。记录写的是生效的档位，服务器限流时的降级看不出来（S37）。`task_complete` 的 `time_to_first_token_ms` 记到这一轮的第一个请求上，`ttftKind` 为 `turn`。
  - `session_meta` 的 `payload.source` 是对象（子代理）或带 `parent_thread_id` 时 `source` 是 `subagent`、`parent` 是父线程；是 `exec` 时 `source` 是 `exec`；其余是 `main`。只看文件里第一条读得出的：子代理的记录在自己的 `session_meta` 后面紧跟一条抄来的父线程的（0.170.0）。
- **agy**：`type` 为 `PLANNER_RESPONSE` 的行是一个请求，`id` 是 `<对话 ID>:<step_index>`，`end` 是 `created_at`（只到秒），没有 `start` 和 TTFT。`input_tokens` 作 `input`（本来就不含缓存读，S36），`cache_read_tokens` 作 `cacheRead`，`output_tokens` 作 `output`。子 agent 的记录 `source` 是 `subagent`。
- `cwd` 取记录里的工作目录（同 §6.7）。某一行解析失败只跳过这一行。
- **委派**（ADR-0111）：会话由 `spawn`、`delegate` 开出时，首条用户消息以 `proto.SpawnPromptSource` 的第一行起头。第一个请求之前的用户消息里有一条的文本以这一行在 `%s` 之前的部分（`[phroura] This task was sent by the agent in session `）开头时，这个文件之后的请求都记 `origin: "delegated"`；紧跟着的、到 `, not typed by the user here.` 为止的部分是合格的 tmux 会话名（同 `spawn` 的 `parentName`）时记作 `delegatedBy`，不合格只是不带 `delegatedBy`。Claude 跳过 `isVirtual` 为 true 的行，在首条 `api-request`、带 `requestId` 和对象 `message.usage` 且 `message.model` 不是 `<synthetic>` 的 `assistant`，或带 `isApiErrorMessage: true` 的 `assistant` 处停止找标记。用户消息：Claude 是 `type` 为 `user`、`isMeta` 不为 true 的行；Codex 是 `response_item` 里 `role` 为 `user` 的 `message`（AGENTS.md 和环境说明也是这种消息，排在前面）。文本是字符串内容，或者第一个文本块。只看文本开头，不存消息的其他内容。Claude 的 `subagents/` 和 agy 的记录不认。这一行的格式因此不能随便改，改了要同时认旧的。

**账本。** `stats/` 下按月的两份只追加的 JSONL：`records-YYYY-MM.jsonl` 来自记录，`otel-YYYY-MM.jsonl` 来自 OTel，月份按 `end` 的 UTC 月。每行一个请求：

```jsonc
// 记录里的
{"agent":"claude","id":"req_011CWz3k9Y","session":"8f3c2a","source":"main","model":"claude-opus-5-5","effort":"xhigh","cwd":"/home/u/proj","start":"2026-11-23T12:39:40.120Z","end":"2026-11-23T12:39:51.268Z","ttft":6197,"ttftKind":"derived","input":2,"cacheRead":291400,"cacheWrite1h":7493,"output":582,"reasoning":311}
// OTel 里的同一个请求
{"agent":"claude","id":"req_011CWz3k9Y","session":"8f3c2a","source":"main","model":"claude-opus-5-5","effort":"xhigh","start":"2026-11-23T12:39:40.058Z","end":"2026-11-23T12:39:51.270Z","ttft":6210,"ttftKind":"measured","input":2,"cacheRead":291400,"cacheWrite1h":7493,"output":582,"agentCost":129872,"attempt":1,"account":"5c1f0e7a92d4b836"}
// 委派开出的会话（Codex 的记录）
{"agent":"codex","id":"resp_0e5d6c7b8a","session":"01a20817-cf46-7392-824b-e056fe5e6474","source":"main","model":"gpt-6.2-astra","effort":"high","speed":"fast","cwd":"/home/u/proj","start":"2026-11-23T11:08:31.904Z","end":"2026-11-23T11:08:36.351Z","ttft":2770,"ttftKind":"turn","input":7815,"cacheRead":13440,"output":284,"account":"5c1f0e7a92d4b836","origin":"delegated","delegatedBy":"ph-proj-2"}
// 只在 OTel 里有的旁路请求
{"agent":"claude","id":"req_011CWz2pQ8","session":"8f3c2a","source":"compact","model":"claude-opus-5-5","start":"2026-11-23T11:45:20.410Z","end":"2026-11-23T11:45:57.900Z","ttft":2950,"ttftKind":"measured","input":3,"cacheRead":120000,"output":9800,"agentCost":220012,"attempt":1,"account":"5c1f0e7a92d4b836"}
// Codex 的 OTel 没有 id
{"agent":"codex","session":"01a20817-cf46-7392-824b-e056fe5e6474","model":"gpt-6.2-astra","effort":"high","start":"2026-11-23T11:08:32.100Z","end":"2026-11-23T11:08:36.357Z","ttft":2770,"ttftKind":"measured","input":7815,"cacheRead":13440,"output":284}
// 失败的请求
{"agent":"claude","id":"req_011CWz4b2Q","session":"8f3c2a","source":"main","model":"claude-opus-5-5","end":"2026-11-23T12:41:36.000Z","error":{"status":429,"type":"rate_limit"}}
```

- `agent`：`claude`、`codex`、`agy`。`id`：同一 agent 里请求的编号，1–256 字节的可打印 ASCII，Claude 是 `req_` 编号，Codex 是记录里的 `response_id`，agy 是"对话:步骤"；Codex 的 OTel 行和没有 `request_id` 的 `api_error` 没有。`session`：agent 的会话 ID（Claude 是记录名，Codex 是线程 ID，agy 是对话 ID）。`parent`：子代理所属的会话。
- `source`：`main`、`subagent`、`sdk`、`exec`，或者 agent 自己给旁路请求起的名字（Claude 的 `query_source`，如 `compact`、`generate_session_title`），1–64 字节的 `[a-z0-9_.-]`；Codex 的 OTel 里认不出的旁路请求记 `side`（见下面的"合并"）。Claude 的 `query_source` 是 `repl_main_thread` 的记 `main`，以 `agent:` 开头的（子代理）记 `subagent`，其余不合这个格式的记 `other`。
- `model`、`effort`：agent 的原文，规则同 §6.13 的"模型设置的格式"；`speed` 是 1–32 字节的 `[a-z_]`，Claude 是 `usage.speed` 的原文（`standard`、`fast`），Codex 见上（`standard`、`fast`、`ultrafast` 等）。`cwd`：干净的绝对路径。`account`：账号的摘要，16 个小写十六进制字符；Claude 的是 `user.account_uuid`（记录里是 `session-owner` 行的 `accountUuid`）的 UTF-8 字节的 SHA-256 的前缀，Codex 的同 §6.19。`origin`：只有 `delegated` 一个值，见上面的"委派"；`delegatedBy`：派它的 tmux 会话名。这两个只在记录里的行上有。
- `start`、`end`：RFC 3339，UTC，精确到毫秒（agy 到秒），`end` 必有。`ttft`：毫秒，正整数；`ttftKind`：`measured`（OTel 测的）、`derived`（从记录推算的）、`turn`（Codex 整轮的）。`durationMs`：只在没有 `start` 时带（OTel 的失败尝试）。
- token 都是 0–10¹² 的整数，没有的和是 0 的都省略：`input`（没命中缓存的输入）、`cacheRead`、`cacheWrite5m`、`cacheWrite1h`、`cacheWrite`（不分档的）、`output`（含思考）、`reasoning`（`output` 里思考的部分）、`webSearch`（次数）。`iterations`：Claude 一个请求有几次迭代时，每项一个 `{model, input, cacheRead, cacheWrite5m, cacheWrite1h, output}`，计价时每项按自己的模型算再相加（`longContext` 也按每项判断），`webSearch` 按请求的 `model` 算；有一项的模型没有单价，整个请求算没有单价。顶层的 token 是各项之和。
- `agentCost`：Claude 的 OTel 带的 `cost_usd_micros`，只用来对账。`attempt`：OTel 的第几次尝试，从 1 起。`error`：失败的请求或尝试，`{"status": <HTTP 状态码>, "type": <类型>}`，`type` 可以没有。
- 不存提示词、回复、工具参数、错误的原文、邮箱和组织 ID。
- 账本永久保留。一个月过去后，统计进程把那个月的两份压成 `.jsonl.gz`：先写临时文件，验证能解压、行数相同再删原文件。格式改变时只加字段，不改旧字段的意思。

**合并。** 读账本的地方（`stats.subscribe` 补 OTel、`stats.summary`）都按这些规则：

- 一份里同一 `(agent, id)` 出现几次时取最后一行。
- 同一 `(agent, id)` 记录和 OTel 里都有时合成一个请求：token 以记录的为准；`start`、`end`、`ttft` 以 OTel 的为准（`ttftKind` 为 `measured`）；`agentCost`、`attempt` 取 OTel 的，`account` OTel 的有就取它的，没有取记录的；`origin`、`delegatedBy` 取记录的。同一个 token 字段两边都有而不相等时照样合并，`stats.summary` 计进 `mismatched`。
- Codex 的 OTel 行没有 `id`：`session` 相同、`end` 相差 1 秒以内、`input`、`cacheRead`、`output` 都相同的记录行认作同一个请求；认不出的算旁路请求，`source` 为 `side`（S36）。
- 只在 OTel 里有的 Claude 请求，是旁路请求（`source` 是它的 `query_source`），或者是记录里还没扫到的。`stats.summary` 先等一次扫描再算。
- OTel 的失败尝试（`api_error`）挂到同一 `id` 的请求上；没有同 `id` 的请求时，单独算一个失败的请求。

**价目和费用。** 账本不存美元，费用在读的时候按价目算（ADR-0101 第 5 条）。

- 价目表内嵌在 helper 里，按模型 ID 匹配：先找完全相同的，再去掉末尾的 `-YYYYMMDD` 和方括号后缀（如 `[1m]`）找。一个模型可以有几段，按 `from`（生效日期）选请求的 `end` 那天适用的一段。每段写明从哪里抄的、哪天抄的，不凭记忆写。
- 用户可以在 `~/.phroura/prices.json` 里覆盖或补充（Phroura 不写这个文件）。同一个模型，文件里有的整个替换内嵌的：

  ```jsonc
  {"models": {
    "my-gateway-model": [{"from": "2026-11-01", "input": 2.5, "cacheRead": 0.25, "output": 15, "fast": 2, "ultrafast": 6, "webSearch": 10,
                          "longContext": {"above": 200000, "input": 5, "cacheRead": 0.5, "output": 22.5},
                          "source": "公司网关的价目页", "copiedAt": "2026-11-20"}]
  }}
  ```

  - 单价是每百万 token 的美元数，0–10000 的有限数。`input`、`output` 必有。缓存的单价没有时：`cacheRead` 按 `input` 算；`cacheWrite5m`、`cacheWrite1h`、`cacheWrite` 先找同名的，再找 `cacheWrite`，再找 `cacheWrite5m`，都没有按 `input` 算。
  - `fast`、`ultrafast`：`speed` 为 `fast`、`ultrafast` 时各种 token 的单价乘的倍数，`webSearch` 不乘。`speed` 为空或 `standard` 用原价；别的值（`flex`、以后的新档位），以及这一段没有对应倍率的 `fast`、`ultrafast`，这个请求不算费用，token 计进 `unpriced`，不按原价顶替（ADR-0103）。`webSearch`：每千次搜索的美元数。`longContext`：一个请求的 `input` 加 `cacheRead` 加各种缓存写超过 `above` 时，整个请求改用这组单价。组里 `above`（正整数）、`input`、`output` 必有，缓存的单价缺了照上面的规则在这一组里补；`fast`、`ultrafast`、`webSearch` 用外面的。
  - `source`（1–256 字节，合法 UTF-8，不含控制字符）、`copiedAt`（`YYYY-MM-DD`）必有，终端照样显示。
  - 文件不存在是常态。不是 JSON、超过 256 KiB、有一项不合格时整份不用，`stats.*` 的结果带 `priceFileError: true`。
- **费用** = 各类 token × 各自的单价，单位微美元（10⁻⁶ 美元），每个请求四舍五入成整数。失败的请求不计费。认不出模型或速度（见上）的请求不算费用，它的 token 计进 `unpriced`。
- **不用缓存的费用**（会话数据的"缓存省下多少"）：`cacheRead` 和各种缓存写都按 `input` 的单价算，其余照旧。

### 6.36 `stats.subscribe` / `stats.unsubscribe`

（ADR-0101）一个 agent 会话的逐请求数据，给右栏的会话数据标签（DESIGN §9.11.10）。serve 直接读这个会话的记录，再从账本里补这个会话的 OTel 数据（§6.35 的"合并"），按价目算好费用。读账本时只留这个会话（和认出的子代理）的行，别的会话追加的行只推进读到的位置，不引起重算。中栏显示终端时也能订阅。没有对应的 CLI，agent 调不到。

```jsonc
// stats.subscribe params
{"subscriptionId": "st_1", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"}
// stats.subscribe result
{}
// 第一条带 reset：全部的当前值
{"jsonrpc":"2.0","method":"stats.changed","params":{"subscriptionId":"st_1","reset":true,"otel":"on",
  "totals":{"requests":468,"input":6620,"cacheRead":108150000,"cacheWrite1h":1687500,"output":525000,"reasoning":96000,"cost":45656480,"noCacheCost":449876480},
  "prices":{"claude-opus-5-5":{"input":4,"cacheRead":0.2,"cacheWrite5m":5,"cacheWrite1h":8,"output":20,"source":"https://platform.claude.com/docs/en/about-claude/pricing","copiedAt":"2026-11-23"}},
  "requests":[
    {"id":"req_011CWz2pQ8","source":"compact","model":"claude-opus-5-5","start":"2026-11-23T11:45:20.410Z","end":"2026-11-23T11:45:57.900Z","ttft":2950,"ttftKind":"measured","input":3,"cacheRead":120000,"output":9800,"cost":220012,"turn":1,"from":"otel"},
    {"id":"req_011CWz3k9Y","source":"main","model":"claude-opus-5-5","effort":"xhigh","start":"2026-11-23T12:39:40.058Z","end":"2026-11-23T12:39:51.270Z","ttft":6210,"ttftKind":"measured","input":2,"cacheRead":291400,"cacheWrite1h":7493,"output":582,"reasoning":311,"cost":129872,"turn":3,"from":"both"}
  ],
  "turns":[{"n":1,"at":"2026-11-23T09:43:12Z","text":"继续 ADR-0090 的第二阶段"},{"n":3,"at":"2026-11-23T12:24:10Z","text":"把审核提的两处修掉再跑一遍"}],
  "compactions":[{"at":"2026-11-23T11:45:58Z","trigger":"auto","pre":370585,"post":36927}],
  "live":{"start":"2026-11-23T12:41:33.200Z","source":"main","model":"claude-opus-5-5"}}}
// 之后只带变了的：进行中的请求有了回复
{"jsonrpc":"2.0","method":"stats.changed","params":{"subscriptionId":"st_1","otel":"on",
  "totals":{"requests":469,"input":6623,"cacheRead":108448000,"cacheWrite1h":1689900,"output":525910,"reasoning":96400,"cost":45753492,"noCacheCost":451096292},
  "requests":[{"id":"req_011CWz4a7M","source":"main","model":"claude-opus-5-5","effort":"xhigh","start":"2026-11-23T12:41:33.200Z","end":"2026-11-23T12:41:41.870Z","ttft":2280,"ttftKind":"derived","input":3,"cacheRead":298000,"cacheWrite1h":2400,"output":910,"reasoning":400,"cost":97012,"turn":3,"from":"record"}],
  "live":null}}
// stats.unsubscribe params
{"subscriptionId": "st_1"}
// stats.unsubscribe result
{}
```

- `subscriptionId` 匹配 `^st_[0-9A-Za-z_-]{1,64}$`，由终端生成；同一个 ID 的订阅还在时回 `invalid_params`。一个 serve 最多 8 个（`proto.MaxStatsSubscriptions`），和别的订阅分开算，超出回 `too_large`。
- `agent` 是 `claude`、`codex`、`agy` 之一，别的回 `unsupported`。`path` 的规则同 `chat.subscribe` 的主对话（布局、符号链接、属主、FIFO），不符合回 `not_found`，错误信息不带路径。文件还不存在不算错，订阅照样成功，之后照常读。Claude 另读这个会话旁边 `subagents/` 下的记录，算进来，`source` 为 `subagent`。
- **事件。** 订阅的结果发出之后读一遍，发第一条 `stats.changed`：`reset` 为 true，带全部的当前值，没有的省略（`requests` 省略就是还没有请求）。之后 serve 每秒看一次记录的大小和账本里新的 OTel 行，有变化才发，最多每秒一条，不带 `reset`：
  - `requests`、`turns`、`compactions` 是新增的和变了的项（按 `id`、`n`、`at` 认），终端并进已有的。
  - `totals`、`otel` 每条都带，是完整的当前值。
  - `prices`、`window`、`priceFileError` 变了才带，是完整的当前值。
  - `live` 变了才带：对象是现在进行中的请求，`null` 是没有了。
  - 记录变短、换了文件，或者合并让已经发出的请求不再成立（比如一个只在 OTel 里的请求后来对上了记录里的）时，重新发一条 `reset`。
- **分批。** 一条消息不能超过 1 MiB（§4.1）。`reset` 装不下时拆成几条：第一条带 `reset`，除最后一条外都带 `more: true`，终端收到不带 `more` 的那条才画。`requests` 最多 5000 个，多了只发最近的 5000 个，`dropped` 是没发的个数；`totals` 照样算全部。
- 数值字段是 0 的省略。`cost`、`noCacheCost` 除外：有单价就带，是 0 也带，省略表示没有单价。
- **`otel`**：
  - `on`：账本里有这个会话的 OTel 数据。
  - `off`：这个会话最近一个请求结束已经超过 60 秒，OTel 里还是没有它：没接 OTel，或者接收端没在听。
  - `unknown`：还说不准：还没有请求，或者刚结束不到 60 秒。
  - `none`：这种 agent 没有 OTel（agy）。
  - 按数据判断，不看进程的环境：Claude 把 `settings.json` 的 `env` 用在自己的进程里，`/proc/<pid>/environ` 里没有（2026-11-23 实测）。
- **`requests`** 的每项是 §6.35 合并之后的账本行，去掉 `agent`、`session`、`cwd`、`account`、`agentCost`，另加：
  - `cost`：费用，微美元。没有单价的、失败的省略。
  - `turn`：属于第几条用户消息（`turns` 的 `n`）：开始（没有开始时刻就用结束）之前最近的一条。第一条消息之前的省略。
  - `from`：`record`（只在记录里）、`otel`（只在 OTel 里，多半是旁路请求）、`both`。
  - `subagent`：子代理的 ID，Claude `subagents/agent-<id>.jsonl` 的 `<id>`。
  - `attempts`：OTel 里这个请求之前失败的尝试，每项 `{"end", "durationMs", "status"}`，按时间排，最多 16 项。
  - `error`：失败的请求另带 `message`：agent 写进记录的错误原文（Claude 合成消息的第一个 `text` 块），去掉控制字符，最多 200 字符，终端按不可信文本显示。账本里不存它，只在订阅里读。
  - 按 `end` 从早到晚排，同一 `id` 只出现一次。没有 `id` 的（Codex 的 OTel 行、没有 `request_id` 的失败尝试）由 serve 补一个：`otel:` 加它的 `end`，同一个 `end` 再出现时依次加 `#2`、`#3`。
- **`turns`**：用户发出的消息，每项 `{"n": 序号（从 1 起）, "at": 时刻, "text": 开头最多 120 字符}`。Claude 是 `type` 为 `user`、不是 `isMeta`、内容不是工具结果的行（同 §6.13 的用户消息），Codex 是 `user_message`，agy 是 `USER_INPUT`。`text` 去掉控制字符，按不可信文本显示。最多 2000 项，多了只留最近的。
- **`compactions`**：每项 `{"at", "trigger", "pre", "post"}`。Claude 取 `subtype` 为 `compact_boundary` 的行的 `compactMetadata`：`trigger`（`auto`、`manual`）、`preTokens`、`postTokens`。Codex 是 `compacted`，只有 `at`。最多 256 项。
- **`live`**：进行中的请求，`{"start", "source", "model"}`。只有 Claude 有：最后一条 `api-request` 行还没有 assistant 行用 `requestRef` 指回它、后面也没有错误行，并且是 10 分钟之内写的。
- **`window`**：Codex 记录里最近一条 `task_started` 的 `model_context_window`。Claude 的窗口、阈值和上下文的构成在终端那边（`agent.model`、`agent.context`，§5.5）；agy 不报窗口。
- **`totals`**：全部请求（含没发的）的合计：`requests`（不算失败的）、`failed`、各类 token、`cost`、`noCacheCost`（不用缓存的费用，微美元，§6.35）、`unpriced`（没有单价的请求的 token 数：`input`、`cacheRead`、各种缓存写和 `output` 相加）。没有单价的请求不进 `cost` 和 `noCacheCost`。
- **`prices`**：这个会话用到的、有单价的模型，各自现在适用的那一段（§6.35 的格式，不带 `from`）。终端拿它列账单的分项。`priceFileError: true`：`prices.json` 有而不合格，这次只用了内嵌的。
- 读不到（目录没了、格式变了）不是错误，当作没有。订阅一直到 `stats.unsubscribe`、通道 B 关闭或 serve 退出，之后不会自己恢复：终端在下一个 serve 上重新订阅，从 `reset` 收起。
- `stats.unsubscribe`：ID 不存在回 `not_found`。返回后不再有它的事件；已经在路上的，终端按 ID 丢掉。
- 慢的磁盘不能拖住通道 B：读和合并放在订阅自己的 worker 里。记录按位置增量读（同 §6.13），账本里的 OTel 行按 `otel-*.jsonl` 的大小增量读，只读请求时间范围涉及的月份。
- 记录和 OTel 的内容是不可信文本，只用来显示，不影响任何权限。serve 的日志只记 ID 和失败的原因，不记路径和内容。新增的方法，不升协议版本。

**摘要订阅**（ADR-0104）。参数带 `"summary": true` 时只发合计和几个摘要数，给 Chat 输入框里的信息栏（DESIGN §9.20）：

```jsonc
// stats.subscribe params：只要摘要
{"subscriptionId": "st_2", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "summary": true}
// stats.subscribe result
{}
// 第一条带 reset
{"jsonrpc":"2.0","method":"stats.changed","params":{"subscriptionId":"st_2","reset":true,"otel":"on",
  "totals":{"requests":468,"input":6620,"cacheRead":108150000,"cacheWrite1h":1687500,"output":525000,"reasoning":96000,"cost":45656480,"noCacheCost":449876480},
  "summary":{"turns":19,"compactions":1,"ttft":2950,"speed":61.8}}}
// 之后变了才发，三项每条都带
{"jsonrpc":"2.0","method":"stats.changed","params":{"subscriptionId":"st_2","otel":"on",
  "totals":{"requests":469,"input":6623,"cacheRead":108448000,"cacheWrite1h":1689900,"output":525910,"reasoning":96400,"cost":45753492,"noCacheCost":451096292},
  "summary":{"turns":19,"compactions":1,"ttft":2910,"speed":62.4}}}
```

- `summary` 省略或为 false 是上面的完整订阅。摘要订阅和完整订阅分开计数：完整的最多 8 个，摘要的最多 16 个（`proto.MaxStatsSummaries`），超出回 `too_large`。两种订阅的 ID 共用一个名字空间。
- 读法、合并、费用、`otel`、`totals` 和完整订阅完全一样，只是不发 `requests`、`turns`、`compactions`、`prices`、`priceFileError`、`window`、`live`，也没有 `more`、`dropped`：一条一定装得下。
- **`summary`** 的字段都可选，没有的省略，一个都没有时是 `{}`：
  - `turns`：用户消息的条数，即完整订阅 `turns` 最后一项的 `n`，不受 2000 项的限制。
  - `compactions`：压缩的次数，即完整订阅 `compactions` 的个数，不受 256 项的限制。
  - `ttft`：首字时间的中位，毫秒。取没有失败、`ttft` 大于 0、`ttftKind` 不是 `turn` 的请求；个数为偶数时取中间两个的平均，可以带小数。
  - `speed`：生成速度的中位，token 每秒：输出除以从首字到结束的时间（DESIGN §9.11.10），只算有首字时间、输出大于 0、时长大于首字时间的请求；取中位的规则同 `ttft`。
  - 中位数的算法在 proto 里，会话数据标签和 serve 共用，同一份数据两边算出的数一样。
- **事件**：第一条带 `reset`。之后 serve 每秒看一次，`totals`、`otel`、`summary` 有一样变了才发，三项每条都带，是完整的当前值，最多每秒一条。完整订阅要重发 `reset` 的情形（记录变短、换了文件、合并推翻了已发的请求），这里同样重发一条 `reset`。

### 6.37 `stats.summary`

（ADR-0101 第 7 条、ADR-0111）按时间范围和分组合计账本，给设置里的"用量"页（DESIGN §11.9）。没有对应的 CLI，agent 调不到。

```jsonc
// stats.summary params
{"from": "2026-11-01T00:00:00Z", "to": "2026-12-01T00:00:00Z", "by": ["day", "agent"], "utcOffset": 480}
// stats.summary result
{"rows": [
  {"key": {"day": "2026-11-23", "agent": "claude"}, "requests": 2410, "failed": 3, "input": 41200, "cacheRead": 512300000, "cacheWrite1h": 8120000, "output": 2310000, "reasoning": 402000, "cost": 213784800, "noCacheCost": 2128044800, "sessions": 14, "first": "2026-11-23T00:12:09.311Z", "last": "2026-11-23T15:58:40.020Z"},
  {"key": {"day": "2026-11-23", "agent": "codex"}, "requests": 377, "input": 1820000, "cacheRead": 30100000, "output": 210000, "reasoning": 98000, "unpriced": 32130000, "sessions": 9, "first": "2026-11-23T02:40:51.775Z", "last": "2026-11-23T13:31:02.904Z"}
 ],
 "gaps": [{"from": "2026-11-01T00:00:00Z", "to": "2026-11-23T12:53:21Z"}],
 "roots": {"claude": ["/home/u/.claude"], "codex": ["/home/u/.codex", "/home/u/.codex-sub"]},
 "scannedAt": "2026-11-23T13:40:00Z"}

// 会话排行的一页：只看 Codex 里归进 /home/u/proj 的，按金额排
{"from": "2026-10-25T16:00:00Z", "to": "2026-11-24T16:00:00Z", "by": ["session"], "utcOffset": 480, "scan": false,
 "filter": {"agent": "codex", "project": "/home/u/proj"}, "projects": ["/home/u/proj", "/home/u/proj/web"], "order": "cost", "limit": 20, "offset": 0}
{"rows": [
  {"key": {"session": "01a20817-cf46-7392-824b-e056fe5e6474"}, "requests": 412, "input": 3018000, "cacheRead": 61200000, "output": 402000, "reasoning": 211000, "cost": 41250000, "noCacheCost": 190220000, "sessions": 1, "first": "2026-11-23T11:08:36.351Z", "last": "2026-11-23T12:40:09.118Z",
   "session": {"title": "实现 stats.summary 的分页", "cwd": "/home/u/proj", "delegatedBy": "ph-proj-2"}}
 ],
 "total": 273,
 "roots": {"codex": ["/home/u/.codex", "/home/u/.codex-sub"]},
 "scannedAt": "2026-11-24T15:20:00Z"}
```

- `from`、`to`：RFC 3339，`from` 早于 `to`，相差不超过 400 天。按请求的 `end` 筛，含 `from`、不含 `to`。
- `by`：0–3 项，不重复，从 `day`、`month`、`agent`、`model`、`cwd`、`account`、`source`、`session`、`origin`、`project` 里选，`day` 和 `month` 不能同用。空数组只要一行总计。
  - `session`：卷起来的会话。`source` 为 `subagent` 且有 `parent` 的请求按 `parent` 归，其余按 `session`。下面说的"会话"都是卷起来的。
  - `origin`：发起方式，`delegated`、`side`、`subagent`、`direct` 之一，从前往后先符合哪条算哪种：会话里（这次读到的、范围内的请求中）有一个请求带 `origin: "delegated"` 时，整个会话的请求都是 `delegated`；`source` 为 `subagent` 的是 `subagent`；`source` 为空（agy 的主线程）、`main`、`sdk`、`exec` 的是 `direct`；其余是 `side`。
  - `project`：要同时给 `projects`。一个会话归进它最早（`end` 最早）一个带 `cwd` 的请求的 `cwd` 所在的、最深的那个 `projects` 前缀（路径相同或者在它下面），归不进的是空字符串。只看范围内的请求，在 `filter` 之前算，所以同一个会话不会被拆开，筛选也不改变它的归属。
- `projects`：0–64 个干净的绝对路径，不重复，服务器上的路径。只有 `by` 或 `filter` 用到 `project` 时才能给，用到时必须给。
- `filter`：对象，键从 `agent`、`model`、`origin`、`project`、`account`、`session` 里选，值是字符串，格式同对应分组的值（`account`、`project`、`model` 可以是空字符串，空的 `model` 匹配没有型号的请求）。给了几个键就要同时满足。`origin`、`project`、`session` 按上面的规则先算出来再比。
- `order`：`cost`、`tokens`、`requests` 之一，都是从大到小，同值按 `key` 排；没有 `cost` 的组按 0 排在有的后面。`tokens` 是 `input`、`cacheRead`、`cacheWrite5m`、`cacheWrite1h`、`cacheWrite`、`output` 之和（`reasoning` 已含在 `output` 里）。不给时按 `key` 排。
- `limit`：1–200；`offset`：0 起的整数，默认 0。只能和 `order` 一起用。`order`、`limit` 都不能和含 `day`、`month` 的 `by` 一起用。
- `scan`：默认 true；false 时不叫统计进程扫描，直接读账本现有的。同一页接连发的几个查询，第一个扫描，其余用 false，可以用上下面的缓存。
- `maxAge`：0–60000 的整数，毫秒，只能和 `"scan": false` 一起给。大于 0 时，serve 可以用不早于这么多毫秒之前读出的账本作答，即使账本之后又追加了行；没给或 0 时账本变了就重读。用户在一页里接连换选择时，几个查询用同一份账本，又不用每次重读（ADR-0111）。
- `utcOffset`：分钟，−840–840 的整数，只影响 `day`、`month` 的分界，默认 0。
- 不合格回 `invalid_params`。
- **处理**：`scan` 不是 false 时先叫统计进程扫一次（`stats.scan`，最多等 30 秒；进程不在或超时就用账本现有的），再读范围涉及的月份（`.gz` 也读），按 §6.35 合并、计价、分组。
- **缓存**：serve 按账本种类和 UTC 月份保留已解码的行、文件的身份（设备和 inode）、大小、修改时刻、最后一个完整行的结束偏移和之前最多 4 KiB 的摘要。原文件只变长时，从该偏移读追加部分。原文件或归档的身份变化（包括压缩和出现迟到的原文件）、文件变短、摘要不符，或文件没有变长但修改时刻变了时，整月重读；新月份首次整月读。读取成功才更新行和偏移，取消的读取不更新。合并结果按考虑跨月匹配后的月份跨度缓存，涉及的月份变化时，重新合并整个跨度。结果按 `end` 排序，用二分查找切出查询的 `[from, to)`。同一月份跨度内，7 天、30 天和本周期可以共用合并结果；每行的计价也可以复用，价格文件的身份、大小或修改时刻变化时重新计价。指定大于 0 的 `maxAge` 且该跨度在这段时间内读过时，直接用缓存的合并结果，跳过记录和 OTel 文件的检查；覆盖仍每次读取。最多缓存 32 个月、50 万条解码行，超出时先丢弃这次查询的跨度用不到的月份（从最旧的起），并移除涉及这些月份的合并结果；合并结果最多保留 4 个跨度、共 30 万行，超出时先丢弃这次查询以外、最久未使用的跨度。用量账本缓存 10 分钟没用就丢弃。这些判断假定账本只在末尾追加、改写一律换文件（统计进程就是这样写的）：同一个文件原地改写成同样大小、改回原来的修改时刻，看不出来；价格文件和 `cursor.json` 也一样。
- `rows`：一组一行。`key` 里是分组的值：`day` 写 `YYYY-MM-DD`，`month` 写 `YYYY-MM`，没有 `account`、`cwd` 的和归不进项目的写空字符串。其余字段同 `stats.subscribe` 的 `totals`，组里一个有单价的请求都没有时省略 `cost` 和 `noCacheCost`。另有：
  - `sessions`：组里有几个会话（卷起来的）。
  - `first`、`last`：组里最早、最晚一个请求的 `end`。
  - `session`：只在 `by` 含 `session` 时有，三个字段都可以没有。`title` 是这个会话的标题，取法同 `sessions.list` 的同种 agent（§6.7），只给这次返回的行去取，读不到就省略。委派的会话取到的标题以 `SpawnPromptSource` 在 `%s` 之前的部分开头时（Codex 的 `history.jsonl` 记的就是首条消息），按 §6.35 的委派规则找标记，跳过标记之后的空白行和以 `[phroura] ` 开头的系统说明行。取余下的第一行，去掉开头的 `#` 和空白（委派的简报以 `# <名字>` 起头）。标题经 `proto.SessionTitle` 清洗，同 `sessions.list`，最多 `MaxSessionTitleLen` 个字符。结果校验的上限是 200 个字符。`cwd` 是上面 `project` 用的那个 `cwd`。`delegatedBy` 是会话里的请求带的 `delegatedBy`（有几个不同时取 `end` 最早的）。
  - 不给 `limit` 时最多 5000 行，超出回 `too_large`；给了时最多 `limit` 行，从第 `offset` 组起，另带 `total`：一共有几组（超过 5000 组时同样回 `too_large`）。
- `gaps`：范围内 OTel 接收端没在听的时段（§6.35 的"覆盖"），这些时段里旁路请求可能缺了，主请求不受影响。从来没有接过 OTel 时是整个范围。
- `roots`：统计进程扫的记录目录（§6.35 的"哪些配置目录"：`roots.json` 里的加上默认目录，只列存在的），按 agent 分，没有的 agent 省略。`filter` 给了 `agent` 时只列那一种。终端用它决定列出哪些 harness、在页脚写统计了哪些目录。
- `mismatched`：记录和 OTel 的 token 对不上的请求数，0 时省略。`scannedAt`：最近一次扫描完成的时刻，从没扫过时省略。`priceFileError` 同 `stats.subscribe`。
- 回复的顺序同 §6.27：serve 收下后接着处理后面的请求，算完才回复。同一时间只算一个，后来的排队，最多等 16 个，队列满时立即回 `rate_limited`。一次最多读 4 GiB（按解压后算；归档恢复时为校验原文件前缀读的字节也算），超过回 `too_large`。统计进程不在时读 `stats/cursor.json` 另有 128 MiB 的上限。
- 新增的方法和这些新增的参数、字段，都不升协议版本。

### 6.38 `swarm.subscribe` / `swarm.unsubscribe` / `swarm.history`

agy 的 swarm 留言板（ADR-0110），给子代理面板里的"留言板"用。只读：agy 自己的留言板也不能发帖，要对 swarm 说话，就在主对话里对协调者说。没有对应的 CLI，agent 调不到。

```jsonc
// swarm.subscribe params：path 是协调者的主对话记录
{"subscriptionId": "sw_1", "agent": "agy", "path": "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/.system_generated/logs/transcript_full.jsonl"}
// swarm.subscribe result
{}
// 第一条事件：reset，最新的至多 300 条，more 是更早还没给的条数
{"jsonrpc":"2.0","method":"swarm.posts","params":{"subscriptionId": "sw_1", "reset": true, "more": 0, "posts": [{"seq": 1, "agent": "coordinator", "kind": "brief", "time": "2026-11-24T13:07:36Z", "text": "@adddoc You own docs/add.md. …"}, {"seq": 4, "agent": "muldoc", "time": "2026-11-24T13:08:25Z", "text": "@coordinator [done] Wrote `docs/mul.md` …"}]}}
// 之后只发新追加的
{"jsonrpc":"2.0","method":"swarm.posts","params":{"subscriptionId": "sw_1", "posts": [{"seq": 6, "agent": "coordinator", "time": "2026-11-24T13:09:42Z", "text": "[done] Both docs/add.md and docs/mul.md are written and verified."}]}}
// 还没有 swarm 时：posts 为空的 reset，之后 swarm 出现了再发一条 reset
{"jsonrpc":"2.0","method":"swarm.posts","params":{"subscriptionId": "sw_2", "reset": true, "more": 0, "posts": []}}
// swarm.history params：seq 小于 before 的，至多 limit 条
{"subscriptionId": "sw_1", "before": 401, "limit": 200}
// swarm.history result
{"posts": [{"seq": 201, "agent": "adddoc", "time": "2026-11-24T14:01:02Z", "text": "…"}], "more": 0}
// swarm.unsubscribe params
{"subscriptionId": "sw_1"}
// swarm.unsubscribe result
{}
```

- `subscriptionId` 匹配 `^sw_[0-9A-Za-z_-]{1,64}$`，由终端生成；同一个 ID 的订阅还在时回 `invalid_params`。一个 serve 最多 8 个（`proto.MaxSwarmSubscriptions`），超出回 `too_large`。
- `agent` 要读得出 swarm（现在只有 agy），否则回 `unsupported`。`path` 的规则同 `subagents.subscribe`：不是干净的绝对路径回 `invalid_params`，不符合记录布局、或者是子代理的记录回 `not_found`，错误信息不带路径。读的是 `<sys>/swarm/board.jsonl`，`swarm.json` 的 `backend` 要是 `local`（§6.13 "agy 的 `agents` 来源"）；没有 swarm 不是错误，发一条 `posts` 为空的 `reset`，之后照常看，swarm 出现了再发 `reset`。
- **一条留言**：`seq` 正整数；`agent` 是发帖的成员，最长 64 字节；`time` 按 §6.13 的规则换成 UTC，写成 `Z` 结尾、精确到秒，换不了省略；`kind` 可选，1–32 个 `[a-z_]`（agy 的任务简述是 `brief`），别的省略；`text` 最多 16 KiB，在 rune 边界截断，截过时 `truncated` 为 `true`。都是合法 UTF-8、不含 NUL 和控制字符（`text` 里的换行和制表符保留）。`seq` 或 `agent` 不合格、不是 JSON 对象的行跳过，不算条数。按文件里的顺序给。
- **读法**：最多每秒看一次。第一次只从文件结尾往前 16 MiB 处之后的第一个行首读起（不到 16 MiB 就从头），更早的不解析。之后按增量读：只读上次之后新写的部分，没写完的最后一行等写完；超过 64 KiB 的一行跳过。文件变短、换了 inode，或者上次读到的最后一行（保存它的偏移和内容的摘要）对不上了，就从头读，再发一条 `reset`。一次读到的新留言超过 300 条时也改发 `reset`。
- **大小**：一条事件或 `swarm.history` 结果里的 `posts` 编码后最多 768 KiB；`reset` 放不下时丢最早的，计进 `more`。每个订阅只留最新的、编码后合计 4 MiB 以内的留言，更早的连同第一次没读的部分都取不到，不计进 `more`：`more` 只数 `swarm.history` 还取得到的。
- **`swarm.history`**：`before` 是正整数，`limit` 是 1–200，省略为 100，否则回 `invalid_params`；ID 不存在回 `not_found`。在订阅留着的留言里取 `seq` 小于 `before` 的最后 `limit` 条，按文件的顺序，`more` 是比这些更早、还取得到的条数。
- `swarm.unsubscribe`：ID 不存在回 `not_found`。返回后不再有它的事件；已经在路上的，终端按 ID 丢掉。订阅一直到退订、通道 B 关闭或 serve 退出，之后不会自己恢复：终端在下一个 serve 上重新订阅，从头收 `reset`。
- 读放在订阅自己的 worker 里，慢的磁盘不拖住通道 B。内容是不可信文本，同 §6.13。serve 的日志只记 ID 和失败的原因，不记路径和留言。新增的方法，不升协议版本。

### 6.39 `chat.commands`

Chat 输入框的弹层（ADR-0131）要的 `/` 命令和 skill 清单：每项的类别、参数，以及运行中怎么处理。客户端在弹层打开时调用，不轮询（下面的 `refreshing` 除外）。没有对应的 CLI，agent 调不到。

```jsonc
// chat.commands params
{"session": "ph-web-1", "agent": "codex"}
// chat.commands result
{"commands": [
  {"name": "model", "kind": "panel", "argKind": "run", "picker": "model", "args": "optional", "hint": "[id] [--reasoning=L] [--speed=T]", "description": "choose what model and reasoning effort to use", "source": "builtin", "running": "now"},
  {"name": "compact", "kind": "run", "args": "none", "description": "summarize conversation to prevent hitting the context limit", "source": "builtin", "running": "no"},
  {"name": "review", "kind": "panel", "argKind": "prompt", "args": "optional", "hint": "[instructions]", "description": "review my current changes and find issues", "source": "builtin", "running": "no"},
  {"name": "status", "kind": "view", "args": "none", "description": "show current session configuration and token usage", "source": "builtin", "running": "now"},
  {"name": "stop", "aliases": ["clean"], "kind": "run", "args": "none", "description": "stop all background terminals", "source": "builtin", "running": "now"},
  {"name": "demo", "prefix": "$", "kind": "prompt", "description": "Demo skill", "source": "project", "running": "queued"}
], "complete": true, "at": "2026-11-29T10:41:20Z"}
// Claude：插件报的清单，describe 的参数提示和 immediate 已经合并
{"commands": [
  {"name": "compact", "kind": "run", "hint": "<instructions>", "description": "…", "source": "builtin", "running": "queued"},
  {"name": "rename", "kind": "run", "hint": "[name]", "description": "…", "source": "builtin", "running": "now"},
  {"name": "model", "kind": "panel", "argKind": "run", "picker": "model", "hint": "[model]", "description": "…", "source": "builtin", "running": "now"},
  {"name": "s44probe:plugskill", "kind": "prompt", "description": "S44 plugin skill", "source": "plugin", "plugin": "s44probe", "running": "queued"}
], "complete": true, "at": "2026-11-29T10:37:02Z"}
// Claude 没有插件报的清单
{"commands": [], "complete": false, "missing": "plugin"}
// 第一次取 skill 还没完，先给内置命令
{"commands": [{"name": "model", "kind": "panel", "argKind": "run", "picker": "model", "args": "optional", "source": "builtin", "running": "now"}], "complete": false, "missing": "pending", "refreshing": true}
// 窗格的进程树里没有这个 agent
{"reason": "noAgent"}
```

**参数。** `session`、`agent` 同 `chat.ready`（§6.15）。`agent` 要有 `proto.Agents` 的 `ChatCommands`（Claude、Codex、agy），否则回 `unsupported`。窗格的进程树里没有这个 agent 时，结果只有 `"reason": "noAgent"`。找法同 `chat.ready` 的 `noAgent`，不查前台和模式。

**一项。**

- `name`：不带前缀，1–128 字节，合法 UTF-8，没有空白和控制字符。
  - `prefix`（可选）：省略是 `/`，Codex 的 skill 是 `$`。
  - `aliases`（可选）：同样格式的别名，最多 8 个。
- `kind`：不带参数时的类别，`run`、`prompt`、`panel`、`view` 之一（附录 F 的开头）。`argKind`（可选）是带参数时的类别，省略同 `kind`。
- `args`（可选）：`none`、`optional`、`required`；省略是不知道（Claude 插件报的、skill）。
- `hint`（可选）：参数提示，最多 200 字节。`description`（可选）：最多 1 KiB。两者都是 agent 给的不可信文本，helper 先整理成一行：连续的空白（含换行、制表符）并成一个空格，去掉别的控制字符和首尾空白，再在 rune 边界截断（skill 的 YAML 描述常常跨行，S44 第 3 级）。
- `picker`（可选）：`model`、`effort`、`speed` 之一。客户端打开自己的选择器（模型和强度经 §6.23），不经 `chat.send` 发这条命令，带不带参数都一样。
- `source`：`builtin`、`user`、`project`、`plugin`、`mcp`、`system`、`admin` 之一。是 `plugin` 时，可选的 `plugin` 是插件名，最多 128 字节。
- `running`：agent 运行中发这条命令会怎样：`now` 立即执行，`queued` 排到这一轮之后，`no` 不能发（`chat.send` 报 `running`）。Codex 的 skill 是 `queued`：含它的消息运行中要带 `running: "turn"`（§6.20）。
- 客户端遇到不认识的 `kind`、`picker`、`running` 按不能发处理，遇到不认识的字段跳过。

**结果。**

- `commands`：最多 2048 项，编码后最多 768 KiB，多了丢后面的，`complete` 为 `false`。顺序：Claude 照插件报的；Codex、agy 先内置命令（附录 F 的顺序），再 skill。
- `complete`：清单全了为 `true`。为 `false` 时 `missing` 说缺了什么：
  - `plugin`：Claude 的插件没报，或者报的不是这个进程。
  - `binary`：找不到 `codex` 或 `agy`。
  - `unsupported`：agy 的版本太老。
  - `pending`：第一次取还没完。
  - `failed`：取了，但失败、超时或者输出认不出。
  - `truncated`：超过上限。

  客户端不认识的值按 `failed` 处理。
- `at`（可选）：清单里非内置的部分取自什么时候，UTC、精确到秒。Claude 是插件上次写的时刻，Codex、agy 是 serve 取到的时刻。
- `refreshing`（可选）：为 `true` 时 serve 正在后台重取。弹层还开着时客户端 2 秒后再调一次，直到它不为 `true`。

**Claude。**

- **读哪份**：serve 按 §6.5 读到这个窗格里 Claude 的 `sessionId`，读 `~/.phroura/run/commands/<sessionId>`（`phroura commands` 写的，§7.5）。
  - 文件要是当前用户拥有的常规文件，不跟随符号链接，不超过 2 MiB；`pid` 等于窗格里的 Claude、`procStart` 等于它 `/proc/<pid>/stat` 的 starttime 才算数。
  - 读不到、对不上都是 `missing: "plugin"`，`commands` 为空：没有插件就没有清单（ADR-0131 第 3 条），不退回 `stream-json`。
  - 按文件的修改时间缓存。
- **每项的字段**：
  - 按名字查附录 F.1。表里有的取表的 `kind`、`argKind`、`picker`、`aliases`。`source` 是 `builtin` 而表里没有的按 `run`：Claude 本地命令的输出进记录。其余（`user`、`plugin`、`mcp`）是 `prompt`。
  - `running`：`immediate` 为真是 `now`，否则 `queued`。MCP prompt 没有 describe，按 `queued`。
  - MCP prompt 在 `$.command.list()` 里叫 `<server>:<prompt> (MCP)`，`name` 换成 Claude 认的 `mcp__<server>__<prompt>`：以最后一个 `:` 分开 server 和 prompt（插件的 server 名里有 `:`），server 名里 `[A-Za-z0-9_-]` 以外的字符（按 UTF-16 单元）都换成 `_`；以 `claude.ai ` 开头的 server 再把连续的 `_` 并成一个、去掉首尾的 `_`。不带后缀的（claude.ai 连接器的 prompt 以自己的名字列出）照原样。换完还不合 `name` 规则的跳过。Claude 认这个写法，也认带后缀的全名，不认去掉后缀的 `<server>:<prompt>`（2.1.332，S44 第 3 级）。
  - `hint` 取 `argumentHint`。不给 `args`。
- **待核对**（第 3 级）：
  - `user-invocable: false` 的 skill 也在 `list()` 里（S44），describe 标了 `isHidden` 才去掉。没标时照样列出，发出去 Claude 会拒。

**Codex。**

- **内置命令**取附录 F.2。Codex 按型号加的速度档命令（`/fast` 等）不在表里，速度在模型选择器里换（ADR-0102）。
- **怎么取 skill**：serve 起 `codex app-server`：
  - 可执行文件同 §6.33 的找法。
  - 环境是 serve 自己的，去掉 `TMUX`、`TMUX_PANE`；`HOME`、`CODEX_HOME` 换成窗格里 Codex 进程环境里的值（`/proc/<pid>/environ`），没有 `CODEX_HOME` 就不设。
  - 工作目录是这个进程的 `/proc/<pid>/cwd`，读不到是 `missing: "failed"`。
  - stdin、stdout 是管道，stderr 丢弃。在自己的会话里（setsid）运行，结束或超时时连它起的进程一起杀。
- **调用顺序**：
  1. 发 `initialize`，`clientInfo` 为 `{"name": "phroura", "version": <helper 的版本>}`。
  2. 收到结果后发 `initialized` 通知。
  3. 发 `skills/list`，`params` 为 `{"cwds": [<工作目录>]}`。
  4. 收到结果就关掉 stdin，等它退出，最多 1 秒，之后杀掉。

  从起进程到拿到 `skills/list` 的结果共 5 秒，stdout 每行最多 4 MiB。不带 `--disable plugins`：插件自带的 skill 也要列出来，启动时连一次 GitHub 是 Codex 自己的行为，TUI 每次启动也一样（S44）。
- **读结果** `result.data[].skills[]`：
  - `enabled` 为 `false` 的跳过，`name` 不合格的跳过。
  - `scope` 的 `repo`、`user`、`system`、`admin` 对应 `source` 的 `project`、`user`、`system`、`admin`。名字带 `:` 的是插件的（`<插件>:<名字>`），`source` 为 `plugin`，`plugin` 取冒号前的部分。
  - 同名的只留一个，按 `repo`、`user`、`system`、`admin` 的顺序取第一个：Codex 在同名时用的也是这个（S44）。
  - `description` 取原文，`path` 不传。
- **缓存**：按（`CODEX_HOME`，没有时用 `HOME`；工作目录）缓存 60 秒。同一个键同时只取一次，后来的请求等它。
  - 有缓存就立即回；缓存过期了，同时在后台重取，结果带 `refreshing`。
  - 没有缓存时最多等 1.5 秒，等不到先回内置命令，带 `missing: "pending"` 和 `refreshing`。

**agy。**

- **内置命令**取附录 F.3。
- **怎么取 skill**：serve 运行 `agy -p /skills --output-format json`。
  - 可执行文件、会话、杀进程、stdin 和 stderr 同 Codex。环境里的 `HOME` 换成窗格里 agy 进程的，工作目录同 Codex。
  - 先跑 `agy --version`，读法同 §6.33 的第 1 步。低于 1.5.20 时不跑，`missing: "unsupported"`：更老的版本没核对过，可能把它当成一句话、开回合。
  - 限时 15 秒（实测 4.3 秒），stdout 最多 1 MiB。
- **读结果**：stdout 要是一个 JSON 对象，`status` 为 `"SUCCESS"`、`num_turns` 为 0、`command.name` 为 `"skills"`，否则是 `missing: "failed"`。读 `command.data.skills[]`：
  - `name` 不合格的跳过。
  - TUI 的 `/` 菜单不列的跳过：1.5.20 是 `automation`、`migrate-agent-settings`、`migrate-workflows`，规则不明（S44）。
  - `builtin` 为真的是 `builtin`；`path` 在 `HOME` 下的是 `user`；其余是 `project`。
  - `description` 取原文，`path` 不传。
- **缓存**：按（`HOME`，工作目录）缓存 10 分钟，其余同 Codex。
- agy 运行中的命令和 skill 一律是 `running: "no"`（§6.20）。

**其余。**

- serve 收下请求后接着处理后面的请求，取完才回复（同 §6.27）。
- 起的进程的输出、路径和清单内容不进日志和错误信息；日志只记取没取到和原因。
- 新增的方法，不升协议版本。

### 6.40 `chat.files`

Chat 输入框的 `@` 文件候选（ADR-0131 第 4 条）：在窗格里 agent 的工作目录下，按查询模糊匹配文件和目录。三家共用这一个实现。客户端在弹层打开时、查询变了停 100 ms 之后调用。没有对应的 CLI，agent 调不到。

```jsonc
// chat.files params：query 不带 @
{"session": "ph-web-1", "agent": "claude", "query": "srcapp"}
// chat.files result
{"root": "/home/u/proj", "files": [
  {"path": "src/app.go", "match": [0, 1, 2, 4, 5, 6]},
  {"path": "src/app/", "dir": true, "match": [0, 1, 2, 4, 5, 6]},
  {"path": "web/src/components/app_test.go", "match": [4, 5, 6, 19, 20, 21]}
], "complete": true}
// 窗格的进程树里没有这个 agent
{"reason": "noAgent"}
```

- **参数**：
  - `session`、`agent` 同 `chat.ready`；`agent` 要有 `proto.Agents` 的 `ChatFiles`（Claude、Codex、agy），否则回 `unsupported`。
  - `query`：0–256 字节，合法 UTF-8，不含控制字符，否则回 `invalid_params`。
  - `limit`（可选）：1–50，省略为 20。
- **根目录**：窗格里这个 agent 进程的 `/proc/<pid>/cwd`。进程找法同 `chat.ready` 的 `noAgent`，找不到时结果只有 `"reason": "noAgent"`。`root` 是根目录的干净的绝对路径；读不到回 `internal_error`。
- **列文件**：
  - 根目录在 git 的工作区里时，按 ADR-0121 的受控配置视图，在根目录运行 `git ls-files -z --cached --others --exclude-standard`：路径相对根目录，只列根目录以下的，忽略规则照用户的。子模块只列它的目录本身。
  - 不在仓库里、服务器上没有 git、git 失败时，从根目录有界地遍历：最多 16 层，跳过名为 `.git` 的目录，不跟随符号链接（链接本身算一个文件）。
  - 两种方式都最多 20 万项、3 秒，到了就停，`complete` 为 `false`。
  - 每个文件的上级目录也是候选：`dir` 为 `true`，路径以 `/` 结尾。
  - 同一个根目录的列表缓存 5 秒，同时只列一次。
- **匹配**：
  - 不分大小写，查询里的字符按顺序出现在路径里（子序列）才算。
  - 分数高的在前。加分的情形：匹配落在最后一段（文件名）上、匹配连续、匹配在一段的开头或 `_-.` 之后。路径越短越好，同分按路径的字典序。
  - `match` 是匹配上的字符在 `path` 里的位置（按 rune 从 0 数），给客户端高亮。
  - 查询为空时都算，按路径的段数、再按字典序排，不带 `match`。
- **结果**：
  - `files` 最多 `limit` 项。路径用 `/` 分隔、相对 `root`，不以 `./` 开头。只列合法 UTF-8、没有控制字符的路径：`-z` 下 git 原样给出文件名，不合格的跳过。
  - `complete` 为 `false` 表示没列全（上面的上限）。
- **插入**：写法由客户端按 agent 决定（ADR-0131 第 4 条，`proto.Agents` 的 `ChatFileInsert`）。Claude 插 `@相对路径`（有空白或引号时 `@"…"`），Codex、agy 只插相对路径（有空白或反引号时用反引号括起来，同 Markdown 的行内代码）。是图片、agent 又收附件时改成附件，绝对路径是 `root` 加 `/` 加 `path`。
- 服务器上的路径一律用 `path` 处理（不变量 1）。查询和文件名不进日志和错误信息。新增的方法，不升协议版本。

### 6.41 `shell.run` / `shell.cancel` / `shell.complete` / `shell.forward`

Chat 的快捷终端（ADR-0134）：用户在 Chat 输入框的命令模式里写的命令，在窗格里这个 agent 的工作目录下、按用户自己的环境运行，结果给 Chat 的浮层；命令模式的补全；把结束的作业整理成转述给 agent 的文字。只由用户在命令模式里的按键和点击发出，没有对应的 CLI，通道 A 没有这些方法，agent 调不到。

```jsonc
// shell.run params
{"session": "ph-web-1", "agent": "claude", "command": "go test ./..."}
// shell.run result：作业已经接下，在后台执行
{"job": "sj_1", "cwd": "/home/u/proj"}
// 窗格的进程树里没有这个 agent：不建作业
{"reason": "noAgent"}

// shell.cancel params
{"job": "sj_1"}
// shell.cancel result
{}

// 事件：进行中，增量
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_1", "state": "running", "output": "ok  \tphroura/internal/proto\t0.412s\n"}}
// 事件：头 256 KiB 推完以后，只推末尾的快照
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_3", "state": "running", "omittedBytes": 1048576, "tail": "--- FAIL: TestRender (0.02s)\n"}}
// 事件：结束
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_1", "state": "done", "exit": 0, "env": "login", "elapsedMs": 12345, "bytes": 2048}}
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_2", "state": "done", "exit": 1, "env": "login", "elapsedMs": 830, "bytes": 5, "output": "FAIL\n"}}
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_3", "state": "failed", "reason": "timeout", "env": "login", "elapsedMs": 600000, "bytes": 5242880, "omittedBytes": 4911104, "tail": "--- FAIL: TestRender (0.02s)\n"}}
{"jsonrpc":"2.0","method":"shell.job","params":{"job": "sj_4", "state": "canceled", "env": "serve", "elapsedMs": 2100, "bytes": 0}}

// shell.complete params：光标在第一个词里
{"session": "ph-web-1", "agent": "claude", "text": "gi"}
// shell.complete result
{"cwd": "/home/u/proj", "env": "login",
 "history": [{"command": "git status", "match": [0, 1]}],
 "commands": ["gio", "git", "gitk", "git-lfs"]}
// shell.complete params：已经过了第一个词
{"session": "ph-web-1", "agent": "claude", "text": "go t"}
// shell.complete result
{"cwd": "/home/u/proj", "env": "login",
 "history": [
   {"command": "go test ./...", "match": [0, 1, 2, 3]},
   {"command": "go test ./internal/proto -run TestVectors", "match": [0, 1, 2, 3]}
 ],
 "commands": []}

// shell.forward params
{"job": "sj_2"}
// shell.forward result：输出不长，全文放进文字
{"text": "I ran this in `/home/u/proj`:\n\n```sh\ngo test ./...\n```\n\nExit code 1 after 0.8 s. Output:\n\n```text\nFAIL\n```"}
// shell.forward result：输出长，只放末尾，完整的存成文件
{"text": "I ran this in `/home/u/proj`:\n\n```sh\nnpm test\n```\n\nExit code 1 after 41.2 s. Output (last 200 of 4812 lines; full output in /home/u/.phroura/shell/out/sj_5-20261129T180512Z-5f2c.txt):\n\n```text\nTests: 3 failed, 412 passed\n```",
 "file": "/home/u/.phroura/shell/out/sj_5-20261129T180512Z-5f2c.txt"}
```

**参数**

- `session`、`agent`：同 `chat.ready`。`agent` 是 `proto.Agents` 里的任何一个 kind，否则 `invalid_params`。
- `command`：1–16384 字节，合法 UTF-8；`\r\n`、`\r` 先换成 `\n`；除 `\n`、`\t` 以外不含控制字符（C0、DEL、C1）；去掉首尾空白后不能为空。不合规则返回 `invalid_params`。按原样交给 shell，不转义、不检查内容。
- `text`（`shell.complete`）：0–4096 字节，可以为空，别的规则同 `command`。
- `limit`（`shell.complete`，可选）：1–50，省略为 20，`history`、`commands` 各自的上限。
- `job`：匹配 `^sj_[0-9]+$`。

**目录**

- 同 `chat.files` 的根：窗格里这个 agent 进程的 `/proc/<pid>/cwd`，进程找法同 `chat.ready` 的 `noAgent`。找不到时结果只有 `"reason": "noAgent"`，不建作业。
- `cwd` 是它的干净的绝对路径；读不到、已经不是目录 → `not_found`。`shell.run` 收下时解析一次，作业里不再变。

**运行**

- **环境**：§6.8 的"环境"那一份，和 `git.run` 共用同一份缓存。第一次 `shell.run` 时还没取过就在 worker 里取，不挡通道 B 后面的请求。回落时用 serve 自己的环境，事件的 `env` 写 `serve`。在这份环境上另设 `TERM=dumb`、`PAGER=cat`、`GIT_PAGER=cat`、`GIT_TERMINAL_PROMPT=0`。
- **shell**：这份环境里的 `SHELL` 是绝对路径、文件名是 `bash`、`zsh` 或 `fish`、当前用户能执行时，argv 是 `<SHELL> -c <command>`；否则是 `/bin/sh -c <command>`。不加 `-l`、`-i`，argv 直接交给 exec，不经别的 shell 拼接。`/bin/sh` 也没有时作业以 `failed`、`reason: "start"` 结束。
- **进程**：工作目录是 `cwd`；新会话（setsid），没有控制终端；stdin 是 `/dev/null`；stdout 和 stderr 接到同一根管道。
- **作业**：`shell.run` 校验参数、解析目录后立即返回作业号，命令在 worker 里执行。作业号在一个 serve 里不重复。一个 serve 同时最多 4 个作业（和 `git.run`、`fs.run` 各算各的），再多的返回 `busy`。
- 每个作业最多 10 分钟，到时杀掉，`state` 为 `failed`、`reason: "timeout"`。`shell.cancel` 杀掉作业，事件的 `state` 为 `canceled`；作业号不存在或已经结束 → `not_found`。杀法同 `git.run`（§6.8 的"作业"：整个会话，SIGTERM，2 秒后 SIGKILL，接着扫到会话里没有进程为止、最多 1 秒）。
- shell 退出后不杀会话里剩下的进程（命令自己放到后台的），再等 1 秒就不再读它们的输出，作业照常结束。
- serve 退出（断线）时杀掉正在跑的作业，不发事件；重连后不续。

**历史**

- `shell.run` 收下作业时，把 `{"dir": <键>, "command": <command>, "at": <时间>}` 追加到 `~/.phroura/shell/history.jsonl`（0600；目录 0700，没有就建）。键是 `cwd` 所在 git 工作区的根：从 `cwd` 往上找第一个有 `.git`（目录或文件）的目录，最多 64 层，只 lstat、不运行 git；找不到就是 `cwd` 本身。
- 超过 2400 行时只留最后 2000 行，写临时文件后改名替换。几个 serve（桌面和手机的）同时写时用 `history.jsonl` 上的 flock 互斥。读不出的行跳过。写不进去不影响作业，日志里只记失败、不记内容。

**补全**（`shell.complete`）

- 目录和键同上；`cwd`、`noAgent` 的规则同 `shell.run`。
- `history`：键相同的记录，同一条命令只留最近一次，最近的在前。`text` 为空时就是这个顺序，不带 `match`。不为空时按 `chat.files` 的子序列规则匹配（不分大小写），以 `text` 开头的排在前面，各自按最近的在前；`match` 是匹配上的字符在 `command` 里的位置（按 rune 从 0 数）。
- `commands`：`text` 去掉开头空白后不为空、也不含空白（光标还在第一个词里）时才有内容，否则是空数组。PATH 取上面那份环境的；还没取过时用 serve 自己的，不为补全去取（那要以交互方式跑一次用户的 rc），`env` 照实写 `login` 或 `serve`。只看 PATH 里的绝对路径，列出当前用户能执行的普通文件和指向它的符号链接，名字以第一个词开头（区分大小写），是合法 UTF-8、不含空白和控制字符；去重，按长度、再按字典序。同一个 PATH 的扫描结果缓存 30 秒，同时只扫一次，最多 2 万个名字、1 秒，到了就停。
- 第一个词以后的文件补全不在这里，客户端用 `chat.files`（§6.40）。
- 不运行任何 shell 和补全脚本。

**事件 `shell.job`**

- stdout 和 stderr 按到达的顺序合成一条流，在 UTF-8 字符边界切开，无效的字节换成 U+FFFD。
- `state`：`running`、`done`（shell 自己退出了，不论退出码）、`failed`（超时；或没能启动，`reason: "start"`）、`canceled`。后三种各发一次，之后这个作业号不再出现。
- **头**：流的前 256 KiB 以 `output` 增量推送，有新输出时最多每 200 ms 一次，每次最多 64 KiB，客户端按顺序接起来。结束的事件带上还没推的最后一段 `output`。
- **尾**：超过 256 KiB 以后不再推增量。serve 只留最后 64 KiB，`running` 事件改带 `tail`（这一刻的最后 64 KiB，取代上一个 `tail`）和 `omittedBytes`（头和 `tail` 之间省掉的字节数），最多每秒一次。结束的事件同样带最终的 `tail` 和 `omittedBytes`。客户端显示头、一行省略了多少、`tail`。
- `exit`：shell 的退出码。shell 被信号杀掉时省略，改带 `signal`（`TERM`、`KILL`、`SEGV` 这样不带 `SIG` 的名字）；超时和取消时都省略。
- 结束的事件另带 `bytes`（输出的总字节数）、`elapsedMs`（从开始执行，即取到环境之后，到结束）、`env`（`login` 或 `serve`）。
- 输出来自用户的命令，是不可信文本，也可能带凭据：客户端按 `textsafe.Reading` 清洗后显示，不进活动日志；serve 不把它写进日志。

**转述**（`shell.forward`）

- `job` 要是这个 serve 里已经结束的作业。还在跑 → `busy`；不存在、或已经不在保留之列 → `not_found`。serve 保留最近 8 个结束的作业的命令、目录、结果和输出（头和 `tail`）。
- `text` 是英文的一段 Markdown，客户端原样填进输入框：
  1. `I ran this in <cwd>:`，目录按 Markdown 行内代码写（含反引号时用更长的一串反引号括起来）。
  2. 空一行，命令放在 `sh` 代码块里。
  3. 空一行，一句结果：`Exit code <n> after <秒，一位小数> s.`；被信号杀掉时 `Killed by signal <名字> after <秒> s.`；超时 `Timed out after 600 s.`；取消 `Stopped after <秒> s.`。没能启动的作业不能转述（`not_found`）。
  4. 输出先按 `textsafe.Reading` 清洗（去掉转义序列和不可见字符），再去掉末尾的空白。为空时句子末尾加 ` No output.`，没有代码块。
  5. 清洗后的输出不超过 200 行、也不超过 16 KiB 时，句子末尾加 ` Output:`，空一行，全文放在 `text` 代码块里。
  6. 超过时代码块里只放最后 200 行（还超过 16 KiB 就在 UTF-8 字符边界只留最后 16 KiB），句子末尾写 ` Output (last <n> of <总行数> lines; full output in <文件>):`，清洗后的完整输出写进文件，路径也放进结果的 `file`。运行时省略过（`omittedBytes` 大于 0）的作业，文件里是头、一行 `[… <n> bytes omitted …]`、`tail`，括号里改写 `last <n> lines; the output was too long, its first 256 KiB and last 64 KiB are in <文件>`。
- 代码块的围栏比内容里最长的一串反引号多一个，至少三个。
- 文件：`~/.phroura/shell/out/<job>-<UTC 时刻 YYYYMMDDTHHMMSSZ>-<4 位随机十六进制>.txt`，0600，目录 0700，独占创建；同一个作业再转述一次写一个新文件。7 天后由清理删掉（§6.11）。
- 经 `chat.send` 发送时照常按它的文字规则整理（§6.20）。

**日志。** serve 的日志只记作业的结束状态、退出码、耗时和字节数，不记命令、目录和输出；`shell.complete`、`shell.forward` 不记参数。服务器上的路径一律用 `path` 处理（不变量 1）。新增的方法，不升协议版本。

## 7. CLI 规范

### 7.1 命令

| 命令 | 对应方法 | 需要终端在线 |
|---|---|---|
| `phroura ping` | `ping` | ✓ |
| `phroura preview <端口\|URL> [--title T] [--port-wait S] [--wait S] [--no-reload]` | `preview.open` | ✓ |
| `phroura screenshot [<端口\|URL\|previewId>] [--delay MS] [--out PATH] [--wait S]` | `preview.screenshot` | ✓ |
| `phroura open <路径[:行[:列]]>` | `file.open` | ✓ |
| `phroura diff [<路径>] [--base REV] [--staged] [--commit REV] [--head REV]` | `diff.open` | ✓ |
| `phroura tunnel open <端口> [--local P] [--host H] [--wait S]` | `tunnel.open` | ✓ |
| `phroura tunnel list` | `tunnel.list` | ✓ |
| `phroura tunnel close <id\|端口> [--wait S]` | `tunnel.close` | ✓ |
| `phroura secret request <NAME>... --why "…" [--multiline] [--global] [--ttl S] [--file PATH]` | `secret.request` | ✓ |
| `phroura pick --why "…" [--multiple] [--accept .png,.jpg] [--dest DIR] [--wait S]` | `file.pick` | ✓ |
| `phroura download <路径> [--open]` | `file.download` | ✓ |
| `phroura wait [<requestId>] [--timeout S]` | `request.wait` | ✓ |
| `phroura cancel [<requestId>]` | `request.cancel` | ✓ |
| `phroura copy [<文本>] [--label L] [--wait S]`（不给文本则读 stdin） | `clipboard.write` | ✓ |
| `phroura notify <内容>... [--title T] [--level L]`（多个参数用空格连起来） | `notify` | ✓ |
| `phroura status <state> [--message M]` | `session.status` | ✓ |
| `phroura hook claude\|codex\|pi\|agy` | `session.status` | ✓（不在线也退出码 0） |
| `phroura statusline` | `agent.model`，写 `run/usage/`（§7.5） | ✓（不在线也退出码 0） |
| `phroura statusline agy [--bar]` | `session.status`（§7.5） | ✓（不在线也退出码 0） |
| `phroura context` | `agent.context`（§7.5） | ✓（不在线也退出码 0） |
| `phroura commands` | 写 `run/commands/`，给 `chat.commands` 读（§7.5） | ✗（退出码总是 0） |
| `phroura spawn <kind> [--preset P] [--cwd D] [--name N] [--resume ID] (--prompt T \| --prompt-file F \| -) [--wait S] [--join [--timeout S]]` | `agent.spawn` | ✓ |
| `phroura spawn --batch <文件\|-> [--wait S]` | `agent.spawn` | ✓ |
| `phroura presets` | `agent.presets` | ✓ |
| `phroura browser <agent-browser 的参数>...` | `browser.attach`，再执行 agent-browser（§7.9） | ✓ |
| `phroura handoff --why "…" [--wait S]` | `browser.handoff` | ✓ |
| `phroura join (<id> \| --name N) [--timeout S] [--turn N] [--json]` | 本地执行（§7.7） | ✗ |
| `phroura children [--all] [--json]` | 本地执行（§7.7） | ✗ |
| `phroura close <名字\|id>...` | 本地执行（§7.7、§7.8） | ✗ |
| `phroura delegate <简报>... [--preset P] [--name N] [--writes G] [--check C]... [--cwd D] [--worktree W] [--wait S] [--timeout S] [--no-check] [--json]` | `agent.spawn`（§7.8） | ✓ |
| `phroura send <名字> <简报> [--writes G] [--check C]... [--changes] [--wait S] [--timeout S] [--no-check] [--json]` | `agent.spawn`（§7.8） | ✓ |
| `phroura await [<名字>...] [--timeout S] [--no-check] [--recheck] [--json]` | 本地执行（§7.8） | ✗ |
| `phroura show [<名字>] [--turn N] [--json]` | 本地执行（§7.8） | ✗ |
| `phroura worktree create\|list\|remove\|path ...` | 本地执行（§7.10，ADR-0091） | ✗ |
| `phroura secret run <NAME>... [--scope S] [--no-redact] -- <cmd> [args…]` | 本地执行 | ✗ |
| `phroura secret list` | 本地执行 | ✗ |
| `phroura secret path <NAME> [--scope S]` | 本地执行 | ✗ |
| `phroura secret rm <NAME> [--scope S]` | 本地执行 | ✗ |
| `phroura setup …` | 本地执行（§7.6） | ✗ |
| `phroura version [--json]` | 本地执行 | ✗ |
| `phroura serve --stdio [--tmux-socket PATH]` | 通道 B（终端内部使用） | — |
| `phroura serve --stats` | 统计进程（§6.35，终端内部使用） | — |

- `version --json` 输出 `{"version": "0.1.0", "protocol": 1, "sha256": "<十六进制>"}`。`sha256` 是正在运行的可执行文件（`/proc/self/exe`）的哈希，终端部署时用它判断服务器上的 helper 是不是内嵌的那份（§3）；读不了时为空字符串。
- 需要用户操作的命令，CLI 默认传 `wait: 60`，`--wait S` 可以覆盖。`preview` 也默认传 60：目标是否需要确认取决于终端的设置（§5.3），CLI 无从得知；不需要确认时终端忽略 `wait`。`screenshot`、`tunnel open`、`tunnel close` 同理。`notify`、`tunnel list` 的方法没有 `wait` 参数，CLI 也没有 `--wait`：默认是 `auto`，用户在设置里改成 `confirm` 时终端立即返回待处理结果，CLI 打印 `pending <requestId> — run: phroura wait <requestId>`、退出码 5，agent 再用 `phroura wait` 等用户。
- `copy` 例外：默认传 `wait: 0`，不等用户。把文本放上卡片就是它要做的事，所以待处理结果算成功：stdout 输出 `offered <N> characters on a copy card (rq_7); the user copies them with a click`，退出码 0（`--json` 时照常输出待处理结果，退出码同样是 0）。agent 告诉用户去点卡片即可；要知道用户点没点，再运行 `phroura wait rq_7`。`wait` 为 0 时不打印 §7.2 收到 `request.pending` 时的那行 stderr：命令不会等，也就不会被超时杀掉。给了 `--wait S` 且用户在时限内点了"复制"，输出 `copied <N> characters to the clipboard`；点了"忽略"按 `denied` 报错。
- `screenshot` 的目标：形如 `pv_<数字>` 的是 `previewId`，其余按 `preview` 的目标规范成 URL；`--out` 的相对路径按工作目录解析。
- `tunnel close` 的参数：形如 `tn_<数字>` 的是 `id`，1–65535 的数字是 `remotePort`。
- `pick --accept` 用逗号分隔，没写点的补上点（`png,jpg` 等于 `.png,.jpg`）；`--dest` 的相对路径按工作目录解析。
- `copy` 不给文本时读 stdin 直到 EOF，原样发送，不去掉末尾的换行；超过 256 KiB 就不发，报参数错误。
- 所有在线命令都支持 `--json`：stdout 原样输出 JSON-RPC 的 `result`。`browser` 例外：它的参数全部交给 agent-browser（agent-browser 自己有 `--json`），输出也是 agent-browser 的（§7.9）。
- `handoff` 成功时输出 `the user handed the tab back; continue with phroura browser`。`wait` 取回 `browser.navigate` 的结果时输出 `allowed <host> for this session's browser tabs; open it again`。

### 7.2 输出

- **stdout**：成功时输出简短的英文结果，方便 agent 阅读；`--json` 时输出原始 JSON。
- **stderr**：错误输出为 `phroura: <reason>: <message>`。
- **收到 `request.pending` 时**，立即向 stderr 写一行并 flush：
  ```
  phroura: waiting for user (rq_7). If this command is killed by a timeout, run: phroura wait rq_7
  ```
- **待处理结果**（`{"pending":true}`）：stdout 输出 `pending rq_7 — run: phroura wait rq_7`，退出码 5。
- **连的是手机代接时**（§5.1），收到 `request.pending` 的那一行在 `waiting for user` 后面加 ` on the phone`；在桌面上等时收到 `request.offered`（§5.4），再写一行 `phroura: the card is on the phone too (rq_7)`。委派的同类行（§7.8）同样在括号后加 ` on the phone`。
- **连的是无人代接时**（§5.1、§5.9），发出请求之前先向 stderr 写一行 `phroura: no Phroura device is online; only presets that start without a card can run`。要确认的一批按 `policy_denied` 输出（`data.cause` 为 `unattended`），退出码同 `policy_denied`。

示例：

```console
$ phroura preview 5173 --port-wait 30
opened http://localhost:5173/ in phroura (pv_3); tunnel remote:5173 -> local:5173

$ phroura screenshot
saved /home/u/.phroura/shots/20261031-203000-pv_3.png (2560x1600 @2x)

$ phroura tunnel open 8000
tunnel tn_2: local 8000 -> remote localhost:8000

$ phroura tunnel list
tn_2  local 8000 -> localhost:8000  agent ph-web-1  2 connections
tn_3  local 15432 -> 10.0.3.12:5432  user  0 connections

$ phroura tunnel close 8000
closed tn_2

$ phroura pick --why "需要设计稿" --accept .png
uploaded /home/u/.phroura/uploads/20261031/design.png (482133 bytes)

$ phroura copy "postgres://…" --label "数据库连接串"
offered 13 characters on a copy card (rq_8); the user copies them with a click

$ phroura notify "测试全部通过" --level success
notified (system)

$ phroura browser open http://localhost:5173/login
（之后是 agent-browser 自己的输出）

$ phroura handoff --why "请登录后交还，我接着填表"
phroura: waiting for user (rq_9). If this command is killed by a timeout, run: phroura wait rq_9
the user handed the tab back; continue with phroura browser

$ phroura secret request OPENAI_API_KEY --why "跑 embedding 测试"
phroura: waiting for user (rq_7). If this command is killed by a timeout, run: phroura wait rq_7
provided OPENAI_API_KEY (scope ph-web-1, expires 2026-11-01T20:30:00Z)
use: phroura secret run OPENAI_API_KEY -- <command>

$ phroura secret run OPENAI_API_KEY -- npm test

$ phroura secret request S3_USER S3_ACCESS_KEY S3_SECRET_KEY --why "部署脚本从这个文件读对象存储的凭据" --file .deploy/s3.env
phroura: waiting for user (rq_8). If this command is killed by a timeout, run: phroura wait rq_8
kept S3_USER (file /home/u/proj/.deploy/s3.env)
provided S3_ACCESS_KEY (file /home/u/proj/.deploy/s3.env)
provided S3_SECRET_KEY (file /home/u/proj/.deploy/s3.env)
use: values are in /home/u/proj/.deploy/s3.env (mode 600); do not cat, echo, or print the file
```

`--file` 的相对路径按 CLI 的工作目录解析成绝对路径再发出（ADR-0132）；取不到工作目录时，相对路径是用法错误。

### 7.3 退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 一般错误 |
| 2 | 用法错误或参数错误 |
| 3 | 终端未连接、认证失败、协议不兼容 |
| 4 | 用户拒绝或取消，或设置中已禁用；`join` 时子 agent 被用户打断或关掉 |
| 5 | 仍在等待用户（pending）或请求已过期；`join` 超时时子 agent 还在跑 |
| 6 | 目标不存在（文件、端口、secret、请求、子 agent） |

委派的命令（`delegate`、`send`、`await`、`show`）只用 0 到 5，含义不同，见 §7.8。

### 7.4 `secret run`

1. **选择 scope**：
   1. 有 `--scope` 时只用它；
   2. 否则用当前 tmux 会话（`tmux display -p -t $TMUX_PANE '#S'`，清洗规则见 §2），找不到再用 `global`；
   3. tmux 查询失败（例如在沙箱里）时，扫描所有 scope：恰好一个匹配 → 使用；多个匹配 → `ambiguous`，退出码 2，提示加 `--scope`。
2. **过期**：已过期的值视为不存在，并顺手删除。
3. **不存在**：退出码 6，提示 `phroura secret request <NAME> --why "…"`。
4. **注入**：值作为环境变量注入子进程，转发信号，退出码透传子进程的。
5. **脱敏**：stdout 或 stderr 不是 TTY 时默认开启（agent 的 Bash 工具就属于这种情况）。子进程输出经管道过滤，把长度不少于 6 的值替换为 `[REDACTED:<NAME>]`。`--no-redact` 关闭。脱敏挡不住编码、截断、拆分后的值，它只是减少意外泄露。

### 7.5 `hook`、`statusline`、`context` 和 `commands`

- `phroura hook claude`：从 stdin 读取 Claude Code 的 hook JSON，按 `hook_event_name` 映射到 `session.status`（附录 B）。
- `phroura hook codex`：有命令行参数时是 Codex 的 `notify`，事件 JSON 是**最后一个参数**；没有参数时是 `hooks.json` 里的命令 hook，从 stdin 读 hook JSON（附录 B）。
- `phroura hook pi`：Phroura 的 pi 扩展把信封 JSON（附录 B）作为**最后一个命令行参数**传入，不经 stdin：pi 退出时扩展来不及等管道写完。
- `phroura hook agy`：从 stdin 读载荷，事件名只取 `hookEventName`（agy 1.5.4 起提供），缺少就不发；只映射 `PreInvocation`、`Stop`（§5.5）。读 `conversationId`、`transcriptPath`、`cwd` 填 `agent.sessionId`、`agent.transcriptPath`、`agent.cwd`，kind 为 `agy`，`Stop` 另读 `fullyIdle` 和 `terminationReason`（只拿来和 §5.5 那几个值比较，不记下、不转发原值，不是字符串的当作没有）；记录路径不合 §5.2 就不带。cwd 只用载荷的，不用 hook 进程自己的工作目录（它是 `config/`）。不读 `lastUserInput`、`error` 和其余字段，不写进日志。`terminationReason` 说这一轮不以回复结束的 `Stop` 按 §5.5 给 `end`、不带 `message`，其中 `USER_CANCELED` 不读记录，出错的几种照下面读、只用来认 `parked`；其余的 `Stop` 从 `transcriptPath` 末尾的 1 MiB 读这一轮的回复填 `message`（§5.5）：从最后一行往前找，碰到的第一条 `PLANNER_RESPONSE` 说了算，`content` 是非空字符串、没有 `tool_calls` 就是回复，否则没有；在它之前先碰到 `USER_INPUT` 或 `SYSTEM_MESSAGE` 也是没有。后台任务结束、子 agent 回信时，agy 以 `SYSTEM_MESSAGE` 开启新的一轮（它也插在回合中间，那时这一轮的回复在它后面），越过它找到的是上一轮的回复。工具结果、`ERROR_MESSAGE` 和认不出的行跳过（只记下各自的 `step_index` 和 `status`）。那条 `PLANNER_RESPONSE` 没有回复、调用了 `swarm_wait`，它这一批调用的结果（`step_index` 为它的加 1 起，每个调用一个）都已写下、`swarm_wait` 那个的 `status` 是 `DONE` 时，这一轮停在 `swarm_wait` 上，给 `end: "parked"`（同 §6.13 认 swarm 成员待命的规则；`swarm_wait` 一调用就结束这一轮，ADR-0127）。只看记录，不看 `terminationReason`：agy 1.5.18 这样结束时报 `TERMINAL_CUSTOM_HOOK`（swarm 经它自己的 hook 停下这一轮，2026-11-27 实测，ADR-0128），所以出错的几种也认，认出时 `parked` 取代 `error`；只有 `USER_CANCELED` 照上面给 `interrupted`、不读记录。agy 先写下最后一步再跑 `Stop` hook，也不接受正文和调用都为空的回包（记一条 `ERROR_MESSAGE` 让模型重来，1.5.17 实测），所以正常结束的一轮，最后一条 `PLANNER_RESPONSE` 就是回复。它和下面找 presence 锁同时进行，共用那一步的 100 ms，读不完、读不到就不带 `message`，回合结束照常报。解析后、发送前沿父进程链找最近的 agy 进程（命令包花括号，直接父进程可能是 `sh`），读 `/proc/<pid>/fd` 中的 presence 锁；它没有锁就接着往上找下一个 agy 进程，到 tmux 或链头为止。找到的锁会话和载荷的 `conversationId` 不同就丢掉，避免子 agent、或者别的 agy 里面起的 agy 改窗格里那个会话的状态。链上没有持锁的 agy（新会话最早的事件可能早于锁）或读不到（没有 `/proc`、权限不够、超时、一个进程有两把不同的锁）照常发。这一步也受 hook 总时限约束。
- **别的 agent 当命令跑起来的 agent**：hook 进程沿父进程链往上找到的第一个 agent（§5.2 的 `origin.agent`）是报告者。接着往上找，同 §5.2 到 tmux 或链头为止、一共最多 32 个进程，还碰到别的种类的 agent，就说明报告者是那个 agent 当命令跑起来的（pi、Claude 在 shell 工具里跑 `agy -p`、`claude -p`）：它的 hook 说的是它自己的那段对话，而窗格的 agent 是离窗格最近的外层那个（§6.5）。这时 hook 什么都不做：不落盘、不记委派、不连接终端，否则会话的图标和 Chat 会在它跑的时候换成它的。同种的嵌套由各 kind 自己的规则判断（agy 跑命令的进程也叫 `agy`，见上一条的 presence 锁）。读不到 `/proc` 时照常发。
- **落盘**（ADR-0069）：kind 声明了 `HookState`（Codex、pi）时，映射出 state 之后、连接终端之前，把状态写进 `~/.phroura/run/hookstate/<pid>.json`，和终端在不在线无关。`<pid>` 是 hello 的 `origin.agent` 的 pid；`origin.agent` 没有、kind 和这次 hook 的不同、或者它同时服务几个窗格（§5.2，Codex 的 app-server）时不写。内容是一行 JSON，不超过 4 KiB：

  ```jsonc
  {"kind": "codex", "pid": 4712, "procStart": "123456", "state": "waiting", "waiting": "permission",
   "sessionId": "0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b",
   "transcriptPath": "/home/u/.codex/sessions/2026/11/17/rollout-2026-11-17T09-00-00-0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b.jsonl",
   "at": "2026-11-17T09:00:00Z"}
  ```

  `procStart` 是 `/proc/<pid>/stat` 的第 22 个字段，读不到就不写。`state` 只有 `running`、`waiting`、`idle`；`ended` 删掉 `pid`、`procStart` 都对得上的那份文件。`waiting` 只在 `state` 为 `waiting`、而且认得出时给：Codex 的 `PermissionRequest` 是 `permission`，`request_user_input` 的 `PreToolUse` 和 pi 的 `ui_prompt_start` 是 `question`。`sessionId` 过 `ValidAgentSessionID`，`transcriptPath` 合这个 agent 的记录布局（§5.2），不合的当作没给。`at` 是现在，RFC 3339，UTC，精确到秒。`message`、`turnEnd`、`background`、`model` 不写。

  这次带 `transcriptPath` 时整份替换。不带时：已有的文件 `pid`、`procStart` 对得上，就只改 `state`、`waiting`、`at`，但这次带的 `sessionId` 和文件里的不同时不写（Codex 生成标题的线程发的 notify，终端也忽略它，§5.5）；没有对得上的文件时照写，`sessionId` 有就带上。

  写法同 `statusline` 的去重缓存：同目录临时文件再 rename，文件 0600；目录不存在时建成 0700，属主和权限不对、或是符号链接时不读不写。读旧文件、比较、rename 这一段持有 `hookstate/` 目录上的排他 `flock`，同一 agent 的几个 hook 并发时不会拿旧的身份或状态盖掉新的；文件系统不支持给目录加锁时不加锁照写。写失败只在 `hook.log` 记一行定长消息，超时的那一行等上报之后再记。这一步也受 hook 的 1 秒总时限约束，自己最多 100 ms（等锁也算在内）；先写文件再连接终端，终端收到这条状态之后读到的快照就不会比它旧。100 ms 没写完照样连接终端（丢一次通知比快照落后一轮更糟），没写完的不再 rename。
- 命令行参数形式的输入最多 128 KiB。这是 helper 自己的上限，留在系统对单个参数的上限（131071 字节）以内，超过就什么都不发。stdin 和 argv 的上限是两个常量，不要合并。
- **硬性要求**：总耗时不超过 1 秒；**无论成功失败都以退出码 0 退出**；**stdout 不输出任何内容**（Claude Code 会把部分 hook 的 stdout 加入对话上下文）；错误只写 `~/.phroura/logs/hook.log`。
- stdin 最多读 1 MiB、最多等 300 毫秒（Claude Code 不一定关闭 stdin；`Stop` 带最终回复，可能很长），读不完整或解析失败就什么都不发。连接、hello 和 `session.status` 共用剩下的时间。hello 的 `origin.via` 为 `"hook"`。
- 终端不在线（socket 不存在、连不上）是常态，不记日志；其他失败在 `hook.log` 写一行定长消息加错误码，不写 hook 输入的任何内容、token 和 `message`。`hook.log` 超过 1 MiB 时改名为 `hook.log.1` 再写，打开方式同 `serve.log`（§6.11）。
- `message` 截到 200 字符。映射不出 state 的事件什么都不发。

**`phroura statusline`（Claude）**（ADR-0037）：经 setup 包装后，由 Claude Code 的 `statusLine` 命令调用（§7.6 的状态栏目标），在管道里把状态栏的输入原样交给后面的原命令，顺便把模型设置报给终端、把额度用量记在服务器上（ADR-0043）。和 hook 一样不写进给 agent 的说明。

- **透传**：stdin 边读边原样写到 stdout，不改、不丢、不加任何字节，读到 EOF 后关闭 stdout。不限字节数，只把前 64 KiB 留作解析。stdout 写失败（下游先退出了）时继续读完 stdin 并丢弃。透传不设时限：它就是用户的状态栏管道。
- **硬性要求**：无论成功失败都以退出码 0 退出（包装里的 `|| cat` 只为 helper 不存在或不能执行而设）；stderr 不输出任何内容；错误只写 `logs/hook.log`，规则同 hook。关闭 stdout 之后的部分（写用量、连接、hello、`agent.model`）共用 2 秒，超时放弃：连接、hello 和每次调用各要一个往返，往返 200 毫秒的链路上 500 毫秒次次超时，去重缓存写不进去，每次刷新都重连重报；有新东西要报才连接，这个时限只在这样慢的链路上用得到。
- **解析**：留下的内容不是一个完整的 JSON 对象就什么都不报。取 `session_id`（`proto.ValidAgentSessionID`）、`transcript_path`（绝对路径）、`model.id`、`model.display_name`（作为 `name`）、`effort.level`（作为 `effort`）、`context_window.context_window_size`（作为 `window`，ADR-0038）、`fast_mode`（布尔值，`true` 作为 `speed: "fast"`，`false` 作为 `standard`，ADR-0103）。字段各自独立，不合格的当作没给，格式和 Claude 的级别同 §6.13"模型设置的格式"、"Claude 的模型设置来源"。`session_id` 或 `transcript_path` 不合格、或者模型设置一个字段都没有，就不报。`kind` 固定为 `claude`。
- **去重**：`~/.phroura/run/statusline/<session_id>` 记着上次成功报出的值，一行 JSON：`{"conn": "<token 文件的 inode>-<mtime 的纳秒数>", "pid": <agent 进程号>, "transcriptPath": "…", "model": {…}}`。`conn`、`pid`、`transcriptPath`、`model` 都和这次相同就不连接终端。token 文件每次连接重新生成，终端重连后因此会再报一次。`pid` 是从父进程往上找到的 agent 进程，同 §5.2 的 `origin.agent.pid`，找不到时为 0：终端按 tmux 会话记这些值，会话没了、agent 结束时就丢掉，同一段对话换了进程（在另一个 tmux 会话里恢复，或退出后在原处重开）时要再报一次，哪怕其他都没变。token 文件不存在（终端不在线）时不连接、不写。只在 `agent.model` 成功返回后写，同目录临时文件再 rename，文件 0600；目录不存在时建成 0700，属主和权限不对、或是符号链接时不读不写。不记 token 的内容或由它算出的任何值（不变量 3）：`transcriptPath` 或模型设置的哪个字段含有 token（不分大小写）时照样报告（终端会清掉），但不写缓存。
- **补报上下文**：终端只在内存里记 `agent.context`，插件的模块又只在会话开始、回合结束、命令和改设置之后报（ADR-0038），终端重启或重连时空闲着的对话要到下一个回合才有压缩点。所以每次运行还看 `phroura context` 的去重缓存 `~/.phroura/run/context/<session_id>`：记录合格、`pid` 和这次相同、`conn` 和这次不同（上次是对别的连接报的），并且这次没给 `context_window_size` 或者它等于记录的 `window` 时，在同一个连接上把记录里的 `context` 作为 `agent.context` 再报一次（`agent.kind` 为 `claude`，`sessionId` 取这次的 `session_id`），排在 `agent.model` 之后；模型设置命中去重时只报这一项，`agent.model` 失败时不报，终端的 hello 不含 `agent.context` 时不报。成功后把那个缓存改写成这次的 `conn`，`pid` 和 `context` 不变，写法同 `context` 的去重。`pid` 不同是对话换了进程，交给新进程的模块在 `session.start` 报；窗口不同是换了模型，记录里的压缩设置已经过时。缓存目录不存在时不建（没装插件），`session_id` 含有 token 时不读。补报和 `agent.model` 共用那 2 秒。
- **用量**（ADR-0043）：另取 `rate_limits.five_hour`（`window` 为 300）和 `rate_limits.seven_day`（`window` 为 10080），各取 `used_percentage` 作为 `used`、`resets_at`（Unix 秒）作为 `resetsAt`，格式和换算同 §6.19 的结果；不合格的窗口不要，`rate_limits` 别的键不看。`home` 是 `transcript_path` 推出的配置目录（§6.7 的 `TranscriptRoot`），推不出就不写。至少有一个窗口时写 `~/.phroura/run/usage/claude-<摘要>`，摘要是 `home` 的 UTF-8 字节的 SHA-256 的前 16 个小写十六进制字符；内容是一行 JSON `{"home": "…", "at": "<现在，RFC 3339，UTC，精确到秒>", "limits": [...]}`。已有合格的文件时先按窗口合并（ADR-0095）：同一配置目录的每个 Claude Code 进程报的都是它自己最近一次响应里的数，每次重画状态栏都报，闲着的进程可能是几小时前的。输入的 `session_id` 是合格的会话 ID（§6.7）时，`~/.phroura/run/usage/claude-session-<session_id>` 记着这个会话上次报的每个窗口：一行 JSON `{"limits": [...]}`，格式同上，1–4 项按 `window` 从小到大，不合格就当没记过。这次的某个窗口和它记的完全相同时是重画，不改文件里的这一项。其余的窗口（变了，或者没记过）：文件里没有这个 `window` 就加上；有的话，`resetsAt` 晚出半个窗口以上的是新窗口、用它，早出半个窗口以上的不要，相差不到半个窗口的是同一窗口，`used` 大的用它，会话记过、这次的 `used` 比文件里的小 1 以上时也用它（重置券刷新了窗口或还回了一部分），其余的不要。这次没有的窗口保留文件里的。合并后 `limits` 和文件里的相同时，只有这次报的每个窗口都和合并结果相同、`at` 离现在又有 60 秒以上时才写：状态栏几秒刷新一次，不能每次都写，60 秒重写一次让 `at` 说明这个数还有人确认过，报着别的数的进程不算确认。会话 ID 合格时，最后把这次的窗口并进它的记录（同一 `window` 的换掉），和原来不同或原来没有就写回。和终端在不在线无关，不连接终端，先于报告模型设置去做。写法、权限和属主的规则同上面的去重缓存。一个窗口都没有时不写，已有的文件也不删。

**`phroura statusline agy [--bar]`**（ADR-0061、0090）：由 agy 可选的 `statusLine` 命令调用，状态变化时调用，最密 300 ms 一次；报状态和模型的上下文窗口，记下额度用量，不报其余的模型设置。

- **输出**：默认先把 stdin 原样写到 stdout，沿用 Claude 的透传和前 64 KiB 解析上限；`--bar` 时不透传，改为打印一行 `<模式> · <模型> · <强度>`，和 agy 内置的底栏同样的写法（§6.16 读当前值靠它），只为这一行另取 `cycle_mode`、`model.display_name`、`model.effort`。`cycle_mode` 缺了（默认模式）省掉模式一段；`display_name` 末尾和强度相同的括号去掉。没有 `effort` 的型号（单档的，如 `GPT-OSS 120B (Medium)`）省掉强度一段，名字原样（ADR-0090 第 2 条，S33）。`display_name` 是 `Orchestrator` 或以 `Orchestrator (` 开头时是协调者：它不说实际的 Planner，改读进程环境 `HOME` 下的 `.gemini/antigravity-cli/settings.json`（规则同 §6.16 第 3 步）的 `orchestrator.planner`，没有时取缺省的 `Gemini 4 Neon (XHigh)`，拆成名字和括号里的档位，打印 `<模式> · Orchestrator · <Planner 名字> · <档位小写>`；拆不出档位省掉最后一段。`display_name` 为空、或者任何一个取到的值含换行时打印空行。原来没有状态栏时，整条底栏换成这一行，内置提示语不再有。
- **解析和上报**：报告阶段只取 `conversation_id`、`agent_state`、`tool_confirmation_pending`、`context_window.context_window_size` 和 `quota`。状态按 §5.5 的表映射并报 `session.status`，状态不认识就不报这一项。`context_window_size` 是 1–100000000 的整数时作为窗口（ADR-0090 第 4 条），报 `agent.model`，`model` 里只有 `window`：agy 记录和底栏里的型号名和状态栏的 `model.id` 不是一套写法，不从这里报，终端按字段合并（§5.5）；终端的 hello 不含 `agent.model` 时不报。两项的 `agent.kind` 都是 `agy`，`sessionId` 取 id，`transcriptPath` 由进程环境的 `$HOME/.gemini` 和 id 按 §5.2 拼出并校验，不读输入的 `transcript_path`（它写错了目录和文件名）；id 为空或不合法时什么都不报，也不记用量。除这些和 `--bar` 输出所需的三项（协调者时另读 `settings.json` 的 `orchestrator.planner`）之外，账号邮箱、套餐及其余输入字段一律不读、不记、不上报。
- **去重**：`~/.phroura/run/statusline/agy-<conversation_id>` 记连接的身份、agent 进程号和上次成功报的状态和窗口（`{"conn": …, "pid": …, "state": …, "window": …}`）。这次没认出状态或没给窗口时，那一项沿用记着的。四者都相同就不连接终端；否则连接，报变了的那一项（连接身份或 `pid` 变了时，认得出的两项都报，没报的那一项不沿用前一个连接记着的），先状态后窗口。写进去的是这个连接已经收下的。哪一项报失败（包括超时：终端可能已经收下、只是回复没到；两次上报只用到 2 秒预算的最后 50 毫秒之前，留给写缓存），那一项就从记录里清掉，下次不管是什么都重报：状态失败时只清状态、别的不写；状态成功、窗口失败时写进新的状态，窗口清掉。写的时候重读一次缓存，只改这次动过的项：同一对话的另一次刷新可能已经写过；缓存里是别的连接或进程的记录时换成这一个的。终端的 `hello` 结果里没有 `session.status` 或 `agent.model` 时，那一项不报，但照样记进去，算作对这个连接报过：否则每次刷新都要白连一次。连接身份、`pid`、重连后重报、原子写入、权限属主、符号链接、token 文件不存在和不缓存 token 的约束，同 Claude 的去重缓存；缓存不含输入的其他字段。
- **用量**（ADR-0090 第 4 条）：`quota` 里只看 `gemini-5h`（`window` 为 300）和 `gemini-weekly`（`window` 为 10080），别的键（第三方型号的 `3p-5h`、`3p-weekly`）不看。各取 `remaining_fraction`（0–1 的数）算 `used` = (1 − `remaining_fraction`) × 100，四舍五入到 6 位小数（否则 0.34 算出 65.99999999999999，合并时会被当成比 67 少了不止一个点），`reset_time`（RFC 3339）换成 UTC、精确到秒作为 `resetsAt`；不合格的窗口不要，`reset_in_seconds` 不看。`home` 是进程环境的 `$HOME/.gemini`，不合 §6.19 `home` 的格式就不写。至少有一个窗口时写 `~/.phroura/run/usage/agy-<摘要>`，摘要的算法、内容、按窗口合并、`agy-session-<conversation_id>` 记着这个会话上次报的窗口、60 秒确认一次、写法和权限，都同上面 Claude 的“用量”。和终端在不在线无关，先于连接终端去做，和上报共用那 2 秒。
- **硬性要求**：退出码始终为 0，stderr 不输出，错误只写 `logs/hook.log` 的定长消息。输出结束后的报告阶段共用 2 秒（时限的理由同 Claude 的状态栏），超时放弃；超时不继续重试。shell 单独命令结尾的 `|| :` 保证 helper 不存在时也以 0 退出，避免 agy 连续失败 30 次后停用状态栏。

**`phroura context`**（ADR-0038）：由 Phroura 插件的模块（§7.6 的插件目标）经 `$.process.run` 调用，stdin 是模块写的一个 JSON 对象，就是 `agent.context` 的 params。和 hook 一样不写进给 agent 的说明。

- **硬性要求**：无论成功失败都以退出码 0 退出；stdout、stderr 都不输出任何内容；错误只写 `logs/hook.log`，规则同 hook。stdin 最多读 64 KiB、最多等 300 毫秒，读不完整或不是一个 JSON 对象就什么都不报。连接、hello 和 `agent.context` 共用 500 毫秒，超时放弃。
- **解析**：按 `agent.context` 的规则校验，不合格就不报，不改写、不补字段。
- **去重**：`~/.phroura/run/context/<sessionId>` 记着上次成功报出的值，一行 JSON：`{"conn": "<token 文件的 inode>-<mtime 的纳秒数>", "pid": <agent 进程号>, "context": {…}}`。`conn`、`pid` 和 `context` 都和这次相同就不连接终端，`pid` 同 `statusline` 的去重。什么时候写、文件和目录的权限、终端不在线时不连接也不写，都同 `statusline` 的去重；`sessionId` 含有 token（不分大小写）时照样报告，但不写缓存。模块每个回合都调用它，这一层让窗口和刻度没变的调用不连接终端（带了 `categories` 之后 `Messages` 每个回合都变，多数回合会报一次，一个回合一次连接）；终端重连后，token 文件变了，下一个回合会再报一次，在那之前 `statusline` 下一次运行就从这个缓存补报（见它的"补报上下文"）。

**`phroura commands`**（ADR-0131）：由 Phroura 插件的模块（§7.6 的插件目标）经 `$.process.run` 调用，stdin 是模块写的一个 JSON 对象。它不连终端，只把清单写给 serve 读（§6.39）。和 hook 一样不写进给 agent 的说明。

```jsonc
// stdin
{"sessionId": "8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b", "commands": [
  {"name": "compact", "description": "…", "source": "builtin", "hint": "<instructions>", "immediate": false},
  {"name": "rename", "description": "…", "source": "builtin", "hint": "[name]", "immediate": true},
  {"name": "s44probe:plugskill", "description": "S44 plugin skill", "source": "plugin", "plugin": "s44probe"}
]}
```

- **硬性要求**：同 `phroura context`：
  - 无论成功失败都以退出码 0 退出；stdout、stderr 都不输出任何内容；错误只写 `logs/hook.log`。
  - stdin 最多读 2 MiB、最多等 300 毫秒，读不完整或者不是一个 JSON 对象就什么都不写。
- **校验**：
  - `sessionId` 要过 `proto.ValidAgentSessionID`，否则不写。`commands` 是最多 2048 项的数组。
  - 每项：`source` 是 `builtin`、`plugin`、`user`、`mcp` 之一。`name` 按 §6.39 的规则校验，`mcp` 的先按 §6.39 换成 `mcp__<server>__<prompt>`。`description`、`hint` 按 §6.39 整理成一行，分别截到 1 KiB、200 字节。`plugin` 最多 128 字节。`immediate` 是布尔。
  - 不合格的项跳过，不改写别的字段。同名的只留第一项。
- **写**：
  - 从父进程往上找到 agent 进程（同 `statusline` 去重的 `pid`），找不到就不写；再读它 `/proc/<pid>/stat` 的 starttime。
  - 写 `~/.phroura/run/commands/<sessionId>`，一行 JSON：`{"pid": …, "procStart": …, "at": "<RFC 3339，UTC，精确到秒>", "commands": [...]}`。`pid`、`procStart` 和 `commands` 都和文件里的相同就不写，所以 `at` 是清单上次变的时刻。
  - 同目录临时文件再 rename，文件 0600。目录不存在时建成 0700；属主和权限不对、或者是符号链接时，不读也不写。
  - `sessionId` 含有 token（不分大小写）时不写。
  - 7 天没改的由 serve 删掉（§6.11）。

### 7.6 `setup`

```sh
phroura setup [--check | --dry-run | --remove] [--json] [--agent KIND]... [--agent-dir KIND=DIR]... [--claude-dir DIR]... [--codex-dir DIR] [--no-hooks] [--no-docs] [--statusline] [--plugin] [--keys] [--otel] [--tmux] [--path] [--no-agents] [--expect PATH=DIGEST]...
```

本地安装 agent 的 hook 和说明，可选写入推荐的 tmux 配置和 PATH 的标记块，也能把它们撤销；不连接终端，沙箱配置只写 Codex 的规则文件（ADR-0011）。目录参数支持 `--flag=value`，相对路径以当前目录为基准，不展开 `~`。`--agent-dir KIND=DIR` 可重复，在第一个 `=` 处切开；KIND 必须是支持 setup 的 agent（目前为 `claude`、`codex`、`pi`、`agy`、`opencode`），否则是用法错误。`--claude-dir DIR` 等同 `--agent-dir claude=DIR`，`--codex-dir DIR` 等同 `--agent-dir codex=DIR`，旧写法永久保留，新旧写法可以混用、合并计数。同一 agent 的重复路径只处理一次；Claude 最多 32 个目录（`MaxSessionRoots`），Codex、pi、agy 和 OpenCode 各最多一个（超出时经 `--codex-dir` 报 `--codex-dir may only be given once`，其余报 `<kind> takes at most N directories`）。空目录参数、位置参数、未知参数和 `--check`、`--dry-run`、`--remove` 中任意两个同用是用法错误；用法错误的消息不回显参数值。

`--agent KIND` 可重复，只处理这些 agent（KIND 规则同 `--agent-dir`）；不给时处理全部支持 setup 的 agent。给了 `--agent` 时，为没选中的 agent 传目录是用法错误。`--tmux` 增加 tmux 目标，`--path` 增加 PATH 目标；`--no-agents` 排除所有 agent 目标（包括 directory），必须带 `--tmux` 或 `--path`，且不能与 `--agent`、`--agent-dir`、`--claude-dir`、`--codex-dir`、`--no-hooks`、`--no-docs` 同用，否则退出 `2`。

`--statusline` 为选中的 Claude、agy 配置目录增加状态栏目标（ADR-0037、0061），不给时不处理也不报告。没有选中支持状态栏目标的 agent（给了 `--agent` 而既没有 `claude` 也没有 `agy`）或带 `--no-agents` 时是用法错误。写入或撤销时必须同时带 `--no-hooks`：可选状态栏独立检查、预览和操作，一个命令只处理该 agent 的这一类配置目标，也避免 Claude 同一路径的多个目标共用 `--expect`；两种 agent 都遵守，不满足退出 `2`。`--check`、`--dry-run` 没有这个限制，同一路径的目标按 `kind` 区分。

`--plugin` 为选中的每个 Claude 配置目录增加插件目标（ADR-0038），不给时不处理也不报告。没选中 Claude 或带 `--no-agents` 时是用法错误；写入或撤销时必须同时带 `--no-hooks`，也不能和 `--statusline` 同用：hook、状态栏、插件是同一个 `settings.json` 的三个目标，`--expect` 按路径对应。`--check`、`--dry-run` 没有这个限制。

`--keys` 为选中的 Claude、Codex 配置目录增加提交和弦目标（kind `keys`，ADR-0098），不给时不处理也不报告。没有选中 Claude 或 Codex、或带 `--no-agents` 时是用法错误；写入或撤销时必须同时带 `--no-hooks`，也不能和 `--statusline`、`--plugin` 同用：Codex 的和弦和 notify 在同一个 `config.toml` 里，`--expect` 按路径对应，一次只能处理其中一个。`--check`、`--dry-run` 没有这个限制。终端检查时总是带上它，在 agent 页把它和 hook 一起作为默认的设置项显示（不是可选项）；启用时 hook 和和弦分两次执行，执行和弦时带 `--no-hooks --no-docs --keys`。

`--otel` 为选中的 Claude、Codex 配置目录增加 OTel 目标（kind `otel`，ADR-0101），不给时不处理也不报告。没有选中 Claude 或 Codex、或带 `--no-agents` 时是用法错误；写入或撤销时必须同时带 `--no-hooks`，也不能和 `--statusline`、`--plugin`、`--keys` 同用：理由同 `--keys`，Claude 的在 hook、状态栏、插件的那个 `settings.json` 里，Codex 的在 notify、和弦的那个 `config.toml` 里。`--check`、`--dry-run` 没有这个限制。终端检查时总是带上它，在 agent 页作为可选项显示（DESIGN §11.4），执行时带 `--no-hooks --no-docs --otel`。

`--remove` 撤销所选目标里 Phroura 写的内容（见下面的"撤销"），不写入新内容。

`--expect PATH=DIGEST` 可重复，在最后一个 `=` 处切开，PATH 是报告里某个文件目标的 `path`，DIGEST 是这个目标在 check 报告里、本次要执行的方向（写入为 `add`，撤销为 `remove`）的变更摘要（见下面的"变更"）。执行写入或撤销时，给了 `--expect` 的目标先重新算出变更，摘要不同就不动这个目标，状态 `conflict`，message `changed since check`；没有对应目标的 `--expect` 忽略。与 `--check`、`--dry-run` 同用是用法错误。

终端经一次性 exec 调用 agent 目标时，总是为选中的每个 agent 显式传入绝对路径的 `--agent-dir`，不依赖交互 shell 的环境变量；先用 `--check` 检查（一次 exec 带上 `--path`、`--tmux` 和全部 agent），设置页展示变更（agent 页默认折叠到文件那一行，一点就看全，ADR-0064），用户点了按钮才执行写入或撤销，每次只处理一项：PATH、tmux，或者一个 agent（ADR-0010）。执行时为展示过的每个文件目标传 `--expect`：展示和执行之间文件变了，就不执行，重新检查后再给用户看。

- **目标目录**：每个 agent 使用给它的全部目录；未给时使用非空的配置目录环境变量（Claude Code 为 `$CLAUDE_CONFIG_DIR`，Codex 为 `$CODEX_HOME`，pi 为 `$PI_CODING_AGENT_DIR`，OpenCode 为 `$OPENCODE_CONFIG_DIR`）。OpenCode 未指定配置目录时读 `$XDG_CONFIG_HOME/opencode`，默认是 `~/.config/opencode`。其他 agent 的默认目录分别是 `~/.claude`、`~/.codex`、`~/.pi/agent` 和 `~/.gemini`。报告按 agent 的固定顺序（Claude Code、Codex、pi、agy、OpenCode）排列，同一 agent 内按参数顺序，最后是 tmux。home 由 `os.UserHomeDir()` 取得。不存在的配置目录报告 `skipped`，不创建；不是目录或无法访问则 `error`。仅在已有配置目录内创建说明所需的子目录。agy 还要求配置根下已有 `config/`：`~/.gemini` 在而 `config/` 不在，整个 agent 只报一条指向配置根的 `directory` 目标，`skipped`、action `none`、message `agy has not been run here`，不产出文件目标，不创建任何目录；显式配置根同样检查。setup 不探测 agy 版本。
- **Claude hook**（除非 `--no-hooks`）：将附录 B 的八个事件合并进 `settings.json`，命令为 `$HOME/.phroura/bin/phroura hook claude`。每个事件的命令中已有 `phroura hook claude` 子串时不追加，否则在事件数组末尾追加一个 hook；已有事件、其他 hook 和顶层键的值保留。缺少的事件按附录 B 的顺序追加在 `hooks` 对象末尾，缺少 `hooks` 时追加在顶层对象末尾。已有文件**只插入、不重排**（ADR-0010）：插入的值以外的字节逐字节保留，格式按下面的规则，只从原文复制空白（空格、制表符、`\r`、`\n`），不复制别的字节：
  - 容器的开括号和第一个成员之间、或任意两个成员之间有换行，算多行；空容器的两个括号之间有换行算多行，没有也按多行写（`{}` 展开成多行）。其余算单行。
  - 多行容器：新值另起一行。缩进取前一个兄弟所在行行首连续的空格和制表符；没有兄弟时取开括号所在行的行首空白再加一级。一级是制表符（缩进里有制表符时）或两个空格。值本身按同样的一级逐层展开，换行风格同文件里第一个换行（`\r\n` 或 `\n`）。空容器展开时，闭括号另起一行，缩进同开括号所在行。
  - 单行容器：在最后一个成员后面写 `, ` 再写新值；值本身也写成单行：对象 `{"k": v, "k2": v2}`、数组 `[v, v2]`。
  - 缺文件则创建只含 hooks 的文件，两空格缩进、`\n` 换行、末尾换行。字符串一律不转义 `<`、`>`、`&`（Codex 的 `hooks.json` 也是）。
  - 写入前把结果用同一个解析器重新解析，结果不合法、或和"原值加上插入的值"不同，报告 `error`、不写。
  - 无效 JSON（包括注释）、重复的受编辑对象键或不符合 hook 对象/数组结构时报告 `error`，不写该文件，不输出配置内容。
- **Claude 状态栏**（`--statusline`，ADR-0037）：kind 为 `statusline`，path 是 hook 的那个 `settings.json`，只看顶层的 `statusLine`。三段固定文本按 agent 存在 proto，helper 计划和终端报告校验从同一份取。Claude 的前缀 P 为 `{ $HOME/.phroura/bin/phroura statusline 2>/dev/null || cat; } | {` 加一个换行，后缀 S 为一个换行加 `}`，单独命令 C 为 `$HOME/.phroura/bin/phroura statusline >/dev/null 2>&1`。
  - 文件不存在：`missing`、action `create`，新建只含 `{"statusLine": {"type": "command", "command": C}}` 的文件，格式同 hook 的新文件。文件里没有 `statusLine`：`missing`、action `update`，在顶层对象末尾插入同样的值，插入规则同 hook。
  - `statusLine` 是对象、`type` 是 `"command"`、`command` 是非空字符串时：命令以 P 开头、以 S 结尾且中间非空，或等于 C，或含 `phroura statusline` 子串（用户自己合并的），为 `ok`、action `none`；否则 `missing`、action `update`，变更是一项 `wrap`，命令变成 P + 原命令 + S。写入时原命令在 JSON 里的编码字节原样保留，只在字符串引号内的两端加上 P、S 的编码（不转义 `<`、`>`、`&`）。
  - `statusLine` 不是对象、没有 `type` 或不是 `"command"`、`command` 不是字符串或为空：`conflict`，message `statusLine is not a command`，不写。
  - 无效 JSON、重复的 `statusLine` 键等同 hook，报 `error`。
  - 这个目标不影响 Chat 的发送条件：终端判断 hook 是否就绪时不看它。
  - 终端只接受这几种变更，别的报告整份作废：`wrap`、`unwrap`（pointer 为 `/statusLine/command`，`text`、`suffix` 为 P、S）；`insert`、`delete`（pointer 为 `/statusLine`，值恰好是 `{"type": "command", "command": C}`，`delete` 也可以不给 `text`）；`create`（恰好是上面的新文件）；`keep`（pointer 为 `/statusLine`）。值按 JSON 记号逐个比较，多出的键、重复的键都不算。
- **Claude 插件**（`--plugin`，ADR-0038）：kind 为 `plugin`，path 是 hook 的那个 `settings.json`，只看顶层的 `extraKnownMarketplaces` 和 `enabledPlugins`。M 是 `{"source": {"source": "directory", "path": "<home>/.phroura/claude-plugin"}}`（绝对路径，不用 `$HOME`），是 `extraKnownMarketplaces` 里键 `phroura` 的值；E 是 `enabledPlugins` 里键 `phroura@phroura` 的值 `true`。2.1.322 实测（spike S20）：只写这两项，新启动的 Claude 直接加载，不弹确认；它自己在配置目录的 `plugins/known_marketplaces.json` 记下这个 marketplace，那是 Claude 的文件，setup 不写也不删。
  - **插件文件**在 `~/.phroura/claude-plugin/`：`.claude-plugin/marketplace.json`、`phroura/.claude-plugin/plugin.json`、`phroura/hooks/hooks.json`、`phroura/hooks/context.ts`，内容是 helper 内嵌的。这是 Phroura 的目录，不是用户的配置，不进变更。写入时先把这四个文件更新成内嵌的版本（目录 0700、文件 0600，相同的不写，同目录临时文件再 rename），再改 `settings.json`；目录或文件是符号链接、属主不对、写不好时报 `error`、不改 `settings.json`，免得 Claude 找不到 marketplace。serve 也会更新它（§6.11）。撤销不删这个目录：别的配置目录可能还指着它，留着也不会被加载。
  - **模块**（`context.ts`）在 `session.start`、`session.measure`、`config.set` 之后，主对话的 `session.compact` 之后，以及 `session.end` 之后换了会话 ID 时，各取一次 `$.session.id()` 和 `$.session.usage({breakdown: 'summary'})`，写成 `agent.context` 的 params（breakdown 的 `categories` 每项只取 `name`、`tokens`、`kind`），交给 `$.process.run(["<HOME>/.phroura/bin/phroura", "context"])` 的 stdin。`session.measure` 每个主线程回合一次，有时只报 `cost` 变了，所以不看 `changed`；`session.start` 每个进程只有一次；`/clear`、`/resume` 换会话 ID 时触发 `session.end`（`reason` 是 `clear`、`resume`），之后每 250 ms 取一次 `$.session.id()`，最多 3 秒，和结束的 `sessionId` 不同了才报；`/compact` 不开回合，后面没有 `session.measure`，所以挂 `session.compact`（没有 `agentId` 的才报）；`/model` 之后 `config.set` 当场就能取到新阈值（S20）。不挂 `command.run`：挂了它，Claude 给运行中排队的斜杠命令写的 `enqueue` 不带 `content`，§6.20 的 `queued` 和 §6.13 的队列都认不出（2.1.332，ADR-0133）。模块不记上次报的值，去重在 `phroura context`（§7.5）。先 `await next(e)`，上报放进 `$.clock.after(0, …)`，一次只跑一个，不让命令和回合等它；出错就算了。
  - **命令清单**（ADR-0131，S44）：
    - 什么时候报：`session.start` 之后，`command.describe` 之后（都要等到 1 秒内没有新的 describe），以及上面 `session.end` 之后换了会话 ID（`/clear`、`/resume`）时。
    - 怎么报：调 `$.command.list()`，按名字合并 describe 记下的 `argumentHint`、`isHidden`、`immediate`，去掉 `isHidden` 的，写成 `phroura commands` 的 stdin（§7.5），经 `$.process.run(["<HOME>/.phroura/bin/phroura", "commands"])` 交出。
    - describe 事件只记命令名和这三项：先 `await next(e)`，不改事件。describe 在启动时对每个命令触发一次，`$.ui.invalidate('command.describe')` 后全部重发，中途加的 skill 会自己补一次，所以模块不主动 invalidate。
    - 拿不到 `$.command`（Early Access 的接口变了、旧版本）就不报。
    - 上报同样放进 `$.clock.after(0, …)`、一次只跑一个，和上下文的上报共用这个队列；出错就算了。
  - 不改任何事件，不画界面，除了上面这些不读别的。
  - 状态：M、E 都在：`ok`。文件不存在：`missing`、action `create`，新建只含 `{"extraKnownMarketplaces": {"phroura": M}, "enabledPlugins": {"phroura@phroura": true}}` 的文件，格式同 hook 的新文件。缺哪个插哪个：`missing`、action `update`；对象在就插进对象末尾（pointer `/extraKnownMarketplaces/phroura`、`/enabledPlugins/phroura@phroura`），对象不在就在顶层对象末尾插入只含这个键的对象（pointer `/extraKnownMarketplaces`、`/enabledPlugins`），插入规则同 hook。
  - `extraKnownMarketplaces.phroura` 存在而值和 M 不同：`conflict`，message `phroura marketplace is taken`，不写。`enabledPlugins["phroura@phroura"]` 为 `false`：`conflict`，message `plugin turned off in Claude`：用户在 Claude 的 `/plugin` 里关掉了它，Phroura 不替用户打开。两个键所在的值不是对象、`phroura@phroura` 的值不是布尔，或者重复的键：`error`。
  - 撤销：`extraKnownMarketplaces.phroura` 的值等于 M 时删掉；`enabledPlugins["phroura@phroura"]` 是布尔、且 marketplace 那个键不在或等于 M 时删掉，不论真假。只删成员，对象因此变空时留下 `{}`。
  - 这个目标不影响 Chat 的发送条件。
  - 终端只接受这几种变更，别的报告整份作废：`insert`（上面四个 pointer，值恰好是 M、`true`、`{"phroura": M}`、`{"phroura@phroura": true}`）；`delete`（pointer 为 `/extraKnownMarketplaces/phroura`，值是 M，或 `/enabledPlugins/phroura@phroura`；`text` 可以不给，给了只能是 M 或 `true`）；`create`（恰好是上面的新文件）。值按 JSON 记号逐个比较，多出的键、重复的键都不算。
- **Codex hooks**（除非 `--no-hooks`）：将附录 B 的十个事件合并进 `hooks.json`，命令为 `<home>/.phroura/bin/phroura hook codex`，带 `"timeout": 3`。helper 路径为绝对路径（理由同 notify）；路径含 `[A-Za-z0-9_./+-]` 以外的字符时整体加 POSIX 单引号（Codex 用登录 shell 加 `-c` 执行它）。某个事件已有命令含 `phroura hook codex` 子串或恰好等于要写的命令时不追加，否则在该事件数组末尾追加一组 `{"hooks": [<处理器>]}`，`PreToolUse` 的组是 `{"matcher": "^request_user_input$", "hooks": [<处理器>]}`，它的处理器只有在 `matcher` 恰好相同的组里才算我们的：别的 `matcher` 不会按我们要的时候触发。**写入只追加，永不修改、删除或重排已有的组和处理器**：Codex 的信任键含组和处理器的下标，哈希覆盖处理器的内容，任何改动都会让用户的批准失效（ADR-0009）；撤销只删不影响别的下标的组，见下面的"撤销"。只插入不重排、缺文件时的处理同 Claude hook。顶层有 `description`、`hooks` 以外的键，或某个处理器的 `type` 不是 `command`、`mcp_tool`、`prompt`、`agent` 时，Codex 会丢弃整个文件，报告 `conflict`、不写；无效 JSON 或结构不符报告 `error`。
- **Codex 的批准**：文件已是最新（或本次刚写好）时，只读检查用户有没有在 Codex 里批准，永不写入 `config.toml` 的信任状态，也不计算 Codex 的哈希。十个事件各取第一个属于 phroura 的处理器，键为 `<配置目录的真实路径>/hooks.json:<蛇形事件名>:<组下标>:<处理器下标>`（下标从 0 起，蛇形事件名为 `session_start`、`user_prompt_submit`、`permission_request`、`post_tool_use`、`stop`、`interrupt`、`session_end`、`subagent_start`、`subagent_stop`、`pre_tool_use`）。`config.toml` 逐行读，跳过多行字符串和多行数组，键按 TOML 1.1 的写法归一（带引号、点分、表头里的空格、转义都算同一个键；`\xHH` 是字符 U+00HH），找 `hooks.state."<键>"` 下的 `trusted_hash` 和 `enabled`：每个键都有非空的 `trusted_hash` 且没有 `enabled = false`，并且处理器在写入前就在这个位置上，才算已批准，状态为 `ok`；否则为 `untrusted`，message 为 `approve in Codex /hooks`（`config.toml` 不存在也是这样；本次新加的处理器即使位置上留着别的处理器的信任也算这一种，下次检查时才可能是 `ok`），有 `enabled = false` 的为 `turned off in Codex /hooks`。键里含 `"`、`\`、`'` 或控制字符；`config.toml` 存在却读不了、超过 1 MiB、有读不懂的行；`features`、`hooks`、`hooks.state` 或某个键的信任写成了内联表或表数组；`trusted_hash` 不是单行字符串、`enabled` 或 `[features]` 的那两项不是布尔值（包括写成了表、下面还有键）时，无法判断，也报 `untrusted`，message 为 `cannot confirm approval in Codex config.toml`。`config.toml` 里的内联 hook（`[[hooks.Stop]]` 这类）不影响判断。check / dry-run 里文件还要改时报 `missing` / `outdated`，不检查批准。`config.toml` 的 `[features]` 表里有 `hooks = false` 或 `codex_hooks = false`（或顶层的 `features.hooks = false`、`features.codex_hooks = false`）时 hook 一律不执行，无论 `hooks.json` 是否最新都报告 `conflict`、不写，message 为 `hooks are turned off in Codex config.toml`。
- **Codex notify**（除非 `--no-hooks`）：只处理 `config.toml` 的顶层 `notify` 行，报告的 kind 为 `notify`。hooks 被批准之前，回合结束只有它报。没有时在第一个表之前插入 `notify = ["<home>/.phroura/bin/phroura", "hook", "codex"]`；没有表就追加。helper 路径为绝对路径，不用 `$HOME`（Codex 不展开它）。已有相同数组（允许空白、单引号和行尾注释）时不动；已有其他 notify、重复 notify 或无法安全识别的 notify 值则 `conflict`，告知 Codex notify 只有一个槽，需用户自己合并。只做文本处理，保留其他字节；无法安全定位顶层行时报告 `error`，不猜测修改。
- **pi 扩展**（除非 `--no-hooks`）：写自有文件 `extensions/phroura.ts`（附录 B），内容是内嵌的模板，订阅的事件由 helper 的事件表填入。文件第一行是标记 `// phroura:managed…`：不存在就创建；第一行是标记就整体替换为当前版本（相同则不写）；存在但第一行不是标记（包括空文件）则 `conflict`，不覆盖用户自己的同名文件。pi 在启动时加载扩展，已经在跑的 pi 要 `/reload` 或重启后才上报。
- **agy hooks**（除非 `--no-hooks`，ADR-0061）：kind 为 `hooks`，path 为 `<配置根>/config/hooks.json`，顶层具名键 `/phroura` 的当前值见附录 B，只订阅 `PreInvocation`、`Stop`。两个事件的命令都逐字为 `{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }`，处理器为 `type: "command"`、`timeout: 3`。`{}` 由 shell 的 `printf` 输出；helper 仍无 stdout、退出码 0、1 秒内结束，不变量 6 不变。不要订阅 `PreToolUse`，它会把没有 `decision` 的 `{}` 当拒绝。
  - 一律按 JSON 值比较，不按编码字节；`phroura` 不在时插入根对象末尾；值等于当前版本时 `ok`、action `none`。值不同但认得出是旧版本（对象里只有事件数组，每个处理器的 `command` 都含 `phroura hook agy`）时，整键替换成当前值，`outdated`、action `update`。其余（包括加了 `"enabled": false`）为 `conflict`，message 逐字为 `hooks.json has a phroura entry that phroura did not write`，不改。
  - `config/` 在而文件不在时新建；新建 JSON 的两空格缩进、末尾换行等规整按目标种类判断，不按文件名判断。已有文件插入、删除沿用 Claude hook 的字节保留规则；替换只改 `/phroura` 的值，别的键和其余字节不动。带 UTF-8 BOM 的文件先剥 BOM 再处理，写回时补回原来的开头。无效 JSON、重复受编辑键、结构不合法时按通用规则报 `error`。
  - 变更的 pointer 是 `/phroura`：没有时 `insert`，旧版本更新时 `replace`，撤销时 `delete`；创建文件是 `create`。`text` 只带 Phroura 当前的值或新建文件，旧版本被删的值和现在不同就不带。无需 Codex 那样的信任步骤，写好就是 `ok`。
- **agy 状态栏**（`--statusline`，ADR-0061）：kind 为 `statusline`，path 为 `<配置根>/antigravity-cli/settings.json`，只看顶层 `statusLine`。三段固定文本按 agent 取，agy 的前缀 P 逐字为 `{ $HOME/.phroura/bin/phroura statusline agy 2>/dev/null || cat; } | {` 加一个换行，后缀 S 为一个换行加 `}`，单独命令 C 逐字为 `$HOME/.phroura/bin/phroura statusline agy --bar 2>/dev/null || :`。不使用 Claude 的三段文本。
  - 文件不存在或没有这个键：插入 `{"type": "command", "command": C}`，只有这两个键，不带 `enabled`（agy 1.5.9 实测照样认）；缺文件为 `missing`、action `create`，缺键为 `missing`、action `update`，格式和插入规则同 hook。撤销时对象恰好只有这两个键、值仍为 `command`、C，就整键 `delete`；对象还有别的键时按下一条的两个字符串 `unwrap` 规则处理，值改过则 `keep`，reason `modified`。
  - `type`、`command` 都是空串：两项 `wrap`，pointer 分别为 `/statusLine/type`、`/statusLine/command`；`text` 分别是 `command`、C，`suffix` 都为空串。原值为空，前缀就是整个新值；别的键不动。撤销时两值仍为 `command`、C、对象里还有别的键，就分别 `unwrap` 成空串，别的键不动。agy 自己的默认起点带 `enabled`，按这一条还原。不另存起点来源，只按对象有没有其他键分辨；原来恰好只有两个空串、没有别的键的对象，撤销时有意按上一条删键，两种结果对 agy 都是“没有状态栏”。
  - `type` 为 `command`、`command` 非空：命令等于 C，或以 P 开头、S 结尾且中间非空时为 `ok`、action `none`；否则以 P、S 对 `/statusLine/command` 作 `wrap`，原命令的 JSON 编码字节保留。撤销是对应的 `unwrap`，去掉前后缀。
  - `enabled` 为 false、`type` 是别的值，或其余不合上述三种起点的形状：`conflict`，message `statusLine is not a command`，不写。无效 JSON、重复受编辑键按通用规则报 `error`。已安装后的 `enabled: false` 也不自动打开。
  - 终端只接受上述 `wrap`、`unwrap`（包含两个空串起点）、恰好插入只有 `type`、`command` 两个键的上述对象的 `insert`、对应 `delete`、新文件 `create`、pointer `/statusLine` 的 `keep`，按 JSON 值校验；报告只含 Phroura 的三段固定文本，不含用户原命令。已有文件其余字节保留。检查、预览、启用、撤销独立于 hooks，不影响 hook 是否就绪的判断；状态栏本身上报的状态按 §5.5 与 hook 同等对待。
  - agy 只有一个槽；别的工具重写后检查报未启用，不自动重写。没有原命令时 C 打印和内置底栏同样写法的一行（§7.5），取代内置底栏。
- **Codex 规则**（除非 `--no-hooks`，ADR-0011）：写自有文件 `rules/phroura.rules`，kind 为 `rules`，让 `phroura` 的 agent 子命令在 Codex 的沙箱外执行（附录 C）。内容是内嵌的模板：第一行是标记 `# phroura:managed`（后面可以跟说明文字），然后是一条 `prefix_rule(pattern = ["phroura", [<子命令>…]], decision = "allow", justification = …)`，子命令取自 helper 的放行表：只放已实现、只经 socket 和终端对话、结果不会在沙箱外执行 agent 指定内容的子命令（目前是 `ping`、`preview`、`open`、`diff`、`download`、`screenshot`、`tunnel`、`pick`、`copy`、`notify`、`wait`、`cancel`、`status`、`presets`、`handoff`），`secret`、`serve`、`setup`、`hook`、`spawn`、`close`、`__spawn`、`browser` 永不放行。不存在就创建，`rules/` 不存在时在已有的配置目录里新建；第一行是标记就整体替换为当前版本（相同则不写）；存在但第一行不是标记（包括空文件）则 `conflict`，不覆盖用户自己的同名文件。
- **提交和弦**（`--keys`，ADR-0098）：kind 为 `keys`。让 Chat 在 agent 运行中也能插话（§6.20）：提交不用回车，用提示框不认的和弦。写进 agent 自己读的键位配置，用户的绑定保留。
  - **Claude**：path 是 `<配置目录>/keybindings.json`，要的是 `Chat` 上下文里的一个绑定 K：`"ctrl+x ctrl+y": "chat:queueSubmit"`。文件的结构：顶层是对象；`bindings` 是数组，每项是对象；项的 `context` 是字符串，`bindings` 是对象，值是字符串或 `null`。结构不对、无效 JSON、受编辑的对象里有重复的键，报 `error`。键名比较前转小写、`control` 当作 `ctrl`、去掉多余的空白。
    - `context` 为 `Chat` 的某一项里有 K：`ok`。文件不存在：`missing`、action `create`，新建只含 `{"bindings": [{"context": "Chat", "bindings": {"ctrl+x ctrl+y": "chat:queueSubmit"}}]}` 的文件，格式同 hook 的新文件。没有 K：`missing`、action `update`：有 `Chat` 项时插进最后一个 `Chat` 项的 `bindings` 末尾（pointer `/bindings/<i>/bindings/ctrl+x ctrl+y`）；没有时在 `bindings` 数组末尾加一项（pointer `/bindings/<n>`，值是上面那一项）；没有 `bindings` 时在顶层对象末尾插入只含这一项的数组（pointer `/bindings`）。插入规则同 hook。
    - 冲突，都不写：`Chat` 项里 `ctrl+x ctrl+y` 绑成了别的动作或 `null`，message `ctrl+x ctrl+y is taken`；`Chat` 项里单独的 `ctrl+x` 有绑定（和弦起不了头），message `ctrl+x is taken`。别的上下文（`Confirmation`、`Global` 等）里 `ctrl+x ctrl+y` 或单独的 `ctrl+x` 有绑定（任何动作，包括 `null`）同样报这两条：和弦落在提示框上会执行那个动作。`ctrl+x ctrl+s` 被改掉（包括在别的上下文绑定）不算冲突，只是没有立即发送（§6.34）。
    - 撤销只删 Phroura 写的拼法：`Chat` 项里键名恰好是 `ctrl+x ctrl+y`、值是 `chat:queueSubmit` 的删掉；这一项因此恰好只剩 `{"context": "Chat", "bindings": {}}` 时整项删掉；数组因此变空时留下 `[]`。文件不删。键名是别的写法（如 `Control+x Control+y`，检查时照样算 `ok`）的是用户自己写的，JSON pointer 也指不到归一后的名字：不删，报 `keep`、reason `modified`。
    - Claude 热加载这个文件，在跑的进程几秒后就认（S34），不用重开。
    - 终端只接受这几种变更，别的报告整份作废：`insert`（上面三种 pointer，值恰好是 `"chat:queueSubmit"`、上面那一项、只含那一项的数组）；`delete`（pointer 是 `/bindings/<i>/bindings/ctrl+x ctrl+y` 或 `/bindings/<i>`；`text` 可以不给，给了只能是前两种值）；`create`（恰好是上面的新文件）；`keep`。值按 JSON 记号逐个比较。
  - **Codex**：path 是 `<配置目录>/config.toml`，和 notify 同一个文件。要的是 `tui.keymap.composer.submit` 含 `"ctrl-x ctrl-y"`、`tui.keymap.composer.queue` 含 `"ctrl-x ctrl-t"`，同时留着 Codex 默认的回车和 Tab。读法同上面的"Codex 的批准"：逐行读，跳过多行字符串，键按 TOML 1.1 归一；超过 1 MiB、读不懂的行报 `error`。
    - 写法：用户已经设了 `submit`（`queue` 同理）、值是单行、非空、没有结尾逗号的数组时，在方括号里面的原值后面加 `, "ctrl-x ctrl-y"`，变更是一项 `wrap`（`line` 是那一行，`text` 为空串，`suffix` 是 `, "ctrl-x ctrl-y"`）。没设时新写一行 `submit = ["enter", "ctrl-x ctrl-y"]`（`queue = ["tab", "ctrl-x ctrl-t"]`），变更是 `insert`：已有 `[tui.keymap.composer]` 表就写在这个表的最后一个非空行之后；否则已有 `[tui.keymap]` 就在这个表里写成 `composer.submit = …`；否则已有 `[tui]` 就写成 `keymap.composer.submit = …`；都没有时在文件末尾加一个 `[tui.keymap.composer]` 表，与原文空一行。缺文件时 action `create`，新建只含这个表和两行的文件。
    - 两个都在：`ok`；缺哪个写哪个：`missing`、action `update`。
    - 冲突，都不写：`tui`、`tui.keymap`、`tui.keymap.composer` 写成了内联表或表数组，`submit`、`queue` 是多行数组、空数组、带结尾逗号、字符串或别的类型，或者要在末尾加 `[tui.keymap.composer]` 表、而这张表已经由点号键定义过（比如根上写了 `tui.keymap.composer.submit = …`，TOML 不许再用表头定义它），message `cannot place keys in config.toml`；`tui.keymap` 下面（含子表）别的动作用了 `ctrl-x` 开头的键（Codex 遇到和弦的前缀冲突会拒绝启动），message `ctrl-x is taken`。
    - 写入之后在 `steer.json`（§2）里记下这个 `config.toml` 的真实路径和写入时刻：`{"codex": {"/home/u/.codex/config.toml": "2026-11-22T13:00:00Z"}}`（UTC，RFC 3339，到秒，最多 32 条，多了丢最早的；目录、文件的规矩同 `claude-plugin/`）。Codex 不重读 `config.toml`，在这之前启动的进程要重开（§6.5 的 `steer` 报 `restart`）。`steer.json` 是 Phroura 的文件，不进变更；记不下不影响写入的结果，只是 serve 不知道要重开，按完和弦核对不到时报 `keys`。撤销时删掉这一条。
    - 撤销：值恰好是 `["enter", "ctrl-x ctrl-y"]`（`["tab", "ctrl-x ctrl-t"]`）的那一行整行删：用户原来写的就是默认值时，删掉也还是默认值。别的单行数组以 `, "ctrl-x ctrl-y"` 结尾（逗号和引号两边的空白不计）的，`unwrap` 去掉它。因此变空的 `[tui.keymap.composer]` 表（表头行恰好是它，下面到下一个表或文件末尾只有空行）连表头一起删；它后面到文件末尾没有别的内容、表头前一行是空行时，这个空行也删（安装时加的分隔行）。原文件没有末尾换行时，撤销后多一个末尾换行。行上有注释的不删，报 `keep`、reason `modified`。
    - 终端只接受这几种变更，别的报告整份作废：`insert`（`text` 恰好是上面的一行、两行，或者表头加两行，键名按上面三种位置之一）；`wrap`、`unwrap`（`text` 为空串，JSON 里省略即空串，同 `--expect` 的摘要；`suffix` 恰好是 `, "ctrl-x ctrl-y"` 或 `, "ctrl-x ctrl-t"`）；`delete`（`text` 可以不给，给了只能是上面的一行、表头行或空行）；`create`（恰好是上面的新文件）；`keep`。
- **OTel**（`--otel`，ADR-0101）：kind 为 `otel`。让 Claude Code、Codex 把每个请求的用量和首字时间发给统计进程的接收端（§6.35）。两家都只在启动时读这些设置，写好之后只对新启动的 agent 进程有效。agy、pi、OpenCode 没有这个目标。
  - **端口和 token** 在 `~/.phroura/stats/otel.json`（§2、§6.35）。写入时文件不存在就先建：端口在 20000–32767 里随机选一个此刻在 127.0.0.1 上绑得上的（避开 Linux 默认的临时端口 32768–60999），token 是 32 字节随机数的 base64url（不补 `=`）。目录、文件的规矩同 `claude-plugin/`；这是 Phroura 的文件，不进变更；建不好时报 `error`、不改 agent 的配置。检查、预览不建它，文件不在时当作端口和 token 都对不上。撤销不删它：别的配置目录可能还指着它，留着只是接收端开着、没有数据进来。`otel.json` 最大 8 KiB，和接收端同一个上限。
  - **含 token 的文件只留属主权限**：写入的内容含真实 token 时，目标文件的最终权限是原来的去掉组和其他人的位（0644 变 0600，0444 变 0400），新建的是 0600，临时文件从创建起就不宽于最终权限。撤销后的文件不再含 token，保持撤销前的权限。
  - **报告里不出现 token**（不变量 3）：变更的 `text` 里 token 一律写成 `<otel token>`，端口写成 `<otel port>`，helper 写文件时才换成 `otel.json` 里的值。所以变更摘要不随端口和 token 变，终端也能逐字核对。
  - **Claude**：path 是 hook 的那个 `settings.json`，只看顶层 `env` 里的六个键，值都是字符串：`CLAUDE_CODE_ENABLE_TELEMETRY` 为 `"1"`，`OTEL_LOGS_EXPORTER` 为 `"otlp"`，`OTEL_METRICS_EXPORTER` 为 `"none"`，`OTEL_EXPORTER_OTLP_PROTOCOL` 为 `"http/json"`，`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` 为 `"http://127.0.0.1:<otel port>/v1/logs"`，`OTEL_EXPORTER_OTLP_HEADERS` 为 `"Authorization=Bearer <otel token>"`。Claude 把它们用在自己的进程里，不传给子进程（S36）。提示词和工具参数默认不发，setup 不写打开它们的键。
    - 六个都在、值相同：`ok`。文件不存在：`missing`、action `create`，新建只含 `{"env": {…六个键…}}` 的文件，格式同 hook 的新文件。缺的插进 `env` 末尾（pointer `/env/<键>`），没有 `env` 时在顶层对象末尾插入只含六个键的对象（pointer `/env`）：`missing`、action `update`，插入规则同 hook。
    - 其余四个相同，端点和头是上面的形状（端口是整数，token 是 43 个 base64url 字符）、只是和 `otel.json` 对不上：`outdated`、action `update`，`replace` 这两个值（pointer `/env/<键>`）。
    - 冲突，都不写，message `telemetry is already configured`：`env` 里有上面以外的 `OTEL_` 开头的键，`CLAUDE_CODE_ENABLE_TELEMETRY` 不是 `"1"`，或者六个键里有值不同、又不属于上一条的。用户自己接了 OTel，Phroura 不改（DESIGN §11.4）。`env` 不是对象、六个键的值不是字符串、有重复的键：`error`。
    - 撤销：六个键都在、端点和头和 `otel.json` 一致、其余四个相同时六个一起删，`env` 因此变空时留下 `{}`。只有一部分对得上时都不删，对得上的每个报 `keep`、reason `modified`：比如用户另外关掉了 telemetry，删掉剩下的会改到用户自己的设置。`otel.json` 不在时端点和头算对不上。
    - 终端只接受这几种变更，别的报告整份作废：`insert`（pointer `/env/<六个键之一>`，值恰好是上面的；或 `/env`，值恰好是六个键按上面顺序组成的对象）；`replace`（pointer 是端点或头，值恰好是上面的）；`delete`（六个 pointer 之一；`text` 可以不给，给了只能是上面的值）；`create`（恰好是上面的新文件）；`keep`。值按 JSON 记号逐个比较。
  - **Codex**：path 是 `<配置目录>/config.toml`，和 notify、和弦同一个文件。在文件末尾追加标记块（与原文空一行），写法 S36 用 `-c` 验证过：

    ```toml
    # phroura:begin otel
    [otel]
    log_user_prompt = false
    exporter = { otlp-http = { endpoint = "http://127.0.0.1:<otel port>/v1/logs", protocol = "json", headers = { authorization = "Bearer <otel token>" } } }
    # phroura:end otel
    ```

    - 读法同上面的"Codex 的批准"：逐行读，跳过多行字符串，键按 TOML 1.1 归一；超过 1 MiB、读不懂的行报 `error`。开始和结束标记成对、唯一且顺序正确，否则 `error`（同 PATH）。
    - 块的内容相同：`ok`。文件不存在：`missing`、action `create`，新建只含这个块的文件。没有块：`missing`、action `update`，`insert` 在末尾。块在而内容不同（端口、token 变了，或者旧版的块）：`outdated`，`replace` 整块，块外字节逐字节保留。
    - 冲突，都不写，message `otel is already configured in config.toml`：块外已经有 `[otel]` 或它的子表，根上有 `otel` 开头的点号键，或者 `otel` 写成了内联表。
    - 撤销：删整块，空行的处理同 tmux 和 `AGENTS.md` 的标记块；块里的内容改没改过都整块删。
    - 终端只接受这几种变更，别的报告整份作废：`insert`、`replace`（`text` 恰好是上面的块）；`delete`（`text` 可以不给，给了只能是上面的块）；`create`（恰好是这个块）。
- **说明**（除非 `--no-docs`）：将内嵌 skill 写入 Claude Code、pi 配置目录的 `skills/phroura/SKILL.md` 和 agy 配置根的 `config/skills/phroura/SKILL.md`（三者用同一份，agy 要求 `config/` 已存在）。`skills/phroura/` 是 Phroura 的目录：这个文件不论内容一律整体替换为当前版本（相同则不写），撤销时也一律删掉（ADR-0010）。在 Codex `AGENTS.md` 中追加或替换 `<!-- phroura:begin -->` … `<!-- phroura:end -->` 块。两个标记必须各占一行（去掉行首行尾的空白和行尾 `\r` 后等于标记），成对、唯一且顺序正确，否则 `error`，不写（ADR-0010 起收紧：以前不要求独占一行）。追加时与原文空一行，替换时块外字节完全保留，撤销按整行删（见下面的"撤销"）。说明列出 agent 用的命令（ping、preview、open、diff、download、secret、screenshot、tunnel、pick、copy、notify、wait、cancel、browser、handoff）和 JSON 输出与退出码（附录 C）；`status` 由 hook 调用，不写进说明。
- **PATH**（`--path`，§3 第 5 条）：目标依次是 `~/.bashrc`、`~/.zshrc`，agent 为空、kind 为 `path`。文件不存在报告 `skipped`（message `file missing`），不创建。标记块是 §3 第 5 条的三行，开始和结束标记各占一行（比较时去掉行尾 `\r`）、成对、唯一且顺序正确，否则 `error`、不写（以前的 `deploy/path.go` 只看开始标记，只有开始标记或有两个块时跳过；现在收紧为 `error`）；块内容完全一致为 `ok`，不同为 `outdated`（替换块，块外字节逐字节保留），没有块为 `missing`、action `update`、message `configuration missing`（追加在文件末尾，不加空行；文件不以换行结尾时先补一个换行）。读取和写入前生成的新内容上限 1 MiB。
- **写入**：内容相同则完全不写；需要写时使用目标同目录的临时文件再 rename，保留原权限位，新文件权限为 `0600`。rename 之前再看一次目标，大小、修改时间或 inode 和读取时不同就放弃，报告 `error`，message `target changed while writing`。目标为符号链接时更新指向的文件，保留链接；悬空或循环链接报告 `error`。插入的行用文件里第一个换行的风格（`\r\n` 或 `\n`），新文件用 `\n`。旧说明文件/块不备份。各文件独立执行：某个文件失败仍检查和处理其余目标，不提供跨文件事务；除了上面的两道检查（`--expect` 和 rename 前的比较），不支持与其他配置写入者并发修改。
- **诊断**：message 只用固定英文短句。各目标的转换和解析遇到的错误先归到固定的句子，归不进去的一律报 `invalid target file`，不把底层错误（比如 JSON 解析器给出的字符）写进 message 或 stderr（不变量 3）。

**tmux 目标**（`--tmux`，ADR-0007）：配置文件依次选已存在的 `~/.tmux.conf`、`$XDG_CONFIG_HOME/tmux/tmux.conf`（变量非空且为绝对路径）、`~/.config/tmux/tmux.conf`；都不存在则新建 `~/.tmux.conf`。再经 LookPath 找 tmux，读 `tmux -V`。未安装时 `skipped`，message 为 `tmux not installed`，path 为选中的已存在的配置文件（都不存在时为 `""`）；`tmux next-3.5` 这类版本去掉 `next-` 后解析，`tmux master` 视为满足要求，其他不可解析版本为 error。版本早于 3.3 时 `skipped`，message 为 `tmux 3.3 or later required`，不写文件。tmux 目标都带 `running`（布尔）：tmux 的服务器在运行（按下面读有效值的规则判断；未安装、版本太旧为 false）。读取和写入前生成的新内容上限均为 1 MiB，超过为 error（`target file exceeds size limit`），不写。写入沿用上面的符号链接、原子 rename 和权限规则。

推荐配置和标记块固定为（6 行与终端展示共用 proto 的定义）：

```tmux
# phroura:begin
# Managed by phroura setup; this block is replaced on update.
set -s extended-keys on
set -as terminal-features 'xterm*:extkeys'
set -g allow-passthrough on
set -g set-clipboard on
set -g focus-events on
set -g mouse on
# phroura:end
```

- 标记必须各占一行，成对、唯一且顺序正确，否则 error、不写；块内容完全一致才就绪，不同则过期。追加时与原文空一行，替换范围从 begin 标记文字的起点到 end 标记文字的终点，行首空白及 end 后的空白、CRLF 均留在块外，逐字节保留。
- 冲突只解析本文件块外的语句，不跟 source-file、不解释 if-shell。反斜杠结尾的行先与下一行拼接；分词支持单双引号（保留引号内空白、去掉引号），引号外以 `#` 开头的词及其后是注释。识别 `set`、`set-option`、`setw`、`set-window-option`。选项前以 `-` 开头的 flag 逐字符解析：`t` 带目标参数（`-t X` 消费下一词，`-tX` 不消费），`u` 恢复默认，`a` 追加，其余无参数；`--` 结束 flag。选项名取 `[` 前的部分，支持带引号及数组下标。
- `mouse on` 是为了滚轮（2026-11-04 实测 tmux 3.4、Claude Code 2.1.318、Codex 0.162.1）：不开时外层终端在 tmux 的备用屏上把滚轮变成方向键，agent 的输入框空着时翻的是输入历史，输出回看不了；开了之后全屏接管鼠标的程序（Claude Code）自己滚动，其余的（Codex、shell）由 tmux 进 copy-mode 回看。代价：拖选走 tmux 的选区（经 `set-clipboard` 写进剪贴板），右键是 tmux 的菜单，都是按住 Shift 才轮到终端；Ctrl+点击不受影响。
- extended-keys 兼容 on/always，allow-passthrough 兼容 on/all，set-clipboard、focus-events、mouse 仅兼容 on；块外任何位置的不兼容值或 unset 都为冲突，兼容语句算用户已提供。
- terminal-features 按语句顺序求值：unset 清为 false；带下标或 append 将原状态与值是否包含 xterm*+extkeys 做逻辑或；其余 set 替换整个数组，状态仅取决于新值。无标记块时从 false 遍历全文件，最终为 true 才算用户已提供。有标记块时忽略块前的状态，从 true 遍历块后的语句，最终为 false 则该选项为冲突（替换块仍无法生效），不写不 set。
- 用默认 socket（`-L default`）的 `show-options` 读有效值；show-options、set-option 参数均以 `-L default` 开头，避免继承的 `$TMUX` 选中其他 socket（仍按 `TMUX_TMPDIR` 找目录）；`-V` 无需指定 socket。仅输出含 `no server running`，或同时含 `error connecting to` 和 `No such file or directory` / `Connection refused` 时视为未运行；其他错误（如 Permission denied）和 5 秒内没有返回都为 error，message 为 `could not read running tmux options`。extended-keys、terminal-features 用 `-s`；其余先 `-g`，读不到再 `-s`。兼容值同上，terminal-features 必须有模式为 xterm* 且含 extkeys 的项（模式与特性、各特性之间以冒号分隔）。
- 冲突优先为 conflict、action none，options 为冲突选项；否则文件的六项就绪且服务器未运行或有效值全部兼容为 ok。文件尚缺项为 missing（文件不存在 action create，否则 update），块过期为 outdated/update；文件就绪但运行值缺项也为 outdated/update。missing/outdated 的 options 为文件或运行值缺失的选项；其余为空数组。
- apply 只处理 missing/outdated：块未就绪时追加或替换，随后仅对运行服务器中缺失的项逐条执行相应的 `set-option`（与配置的 scope、flag、值一致）；terminal-features 已有 xterm*:extkeys 时绝不重复追加；tmux 只在客户端挂载时读它，已挂载的客户端要重新挂载才有扩展按键，有效值检查看的是服务器选项，不看各客户端。不 source 整个文件。最后重新检查生成报告，changed 表示写过文件或执行过 set。set 失败为 error，message 固定为 `could not apply to the running tmux server`，保留已写文件。check/dry-run 不写也不 set。所有诊断都是固定英文短句，不含文件内容或 tmux 输出。conflict/error 退出 1，skipped 退出 0。

**撤销**（`--remove`，ADR-0010）：只删 Phroura 写的内容，不还原备份，不写新内容；上面写入的规则（临时文件再 rename、rename 前的比较、权限位、符号链接、1 MiB 上限、各文件独立执行、`--expect`）照旧。"是不是 Phroura 写的"只靠比对固定内容判断，服务器上不另存记录。撤销的结果只由下面的规则决定，写入方向的前置条件不挡它：Codex 关掉了 hooks、`hooks.json` 顶层有别的键、tmux 块外有冲突或读不懂的语句、tmux 没装或版本太旧，都照样撤销。

- **标记块**（PATH、tmux、Codex 的 `AGENTS.md`）：删掉从开始标记所在行到结束标记所在行的整行。tmux 和 `AGENTS.md` 追加时与原文空了一行，块紧前面是一个空行（只含空白）、而且块不在文件开头时，连这个空行一起删；PATH 追加时不加空行，只删块的行。块里的内容改没改过都整块删：标记表明块是 Phroura 的，更新时也是整块替换。标记的要求同写入（各占一行、成对、唯一、顺序正确），不满足为 `error`、不写。文件删完只剩空白也不删文件（可能是用户自己建的空文件）。
- **Claude 的 `settings.json`**：八个事件里，和我们写的处理器 `{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}` 按 JSON 值相同的处理器都删掉；组的 `hooks` 因此为空时删整个组，事件数组因此为空时删这个事件，`hooks` 因此为空时删 `hooks` 键。只是命令里含 `phroura hook claude` 子串的处理器是用户的，不动。文件不删。
- **Claude 的状态栏**（`--statusline`）：`statusLine` 是只有 `type`、`command` 两个键、值恰好是 `"command"` 和 C 的对象时，删掉 `statusLine`（`delete`，pointer `/statusLine`），删除规则同 hook；值是这样、但还有别的键时不删，报 `keep`，reason `modified`。命令以 P 开头、以 S 结尾且中间非空时，变更是一项 `unwrap`，去掉两端，中间的编码字节原样保留。只含 `phroura statusline` 子串、或 P、S 被改过的，是用户的，不动、不报。文件不删。
- **agy 的 `config/hooks.json`**：`phroura` 的值等于当前版本或认得出的旧版本时整键删；否则留着，报 `/phroura` 的 `keep`、reason `modified`，不算失败。只删这个键，其他字节和原 BOM 保留，文件不删。
- **agy 的状态栏**（`--statusline`）：不另存来源，按现有对象形状撤销。对象恰好只有 `type`、`command` 两个键、值是 `command`、C 时整键删除；两值相同而对象还有其他键时，两个字符串 `unwrap` 成空串、其他键不动；命令有 P、S 包装时只 `unwrap` 原命令。原来只有两个空串的对象也按第一种删键，这是有意的：两种结果对 agy 都是“没有状态栏”。改过的 Phroura 值保留，报 `keep`、reason `modified`，文件不删。
- **Codex 的 `hooks.json`**：十个事件各自判断。事件数组末尾连续的、按 JSON 值恰好是 `{"hooks": [我们的处理器]}`（处理器含 `"timeout": 3`；`PreToolUse` 还带写入时的 `matcher`）的组，从末尾删掉：删数组的末尾不改变任何别的组和处理器的下标（ADR-0009 的信任键）。恰好是我们的组、但后面还有别的组的，不删，报一项 `keep`，reason `position`；我们的处理器和别的处理器在同一组里的，不删，报 `keep`，reason `shared`。只是命令里含 `phroura hook codex` 子串的处理器是用户的，不动、不报。事件数组因此为空时删这个事件；`hooks` 因此为空时留下空的 `"hooks": {}`（Codex 对没有 `hooks` 键的文件的行为没验证过）。撤销不改 `config.toml` 里的信任记录（helper 永不写信任状态）：以后在同一位置写回相同的处理器，Codex 可能直接认这条旧记录，也可能要重新批准；用户在 `/hooks` 里关掉过的（`enabled = false`）也留在那个位置的键上。
- **Codex 的 `config.toml`**：删掉和我们写的数组相同的顶层 `notify` 语句的整行（"相同"同写入，允许空白和单引号）。语句的行上或多行数组中间有注释的，不删，报 `keep`，reason `modified`：整行删会带走用户的注释。不是我们的 notify 不动、不报。
- **提交和弦**（`--keys`）：Claude 的 `keybindings.json`、Codex 的 `config.toml` 按上面"提交和弦"一条里的撤销规则；Codex 的同时删掉 `steer.json` 里这个文件的记录。
- **OTel**（`--otel`）：按上面"OTel"一条里的撤销规则；`stats/otel.json` 不删。
- **说明文件、pi 扩展和 Codex 规则**：删 `skills/phroura/SKILL.md`（agy 是 `config/skills/phroura/SKILL.md`；不看内容，`skills/phroura/` 是 Phroura 的目录）；删 `extensions/phroura.ts`、`rules/phroura.rules`，只在它们第一行是 Phroura 的标记时。只删普通文件（按 Lstat，不跟随链接）：路径本身是符号链接的不删，报 `keep`，reason `symlink`。删完后，`skills/phroura/`、`skills/`、`extensions/`、`rules/` 是真目录（Lstat）且因此变空的，逐个删掉（rmdir，不递归，不删符号链接，不删配置目录本身，agy 到已有的 `config/` 为止，不删 `config/`）。
- **tmux**：扫描上面三个候选配置文件，每个有标记块的文件都删块；没有块的候选文件不出现在撤销的报告里。不依赖 tmux 可执行文件。**不改正在运行的 tmux**：配置文件以外可能有设置同一选项的地方（`source-file`、插件、`/etc/tmux.conf`、运行中手动设的），helper 分不清哪些值是 Phroura 设的；已经生效的扩展按键、passthrough、剪贴板、焦点事件要等 tmux 的服务器重启才还原，界面按 `running` 提示。
- **符号链接的块文件和 JSON 文件**（`.bashrc`、`tmux.conf`、`settings.json` 等）：同写入，改链接指向的文件，保留链接。

撤销的报告：`mode` 为 `remove`，文件目标带 `remove`（实际执行的变更，含 `keep`）。删过内容为 `ok`、`changed` 为 true，action 为 `update`（改了文件）或 `delete`（删了文件）；没有可删的为 `ok`、action `none`；只剩 `keep` 的也是 `ok`，`keep` 不算失败。文件或配置目录不存在为 `skipped`；文件解析不了、标记不对、读写失败为 `error`；`--expect` 不符为 `conflict`。Codex 的 `hooks` 撤销后不再检查批准。

**变更**（ADR-0010）：`--json` 时，文件目标（kind 为 `hooks`、`statusline`、`plugin`、`keys`、`otel`、`notify`、`rules`、`docs`、`path`、`tmux`）带变更数组，`directory` 目标不带：

- check 和 dry-run 必须同时带 `add` 和 `remove`，可以是空数组，不能缺（缺了终端按无效报告处理，不会出现没有预览的"启用"）。`add` 是现在执行写入会做的变更，`remove` 是现在执行 `--remove` 会做的变更，和执行用同一个函数算出。两者互相独立，都相对于同一份变更前的文件，不是先后两步。
- apply 的报告带 `add`，remove 的报告带 `remove`，都是实际执行了的变更。
- 文件解析不了（无效 JSON、标记不对）时状态为 `error`，两个数组为空。写入方向的 `conflict`、`skipped` 只让 `add` 为空，`remove` 照常按撤销的规则算。

每项变更是一个对象：

- `op`：
  - `insert`：在变更前的第 `line` 行之前插入 text；追加到末尾时 `line` 为原行数加一。
  - `create`：新建文件，内容是 text。
  - `replace`：把第 `line` 行起的 `lines` 行换成 text（标记块的更新）；带 `pointer` 时只替换那个 JSON 值（agy 的 `/phroura`）；既没有 `line` 也没有 `pointer` 时换掉整个文件（说明文件、pi 扩展）。
  - `delete`：删掉第 `line` 行起的 `lines` 行；JSON 文件里是删掉 `pointer` 处的值，它占这些行。
  - `remove`：删掉整个文件，原有 `lines` 行。
  - `mkdir`、`rmdir`：新建、删掉目录 `path`，只随说明文件和 pi 扩展的新建、删除出现。
  - `run`：对正在运行的 tmux 执行的命令，只出现在 `add` 里。
  - `keep`：Phroura 的内容，撤销时留着不动，原因在 `reason`，位置在 `line`、`lines`、`pointer`；只出现在 `remove` 里。
  - `wrap`：把 `pointer` 处的字符串改成 `text` + 原值 + `suffix`，原值保留；只出现在 `add` 里（Claude、agy 的状态栏）。Codex 的 `keys` 目标不用 `pointer`，用 `line`：改的是那一行数组方括号里面的原值。
  - `unwrap`：把 `pointer` 处以 `text` 开头、以 `suffix` 结尾的字符串还原成中间的原值；只出现在 `remove` 里。Codex 的 `keys` 目标同 `wrap`，用 `line`。
- `line`：从 1 起的行号，按变更前的文件数。JSON 的插入点和被删的值可能在一行中间，`line` 是它所在（开始）的那行；写成一行的 JSON 文件里所有变更都在第 1 行，靠 `pointer` 区分。
- `lines`：原文件里被替换、删掉或保留的行数，按原文数，不必和 text 的行数相同。
- `pointer`：只用于 JSON 文件，插入、替换、删除或保留的值的位置（RFC 6901），比如 `/hooks/Stop/2`、`/hooks/Notification`；对象成员的键是 pointer 的最后一段。
- `path`：只用于 `mkdir`、`rmdir`，绝对路径。
- `suffix`：只用于 `wrap`、`unwrap`，Phroura 的后缀，总是给；在规范顺序里排在 `text` 后面。
- `text`：**只放 Phroura 自己的文本**（不变量 3），换行一律为 `\n`：
  - `insert`、`create`、`replace`、`run`：要写入或执行的内容，总是给。标记块、notify 行这类按行的内容是完整的行，每行以 `\n` 结尾；JSON 是值本身（不含键），首行不缩进，内层两个空格一级；`run` 是一行 POSIX shell 写法的命令，以 `tmux ` 开头，需要的参数加单引号（helper 实际执行时不经 shell，并在 `tmux` 后加 `-L default`）。
  - `delete`、`remove`：被删的内容和 Phroura 现在写的相同时才给（按行的内容去掉行尾 `\r` 后逐字节相同；JSON 按值相同，text 按上面的写法），否则不给：改过的旧块、旧版的说明文件、用户的行都不进报告。
  - `wrap`、`unwrap`：Phroura 的前缀，总是给；原值不给。
  - `keep`、`mkdir`、`rmdir` 不带 text。
- `reason`：只用于 `keep`。`position`：Codex 的组后面还有别的组，删了会改变它们的下标、让它们失去批准；`shared`：Codex 的处理器和别的处理器同组；`modified`：Codex 的 notify 语句或和弦那一行上有注释，Claude 的 `statusLine` 除了我们写的两个键还有别的，或 agy 的 `phroura` 键、状态栏值已被改过，或 Claude 的 OTel 键只有一部分对得上；`symlink`：要删的文件是符号链接。

位置和 Phroura 的文本是精确的；为插入或删除而增删的分隔逗号、缩进和换行，追加时补的结尾换行和隔开的空行，不单独列出。JSON 的删除按容器计算：同一个容器里要删的成员，中间没有留下的成员的连成一段；段前有留下的成员时，删掉从那个成员的末尾到段末尾的字节；段前没有、段后有时，删掉从段开头到下一个留下的成员开头的字节；成员全删了而容器留下（Codex 的 `hooks`）时，括号之间清空成 `{}`。删完同样用解析器重新验证，不合法或和预期的值不同就报 `error`、不写。

同一个目标里插入点相同的几项按数组顺序写入。每个文件目标的 `add`、`remove` 各最多 64 项，每项 text 最多 64 KiB；超过时这个目标报 `error`，message `too many changes`，两个数组为空。

- **变更摘要**：一个方向的变更数组按 `internal/proto` 的固定编码（字段顺序固定、不转义 HTML、没有多余空白）序列化后的 SHA-256，小写十六进制。两端用 proto 里同一个函数计算，不进报告；终端执行时经 `--expect` 传回。
- **符号链接**：文件目标的 `path` 是符号链接时另带 `resolved`，是链接最终指向的绝对路径（写入和撤销实际改的文件）；不是链接时不带。
- **终端怎么读**：`status` 仍是写入方向的状态。有要写的：`add` 非空。有能撤销的：`remove` 里有 `keep` 以外的项。已启用：`status` 为 `ok` 或 `untrusted`，且 `add` 为空。没启用过：`add` 非空、`remove` 为空。要更新：两个都非空（缺了几个事件、块过期）。`status` 为 `ok` 而两个都为空：已符合但没有能撤销的（比如用户改过的处理器，命令里还有 `phroura hook`）。
- 终端把 `text`、`path`、`resolved`、`pointer` 当作服务器给的不可信文本：校验数量和长度上限，显示前清洗控制字符和双向控制符。

```json
{"mode":"check","targets":[{"agent":"","kind":"path","path":"/home/u/.bashrc","status":"missing","action":"update","changed":false,"message":"configuration missing","add":[{"op":"insert","line":213,"text":"# >>> phroura >>>\nexport PATH=\"$HOME/.phroura/bin:$PATH\"\n# <<< phroura <<<\n"}],"remove":[]},{"agent":"","kind":"path","path":"/home/u/.zshrc","status":"skipped","action":"none","changed":false,"message":"file missing","add":[],"remove":[]}]}
```

已经启用过的 Claude 目录，撤销会删掉八个事件里的处理器（这里只列两项）、说明文件和因此变空的目录：

```json
{"mode":"check","targets":[{"agent":"claude","kind":"hooks","path":"/home/u/.claude/settings.json","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":14,"lines":10,"pointer":"/hooks/SessionStart","text":"[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"$HOME/.phroura/bin/phroura hook claude\"\n      }\n    ]\n  }\n]"},{"op":"delete","line":31,"lines":8,"pointer":"/hooks/Stop/1","text":"{\n  \"hooks\": [\n    {\n      \"type\": \"command\",\n      \"command\": \"$HOME/.phroura/bin/phroura hook claude\"\n    }\n  ]\n}"}]},{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/phroura/SKILL.md","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"remove","lines":21,"text":"…SKILL.md 的全文…"},{"op":"rmdir","path":"/home/u/.claude/skills/phroura"},{"op":"rmdir","path":"/home/u/.claude/skills"}]}]}
```

tmux 还没写入、服务器在运行，写入会追加标记块并执行三条 set：

```json
{"mode":"check","targets":[{"agent":"","kind":"tmux","path":"/home/u/.tmux.conf","status":"missing","action":"update","changed":false,"message":"configuration missing","options":["extended-keys","terminal-features","focus-events"],"running":true,"add":[{"op":"insert","line":69,"text":"# phroura:begin\n# Managed by phroura setup; this block is replaced on update.\nset -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on\nset -g mouse on\n# phroura:end\n"},{"op":"run","text":"tmux set-option -s extended-keys on"},{"op":"run","text":"tmux set-option -as terminal-features 'xterm*:extkeys'"},{"op":"run","text":"tmux set-option -g focus-events on"}],"remove":[]}]}
```

默认执行，stdout 为每个目标一行简短英文。`--check` 只检查状态；`--dry-run` 同样不写，报告将创建/更新的文件；`--remove` 撤销。`--no-hooks` 排除 hook（含 agy 的 hooks）、notify、pi 扩展和 Codex 规则目标，`--no-docs` 排除说明目标，不输出它们的条目。目标按 Claude 参数顺序（hook、说明、状态栏、插件、和弦、OTel）、Codex（hooks、notify、规则、说明、和弦、OTel）、pi（扩展、说明）、agy（hooks、说明、状态栏）输出；缺少目录只输出一条 `kind: "directory"`；然后是 PATH（`.bashrc`、`.zshrc`），tmux 目标最后输出。

`--json` 的 stdout 是一个 JSON 对象（末尾换行），即使部分目标失败也完整输出：`mode` 为 `apply` / `check` / `dry-run` / `remove`；`targets` 为数组，每项固定含 `agent`（支持 setup 的 agent，PATH 和 tmux 目标为空）、`kind`（`hooks` / `statusline` / `plugin` / `keys` / `otel` / `notify` / `rules` / `docs` / `directory` / `path` / `tmux`；`keys` 只用于 Claude 的 `keybindings.json` 和 Codex 的 `config.toml`，`otel` 只用于 Claude 的 `settings.json` 和 Codex 的 `config.toml`，`notify` 只用于 Codex 的 `config.toml`，`rules` 只用于 Codex 的 `rules/phroura.rules`）、`path`（绝对路径，tmux 目标没有已存在的配置文件且不可用时可为空）、`status`、`action`（`none` / `create` / `update` / `delete`；`delete` 只出现在撤销里）、`changed`（本次是否实际写入、删除或执行 tmux set）和英文 `message`；文件目标另有 `add`、`remove`、`resolved`（见上面的"变更"）。状态：`ok`（已符合，包括执行成功）、`missing`（文件缺少）、`outdated`（需更新）、`untrusted`（文件已是最新，但要用户在 agent 里批准才会执行；目前只有 Codex 的 `hooks`）、`conflict`、`skipped`、`error`。apply 写好 Codex 的 `hooks.json` 后状态为 `untrusted`，`changed` 为 true。check / dry-run 的 `missing`、`outdated` 不算失败；apply 成功后状态为 `ok`，保留实际执行的 action。错误或冲突同时按 §7.2 写 stderr，固定诊断不包含配置值。message 是固定英文短句的封闭集合（本节出现的这些，新增 `agy has not been run here`、`hooks.json has a phroura entry that phroura did not write`，以及提交和弦的 `ctrl+x ctrl+y is taken`、`ctrl+x is taken`、`ctrl-x is taken`、`cannot place keys in config.toml`、OTel 的 `telemetry is already configured`、`otel is already configured in config.toml`），终端可以按它区分同一状态下的不同情形，认不出的按通用说明显示，不显示原文。

```json
{"mode":"check","targets":[{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/phroura/SKILL.md","status":"missing","action":"create","changed":false,"message":"file missing","add":[{"op":"mkdir","path":"/home/u/.claude/skills"},{"op":"mkdir","path":"/home/u/.claude/skills/phroura"},{"op":"create","text":"…SKILL.md 的全文…"}],"remove":[]},{"agent":"codex","kind":"directory","path":"/home/u/.codex","status":"skipped","action":"none","changed":false,"message":"directory missing"}]}
```

tmux 目标的 agent 为空、kind 为 tmux，path 为配置绝对路径（没有已存在的配置文件且 tmux 不可用时为空），都带 `running`；仅此目标携带可选字段 options，出现时必须是 JSON 数组（不接受 null，非 tmux 目标不能带此字段），数组元素只可能为 extended-keys、terminal-features、allow-passthrough、set-clipboard、focus-events，不重复。另一个候选配置文件里也有块的，那个文件单独一个 tmux 目标，排在写入的目标之后：撤销的报告里它和写入的目标一样处理；check 和 dry-run 里它的状态为 `ok`、action `none`、message `another configuration file`、options 为空数组、`add` 为空，`remove` 照常算（界面靠它提供撤销；tmux 只读第一个存在的候选文件，这个块并不生效）。新增可选字段不升协议版本。例如：

```json
{"mode":"check","targets":[{"agent":"","kind":"tmux","path":"/home/u/.tmux.conf","status":"missing","action":"create","changed":false,"message":"file missing","options":["extended-keys","terminal-features","allow-passthrough","set-clipboard","focus-events","mouse"],"running":false,"add":[{"op":"create","text":"# phroura:begin\n# Managed by phroura setup; this block is replaced on update.\nset -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on\nset -g mouse on\n# phroura:end\n"}],"remove":[]}]}
```

Codex 的三个目标，`hooks.json` 已是最新但还没在 Codex 里批准。撤销会删掉 `SessionStart` 里的组；`Stop` 里 Phroura 的组后面还有用户自己的组，留着不动（`hooks.json` 只列这两项）：

```json
{"mode":"check","targets":[{"agent":"codex","kind":"hooks","path":"/home/u/.codex/hooks.json","status":"untrusted","action":"none","changed":false,"message":"approve in Codex /hooks","add":[],"remove":[{"op":"delete","line":3,"lines":11,"pointer":"/hooks/SessionStart","text":"[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"/home/u/.phroura/bin/phroura hook codex\",\n        \"timeout\": 3\n      }\n    ]\n  }\n]"},{"op":"keep","line":40,"lines":9,"pointer":"/hooks/Stop/0","reason":"position"}]},{"agent":"codex","kind":"notify","path":"/home/u/.codex/config.toml","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":1,"lines":1,"text":"notify = [\"/home/u/.phroura/bin/phroura\", \"hook\", \"codex\"]\n"}]},{"agent":"codex","kind":"docs","path":"/home/u/.codex/AGENTS.md","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":58,"lines":30,"text":"<!-- phroura:begin -->\n…\n<!-- phroura:end -->\n"}]}]}
```

退出码沿用 §7.3：全部成功、仅缺目录、`untrusted` 或无事可做为 `0`；任何 `error` / `conflict` 为 `1`；参数错误为 `2`（此时仅 stderr 输出用法错误，不输出 JSON）。

### 7.7 `spawn` / `join` / `children` / `close`

（ADR-0016）父 agent 派发子 agent。用法和 `codex exec` 一样：给 prompt，拿最终回复；子 agent 在用户看得见的 tmux 会话里工作。何时派发、派给谁由用户的 skill 决定。

- `spawn` 只启动：等卡片（`--wait S`，含义和全 CLI 一样，是等用户多少秒，默认 60），批准后打印 `sp_1a2b auth ph-auth-1 exec`（id、显示名、会话、模式）并退出。用户在设置里关掉了子代理时，`spawn` 和 `presets` 退出码 4，stderr 含 `sub-agents are turned off in the terminal's settings`（§5.3）：这不是拒绝了这一次，告诉用户一次、不要重试。
- `--join` 表示启动后接着等回复，等于紧跟一次 `join`，`--timeout` 传给它。
- prompt 三选一：`--prompt T`、`--prompt-file F`、`-`（读 stdin 直到 EOF）。不给或多给是用法错误。优先用 `-` 和文件。
- `--cwd` 的相对路径按工作目录解析，不给就是工作目录。布局由用户的设置决定（§5.5）。
- `--batch <文件|->`：JSON 数组，每项字段同 `agent.spawn` 的 `children`，另外可以用 `promptFile` 代替 `prompt`（相对路径按工作目录解析）。一张卡片，一次批准。每行打印一个子 agent，某一条启动失败时这一行是 `failed <name> <reason>`，退出码 1。不支持 `--join`，之后各起一个 `join`。
- 遇到 `busy`：CLI 对 `data.requestId` 调一次 `request.wait`（上限是 `--wait`）再重试一次；还是 `busy` 就报错，stderr 写明 `use --batch or retry; do not fall back to running the agent directly`。
- 用户没在 `--wait` 内处理：和别的命令一样是待处理结果（§7.2），退出码 5。之后 `phroura wait rq_7` 打印和 `spawn` 相同的行，再 `join`（`delegate`、`send` 发出的请求例外，见 §7.8 的"卡片待处理"）。`spawn --join` 的 stdout 只留给回复，这一行改走 stderr。所以退出码 5 有两种前缀：`pending rq_7`（用户还没批准，下一步 `wait`）和 `running sp_1a2b`（已经在跑，下一步 `join`）。
- `presets` 每行一个预设：`<kind> <name> <mode> <level> <description>`。之后给出现过的级别各加一行说明，没有预设时什么都不打印。agent 多半把 `delegate` 放在后台跑，结束回合前看不到"在等用户批准"那一行，要不要请用户批准只能从这里知道：
  - `auto: starts at once, without a card: do not ask the user to approve it. A card still comes up for a cwd outside this session's repository that the user has not allowed, or a send to a session the user just typed in; the command then says it is waiting for the user.`
  - `confirm: the user approves a card in the terminal before it starts; the command waits for that.`

`join` 只读 `~/.phroura/spawn/<id>/`（§6.12），不连 socket，终端离线、重连期间都能用。命令被杀不影响子 agent，再运行一次就行。

- `join` 先看目标回合的结局，再看进程：回合已正常结束且有回复就按退出码 0 返回，之后进程退出、会话被关掉都不影响，这样父 agent 被杀后再 `join` 才可靠。回合没有结局时才按进程状态（§6.12）给退出码。
- 目标回合默认是第 1 回合，也就是派发的那个任务；`starting` 时等它开始。第一版没有 `send`，后面的回合都是用户在窗格里亲手打的，`--turn N` 取第 N 回合，那个回合还没开始就等，子 agent 已结束就返回 `not_found`。`exec` 模式只有第 1 回合，别的值返回 `invalid_params`。
- `--name N` 在调用方会话的子 agent 里按显示名找。调用方的会话取自 `$TMUX` 的第三段和 socket，不调 tmux。名字重复（比如之前的已经结束）时取最新的，stderr 注明；`children --all` 才看得到别的会话的。
- `--timeout S`：省略表示不限时，`0` 表示看一眼就返回。
- **stdout 只有最终回复**，进度和提示都走 stderr，所以 `> reply.md 2> log` 和 `codex exec -o` 等价。`spawn --join` 启动后立刻向 stderr 写一行并 flush：`phroura: spawned sp_1a2b (session ph-auth-1); if this command is killed, run: phroura join sp_1a2b`。`join` 进入 `approval`、`no_signal` 时也向 stderr 写一次，让父 agent 知道该告诉用户。
- `--json` 的结果见下；`spawn --json`、`presets --json` 原样输出方法的 `result`（§7.1）。`spawn --join --json` 输出 `join` 的结果，待处理时输出待处理结果。

```jsonc
// join --json
{"id": "sp_1a2b", "state": "idle", "session": "ph-auth-1", "agentSessionId": "01a1…", "turn": 1,
 "reply": "…", "replyTruncated": false, "subagents": false, "background": false, "reason": ""}
// children --json
{"children": [{"id": "sp_1a2b", "name": "auth", "session": "ph-auth-1", "kind": "codex", "mode": "exec",
               "state": "running", "reason": "", "parent": "$3", "created": "2026-11-04T10:00:00Z"}]}
```

| 退出码 | 情形 | `reason` |
|---|---|---|
| 0 | 目标回合正常结束且有回复；`exec` 的进程以 0 退出且回复非空（§6.12 的 `result.md` 解读）；`exec` 退出码未知（§6.12）但 `result.md` 非空 | 空 |
| 1 | 进程非 0 退出，或 `result.md` 解读成错误；进程退出了或回合结束了但没有回复；回合因 API 错误结束；启动失败 | `child_error`、`child_exited`、`no_reply`、`turn_failed`、`launch_failed` |
| 4 | 用户打断或关掉了子 agent（`closed` 时 `result.md` 非空也算这里，内容可能不完整，`--json` 的 `reply` 带上它） | `interrupted`、`session_closed` |
| 5 | 超过 `--timeout` 还没结束。stdout 为空，stderr 打印 `running sp_1a2b (<原因>) - run: phroura join sp_1a2b` | `running`、`approval`、`no_signal`、`suspended` |
| 6 | id 不存在、已被清理，或回合不存在 | `not_found` |

- `approval`：`tui` 模式的 `waiting`，子 agent 多半在等用户批准，只有用户能处理；批准之后的长命令期间也是它（§6.12）。
- `no_signal`：`tui` 模式启动 60 秒后还没有 `UserPromptSubmit`（§6.12），多半卡在启动对话框、hook 没批准，或者续接的对话还开在别的窗格里，要用户去窗格里看。
- `suspended`：用户在窗格里按了 Ctrl+Z，`fg` 之后才继续。
- `running`：其余情形，包括 `starting`。
- 回合结束时子代理还没跑完（§6.12），stderr 写 `phroura: this turn ended with subagents still running; their results are not in this reply`。
- 后台任务还没结束就交付了回复（§6.12），stderr 写 `phroura: background tasks are still running; the reply may be interim, run join again for the latest`。
- `turn_failed` 时 stderr 写错误文字。`codex exec` 收到 Ctrl+C 退出码是 1、没有结果文件，和失败分不开，所以读出来是 `child_error`，不是 `interrupted`。
- `agentSessionId` 是空的（不是续接，`codex exec` 的 hook 也没批准，§6.12）时无从 `spawn --resume`，stderr 写明要装好 agent 的 hook，Codex 还要在 `/hooks` 里批准。
- `join` 期间 Codex 父 agent 的工具调用每 10 到 30 秒返回一次，它要接着轮询，每轮一次模型调用；实测约 13 秒一轮。等得久就有这个费用，`--help` 和参考 skill 写明，建议先 `spawn`，做别的事，再 `join`。
- `launch_failed` 时 stderr 提示 `the session may still start; run: phroura close <id> before spawning again`，免得跑两份。
- 退出码 1、4 时 stderr 写一行 `phroura: <reason>: <说明>`，`--json` 之外这是知道原因的唯一地方（stdout 只留给回复）。
- `reply` 和 stdout 最多 256 KiB，从解读之后的回复上截（§6.12），超出时 `replyTruncated` 为 `true`，stderr 注明。截断的记号存在事件行里，不靠比较文件大小。回复里的通道 A token 在输出前换成 `[redacted]`，同 §7.8。

`children` 列出调用方会话派发的子 agent，每行 `id 显示名 会话 状态`，用来在丢了 id 之后恢复。父会话已经没了、换了会话或者 tmux server 重启过时要 `--all`（§6.12 的"父会话"）。

`close <id>` 关掉子 agent 的会话：`tmux kill-session -t <tmuxId>`，核对 `meta.json` 的 `socket`、`tmuxId`、`created` 和当前的都一致才关，对不上返回 `not_found`；`created` 在关的那一刻由 tmux 自己再比一次（`if-shell -F`，同 §6.12 的 `replace`），核对和关闭之间 id 被别的会话复用也关不错。条件不成立时 tmux 什么都不做、照样成功，所以关完再列一次会话：原来那个（`socket`、`tmuxId`、`created` 都一致）还在就退出码 1，`tmux session is still running; it was not closed`，列不出来也按还在算。不在了（关掉了，或者在关的那一刻已经没了）才算关掉，stdout 写一行 `closed sp_1a2b (session ph-myapp-4)`（参数是名字时写名字）。结果目录留到清理。`close` 要动 tmux，沙箱里连不上时退出码 3 并说明。这几个命令都不连终端，`join`、`children` 只读文件，沙箱里也能跑。

示例：

```console
$ phroura spawn codex --preset impl --cwd ../wt/auth --name auth --join - < prompt.md > reply.md
phroura: spawned sp_1a2b (session ph-auth-1); if this command is killed, run: phroura join sp_1a2b

$ phroura spawn --batch plan.json
sp_1a2b auth ph-auth-1 exec
sp_3c4d billing ph-billing-1 exec

$ phroura join sp_3c4d --timeout 30 > reply.md
phroura: running sp_3c4d (running) - run: phroura join sp_3c4d

$ phroura children
sp_1a2b auth ph-auth-1 exited
sp_3c4d billing ph-billing-1 running
```

### 7.8 `delegate` / `send` / `await` / `show`

（ADR-0027）给父 agent 用的委派命令，建在 `agent.spawn` 和 §6.12 的结果目录上。父 agent 写一份简报：要什么结果、可以改哪些文件、用什么命令验收；拿回一个结果信封，子 agent 的**声明**和 Phroura 测得的**事实**分开放。`spawn`、`join`、`children` 保留原有的含义和输出，作为底层命令。

**委派和轮次。** 委派用（父会话，名字）寻址，父会话的认法同 `join --name`（§6.12 的"父会话"）。每一轮是一次 `agent.spawn`、一个结果目录，`meta.json` 带 `round`（从 1 起）和 `prev`（上一轮的 id）。同一父会话里名字相同、带 `round` 的目录中，最新建的（`created` 最大，相同时比 `round`）是这个委派的**当前一轮**；更早的只用来取上一轮的事实。不带 `round` 的是 `spawn` 起的子 agent，不算委派，名字照样受 §5.5 的唯一性约束。

- 一轮只看结果目录的第 1 回合，就是父 agent 发的那一条。用户在窗格里接着打的回合记为 `userTurns`，不唤醒父 agent，用 `show --turn N` 读。
- 状态：`launching`（卡片和启动）→ `working` ⇄ `needs_user` → 结束；`send` 开始下一轮。记录随 §6.11 清理，会话结束 24 小时后删除，在那之前都可以 `send`。

**简报**是文件，或用 `-` 从 stdin 读。文件以 `key: value` 行开头、并且在第一个恰好是 `---` 的行之前每个非空行都是这种形式时，那一段是头部，之后是正文；否则整个文件都是正文，所以以 Markdown 分隔线开头的正文不会被误读。头部用标准库解析，不是 YAML。未知的键、重复的单值键、不合规则的值都以退出码 2 退出：拼错的 `check` 不会被悄悄丢掉。`delegate` 查完所有简报才退出，什么都不发；stderr 每个问题一行，写明简报文件（stdin 写 `stdin`）、行号和违反的规则，超了上限的写出实际的数和上限（例如 `a.md line 4: writes has 41 patterns, at most 32; cover a directory with dir/**`），父 agent 一次改完，不用去读源码。flag 的问题以 `--writes:`、`invalid --check:` 开头。每个键都有同名的 flag，flag 优先；`--check` 可以重复，给了就整体替换头部的 `check`。

| 键 | 含义 |
|---|---|
| `preset` | `delegate` 必填。写 `impl`；名字在几个 kind 里都有时写 `codex/impl`。CLI 调 `agent.presets` 认出 kind：找不到退出码 1，`next: phroura presets`；有歧义退出码 2 |
| `name` | 默认取正文第一个 `# ` 标题的 slug（转小写，`[a-z0-9._-]` 以外的连续字符换成一个 `-`，去掉两头的 `-`，截到 32 字符），没有标题取文件名去掉扩展名后的 slug；都得不到（stdin 又没有标题）是用法错误。规则同 §5.5 的 `name`，不能以 `sp_` 开头 |
| `writes` | 可写范围，逗号分隔的 glob，相对委派的工作目录。省略就是只读 |
| `check` | 验收命令，可以重复，一行一条，`sh -c` 执行 |
| `cwd` | 委派的工作目录，默认是调用方当前的目录（在 worktree 里就是那个 worktree），相对路径按它解析；与 `worktree` 互斥 |
| `worktree` | 仅 `delegate` 可选（ADR-0091）：托管 worktree 名字，或写 `auto` 取委派的 `name`。连接终端且预设校验通过后自动制备或复用 `<主工作树>/.phroura/worktrees/<name>` 作为 `cwd`（分支名自动避让），与 `cwd` 互斥 |
| `reviews` | 复核要审的委派名，逗号分隔，1 到 8 个（ADR-0129，见下面的"复核"）。只用于 `delegate` 和复核的 `send`；与 `writes`、`cwd`、`worktree` 互斥 |

- glob 按 `/` 分段，每段是 `path.Match` 的模式，`**` 匹配任意多段（含零段），以 `/` 结尾表示整个目录。不能是绝对路径，不能有 `.`、`..` 段，最多 32 条，每条最多 256 字节。
- `check` 最多 16 条，每条一行、最多 1 KiB、没有控制字符。
- 派发后连接中断或等不到答复、无法确认结果时，CLI 在 stderr 逐项列出本次新建并保留的 worktree 路径、分支及清理命令。退出码沿用原错误的约定。
- `send` 的简报可以只有正文。写了 `writes`、`check` 就从这一轮起替换原来的；`preset` 和原来不同、写了 `name`、`cwd` 或 `worktree`，是用法错误。

**发给子 agent 的 prompt** 由 CLI 拼好再交给 `agent.spawn`，卡片上看到的就是全文（serve 照旧在最前面加 §6.12 的来源行）。正文之前一行：

```
[phroura] Delegation "chat-ready", round 1. The sender sees only your final message.
```

`send --changes` 在正文后附一段（见 `send`）。最后是固定的尾段，内容和 helper 同一个版本，只有最后一行随 `writes` 变：

```
[phroura] When you stop, begin your final message with exactly one line:
  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
then a summary of at most three sentences, a blank line, and your full report.
If you start sub-agents, background tasks or other agents, write the STATUS line only after you have their results; messages before that must not start with STATUS.
If they do not resume you when they finish, wait for them in this turn.
If you need an answer or a file outside your scope, end your turn with STATUS: question.
Do not open a question dialog: nobody who can answer it is watching.
Scope: change only internal/helper/chat_ready*.go, docs/protocol.md. Changes elsewhere are reported to the sender.
```

只读委派的最后一行是 `Scope: read-only; do not change any file. Changes are reported to the sender.`。整条 prompt 仍受 §5.5 的 120 KiB 限制，超出时退出码 2。子 agent 那边不用运行任何 Phroura 命令，所以这份约定在 `exec`、`tui` 下，有没有沙箱，对每个 harness 都成立。

**STATUS 的解析。** 对第 1 回合的回复（§6.12 解读之后的）：第一个非空行去掉开头的 `#`、`>`、`*`、`_`、`` ` `` 和空白，不分大小写匹配 `^status:\s*(done|partial|question|failed)\b`，不匹配再看最后一个非空行。摘要是 STATUS 行之后到下一个空行之前的内容（STATUS 行是最后一行时为空），合成一行，最多 600 字符，去掉控制字符和 bidi 字符。都找不到时 `claim.status` 为空。

**结算**（ADR-0125）。委派的一轮什么时候有结论，不照 §6.12"后台任务"的 60 秒，按这里的规则；回合的划分、回复的替换、"定下来"的 1 秒和进程的判断仍照 §6.12。`tui` 模式的第 1 回合（含归进它的 `continues` 唤醒）有了回复、按 §6.12 定下来之后，取第一条成立的：

| 情形 | 结论 |
|---|---|
| 最新的回复有 STATUS 行 | 结算，后台还有活也一样 |
| 没有 STATUS 行，并且最近的结束事件带 `bgWork`，或者有没结束的子代理，或者最后一个子代理在最近的结束事件之后结束、到现在还不到 10 秒 | `working`，不设时限 |
| 没有 STATUS 行，以上都不成立 | 结算，`no_report` |

- **最新的回复**：第 1 回合到此刻最后一个带回复的结束事件的回复（§6.12 的"结束"：后来的 `Stop` 替换回复）。正在跑或刚结束的一段有自己的 `turnId`，而结束事件的 `turnId` 是已经结束的前一段的，它是迟到的行，不替换回复、不结束这一段；带 `continues` 的开始，`turnId` 是已经结束的一段的，是重复的行，不重开。没有 `turnId` 的分不出来，照文件顺序算（agy 的唤醒段如此）。
- **没结束的子代理**：第 1 回合里 `phase` 为 `subagent_start` 的 `agentId`，到此刻还没有 `at` 不早于那次开始的、`agentId` 相同的 `subagent_stop`。按 `agentId` 算，同一个开始两次只算一个；`subagent_stop` 先写进文件、开始的行 `at` 不晚于它的，那次开始已经结束了（几个 hook 同时写）。"最后一个子代理结束"的时刻取各个 `agentId` 从在跑变成结束的那一行，已经结束的再来一条 `subagent_stop` 不算。最后一个结束之后 10 秒内没有开始新的一段（带 `continues` 的 `UserPromptSubmit`），就按当时的回复结算：harness 不唤醒父回合时（Codex 0.172.0 实测如此），再等也不会有新回复。10 秒按事件行的 `at` 算，是文件和当前时间的纯函数，同 §6.12 的计时。规则里不分 harness：哪个 harness 会在子代理结束后唤醒父回合，只要适配器把唤醒标成 `continues`，这一轮就等到那一段。
- **结算的时刻**：按文件里行的顺序看，表第一次给出"结算"的时刻：结束事件定下来的时刻（§6.12 的 1 秒，时间同样取到那一行为止最晚的 `at`）；第二行在等子代理时，是最后一个子代理结束满 10 秒的时刻，两者取晚的。这一刻之后的行不算进这一轮，读到它们的时候这一轮已经结算了。回复换了（后来的 `Stop`、补上回复的 notify）也从那一行重新算 1 秒，结算的时刻不早于让它成立的那一行。读的人要等这一刻再过 1 秒才当作已经结算：hook 先取 `at` 再写文件，而 hook 必须在 1 秒内结束（不变量 6），`at` 早于这一刻的行这时都已经写进文件。所以 serve、Chat 和 CLI 不论在哪一刻读、谁先写 `end.json`，只要已经过了这一刻再加 1 秒，得到的都是同一条回复和同一个结论；`end.json` 是把它记下来，见下面的"结算后不再变"。
- **从会话记录认出的结束**：第 1 回合或它最后一段续接没有结束事件（hook 丢了），按 §6.12 的"没有事件的结局"从会话记录认出已经结束时，同样过这张表：会话记录看不出 `bgWork`，按没有算，子代理照上面的规则；时刻是认出的那一次读取。续接的一段在跑时也照样读，否则丢了它的 `Stop` 这一轮就永远停在 `working`。读会话记录取回复时，第 1 回合在整个事件文件里要还是最新的回合（§6.12 的"回复"），后面有用户自己开的回合就不读，算没有回复。认出的那一刻不在事件文件里，别人复现不出来：认出之后、`end.json` 写下之前又来了这一段的结束事件，晚读的人会按事件算。只有 hook 丢了才走到这里，这是已知的限制。
- 结算之前来了不带 `continues` 的 `UserPromptSubmit`（用户在窗格里打字），或者进程退出、会话没了、回合失败、被打断：照 §6.12 以当时的结局结束，结论按结局和当时的回复算，同原来。回合失败、被打断同样要按 §6.12 定下来，1 秒内来的 `Stop` 照常把结局改成正常；被打断之后这一段又来的 `running`、`waiting` 不重开它（打断之后工具收尾的 hook）。用户打字以那一行为界，它之后的行不算，时刻是那一行的 `at`。进程退出、会话没了时，等事件文件最后一行的 `at` 过了 1 秒（还在路上的 hook 这时都写完了），按那时全部的行算结局。
- **重开**：结束之后这一段自己又来了 `running` 或 `waiting`（§6.12 的"结束"：用户的 `Stop` hook 拦下来让它接着干，或者它停下又去等批准），这一段重新打开，那个结束说过的都不算了；带 `bgWork` 的结束也一样，只要那一行是这一段自己的（`turnId` 相同，或者没有 `turnId`），不是子代理的。
- **结算后不再变**：`end.json` 记下结算的那条回复（§6.12 "事实"的 `reply`），serve 和 CLI 此后都按它算 STATUS、结论和 `subagents`，`show` 打印的也是它。之后再有回复，是用户自己的回合或者子 agent 没守约定，看会话即可，要让父 agent 知道就 `send` 下一轮。
- `exec` 模式照旧：进程退出就是结束。
- 这一节只管委派。`spawn`、`join` 没有 STATUS 约定，照 §6.12 和 §7.7。

**结论（verdict）** 由当前一轮算出，父 agent 不用自己拼：

| 结论 | 条件 |
|---|---|
| `working` | 还在启动或运行，或者第 1 回合停下了、还没有结算（见上面的"结算"） |
| `needs_user` | 第 1 回合处于 `waiting`，或 `starting` 且 `reason` 为 `no_signal`（§6.12），同一次阻塞已持续 60 秒。不是终态 |
| `done` | 声明 `done`，至少有一条 check，全部通过 |
| `claimed` | 声明 `done`，没有 check（包括 `--no-check`、check 还没跑） |
| `unmet` | 声明 `done`，有 check 没通过 |
| `partial`、`question`、`failed` | 子 agent 的声明，原样照搬，check 的结果附上 |
| `no_report` | 结算了，回复里没有 STATUS 行 |
| `no_reply` | 回合结束了，没有回复（§7.7 的 `no_reply`） |
| `interrupted` | §7.7 的 `interrupted` |
| `crashed` | §7.7 的 `child_error`、`child_exited`、`turn_failed`、`launch_failed` |
| `closed` | §7.7 的 `session_closed` |

§7.7 的 `not_found`（这一轮不存在或已被清理）不是结论，是动作错误，退出码 1。

回合的结局先于进程，同 `join`：回复已经交付的一轮，之后会话被关掉，结论也不变。文件改动和越界不改变结论，只作为标记显示：共用工作树里改动的归属不准。声明是不可信数据，只用来给这一轮贴标签，不授权任何事。

**事实**只取自结果目录的 `base.json`、`end.json`（§6.12 的"事实"）和 git，从不取自子 agent：`changed`、`outsideWrites`、`commits`、`dirtyAtStart`，以及时长、`userTurns`、`interim`（结算时最近的结束事件带 `bgWork`：子 agent 声明了 STATUS，后台还开着东西；还没结算的一轮也是 `true`）、`subagents`（第 1 回合里有子代理在结算的那条回复之后才结束，或者结算时还没结束，ADR-0125）。这一轮已经结束而 `end.json` 还没有时（终端没连着，就没有 serve），CLI 自己按同样的规则写，标 `late: true`；写不进去（沙箱）就只在内存里算。`shared` 为以下任一条件成立：调用方当前目录所在的工作树和委派的是同一个，或存在同树的别的委派；共用树里的改动可能是任何人做的。

- **同树的别的委派**：扫描所有父会话的结果目录，读不了的跳过。另一轮必须有 `round`、`base.json` 的 `root` 与本轮相同、`meta.json` 的 `writes` 非空，并且时间段 `[base.at, end.at]` 与本轮相交（含端点）；另一轮没有 `end.json` 时结束时间取现在。同一父会话、同名的所有轮次都排除。父会话按 `parentSocket`、`parent`、`serverPid`、`serverStart` 区分；缺少旧字段时按 §6.12 的兼容规则。不合法的时间或倒置的时间段不参与匹配。
- `sharedWith` 是这些轮次的委派名，去重、排序，没有时为 `[]`。`othersWrites` 是 `changed` 中不在本轮 `writes` 内、但在这些轮次任一 `writes` 内的路径，没有时为 `[]`；从 `outsideWrites` 中移除这些路径，`changed` 不变，只读轮次也如此。每条 glob 相对它自己轮次的 `cwd`，匹配前把根目录相对的路径换算到该 `cwd`。这只是范围归属标记，不能证明是谁写的。两个新字段均可选，不升协议版本。扫描和归属只读文件，不运行仓库配置的程序。

**验收命令**由报告结果的那个 CLI（`delegate`、`send`、`await`）以父 agent 的身份运行：那个 CLI 在哪里运行，它们就在哪里运行（`delegate`、`send` 要连 socket，沙箱里的 agent 多半要在沙箱外运行它们，见附录 C），工作目录是委派的 `cwd`，`sh -c <命令>`，stdin 是 `/dev/null`，环境沿用 CLI 的。终端和 serve 从不执行它们。

- 结论是 `done`、`claimed`、`unmet`、`partial`、`question`、`failed`、`no_report` 的轮次才跑。按顺序一条一条跑，前面失败了也接着跑。每条限时 5 分钟，到时杀掉整个进程组，记 `timedOut`；保留 stdout 和 stderr 合在一起的最后 40 行，去掉控制字符和 bidi 字符、TAB 换成 4 个空格之后每行最多 400 字节。
- 同一时刻只跑一组：`flock` 结果目录的上一级 `~/.phroura/spawn/`。所有父会话共用这把锁，4 核的机器上不会同时跑两套测试。没有验收命令的轮次不拿这把锁，直接写空的结果，不排在别的委派的测试后面。
- 结果原子写进这一轮的 `checks.json`（§6.12）。已经有就直接用，不重跑，除非 `await --recheck`。结果反映的是跑的那一刻的整个工作树，不只是这个委派的改动。`show` 从不跑 check，`--no-check` 跳过。

**取回。** `agent.spawn` 的结果带着调用方的等待方式（§5.5 的 `wait`），`delegate`、`send` 据此决定：

- `background`：命令一直等到结果才退出。协调者把它放进后台运行（Claude Code 的 `run_in_background`；agy 把超过 `WaitMsBeforeAsync` 的命令自动转成后台任务，ADR-0065），然后结束回合；进程退出时 harness 自己发起一个回合，不是往输入框里打的字。
- `poll`：卡片决定、启动之后就返回回执，`next: phroura await <名字>`；名册前面一行提醒 `results: run the await below when you need them; each wait costs a model turn`（只在文本输出里）。

等待的规则，`delegate`、`send`、`await` 相同：

- **负责的委派**是自己启动的，或者 `await` 点了名的。等待进程对每个负责的委派的当前一轮持有租约：只读打开它的 `meta.json`，加 `flock(LOCK_EX|LOCK_NB)`，沙箱里也能做。拿不到（别的进程持有）也照样等它。
- 每 500 毫秒按 §6.12 读一次。第一个结果出现后再等 2 秒，把同时落地的一起打印，按结束的先后排。
- **认领**：打印之前在这一轮的目录里用 `O_EXCL` 建 `announced`，建成了才打印，所以一轮只唤醒一次。同一批的结果先都建好信封、跑完 check，再逐个认领，认领完立刻打印：check 跑到一半命令被杀，不会留下认领了却没打印的结果。点了名的 `await` 例外，它要的委派只要当前一轮已经结束就打印，不管有没有认领过：那是父 agent 自己要的，不算唤醒。建不了（沙箱）时照样打印，stderr 写 `phroura: cannot mark results as read here; another wait may report it again`，退化成至少一次。
- **顺带**：同一父会话里别的委派有未认领的结果、而且没有人持有它的租约（`LOCK_EX|LOCK_NB` 拿得到，马上放掉）时，一起认领、打印。探测紧挨着认领做，在跑完 check 之后：check 期间负责的等待进程来了，就归它。有人持有就留给它，不唤醒两次。
- **needs_user**：负责的委派的同一次阻塞持续 60 秒后，等待进程返回一次，这一段的结论是 `needs_user`，结果里写明会话、只有用户能回答、请父 agent 告诉用户去看那个窗格，`next:` 是 `phroura await <名字>`。一次阻塞用进入 `waiting` 或 `no_signal` 的那一行事件的 `at` 区分；返回之前把它写进这一轮的 `needs_user` 文件，之后的等待进程看到同一个值，就不再为这次阻塞返回。读和写都在这一轮目录的 `flock(LOCK_EX)` 下做（只读打开目录，沙箱里也能加），两个等待进程不会为同一次阻塞各返回一次；写不进去（沙箱）时照样返回，退化成至少一次。父 agent 永远不能回答这类对话框。
- **quiet**（ADR-0125）：负责的委派处于"结算"表第二行的 `working`，或者第 1 回合停下过、续接的一段还在跑（它的 `Stop` 可能丢了），事件文件最后一行（任何 `via`）的 `at` 距现在满 30 分钟时，等待进程返回一次：这一段的结论仍是 `working`，退出码 5（同一次打印里还有别的结果时按那些结果，是 0），结果里加一行 `quiet`（见"输出"），`next:` 是 `phroura await <名字>`；不认领。一段安静用它开始前最后一行事件的 `e` 区分，返回之前在锁里再确认一次：这一轮还是这一段安静、还是 `working`、开关还开着，然后写进这一轮的 `quiet` 文件；锁、读写和写不进去时的退化同 `needs_user`。有了新事件、又安静满 30 分钟，再返回一次。`~/.phroura/presets.json` 的 `quietRemindOff` 为 `true` 时不为安静返回（§6.30）；文件没有、读不出、值不合格都按 `false`。30 分钟写死，用户只能开关。
- 打印完的最后是名册 `still working: a, b`（没有就是 `none`，列出这个父会话里当前一轮还没结束的委派）和 `next:` 行，每个可选的下一步一行。
- `--timeout S` 到了还没有结果：退出码 5，stdout 只有名册和 `next: phroura await <名字>`。省略表示不限时，`0` 表示看一眼就返回。

命令被杀不影响子 agent。收到这次 `agent.spawn` 的 `request.pending`（§5.4，也就是终端弹了卡片）时，stderr 为每条委派写一行 `phroura: chat-ready: waiting for the user's approval (codex/impl); if this command is killed: phroura wait rq_7`，代替 §7.2 那一行；`auto` 级不弹卡片，就没有这一行。启动后立刻写一行并 flush：`phroura: chat-ready started in ph-telescopefish-3; if this command is killed: phroura await chat-ready`。

**卡片待处理**（ADR-0077）。用户没在 `--wait` 内处理卡片时，`delegate`、`send` 打印 `pending rq_7` 和 `next: phroura wait rq_7`，退出码 5（`--json` 时输出待处理结果）。打印之前先留下交接记录：这次命令的 caller（同回执里的）和每份简报的名字、正文，按请求 ID 和父会话（§6.12 区分父会话的那几项）存进 `~/.phroura/spawn/delegate-handoffs/` 下的一个文件，0600，原子写；写不进去（比如在沙箱里）就不留。之后 `phroura wait [rq_7]` 拿到的 `agent.spawn` 结果里有委派（子项的 `meta.json` 有 `round`）时，把原命令没做完的交接做完，不按 `spawn` 的格式打印：

- 只补写 `meta.json` 的父会话（§6.12 的三段）是运行 `wait` 的会话的轮次；一个都不是时当作不是委派。
- 交接记录要和这次的父会话、请求 ID、每个子项的名字和轮次都对得上，而且不超过 24 小时，才用。`wait` 没带 ID 时不用交接记录：结果里没有请求 ID，同名同轮次的别的请求（被用户拒绝的）也可能留下了记录，认不出是哪一份。
- 每个启动了的委派写回执和 `brief.md`，同 `delegate` 启动成功之后。caller 取交接记录，没有记录时按运行 `wait` 的进程重新识别；caller 的哪一项含通道 A 的 token 就整个不写（不变量 3，交接记录里也一样）。正文只来自交接记录，没有就不写 `brief.md`。都写成了（或者早已有了）才删掉用过的交接记录，有没写成的（目录暂时写不了，或者启动了的轮次这次读不到）就留着，同一个 `wait` 再跑一次补上；没用上的随 `spawn/` 的清理在 24 小时后删掉。
- 输出同 `poll` 的回执：每个委派一段、名册和 `next: phroura await <名字>...`；启动失败的子项各是一个 `crashed` 结果。全部启动失败时退出码 1，名册照样列这个父会话别的还在做的委派；否则 0。`--json` 同 `delegate --json` 的回执。结果里失败的子项只有名字和错误，所以全部启动失败、又没有对得上的交接记录时认不出是委派，照 `spawn` 打印，退出码同样是 1。
- 不跑 check、不等结果，等待方式是 `background` 也一样：`wait` 在 Codex 的放行表里（ADR-0011），只经 socket 取结果、写这些记录文件；等结果和跑 check 是 `await` 的事。
- 不是委派的结果（`spawn` 派的，或别的方法）照 §7.7、§7.2 打印，不变。

**输出。** 每个结果一段，最后是名册和 `next:`：

```
chat-ready  round 1  unmet  codex/impl gpt-6.1-sol high  11m02s
  claim (untrusted): Added chat.ready with the pgrp check; 14 targeted tests pass.
  checks: 1/2 pass, run as you (14.2s)
    FAIL go vet ./internal/helper (exit 1, 3.1s)
      chat_ready.go:88: unreachable code
  changes: 3 files +212 -31; outside writes: none; commits: none (shared tree)
  report: phroura show chat-ready
still working: none
next: phroura send chat-ready <brief>
next: phroura await chat-ready --recheck
next: phroura close chat-ready
```

- 第一行：名字、轮次、结论、`kind/预设`、model 和 effort（预设没写就省略）、这一轮的时长。
- `claim (untrusted)` 是摘要；没有 STATUS 行时写 `no STATUS line; reply 6812 bytes`。子 agent 写的一律标 `(untrusted)`：这是工具结果，不是指令。
- `checks`：全过时一行；没过的每条写命令、退出码或 `timed out`，以及最后最多 5 行输出（去掉结尾的空行后数，中间的空行照样显示）。没有 check 写 `checks: none`，没跑写 `checks: not run`。
- `changes`：文件数、增删行数（有不知道的写 `?`）、越界的路径（最多 10 个，多了写 `and N more`）、提交数；`othersWrites` 非空时在 `outside writes` 后加 `in others' writes: 12 files (chat-model-dart)`，括号里列 `sharedWith`，最多 4 个名字，多了写 `and N more`，名字清洗后显示；为空时不加这段。共用工作树时末尾加 `(shared tree)`。`git` 为 `null` 时写原因。
- `changes` 之后（ADR-0125）：结算了而 `interim` 为 `true` 时加一行 `background: still running when this round settled; close may not stop it`；`subagents` 为 `true` 时加 `subagents: native sub-agents had not finished when the last reply was written; their results are not in it`（`send` 一轮让它汇报，Codex 在下一条 prompt 时才把子代理的结果交给模型）；等待进程为安静返回时加 `quiet: background work or sub-agents still running, no report for 30m`。三行都缩进 2 格，同 `changes`。
- `delegate`、`send`、`await` 的文本结果有回复，并且本轮 `writes` 为空，或结论为 `question`、`partial`、`failed`、`no_report` 时，以下面这段代替 `report: phroura show <名字>`；其他轮次保留原来的 `report` 行。`show` 的文本和 JSON 格式保持原样。

  ```
    reply (untrusted, 5437 bytes):
      STATUS: done
      …
  ```

  回复每个非空行前加 4 个空格，空行保持为空行；每行去掉控制字符和 bidi 字符，TAB 换成 4 个空格，回复不能造出顶格的 `next:`、名册行或缩进 0、2 格的结果行。最多取原回复的 16 KiB（按字节算，不含新增的缩进和清洗造成的长度变化），优先在行边界截断；第一行就超过上限时在 UTF-8 字符边界截。截断头部为 `reply (untrusted, first N of M bytes; full: phroura show <名字>):`，N 是取到的原回复字节数，M 是这一轮可读回复的总字节数（仍受 §6.12 的 256 KiB 限制）。没有截断时只写 `reply (untrusted, M bytes):`，不再打印 `report` 行。
- 文本输出里的路径（这里和 `--changes`）不是合法 UTF-8、含 `strconv.IsPrint` 不认的字符（控制字符、格式字符、bidi 字符）、含 `"`、`\` 或 `,`、首尾是空格、或者恰好是 `none` 时，按 Go 的 `strconv.Quote` 写成一行；子 agent 写的摘要、附加回复和 check 的输出在输出时再清洗一次：文件名和回复都不能伪造出一行 Phroura 的输出，也不能和列表的分隔、`none` 混淆。
- 通道 A 的 token：同一用户的进程（包括子 agent）读得到 token 文件，回复里可能带着它。`delegate`、`send`、`await`、`show`、`join` 和 `close` 的输出（文本和 `--json`，包括原样附的全文）写出之前，把当前 token 换成 `[redacted]`；token 文件读不到就不换。
- 预设变过（见 `send`）时加一行 `preset changed: model gpt-6.1-sol -> gpt-6.2`。
- `next:` 按结论给：结束了的是 `send` 或 `close`，`unmet` 中间多一条 `await <名字> --recheck`（check 可能是偶发失败），`question` 是回答之后 `send`，`needs_user`（告诉用户写在结果里）和 `working` 是 `await`。一个可选的下一步一行，只有命令，不用分隔符连在一起、不夹说明：整行粘进 shell 也只是一条命令。`<brief>`、`<answer-brief>` 是父 agent 要写的简报文件，其余照原样运行。一批里几个结果的 `next:` 依次列出，重复的只留一行。

`--json` 输出 `{"results": [<信封>…], "stillWorking": ["a"], "next": ["…"]}`。信封：

```jsonc
{
  "name": "chat-ready", "round": 2, "id": "sp_1a2b", "verdict": "unmet",
  "delegate": {"preset": "impl", "kind": "codex", "mode": "tui", "model": "gpt-6.1-sol", "effort": "high",
               "cwd": "/home/u/wt/telescopefish", "session": "ph-telescopefish-3",
               "delivery": "launched",          // launched：第 1 轮；resumed：续接，新开一个会话接着同一个对话
               "presetChanged": null},          // 续接时预设变了才有：[{"field": "model", "from": "gpt-6.1-sol", "to": "gpt-6.2"}]，只有指纹变了是 [{"field": "other"}]
  "claim": {"status": "done", "summary": "…", "reply": "", "replyBytes": 6812, "replyTruncated": false},   // 子 agent 写的，不可信
  "facts": {                                    // Phroura 算的，从不取自子 agent
    "startedAt": "2026-11-08T10:00:00Z", "settledAt": "2026-11-08T10:11:02Z", "seconds": 662,
    "interim": false, "subagents": false, "userTurns": 0,
    "checks": [{"cmd": "go vet ./internal/helper", "exit": 1, "seconds": 3.1, "timedOut": false, "tail": "chat_ready.go:88: unreachable code"}],
    "git": {"head": {"start": "a1b2c3d…", "end": "a1b2c3d…", "commits": 0, "rewritten": false},
            "changed": [{"path": "internal/helper/chat_ready.go", "status": "M", "added": 9, "deleted": 3}],
            "outsideWrites": [], "sharedWith": [], "othersWrites": [],
            "dirtyAtStart": ["docs/DESIGN.md"], "shared": true, "partial": false, "late": false},
    "gitError": ""
  },
  "next": ["phroura send chat-ready <brief>", "phroura await chat-ready --recheck", "phroura close chat-ready"]
}
```

- 声明和事实永远不共用字段。`claim.reply` 只在 `show --json` 里是全文；`delegate`、`send`、`await` 里是空字符串，只给 `replyBytes`，不受文本结果附加回复的规则影响；文本按上面的条件附上回复，超过上限的全文用 `show` 取。
- `facts.checks` 为 `null` 表示没跑。`facts.git` 为 `null` 时 `gitError` 说明原因：不是仓库、没有 git、没有 `base.json`。
- `changed` 的 `status` 是 `A`、`M`、`D`；路径相对工作树的根。`added`、`deleted` 不知道时（二进制文件、启动前就脏的文件）为 `null`。`dirtyAtStart` 是启动前就有未提交改动的路径。
- 还没结束的一轮（`show` 的 `working`、`needs_user`）`settledAt` 为空，`facts` 是此刻算的，`interim` 为 `true`。
- `subagents`（ADR-0125）：可省略，省略为 `false`；还没结算的一轮按此刻算。

**`delegate <简报>... [--preset P] [--name N] [--writes G] [--check C]... [--cwd D] [--worktree W] [--review R] [--wait S] [--timeout S] [--no-check] [--json]`** 开始新的委派。

- 1 到 8 份简报，一次 `agent.spawn`，一张卡片。多于一份时不能用 `--name`，`--worktree` 在多份简报时只能为 `auto`；批内各条解析出的 worktree 名字不能重复；`--cwd` 与 `--worktree` 互斥。其余 flag 对每一份都生效。`--wait` 是等卡片的秒数，规则同 `spawn`，但 `delegate`、`send` 默认取上限 600：命令多半在后台运行，用户可能一时不在。
- 若本次为 `worktree` 新建了托管工作树而 `agent.spawn` 返回错误（拒绝、过期、禁用等，不包括 `pending` 退出码 5），或单个子项启动失败，CLI 自动强删该新建的空 worktree 及对应新分支。
- 名字被这个父会话里活着的委派（当前一轮的会话还在）占着：退出码 1，`next: phroura send <名字> <brief>`，或者换个名字。被已关闭的委派占着：开始新的委派，`round` 从 1 起，stderr 警告 `replacing closed delegation <名字>`。
- 一批里某一条启动失败，那一条的结论是 `crashed`，stderr 写原因；全部失败时退出码 1。

**`send <名字> <简报> [--writes G] [--check C]... [--changes] [--reviews B] [--wait S] [--timeout S] [--no-check] [--json]`** 同一对话的下一轮：回答提问、要求修正、追加工作都用它。

- 前提：委派存在，否则退出码 1；当前一轮已经结束，还在跑就退出码 5、`next: phroura await <名字>`，不排队；当前一轮有 agent 会话 id，否则退出码 1，提示装好 agent 的 hook（Codex 还要在 `/hooks` 里批准）。
- 做法：一条 `agent.spawn` 子项，`resume` 是当前一轮的 agent 会话 id，`prev` 是当前一轮的 id，`round` 加一，kind、预设、`cwd`、`name` 沿用。终端批准后先关掉上一轮的会话再启动（§6.12 的 `replace`），因为 Codex 不打开别处开着的对话；代价是窗格换一个。上一轮的会话已经没了时直接启动。
- **幂等**：`msgKey` 是 `sha256(父会话的 socket、tmux server 的 pid、session ID、名字、基于的那一轮的 round、正文的 sha256)`（各段以 NUL 分隔）的十六进制前 32 位，随 `agent.spawn` 写进 `meta.json`。上次已经发出去了（比如 SSH 断了重跑）有两种样子，先于上面的"还在跑就退出码 5"检查，都直接打印那一轮的回执、照 `wait` 接着等，不再发一次：
  - 这个父会话里有 `prev` 是当前一轮、`msgKey` 等于以当前一轮为基准算出的键的目录；
  - 当前一轮自己就是这条消息开始的：它的 `msgKey` 等于以 `round - 1` 为基准算出的键，而且还没被认领（没有 `announced`）。已经认领说明父 agent 看过它的结果，同样的正文（比如再发一次 `continue`）是新的一轮。
- **`--changes`**：拿当前一轮的 `end.json` 和此刻的工作树比，算法同"事实"，在正文后附一段，最多 60 行，多了写 `... and N more`，不含任何叙述，复核者据此只看变化的部分：

  ```
  [phroura] Computed by Phroura, not written by the sender: since round 1 these paths changed:
  M internal/helper/chat_ready.go
  A internal/helper/chat_ready_test.go
  ```

  当前一轮没有 `end.json` 也算不出来时，退出码 1。
- **预设**：续接命令永远由终端从此刻的本机预设编译。`agent.spawn` 的结果带回当前的 `presetFp`、`model`、`effort`，和当前一轮的 `meta.json` 不同就逐项写进回执和 `presetChanged`，绝不静默。预设被删、被停用、被藏起来时 `agent.spawn` 返回 `not_found`，退出码 1，`next: phroura presets`。

**`await [<名字>...] [--timeout S] [--no-check] [--recheck] [--json]`** 等这些委派（不点名就是这个父会话的全部）里任何一个出结果，规则见"取回"。没有在跑的、也没有未认领的结果时立刻返回，只打印名册和 `next: phroura show`，退出码 0。点名的委派不存在时退出码 1。父 agent 压缩或重启之后，用 `await --timeout 0` 取出所有未读的结果。

- `--recheck`：check 偶发失败时用。必须点名，和 `--no-check` 一起用是用法错误（退出码 2）。点了名的委派当前一轮结束、要跑 check（规则同"验收命令"）时，不管有没有 `checks.json` 都再跑一遍：在这一轮目录的锁下跑，用 tmp 加 rename 替换 `checks.json`，结论按新结果算。还没结束的照常等，结束后照常跑一次。一次 `await` 对每一轮只重跑一次；顺带取回的别的委派不重跑。

**`show [<名字>] [--turn N] [--json]`** 不阻塞，不认领，不跑 check。

- 不带名字是名册：这个父会话的每个委派一行，`名字 round N 结论 kind/预设 会话`，有未认领的结果时行尾加 `unread`。`--json` 是 `{"delegations": [<不带 claim.reply 的信封>…]}`。
- 带名字是当前一轮的完整信封：文本形式先是上面那一段，空一行，再原样打印完整的回复（不可信；上限同 `join`，256 KiB）。
- `--turn N` 打印当前一轮第 N 个回合的回复（用户在窗格里打的回合），规则同 `join --turn`。

**`close <名字|id>...`** 规则同 §7.7 的 `close`，名字指委派当前一轮的会话。调用方必须是它的父会话（§6.12 的"父会话"），否则按不存在处理；`close <id>` 也查这一条。记录留着，24 小时内仍可以 `send`。名字没有找到任何同名记录时，该目标算成功，stderr 写一行 `phroura: <名字>: nothing to close (no delegation of that name here; closed ones are cleaned up)`（可能已经自动关闭并清理）。有记录但不是调用方的子会话仍按原来的不存在错误处理（名字退出码 1）；id 不存在仍是 6。一批里继续处理所有目标，退出码取第一个失败目标的退出码。关掉的里面有委派（按名字，或者 id 指的是委派）时，最后一行是 `next: phroura show`，和别的委派命令一样以 `next:` 结尾。

**复核**（ADR-0129）。简报头带 `reviews` 的委派是**复核**，名单里的委派是它的**块**。复核者是只读的委派，拿到协调者的要求、Phroura 测得的事实和各块合起来的改动，不拿 worker 的声明和回复；Phroura 再按块合成复核结论。复核本身的名字、轮次、`send`、`show`、`close`、`await` 和它自己这一轮的结论照上面的规则，这里只写不同的地方。

- **简报**：`reviews` 是逗号分隔的委派名，1 到 8 个，不重复，各合乎委派名的规则，不能是复核自己的名字。只用于 `delegate` 和复核的 `send`（在 `send` 里等同 `--reviews`）。写了 `reviews` 又写了 `writes`、`cwd`、`worktree`（或给了同名的 flag）是用法错误，退出码 2：复核只读，目录由 Phroura 定。`check` 写了就用写的；不写时，启动时取各块登记轮的 `checks` 的并集（按文本去重，按块在名单里的顺序、块内原来的顺序），超过 16 条复核不启动（见"启动没成"），请协调者自己写合起来的 check。
- **块的条件**：是这个父会话里的委派；当前一轮的 `writes` 非空；有自己的工作树，即 `base.json` 的 `root` 和调用方当前目录所在的工作树不同，同一份复核里两块的 `root` 也不同。只读的委派不能是块：审它就得给复核者看它的回复。一个块同时只能在一份待启动的复核里。名字不存在退出码 1；其余不合条件退出码 2，stderr 每块一行写明原因。
- **`delegate <简报>... --review <复核简报>`**：照常派这一批（同一张卡片），派发成功后登记一份 `reviews` 是这一批的复核。复核简报和这一批一起先查完，有问题整批都不发。复核简报必须自己写 `preset`；`--preset`、`--check` 这些 flag 只作用于块的简报。复核简报写了 `reviews` 就必须和这一批的名字一致（顺序可以不同，按这一批的顺序）。块的条件在派发前按简报查：每份简报 `writes` 非空，并且有 `worktree`（含 `--worktree auto`），或者 `cwd` 所在的工作树和调用方的不同、彼此也不同。卡片待处理时（退出码 5），复核简报随交接记录保存，之后的 `wait` 在块启动之后登记；卡片被拒绝、过期或块全部启动失败时不登记。部分块启动失败时，失败的块照样在名单里，启动时剔出。
- **`delegate <复核简报>`**：简报头写 `reviews`，单独登记一份复核，审已经在跑或已经结束的委派。必须是唯一的一份简报；和别的简报一起给是用法错误，要一起派用 `--review`。
- **登记**：复核不马上启动，先在 `~/.phroura/spawn/reviews/<登记 id>/` 写一份待启动记录（§6.12）。块在登记时的当前一轮是它的**登记轮**；协调者之后又 `send` 了这一块，登记轮就不再是当前一轮，这一块在启动时剔出（`superseded`），要审新的一轮用"复验"补进来。复核的名字被这个父会话里活着的委派或另一份待启动的复核占着，或者集成树的路径被别的 worktree 占着时，退出码 1，`next: phroura show`。登记成功后 `delegate` 照常打印这一批的回执，复核出现在名册里；等待方式是 `background` 时接着等。
- **扣着和剔出**：块的登记轮结算、要跑的 check 跑完之后，结论是 `done`、`claimed` 的**进复核**，在复核启动之前**扣着**：不算"顺带"，不点名的 `await` 不单独打印它，点名的 `await <块>` 照旧打印（那是协调者自己要的）。其余结论的块、登记轮已经不是当前一轮的块、记录已经被清理的块**剔出**：照上面的规则作为普通结果交给协调者（认领、打印、顺带都照旧），复核不等它。
- **由谁启动**：每一块都进了复核或被剔出之后启动。只由这个父会话的 CLI 推进：等待中的 `delegate`、`send`、`await`（`--timeout 0` 也算）每次读结果目录时顺带看这个父会话的待启动复核，条件满足就在登记目录里用 `O_EXCL` 建 `launched`，建成的那个进程启动它。`show` 不推进，serve 不代为启动。协调者的等待进程不在时，复核要等它下次 `await` 才启动；这期间结束的块没被认领，父会话那一行照常显示"有未读结果"（§6.5）。
- **启动的步骤**：
  1. 给进复核的块的登记轮建 `announced`，caller 是 `{"review": "<复核名>", "at": "…"}`；已经有了就不动。
  2. 一块都没进：在登记目录写 `void.json`，这一次的结果里写一行 `review auth-review: not started (no block to review: api question, store superseded)`，不启动。
  3. 建集成树（见下）。
  4. 取各棵树的指纹（见下），连同各块的登记轮、`root`、`head.start`，此刻算的 `shared`、`othersWrites`，以及集成树的结果，原子写进登记目录的 `launch.json`。
  5. 拼 prompt（见"给复核者的内容"），调 `agent.spawn`：一条只读的委派子项，名字、预设取自登记；`cwd` 是集成树，合不起来时是第一块的树；`checks` 是复核的 check，合不起来时为空。复验时带 `resume`、`prev`，同 `send`。
  6. 启动成功后，在复核这一轮的目录里写 `review.json`（`launch.json` 的内容加上登记 id，O_EXCL）、`brief.md`（复核简报的正文）和回执，stderr 写 `phroura: auth-review started in ph-proj-4 (reviewing store, api); if this command is killed: phroura await auth-review`。这个进程从此负责这一轮复核。
- **启动没成**：用户拒绝卡片、卡片过期、`policy_denied`（包括没有设备在线、预设要确认时的 cause `unattended`）、check 的并集超过 16 条、启动失败：写 `void.json`，结果里写一行 `review auth-review: not started (<原因>)`，`next: phroura delegate <review-brief>`；进了复核的块已经被认领，这一次照普通结果一起打印，协调者不会漏掉它们。这一次打印里只有这一行时，前三种退出码 4，其余退出码 1；有别的结果时照常。卡片在 `--wait` 内没处理，照"卡片待处理"留下交接记录（另带登记 id），之后的 `wait` 照 `launch.json` 写 `review.json`。抢到 `launched` 之后、写下 `review.json` 之前进程被杀：之后报告或显示复核名下的一轮时，没有 `review.json`，而登记目录里有同一父会话、同名、同轮次、已建 `launched` 的 `launch.json`，就照它补写。
- **集成树**：`<块所在仓库的主工作树>/.phroura/worktrees/<复核名>`，分离 HEAD，位置和 `info/exclude` 的规则同 ADR-0091 的托管 worktree。起点是各块 `head.start` 里其余都是它祖先的那一个。以下情形**合不起来**：各块不在同一个仓库（common dir 不同）；起点里没有这样的一个；路径被占着，而占着的不是这个复核上一轮留下、指纹没变的集成树（是的话先删掉再建）；某一块应用失败；部分克隆的仓库。
  - **取改动**：在每块自己的工作树里，用 Phroura 的临时索引文件（`GIT_INDEX_FILE`，用完删掉）做 `read-tree HEAD`、`add -A`、`write-tree`，得到树 T，再取 `diff --binary --full-index <head.start> T`。含未跟踪的文件（不含被忽略的）、删除、改名、权限位和 worker 的提交。不动块的索引、HEAD、引用和文件。
  - **应用**：`worktree add --detach --no-checkout`，再检出起点；按块在名单里的顺序 `apply --binary --intent-to-add`，结果留成未提交的改动，复核者用 `git diff` 就看得到全部，新文件也在内。某一块失败就删掉集成树。
  - **不执行仓库配置的程序**：建树、取改动、应用、取指纹的 git 命令都照 §6.12"事实"的办法跑：受控配置视图、`core.hooksPath=/dev/null`、fsmonitor 关掉、过滤器清空、`diff` 不用外部程序。仓库配置里的过滤器、hook、fsmonitor 全程都不运行。代价：LFS 这类靠过滤器的文件在集成树里是指针，合起来的 check 碰到它们会失败。
  - **合不起来时**复核者看各块自己的树：`cwd` 是第一块的树，prompt 里列出每棵树；不跑合起来的 check；结果写 `integration: failed (<原因>)`。
  - 集成树是看和测用的临时树，不是合并的结果，不从它提交。`close <复核名>` 关掉会话之后（会话已经没了也一样），集成树的指纹等于最后记下的（`review-end.json` 里的，没有就用 `launch.json` 里的），管理目录里的标记也等于 `integration.mark`，就 `worktree remove --force` 删掉；不等就留着，stderr 写 `phroura: kept <路径>: changed since the review`。
- **指纹**是一棵树此刻的完整内容：`HEAD` 的完整哈希（还没有提交时写 `unborn`），加上像"取改动"那样做出的树 T 的 id。单字节的改动、新的未跟踪文件都会改变它，被忽略的文件不算。
- **给复核者的内容**：CLI 拼好 prompt 交给 `agent.spawn`，卡片上看到的就是全文（serve 照旧在最前面加来源行）。依次是：
  1. 一行 `[phroura] Review "auth-review", round 1. The sender sees only your final message.`
  2. 复核简报的正文，原样。
  3. Phroura 生成的一段，形如下例，不放任何块的 `claim` 和回复。每块一节：工作树、起点、这一块从第 1 轮到登记轮各轮的简报正文（取自各轮的 `brief.md`，缩进 4 格），改动的文件和增删（最多 60 个，多了写 `... and N more`）、越界和 `othersWrites`，check 的结果（没过的带末尾最多 5 行），复验时另有 `since review round N:`，即上一次审到的树和此刻之间改动的路径（两棵树 T 之间的 `diff-tree -r --name-status`，最多 60 个）。携带的块（见"复验"）只写一行 `Block "auth": unchanged since review round 1 (tree …)`。最后是集成树：路径、起点、应用了哪几块，或者合不起来的原因。路径照"输出"的规则写。这一段超过 48 KiB 时写进登记目录的 `facts.md`，prompt 里只写 `[phroura] Computed by Phroura, not written by the sender or the workers: see <路径> (N bytes).`
  ```
  [phroura] Computed by Phroura, not written by the sender or the workers:

  Block "store" (round 2)
    tree: /home/u/proj/.phroura/worktrees/store
    start: a1b2c3d4e5f6
    requirements, round 1:
      # store
      Refresh tokens under the store lock. ...
    requirements, round 2:
      Fix store-1 from the review. ...
    changes: 2 files +40 -3; outside writes: none; in others' writes: none
      M internal/store/refresh.go +30 -2
      A internal/store/refresh_test.go +10 -1
    checks: 1/1 pass
    since review round 1:
      M internal/store/refresh.go

  Block "auth": unchanged since review round 1 (tree /home/u/proj/.phroura/worktrees/auth)

  Integration tree: /home/u/proj/.phroura/worktrees/auth-review (start a1b2c3d4e5f6; applied: auth, store)
  ```

  4. 固定的尾段，代替上面给 worker 的那段：

  ```
  [phroura] Review each block on its own, then how the blocks fit together. You see the sender's requirements and Phroura's measurements, not the workers' accounts of their work.
  When you stop, begin your final message with exactly one line:
    STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
  then exactly one line per block:
    REVIEW <block>: pass | fix | escalate
  then your findings, one per line, at most 10 per block and 10 across blocks:
    FINDING <block>-<n> <path>:<line> <one sentence>
    FINDING cross-<n> <path>:<line> <one sentence>
  then a blank line and your full report.
  fix: the worker can correct it within its requirements. escalate: it needs the sender's decision (a requirement is unclear or wrong, blocks conflict, the scope must change).
  Scope: read-only; do not change any file, and do not run formatters or generators that write. Changes are reported to the sender.
  ```

  只审一块时，尾段的第一句换成 `[phroura] Review the block.`，其余不变。整条 prompt 仍受 120 KiB 的限制，超出时复核不启动（"启动没成"，退出码 1）。
- **结算之后**：报告复核那一轮的 CLI，在跑 check 之前再取一次 `review.json` 里每棵树的指纹，用 `O_EXCL` 写进这一轮的 `review-end.json`；已经有了就用它。`show` 不取，没有时按此刻算、不写。
- **`REVIEW`、`FINDING` 的解析**：只看 STATUS 行（照上面的解析，但必须是第一个非空行）之后、第一个空行之前的**头部**。头部的每一行先去掉开头的 `#`、`>`、`*`、`_`、`-`、`` ` `` 和空白，以及结尾的 `` ` `` 和空白。`REVIEW <块>: pass|fix|escalate`（关键字不分大小写）是对这一块的意见，同一块两行意见不同就算解析不了。`FINDING <块>-<n> <其余>` 和 `FINDING cross-<n> <其余>` 是发现，`<块>` 必须是这一轮审的块，`<n>` 是正整数，`<其余>` 去掉控制字符和 bidi 字符后最多 300 字节。头部里别的行、名单以外的块不算数。空行之后的全文不解析：写在报告里的 `REVIEW` 行不算数。STATUS 不在第一个非空行时没有头部，各块的意见都算缺。
- **合成结论**：Phroura 按块合成，复核者的意见只是其中一项输入。

  | 块的复核结论 | 条件 |
  |---|---|
  | `excluded` | 被剔出的块（它的结果已经单独交给协调者） |
  | `escalate` | 意见缺了、解析不了或者是 `escalate`；这块的树在复核期间变了（`launch.json` 和 `review-end.json` 的指纹不同）；`launch.json` 里它的 `shared` 为真；它的 `othersWrites` 非空 |
  | `fix` | 意见是 `fix`，上一行都不成立 |
  | `pass` | 意见是 `pass`，上面都不成立 |

  每块的 `reasons` 逐条写成立的条件（`reviewer: escalate`、`no REVIEW line`、`tree changed during the review`、`shared tree`、`others' writes`）。整批另有三道门：`verdict`（复核这一轮的结论是 `done` 或 `claimed`；`unmet` 是合起来的 check 没过）、`trees`（复核看过的每棵树的指纹都没变）、`integration`（集成树建成、各块都应用了）。有一道不过，这一批里的 `pass` 一律改成 `escalate`，原因写 `gate: <门>`。整批的结论：有门不过、有块是 `escalate` 或者有跨块的发现，是 `escalate`；否则有块是 `fix`，是 `fix`；否则（审的块和携带的块全都 `pass`）是 `pass`。携带的块按 `prior` 参加这一步。复核还没结算时没有合成结论，按它自己的结论显示（`working` 等）。合成是 `review.json`、`review-end.json`、结算的回复和 `checks.json` 的纯函数，`show` 和后来的报告得到同样的结果。
- **输出**：复核的结果代替进了复核的各块各自的结果。

  ```
  auth-review  round 1  review fix  codex/audit gpt-6.1-sol xhigh  14m10s
    blocks:
      auth   pass      done, 3 files +120 -8, checks 2/2
      store  fix       done, 2 files +40 -3, checks 1/1
        store-1 internal/store/refresh.go:40 the token is written before the lock is taken (untrusted)
      api    excluded  question, reported separately
    cross: none
    integration: .phroura/worktrees/auth-review, 2 blocks applied, checks 3/3 pass
    gates: ok
    report: phroura show auth-review
  still working: api
  next: phroura send store <brief>
  next: phroura send auth-review <brief> --reviews store,api
  next: phroura close auth-review
  ```

  - 第一行同普通结果，第三列换成 `review <整批的结论>`；还没结算时照普通结果。
  - `blocks:` 每块一行：名字、复核结论、这一块登记轮的 §7.8 结论和改动、check 的摘要；不是 `pass` 的块，下一行起缩进 6 格写 `reasons`（来自复核者意见的那条不写）和发现，发现末尾标 `(untrusted)`。每块最多 10 条发现、跨块最多 10 条，多了写 `and N more`。携带的块写 `unchanged since review round N`。
  - `cross:` 跨块的发现，没有写 `none`。`integration:` 路径（相对主工作树）、应用的块数、合起来的 check 的摘要；合不起来写 `integration: failed (<原因>)`。`gates:` 全过写 `ok`，否则逐道写 `trees changed (store)`、`verdict unmet`、`integration failed`。
  - 复核的回复不附在结果里，用 `report:` 行，全文 `show <复核名>`。
  - `next:` 依次是：每个 `fix`、`escalate` 的块 `phroura send <块> <brief>`；有 `fix`、`escalate` 或 `excluded` 的块时 `phroura send <复核名> <brief> --reviews <这些块，逗号分隔>`；最后 `phroura close <复核名>`。
  - 发现和其余子 agent 写的文字一样，输出前再清洗一次，不能伪造 Phroura 的输出行。
- **`--json`**：复核的信封另有可选的 `review`，还没结算时省略；`claim`、`facts` 不变。

  ```jsonc
  "review": {
    "verdict": "fix",
    "blocks": [
      {"name": "auth", "id": "sp_9d1e…", "round": 1, "verdict": "pass", "delegation": "done", "reasons": [], "findings": []},
      {"name": "store", "id": "sp_4c7a…", "round": 2, "verdict": "fix", "delegation": "done", "reasons": ["reviewer: fix"],
       "findings": [{"id": "store-1", "text": "internal/store/refresh.go:40 the token is written before the lock is taken"}], "findingsMore": 0},
      {"name": "api", "id": "sp_0b3f…", "round": 1, "verdict": "excluded", "delegation": "question", "reasons": ["question"], "findings": []}
    ],
    "cross": [], "crossMore": 0,
    "integration": {"path": "/home/u/proj/.phroura/worktrees/auth-review", "start": "a1b2c3d…", "applied": ["auth", "store"], "error": ""},
    "gates": [{"name": "verdict", "ok": true, "detail": "done"}, {"name": "trees", "ok": true, "detail": ""}, {"name": "integration", "ok": true, "detail": ""}]
  }
  ```

  携带的块另有 `"carried": true` 和 `"since": <上次审它的复核轮次>`。`findings` 的 `text` 是清洗后的 `<其余>`，`id` 是 `<块>-<n>` 或 `cross-<n>`。
- **复验**：`send <复核名> <简报> [--reviews a,b]` 是同一个复核者的下一轮：照 `send` 的前提（复核当前一轮已经结束），但不马上启动，同样先登记，由等待进程启动（续接上一轮的对话，同 `send` 的做法）。目标不是复核（当前一轮没有 `review.json`）时给 `--reviews` 是用法错误；复核的 `send` 不接受 `--writes`、`--changes`。
  - **这一轮审哪些块**：`--reviews`（或简报头的 `reviews`）点名的块，可以是这个复核以前审过的，也可以是新的（新的要合乎块的条件）；不点名时取上一轮复核结论是 `fix`、`escalate`、`excluded` 的块。另外，以前审过、上一轮没被剔出的块，当前一轮比上次审的那一轮新，或者启动时指纹和上次记下的不同，也自动加进来审。
  - **携带的块**：以前审过、上一轮没被剔出、这一轮不审的块。它们的树照样应用进集成树，结果里保留上一轮的复核结论（`launch.json` 的 `prior`），写 `unchanged since review round N`；它们的树在复核期间变了改成 `escalate`；有门不过时和审的块一样，`pass` 改成 `escalate`，`fix` 不变。剔出的块不应用、不携带，要审就点名。
  - 每次重建集成树，合起来的 check 重新跑。幂等同 `send`：`msgKey` 记在登记里，同一父会话、同名、同轮次、同 `msgKey` 的登记已经有了就沿用，不再登记一次。
- **名册**：`show` 的名册里，待启动的复核一行 `auth-review  review pending  waiting: store, api`（`waiting` 是登记轮还没有终态的块；都有了而还没启动时写 `ready; run: phroura await`），扣着的块行尾加 `held for review auth-review`，启动了的复核照普通委派一行，结论列在结算后写 `review <整批的结论>`。名册的 `still working:` 包括待启动的复核。`--json` 的名册另有 `"pending": [{"name", "blocks", "waiting", "registered"}]`。作废的登记不列出。
- **递归**：复核者和块都不能再委派（§5.3），不变。

**退出码**（`delegate`、`send`、`await`、`show`，`--help` 里写着同一张表）：

| 码 | 含义 | 父 agent 怎么办 |
|---|---|---|
| 0 | 打印了结果，不管结论是什么（包括 `failed`、`question`、`needs_user`） | 读它 |
| 1 | 动作没做成：名字不存在、已被占用、预设找不到、`send` 的前提不满足、启动失败、集成树的路径被占着。原因在 stderr | 照 `next:` 行做 |
| 2 | 用法或简报写错了，stderr 指出是哪一行 | 改了再来 |
| 3 | 终端没连上，或沙箱挡住了 socket、tmux | 在沙箱外运行，或告诉用户 |
| 4 | 用户拒绝了卡片、卡片过期了、子代理的总开关关着、不许递归；复核的启动被拒（只有这一行结果时） | 告诉用户，不要换个办法绕开 |
| 5 | 还没有结果：`--timeout` 到了、`send` 的对象还在跑、卡片还待处理（`next: phroura wait rq_7`），或者后台久无动静的提醒（`quiet`，ADR-0125） | 照 `next:` 行做 |

每个回执和结果的最后都是 `next:` 行，一个可选的下一步一行，除了要自己写的 `<brief>`，都可以直接运行；各命令的细节在 `phroura <命令> --help` 里（每个命令各一段，退出码表共用），和 helper 同一个提交构建。`await`、`show` 只读文件、跑 git 和 check，终端离线也能用；`delegate`、`send` 要终端在线。这几个命令会在子 agent 写过的树上运行 git 和 check，所以永远不进 Codex 的放行表（ADR-0011）。

### 7.9 `browser`

`phroura browser <参数>...` 是 agent-browser 的包装（ADR-0035）：向终端要到本会话的 CDP 端点，再把参数原样交给 agent-browser。

1. 在 PATH 里找 `agent-browser`。找不到时不连终端，退出码 1，stderr 为 `phroura: unsupported: agent-browser is not installed; install it with: npm install -g agent-browser`（它连终端里的浏览器，不需要 `agent-browser install` 下载的浏览器）。
2. 唯一的参数是 `--help` 或 `-h` 时，先打印包装命令自己的说明（接管、安装、沙箱），装了 agent-browser 再执行 `agent-browser --help`，没装就以 0 退出：第 1 条不适用。没有参数，或者唯一的参数是 `--version`、`-V` 时，不连终端，直接执行 agent-browser。
3. 参数里出现 `--cdp`、`--session`、`--provider`、`-p`、`--auto-connect`、`--engine`（含 `--flag=value` 的写法；`--` 之后的不看）时是用法错误，退出码 2，stderr 写明 `phroura browser sets the browser and the session itself; drop <参数名>`：它们会让 agent-browser 连到别的浏览器或别的 daemon。
4. 调 `browser.attach`，`wait` 为 60（这个命令没有 `--wait`，参数都是 agent-browser 的）。收到 `request.pending`、待处理结果、错误时，按 §7.2、§7.3 输出和退出，与别的在线命令相同。
5. 成功后设好环境变量 `AGENT_BROWSER_CDP`（`cdpUrl`）和 `AGENT_BROWSER_SESSION`（`session`），以 `exec` 替换自身执行 agent-browser：参数、stdin、stdout、stderr 和退出码都是 agent-browser 的，helper 自己不输出任何内容。环境里原有的这两个变量被覆盖。

agent-browser 的 CLI 和 daemon 之间走 Unix socket，agent 的沙箱开着时它本身就跑不了，所以 `browser` 要在沙箱外执行；它在沙箱外执行 agent 给的内容（比如 `eval`），所以不进 Codex 的放行表（ADR-0011），由用户逐次批准或者自己加规则。`handoff` 只经 socket 和终端对话，进放行表。

### 7.10 `worktree`

（ADR-0091）在服务器上为当前仓库管理托管 Git worktree，本地以调用方身份直接运行 `git`（不走通道 A，不进 Codex 放行表）。

- `phroura worktree create <name> [--base REV] [--branch B] [--detach] [--reuse] [--json]`：经 `git rev-parse --git-common-dir` 定位主工作树（在子 worktree 里调用也不套娃），幂等地将 `/.phroura/` 写入 `<common-dir>/info/exclude`（不改 `.gitignore`），在 `<主工作树>/.phroura/worktrees/<name>` 创建 worktree（默认新分支 `wt/<name>`）。`<name>` 匹配 `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` 且不含 `..`、不以 `.` 或 `.lock` 结尾。
- `phroura worktree list [--json]`：列出所有 worktree、分支与改动数、相对仓库默认分支的 `baseAhead`/`baseBehind`，以及当前工作在各 worktree 的 Phroura tmux 会话（嵌套在 `.phroura/worktrees/` 下的 worktree 不会归到主工作树名下）。
- `phroura worktree remove <name|path> [--force] [--delete-branch] [--json]`：拒绝移除主工作树和里面套着其他 Git 仓库或 worktree 的树（子模块按 Git 的规则处理）；未传 `--force` 时，存在活跃会话或尚未开始的委派认领（`busy`）、未提交改动（`dirty`）或未合入且未推送到远端的提交（`unmerged`）时拒绝删除（退出码 1）；目标不存在返回退出码 6。`--delete-branch` 删掉原分支（受保护的主/默认分支除外），并清理空的 `.phroura/worktrees` 与 `.phroura` 目录。
- `phroura worktree path <name> [--json]`：查找并打印已存在 worktree 的路径，不存在返回退出码 6。

---

## 8. 安全考虑

| 威胁 | 应对 |
|---|---|
| 服务器上的其它用户连接 socket | `run/` 0700、socket 0600、token 认证。root 不在防御范围内。 |
| agent 被提示注入（来自仓库内容、网页、依赖包） | 影响本机的动作需要确认（下载、打开、非回环目标）；表单显示 origin；`why` 按纯文本展示；限流；活动日志留痕。 |
| 同 uid 的进程读取 secret | **不防**。隐私输入框防的是"值经过对话上下文发给模型厂商"这条意外路径。agent 想读仍然能读，对用户要说清楚这一点。 |
| agent 让值写进它指定的文件（ADR-0132） | 写进去的只有用户在卡片上亲手填的值和合规的名字，卡片显示完整路径；只写普通文件，最后一段是符号链接就拒绝，结果 0600。文件在 git 仓库里却没被忽略时卡片警告。**不防**：agent 本来就能写、读同一个文件；值落在持久的磁盘上，跟着备份走。 |
| `/dev/shm` 被抢先创建或用符号链接攻击 | §6.10 的 lstat 校验与 `O_NOFOLLOW`。 |
| 本机端口暴露到局域网 | 隧道只监听 `127.0.0.1` / `::1`。 |
| 下载的文件被执行 | 可执行类扩展名永远不自动打开，每次下载都要确认；下载的文件写上网络来源标记（`Zone.Identifier`），双击时由 Windows 照常提示。 |
| 预览页调用应用能力 | 以 `Untrusted` 页面加载，不能调用 Go 绑定；新窗口和外链交给系统浏览器。 |
| 终端输出中的恶意转义序列触发动作 | v1 不开放 OSC 通道；以后开放的条件见附录 D。 |
| 敏感值进入日志 | secret 值、剪贴板全文、token 一律不写日志。 |
| 服务器上的其它用户往 OTel 接收端灌数据（ADR-0101） | 接收端只听 `127.0.0.1`，要 Bearer token（定长比较）；token 在 0700 目录的 0600 文件里，不进 setup 的报告和任何日志。只收白名单里的事件和字段，提示词、工具参数、邮箱不落盘。**不防**：同 uid 的进程读得到 token，能伪造用量；账本只用来显示，不影响任何权限和上限。回环端口证明不了接收方是谁：服务器重启后、统计进程起来之前，别的本地服务先占了这个端口时，agent 会把 token 和事件发给它（统计进程只能重试绑定）。 |
| 被注入的 agent 操作浏览器（ADR-0035） | 默认关；每个会话要用户允许一次。调试端口不出本机，agent 只经网关看到、操作自己建的标签；网关逐条放行方法，本机文件、cookie、别的标签、前台都碰不到。局域网的 host 逐个确认，本机的服务只放行隧道的端口。用户接管期间网关关掉请求日志，密码不进 agent 的输出。**不防**：允许之后，agent 能以用户的登录状态访问公网网站（标签和预览共用 profile）；用户交还标签后，页面上的一切它都读得到；调试端口开着时，本机任何进程都能连它（只在回环上）。 |
| 被注入的 agent 派发子 agent | 启动命令只来自终端编译的预设（桌面本机的设置；手机代接、无人代接时是桌面经通道 B 发布到服务器的 `presets.json`，§5.8、§5.9），agent 只能选名字。**不防**能写 `~/.phroura` 的 agent：它改得动 `presets.json`，也换得掉 hook 每次在沙箱外执行的 `~/.phroura/bin/phroura`（ADR-0097）。无人代接只启动免确认的一批，没有回答卡片的方法，agent 冒充不了"允许"；桌面转交的内容和认领文件被伪造，只能让手机按它自己的规则处理一批，或者让卡片提前结束；默认要确认，卡片显示最终命令行；硬上限按连接计；布局和焦点不归 agent 决定。子 agent 的回复按不可信数据处理，委派的声明和事实分开放，文本里标 `(untrusted)`。委派的 check 由父 agent 自己的 CLI 在它自己的沙箱里运行，终端和 serve 从不执行；事实的 git 调用不执行仓库配置的任何程序（§6.12）。`agent.spawn` 不进 Codex 的放行表（ADR-0011），沙箱里的 agent 要经过 Codex 自己的批准。费用不防，只靠上限和界面看得见。 |
| 被注入的 agent 在仓库里放 hook、过滤器，等用户点提交 | git 的读（§6.8、§6.12）在受控配置视图里跑，不执行仓库配置的任何程序（ADR-0121），凡是自动发生的调用只走读。写（`git.run`）只由用户在 Git 标签里的点击发出，按用户自己的环境执行，hook、过滤器、签名照常运行，和用户在自己的 shell 里敲同一条命令一样：面板没有多开一个口子，也没有防住。在意的用户应该让 agent 的沙箱不能写 `.git`。通道 A 没有 git 的写，agent 不能经终端代办（ADR-0031）。作业输出可能带凭据，只显示在面板里，不进日志。抓取、拉取、推送会运行凭据助手和 `core.sshCommand`，同样只在用户点击时发生，serve 不自动 fetch。 |
| 被注入的 agent 让用户删错、改错文件（ADR-0059） | 文件的写只由用户在文件浏览和查看器里的点击、按键发出，通道 A 没有这些方法。删除先确认，确认框列出点击那一刻的名字；`fs.run` 逐项核对种类，不跟随符号链接、不跨挂载点，不删 home 和它的祖先。保存前按内容的哈希比对，变了就不写。**不防**：agent 把文件换成符号链接后，用户保存会写到链接指向的文件，查看器写明链接指向哪里；用户有权限删的东西，确认之后都删得掉，和他在 shell 里敲 `rm -rf` 一样。 |
| 用户在 Chat 里运行的命令（ADR-0134） | `shell.run` 只由用户在 Chat 的命令模式里按下运行时发出。命令模式只由用户的键入和粘贴进入，推荐、recap、撤回的排队、插入这类程序放进输入框的字即使以 `!` 开头也进不了；通道 A 没有这些方法，agent 调不到。按用户自己的环境执行，和用户在自己的 shell 里敲同一条命令一样：没有多开口子，也没有防住。日志不记命令、目录和输出。**不防**：历史和转述时存下的输出落在磁盘上（0600），同 uid 的进程读得到，和 shell 的历史文件一样；输出里有凭据时转述照样填进输入框，发不发由用户决定；手机的钥匙因此更直接地等于一个 shell（ADR-0047 第 6 条）。不在沙箱里的 agent 能写 `history.jsonl`，补全的“用过的命令”里可能有它放进去的命令，补全只插入、不运行，由用户决定。 |

---

## 附录 A：完整交互示例

agent 运行 `phroura secret request OPENAI_API_KEY --why "跑 embedding 测试"`，用户在 20 秒后填写：

```jsonc
→ {"jsonrpc":"2.0","id":0,"method":"hello","params":{"protocol":1,"helper":"0.1.0","token":"q3V…","origin":{"pid":48211,"cwd":"/home/u/proj","tmux":{"pane":"%3","socket":"/tmp/tmux-1000/default"},"tab":null,"agent":{"kind":"claude","name":"claude","pid":47002,"cwd":"/home/u/proj"},"via":"cli"}}}
← {"jsonrpc":"2.0","id":0,"result":{"protocol":1,"terminal":"0.1.0","methods":["…"],"session":{"name":"ph-web-1","tab":"t_2","visible":false}}}
→ {"jsonrpc":"2.0","id":1,"method":"secret.request","params":{"names":["OPENAI_API_KEY"],"why":"跑 embedding 测试","wait":60}}
← {"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_7","kind":"input","method":"secret.request"}}
   …… 用户切到 ph-web-1，看到表单，填写并提交 ……
← {"jsonrpc":"2.0","id":1,"result":{"requestId":"rq_7","secrets":[{"name":"OPENAI_API_KEY","scope":"ph-web-1","path":"/dev/shm/phroura-1000/secrets/ph-web-1/OPENAI_API_KEY","expiresAt":"2026-11-01T20:30:00Z"}],"usage":"phroura secret run OPENAI_API_KEY -- <command>"}}
```

如果用户 60 秒内没有处理，最后一条变为：

```jsonc
← {"jsonrpc":"2.0","id":1,"result":{"pending":true,"requestId":"rq_7"}}
```

之后 agent 运行 `phroura wait rq_7` 继续等待。

非回环预览、取回结果和取消的消息示例：

```jsonc
→ {"jsonrpc":"2.0","id":1,"method":"preview.open","params":{"url":"http://example.com/","wait":0}}
← {"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_8","kind":"confirm","method":"preview.open"}}
← {"jsonrpc":"2.0","id":1,"result":{"pending":true,"requestId":"rq_8"}}
→ {"jsonrpc":"2.0","id":2,"method":"request.wait","params":{"requestId":"rq_8","timeout":60}}
← {"jsonrpc":"2.0","id":2,"result":{"previewId":"pv_4","localUrl":"http://example.com/","tunnel":null,"warnings":[]}}
→ {"jsonrpc":"2.0","id":3,"method":"request.cancel","params":{"requestId":"rq_8"}}
← {"jsonrpc":"2.0","id":3,"result":{}}
```

---

## 附录 B：hook 配置

`phroura setup` 会写入这些配置，目标目录和合并规则见 §7.6。

### Claude Code（`~/.claude/settings.json`）

```json
{
  "hooks": {
    "SessionStart":      [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "UserPromptSubmit":  [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "PermissionRequest": [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "PostToolUse":       [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "Notification":      [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "Stop":              [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "StopFailure":       [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}],
    "SessionEnd":        [{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}]
  }
}
```

各事件的 hook 输入都带 `session_id`、`transcript_path`、`cwd`、`hook_event_name`，分别填进 `agent.sessionId`、`agent.transcriptPath`、`agent.cwd`，`agent.kind` 为 `claude`。

| hook 事件 | state | 说明 |
|---|---|---|
| `SessionStart` | `idle` | 附带 `agent.sessionId`、`transcriptPath`、`cwd`，用于建立 tmux 会话与 Claude 会话的对应关系。hook 输入的 `model` 是字符串时填进 `agent.model`：只有 `source` 为 `startup` 时才有，`clear`、`resume` 不带（2.1.322 实测），思考强度都不带 |
| `UserPromptSubmit` | `running` | |
| `PermissionRequest` | `waiting` | 提示框上屏前 310–410 ms 发（S10），`Notification` 要晚约 6 秒，Chat 靠它在框出现之前停发（ADR-0023）。不带 `message`。这个 hook 的 stdout 能替用户批准或拒绝：helper 什么都不输出，等于不做决定，框照常出现（不变量 6）。bypass 模式下提问框也发；子代理的也发，框开在同一个 TUI 里 |
| `PostToolUse` | `running` | 用户批准权限后，没有其它事件能把状态切回 running，靠它纠正 |
| `Notification` | `waiting` | `message` 取 hook 输入里的 `message`。按 `notification_type`：`idle_prompt`（回复完约 60 秒没有输入）为 `idle`；`permission_prompt`、`elicitation_dialog`、`elicitation_url_dialog`、`agent_needs_input` 为 `waiting`；其余取值（`auth_success`、`agent_completed`、`quota_*` 等）不发。没有这个字段的旧版本一律 `waiting`，只有 `message` 恰好是 `Claude is waiting for your input` 时为 `idle`。提问框（AskUserQuestion）在 bypass 模式下也有，事件是 `permission_prompt`，弹出约 6 秒后才发（2.1.319 实测） |
| `Stop` | `idle` | 带 `turnEnd: true`，`message` 取 `last_assistant_message`（原始 Markdown）。`background_tasks` 是这一刻还在后台跑的任务（2.1.322 实测只列在跑的，`status` 都是 `running`）：`status` 是 `running` 或没有这个字段的项，按 `type` 数进 `background` 的 `subagents`（`subagent`）、`workflows`（`workflow`）、`other`（别的取值），一个都没有就不带 `background`。每个后台任务结束都会带来一个新回合和新的 `Stop`，所以空闲时最近一个 `Stop` 的数总是当前的（S21） |
| `StopFailure` | `idle` | 带 `turnEnd: true`，`message` 同上。回合因 API 错误结束时只有它，没有 `Stop`；`error` 是错误类别，`last_assistant_message` 是错误文字 |
| `SessionEnd` | `ended` | `reason` 为 `clear`、`resume` 时不发：这是 `/clear`、`/resume` 在同一个进程里换对话，紧接着就有带新记录的 `SessionStart`，报 `ended` 会让终端以为 agent 退出了（2.1.322 实测） |

带 `agent_id` 的是子代理的事件（直接分派的和工作流里的都是，ADR-0044）：`session_id`、`transcript_path` 是父会话的，别的字段和父会话的事件一样。只有结果是 `waiting` 的才发（`PermissionRequest` 和上表里算 `waiting` 的 `Notification`），框开在父会话的 TUI 里，`agent.transcriptPath` 照常带。其余的不发：子代理的 `PostToolUse` 不是父回合在跑；子代理因 API 错误结束时发的是它的 `StopFailure`，不是父回合结束。父回合 `Stop` 之后后台的子代理还在跑时，会话是 `idle`；用户批准了子代理的框之后，没有 hook 把状态切回去，靠 Claude 自己记的状态变成 `busy`（§6.5，ADR-0034）。每个后台任务结束时客户端都会自己提交一条通知开新回合，所以最后总有一个父会话的 `Stop`（S21）。

用了 `CLAUDE_CONFIG_DIR` 或者有多个配置目录（账号切换工具的各个槽位）时，Claude Code 读的是 `<配置目录>/settings.json`，所以每个目录各写一份（ADR-0006）。

`--keys`（ADR-0098）另在 `<配置目录>/keybindings.json` 里加一个绑定，让 Chat 在 Claude 运行中也能插话（§6.20）。`keybindings.json` 也按配置目录各一份，Claude 热加载它：

```json
{"bindings": [{"context": "Chat", "bindings": {"ctrl+x ctrl+y": "chat:queueSubmit"}}]}
```

### Codex（`~/.codex/hooks.json` 和 `~/.codex/config.toml`）

设了 `CODEX_HOME` 时写进那个目录。`hooks.json` 只在各事件数组末尾追加（§7.6）：

```json
{
  "hooks": {
    "SessionStart":      [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "UserPromptSubmit":  [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "PermissionRequest": [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "PostToolUse":       [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "Stop":              [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "Interrupt":         [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "SessionEnd":        [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "SubagentStart":     [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "SubagentStop":      [{"hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}],
    "PreToolUse":        [{"matcher": "^request_user_input$", "hooks": [{"type": "command", "command": "/home/u/.phroura/bin/phroura hook codex", "timeout": 3}]}]
  }
}
```

用户要在 Codex 里批准一次（启动时的 "Trust all and continue"，或 `/hooks` 里逐个事件按 `t`），批准之前一个都不执行。hook JSON 从 stdin 传入，各事件都带 `session_id`、`transcript_path`、`cwd`、`hook_event_name`，分别填进 `agent.sessionId`、`agent.transcriptPath`、`agent.cwd`，`agent.kind` 为 `codex`。`session_id` 就是 notify 的 `thread-id` 和会话记录（rollout）的 id。

| hook 事件 | state | 说明 |
|---|---|---|
| `SessionStart` | `idle` | 不在 TUI 启动时发，而在第一回合的 `UserPromptSubmit` 前一刻 |
| `UserPromptSubmit` | `running` | |
| `PermissionRequest` | `waiting` | 不带 `message`：hook 输入里只有命令原文和模型写的理由 |
| `PreToolUse`（`matcher` 只选 `request_user_input`） | `waiting` | 提问框没有 `PermissionRequest`，只有它（ADR-0017，实测见 `spikes/07-spawn`）。不带 `message`。别的工具不发：实测 `matcher` 挡住了，手写的宽 `matcher` 由 `tool_name` 再挡一次。答完 `PostToolUse` 回到 running，按 Esc 是 `Interrupt`。`codex exec` 里工具立刻报错，约 30 毫秒后就是 `PostToolUse` |
| `PostToolUse` | `running` | 批准后靠它回到 running |
| `Stop` | `idle` | 带 `turnEnd: true`，`message` 取 `last_assistant_message` |
| `Interrupt` | `idle` | 按 Esc 或拒绝批准时只有它，没有 `Stop`。回合因 API 错误结束时它和 `Stop` 都没有，只有会话记录里的 `task_complete` 带 `error` |
| `SessionEnd` | `ended` | |

第一回合之前（0.170.0 实测，S30）：没有记录文件，也没有 hook，屏幕是唯一知道当前型号的地方。`/model <id> --reasoning=<等级>` 照样生效，TUI 在对话区写一行 `• Model changed to <id> <等级> for this session only`，下一回合的请求和记录（`turn_context`、`thread_settings_applied`）用新的值；型号不可用、等级不适用时写一行 `■ …`，什么都不变。输入框下面隔一个空行是状态行，默认是 `<显示名> <等级> · <目录>`（`[tui] status_line` 的 `model-with-reasoning` 加目录，第一回合之后末尾多一段对话标题），显示名是模型目录的 `display_name`，切换后立刻跟着变。用户可以从 `status_line` 里去掉 `model-with-reasoning`，这时屏幕上没有型号。速度不是标准时等级后面多一个词（S37）：`priority` 写成 `fast`，`ultrafast`、`flex` 原样，如 `GPT-6.2-Sol high fast · <目录>`；`/model <id> --reasoning=<等级> --speed=<档位>` 第一回合前后都生效，提示行写 `• Model changed to <id> <等级> <档位> for this session only`（`priority` 同样写成 `fast`），档位不可用时写 `■ Speed '<档位>' is unavailable for <id>. Available: …`，什么都不变。serve 在第一条消息之前从这一行读当前型号（§6.16）。

带 `agent_id` 的是子代理的事件，`session_id` 是父会话的：除 `PermissionRequest`、`PreToolUse` 外都不发，否则父会话会在子代理跑完后停在 running。这两个等待事件省略 `agent.transcriptPath`，因为原路径指向子代理的记录，父会话的 Chat 应继续读取父会话的记录。`SubagentStart`、`SubagentStop` 不发，只写进派发的结果目录（§6.12）。其他事件不发。加了这两个事件之后，已批准七个事件的用户要在 `/hooks` 里再批准一次，批准之前 setup 报 `untrusted`；已有的七个处理器位置不变，信任不受影响。`PreToolUse` 同样要再批准一次，原有九个的信任不变。

`config.toml` 里的 notify 保留，hooks 被批准之前回合结束只有它报：

```toml
notify = ["/home/u/.phroura/bin/phroura", "hook", "codex"]
```

`--keys`（ADR-0098）另在 `config.toml` 里给输入框加两个提交和弦，保留默认的回车和 Tab。Codex 只在启动时读它，写入之前就在跑的要重开（§6.5 的 `steer`）：

```toml
[tui.keymap.composer]
submit = ["enter", "ctrl-x ctrl-y"]
queue = ["tab", "ctrl-x ctrl-t"]
```

事件 JSON 里 `type` 为 `agent-turn-complete` 的映射为带 `turnEnd: true` 的 `idle`，`message` 取 `last-assistant-message`，`agent` 取 `{"kind": "codex", "sessionId": <thread-id>, "cwd": <cwd>}`（字段名是连字符的 `thread-id`）；其他 `type` 不发。hooks 批准后两者都会报回合结束（`Stop` 先到），终端按幂等处理。Codex 存下会话标题之前的每个回合（通常只有第一回合），还有一条生成标题的内部线程的 notify，`thread-id` 不同、没有记录文件，可能在主回合等批准时就到。hooks 批准后它被终端忽略（§5.5 `session.status`，它和 hook 来自同一个 Codex 进程）；只靠 notify 时，终端记下的会话 id 可能短暂变成它，下一条 notify 恢复（ADR-0009）。

### pi

pi 没有 shell 命令形式的 hook，只有进程内的 TS 扩展。`phroura setup` 把 Phroura 的扩展写进 `<pi 配置目录>/extensions/phroura.ts`（§7.6），设了 `PI_CODING_AGENT_DIR` 时写进那个目录。扩展订阅下表的事件，每个事件起一个分离的子进程 `<home>/.phroura/bin/phroura hook pi '<信封>'`，不等它结束，错误一律吞掉，不影响 agent。只在 `ctx.mode` 为 `"tui"` 时上报，helper 收到别的 `mode` 也什么都不发。信封由 Phroura 定义（不是 pi 的事件原样）：

```jsonc
{
  "event": "agent_settled",     // pi 的事件名
  "mode": "tui",                // ctx.mode
  "sessionId": "01a19c9d-1766-75ab-a86b-f21ddd0dc837",  // ctx.sessionManager.getSessionId()
  "sessionFile": "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_01a19c9d-1766-75ab-a86b-f21ddd0dc837.jsonl",  // getSessionFile()，临时会话没有
  "cwd": "/home/u/proj",        // ctx.cwd
  "reason": "quit",             // 可选，session_start / session_shutdown 的 reason
  "idle": true                  // 可选，ui_prompt_end 时的 ctx.isIdle()
}
```

`sessionId`、`sessionFile`、`cwd` 分别填进 `agent.sessionId`、`agent.transcriptPath`、`agent.cwd`，`agent.kind` 为 `pi`。不认识的字段忽略。

| 事件 | state | 说明 |
|---|---|---|
| `session_start` | `idle` | 启动、`/new`、`/resume`、`/fork` 后都会触发，带新会话的 `sessionId` |
| `agent_start` | `running` | |
| `agent_settled` | `idle` | 带 `turnEnd: true`。`agent_end` 之后 pi 还可能自动重试、压缩或接着跑排队的消息，`agent_settled` 才是真的停下 |
| `ui_prompt_start` | `waiting` | 扩展弹出的选择、确认、输入框 |
| `ui_prompt_end` | `idle` 为真时 `idle`，否则 `running` | |
| `session_shutdown` | `ended` | 只在 `reason` 为 `quit` 时；`reload`、`new`、`resume`、`fork` 之后紧接着有 `session_start`，不发 |

其他事件不发。`agent_settled` 要 pi 0.80.4 以上，`ui_prompt_*` 要 0.84.4 以上，更旧的 pi 不会触发它们。

**Chat 扩展接口（ADR-0072）。** 只有 tmux 中的持久 TUI 会话启用。扩展在 `~/.phroura/run/pi/<pid>.sock` 接受本机调用，目录 0700、socket 0600。每次连接用一行 UTF-8 JSON 请求和一行 JSON 回复，最大请求 2 MiB，有读写时限。serve 验证对端 PID 和用户。`{ "version": 1, "op": "state", "pane": "%2" }` 返回 `version`、`state`、`pid`、`pane`、`sessionId`、`transcriptPath`、`leaf` 和 `generation`，空闲且有 TUI 草稿时另有 `draft: true`。`pane` 在按 PID 读取状态时可省略。`send` 带上前次读取的 `pane`、`sessionId`、`leaf` 和 `generation`，以及 `text`。扩展执行前重新校验这些字段。状态空闲且观察到对应用户消息时返回 `{ "version": 1, "sent": true }`，其他情况带 `reason`（`running`、`waiting`、`draft`、`busy`、`conversation` 或 `unknown`）。普通 hook 和这个接口各自独立。重载、换会话或退出时释放旧 socket，重新加载后使用新的 `generation`。

模型选择（ADR-0079）在同一接口上增加两种可选操作，均需 `pane` 和 `transcriptPath`。旧扩展收到这两种操作时返回 `unknown`。

- `models` 返回 §6.16 的 `current`、`models`、`binding`。给 `currentOnly: true` 时跳过目录。扩展只列出 Pi 当前 scope 里的模型及各自支持的强度，并优先保留当前模型。未设 scope 时列可用模型。目录条目累计最多 192 KiB，完整回复上限为 256 KiB。
- `model` 带上上次读取的 `binding`、目标 `model` 和可选的 `effort`。扩展将本次的 PID、pane、sessionId、记录路径、加载代次、活动叶节点、当前模型和强度的摘要与 `binding` 比较。摘要不匹配或选项已经不在目录内时返回 `changed`。切模型和发文字共用窗格锁，也检查空闲、未决消息和 TUI 草稿。Pi 确认后按 §6.23 返回实际选择。模型已变更但后续步骤超时时结果为 `unknown`，终端重新读取。

### agy（Antigravity CLI，`~/.gemini/config/hooks.json`）

| agent | hook 来源 | 最低版本 |
|---|---|---|
| agy（`agy`） | `config/hooks.json` 的具名 `phroura` 键；可选状态栏另写 `antigravity-cli/settings.json` | 1.5.4（载荷开始带 `hookEventName`）；setup 不探测版本 |

Gemini CLI（`gemini`）仍只识别，与 agy 是两个产品，不安装这些目标；两者虽然共用 `~/.gemini`，agy 的目标只在 `config/`、`antigravity-cli/` 下。

```json
{
  "phroura": {
    "PreInvocation": [{"type": "command", "command": "{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }", "timeout": 3}],
    "Stop": [{"type": "command", "command": "{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }", "timeout": 3}]
  }
}
```

命令由 `sh -c` 执行，`{}` 是 shell 的 `printf` 打印，helper 不存在时也照样打印；`phroura hook agy` 本身无 stdout、退出码 0、1 秒内结束。只订阅上述两个事件，映射见 §5.5，stdin 字段、presence 锁过滤子 agent 的规则见 §7.5；派发出来的 agy 也只靠这两个事件分回合，回复和接续靠读记录补全（§6.12，ADR-0065），不另加订阅；没有 Codex 那样的信任步骤。不要把这段放进 Gemini CLI 或 Antigravity 桌面版的配置。

---

### OpenCode（`<配置目录>/plugins/phroura/tui.js`）

`phroura setup --agent opencode` 安装的 TUI 插件（ADR-0071），OpenCode 2.x 自己发现它。不发 hook，只在 tmux 里的 TUI 启用（要有 `TMUX_PANE`、`TMUX`）。插件在 `~/.phroura/run/opencode/<pid>.sock` 接受本机调用：目录是当前用户的、0700，否则不监听；socket 0600。serve 校验对端的 PID 和用户，PID 要等于文件名里的 pid 和窗格前台的 OpenCode 进程。每次连接一个请求，不合规的请求直接断开：

- 一个字节 `0`：回一行 JSON，`version`（1）、`pid`、`pane`、`tmux`（tmux server 的 socket 路径）。TUI 打开着会话时有 `sessionID` 和 `state`：有待批准的权限或表单是 `waiting`，否则是 OpenCode 的 `idle`、`running`。首页按 §6.5 的条件给 `state: "idle"`，没有 `sessionID`（ADR-0076）；插件另外要够得着提交：TUI 的命令里有 `prompt.submit`、能按 ID 读会话，否则首页不给 `state`。
- 一个字节 `1`：同上，另带 `serverPID`、`serverVersion`，插件经自己的客户端问 OpenCode 服务得来。
- 一个字节 `2`，后跟一行 UTF-8 JSON `{"text": "…"}`、以 `\n` 结束，最多 2 MiB：在首页提交第一条消息（§6.20，ADR-0076）。插件重查路由是 `home`、按键层是 `base`、有焦点输入框，不满足回 `{"version": 1, "sent": false, "reason": "changed"}`；满足就替换焦点输入框的文字、执行 TUI 的 `prompt.submit`，等路由变成这次提交新建的会话（会话的 `time.created` 不早于提交前 1 秒），最多 2 秒：切过去了回 `{"version": 1, "sent": true, "sessionID": "ses_…"}`；切到的是更早建的会话（用户这期间自己打开的）、超时或出错回 `{"version": 1, "sent": false, "reason": "unknown"}`。

支持模型选择的插件在操作 0、1 的回复中带 `modelBridge: true`（ADR-0079）。旧插件省略该字段，原有会话的发送照旧。

- 操作字节 `3` 后跟一行 UTF-8 JSON，例如 `{"sessionID":"ses_…","currentOnly":true}`。首页省略 `sessionID`。插件核对当前路由，返回 `version:1` 和 §6.16 的 `current`、`binding`、`models`。绑定包含 TUI 进程、tmux socket、窗格、会话、项目位置、模型和变体。首页在插件能换型号时给完整目录，否则只含当前型号；能换型号指 TUI 的命令里有 `model.cycle_recent` 和 `model.cycle_recent_reverse`，并且 OpenCode 状态目录（`$XDG_STATE_HOME/opencode`，未设时 `~/.local/state/opencode`）下的 `model.json` 不存在，或是不超过 256 KiB、内容为带 `recent` 数组的对象的普通文件（文件位置上是链接不算；目录照 OpenCode 自己的方式解析，跟随目录链接）（ADR-0080）。`currentOnly` 使目录为空数组，`current` 照样带上目录里的名字（目录还在载入时没有）。目录从 TUI 的当前项目缓存投影，先放当前型号（目录里已经没有它也列），至多 512 项，选项的 JSON 合计最多 384 KiB。回复失败时给 `reason`。已有会话的 helper 另外从绑定的回环服务读持久模型，与 TUI 当前值核对。服务端的 `variant:"default"` 与插件的空变体都表示模型默认。
- 操作字节 `4` 后跟一行 UTF-8 JSON。请求带上一次读到的 `binding` 和 `currentOnly:true`。改变当前模型的变体时给 `model` 和可选的 `effort`，省略 `effort` 恢复默认。首页的 `model` 可以是目录里的另一个型号：目标已在 `model.json` 的 `recent` 里就只轮换；不在就把它放到 `recent` 最前（去重，最多 10 项，保留文件里的其它字段和权限），写到独占创建的临时文件后改名，写出来会超过 256 KiB、任何一步失败或改名前已过时限都不替换、回 `unknown`，然后等 60 ms。替换之后没转到时，目标仍留在 `recent` 最前。按 TUI 目录过滤后的 `recent` 算两个方向里步数少的一个，执行 `model.cycle_recent` 或 `model.cycle_recent_reverse`，每一步核对当前型号落在预期位置，不对就等 100 ms 从当前位置重算；从收到请求起 1.5 秒内（包括写文件和等每条命令返回）到达后设变体并读回，到不了回 `unknown`。首页另接受 `nativeMenu:true`，插件在本 TUI 执行 `model.list` 并确认模型对话框已经打开。首页操作检查输入框焦点、路由和绑定。成功回 `version:1`、`sent:true`，变体修改同时返回实际 `current`。失败回 `reason`。已有会话的修改由 helper 持窗格锁，通过已验证的回环服务调用 `POST /api/session/{id}/model`。同型号切变体时，收到 204 并读回持久值后，helper 还可用操作 4 带 `sessionID` 同步 TUI 中的同一变体。插件核对这条会话空闲且原选择仍符合绑定，保留期间出现的其它选择。helper 最后重读服务端和 TUI，两边都达到目标才确认。两端不一致时，目标等于 TUI 当前的选择且绑定相符，helper 照同样的步骤把它写进服务端（ADR-0080）；为此 helper 先做不带目录的读取，TUI 的目录还在载入时也能采用。

插件对操作 0、1 的连接限时 1.5 秒，操作 2–4 限时 3 秒。操作 3、4 的请求最多 8 KiB，helper 的插件调用限时 2 秒。文字和模型服务凭据不进插件日志。

## 附录 C：给 agent 的说明（skill / AGENTS.md）要点

`phroura setup` 会安装这些说明（§7.6）。要点：

- **先探测**：`phroura ping` 退出码为 3 表示不在 Phroura 中，后续静默跳过所有 `phroura` 命令，不要报错打扰用户。例外是 stderr 说 socket 被拦（`operation not permitted`）：那是 agent 的沙箱拦住了，要在沙箱外重跑（§5.1）。
- **启动 dev server 后**：`phroura preview <端口> --port-wait 30`。
- **改完 UI 后**：`phroura screenshot`，再读取返回路径的图片自查效果。
- **需要密钥时**：`phroura secret request NAME --why "…"`，用 `phroura secret run NAME -- <cmd>` 使用；**不要 cat、echo、打印 secret 文件**。程序从文件读密钥（`.env` 之类）时加 `--file PATH`，值按 `NAME=value` 合并写进那个文件、权限 600，不要给用户一段 heredoc 让用户自己跑（ADR-0132）。
- **命令被超时杀掉时**：从输出中找 requestId，运行 `phroura wait <id>`；找不到 ID 就直接运行 `phroura wait`。
- **让用户看某处代码或变更时**：`phroura open file:line` / `phroura diff`；已经提交了就用 `phroura diff --commit HEAD`。
- **长任务完成或失败时**：`phroura notify`。
- **要操作网页时**（点、填、读页面结构、等结果）：`phroura browser <agent-browser 的命令>`，用法同 agent-browser（`phroura browser open <url>`、`snapshot -i`、`click @e2`……），要先装 agent-browser。命令细节读 `agent-browser skills get core`（只打印文字），但命令一律经 `phroura browser` 执行；指南里讲 `--session`、`agent-browser install`、`close` 和 auth vault 的不照做：会话名和浏览器由 Phroura 管，登录交给用户（`phroura handoff`）。标签开在用户的右栏里，和用户的预览共用登录状态；服务器上的端口照常写（`http://localhost:5173`）。遇到登录、验证码或该由用户决定的步骤，`phroura handoff --why "…"` 请用户接管，返回后接着做；命令报 `the user has control of this tab` 也是在等用户，不要绕开。`phroura browser` 要在沙箱外执行，不在放行表里，由用户批准（§7.9）。浏览器控制默认关，报 `turned off` 时告诉用户可以在终端的设置里打开。
- **要用户复制一段文本时**（命令、连接串）：`phroura copy` 把它放到终端的复制卡片上，用户点"复制"才进剪贴板；命令立即返回，告诉用户去点卡片即可，不要说"已复制"。
- **隔离与管理 worktree**：需要隔离、并行或实验性改仓库时用 `phroura worktree`（`create`/`list`/`remove`，ADR-0091），优先于各家 harness 私有目录或 `/tmp`。它自动把 `/.phroura/` 写进 `.git/info/exclude`，不要修改 `.gitignore`。不走通道 A，也不进 Codex 放行表。
- **委派给别的 agent**：只有用户或 skill 要求时才用 `phroura delegate`，详见 `phroura delegate --help`。桌面不在、手机连着时，`presets`、`spawn`、`delegate`、`send` 照常可用，卡片在手机上；设备都不在时免确认的预设照常启动，要确认的返回 `policy_denied`（cause `unattended`），自己接着做；别的命令照旧退出码 3（ADR-0093、0097）。语法、退出码和怎么等都在 help 和每个回执的 `next:` 行里，不写进常驻说明（ADR-0016、ADR-0027）。`delegate`、`send` 要连 socket；`await`、`show` 只读文件，在沙箱里跑时 check 也在沙箱里跑。在沙箱外批准 `delegate`、`send`，等于也让简报里的 check 在沙箱外运行，而批准时只看得到命令行（已知的限制，PROGRESS 有后续）。
- **复核**（ADR-0129）：要独立复核就在派活时加 `--review <复核简报>`，或单独派一份写了 `reviews` 的复核。复核者只读，看不到 worker 的自述，Phroura 按块合成 `pass`、`fix`、`escalate`、`excluded`。复核简报写要证明或找出反例的结论清单，修复环怎么走、几轮后交给用户，按 skill 的规则。
- **沙箱配置**（`spikes/03-agent-sandbox`）：沙箱默认拦住通道 A 的 socket，要用户配置，或者每次批准沙箱外执行。
  - Codex 的 `read-only`、`workspace-write` 都连不上（seccomp 对 `connect` 返回 `EPERM`，与路径和可写目录无关）。在设置里为 Codex 启用 Phroura 时，setup 写 `<配置目录>/rules/phroura.rules`（§7.6，ADR-0011），用 `prefix_rule(pattern=["phroura", ["ping", "preview", …]], decision="allow")` 让已实现的 agent 子命令在沙箱外执行（实测在真实会话里生效，Codex 把命令包成 `bash -lc` 也照样命中；项目里的 `.codex/rules/` 只在受信任的项目里加载），以后实现一个命令就加进 helper 的放行表；`secret run` 会在沙箱外执行任意命令，不能放进去。打开沙箱网络（`network.enabled`）也能连上，但整个沙箱随之能联网。规则按命令名匹配，所以 `phroura` 要在 PATH 里（§3 第 5 条），用绝对路径调用不会命中。
  - Claude Code（Linux）开沙箱时：`sandbox.excludedCommands` 逐条列 `"phroura <子命令> *"`（`"phroura ping *"`、`"phroura preview *"`……），子命令和 Codex 的放行表同源（含 `presets`），不列 `secret`、`spawn`、`close`、`__spawn`、`browser`，也不列 `delegate`、`send`、`await`：它们在哪里运行，简报里的 check 就在哪里运行。不要写 `"phroura *"`：实测它让 `phroura secret run … -- <命令>` 在沙箱外执行了任意命令。或者 `sandbox.network.allowAllUnixSockets: true`，但它放开所有 Unix socket（含 docker.sock、ssh-agent）。按路径放行的 `allowUnixSockets` 只在 macOS 生效。沙箱要 `bubblewrap` 和 `socat` 才起得来，缺 `socat` 时 Claude Code 只警告、不开沙箱。
  - `excludedCommands` 按整条命令判断，每个子命令都命中才在沙箱外跑（`spikes/07-spawn`）：`&&`、`;`、`|`、`$()`、子 shell 都夹带不出去。反过来，环境变量前缀、重定向都会让它留在沙箱里，而沙箱里连不上 socket，所以直接写 `phroura …`，输出留在 stdout，不要重定向。

---

## 附录 D：OSC 备用通道（v1 不实现）

预留给通道 A 不可用的场景（例如嵌套 SSH 到别的机器），只允许 `auto` 级的即发即弃方法（`notify`、`session.status`、`file.open`、`preview.open` 的回环目标），没有响应。

```
ESC ] 7717 ; phroura ; <base64url(JSON-RPC 通知)> ESC \
```

- tmux 内需要包装成 `ESC P tmux; ESC ESC ] 7717 ; … ESC ESC \ ESC \`，并开启 `allow-passthrough`。
- 终端在 `Options.Conn` 的 reader 层解析并剥离该序列，不交给终端模拟器。
- **开放前必须解决**：任何被显示到屏幕上的内容（`cat` 一个文件、`git log`、curl 输出）都可能携带该序列。因此消息必须包含与通道 A 相同的 token，且只接受 `auto` 级方法。

---

## 附录 E：待定问题

1. **WebView 隐藏时能否加载和截图**（已实测，`spikes/02-background-web`）：后台的网页照常加载。截图不行：这一帧没有建 WebView 元素时，CapturePage 一直不返回，直到页面重新可见；从没显示过的页面返回的是 WebView2 默认尺寸的空白旧帧。照常布局再用不透明元素盖住时，截图正常、用户看不到变化，`preview.screenshot` 用这个办法截后台页面（见该方法的说明）。窗口最小化时临时挂载也截不出图，5 秒后返回 `not_ready`（2026-11-03 实测）；150% 缩放没有测。
2. **Codex 沙箱**（已实测，`spikes/03-agent-sandbox`）：`read-only`、`workspace-write` 下连不上，`connect` 返回 `EPERM`；用户要配 `prefix_rule` 或打开沙箱网络，否则只能每次批准沙箱外执行（附录 C）。Claude Code 沙箱生效时同样拦（`EPERM`），`excludedCommands` 和 `allowAllUnixSockets` 两种放行都实测有效。
3. **Codex 命令超时**：Codex 的命令默认超时可能短于 CLI 默认的 `--wait 60`。目前靠 `request.pending` 先打印 requestId 来兜底，需要实测 Codex 被超时杀掉时是否保留部分输出。
4. **截图存放位置**：默认放在 `~/.phroura/shots`。Claude Code 读取工作区以外的路径可能需要权限确认；是否改为默认存到项目内的 `.phroura/`（并自动写入 `.gitignore`）。
5. **v2 预览能力**：`preview.console`（取页面 console 和报错）、`preview.eval`、`preview.setViewport` 是否进入 v2。取决于 mygo 是否支持页面初始化脚本。
6. **多个配置目录下的恢复**：claudeswitch 这类在多个 `CLAUDE_CONFIG_DIR` 之间轮换的工具，恢复另一个目录里记录的会话时，是否要显式指定目录（比如恢复命令支持 `{root}` 占位，写成 `CLAUDE_CONFIG_DIR={root} command claude --resume {id}`，或者用工具自己的参数），需要在做 `sessions.list` 时实测。还要确认这类工具同步配置时会不会覆盖 Phroura 写入的 hook。
7. **`input` 被吞掉**：`tmux.newSession` 的 `input` 在 shell 读完配置前就进了输入缓冲（ADR-0006）。实测（`spikes/07-spawn`）：只是慢不会丢，3 秒的 rc 之后跑一次；rc 读了 tty 或 `tcflush` 时整行丢失，在 rc 开头做就是竞态。`agent.launch` 有 `launch_failed` 兜底（§6.12），普通的 `tmux.newSession` 还没有，有用户遇到再改成等窗格出现提示符才发。
8. **`send`**：往活着的子 agent 发新一轮（ADR-0016）。原生通道都能送进可见窗格、不回答批准框：Claude 的收件箱 socket 帧格式没公开，接收方是 bypass 模式时消息会被扣下弹审批框；`codex queue --thread` 是实验性的，约 5 秒延迟，线程已退出时仍报成功。两边稳定后再定。

---

## 附录 F：内置命令表（ADR-0131）

`chat.commands`（§6.39）和 `chat.send` 的命令检查（§6.20）用的内置命令表，`internal/proto` 里每个 agent 一张，测试核对它和这里一致。每张表写着取自哪个版本。agent 升级后表可能缺新命令：缺的不列、不能发（Claude 除外，见 F.1），不会发错。

**类别：**

- `run`：直接执行。
- `prompt`：展开成提示词发给模型。
- `panel`：要在终端里操作。包括开面板或确认框的命令、只改终端自己的显示和输入的命令、会让 agent 退出或登出的命令。
- `view`：输出只画在终端里。

`run`、`prompt` 能从 Chat 发，`panel`、`view` 不能（客户端写"到终端里用""到终端里看"）。"带参数"一栏是带了参数之后的类别，省略同不带参数。`picker` 写客户端打开哪个原生选择器，这样的命令不经 `chat.send` 发。

### F.1 Claude（2.1.332）

清单本身来自插件（§6.39），这张表只改清单里内置命令的类别和别名。表里没有的内置命令按 `run` 算：Claude 本地命令的输出写进记录（§6.13 的 `command`），Chat 看得到。不给 `args`，参数不合法时 Claude 自己会拒，说明同样进记录。运行中按插件报的 `immediate`（§6.39），不在这里。

- **`panel`，带参数也是**：`access`、`add-dir`、`artifacts`、`auto-mode-setup`、`autofix-pr`、`background`（`bg`）、`btw`、`bug`、`cd`、`chrome`、`cloud-plugins`、`context`、`copy`、`daemon`、`design-login`、`desktop`、`diff`、`exit`（`quit`）、`extra-usage`、`feedback`、`fork`、`hooks`、`ide`、`import`、`install-github-app`、`keybindings`、`limit-reset`、`login`、`logout`、`memory`、`mobile`、`passes`、`permissions`、`plugin`、`powerup`、`privacy-settings`、`pro-trial-expired`、`rate-limit-options`、`release-notes`、`remote-control`（`rc`）、`remote-env`、`restart`、`rewind`、`scroll-speed`、`session`、`setup-bedrock`、`setup-vertex`、`skill-doctor`、`skills`、`status`、`stickers`、`tasks`、`teleport`、`terminal-setup`、`theme`、`tui`、`ultraplan`、`ultrareview`、`upgrade`、`usage`、`usage-credits`、`use-case`、`vim`、`voice`、`web-setup`、`workflows`。
  - `cd`、`add-dir` 带路径也可能弹信任框：S44 里 `/cd /tmp` 报了 `waiting` 加 `pasted`。
- **`panel`，带参数是 `run`**：`advisor`、`autocompact`、`config`（`settings`）、`export`、`goal`、`help`、`mcp`、`resume`（`continue`）、`sandbox`。
- **有原生选择器**：不带参数是 `panel`，带参数是 `run`：
  - `model`：`picker: model`。
  - `effort`：`picker: effort`。
  - `fast`：`picker: speed`。
- **`plan`**：`run`（切到计划模式），带参数是 `prompt`；参数恰好是 `open` 时是 `panel`。
- **`prompt`**：
  - 命令：`init`、`insights`、`security-review`、`statusline`、`team-onboarding`。
  - 内置的 skill：`artifact-capabilities`、`artifact-diagramming`、`batch`、`claude-api`、`claude-approvals`、`claude-code-docs`、`claude-in-chrome`、`code-review`（`review`）、`commit`、`dataviz`、`debug`、`design`、`design-sync`、`doctor`（`checkup`）、`explain-usage`、`fewer-permission-prompts`、`loop`（`proactive`）、`motion`、`plugin-authoring`、`pr`、`run`、`run-skill-generator`、`schedule`（`routines`）、`send-to-project`、`setup-claude`（`setup-cowork`）、`ship`、`simplify`、`slides`、`update-config`、`verify`、`workflow-authoring`。

### F.2 Codex（0.172.0，Linux）

按 TUI 弹层的顺序。"运行中"取 `available_during_task`：`now` 为真，`no` 为假。`resume` 例外：它为真，但运行中被拒并清空输入框（S44），所以记 `no`。只在调试构建里有的 `rollout`、`test-approval`，只在 macOS、Windows 有的 `app`，弹层不显示的 `debug-m-drop`、`debug-m-update`，都不列。skill 不在这里，见 §6.39。

| 命令 | 参数 | 不带参数 | 带参数 | 运行中 |
|---|---|---|---|---|
| `model` | 可选 | `panel` | `run`，`picker: model` | `now` |
| `presets` | 无 | `panel` | | `now` |
| `daybreak` | 无 | `panel` | | `now` |
| `ide` | 可选 | `panel` | | `now` |
| `permissions` | 可选 | `panel` | `run` | `now` |
| `keymap` | 可选 | `panel` | | `no` |
| `vim` | 无 | `panel` | | `no` |
| `setup-default-sandbox` | 无 | `panel` | | `no` |
| `experimental` | 无 | `panel` | | `no` |
| `approve` | 无 | `panel` | | `now` |
| `memories` | 无 | `panel` | | `no` |
| `skills` | 无 | `panel` | | `now` |
| `import` | 无 | `panel` | | `no` |
| `hooks` | 无 | `panel` | | `now` |
| `review` | 可选 | `panel` | `prompt` | `no` |
| `rename` | 可选 | `panel` | `run` | `now` |
| `new` | 可选 | `run` | | `no` |
| `archive` | 无 | `panel` | | `now` |
| `delete` | 无 | `panel` | | `no` |
| `resume` | 可选 | `panel` | `run` | `no` |
| `fork` | 可选 | `run` | | `no` |
| `worktree` | 无 | `panel` | | `no` |
| `init` | 无 | `prompt` | | `no` |
| `compact` | 无 | `run` | | `no` |
| `config` | 无 | `panel` | | `no` |
| `recap` | 无 | `run` | | `no` |
| `plan` | 可选 | `run` | `prompt` | `no` |
| `voice` | 可选 | `panel` | | `now` |
| `goal` | 可选 | `panel` | `run` | `now` |
| `agents` | 无 | `panel` | | `now` |
| `side` | 可选 | `panel` | | `now` |
| `btw` | 可选 | `panel` | | `now` |
| `copy` | 无 | `panel` | | `now` |
| `export` | 可选 | `panel` | `run` | `no` |
| `raw` | 可选 | `panel` | | `now` |
| `tui` | 无 | `panel` | | `no` |
| `diff` | 无 | `view` | | `now` |
| `mention` | 无 | `panel` | | `now` |
| `status` | 无 | `view` | | `now` |
| `daemon` | 无 | `panel` | | `now` |
| `rc`（`remote`） | 可选 | `panel` | | `now` |
| `warnings` | 无 | `panel` | | `now` |
| `cd` | 可选 | `panel` | `run` | `no` |
| `pwd`（`cwd`） | 可选 | `view` | | `now` |
| `usage` | 可选 | `panel` | | `now` |
| `debug-config` | 无 | `view` | | `now` |
| `title` | 可选 | `panel` | | `now` |
| `statusline` | 可选 | `panel` | | `now` |
| `theme` | 无 | `panel` | | `no` |
| `pets`（`pet`） | 可选 | `panel` | | `no` |
| `mcp` | 可选 | `view` | `panel` | `now` |
| `apps` | 无 | `panel` | | `now` |
| `plugins` | 无 | `panel` | | `now` |
| `logout` | 无 | `panel` | | `no` |
| `quit` | 无 | `panel` | | `now` |
| `exit` | 无 | `panel` | | `now` |
| `feedback` | 无 | `panel` | | `now` |
| `ps` | 无 | `view` | | `now` |
| `stop`（`clean`） | 无 | `run` | | `now` |
| `clear` | 可选 | `run` | | `no` |
| `subagents` | 无 | `panel` | | `now` |

### F.3 agy（1.5.20）

按 `/help` 的顺序列本地命令，系统命令在后。运行中一律 `no`（§6.20）。`help` 只列本地的那个：系统命令里的同名项被它挡住。`swarm` 是内置 skill，在 `-p /skills` 的清单里；参数以 `board` 开头时是开留言板的面板，按 `panel` 算。

| 命令 | 参数 | 不带参数 | 带参数 |
|---|---|---|---|
| `add-dir` | 必填 | `view` | `run` |
| `agents` | 无 | `panel` | |
| `artifact` | 无 | `panel` | |
| `btw` | 必填 | `view` | `panel` |
| `changelog` | 无 | `panel` | |
| `clear`（`new`） | 无 | `run` | |
| `codesearch`（`cs`、`search`） | 可选 | `panel` | |
| `config`（`settings`） | 无 | `panel` | |
| `context` | 无 | `panel` | |
| `copy` | 可选 | `panel` | |
| `credits` | 无 | `panel` | |
| `diff` | 无 | `panel` | |
| `effort` | 可选 | `panel` | `run`，`picker: effort` |
| `exit`（`quit`） | 无 | `panel` | |
| `feedback` | 无 | `panel` | |
| `fork`（`branch`） | 可选 | `run` | |
| `help` | 可选 | `panel` | |
| `hooks` | 无 | `panel` | |
| `keybindings` | 无 | `panel` | |
| `logout` | 无 | `panel` | |
| `mcp` | 无 | `panel` | |
| `model` | 可选 | `panel` | `run`，`picker: model` |
| `open` | 必填 | `panel` | |
| `permissions` | 无 | `panel` | |
| `plugin` | 可选 | `panel` | |
| `projects` | 无 | `panel` | |
| `record` | 无 | `panel` | |
| `remote-control` | 可选 | `panel` | |
| `rename` | 必填 | `view` | `run` |
| `resume`（`switch`、`conversation`） | 可选 | `panel` | `run` |
| `rewind`（`undo`） | 无 | `panel` | |
| `skills` | 可选 | `panel` | `run`（只有 `reload`；别的参数是 `panel`） |
| `statusline` | 可选 | `panel` | |
| `tasks` | 无 | `panel` | |
| `thinking` | 可选 | `panel` | |
| `title` | 可选 | `panel` | |
| `usage`（`quota`） | 无 | `panel` | |
| `voice` | 可选 | `panel` | |
| `compact` | 可选 | `run` | |
| `goal`、`schedule`、`browser`、`computer`、`browser-vision`、`plan`、`grill-me`、`teamwork`、`learn`、`boost`、`deepagent`、`review-agent` | 可选 | `prompt` | |
