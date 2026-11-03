# ADR-0012 未知主机密钥：用户发起的连接弹确认框，信任后追加进 known_hosts；已变更的密钥永不放行

- 状态：已采纳
- 日期：2026-11-03

## 背景

sshx 严格按 known_hosts 校验主机密钥（`internal/sshx/doc.go`）：主机不在 known_hosts 里就报 `*UnknownHostError`，连接失败。DESIGN §9.10 原来写的是"不提供一键放行"，"查看详情"给出指纹和处理办法：先用系统的 ssh 连一次，在它的提示里答 yes。

这样做有几处不便：

- 每加一台新服务器，都要先打开 PowerShell 用 ssh 连一次，再回到 Phroura。
- 不能直接给一条追加 known_hosts 的命令：Windows PowerShell 5.1 的 `>>` 写出的是 UTF-16，整个 known_hosts 会变得不可读（`UnknownHostError.Error()` 里的注释）。
- OpenSSH、PuTTY 等 SSH 客户端第一次连接时都会问一次（trust on first use）。Phroura 不问，安全上并没有多得到什么：用户照样要在 ssh 的提示里答 yes，看的是同一个指纹。

需要守住的是：

- 服务器上的 agent 可能被注入（AGENTS.md 不变量 4），但它没有办法让终端去连一台新主机：连接目标只来自用户，即启动页、主机切换、命令行的 `-host`，以及用户连过的最近主机。
- 密钥变了可能是中间人攻击。OpenSSH 遇到这种情况也是直接拒绝，只告诉用户去删旧的那一行。

## 决定

**未知的密钥问一次。** 一次连接因为某一跳（目标主机或 ProxyJump 的某台跳板）的密钥不在 known_hosts 里而失败时：

- 连接照旧停下，不自动重试（ADR-0005）；
- 这是窗口里这个 App 的首次连接（用户刚选的主机，或者启动时自动连的上次那台）时，弹出确认对话框（`DialogBase`）。连接是用户发起的，对话框可以拿焦点（DESIGN §8 第 6 条）。断线重连时遇到未知密钥不弹，状态条上"查看详情"里有同样的内容和按钮；
- 对话框写明：别名、写进 known_hosts 的主机名（`host`、`[host]:port`，或 HostKeyAlias）、是哪一跳、密钥类型、SHA256 指纹、要写入的文件，以及一句提示：向服务器的管理员或云控制台核对指纹；
- 按钮是"信任并连接"（主要按钮）和"取消"。

**写入的就是用户看到的那把钥匙。** 点"信任并连接"后：

- 把失败那次服务器给出的密钥（`UnknownHostError.Key`）按 OpenSSH 的格式追加成一行，写进该跳的第一个 `UserKnownHostsFile`（默认 `~/.ssh/known_hosts`）；
- 文件或目录不存在就新建；不改已有的行；只用 LF，UTF-8 不带 BOM；主机名不做哈希（sshx 不读 `HashKnownHosts`，Windows 的 OpenSSH 默认也不哈希）；
- 写完再拨一次号，照常严格校验。这时服务器若换了另一把钥匙，就按"已变更"失败。

**这几种情况不弹框，也不给信任按钮：**

- 该主机在 ssh_config 里写了 `StrictHostKeyChecking yes`：这是用户明确要求的不接受新主机，照 OpenSSH 处理。`accept-new`、`no` 也一样要先确认，Phroura 从不自动接受；
- 第一个 `UserKnownHostsFile` 是 `none`：没有地方可写。

**已变更的密钥永不放行。** `*HostKeyMismatchError` 没有确认框、没有按钮。"查看详情"写出服务器给的指纹、known_hosts 里不匹配的那一行（文件和行号）和处理办法：确认是有意更换后，用户自己删掉旧行，再连接时按未知密钥确认。

## 后果

- sshx：`UnknownHostError` 带上 `Key`、`File`（和 `StrictHostKeyChecking yes` 的标记），新增 `AddKnownHost`。写入只能由这个函数做，也只追加。
- DESIGN §9.10 里"主机密钥未知或已变更"一行拆成两行，§9.14 写明连接目标只来自用户；"不提供一键放行"只剩"已变更"一种情况。
- known_hosts 是用户的系统 ssh 也在读的文件。追加的格式必须和 OpenSSH 写的一致，测试断言写完后 sshx 自己能校验通过，并且原有内容逐字节保留。
- 写入失败（权限、只读文件）时，对话框留着并显示原因，不自动重试。

## 考虑过的其他方案

- **维持严格校验**：上面背景里的那些不便，安全上也没有多得到什么。
- **`accept-new` 式的自动接受**：第一次连接时有中间人也发现不了，不做。
- **Phroura 自己另存一份 known_hosts**：会和系统的 ssh 不一致，同一台主机要确认两次，也违背 DESIGN §9.14"主机只来自 `~/.ssh` 的配置"的原则，不做。
- **已变更时也给按钮（先删旧行再信任新的）**：这正是中间人攻击要用户做的事。OpenSSH 也不提供，不做。
