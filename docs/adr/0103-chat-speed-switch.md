# ADR-0103 Chat 和手机的模型选择器能切换速度，账本记 Codex 的服务等级

- 状态：已采纳（速度一节在选择器里的排法已被 ADR-0113 修订）
- 日期：2026-11-24

## 背景

ADR-0102 只给子代理预设加了极速，留下两个缺口：

- Chat 和手机的模型选择器不能切换速度。ADR-0056 当时没做 Claude 的 `/fast`（开了要另扣额度，记录解析里也没有它），Codex 的速度从来没有入口。
- 会话数据的账本（ADR-0101）不记 Codex 的服务等级：Codex 的行没有 `speed`，快速、极速的请求都按标准价算。

S37（`spikes/37-speed-switch/`，Codex 0.170.0、Claude Code 2.1.331）实测的要点：

- **Codex** 的 `/model <id> --reasoning=<等级> --speed=<档位>` 在第一条消息前后都能切速度。档位是 `standard`、`flex` 加上模型目录里 `service_tiers` 的 `id`（`priority`、`ultrafast`），目录里没有的被拒、状态行不变。不带 `--speed` 时，新模型有当前档位就保留，没有就回到标准。状态行在等级后面多一个词（`GPT-6.2-Sol high fast`、`ultrafast`、`flex`）。记录里只有 `thread_settings_applied` 的 `service_tier` 写档位（`priority`、`ultrafast`、`flex`，标准写 `default`），写的是生效的档位，总在同一回合的 `token_usage_record` 之前。OTel 的 `response.completed` 也带 `service_tier`，值同请求，旁路请求是空的。服务器限流时把快速降成标准，记录和 OTel 都看不出来。
- **Claude** 的 `/fast on`、`/fast off` 都写进记录（`Fast mode ON · …`、`Fast mode OFF`），不弹确认框，同时改用户 `settings.json` 的 `fastMode`（所以也决定新会话）。不带参数的 `/fast` 打开一个要作答的面板。在 Sonnet、Haiku 上 `/fast on` 会顺带把型号换成 Opus；开着快速切到 Sonnet 时 `/model` 的输出末尾写 `· Fast mode OFF`，切回 Opus 写 `· Fast mode ON`：快速是跟着支持它的型号生效的偏好。开着时 `api-request` 行的请求参数带 `speed: "fast"`，assistant 行的 `usage.speed` 是 `fast`；关着时参数里没有 `speed`，`usage.speed` 是 `standard`。
- **价格**（`developers.openai.com/api/docs/pricing`，2026-11-24 抄录）：快速是标准的 2 倍（价目表里已有的 `fast: 2` 不变）；极速只有 GPT-6 Astra、GPT-6.1 Sol（6 倍）和 GPT-6.2 Astra、GPT-6.2 Sol（2027-02-28 之前 3 倍，2027-03-01 起 6 倍，按太平洋时间）。两种都是对各类 token 单价（含缓存、长上下文）同一个倍数。
- **flex** 只给 API 按量付费的用户，订阅用不了，官方正在收，6.2 系列已经没有。这次整个不支持。

## 决定

### 1. Codex：速度跟着型号和等级一起选

- `chat.models` 的 Codex 目录每项加可选的 `tiers`，规则同 `agent.models`（§6.27，ADR-0102）：取 `service_tiers[].id`，按目录顺序。
- 选择器在等级下面加一行"速度"：标准、快速（`priority`）、极速（`ultrafast`），只列所选型号 `tiers` 里有的这两档加标准；一档都没有的型号不显示这一行。别的档位（包括 `flex`）不列。
- `chat.model` 的 Codex 参数加可选的 `speed`，取自 proto 的固定表：`standard`、`priority`、`ultrafast`。只在用户改了速度时带，命令是 `/model <id> --reasoning=<等级> --speed=<档位>`；只改型号或等级时照旧不带，由 Codex 自己保留或回到标准。serve 不查目录，能不能用由 Codex 判断（同 ADR-0030 对型号的做法）。
- 当前的速度：
  - 有记录时，§6.13 的模型设置加 `speed`，取 `thread_settings_applied.thread_settings.service_tier`：`priority`、`ultrafast` 原样，`default` 记作 `standard`，别的值（`flex`）当作没给：模型设置按字段合并，`speed` 留着之前的值。切换的结束条件照 ADR-0030：等记录里的型号、等级都变成目标，带了速度的还要速度也变成目标。
  - 第一条消息之前读状态行（ADR-0082）：等级后面的词是 `fast`、`ultrafast`、`flex` 时先去掉它再按原规则读型号和等级；`current` 带上 `speed`：`fast` 记作 `priority`，`ultrafast` 原样，没有这个词是 `standard`，`flex` 时不带。这也修好了现在状态行带速度时读不出型号的问题（S37）。回车后重读状态行的结束条件把速度也算进去：型号、等级、速度有一样和粘贴之前不同就算换了。
  - 选择器按钮上模型名后面写速度的短标签（快速、极速），标准和不知道时不写。

### 2. Claude：快速是一个开关

- 固定命令表（proto，ADR-0056）加 `/fast on`、`/fast off`。`chat.model` 的 Claude 参数加可选的 `fast`（布尔），和模型、强度、Ultracode 一样一次只给一项。不发不带参数的 `/fast`。
- 桌面选择器在 Ultracode 旁边加"快速"开关；手机放进表单（同 Ultracode），不放在滑条上：它按更高的费率计、改的是用户设置，不是一拨就该到的东西。说明写明：按更高的费率计、会存为新会话的默认值、当前型号不支持时 Claude 会换成 Opus。
- 当前的状态：§6.13 的模型设置的 `speed` 取 `fast` 或 `standard`，来源：
  - `/fast` 的输出：去掉 ANSI 转义序列后，以 `Fast mode ON` 开头（前面可以有 `↯` 和空格）是 `fast`，正文里有 ` · model set to \`<名字>\`` 时同时给出 `name`；以 `Fast mode OFF` 开头是 `standard`。`Fast mode unavailable: …` 不给字段，Chat 里照常显示这一行命令输出，用户看得到原因。
  - `Set model to \`…\`` 的输出末尾是 ` · Fast mode ON` 或 ` · Fast mode OFF` 时同时给出 `speed`。
  - `api-request` 行（`repl_main_thread`）：`params.speed` 是 `fast` 时 `fast`，没有 `speed` 时 `standard`。
  - 状态栏（ADR-0037）：§5.5 `agent.model` 加可选的 `speed`，Claude 状态栏 JSON 的 `fast_mode` 为 `true` 时 `fast`、为 `false` 时 `standard`，不是布尔值时不带。第一次请求之前，用户的 `fastMode` 默认开着时，只有它能让选择器显示对。
- 几项一起改时按型号、强度、Ultracode、快速的顺序一条一条发（ADR-0056），快速放最后：`/fast on` 可能换型号，放前面会被后面的 `/model` 改回去。完成的判断照 ADR-0024：等记录里出现文字和命令相同的用户行。

### 3. 账本记 Codex 的服务等级，价目表加极速

- Codex 从记录抽请求时，记下最近一行 `thread_settings_applied` 的 `service_tier`，写进之后每个请求的 `speed`：`priority` 记作 `fast`（和 Claude 共用一个词，价目表的 `fast` 倍率两家都按它），`default` 记作 `standard`，别的值原样（`ultrafast`、`flex`）；没有这种行（旧版本）时不写。
- OTel 的 `codex.sse_event` 里的 `service_tier` 按同样的规则写进 OTel 行的 `speed`；合并时记录有就用记录的（§6.35 现有的规则）。旁路请求的 OTel 行没有这一项，按标准算。
- 价目表每段加可选的 `ultrafast` 倍率，同 `fast` 只乘各类 token 的单价、不乘搜索费。`speed` 为空或 `standard` 按原价；`fast`、`ultrafast` 乘对应的倍率；这一段没有对应倍率、或者是别的值（`flex`、以后的新档位）时，这个请求的 token 算"未定价"，不按标准价顶替（ADR-0101 第 5 条"认不出的不给费用"）。内嵌价目表照上面的官方价格补上，GPT-6.2 两个模型分两段（`2024-01-01` 起 3、`2027-03-01` 起 6）。

## 后果

- 协议加的都是可选字段，不升版本：§5.5 `agent.model` 和 §6.13 模型设置的 `speed`；§6.16 Codex 目录项的 `tiers`、`current` 的 `speed`；§6.23 `chat.model` 的 `speed`（Codex）和 `fast`（Claude）；§6.35 账本 `speed` 的取值和价目表的 `ultrafast`。手机用到的部分（模型设置、目录、`chat.model`）Dart 那边同步，测试向量取自 protocol.md。
- ADR-0056 的"速度这次不做"被取代；ADR-0082 读状态行的规则多一步去掉速度词。
- 记录和 OTel 都看不出服务器降级，账本按请求的档位算，降级时会多算。价目表按 UTC 日期切段，GPT-6.2 的 3 倍转 6 倍在太平洋时间 3 月 1 日零点，前后差 8 小时。
- Claude 的快速在组织没开、没有用量额度时不可用，选择器照样给开关，发了之后 Chat 里显示 `Fast mode unavailable` 的原因。终端不预先判断：可用性要 Claude 自己去服务器查。
- 在终端里切到 `flex` 的 Codex，记录里的模型设置不更新 `speed`，选择器沿用之前知道的速度（可能显示成标准或快速），不显示 flex；第一条消息之前读状态行时 `current` 不带速度，速度一档都不选中。账本把这些请求算未定价。
- Codex 状态行、Claude 命令输出的写法随版本变；读不出速度只是选择器不知道当前值，不影响切换。

## 考虑过的其他方案

- **Codex 的速度做成独立的命令**（`/model --speed=<档位>`）：能用，但和型号、等级分两次发、两次等记录。一条命令一起改更简单，也和 ADR-0030 的结束条件一致。
- **每次都带 `--speed`**：选择器读不出当前速度（旧版本、状态栏截断）时会把速度冲成选择器以为的值；只在改了才带，Codex 自己的规则正好是想要的。
- **支持 flex**：订阅用户用不了，官方在收，6.2 系列没有。
- **Claude 的快速放在手机的滑条上**：滑条一拨就到，快速另扣额度、改的是用户设置，同 Ultracode 放表单。
- **账本里 Codex 原样存 `priority`**：价目表就要认两个词；在抽取时归一成 `fast` 更省事。
- **按 OTel 的 `service_tier` 判断实际档位**：S37 实测它报的也是请求的档位，看不出降级，没有比记录多给什么。

## 验证

- 第 1、2 级：proto 的测试向量取自 protocol.md；helper 用 S37 的屏幕和记录片段做夹具（状态行带速度、`thread_settings_applied` 的几种取值、Claude 的 `/fast` 输出带颜色码、`/model` 末尾的快速、`api-request` 的 `speed`）；价目表的倍率和未定价；桌面和手机的选择器无窗口测试，导出截图看过。
- 第 3 级：S37 的探针换成这棵树构建的 serve，对真实 Codex 切速度、读回，对真实 Claude 开关快速（`CLAUDE_CODE_SKIP_FAST_MODE_ORG_CHECK=1`），统计进程从这些记录抽出 `speed`、算出极速的费用。
- 第 4、5 级：Windows 真机和手机真机，用户在开发通道里看。
