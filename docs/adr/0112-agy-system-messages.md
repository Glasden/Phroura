# ADR-0112 agy 写给模型的系统消息不显示，Orchestrator 的交接画成分隔线

- 状态：已采纳
- 日期：2026-11-25

## 背景

agy 的 `SYSTEM_MESSAGE` 按 protocol §6.13 的表映射：除了正文第一行是 `[Message] …` 的（后台任务、子代理回信、swarm 留言板），都给 `info` 通知，原文照登。用户在 Chat 里看到大段写给模型的英文指令，问这是什么。

翻了本机全部 agy 记录（343 条 `SYSTEM_MESSAGE`，agy 1.5.9 到 1.5.16），除去 `[Message]` 的 136 条，剩下的都是 agy 写给模型的话：

| 正文开头 | 条数 | 是什么 |
|---|---|---|
| `Reminder: work efficiently. …` | 175 | 每个回合开头和中途反复插入的同一句，提醒模型并行调用工具、别重复读 |
| `Plan mode is off: this turn runs on the execution model. …` | 13 | Orchestrator（规划模型加执行模型）里，规划模型调用 `exit_plan_mode` 交出计划后，agy 把计划包在 `<plan>` 里转给执行模型，附上"照计划做、别自己发挥"的指令 |
| `[plan review due] N invocations of the execution model …` | 8 | 执行模型每调用 30 次工具，agy 让它停下、调用 `enter_plan_mode` 写进度汇报 |
| `[plan review] Plan mode is on: this turn runs on the planning model. …` | 11 | agy 把汇报包在 `<report>` 里转给规划模型，附上审阅规则；执行模型遇到要拍板的事、用户在它干活时发了消息，也走这一步 |

`<plan>`、`<report>` 里的文字和 `exit_plan_mode` 的 `plan`、`enter_plan_mode` 的 `reason` 两个参数一字不差。那两次调用归在"其他工具"里，展开是等宽的原文。于是同一份计划或汇报在 Chat 里出现两次，显眼的那份还裹着一大段指令。

## 决定

1. **只写给模型的不出行**：正文以 `Reminder: ` 或 `[plan review due] ` 开头的 `SYSTEM_MESSAGE` 不给任何行。
2. **交接给两种新的通知**（protocol §6.13）：正文以 `[plan review] ` 开头的给 `toPlanner`，`text` 是 `<report>` 那一行之后到最后一个 `</report>` 之前的文字；以 `Plan mode is off: ` 开头的给 `toExecutor`，`text` 是 `<plan>` 到最后一个 `</plan>` 之间的文字。标签找不到就不带 `text`。只认这两种已知的开头，别的照旧是 `info`：agy 改了措辞时退回原样显示，不丢东西。
3. **两种通知不开回合，也不算最终回复**，留在过程里，和工具调用同一层。桌面画成同"上下文已压缩"的细分隔线，中间写谁接手（"交给规划模型审阅""规划模型给出计划，继续执行"）；带 `text` 时是一个折叠，点开后下面用 Markdown 显示汇报或计划，同 `ExitPlanMode` 的计划块（复制、切到源码）。手机在动态一侧画同样的分隔线，点了就地展开 Markdown。
4. `exit_plan_mode`、`enter_plan_mode` 两次调用不改，仍是"其他工具"。

## 后果

- 新的通知值是可选的扩展，不升协议版本。旧版桌面跳过不认识的通知；旧版手机只在它落在回合末尾时（规划模型还在想、记录里还没有下一步）把 `text` 当小字显示，和现在差不多。
- 认的是 agy 的英文固定开头，测试夹具取自本机记录的真实格式；agy 换了说法，这几条会回到 `info`，要再补。
- 计划和汇报仍在那两次调用的参数里各有一份，折在"其他工具"下面，不去重：去重要跨行配对，交接通知本身已经够看。
