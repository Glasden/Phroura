# ADR-0125 委派的一轮以 STATUS 为准结束：后台还有活时不再 60 秒就交付

- 状态：已采纳（2026-11-26，用户在对话里定下）
- 日期：2026-11-26

## 背景

2026-11-26 派 agy 的 `Neon-swarm-mode` 预设做一个只读调研（`swarm-probe`）。协调者第一回合起了 3 个成员就停下，回复是"等各成员汇报后汇总"，没有 STATUS 行。之后留言板的新留言把它叫醒了几次，开始后 5 分钟才写出带 `STATUS: done` 的报告。事件文件里：

| 时刻 | 事件 |
|---|---|
| 07:47:47 | 第 1 回合开始 |
| 07:49:09 | `Stop`，`bgWork: true`（agy 的 `fullyIdle` 为 false） |
| 07:49:18–07:49:43 | 又跑了两段，两次 `Stop` 都带 `bgWork` |
| 07:50:09 | 第一个带 `bgWork` 的 `Stop` 满 60 秒，这一轮结算 |
| 07:51:00–07:52:45 | 又被唤醒，最后的 `Stop` 不带 `bgWork`，回复带 `STATUS: done` |

`delegate` 在 07:50:09 返回 `no_report`。文本结果里看不出后台还在跑（`interim` 只在 `--json` 里），`next:` 是 `send` 和 `close`：照着 `close` 做，就把还在干活的 swarm 关掉了。之后再 `show`，CLI 重新折叠事件，结论成了 `claimed`；serve 记下的是结算那一刻的结局（`annotateDelegation` 的缓存），Chat 的结果卡和子代理面板按它显示 `no_report`。两边说法不一。

根子是 ADR-0016 给 `spawn`/`join` 定的规则（protocol §6.12"后台任务"）：带 `bgWork` 的 `Stop` 最多再等 60 秒，到时以当时最新的回复结束、标 `background`。那时没有 STATUS 约定，回合结束是唯一的完成信号；长驻进程、循环任务永远清不掉后台列表，必须有上限。委派（ADR-0027）后来加了 STATUS 约定，结算却仍沿用这条 60 秒。

碰得到的不只 swarm：

- **Claude**：`Stop` 的 `background_tasks` 列着后台的子代理、工作流、Bash。按 ADR-0044 的实测，直接分派的原生子代理一律在后台跑，父回合可以先结束，所以子代理跑过 60 秒的委派都会假结束。
- **agy**：子代理、工作流、转到后台的命令、swarm 都让 `fullyIdle` 为 false，它们有了结果 agy 自己开回合唤醒（ADR-0065、0110）。
- **Codex**：0.172.0 的多 agent 工具是 `spawn_agent`、`wait_agent` 等。模型用 `wait_agent` 在回合里等，回合就不结束，没有假结束；不等就结束回合时，同日用 `codex/exp` 实测（`codex-sub-probe`）：子代理 75 秒后结束（`SubagentStop`），之后 3 分钟父对话没有新回合，记录里只在旧回合下记了一条 `SubAgentActivity`。也就是 ADR-0016 的结论仍成立：子代理的结果要到下一条 prompt 才交给模型，父回合不会被唤醒。这一轮在第一个 `Stop` 就结算成 `no_report`，文本结果里也没提子代理还在跑；子代理改文件的话，这时的事实（`end.json`）也不全。

信号都已经有了（`bgWork`、`continues`、`SubagentStart`/`SubagentStop`），错在结算规则：把"回合停下"当成了"任务做完"。

用户另外要求：久不动时提醒协调者要有开关，设置要到服务器上（等待进程跑在服务器上），开着时固定安静 30 分钟提醒一次。

## 决定

只改委派的结算：`delegate`、`send`、`await`、`show`，以及 serve 放进快照和 Chat 的 `verdict`。`spawn`/`join` 没有 STATUS 约定，§6.12 的 60 秒照旧。新规则只用事件文件里与 kind 无关的事实（`turnEnd`、`bgWork`、`continues`、`phase` 的 `subagent_start`/`subagent_stop`、`at`、`e`），留在不认 kind 的核心里（ADR-0027 的 `TestDelegationCoreKindAgnostic`）。

### 1. 结算看 STATUS、后台和子代理

第 1 回合有了回复之后，按顺序取第一条成立的：

| 情形 | 结论 |
|---|---|
| 最新的回复有 STATUS 行 | 马上结算，后台还有活也一样，不再等 60 秒 |
| 没有 STATUS 行，最近的结束事件带 `bgWork`，或者这一回合还有没结束的子代理 | `working`，不设时限 |
| 没有 STATUS 行，以上都没有 | 照旧结算，`no_report` |

"最新的回复"是这一回合到此刻最后一个结束事件的回复，含 `continues` 的唤醒回合（§6.12 已经把它们归进这一回合）。进程退出、会话没了、来了不带 `continues` 的 `UserPromptSubmit`（用户在子窗格里打字），照 §6.12 以当时的回复结束，结论按回复和进程算，同现在。

"没结束的子代理"是这一回合里 `SubagentStart` 了、还没有 `agentId` 相同的 `SubagentStop` 的（§6.12 已经在数，就是 `subagents` 那个事实）。

后台的活有了结果，agent 被唤醒、再写一个回复：有 STATUS 就结算；还是没有、也不再带 `bgWork`，就是 `no_report`。最后一个子代理结束后 10 秒内没有开始新回合（harness 不唤醒父回合，Codex 就是这样），按当时的回复结算，带上 `subagents` 这个事实（第 5 条）。规则里不分 harness：哪天 Codex 改成唤醒父回合，只要它的适配器把唤醒标成 `continues`，这一轮就会等到那个回合。

### 2. 后台久不动时提醒一次，不结算；有开关

第 1 条第二行的 `working`，事件文件 30 分钟没有新行时，等待进程（`delegate`、`send`、`await`）返回一次：结论仍是 `working`，退出码 5，结果里多一行 `quiet: background work or sub-agents still running, no report for 30m`，`next:` 是 `phroura await <名字>`。漏写 STATUS、又留下长驻进程的 agent 不会让协调者永远睡着；真在干活的 swarm 也不会被截断。

一段安静按它开始前最后一行事件的 `e` 区分，做法同 §7.8 的 `needs_user`：返回之前在这一轮目录的 `flock(LOCK_EX)` 下写进 `quiet` 文件，之后的等待进程看到同一个值，就不再为这段安静返回；有了新事件、又安静满 30 分钟，再返回一次。写不进去（沙箱）时照样返回，退化成至少一次。30 分钟写死，只有开关。

**开关**：桌面设置的子代理页，"派发时"一段里，排在"没有设备在线时也启动免确认的子 agent"（ADR-0097）后面，叫"后台久无动静时提醒派活的 agent"，说明写：子 agent 留在后台的工作 30 分钟没有新动静、也还没交报告时，叫醒派活的 agent 一次，它可以接着等或者告诉你；关着时一直等到有结果。默认开（缺省，不存），存在 `settings.json` 的 `subagents.quietRemind`。它说的是用户自己的习惯，按 ADR-0086 第 1 条归本机层，同"没有设备在线时"那个开关。

设置经通道 B 的 `presets.set` 写到每台服务器（§6.30），新的可选字段 `quietRemindOff`，省略为 false，写进 `~/.phroura/presets.json`。等待进程读这个文件：文件没有、读不出，或者值不合格，都按开着算（宁可多提醒一次，不让协调者睡死）。桌面改了开关就重发 `presets.set`，同别的子代理设置。服务器上的 agent 改得动这个文件，但它只决定协调者多久被叫醒一次，不放宽任何权限（ADR-0086 第 3 条担心的是这个）。

### 3. 结算之后不再变

结算那一刻的回复和结论就是这一轮的结果。结算时把那条回复所在事件的 `e` 记下，之后 serve 和 CLI 都按它取回复，`show`、`await` 不再每次折叠出更新的回复。serve 的缓存本来就是这个意思，这里让 CLI 跟它一致。

按第 1 条，结算只发生在 agent 声明了 STATUS，或者后台已经没活、子代理都结束了、进程不在、用户插手的时候。之后再有回复，要么是用户自己的回合，要么是 agent 没守约定，用户看会话就行；要让协调者知道，`send` 下一轮。

### 4. STATUS 约定加一句

`Tail` 在 STATUS 那几行之后加：

```
If you start sub-agents, background tasks or other agents, write the STATUS line only after you have their results; messages before that must not start with STATUS. If they do not resume you when they finish, wait for them in this turn.
```

STATUS 成了结算的主信号，提前写就提前结算（第 3 条），所以要明说。后半句是给不唤醒父回合的 harness（Codex）的，措辞不点名。

### 5. 文本结果写明后台和子代理

- 结算时最近的结束事件带 `bgWork`（声明了 STATUS，后台还开着东西，比如 dev server），文本结果在 `changes` 那一行之后加 `background: still running when this round settled; close may not stop it`。`--json` 的 `interim` 照旧。
- 结算时带着 `subagents` 事实（子代理在最后一个回复之后才结束，或者声明了 STATUS 时还没结束），加 `subagents: native sub-agents had not finished when the last reply was written; their results are not in it`，`next:` 的第一条是 `phroura send <名字> <brief>`：Codex 在下一条 prompt 时才把子代理的结果交给模型，`send` 一轮让它汇报就拿得到。`--json` 加 `facts.subagents`（布尔）。

后台还有活、子代理还在跑时不会再出现 `no_report`（第 1 条），也就没有"只给 `send`、`close`"的中间结果了。

### 6. Codex

规则里不单列 Codex。它用 `wait_agent` 在回合里等时本来就没有假结束；不等就结束回合时，按第 1 条等到子代理都结束、再等 10 秒，结算成 `no_report` 并写明 `subagents`。比现在多等了子代理的时间，换来的是事实完整（子代理改的文件都在里面）、工作树稳定，协调者不会在子代理还在写的时候就去审 diff。第 4 条的后半句（"不会唤醒你就在回合里等"）是为了让它直接用 `wait_agent`，一轮拿到完整的报告。

## 后果

- 起了 swarm、后台子代理、工作流、后台命令的委派，协调者拿到的是真正的最终报告。swarm-probe 会在 07:52:45 结算为 `claimed`，中间不返回。
- 协调者可能多等。漏写 STATUS 又开着长驻进程的 agent，开关开着时第一次返回要 30 分钟（现在是 60 秒），之后每安静 30 分钟返回一次，每次花协调者一个回合；开关关着就一直等，只靠用户看左栏。
- Codex 起了子代理又不等的委派，结果晚到子代理结束之后，内容和现在一样只有父代理那句话，要 `send` 一轮才拿到子代理的结果。
- 提前写 STATUS 的 agent 提前结算，后面真正的报告不在结果里。靠第 4 条约束，违约时用户在会话里看得到。
- serve 和 CLI 对同一轮的说法一致，结果卡不再停在中间结论。
- 要改的文档：protocol §6.12（委派的结算另写一段，`spawn`/`join` 的 60 秒不动）、§6.30（`quietRemindOff`）、§7.8（结论表的 `working`、`quiet` 文件和等待进程的返回、文本结果的 `background`、`subagents` 行、`next:`、`facts.subagents`）；DESIGN §11 子代理页加开关；locales；`docs/skills/delegate` 的读结果表加"带 `quiet` 的 `working`"和 `subagents` 行；`delegate`、`await` 的 `--help`。设置页的参考截图要刷新。
- 事件折叠是文件的纯函数，第 1 级就能测全；第 3 级只为确认真实 harness 的信号和这里的假定一致。

## 考虑过的其他方案

- **按能力表区分 harness 会不会唤醒父回合**（同 ADR-0027 的 `CoordinatorWait`）：Codex 不唤醒就照旧马上交付。规则会多一个 kind 相关的分支，Codex 一改行为就要改表；等子代理结束本身还让事实完整，按事件判断就够了。
- **把 60 秒调长**：还是猜。swarm、长测试照样会超，短的白等；STATUS 是现成的明确信号。
- **只认 STATUS，没有就一直等、不返回**：漏写 STATUS、又留了 dev server 的 agent 永远不交付，协调者永远不醒，用户只看到一直"进行中"。
- **按 agents 快照（ADR-0044、0110 读出的子代理、工作流、swarm 状态）判断还有没有活**：更准，但 Claude 的后台 Bash、Codex 的子代理读不到，还要把按 kind 读文件的代码拉进核心；hook 的 `bgWork` 已经覆盖这些情况。以后可以拿它丰富 `quiet` 那一行的说明。
- **只靠约定让 agent 在回合内等**（`swarm_wait`、阻塞地取子代理结果）：各 harness 做法不同，agy 的 swarm 协调者本来就靠留言唤醒，模型也不一定照做。写进约定（第 4 条）作补充，不作唯一手段。
- **Stop hook 用 `decision: block` 不让 agent 停**：要放宽不变量 6，ADR-0027 已经否决。
- **自动催报告**：ADR-0027 说唯一安全的催法是续接，要重启一次，后台的活会被一起停掉。

## 验证

- **第 1 级**：`internal/delegation` 和 helper 的折叠、结论测试。夹具用 swarm-probe 和 codex-sub-probe 两份事件文件的脱敏版（会话 id、路径换掉）：swarm-probe 在 07:50:09 时是 `working`，07:52:45 之后是 `claimed`；codex-sub-probe 在 08:22:25 到 `SubagentStop` 之后 10 秒是 `working`，之后是 `no_report` 带 `subagents` 行和 `send`；STATUS 加 `bgWork` 马上结算并带 `background` 行；没有 STATUS、没有 `bgWork`、没有没结束的子代理是 `no_report`；安静 30 分钟返回一次，同一段不返回两次，有新事件后再返回；`quietRemindOff` 为 true 时不返回，文件没有、值不合格时照返回；进程退出、用户插手照旧；结算之后 `show` 的回复和结论不变；serve 和 CLI 给同一个结论。`presets.set` 的新字段补测试向量。
- **第 2 级**：设置页的开关，导出截图看。
- **第 3 级**：真实 agy 的 swarm 预设、真实 Claude 起一个跑过 60 秒的后台子代理、真实 Codex 起子代理不等，各派一次，前两个 `delegate` 直接拿到最终报告，Codex 的在子代理结束后交付并写明 `subagents`。
