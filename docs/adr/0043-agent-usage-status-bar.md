# ADR-0043 状态条显示 agent 的额度用量：Claude 取自状态栏的输入，Codex 取自记录，终端经 `usage.read` 轮询

- 状态：已采纳（V1 的浅色主题已验证，深色和缩放、V2 待验证，见文末；同一窗口只增不减和按配置目录认账号已被 ADR-0095 取代；开关已被 ADR-0114 换成按窗口选择）
- 日期：2026-11-12

## 背景

订阅账号的 Claude Code 和 Codex 都按时间窗口限额：Claude 是 5 小时和 7 天两个窗口，Codex 按套餐不同，Plus 有 5 小时和 7 天，Pro 只有 7 天。用户在 Claude 的状态栏里用 ccline 看这两个数：每个窗口一根双行进度条（上行已用，下行窗口已经过去的时间），旁边是百分比、重置时刻和"已用减去时间进度"的偏差。在 Phroura 里，这些数应该跟着主机走，切到 Chat、换会话都看得到，Codex 也要有。

2026-11-12 实测各来源：

| agent | 来源 | 内容 | 新鲜程度 | 代价 |
|---|---|---|---|---|
| Claude（2.1.322） | 状态栏命令的 stdin | `rate_limits.five_hour`、`seven_day`，各有 `used_percentage`、`resets_at`（Unix 秒） | 每次刷新状态栏都有，响应之后就是新值 | Phroura 已经在这条管道上（ADR-0037） |
| | `<配置目录>/.claude.json` 的 `cachedUsageUtilization` | 同上两个窗口，另有按模型的周窗口 | 只在 Claude 自己去取时更新，本机这份是前一天的 | 文件 130 KB 起，里面还有账号信息 |
| | `/api/oauth/usage` | 最全 | 实时 | 要读 `.credentials.json` 的 OAuth token，过期要刷新、会和 Claude 抢写；轮询会被 429 |
| Codex（0.167） | 记录里 `token_count` 事件的 `rate_limits` | `primary`、`secondary`，各有 `used_percent`、`window_minutes`、`resets_at`（Unix 秒），另有 `limit_id`、`plan_type`、`credits` | 每次请求之后写一条 | serve 已经在解析同一行（ADR-0038 的上下文用量） |
| | `auth.json` 加 ChatGPT 的用量接口 | 实时 | | 要读凭据 |
| | `codex app-server` 的 `account/rateLimits/read` | 实时 | | 要假设服务器上的 codex 能跑（不变量 7） |

本机 7 个 Codex 配置目录里 19928 条带 `rate_limits` 的行只有三种形态：`limit_id` 全是 `codex`；Plus 的 `primary` 是 300 分钟、`secondary` 是 10080 分钟；Pro 和没写 `plan_type` 的只有 `primary`，是 10080 分钟，`secondary` 为 null。所以窗口要按 `window_minutes` 认，不能按 primary、secondary 的位置。

用量属于账号，不属于会话。同一台服务器上可以有几个账号：claudeswitch 的槽位各有一个 `CLAUDE_CONFIG_DIR`，`~/.codex` 和委派用的 `~/.codex-sub` 可能是不同的账号。API key 和第三方 base URL 没有这些字段。

## 决定

**只读现成的数，不碰凭据。** Claude 取状态栏的输入，Codex 取记录。不调用量接口，不读 `.credentials.json`、`auth.json`，不起 agent 的进程。账号用配置目录区分（`AgentSpec.TranscriptRoot`，和 hook 报来的记录路径推出的是同一个），不去读账号 ID。

**Claude：`phroura statusline` 顺手写一个文件。** 它已经在解析状态栏的输入（ADR-0037），多取 `rate_limits` 的两个窗口，写到 `~/.phroura/run/usage/claude-<配置目录的摘要>`。不经通道 A 报：用量不属于哪个会话；终端重连、Claude 闲着不刷新状态栏时，serve 照样能交出上一次的值；写文件不需要终端在线，Phroura 没连上时 Claude 跑过的也算。同一配置目录可能有好几个 Claude Code 进程，各自报自己最近一次响应里的数，闲着的那个是旧的，所以按窗口合并：重置时刻晚的是新窗口，同一窗口里用量只增不减，取大的，这次没报的窗口留着。数没变就不重写，但上次写入超过 60 秒时重写一次，让文件里的时间说明这个数最近还有人确认过。没装状态栏这一项（ADR-0037，默认不装）就没有 Claude 的用量。

**Codex：serve 读记录的结尾。** 从最后往前找带 `rate_limits` 的 `token_count`，只认 `limit_id` 为 `codex` 或没写的。

**通道 B 的 `usage.read`，终端轮询。** 终端把它知道的 Codex 记录交给 serve，serve 读这些记录的结尾和 `run/usage/` 里的文件，每个账号返回一份。终端在连上之后、之后每 60 秒、任何会话的回合结束后 3 秒各调一次，`sessions.list` 带来上次没交过的记录时也马上调一次：60 秒对额度足够，回合结束那一次让刚用掉的额度马上显示，最后一种让连上后不必等一分钟。走常驻 serve 的现有连接，不开新的 exec。

交给 serve 的 Codex 记录：当前会话里 hook 报过的 Codex 记录，加上最近一次 `sessions.list` 里每个配置目录最新的那条 Codex 对话。后者让还没有 Codex 在跑的主机一连上就有数。

**显示在状态条右侧。** 用量跨会话、属于账号，状态条一直在、Chat 里也在。会话行会每行重复，标题栏是服务器、项目和命令面板，Chat 的圆环是这条对话的上下文，都不合适。

- 每个有数的 agent 一段：agent 的标志，然后每个窗口一个短标签（`5h`、`7d`）、一根细条和百分比。条的填充是已用，一道刻度标出窗口已经过去的时间：填充越过刻度就是比匀速用得快。这代替 ccline 的第二行和偏差数字。
- 重置时刻、还有多久、时间进度、比匀速多用或少用多少、按现在的速度什么时候用完、数据是多久前的，都在悬停的说明里，状态条只留条和百分比，窗口窄时也放得下。
- 每种 agent 只显示一个账号：显示中的会话是这种 agent、它的配置目录有数时用它的，否则用这台主机上最近更新的那个。同一种 agent 有几个账号有数时，说明的第一行写出配置目录。
- 不用窑红：额度用完不是"需要你处理"的事（DESIGN §5）。已用达到 90% 时百分比换 `Warning`。窗口过了重置时刻显示 0%，不画刻度，说明写"已重置"：新窗口从下一次使用算起，什么时候开始不知道。

**设置。** "agent"分组里一个开关"在状态条显示额度用量"，默认开。打开时 Claude 和 Codex 有数的都显示；关掉时不显示也不轮询。说明写清两边的数从哪来，Claude 要先启用状态栏那一项。

## 后果

- `docs/protocol.md`：§2 加 `run/usage/`；§6.3 和新的 §6.19 加 `usage.read`；§6.11 清理 `run/usage/` 里 7 天前的文件；§7.5 的 `phroura statusline` 加用量一段。新增方法不升协议版本。
- `docs/DESIGN.md`：§2.1 的状态条、新的 §9.21、§11.4 的开关。
- 按 ADR-0009 放适配器：`AgentSpec` 的 `Usage` 说 `usage.read` 报不报这种 agent，`UsageRecords` 说要不要终端交记录；helper 里是 `usageReader` 能力，各 agent 的读法在 `agent_<kind>_usage*.go`。以后的 agent 有数可读时照这个加，不改 serve 和终端。
- 用量最多晚 60 秒。Codex 一个回合跑很久时，回合中间用掉的要等下一次轮询。
- 别处用掉的额度（claude.ai 网页、别的机器）要等这台服务器上的 agent 发出下一个请求后才反映出来。数据旧时说明里写出是多久前的。
- 服务器上的程序可以写 `run/usage/` 里的文件、伪造记录，让状态条显示假的用量。后果只是显示错，不影响任何权限，和记录里的其它内容同样不可信。

## 考虑过的其他方案

- **调 `/api/oauth/usage` 或 ChatGPT 的用量接口**：最准，但要读凭据（不变量 3 的本意），token 过期时要刷新、会和 agent 抢写凭据文件，轮询会被限流。开源以后也很难让别人放心把凭据交给它。
- **读 `.claude.json` 的 `cachedUsageUtilization` 打底**：Claude 很少更新它，本机的是前一天的；文件大，还带账号信息。状态栏写下的文件已经能在重连后打底。
- **状态栏经通道 A 报（像 `agent.model`）**：终端重连后要等 Claude 刷新状态栏才有数，没有 `refreshInterval` 时闲着的 Claude 不会刷新。用量也不属于会话，按 origin 解析没有意义。
- **serve 监视文件、推送事件（`usage.subscribe`）**：Codex 的记录分散在按日期建的目录里，监视要跟着建目录走。60 秒一次的读取足够便宜。
- **起 `codex app-server` 问 `account/rateLimits/read`**：假设服务器上的 codex 能跑，还要多一个进程。
- **只显示显示中的会话正在用的那种 agent**：切会话时状态条跳来跳去。用户选了开关加全显示。
- **把重置时刻和偏差直接写在条旁边（ccline 的样子）**：状态条放不下两种 agent 各两个窗口的这么多字，窄窗口会把左边的连接状态挤掉。

## 验证项

- V1（第 4 级）：Windows 上状态条的条、刻度和百分比在明暗两种主题、几档缩放下看得清，悬停说明的换行正确。
- V2（第 5 级）：真实的 Claude（订阅账号、装了状态栏这一项）回合结束后几秒内百分比更新；Codex 回合结束后几秒内更新；重连后不等 agent 动作就有数。

2026-11-12 在 Windows 真机上用 e2e 构建连测试账号走了一遍。数据是造的：Claude 的由部署上去的 helper 执行 `phroura statusline` 写入，输入照 2.1.322 的格式；Codex 的记录照真实 rollout 的 `session_meta`、`token_count` 行，两个配置目录（Plus 式的 5h + 7d、Pro 式的只有 7d）。
- 已验证：浅色主题 100% 缩放下条、刻度、百分比、警告色看得清；Codex 有两个账号时悬停说明写目录，Claude 只有一个时不写；用得比匀速快时写预计用完，慢时不写；开关关掉后状态条立刻没有、`general.statusUsage` 写进设置，再打开马上读一次；会话里 running 变 idle 后约 3.7 秒更新。
- 当场发现并修好：连上时第一次读在 sessions.list 回来之前，交不出 Codex 的记录，要等 60 秒才出数。现在历史带来新记录时马上补读一次，helper 就绪后约 1.4 秒出数。
- 没验证：深色主题和其他缩放档位（只有无窗口截图）；真实的 Claude Code、Codex 跑出来的数（V2）。

2026-11-12 发到开发通道（0.1.0-main.419）后在正式环境看真实的数：Claude 的文件写出来了，数和 ccline 一致，但几分钟后被换成只有 7 天、而且更小的数（5h 12%、7d 42% → 只剩 7d 38%）。原因是 `~/.claude` 下同时开着四个 Claude Code，闲着的进程拿几小时前的数重画状态栏，把新的覆盖了。之后改成按窗口合并（见上面"决定"）。
