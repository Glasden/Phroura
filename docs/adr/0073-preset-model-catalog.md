# ADR-0073 预设的模型和思考强度从服务器读目录

- 状态：已采纳（用户 2026-11-17 定了 Claude 只列别名和 Claude 缓存里的额外选项）
- 日期：2026-11-17

## 背景

ADR-0018 把预设的 `model` 定成"自由文本加静态建议，不做动态目录"，`effort` 是按 harness 的固定枚举，"动态模型目录"放进了"以后再说"。静态表已经过时：Claude 的建议还停在 `claude-fable-5-1`，Codex 的少了 `gpt-6.1-terra` 和 `gpt-5.6-*`；三个 agent 的强度都是同样五档，不看选的是哪个模型。用户要的是从服务器自动拿到这些元数据，在列表里选，而不是手填。

后来 ADR-0030 给 Chat 做了 `chat.models`（protocol §6.16），读 Codex 的模型目录。它要一个 Chat 订阅和前台在跑 Codex 的窗格，编辑预设时都没有，不能直接用；读目录的解析可以复用。

服务器上各 agent 能读到的（开发机实测，Codex 0.168.0、agy 1.5.10、Claude Code 2.1.326）：

- **Codex**：配置目录的 `models_cache.json`，每个模型有显示名、支持的强度、默认强度、`visibility`、`priority`；没有缓存时 `codex debug models --bundled` 给内置目录。
- **agy**：`agy models` 每行 `<id>\t<显示名>`，要联网，约 3 秒。强度编在 id 里（`gemini-4-hydrogen-high`，显示名 `Gemini 4 Hydrogen (High)`）；ADR-0065 实测预设该写系列名加 `--effort`，带强度的 id 再加 `--effort` 会报冲突。也有不带强度段的（`gemini-pro-orchestrator-g1-pro`）。
- **Claude Code**：没有完整的目录。`.claude.json` 的 `additionalModelOptionsCache` 是 `/model` 选择器里内置项之外的选项（`value`、`label`、`description`，实测只有 `claude-fable-5-2[1m]`）；`additionalModelCostsCache` 的键是一串型号 id（含已下线的）。哪个模型支持哪几档强度，没有地方能读到。

## 决定

### 1. 新的通道 B 方法 `agent.models`

按 kind 读这台服务器上这个 agent 能选的模型，不绑定会话（protocol §6.27）。返回模型的 id、显示名，知道的话再带支持的强度和默认强度。取不到时返回空列表，不报错。

- **Codex**：`$CODEX_HOME/models_cache.json`，没有设 `CODEX_HOME` 时 `~/.codex/`；读法同 §6.16（当前用户拥有的常规文件、不跟随末段的符号链接、≤4 MiB、只取 `visibility` 为 `list` 的、按 `priority` 排）。缓存不可用时运行 PATH 上的 `codex debug models --bundled`，隔离目录、限时 2 秒，同 §6.16。
- **agy**：运行 PATH 上的 `agy models`，限时 15 秒。id 的末段是 `low`、`medium`、`high`、`xhigh`、`max` 之一的，按去掉这一段的系列合成一项，显示名去掉末尾的" (High)"这类括号，强度按从低到高排。没有强度段的照原样一项，不写强度。
- **Claude Code**：固定的别名 `opus`、`fable`、`sonnet`、`haiku`（表在 proto），加上 `.claude.json` 的 `additionalModelOptionsCache` 里的 `value` 和 `label`。不列 `default`：它是账号的默认模型，会盖掉用户自己 `settings.json` 里的模型，而"跟随配置"（不写 `--model`）才是用户要的那个意思。不读价格缓存（用户没选 B：字段没有文档，还列着已下线的型号）。不写强度。
- **环境**：用 serve 自己的环境，可执行文件在它的 `PATH` 里找不到时再看 `~/.local/bin/`（agy 的安装位置，`chat.models` 找 codex 也这样）。不取 `git.run` 那份登录 shell 的环境（§6.8"环境"）：那要以交互方式跑一次用户的 rc，可能拉起 gpg-agent 之类，第一次最多等 10 秒。
- **回复不按顺序**：通道 B 的请求本来逐个处理，`agy models` 要联网，最多等 15 秒，会把这条连接上别的请求（Chat 的发送、路径解析、git）都堵住。所以这个方法收下后立即接着处理后面的请求，读完再回复（`proto.Request.Defer`）。`git.run` 那样回作业号、再发事件也行，但要多一个事件，而这里只是读一份列表，没有要取消、要汇报进度的东西。

### 2. 终端：编辑器打开时取，按连接缓存

- 打开一个预设的编辑器（新建、展开、复制）时，这个 kind 还没有目录就取一次。结果留到断线，重连后清掉；编辑器里有"刷新"。不在打开预设页时取全部 agent：agy 每次都要联网，没打开编辑器的人用不上。
- 取的时候模型一栏下面写"正在读取服务器上的模型…"，agy 要几秒。

### 3. 模型改成下拉

- 选项依次是：跟随配置；目录里的模型，写显示名，后面浅色写 id（两者一样时只写一个）；当前的值不在目录里时，它自己一项；最后"自定义…"。
- 选"自定义…"换成原来的文本框，旁边一个按钮回到列表。包装器换了配置目录、新模型还没进缓存、要写具体型号时用。值不在列表里的预设打开时仍是下拉，那一项就是它。
- 取不到（没连接、服务器上没装、超时）时用模板里的静态建议，下面一行写原因和"重试"。Claude 的静态建议换成同一张别名表。

### 4. 强度跟着模型

- 所选模型在目录里、而且写了强度：只列它的强度和模板认得的强度的交集，所以 Codex 的 `ultra` 照旧不出现（ADR-0018）；默认的那一档后面浅色写"默认"。其余情况（跟随配置、自定义、目录没写强度）列模板的全部。
- 换成一个不支持当前强度的模型时，强度回到"跟随配置"。
- 目录只决定下拉里有什么，不进 `ResolvePresets`。保存时的检查（`ProblemEffort`）照旧只看模板；派发、卡片、`phroura presets` 都不读目录，断线时打开、派发和以前一样。

## 后果

- 取代 ADR-0018 里"`model`：自由文本加静态建议，不做动态目录"一句，和"考虑过的其他方案"里的"动态模型目录"。
- 协议多一个方法，不升版本；手机不编辑预设，Dart 那边不实现。
- 目录读的是服务器的默认配置。预设的基底是换了配置目录的包装器（另一个 `CODEX_HOME`、账号切换器的槽位）时，列表可能和它实际能用的对不上，用"自定义"。
- agy 的系列合并靠 id 的写法。agy 改了命名，就退化成一个 id 一项；那时选了带强度的 id 再选强度，agy 会报冲突（`child_error`）。升级要回归。
- Claude 的额外选项来自没有文档的缓存字段，Claude Code 不写了就只剩别名。
- 静态建议还留着当退路，仍会过时，但只在取不到时出现。
- agy、codex 装在 `PATH` 和 `~/.local/bin` 以外（sshd 给 exec 的 `PATH` 通常不含用户 rc 里加的目录），或者 `CODEX_HOME`、`CLAUDE_CONFIG_DIR` 只在 rc 里设了的，读不到，退回静态建议或读默认目录。
- 通道 B 第一次有回复不按请求顺序的方法；`proto.Conn` 只为它开了口子，别的方法仍逐个处理。

## 考虑过的其他方案

- **复用 `chat.models`**：要 Chat 订阅和前台的 Codex，编辑预设时没有。
- **Claude 再列价格缓存里的具体型号**（每个系列取最新的）：字段没有文档，还列着已下线的型号，升级后可能整组消失。用户选了只列别名。
- **agy 直接列带强度的 id，隐藏强度一栏**：和 ADR-0065 的"系列名加 `--effort`"不一致，强度一栏就白放了。
- **helper 缓存目录**：终端按连接缓存就够；agy 的列表跟着账号变。
- **打开预设页就取全部 agent**：见决定 2。
