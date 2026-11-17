# ADR-0065 agy 接入委派：能被派活（tui、exec），当协调者用后台唤醒

- 状态：已采纳（用户 2026-11-17 定了"两个角色都做"和先跑真实 agy 的实测；第 3 级的结果见文末"验证结果"，V4 只到单元测试和 S26 的唤醒实测，第 4、5 级待验证）
- 日期：2026-11-17

## 背景

ADR-0061 接入 agy 时，委派的能力（ADR-0027 的"扩展"）取了最保守的值：不声明 `Spawn`（不能用 `tui` 模式派活给它），当协调者是 `WaitPoll`，不能打断。用户要 agy 两头都接上：Claude 能把活派给 agy 的预设，agy 自己也能用 `phroura delegate` 派活。

ADR-0027 要求接新的 harness 只填能力表、不改核心，"打断"和"等待方式"要先实测。S26（`spikes/26-agy-delegation/`，2026-11-17，agy 1.5.10）测了两头，和这份决定有关的结论：

| 问题 | 实测 |
|---|---|
| 首条 prompt | `agy -i "$(cat 文件)"` 起来就提交；以 `-`、`/` 开头、多行、引号、`$HOME`、反引号都原样到达，`/` 开头也不当斜杠命令 |
| hook | 继承 agy 的环境（`PHROURA_SPAWN` 在）；`PreInvocation` 每次模型调用前一次，`invocationNum` 每回合从 0 数；`Stop` 不带回复，但 hook 触发时记录已经写好 |
| 后台任务唤醒 | 回合以 `fullyIdle` false 的 `Stop` 结束，任务结束后 agy 自己开一个回合，载荷和用户发起的回合一样；只有记录分得出：用户回合的 `USER_INPUT` 在 `PreInvocation` 之前已经写好，唤醒回合的 `SYSTEM_MESSAGE` 之后才写 |
| 续接 | `agy --conversation <id> -i "…"`、`agy --conversation <id> -p "…"` 都接着同一个会话 |
| exec | `--output-format json -p "<prompt>"`，stdout 一行 JSON（`conversation_id`、`status`、`response`、`error`），失败退出码 1；`-p` 不读 stdin |
| 预设参数 | `--model`（系列名加 `--effort`，或带强度的 id 不加）、`--effort`、`--mode`、`--settings`、`--dangerously-skip-permissions`；**没有系统提示词的参数，关不掉提问工具** |
| 当协调者 | 长命令自动转后台任务，结束时 agy 带着输出（超过约 10 KB 截成预览，结尾保留）唤醒模型；输入框里的草稿不受影响；命令环境里有 `ANTIGRAVITY_CONVERSATION_ID`，没有任务 id |

## 决定

### 1. 能被派活：`tui` 模式

- `proto.Agents` 里 agy 的 `Spawn` 改为 true。启动行追加的适配器参数是 `-i "$(cat "$PHROURA_PROMPT_FILE")"`（Claude、Codex 是 `-- "$(cat …)"`），整行的其余规则不变（§6.12）。
- 回合的信号沿用 ADR-0061 装的两个 hook，**不加订阅，setup 不变**：

  | 事件 | 角色 |
  |---|---|
  | `PreInvocation`，`invocationNum` 为 0 | 回合开始（`phase: start`）；是不是接着上一回合见下 |
  | `PreInvocation`，`invocationNum` 大于 0 | `running`，没有角色 |
  | `Stop` | 回合结束（`turnEnd`）；`fullyIdle` 为 false 时 `bgWork` |

- **接着上一回合**（`continues`）：agy 被后台任务、子 agent 的回信唤醒时，hook 载荷和新回合一样。分辨要读记录，所以给适配器加一个可选的能力（`turnRefiner`）：派发出来的会话写回合事件之前，可以读文件补全这一条（只在 `PHROURA_SPAWN` 有效、所有守卫都通过、要写 spawn 目录时调用，受 hook 的总时限约束；不影响 `session.status` 的上报）。agy 的做法：读记录末尾（同 §6.12 的 1 MiB 窗口），找 `step_index` 等于 `initialNumSteps - 1` 的最后一行（`/rewind` 会重用下标，取最后一行）：
  - 是 `USER_INPUT`：新回合，`turnId` 取 `u<下标>`；
  - 是别的行（上一回合最后的 `PLANNER_RESPONSE`，`/compact` 之后是 `CHECKPOINT`）：接着上一回合（`continues`），不带 `turnId`；
  - 找不到（记录读不到、行还没写出来）：按新回合，不带 `turnId`。

  `/rewind` 之后重打的消息重用被回退的下标，`turnId` 和旧回合相同：折叠不开新回合，把旧回合当作被重新打开（§6.12 "结束"里的规则），`join` 拿到新回复。子窗格里很少 rewind，后果也只是回合号少一，记作已知限制，不在 id 里加时间。

  方向是"认不出就算新回合"：把用户在子窗格里打的一条算进上一回合，比把唤醒算成新回合更少见，后者只会让 `join` 拿到中间的回复、标上 `background`，照 §6.12 的已知限制处理。
- **回复**：`Stop` 不带回复，同一个能力在 `Stop` 时从记录里取：这个回合（最后一行 `USER_INPUT` 之后）最后一条有正文、不带 `tool_calls` 的 `PLANNER_RESPONSE`，写成回复文件（同 Claude、Codex 的 hook，超过 256 KiB 截断）。取不到就不带回复，读的一方照 §6.12 按 `turnId` 读记录。
- **没有事件的结局**（§6.12）：agy 的适配器按 `turnId` 找这个回合，最后一行是有正文、不带 `tool_calls` 的 `PLANNER_RESPONSE` 时算结束，同 Claude 要安静 30 秒；记录里没有打断的痕迹（Esc 之后只留 `USER_INPUT`），所以从不读成 `interrupted`。

### 2. 能被派活：`exec` 模式

- 预设模板的 exec 部分：程序 `agy`，参数 `--output-format json`，续接 `--conversation {id}`，尾部 `-p "$(cat "$PHROURA_PROMPT_FILE")" > "$PHROURA_RESULT_FILE"`，窗格留空。prompt 走参数（`-p` 不读 stdin），上限仍是 120 KiB，在单个参数的 128 KiB 以内。
- `result.md` 的解读：一行 JSON，`status` 为 `SUCCESS` 时取 `response` 作回复；别的 `status` 算 `child_error`，`error` 写到 stderr（同 Claude 的处理，截到 1 KiB、清洗控制字符）；`conversation_id` 非空时作 `agentSessionId`，续接用。认不出的形状照 §6.12 按原文。
- exec 的打断没测（S26 的测试作废），不声明。

### 3. 预设模板

`view.AgentInfo` 给 agy 加 `Spawn` 模板，只填实测过的参数：

| 项 | 值 |
|---|---|
| 模型 | `--model %s`，建议值是系列名：`gemini-4-hydrogen`、`gemini-4-argon`、`gemini-3.8-flash`、`claude-opus-5-5`、`claude-sonnet-5-5`（任意值照旧可填，带强度的 id 不要再选强度，agy 会报冲突） |
| 强度 | `--effort %s`：low、medium、high、xhigh、max（`--effort` 收这五个；哪个模型支持哪几档由 agy 判断，不支持时它报错） |
| 权限 | `--mode %s`：accept-edits、auto、plan |
| 设置 | `--settings`（一个 JSON） |
| 危险参数 | `--dangerously-skip-permissions` |
| 隐藏底栏 | 没有：底栏只有一行，换成什么都不打印的命令（S26）还占着这一行，省不出行，反而藏掉了"几个后台任务"的提示 |
| 速度档、禁用提问工具、系统提示词参数 | 没有 |

设置页的预设标签按 agent 列表的顺序排（Claude Code、Codex、…、Antigravity），不再按 kind 的字母序，否则多了 agy 之后第一个标签就成了它。模板没有速度档时，预设表单不显示"服务等级"这一项（已经存了档位的照旧显示，好看到它的问题）。

内置的两个预设（`default` 的 tui、`exec`）按现有规则自动出现。

### 4. 系统提示词放进第一条消息

agy 没有系统提示词的参数，而 ADR-0027 把长期规则放在预设的 `system` 里。不能就这样丢掉，也不往用户的配置里写自定义 agent 的文件。

- `proto.AgentSpec` 加 `SpawnSystemInPrompt`（只有 agy）。两端都按它：终端编译预设时不加系统提示词的参数（模板里没有这一项），照旧把 `system` 随 `agent.launch` 送出、卡片照旧分开显示；serve 启动时**不是续接**（没有 `resume`）就把它放在 prompt 的前面，写进 `prompt.md`，不写 `system.md`、不设 `PHROURA_SYSTEM_FILE`。格式是固定的英文（`proto.SpawnPromptWithSystem`），任务前面本来就有的来源行（"This task was sent by…"）兼作分隔：

  ```
  [phroura] Standing instructions for this whole conversation, from the user's preset:

  <system>

  [phroura] This task was sent by the agent in session <父会话>, not typed by the user here.
  <prompt>
  ```

- 续接时不再放：第一条消息在对话里，规则跟着对话走（相当于 Claude 的"续接沿用第一次的系统提示词"）。预设的 `system` 在两轮之间改了，新内容到不了已有的对话；预设指纹的变化照旧写进回执（ADR-0027），设置页的系统提示词一栏对 agy 加一句说明。
- 两者进同一个命令行参数（Linux 单个参数上限 128 KiB），所以 system 和 prompt 加起来按 prompt 的上限算（120 KiB），超出时 `agent.launch` 回 `invalid_params`，不建会话（`AgentLaunchParams.Validate`，终端和 serve 共用）。

### 5. 等批准、提问和打断：这一版不声明

- agy 没有报等批准、提问的 hook。委派的预设一般带 `--dangerously-skip-permissions`，批准框不出现；提问框关不掉，只靠尾段那句"不要开提问框"。万一开了，左栏照旧靠读屏标"等你"（ADR-0061），但折叠不知道，父 agent 不会因为它在 60 秒后被叫醒（`needs_user`），一直等到用户在子窗格里答完、回合结束。
- 用户在子窗格里按 Esc，没有事件，这一轮停在运行中；用户接着打字开了新回合时，按 §6.12 的"取代"读成 `interrupted`。
- 打断能力（`stop`）照旧 `NoInterrupt`：Claude、Codex 也还没过 S-stop。
- 以后要补，方向是给派发出来的 agy 用 `--settings` 注入 `phroura statusline agy`（只对这个会话，不改用户的设置）：它的输入有 `tool_confirmation_pending` 和 Esc 之后的 `idle`。另写 ADR。

### 6. 当协调者：后台唤醒

- agy 的 `CoordinatorWait` 改为 `WaitBackground`（S26 测过唤醒、草稿和输出）。`delegate`、`send`、`await` 照旧等到结果才退出，agy 把它们当作后台任务，结束时以自己的系统消息唤醒模型、带上输出。
- 已知的限制：
  - 输出超过约 10 KB 时通知里只有预览和完整输出的文件路径，结尾保留；委派的结果一般远小于这个，`next:` 行在结尾。
  - 用户按 Esc 打断协调者之后才结束的后台任务，通知要等下一条用户消息才到（S25）；agy 重启会停掉后台任务。两种情况都靠父会话那一行的"有未读结果"（ADR-0027）和 `phroura await` 取回，子 agent 不受影响。
- reference skill 不改：它本来就写"能在后台运行就放进后台，否则照 `next:` 行做"。agy 的 skill 目录是 `~/.gemini/config/skills/`，和别的 agent 一样由用户自己放（ADR-0016、0027）。

### 7. Chat 里的委派卡片

- 适配器的 caller 能力（§6.12）：`conversation` 取环境变量 `ANTIGRAVITY_CONVERSATION_ID`（要过 `^[0-9A-Za-z_-]{1,64}$`），`task` 没有。agy 的 Chat 读者认主对话的记录，标识是 `brain/<id>` 的 `<id>`。
- 没有任务 id，卡片按 ADR-0052 的近似放：命令开始时刻之前最后一次工具调用的下面。agy 的工具调用时间是秒精度，同一秒里的几次调用可能放错一格。

### 8. 不变的

- hook 的订阅、setup 的目标、不变量 6 都不变：新的能力只在 hook 已经要写 spawn 目录时读记录，照旧不输出、1 秒内结束、退出码 0。
- 协议不加方法、不加字段；改的是 §5.5 的等待方式、§6.12 的启动参数、`result.md` 的解读、折叠的说明和 caller，附录 B 的 agy 一节。协议版本不升。

## 后果

- 改动面：`proto.Agents` 的 agy 一行（`Spawn`、`CoordinatorWait`、`SpawnSystemInPrompt`）；helper 的 agy 适配器（启动参数、`ParseTurn`、记录里的回复和结局、exec 结果、caller、Chat 的对话标识）和一个新的可选接口；serve 的启动（系统提示词并进 prompt）；`view.AgentInfo` 的模板、设置页的一句说明和 locales；protocol.md；ADR-0061 的状态。
- agy 的 hook 在派发出来的会话里多读一次记录末尾（回合开始和结束各一次），在 hook 的时限之内。
- 系统提示词放在第一条消息里，模型看到的是用户消息里的一段规则，约束力可能弱于真正的系统提示词；Chat 和会话列表里第一条用户消息会带着这段规则。
- 父 agent 等 agy 子 agent 的提问框不会被叫醒，Esc 之后的一轮要等用户接着打字才有结局（第 5 节）。
- 这些都依赖 agy 没有承诺的行为（hook 触发时记录已经写好、唤醒回合的写入顺序、exec 的 JSON 形状），agy 升级要回归，清单在 S26。

## 考虑过的其他方案

- **订阅 `PostToolUse` 认唤醒**：后台任务结束时它紧挨在唤醒回合的 `PreInvocation` 前面。要改 setup、让已经装过的用户重装，还要和普通工具调用的 `PostToolUse` 区分，不如读记录直接。
- **折叠里按位置推断**：上一回合带 `bgWork` 结束、之后的开始都算接着。用户在子窗格里打的字会被吞进上一回合，而且这是核心里的规则，要按 kind 开关。
- **自定义 agent 带系统提示词**（`--agent`）：要往用户的 agy 配置里写 agent 文件，会换掉默认 agent 的人设、工具和规则的继承方式。
- **`--settings` 带系统提示词**：没有这个键。
- **协调者先用 `poll`**：每次等待都花一个模型回合；agy 的唤醒已经测过，和 Claude 的 W1 同样的结论。
- **现在就注入状态栏**：能补上等批准和 Esc，但要让 helper 的状态栏命令也写 spawn 目录、和隐藏底栏共用一个槽，范围大一倍；先把派活和等待做通。

## 验证项

| 编号 | 内容 | 级别 |
|---|---|---|
| V1 | 适配器的单元测试：启动参数、`ParseTurn` 的映射、接着上一回合的判定（用户回合、唤醒、`/compact`、找不到行、`/rewind` 的重复下标）、记录里的回复和结局、exec 的三种结果、caller；夹具取自 S26 的真实记录和 hook 载荷，脱敏 | 1 |
| V2 | 预设编译：模板各项、系统提示词不出参数、设置页的说明；serve 把系统提示词并进第一轮的 prompt、续接不并、超长回 `invalid_params` | 1、2 |
| V3 | 对真实 agy：serve 驱动 `agent.launch` 起一个 `tui` 子 agent，带系统提示词，回合里把命令转成后台任务，`join` 拿到唤醒之后的最终回复；`--resume` 续一轮；`exec` 一轮 | 3 |
| V4 | 对真实 agy 当协调者：在 agy 里跑 `phroura delegate`，被唤醒并读到结果 | 3（假通道 A）、5 |
| V5 | Windows 真机：卡片、左栏、Chat 里的委派卡片 | 4、5 |

## 验证结果

2026-11-17，开发机，agy 1.5.10。

- **V1（第 1 级）**：`internal/helper/agent_agy_spawn_test.go` 等，夹具是 S26 真实记录和 hook 载荷的精简片段（`internal/helper/testdata/agy/spawn/`）。覆盖用户回合、后台任务唤醒（`PLANNER_RESPONSE` 和 `/compact` 之后的 `CHECKPOINT`）、续接后的第一条、`/rewind` 的重复下标、找不到行和读不到记录，回复和结局、exec 的四种结果、caller 和 Chat 的对话标识。实现由 Codex 写（`phroura delegate`），主会话审过 diff、补了范围外的一处测试。
- **V2（第 1、2 级）**：预设模板、标签顺序、表单（没有服务等级、系统提示词的说明）的无窗口测试；serve 首轮并入、续接不并、没有 `system.md` 和 `PHROURA_SYSTEM_FILE`；`AgentLaunchParams.Validate` 的长度检查。设置页的参考截图刷新过、看过。
- **V3（第 3 级）**：这个提交构建的 helper 放进假的 HOME，hook 换成 Phroura 的 agy 条目，单独的 tmux server，直接用 NDJSON 驱动 `phroura serve --stdio --tmux-socket` 的 `agent.launch`（没有终端），再用 `phroura join` 取结果：
  - `tui` 首轮带系统提示词（一个暗号），任务是把 `sleep 40` 转成后台任务、结束后回输出和暗号。事件依次是 `PreInvocation` 开始（`turnId` `u0`）→ `Stop` 带 `bgWork` 和过渡句 → 唤醒的 `PreInvocation` 带 `continues` → `Stop`（`u0`）带最终回复。`join` 返回最终回复，含暗号，`background` 为 false。
  - 续接（`--conversation`，又给了一个不同的 system）：`prompt.md` 里没有系统提示词，回合 `u6`，模型回的是第一轮的暗号。
  - `exec` 带系统提示词：回复取自 `response`，`agentSessionId` 取自 `conversation_id`；`--model` 写错时是 `child_error`，stderr 带 agy 的错误文字。
- **V4**：没有对真实 agy 跑 `phroura delegate`（要终端或假的通道 A）。依据是 S26 的唤醒实测（45 秒、25 分钟加 `/compact`、草稿、约 10 KB 的截断）和 caller 的单元测试。
- **V5**：没跑。
