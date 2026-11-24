# ADR-0102 子代理预设的服务等级加"极速"（Codex 的 ultrafast）

- 状态：已采纳（2026-11-24）
- 日期：2026-11-24

## 背景

ADR-0018 把预设的 `tier` 定成三态：跟随、标准、快速，Codex 的快速编译成 `service_tier="priority"`。Codex 现在在 `priority` 之上多了一档 `ultrafast`，Phroura 选不到它。

开发机实测（Codex 0.170.0，真实二进制配回环假模型，隔离 `CODEX_HOME`，用 `model_catalog_json` 指定目录，看请求体）：

- `-c 'service_tier="ultrafast"'` 在目录里列了这一档的模型上原样发 `"service_tier":"ultrafast"`。
- 目录里没列的模型上，Codex 打一行 ``Configured service tier `ultrafast` is not advertised as supported for model …``，请求里不带 `service_tier`，也就是按标准发，不会退回 `priority`。
- 判断依据只有目录里每个模型的 `service_tiers[].id`：只往 `additional_speed_tiers` 里加 `ultrafast` 不起作用，只往 `service_tiers` 里加就起作用。
- `fast` 照旧发 `priority`，`priority` 本身也一样（ADR-0018 的结论不变）。
- 服务器上的 `models_cache.json`（11-24）只有 `gpt-6.2-sol` 列了 `ultrafast`，其余模型只有 `priority`；0.170.0 的内置目录（`codex debug models --bundled`）里一个都没有。

Claude 没有对应的档位。

## 决定

**预设加第四档"极速"。** `tier` 多一个取值 `ultrafast`。模板多一个 `TierUltrafast`：Codex 是 `-c 'service_tier="ultrafast"'`，Claude、agy 没有。编辑器的分段控件按模板列：有哪档列哪档，Codex 是跟随、标准、快速、极速四段，Claude 仍是三段。模板没有这一档时存着的 `ultrafast` 照旧报 `ProblemTier`。取代 ADR-0018 里"`tier` 三态"那一行，"不并列 fast 和 priority"不变：极速是另一档，不是别名。

**哪个模型有哪档，跟着目录走。** `agent.models`（protocol §6.27）的每一项加可选的 `tiers`：标准以外这个模型支持的服务等级，原样取 agent 的叫法（Codex 是 `service_tiers[].id`，比如 `priority`、`ultrafast`）。模板写明快速、极速在目录里分别叫什么（Codex：`priority`、`ultrafast`）。规则照 ADR-0073 的强度：

- 所选模型在目录里、而且写了 `tiers`：只列它有的那几档，标准和跟随总在。
- 其余情况（跟随配置、自定义、目录没写）列模板的全部。
- 换成一个没有当前档位的模型时，档位回到"跟随"；编辑器打开时的模型保留设置里的档位。
- 目录只决定编辑器里有什么，不进 `ResolvePresets`，派发、卡片、`phroura presets` 都不读目录。

字段下的说明加一句极速往命令里加什么，并写明只对目录里列了它的模型生效、其余模型上 agent 会省掉它。

## 后果

- `localsettings` 认 `ultrafast`；旧版本读到它按无效条目原样保留，不会误跑（ADR-0018 的规则）。
- 协议加一个可选字段，不升版本。手机不编辑预设，Dart 那边不动。
- Codex 的目录不写某个模型的 `service_tiers`，或者写成空数组时，`tiers` 省略，编辑器列模板的全部档位：选了极速、模型又不支持时，Codex 会省掉它。
- 只做了子代理预设。Chat 和手机的选择器仍然不能切换速度（ADR-0056 没做速度），会话数据的账本也还不记 Codex 的服务等级，极速的费用按标准算。

## 考虑过的其他方案

- **像 Claude 的 `FastModels` 那样写一张静态的模型表**：现在只有 `gpt-6.2-sol`，表一定会过时；目录里本来就有，Codex 自己也按它判断。
- **保存时按目录报"这个模型没有极速"**：ADR-0073 定了目录不进 `ResolvePresets`，断线时打开、派发要和以前一样。编辑器里不列这一档已经够了。
- **快速和极速合成一个开关加一个下拉**：两档是互斥的，分段控件多一段最直接。
