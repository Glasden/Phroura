# ADR-0122 agy 只有取消的回合不发通知，出错停下照样通知

- 状态：已采纳（2026-11-26，用户在对话里定下；第 2 级）；以 `swarm_wait` 停下的回合另见 ADR-0127，它报的是 `TERMINAL_CUSTOM_HOOK`，记录认出停在 `swarm_wait` 上时给 `parked` 而不是 `error`（ADR-0128）
- 日期：2026-11-26

## 背景

ADR-0118 让 agy 的 `Stop` 在 `terminationReason` 说这一轮不以回复结束时带 `noReply`，终端不发回合结束的通知。那里列出的几种里，只有 `USER_CANCELED` 是用户自己停的；`ERROR`、`MAX_INVOCATIONS`、`MAX_FORCED_INVOCATIONS`、`MAX_TOKEN_BUDGET_EXCEEDED`、`TERMINAL_CUSTOM_HOOK` 是 agy 自己停下的。ADR-0118 的后果里记了：这样出错的回合只能从左栏或 Chat 看到，和 Claude 的 `StopFailure` 照样通知不一致。用户看过之后定下：只有取消不通知。

## 决定

取代 ADR-0118 第 2、3 条里"这几种都不通知"和 `noReply` 字段，其余（hook 读 `terminationReason` 只比较、读回复的规则、没列出的值照旧读记录）不变：

1. `session.status` 的 `noReply` 换成可选字符串 `end`，只能和带 `turnEnd` 的 `idle` 同用：`interrupted` 是用户取消的，`error` 是出错、撞到上限之类停下的。别的取值是 `invalid_params`。0118 的提交还没推送，终端和 helper 由同一个提交构建，换掉不用兼容旧字段。
2. agy 的 `USER_CANCELED` 给 `interrupted`，另外五种给 `error`；两者都不读记录、不带 `message`。
3. 终端：`interrupted` 不发回合结束的系统通知；`error` 照发，正文是"没有回复就停下了"（新的 locale `notifyTurnEndStoppedBody`），不写上一轮的回复，也不写"已回复"。两种都照常算回合结束：记下 `background`、标"有更新"、算进 5 秒内的合并。终端不按 kind 区别对待。

## 后果

- agy 出错、撞到上限时，用户不在眼前也会收到通知，正文说它没有回复就停下了，不说为什么：hook 仍不读载荷里的 `error`（ADR-0061 的理由不变）。Claude 的 `StopFailure` 正文是错误文字，两者仍有这点差别。
- 取消多半是用户自己在看着的时候按的，从手机的 Chat 取消时桌面也不会多一条通知。
- 改了的文档：protocol §5.5（`end`、agy 的 `Stop` 映射）、§7.5（`phroura hook agy`），DESIGN §9.6，ADR-0118 的状态。
- 测试：proto 的 `end` 示例和校验，helper 的 `TestAgyStopWithoutReply`，终端的 `TestTurnEndWithoutReply`。

## 考虑过的其他方案

- **保留 `noReply`，再加一个布尔说是不是取消。** 两个字段说一件事，还能拼出没有意义的组合。
- **出错时让通知照旧走"已回复"。** 用户不必多读一条新文字，但写的不是事实，这正是 ADR-0118 要去掉的。
- **出错时 hook 读载荷的 `error` 当正文，同 Claude。** 要再改 ADR-0061 不读 `error` 的决定，而它的内容格式 agy 没有说明。
