# ADR-0128 agy 以 `swarm_wait` 停下时报 `TERMINAL_CUSTOM_HOOK`，出错的几种也按记录认 `parked`

- 状态：已采纳（2026-11-27，修 ADR-0127 没有生效的问题；第 2 级；第 3 级：本机真实 swarm 的 `Stop` 实测，见"背景"和"验证"；Windows、手机真机没跑）
- 日期：2026-11-27

## 背景

ADR-0127 随 0.1.0-main.869 发布、本机的 helper 已是 c55b814 之后，用户在本机跑 agy 1.5.18 的 `/swarm`，协调者每被留言叫醒、以 `swarm_wait` 停下一次，桌面仍发一条通知。

2026-11-27 本机实测（没有改 helper）：

- 在真实的 `~/.gemini/config/hooks.json` 里临时加了一个 `Stop` hook，只记 `hookEventName`、`conversationId` 的前 8 位、`terminationReason`、`fullyIdle`（用完已撤，`lastUserInput`、`error` 没有落盘）。协调者以 `swarm_wait` 停下的 `Stop` 报 `terminationReason: "TERMINAL_CUSTOM_HOOK"`、`fullyIdle: false`，几次都一样；swarm 成员以 `swarm_wait` 停下的也是 `TERMINAL_CUSTOM_HOOK`。ADR-0127 推测的 `TERMINAL_STEP_TYPE` 不对：agy 的 swarm 是内置插件（二进制里的 `assets/shared/plugins/swarm/`），这一轮是它自己的 hook 停下的。
- 另起一个只读的观察进程，在 `phroura hook agy` 进程出现的那一刻读记录：`swarm_wait` 那一批调用的结果都已写下，ADR-0127 的读法本来认得出。
- ADR-0122 把 `TERMINAL_CUSTOM_HOOK` 算作出错的几种，给 `end: "error"`、不读记录。所以 hook 根本没去读记录，终端照 `error` 发了"没有回复就停下了"，还标了"有更新"。ADR-0127 经 hook 的测试只用了 `TERMINAL_STEP_TYPE`，没测到这条路。
- 手机按 `turns.summary` 发通知（§6.22），不看 `terminationReason`，不受影响（要装 c55b814a 之后的包）。

## 决定

修订 ADR-0127 第 2 条里"`USER_CANCELED` 和出错的几种仍照 ADR-0122 先给 `end`、不读记录"一句：

1. 出错的几种（`ERROR`、`MAX_INVOCATIONS`、`MAX_FORCED_INVOCATIONS`、`MAX_TOKEN_BUDGET_EXCEEDED`、`TERMINAL_CUSTOM_HOOK`）也读记录，只用来认 `parked`：记录显示这一轮停在 `swarm_wait` 上（规则同 ADR-0127），`parked` 取代 `error`；认不出就照 ADR-0122 给 `error`，也不从记录取正文。
2. `USER_CANCELED` 照旧给 `interrupted`、不读记录。
3. 不只给 `TERMINAL_CUSTOM_HOOK` 开例外：记录已经说明这一轮停在 swarm 的留言板上、等它叫醒，agy 报哪个原因都一样；`swarm_wait` 一调用就结束这一轮，后面不会再有模型调用出错。

## 后果

- swarm 跑着时，协调者每停一次不再通知、不再标"有更新"，ADR-0127 定下的行为这才生效。
- 出错停下的回合也读一次记录，和正常结束的一样，在 hook 那 100 ms 里和找 presence 锁同时做；读不完就照旧 `error`，多一条通知，不会漏掉。
- 别的 `TERMINAL_CUSTOM_HOOK`（比如用户自己的 hook 终止一轮）照旧给 `error`、写"没有回复就停下了"。
- `terminationReason` 仍只拿来比较，不记下、不转发。
- 改了的文档：protocol §5.5（agy 的 `Stop` 映射）、§7.5（`phroura hook agy`），ADR-0127、0122 的状态。
- 测试：`TestAgyStopParked` 经 hook 跑的几种加上 `TERMINAL_CUSTOM_HOOK`、`ERROR`、`NO_TOOL_CALL`，以及没停在 `swarm_wait` 上（结果没写下、以回复结束）的 `TERMINAL_CUSTOM_HOOK` 仍给 `error`、不带正文。改动前的代码在 `TERMINAL_CUSTOM_HOOK` 一例上失败，给的是 `end: error`，和线上一致。

## 验证

第 3 级（2026-11-27，本机 agy 1.5.18，协调者加三个成员的 swarm）：把改后的解析和 `FinishHook` 编进一个测试程序，挂在同一个临时 `Stop` hook 上，读真实载荷、真实记录和真实的 `/proc`，只记结果、不发给终端；另把观察进程记下的、协调者三次以 `swarm_wait` 停下时 hook 开始那一刻的记录截出来，带实测的原因重放。

| 情形 | `terminationReason` | 改前 | 改后 |
|---|---|---|---|
| 协调者以 `swarm_wait`（有时连着 `post_message`）停下，三次，按 hook 开始时的记录重放 | `TERMINAL_CUSTOM_HOOK` | `error`，通知"没有回复就停下了" | `parked`，不带正文 |
| 协调者最后的总结（真实 hook） | `NO_TOOL_CALL` | 带回复 | 不变，带回复（332 字节） |
| 成员以 `swarm_wait` 停下（真实 hook） | `TERMINAL_CUSTOM_HOOK` | presence 锁不同，丢掉 | 不变，丢掉 |
| 同一份记录换成取消（重放） | `USER_CANCELED` | `interrupted` | 不变 |

读记录加找锁在 hook 里用了 0–17 ms。临时 hook 已撤，`hooks.json` 和改动前逐字相同。

## 考虑过的其他方案

- **`TERMINAL_CUSTOM_HOOK` 一律算 `parked`。** 用户自己的 hook 也会这样终止一轮，那时该照 ADR-0122 通知。
- **把 `TERMINAL_CUSTOM_HOOK` 从 ADR-0122 的表里拿掉，照正常结束读记录。** 认不出 `parked` 时会写"已回复"，或者把记录里的回复当正文；被 hook 终止的一轮写"没有回复就停下了"更接近事实。
- **只给 `TERMINAL_CUSTOM_HOOK` 读记录。** 规则多一个特例，换来的只是别的出错原因下少读一次记录。
