# ADR-0101：会话技术数据和逐请求账本

- 状态：已采纳（S36 已跑，结论见 `spikes/36-session-stats/`；还没验证的见文末"验证项"）
- 日期：2026-11-23

## 背景

用户要在右栏看当前会话的技术数据：每个请求的 TTFT、生成速度、上下文和它的构成、按 API 价格折算的费用、缓存率。之后还要做长期的费用统计。2026-11-23 在开发机上读了三家 agent 的记录，实测的版本是 Claude Code 2.1.330、Codex 0.170.0、agy 1.5.15：

| | Claude Code | Codex | agy |
|---|---|---|---|
| 记录里每个请求的 token | assistant 行的 `usage`：输入、缓存读、缓存写（5m、1h 分开）、输出、思考、`speed`、`service_tier`、`iterations` | `token_usage_record` 每个 response 一行（`response_id`），分本次、本轮、会话三级，有缓存命中、缓存写、推理 | `transcript_full.jsonl` 的 `PLANNER_RESPONSE` 有 `model`、`input_tokens`、`cache_read_tokens`、`output_tokens` |
| 记录里的时间 | `api-request` 行记发出时刻、`querySource`、模型和强度；assistant 行用 `requestRef` 指回它，带 `apiBlockIndex`、`thinkingDurationMs`、`toolInputStreamMs` | 每行毫秒时刻；`item_completed` 有毫秒起止，AgentMessage 带 `content_token_count`；`task_complete` 带整轮的 `time_to_first_token_ms`、`duration_ms` | 只精确到秒 |
| 逐请求的 TTFT | 能推算：第 0 块的时刻减去它的流式时长，再减发出时刻。一个会话的 392 个请求算出中位数 2.3 秒，生成速度中位数约 121 tok/s | 记录里没有；推理是加密的，分不出预填充和解码 | 只在 `conversations/<id>.db` 的 protobuf 里，ADR-0061、0090 不读这个库 |
| OTel | 每个请求一条 `api_request` 日志事件，有 `ttft_ms`、`duration_ms`、各类 token、`cost_usd`、`request_id`、`speed`、`query_source`、`effort`，带账号、组织、套餐；提示词和回复默认是 `<REDACTED>`。用 `claude -p` 和交互会话加本机接收端实测过，和记录按 `request_id` 对得上，token 一致（S36） | 实测（S36）：`codex.sse_event` 的 response.completed 带 `ttft_ms`、各类 token、`model`、`conversation.id`，没有 `response_id` | 没有 |

另外几件事实：

- **Claude 的记录漏掉旁路请求。** 本机所有记录里 `api-request` 行的 `querySource` 只有 `repl_main_thread` 和 `sdk`。子代理的请求在 `subagents/*.jsonl` 里，也有用量。程序里还有 30 多种来源（`compact`、`generate_session_title`、`extract_memories`、`prompt_suggestion`、`auto_mode`、`web_fetch_apply`、`away_summary` 等），这些请求不进记录。S36 的交互会话里，OTel 收到了起会话标题和压缩两种请求，记录里都没有。
- **Codex 的记录也漏旁路请求**（S36）：一次 `exec` 里 OTel 收到 4 个请求，rollout 只记了主请求。另外 3 个是一次 gpt-6-luna 请求（6,885 输入、108 输出，用途没认出）和两次 2 token 的预热。
- **`api-request` 行没写进 Claude Code 的文档。** 最近 40 份记录里有 39 份带这种行。
- **记录会重复。** Claude 一条回复拆成几行写，每行带同一份 `usage`。resume、fork 会把旧内容复制进新文件：36,237 个请求编号里有 45 个出现在多份文件里。Code Mode 还会写虚拟行。
- **记录会被清理。** Claude 的记录默认 30 天后清理，本机最早的是 11-07 的。Codex 的记录不清理，本机从 9 月起有 834 份。agy 的从 09-30 起。
- **三家都不给逐请求的美元数。** 只有 Claude 的 OTel 带它自己按内置价格算的 `cost_usd`，状态栏的输入里也有它算的累计费用。

已有的相关决定：上下文圆环（ADR-0038）。Phroura 的 Claude mod 已经在取 `$.session.usage({breakdown: 'summary'})`，里面有和 `/context` 一样的分类，现在只用了阈值。额度用量和账号摘要见 ADR-0043、0095、0096、0099。常驻进程怎么拉起、换版见 ADR-0097。

## 决定

**1. 服务器上记一份逐请求的账本，以记录为主，OTel 补充。** 账本在 `~/.phroura/stats/`（0700），每月两份只追加的 JSONL（0600）：

- `records-YYYY-MM.jsonl`：从 agent 的记录里抽出来的；
- `otel-YYYY-MM.jsonl`：OTel 收到的。

月份按请求结束时刻的 UTC 月算（失败的请求和 agy 不一定有开始时刻）。读的时候按 (agent, id) 合并：同一个请求两边都有时，字段合在一起，时长以 OTel 为准；两边的 token 不一致时记下差异。Claude 两边的 id 都是 `req_` 编号。Codex 的 OTel 没有 `response_id`：`conversation.id` 相同、时刻相差 1 秒内、输入和输出 token 都相同，就认作同一个请求，认不出的算旁路请求（S36）。账本只存数字、编号、模型名和工作目录，不存对话内容，账号只存摘要（做法同 ADR-0099）。账本永久保留，过去的月份压成 `.gz`。

每行的字段：`agent`、`id`、`session`、`parent`（子代理所属的会话）、`source`（主线程、子代理或旁路请求的名字）、`model`、`effort`、`speed`、`account`、`cwd`、`start`、`end`、`ttft` 和 `ttftKind`（`measured`、`derived`、`turn`），以及 token：`input`（未命中缓存的输入）、`cacheRead`、`cacheWrite5m`、`cacheWrite1h`、`cacheWrite`（不分档的）、`output`、`reasoning`（`output` 的一部分）、`webSearch`（次数）。失败的请求另有 `error`（状态码和类型，不存错误文字）。OTel 的行另有 `attempt`（第几次尝试），失败的尝试挂到同一个请求上，这只有 OTel 知道。Claude 的 OTel 还带 `agentCost`（微美元），只用来对账。

**2. 各家怎么从记录里抽。**

- **Claude**：读主记录和 `subagents/`，按 `requestId` 跨文件去重，跳过虚拟行和 `<synthetic>`。有 `api-request` 行时，它的时刻就是 `start`。第 0 块是思考或工具调用时推算 TTFT（`derived`，S36 测得比 OTel 的小 7–78 毫秒），是正文时不算。没有这种行时 `start` 缺省，只记 `end`。`usage.iterations` 怎么计费见验证项 4。`isApiErrorMessage` 的行（模型是 `<synthetic>`）记成失败的请求，取 `apiErrorStatus` 和 `error`，没有 token、不计费。
- **Codex**：每条 `token_usage_record` 是一个请求，`id` 是 `response_id`。`start` 取它之前最后一条输入（用户消息或工具输出）的时刻，`end` 取这一行的时刻。Codex 的输入 token 含缓存命中，所以 `input` 取 `input_tokens − cached_input_tokens`；推理已经算在输出里（S36）。`task_complete` 的 TTFT 记到这一轮的第一个请求上（`turn`）。
- **agy**：每个 `PLANNER_RESPONSE` 是一个请求，`id` 是"会话:步骤序号"，时刻只到秒，没有 TTFT。`input_tokens` 本来就不含缓存读（S36）。
- **增量扫描**：`stats/cursor.json` 记每个记录文件的设备号、inode 和读到的位置。文件变短或换了 inode 就从头扫，靠 id 去重兜底。配置目录沿用 serve 已经认的那些（Claude 的多个目录、Codex 的几个 `CODEX_HOME`）。

**3. 常驻的统计进程。** 新的常驻进程 `phroura serve --stats` 做两件事：接收 OTel，以及每 60 秒扫一次记录、写进账本。serve 在线时也可以叫它立刻扫一次。谁拉起、怎么换版、什么时候退出，照 ADR-0097 第 2 条：

- serve 每次连上时确认它在跑，hello 回的版本和自己不同就换一个新的；
- 服务器重启后要等任一台设备连上一次才有它。

接收端的规则：

- 只听 `127.0.0.1` 上的一个固定端口。端口和 token 在 setup 时生成，存在 `stats/otel.json`（0600）。
- 请求要带 `Authorization: Bearer <token>`，不对就回 401。token 按不变量 3 处理，和通道 A 的 token 一样不进日志、错误信息和 agent 能看到的输出；setup 的报告里也只写占位符，写文件时才换成真值。
- 只接受 OTLP/HTTP 的 JSON 格式：helper 只用标准库，不解 protobuf。请求体最大 1 MiB。
- 只留白名单里的事件和字段。Claude 的 `api_request` 全部留下，`api_error` 只留状态码、第几次尝试和时长，不留错误文字；Codex 只留 `event.kind` 为 `response.completed` 的 `codex.sse_event`；`codex.turn_ttft` 不留，记录里 `task_complete` 已经有整轮的 TTFT。邮箱、组织 ID、账号 ID 不落盘，账号只记摘要。
- 端口被占或进程不在时，OTel 事件就丢了。主线程和子代理的请求以后从记录里补得回来，旁路请求补不回。账本记下接收端在线的时段，统计时标出没覆盖的时段。

**4. setup 加一个可选的 OTel 目标，默认不装。** kind 为 `otel`，参数 `--otel`。和状态栏、插件一样走 ADR-0010 的检查、预览、执行、撤销，单独操作。

- **Claude**：在 `settings.json` 顶层的 `env` 里合并 `CLAUDE_CODE_ENABLE_TELEMETRY=1`、`OTEL_LOGS_EXPORTER=otlp`、`OTEL_METRICS_EXPORTER=none`、`OTEL_EXPORTER_OTLP_PROTOCOL=http/json`、`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`、`OTEL_EXPORTER_OTLP_HEADERS`。`env` 里已经有别的 `OTEL_` 开头的变量，或者 `CLAUDE_CODE_ENABLE_TELEMETRY` 不是 `1` 时报 `conflict`、不写：用户有自己的遥测，Phroura 不抢。
- **Codex**：在 `config.toml` 加 `[otel]`，写 `exporter = { otlp-http = { endpoint = "<地址>/v1/logs", protocol = "json", headers = { authorization = "Bearer <token>" } } }` 和 `log_user_prompt = false`（S36 用同样的键经 `-c` 测过）。已经有 `[otel]` 时报 `conflict`。
- 不打开 Claude 的 `OTEL_LOG_USER_PROMPTS`、`OTEL_LOG_TOOL_DETAILS` 和 Codex 记录提示词的开关。
- 改了只对之后新开的 agent 进程有效。面板按数据判断这个会话接没接上：账本里有这个会话的 OTel 条目就是接上了，最近一个请求结束 60 秒后还没有就是没接上。不看进程的环境：Claude 把 `settings.json` 的 `env` 用在自己的进程里，`/proc/<pid>/environ` 里没有（2026-11-23 实测）。

**5. 费用在查询时按价目表算。** 账本不存美元，价格改了或抄错了都能重算。

- 价目表内嵌在 helper 里，按模型 ID 匹配。每项带生效日期，请求按自己的日期取价。列有输入、缓存读、缓存写（5m、1h）、输出、长上下文的分档、fast 的倍率、web 搜索按次计的价格。
- 用户可以在 `~/.phroura/prices.json` 里覆盖或补充。
- 认不出的模型不给费用，另报"未定价的 token"。
- 价格在实现时从官方价格页抄，每项注明来源和抄录日期，不凭记忆写。
- 只用美元。
- Claude 有 `agentCost` 时，两者的差异写在悬停说明里。

**6. 右栏新的标签种类"会话数据"（名字待定）。**

- **谁能打开**：只有用户能开：右栏的"+"、命令面板，或者点 Chat 的上下文圆环。agent 不能开（不变量 4）。每个会话最多一个。
- **放什么**：一页总览加五个详情页（账单明细、首字时间、生成速度、上下文、请求）。总览上是四个数（API 折算、缓存命中、首字时间、生成速度，各自点进详情）、上下文圆环（指到图例的一项时只画那一项）、时间花在哪、最近 4 个请求；逐请求的列表、分布和走势都放在详情页。正在进行的请求（Claude 已经写了 `api-request` 行、回复还没来）写"请求中 · 3 秒"。失败的请求也列出来，写原因，不计费。
- **指标的定义**：
  - TTFT 依次取 OTel 测的、记录推算的、Codex 的整轮值，并标出是哪一种。
  - 生成速度 = 输出 token ÷（结束 − 开始 − TTFT）。没有 TTFT 就不显示，不拿端到端的速度顶替。
  - 上下文是这个请求的全部输入 token。
  - 缓存率 = 缓存读 ÷ 全部输入，合计按 token 加权。
- **上下文结构**：Claude 由 Phroura mod 多带上 breakdown 的 `categories`，经 `phroura context` 报上来（ADR-0038 的模块已经在取，只差传过来）。Codex 只显示总量和窗口；agy 不报窗口，只显示总量和走势。都不估算构成。
- **数据**：经通道 B 的新方法 `stats.subscribe`、`stats.unsubscribe`，按 agent 会话订阅。serve 直接读这个会话的记录（沿用 Chat 的按位置读），再合并账本里这个会话的 OTel 条目。只给显示着的标签订阅。
- **外观**：2026-11-23 用户看过三个方向（总览、瀑布、账单）的样稿，定为综合成总览加详情页，规则写在 DESIGN §9.11.10。图只用灰度和纹理，越深每个 token 越贵；状态色只表示状态，不用窑红。

**7. 长期统计这次只定接口。** 通道 B 的新方法 `stats.summary`：参数是时间范围和分组方式（按日或月、agent、模型、项目、账号、来源），返回 token 合计、费用、未定价的 token，以及 OTel 没覆盖的时段。页面放在哪、长什么样另写 ADR。连着几台服务器时，终端分别去要再合起来，账本不跨服务器同步。

## 后果

- **协议**：§2 的目录加 `stats/` 和 `prices.json`；新的一节写统计进程和 OTel 接收端；§6 加 `stats.subscribe`、`stats.unsubscribe`、`stats.summary`；§5.5 `agent.context` 加可选的 `categories`（`phroura context` 原样转交）；§7.6 setup 加 `--otel`。新方法和可选字段都不升版本。
- **DESIGN**：§9.11.10 会话数据，§11.4 多一块 OTel；主题加 `Stats` 一组 token（四档灰、圆环尺寸、大数字号）。
- **服务器**：多一个常驻进程，空闲时只是在等。账本每月大约 20 MB（按本机 16 天 36,237 个 Claude 请求估），旧月份压缩后小得多。helper 只用 `net/http`、`encoding/json`、`compress/gzip`，不变量 7 不受影响。
- **没开 OTel 的用户**：Claude 和 Codex 都少了旁路请求（真实工作里分别约占费用的 4% 和 token 的 0.2%，S36），Claude 的 TTFT 是推算的，Codex 没有逐请求的 TTFT。面板和统计都写明数据来源。
- **Claude 格式变了**：`api-request` 行哪天没了，只丢掉推算的 TTFT 和"请求中"。token 和费用在 assistant 行的 `usage` 里，不受影响。
- **范围外**：手机端不在本 ADR 里，以后要做可以直接用 `stats.*`。

## 已知限制

2026-11-23 对统计进程和 `setup --otel` 做过一次正确性核查，确认成立的八条已经修掉（协议 §6.35、§6.37、§7.6 里的上限和顺序），下面这些有意不修：

- **回环端口证明不了接收方**：服务器重启后、统计进程起来之前，别的本地服务先占了端口时，agent 会把 token 和事件发给它。token 只能用来往账本里灌假数据，账本只用来显示（协议 §8）。
- **记录里的自由文本**：`stats.changed` 带用户消息的前 120 个字和失败请求错误原文的前 200 个字，记录里本来就有的 token（两种都可能）会照样发给终端，和 Chat 相同。
- **符号链接**：记录只拒绝最后一级的符号链接，项目目录、`subagents/` 是链接时照样跟随，和 §6.13 的 Chat 一致；`prices.json` 跟随符号链接，也不查属主和权限，它只影响显示的费用。
- **私有目录在运行中被改名**：统计进程一直用启动时打开的 `stats/` 句柄。把它改名备份、在原处放一个新目录后，接收端照旧按备份里的 token 听、往备份里写；只放宽 `stats/` 的权限也不会让它关掉。下次启动才按新目录来。
- **撤销 Claude 的设置**：用户在 setup 写入之前自己就有 `OTEL_LOGS_EXPORTER: "otlp"` 等六个键里同样的值时，撤销会一起删掉；分不出是谁写的。
- **Codex 标记块之后的键**：用户在 `# phroura:end otel` 之后、下一个表头之前加的键属于 `[otel]` 表；撤销删掉表头后，它变成根或上一张表的键。块里的字符串值含有结束标记的文字时，检查和撤销报 `invalid target file`。
- **首次打开阻塞**：订阅的记录在挂起的网络文件系统上时，第一次打开会一直卡着。退订能放出名额，但那个 worker 和那次订阅的回复一直等着，通道断开时 serve 也可能等它。
- **socket 的权限窗口**：监听和 chmod 之间有极短的时间 socket 是默认权限；`run/` 是 0700，别的用户进不来。

## 考虑过的其他方案

- **只读 OTel**：补不了历史数据；接收端不在时就丢；Codex 没有费用；agy 根本没有 OTel。
- **只读记录**：Claude 和 Codex 都会漏掉旁路请求（S36），Claude 还不知道账号。保留下来，作为没开 OTel 时的退路。
- **本地代理**（把 agent 的 API 地址指向 helper）：能拿到每个 token 的到达时刻，但代理要经手凭据，违反 ADR-0043"只读现成的数、不碰凭据"；代理一出问题 agent 就断；agy 改不了地址。
- **读 agy 的 SQLite**：ADR-0061、0090 已经排除。
- **账本里存美元**：价格改了、抄错了都没法重算。
- **接收端放在 serve 里**：设备断开时事件全丢。合上笔记本让 agent 跑一夜是常态。
- **接收端放进无人代接的常驻进程**（ADR-0097）：那个进程有一个默认开的开关，关了它就退出。合在一起要修订 0097 的生命周期，换来的只是少一个空闲进程。
- **价目表放在终端**：手机端就得再抄一份 Dart 的。

## 验证项（spike S36）

S36 已经跑过，记录在 `spikes/36-session-stats/`：

1. **Codex 的 OTel 能用。** JSON 格式和 Bearer 头都没问题，留哪些事件、怎么配见第 3、4 条。事件里没有 `response_id`，按会话、时刻和 token 和记录对上了。Codex 的记录也漏旁路请求。交互模式（TUI）的旁路请求在真实工作里测过（第 3 条）；压缩、guardian 复核那段时间没发生，**没测**。
2. **Claude 两边按 `req_` 编号对得上**，6 个请求的 token 全部一致。
3. **旁路请求占多少**：小会话里占 Claude 自己算的费用的 12%。真实工作里（2026-11-23 至 24，用户自己的配置，15 小时）：Claude 8 个会话、648 个请求，记录漏掉的占它自己算的费用的 3.7%，其中压缩 3.1%、`prompt_suggestion` 0.6%、起标题约为 0；前后两半是 3.1% 和 4.5%；主线程和子代理的请求全在记录里。Codex TUI 18 个会话，漏掉的是预热和 gpt-5.6-luna 的小请求，占 token 约 0.2%。
4. **`usage.iterations` 怎么计费**：本机 36,252 个请求里没有一个多于一项，**验证不了**。实现时遇到多项，就按迭代分别用各自的模型计价。
5. **token 的口径**：Codex 的输入含缓存命中，输出含推理；agy 的输入不含缓存读。Codex 的缓存写在本机从来没出现过非 0，算不算在输入里**定不了**。
6. **进程被关掉时**：SIGHUP（`tmux kill-session`）之后，最后一批照样发出。`kill -9` **没测**。
7. **没有 `api-request` 行的版本**：本机 2.1.319 到 2.1.330 每个请求都有这种行，更早的版本本机没有。遇到时按第 2 条退回：`start` 缺省，不推算 TTFT。
