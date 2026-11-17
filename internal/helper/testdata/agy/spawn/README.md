# agy 委派夹具

取自 S26 的 agy 1.5.10 已脱敏实测记录（2026-11-17），源文件位于当时 scratchpad 的 `s26/fixtures/`。

四份 transcript 保留字段名、类型、步骤下标及行顺序；用户消息、附加元数据、thinking、工具参数及长输出缩为短文字。444892c2 的第 11 步回复缩为 `FD-DONE: the command finished.`；其它短回复保留，便于区分过渡句和唤醒后的回复。测试再按 hook 当时能看到的行数截取窗口。

`hooks.jsonl` 从 `hooks.log` 选取 PreInvocation 的 invocationNum=0/1 和 Stop 的 fullyIdle=true/false 各一条，去掉采样脚本写的环境、时刻及 tail 行；JSON 载荷保留原字段。缺失字段、未知事件、重复步骤等边界在测试中合成。
