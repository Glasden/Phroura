# ADR-0127 agy 停下来等 swarm 留言的回合不发通知

- 状态：已采纳（2026-11-26，用户同意；第 2 级全过；第 3 级只做了回放：oci1 上这次 swarm 的完整记录 146 行，14 个回合结束点里 11 个认作 `parked`、3 个带回复，和实际一致；没对真实 agy 跑 swarm，`terminationReason` 没实测；Windows、手机真机没跑）；`terminationReason` 2026-11-27 实测是 `TERMINAL_CUSTOM_HOOK`，第 2 条"出错的几种不读记录"因此让本决定在桌面上没有生效，已被 ADR-0128 修订
- 日期：2026-11-26

## 背景

2026-11-26，oci1 上 reqtest 会话的 agy 1.5.18 跑 `/swarm`，五个 worker 只读审查项目。协调者第一轮派出成员后回复"已启动……"，之后每当留言板来了新留言，agy 插一条 `[swarm] new board message #N` 的 `SYSTEM_MESSAGE` 叫醒它，它读完留言、看一眼 swarm 状态，最后调用 `swarm_wait` 结束这一轮。15:31 到 15:40 之间这样醒了五次，每一次 agy 都跑 `Stop` hook，终端每次都发了正文为"已回复"的通知。用户说是"回合假结束仍然发通知"。

原因：

- `swarm_wait` 是 agy 的终止步骤。它的工具说明写着 "It ends your turn immediately, so put any `post_message` in the same response"，二进制里还有 "reached terminal step type. Exiting."。这样结束的 `Stop`，`terminationReason` 按 agy 内置的 hook 文档应当是 `TERMINAL_STEP_TYPE`（没有实测载荷）。ADR-0122 只给取消和出错的几种 `end`，其余的照旧读记录。
- 记录里最后一条 `PLANNER_RESPONSE` 只有 `swarm_wait`（有时连着 `post_message`）这样的调用，没有正文，读不到回复。终端没有正文时就写"已回复"。
- 手机按 `turns.summary` 发通知（§6.22）：这一轮后面又开了一轮或 agent 空闲时算 `done`，没有 `reply`，同样写"已回复"。

记录里分得清：被留言叫醒的一轮以 `wake` 通知开始，以带 `swarm_wait` 的调用和它的 `DONE` 结果结束；ADR-0110 认 swarm 成员"待命"用的就是这条规则。

## 决定

1. **新的结束方式 `parked`**：agent 自己停下来，等它留在后台的东西把它叫醒接着做。它没有回复，也没做完。现在只有 agy 的 `swarm_wait` 这样结束。`session.status` 的 `end`（§5.5）和 `turns.summary` 回合的 `end`（§6.22）都加这个值，新增取值，不升协议版本（两端由同一个提交构建；手机认不出时当作别的结束方式）。
2. **只看记录，不看 `terminationReason`。** `Stop` 读回复时往回找到的那条 `PLANNER_RESPONSE` 没有回复、调用了 `swarm_wait`，它这一批调用的结果都已写下，并且 `swarm_wait` 自己的结果是 `DONE`，就给 `end: "parked"`、不带 `message`。`terminationReason` 没有实测，也可能改名；认不出时退回现在的读法，代价是多一条通知，不会漏掉通知。`USER_CANCELED` 和出错的几种仍照 ADR-0122 先给 `end`、不读记录。
3. **回合摘要**：照原规则算作 `done` 的回合，以一串连续的 `toolUse` 收尾、其中有 `swarm_wait`，它配对的结果存在且不是错误时改为 `parked`。
4. **终端**：`parked` 照常算回合结束（记下 `background`、Chat 的中断推断、额度刷新、委派都不变），但不发回合结束的通知，也不标"有更新"：协调者每来一条留言就醒一次、停一次，都不是要用户回来看的事。swarm 的进展看 Chat 里的 swarm 卡片和留言板。终端不按 kind 区别对待。
5. **手机**：`TurnEnding` 加 `parked`，不发通知；动态里照常记一条回合结束。旧版手机认不出，当作别的结束方式，照旧写"已回复"，装上新包才消失。
6. **以回复结束的照常通知**：协调者派出成员后回复用户的那一轮、swarm 收尾时协调者的总结，都是 `NO_TOOL_CALL` 加正文，照常通知，正文是回复的开头。按 agy 的说法，回复用户本身也会让协调者停下等留言（"ending your turn already parks you"），但那一轮有话要告诉用户。

## 后果

- swarm 跑着的时候不再每几分钟收到一条"已回复"。用户在 swarm 开始和结束时各收到一条带正文的通知；中途协调者向用户回复（比如提问），也照常通知。
- 判断依赖 `swarm_wait` 这个工具名和结果的 `status`，同 ADR-0110。agy 升级改了名字时，回到每醒一次就通知一次，不会漏掉真正的回复。agy 升级时同 ADR-0061 的其他读法一起回归。
- 读记录仍在 hook 那 100 ms 里和找 presence 锁一起做，读不完就不带 `end`，同样退回通知。
- 改了的文档：protocol §5.5（`end`、agy 的 `Stop` 映射）、§6.22（`end` 的判断和示例）、§7.5（`phroura hook agy`），DESIGN §9.6，ADR-0122 的状态。
- 测试：proto 的校验；helper 的 `TestAgyStopParked`、`TestTurnsAgyParked`，夹具 `testdata/agy/swarm-parked.jsonl` 是这次协调者真实记录的前 28 行（脱敏）；终端的 `TestTurnEndParked`；手机 core 的 §6.22 示例、app 的 `turnEndedBody`。

## 考虑过的其他方案

- **`TERMINAL_STEP_TYPE` 一律算 `parked`。** 终止步骤在 agy 里是一张可配置的表，不只 `swarm_wait`；计划模式写完计划等审阅这类要用户回来的结束也可能是它。这个值也没有实测。
- **`fullyIdle` 为 false 又没有回复就不通知。** 后台命令、子代理跑着时以别的方式停下的一轮也会被吞掉；只看 `swarm_wait` 更窄，也说得清。
- **这些 `Stop` 不带 `turnEnd`。** 委派和 Chat 的中断推断都靠 `turnEnd`（ADR-0118 的理由不变）。
- **照标"有更新"，只是不通知。** swarm 跑着时每几分钟标一次，等于一直亮着，失去意义。
- **协调者派出成员后的那一轮回复也不通知。** 要等 swarm 结束才知道它是不是最后一轮；中途向用户提问的回复也会被吞掉。
