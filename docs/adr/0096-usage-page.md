# ADR-0096：设置里的额度页：三个 agent 的额度集中看，Codex 带 credits 余额，agy 打开时问它自己

- 状态：已采纳（2026-11-22，用户确认 agy 可以起进程、Claude 的 credits 先不做、Codex 余额的合并规则；第 1 条的卡片写法和顶上的开关、第 3 条里问到的结果不进状态条已被 ADR-0114 取代）
- 日期：2026-11-22

## 背景

状态条（ADR-0043、0095）每种 agent 只显示一个账号，每个窗口一根短条和百分比，细节藏在悬停说明里。用户想在设置里给 Claude Code、Codex、agy 单独一页，把额度集中摆出来，并问两件事：GPT 和 Claude 的 credits 现在能不能拿到；agy 的精确额度怎么取。

2026-11-22 在开发机上实测（Codex 0.170.0、Claude Code 2.1.330、agy 1.5.14）：

| 想要的 | 来源 | 结论 |
|---|---|---|
| Codex 的 credits | 记录里 `token_count` 的 `rate_limits.credits`：`{"has_credits": true, "unlimited": false, "balance": "9591.3546795000"}` | 能拿到，和用量在同一行，serve 已经在读。`~/.codex` 11-18 是 23022，`~/.codex-sub` 今天是 9591：Pro 的周额度到了 100%，正在花 credits。同一行还有 `individual_limit`、`spend_control_reached`、`rate_limit_reached_type`，1946 行里全是 null |
| Claude 的 credits（额外用量） | 状态栏输入的 `rate_limits` | 订阅账号只有 `five_hour`、`seven_day`；带美元数的 `spend_limit` 只在走 Claude 网关时有 |
| | `/api/oauth/usage` 的 `extra_usage`（`is_enabled`、`monthly_limit`、`used_credits`…） | 要读 OAuth token，ADR-0043 排除了 |
| | `.claude.json` 的 `cachedUsageUtilization` | 同样的字段，但只在 Claude 自己去取时更新，实测时已是 7 天前的，文件里还有账号信息 |
| | `claude -p /usage` | 不花 token，但要 13 秒，只给一段文字（多一个按模型的周窗口），会留下一条会话记录 |
| agy 的额度 | `statusLine` 输入的 `quota` | 精度够（`remaining_fraction` 是浮点数），但要开状态栏包装，只在 agy 重画时报，只有在跑的会话报 |
| | `agy -p /usage --output-format json`（1.1.11 起） | 不开回合、不花额度、不留对话（实测 `num_turns` 0、token 全 0、`conversation_id` 为空），约 3 秒。按模型分组（Gemini Models、Claude and GPT models），每组 `5h` 和 `weekly` 两个窗口，各有 `remaining_fraction`（float64）和 `reset_time`；还没用过的窗口报 1，重置时刻是"现在加一个窗口"，每次调用都往后挪。输出里没有邮箱和套餐 |
| | `agy -p /credits --output-format json` | `remaining_credits`，同样不开回合 |

agy 的二进制里，额度桶的剩余量是 `remaining_fraction` 和 `remaining_amount`（整数）二选一；这次实测四个桶都是前者。用 API key 登录时这几个命令退出码是 2（1.5.11 起）。

## 决定

**1. 设置里加一个"额度"分组，排在"agent"后面。** 它是这台服务器的数据，标题旁写"这台服务器 · 〈名字〉"；窗口里有几台时用设置导航顶上的下拉切换（ADR-0088）。按 `proto.Agents` 的顺序每个 agent 一节，先 Claude Code、Codex，再 agy。

- 每个账号一张卡片，都列出来，不像状态条只挑一个；ADR-0095 认成同一个账号的几个配置目录合成一张，目录都写上。卡片里每个窗口一行：名字、一根宽的条（填充和刻度的意思同状态条）、百分比，下面一行写重置时刻、还剩多久、和匀速比快还是慢、照这个速度什么时候用完，文字同状态条的悬停说明。卡片头写数据是多久前的、从哪来。
- 状态条上额度那一段可以点，点了打开这一页。悬停说明照旧。
- "在状态条显示额度用量"的开关从"agent"分组挪到这一页顶上，默认、存法不变。关掉时状态条不显示、平时也不轮询；这一页开着时照样读，每分钟一次。
- Claude 没有数时说明要先启用状态栏那一项，并给一个按钮跳过去；Codex 没有数时说明要等这台服务器上的 Codex 回复一次。

**2. Codex 的 credits 余额随 `usage.read` 返回。** `AgentUsage` 加可选的 `credits`：`{"balance": 9591.35}` 或 `{"unlimited": true}`。取自同一行 `rate_limits.credits`；`has_credits` 为 false、又不是 `unlimited` 时不带，账号没有 credits。合并：余额只减不增（充值除外），并行会话的读数也会互相盖，所以取 `at` 新的那份；另一份的 `at` 和它相差一分钟以内、余额更小时取更小的；比的是两个余额各自读到的时刻，不是合并后的 `at`，不然读数接连来时旧余额会一直留着。serve 合并几条记录、终端合并前后几次读取、合并同一账号的几个目录都用这一条。状态条的悬停说明也加一行余额。

**3. agy 的额度在额度页打开时问 agy 自己：新的通道 B 方法 `usage.probe`。** serve 在家目录里并行运行 `agy -p /usage --output-format json` 和 `agy -p /credits --output-format json`，各限时 30 秒；先跑 `agy --version`，低于 1.1.11 的不跑（老版本可能把 `/usage` 当成一句话开回合、花额度）。结果按 `num_turns` 为 0、`command.name` 为 `usage` 核对，对不上就当失败。

- 每组一个名字（agy 的原文，不可信文本）和它的窗口：`5h` 是 300 分钟，`weekly` 是 10080 分钟，用量是 `(1 - remaining_fraction) × 100`。只有 `remaining_amount` 的桶不知道总量，不要。`AgentUsage` 加可选的 `groups`，有它时 `limits` 就是第一组的。credits 取 `remaining_credits`。
- 只在页面打开时问：上次的结果超过 5 分钟、或者还没有，才问；页面上有"刷新"。不进状态条的轮询：每次都要起进程、联网。agy 在状态条上的额度仍按 ADR-0090 第三批读 `statusLine`。
- 起的是 agy 自己的进程，凭据由 agy 自己读，helper 不碰（不变量 3）。没装 agy、用 API key、版本太老、失败各报一个原因，页面照着写，不整体失败（不变量 7）。环境、可执行文件的查找、会话和超时的处理同 `agent.models`（ADR-0073），另外去掉 `TMUX`、`TMUX_PANE`，让它的 hook 找不到会话。
- 还没用过的窗口（用量 0）页面上写"还没用"，不写重置时刻：agy 报的时刻是"现在加一个窗口"，每次都变。

**4. Claude 的 credits 先不做。** 状态栏输入里没有，另外几条路要读凭据、读带账号信息的旧缓存，或者每次起一个 13 秒的进程、留下会话记录。这一页只显示状态栏给的两个窗口；以后状态栏输入带上额外用量再加。

## 后果

- `docs/protocol.md`：§6.3 和新的 §6.33 加 `usage.probe`；§6.19 加 `credits`、`groups` 和余额的合并。新增方法和可选字段，不升协议版本；手机不读额度，Dart 那边不改。
- `docs/DESIGN.md`：§9.21 状态条可点、说明加余额；§11 加"额度"分组（§11.7），§11.4 的开关挪过去。
- `AgentSpec` 加 `UsageProbe`（agy）；helper 的 `usageProber` 能力，读法在 `agent_agy_usage.go`。以后别的 agent 也有"问它自己"的命令时照这个加。
- 打开额度页会在服务器上起两个 agy 进程，约 3 秒；5 分钟内重开不再问。
- agy 改了 `-p /usage` 的 JSON 形状就退化成"失败"，升级要回归。
- 这一页的数字和状态条一样只用来显示，服务器上的程序能伪造，不影响任何权限。

## 考虑过的其他方案

- **页面做成状态条的弹出层**：放不下几个账号、agy 的两组和 credits，设置页也是用户说的位置。
- **Claude 读 `.claude.json` 的缓存或 `claude -p /usage`**：见决定 4，用户选了先不做。
- **agy 只读 `statusLine` 的 `quota`**：要用户开状态栏包装，没在跑的 agy 就没有数，也没有 credits。
- **agy 的结果也进状态条**：要么每分钟起一次进程，要么只在打开过额度页后出现，状态条忽有忽无。
- **Codex 的余额只取最新的**：并行会话之间会来回跳，和 ADR-0095 的问题一样。
- **调用量接口、起 `codex app-server`**：ADR-0043、0095 排除过，Codex 的记录已经带 credits。
