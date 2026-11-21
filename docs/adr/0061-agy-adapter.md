# ADR-0061 agy（Antigravity CLI）是第四个 agent：状态靠 hook 加读屏，Chat 读它自己写的 transcript_full.jsonl，可选包装 statusLine

- 状态：已采纳（用户 2026-11-16 定了 hook 的保险写法、可选的 statusLine 包装和"做到发送为止"；第 3 级的结果见文末"验证结果"，第 4、5 级待验证；"新开的 agy 的第一条消息要在终端里发"已被 ADR-0062 取代；用户行的图片数恒为 0 和"不做：附件"已被 ADR-0063 取代；委派能力"取最保守的、不声明 `Spawn`"已被 ADR-0065 取代；§4 的"自述状态不发通知"及 §6、§7 列为不做的 Chat 能力已被 ADR-0090 取代）
- 日期：2026-11-16

## 背景

ADR-0009 把 agy（Google Antigravity CLI）排在后续批次，写了两条前提：它的 hook 要求在 stdout 回 JSON，所以"先写 ADR 放宽不变量 6"；Gemini CLI 冻结为只识别，"agy 落地时另写 ADR 决定去留"。当时调研的是 1.4.6，也没有查它的会话记录。

S25（`spikes/25-agy/`，2026-11-16，agy 1.5.9，本机真实账号）重新查了一遍，结论和当时的前提不一样：

| 问题 | 实测 |
|---|---|
| 会话记录 | 除了 `conversations/<id>.db`（SQLite，WAL，步骤是 protobuf），agy 还写一份明文 JSONL：`~/.gemini/antigravity-cli/brain/<id>/.system_generated/logs/transcript_full.jsonl`，每完成一步追加一行，hook 的 `transcriptPath` 指的就是它。`/compact`、`/rewind`、`/fork`、`/clear` 加 `/resume`、退出后 `--conversation` 续跑之下，文件只追加、inode 不变（25 个阶段快照、166 次相邻比较，没有一次例外） |
| hook 的 stdout | 文档写"必须输出 JSON"。实测六个事件在空 stdout、退出码 0 时全部放行（项目级的 hook 文件，auto 和 accept-edits 模式）。`PreToolUse` 例外在另一头：输出没有 `decision` 的 `{}` 会被当成拒绝，退出非 0、超时、输出不是 JSON 会让那一步工具变成 ERROR |
| hook 的事件 | 只有 `SessionStart`、`PreInvocation`、`PostInvocation`、`PreToolUse`、`PostToolUse`、`Stop`。等批准、Esc、Ctrl+C、批准框里选 No、退出，都没有事件；`PreToolUse` 在批准框出现之前约 1 秒触发，分不清"在执行"和"等批准" |
| 别的状态来源 | 屏幕（输入框上方的转圈行、`Requesting permission for:`、`Question N/M`）；`statusLine` 命令的 stdin（`agent_state`、`tool_confirmation_pending`，状态变化时调用，最密 300 ms 一次）；OSC 7501（默认不发，tmux 也不转发） |
| 进程和会话 | 进程名 `agy`。它对当前会话的 `presence/<id>.lock` 持有排他锁，`/proc/<pid>/fd` 里看得到；`/clear`、`/resume` 在同一个进程里换会话，锁立刻跟着换。恢复命令是 `agy --conversation <id>` |
| 配置 | hook 在 `~/.gemini/config/hooks.json`，顶层是具名的 key，改了之后运行中的 TUI 从下一个回合起生效（测的是项目级文件，全局文件见 V1），没有信任批准；`statusLine` 在 `~/.gemini/antigravity-cli/settings.json`，只有一个槽；数据目录没有环境变量可改 |

helper 只依赖标准库（不变量 7），读不了 SQLite；有了这份 JSONL，Chat 可以原样沿用 ADR-0023 的路线（serve 解析 agent 自己的记录、按字节位置推送），core 不用改位置模型。

## 决定

### 1. kind 和识别

- 新 kind `agy`（常量 `AgentAgy`），界面上的名字是 Antigravity，标志取 lobe-icons 的 `antigravity`。识别：进程名为 `agy`，取窗格里最上层的那个（agy 跑命令时会再起同名的子进程）。
- **Gemini CLI 仍然只识别**，表里的登记不动。它和 agy 是两个产品，只是都把东西放在 `~/.gemini` 下；agy 的路径一律限定在 `antigravity-cli/` 和 `config/` 里。
- 默认启动命令 `agy`，恢复 `agy --conversation {id}`。项目行默认不显示它的按钮（同 pi）。
- 委派能力（ADR-0027）取最保守的：`WaitPoll`、`NoInterrupt`，不声明 `Spawn`。（已被 ADR-0065 取代：声明 `Spawn`、`WaitBackground`，打断仍是 `NoInterrupt`。）
- 最低版本 1.5.4（第 3 节）。这是文档上的要求，写进 protocol 附录 B 和设置页卡片的说明；setup 不探测版本。

### 2. 目录和 setup 的目标

- 配置根是 `~/.gemini`，只有一个（`SetupMaxDirs` 1，`SetupDefault` `.gemini`，`SetupEnv` 为空）。记录路径的正则是 `^(/.+)/antigravity-cli/brain/<小写 UUID>/\.system_generated/logs/transcript_full\.jsonl$`，第一个捕获组取到配置根，这样"hooks 目标在记录所属的配置根下"的检查（ADR-0034 改过的发送条件，`chatSetup`）不用改；它不匹配 Antigravity 桌面版的 `antigravity/`、`antigravity-ide/`。
- setup 的目标：

  | kind | 文件（相对配置根） | 形状 |
  |---|---|---|
  | hooks | `config/hooks.json` | 可按 JSON Pointer 改 |
  | docs | `config/skills/phroura/SKILL.md` | 整个文件归 Phroura |
  | statusline | `antigravity-cli/settings.json` | 可按 JSON Pointer 改，可选（第 5 节） |

- **`~/.gemini` 在而 `config/` 不在，算没装过 agy**（只装了 Gemini CLI 的机器就是这样；agy 第一次启动就建 `config/`）。这时整个 agy 报一条 `directory` 目标的 `skipped`，用一句新的固定消息（`agy has not been run here`），不产出文件目标，不创建任何目录。实现上是 `AgentSpec` 的一个通用字段（配置根下必须已有的子目录），setup 不按 kind 分支。撤销时删空目录也到这个子目录为止，不删 `config/` 本身。
- 新建 JSON 文件时的规整（缩进、末尾换行）按目标的种类判断，不按文件名的字面值。

### 3. hook：订阅两个事件，命令外面包一层固定的回复

- setup 往 `config/hooks.json` 的根对象加一个具名的 key `phroura`，只订阅 `PreInvocation` 和 `Stop`：

  ```json
  "phroura": {
    "PreInvocation": [{"type": "command", "command": "{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }", "timeout": 3}],
    "Stop":          [{"type": "command", "command": "{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }", "timeout": 3}]
  }
  ```

- **不变量 6 不放宽。** `phroura hook` 照旧退出码 0、stdout 不输出、1 秒内结束；`{}` 是 agy 的 shell 打印的，helper 不存在时也照样打印。实测空输出就够，包这一层是用户定的保险：文档写着必须输出 JSON，空输出被放行是没有承诺的行为。`{}` 对 `Stop` 实测是照常停下（只有 `decision` 为 `continue` 才不停）；对 `PreInvocation`，文档说回复的字段都可选，没有实测，列进 V1。
- **不订阅 `PreToolUse`。** 它对 `{}` 的理解是拒绝，失败会弄坏工具调用，而它能给的"等批准"又分不清。也不订阅 `SessionStart`、`PostInvocation`、`PostToolUse`：hook 同步阻塞 agent，这三个没有带来 `PreInvocation` 之外的状态。
- 事件表：

  | 事件 | state | 说明 |
  |---|---|---|
  | `PreInvocation` | `running` | 每次模型调用之前都有，一个回合里重复的由终端按"状态没变"略过 |
  | `Stop` | `idle`，带 `turnEnd` | `fullyIdle` 为 false（后台任务或子 agent 还在跑）也算回合结束，输入框这时就能收下一条；这时 `background` 报 `other: 1`（agy 只说有没有，不说几个），为 true 时不带，终端照规则清掉 |

- 事件名取载荷的 `hookEventName`（1.5.4 起有）；没有这个字段的载荷什么都不发。载荷的 `conversationId`、`transcriptPath`、`cwd` 填进 `agent.sessionId`、`agent.transcriptPath`、`agent.cwd`；`transcriptPath` 不合第 2 节的正则就不带。cwd 只用载荷的：hook 进程自己的工作目录是 `hooks.json` 所在的 `config/`。`lastUserInput`、`terminationReason`、`error` 等别的字段不读，也就不会进日志。
- 排队的消息会让 `Stop` 之后 0.2 到 0.3 秒紧跟下一回合的 `PreInvocation`。照常报，不消抖：那确实是一个回合结束。
- **子 agent 的事件不上报。** 子 agent 是另一个会话，在同一个 agy 进程、同一个窗格里触发同一套 hook，载荷里没有父子字段。分辨的办法：agy 进程只对窗格里的主会话持有 presence 锁。hook 沿父进程链找最近的 agy 进程（命令包了花括号，直接的父进程是 `sh`），读它的 `/proc/<pid>/fd`；它没有锁就接着往上找下一个 agy 进程，到 tmux 或链头为止：没有锁的 agy 进程说明不了窗格里的主会话是谁，在别的 agy 里面起的 agy（比如工具里跑的 `agy -p`）也不该改外层会话的状态。找到了锁、而锁着的会话和载荷的 `conversationId` 不同，就不发。链上一个持锁的都没有（新会话的第一批事件可能早于锁）、读不到（没有 `/proc`、权限不够、超时、同一个进程有两把不同的锁）都照常发。
- 这一步有 I/O，放不进纯函数的 `ParseHook`。helper 的 hook core 在解析之后、发送之前加一个可选的适配器接口（按进程和文件系统修正或丢弃这条上报，受 hook 的时限约束）。`hook.go` 里按 kind 找回 Claude 记录的那一处搬进 Claude 对这个接口的实现（`TestKindBranches` 在 main 上因它是红的）。
- setup 的规则（比较一律按 JSON 的值，不按字节：agy 的 `/hooks` 和用户都可能重排这个文件）：
  - 根对象里没有 `phroura`：在末尾插入。
  - 有，值等于当前版本：`ok`。
  - 有，值不同，但认得出是 Phroura 写的旧版本（对象里只有事件数组，每个处理器的 `command` 都含 `phroura hook agy`）：整键换成当前版本。这样以后改命令、加事件不会把已装的用户卡死。
  - 其余（包括用户加了 `"enabled": false`）：`conflict`，不改；消息是新的一句固定文字（`hooks.json has a phroura entry that phroura did not write`）。
  - 撤销：值等于当前版本或认得出的旧版本，整键删掉；否则留着，报"已被改过"（同 ADR-0010 对改过的内容的处理），不算失败。别的 key 和文件的其余字节不动。
  - `config/` 在而文件不在就创建。带 BOM 的文件（agy 1.5.9 能加载）先剥掉 BOM 再处理，写回时补上原来的开头。
- 没有 Codex 那样的信任步骤，写完就是 `ok`。

### 4. 自述状态：会话读 `/proc`，状态读屏

hook 报不出等批准和各种取消，只靠它状态会停在 `running`。agy 没有 Claude 那样的状态文件，所以它的"自述状态"（ADR-0034）由 serve 自己看出来：

- **会话**：agy 进程的 `/proc/<pid>/fd` 里指向 `<根>/antigravity-cli/presence/<id>.lock` 的那一个链接给出会话 id 和配置根（去掉内核加的 ` (deleted)` 后缀，根要过 `ValidSessionRoot`），记录路径由两者拼出、再过一遍第 2 节的正则。不用 db 的 fd：`/clear` 之后旧库的 fd 还开着。第一条消息之前没有锁，这时没有会话。
- **状态**：对窗格的可见屏幕分类，只在认得出时才下结论。输入框是上下两条**整行宽**（字符数等于窗格列数）的 `─` 夹着的区域，首行以 `>` 加空格开头。

  | 屏幕 | state |
  |---|---|
  | 光标可见、在输入框里；从输入框的上沿往上，到空行、另一条整行宽的线、屏幕顶或 10 行为止，有一行是"第 0 列一个盲文字符（U+2800 到 U+28FF）、两个空格、接着非空白"（转圈行；它和上沿之间可以隔着 `└ Tip` 行和 `▸` 开头的排队消息行） | `running` |
  | 光标可见、在输入框里，上面没有转圈行 | `idle` |
  | 光标隐藏；最后一条整行宽的线后面没有第二条；线下第一个非空行以 `Requesting permission for:` 开头 | `waiting`，`permission` |
  | 同上，以 `Question N/M:` 开头 | `waiting`，`question` |
  | 其余（`/help`、`/model`、`/config` 之类的面板、信任框、认不出的对话框） | 不报 |

  这一层只看纯文本和光标，不用颜色。输入框取夹着光标所在行的那两条线；后台任务在跑时下沿之下还有任务行（`● [时:分:秒] <命令> running`）和第三条整行宽的线，不影响判断。批准框出现时这些行不画。
- 这是适配器的一个新的可选能力：入参是已经截好的行、列数、光标位置和可见性，出参是状态和等待的种类；纯函数。serve 的"读自述状态"多收一份屏幕：先照旧读会话，再用屏幕补状态。屏幕从哪来：
  - **轮询的 tmux 快照**：对声明了这个能力、不在 copy-mode、没有结束的窗格，按窗格 id 各截一次（纯文本和光标一次 tmux 调用取回，有超时，超时当作读不到）。只有轮询的那个快照截屏，端口和 spawn 复用的快照不截。
  - **`chat.ready` 和 `chat.send` 的每一次检查**：复用它们本来就截的那一屏。`chat.send` 回车之后等"状态离开 idle"的那一步（最多 2 秒）对这类 agent 改为轮询屏幕。
  - `chat.prompt` 不在其中：agy 不声明提示框，这个方法对它不可用。
- 状态不报时，这一次的会话 id 和记录路径照样带上。终端对"没有状态的自述"只更新已有条目的会话、记录和进程，不改状态、来源和时间，也不新建条目；所以"有没有人告知过状态"的判断不受影响。
- 合并规则不变：和 hook 按后到的为准，自述状态不发通知、不标"有更新"。
- 和 ADR-0034 的关系：0034 否掉过"状态未知时靠读屏判断有没有框然后放行"，理由是字样表追不上 TUI、错发一次回车就是批准一次权限。这里不一样的是方向：只在**肯定认出**时下结论，认不出就不报；发送另外要求肯定认出空的输入框（第 7 节，Codex 已经这样做），不靠"没看到框"放行。

### 5. 可选：包装 `statusLine`，换来及时的状态和等批准的通知

沿用 ADR-0037 的做法，默认不写，设置页 agy 的卡片里单独一项，自己有检查、预览、启用、撤销（`setup --statusline`，写入时照旧要和 `--no-hooks` 同用，一个命令一个目标）。

- 写 `antigravity-cli/settings.json` 的 `statusLine`。固定的文本有三段，按 agent 存在 proto 里（Claude 的三段不变），helper 的计划和终端对报告的校验都从那里取：
  - 包装的前缀 `{ $HOME/.phroura/bin/phroura statusline agy 2>/dev/null || cat; } | {` 加换行，后缀是换行加 `}`；
  - 单独的命令 `$HOME/.phroura/bin/phroura statusline agy --bar 2>/dev/null || :`。结尾的 `|| :` 让它在 helper 不存在时也以 0 退出：agy 对连续失败 30 次的 `statusLine` 会停用。
- 起点有三种，agy 自己写的默认值是第二种：

  | `statusLine` 原来的样子 | 写入 | 撤销 |
  |---|---|---|
  | 没有这个键 | 插入 `{"type": "command", "command": <单独的命令>}`，只有这两个键（不带 `enabled` 的对象 agy 照样认，实测） | 对象恰好是这两个键、值没被改过，就删掉这个键 |
  | `type` 和 `command` 都是空串 | 把这两个字符串包成 `command` 和单独的命令（`wrap`，原值是空串，前缀就是整个新值，后缀为空），别的键不动 | 对象里还有别的键（agy 自己写的默认值带 `enabled`）：`unwrap`，两个值还原成空串 |
  | `type` 是 `command`，`command` 非空 | `command` 两端加包装的前后缀（同 ADR-0037） | 去掉前后缀 |
  | 其余（`enabled` 为 false、`type` 是别的值） | `conflict` | 不动 |

  第二种仍然是 ADR-0037 的 `wrap`：改写的范围是一个字符串值的两端，原值整段保留，只是原值为空。报告里照旧只有 Phroura 的文本。前两种起点启用之后靠"对象里有没有别的键"分辨，不另存来源；原来恰好是只有两个空串的对象的，撤销时按第一种删键，两种结果对 agy 都是"没有状态栏"。
- 配了 `statusLine` 之后 agy 的整条底栏由命令的输出取代，输出为空底栏就是空的。所以单独的命令带 `--bar`：helper 不透传，自己打印一行，内容取自输入的 `cycle_mode`、`model.display_name`、`model.effort`，写成 `<模式> · <模型> · <强度>`；`cycle_mode` 缺了（默认模式）就省掉模式一段，`display_name` 末尾和强度相同的括号去掉，解析不了打印空行。信息和内置的底栏相当，内置的提示语（`? for shortcuts`、`esc to cancel`）不再有。
- `phroura statusline agy`：先把 stdin 原样写到 stdout（`--bar` 时改为打印那一行），再解析前 64 KiB，只取 `conversation_id`、`agent_state`、`tool_confirmation_pending`，映射成状态，**和上次成功报给这条终端连接的不同**才经通道 A 报一次 `session.status`：

  | `agent_state` | `tool_confirmation_pending` | state |
  |---|---|---|
  | `idle` | | `idle`，不带 `turnEnd`（回合结束仍由 `Stop` 说） |
  | `working`、`tool_use` | 否 | `running` |
  | `tool_use` | 是 | `waiting` |
  | 其余 | | 不报 |

  `conversation_id` 为空（第一条消息之前）不报。记录路径由 `$HOME/.gemini`（进程的环境继承自 agy）和 id 按第 2 节拼出并校验，不用输入里的 `transcript_path`（它写错了目录和文件名）。"上次报的"记在 `~/.phroura/run/statusline/agy-<id>`（连接的身份和状态），只在上报成功后写。输入里有账号邮箱、额度，一律不读、不记、不上报；Claude 那条路径上读额度的一步对 agy 不走。约束同 hook：退出码 0、stderr 不输出、报告阶段有时限。
- 这样报的状态和 hook 报的同等对待：改状态、等批准发通知、算作"有人告知"。两个 statusline 进程偶尔会前后脚到，后发的先到；不处理，下一个 hook 或下一次读屏会纠正。
- 它管不到的仍由读屏补：提问（`ask_question` 等回答时 `tool_confirmation_pending` 是空的）。
- 代价写在卡片上：要改用户的 `settings.json`；槽只有一个，别的工具重写它之后检查会报"未启用"，不自动重写；原来没有状态栏的用户，底栏换成我们打印的那一行。卡片的标题和说明按 agent 取文字；Chat 的上下文圆环"去设置里打开状态栏"的提示只对真的由状态栏报窗口大小的 agent 显示（现在是从"有没有 statusline 目标"推断的，改成 `AgentSpec` 的显式标志）。

### 6. Chat：只读 `transcript_full.jsonl`，按行映射

- 只读主文件。`transcript.jsonl` 是截断版（参数被二次编码、长内容截掉），`chunks/` 是主文件的字节切片，都不读。位置仍是字节偏移，core 的"变短或换 inode 就重订"不用改。
- 映射按行、无状态：

  | 记录的 `type` | chat 行 |
  |---|---|
  | `USER_INPUT` | `user`：取 `<USER_REQUEST>` 和 `</USER_REQUEST>` 之间的文字，外面的 `<ADDITIONAL_METADATA>`、`<USER_SETTINGS_CHANGE>` 丢掉；取出来是空的就跳过。图片数第一版恒为 0（见下） |
  | `PLANNER_RESPONSE` | 依次是 `thinking`、`text`、每个 `tool_calls` 一行 `toolUse`；**有正文而没有 `tool_calls`** 时再补一行 `turnEnd`。正文和调用都没有的（模型空回包，后面跟着 `ERROR_MESSAGE` 和重试）不补 |
  | `GENERIC` | `toolResult`：文字取 `content`，去掉开头连续的 `Created At: `、`Completed At: ` 行（通常重复成四行）。置错误的情形：`status` 为 `ERROR`、`INVALID`；或剩下的第一行是 `Command exited with code N` 而 N 不为 0。`RUNNING` 表示转成了后台任务，不是进行中 |
  | `SYSTEM_MESSAGE` | `content` 是一段固定的说明加 `<SYSTEM_MESSAGE>` 包着的正文；看正文第一行 `[Message] timestamp=… sender=<x> priority=… content=…` 里的 `sender`（只认这一行里 `content=` 之前的那一个，后面是不可信的文字）：以 `/task-<N>` 结尾是 `task` 通知，裸 UUID 是 `wake` 通知（子 agent 的回信），`system` 或没有这个头是 `info` 通知（比如重启后"后台任务已停"）。`task` 和 `wake` 开一个没有用户消息的回合，`info` 不开 |
  | `ERROR_MESSAGE` | `apiError` 通知，文字取 `error` 字段，没有就取 `content` 去掉 `Error: ` |
  | `CHECKPOINT` | `compacted` 通知 |
  | 其余、解析不了的行 | 跳过这一行 |

- `task` 通知的文字是头里 `content=` 之后的第一行（`Task id … finished …`）加结果的第一行，限长；它的工具 id 取 `s<N>`，正是启动这个任务的那次调用（`task-N` 的 N 是那一步结果行的 `step_index`）。
- **工具调用和结果按步骤下标配对**，记录里没有 call id。一个带 k 个调用的 `PLANNER_RESPONSE` 在 `step_index` 为 p 时，它的第 i 个调用（从 0 数）的结果是 p+1+i 那一步（本机 132 个带调用的步骤全部成立，并行、取消都不破坏它）。所以 `toolUse` 的 id 取 `s<p+1+i>`，`toolResult` 的 id 取 `s<自己的 step_index>`。
- `toolUse` 行的字段：工具名照记录原样；标题取参数里的 `toolSummary`；摘要按工具取（两套名字、两套参数名都认，同时有就取前一个）：

  | 工具 | 归类 | 摘要取自 |
  |---|---|---|
  | `read_file`、`view_file` | 读 | `Path`、`AbsolutePath` |
  | `write_file`、`write_to_file` | 写 | `Path`、`TargetFile`；字节数取 `Content`、`CodeContent` 的长度 |
  | `edit_file`、`replace_file_content`、`multi_replace_file_content` | 改 | `Path`、`TargetFile` |
  | `run_command` | 运行 | `CommandLine` 的第一行 |
  | 其余 | 其他 | 没有 |

  正文是参数逐项列出的通用格式。改文件的增删行数写在**结果行**上，取自结果文字里的 `(+a/-r lines)`，两个数同时给。按工具名归类的表有三处（终端的工具分类、helper 的回合摘要、手机端的回合），三处都加上这些名字，记录里的名字不改写。
- 行的时间取 `created_at`（秒精度）。helper 的回合摘要现在只认顶层的 `timestamp`，给它加一个可选的取时间接口，agy 读 `created_at`。
- **图片**：第一版不显示。用户行的图片数恒为 0，否则视图会去要图，而适配器不读图，画出来是一排失败的图块。
- 不实现的 Chat 能力：模型选择器、读图和用户图片、"上一轮"的比较、提示框内嵌、子 agent 的记录。对应的界面按 ADR-0023 以来的降级显示。
- 手机端聊天页的回合划分只认 `user` 和 `task` 开头，不认 `wake`，和桌面、helper 不一致；一并改成三种都认（Claude 的 `wake` 也因此对齐）。
- 记录本身带来的限制，第一版照实显示、不修饰：
  - Esc 中断的回合在记录里只有用户消息，没有中断标记；下一个回合出现之前它显示为没有回复的回合，状态由第 4 节说。
  - `/rewind` 之后 agy 不删旧行，新步骤复用旧的 `step_index` 接着追加，Chat 里被回退的那几步仍然在上面。
  - `/fork` 出的会话，记录从 fork 之后才开始，之前的历史在父会话里。
  - Esc 之后才结束的后台任务，它的 `task` 通知要等下一条用户消息时才写，排在那条消息前面，成一个只有通知的空回合。

### 7. 发送：只发给空闲的空输入框

- 声明 `ChatSend` 和 `ChatComposer`：`chat.ready` 只在屏幕上认出空的输入框时放行。"空的输入框"要看整屏，所以适配器的这个接口从"光标所在的一行"改为"整屏的行（带 SGR）加光标的行列"，Codex 的实现取其中的光标行，行为不变；调用处保留"光标可见"的守卫。agy 的判定：
  - 光标可见，`cursor_x` 为 2（tmux 从 0 数，即 `> ` 之后的第一格），`cursor_y` 是输入框的首行；
  - 上下各一条整行宽的 `─`，中间只有这一行（历史里的分隔线比窗格窄，120 列时 60、60 列时 57，不会被认成边线）；
  - 首行以有色、非粗体的 `>` 开头（历史里用户消息的回显是粗体的 `>`）；
  - `>` 之后没有默认前景色的可见字符（草稿和粘贴折叠出的 `[Pasted text #N …]` 是默认前景色）；有色的文字只能是占位提示，所以它不能以 `/` 或 `@` 开头（认出的斜杠命令也是有色的，光标可以被 Home 放回第 2 列）；
  - 下沿之下没有补全的弹层（紧跟的候选行和 `Navigate` 提示行）；
  - 上面没有转圈行（第 4 节的 `running`）。
  颜色只分"默认前景"和"有色"、"粗体"和"非粗体"，不比颜色值（随主题变）。带 SGR 的行逐行从默认样式解析（tmux 的行尾不复位，跨行延续的样式会被当成默认色，方向是不放行）；Claude 现有的样式行解析提成共用的，加上粗体。
- **有草稿不清**（`ChatClear` 为空）：agy 没有一个键能清空输入框，草稿在就不发，提示回终端处理。
- 用户在终端里敲 `!` 进的本地 shell 模式，首行是粗体的 `!` 而不是 `>`，认不成输入框，自然不发。粘贴的 `!x` 不会进这个模式，照常发给模型，所以 `!` 不进保留前缀。
- `ChatTerminalPrefixes` 是 `/`（粘贴的 `/x` 回车就是执行斜杠命令），`ChatCompletionPrefixes` 是 `@`。
- **正文整理之后以反斜杠结尾时补一个空格**：agy 把行尾的 `\` 加回车当成换行，不提交。这是 `AgentSpec` 的一个新标志，在整理正文的同一个函数里处理（桌面和 serve 共用），不按 kind 分支。
- 桌面端判断能不能发的几条路径：hook 没装、屏幕也没说过状态时不能发（提示去设置）；屏幕说过状态之后不再要求 hook（ADR-0034 的规则，有意如此）；第一条消息之前没有会话和记录，Chat 没有入口，**新开的 agy 的第一条消息要在终端里发**（已被 ADR-0062 取代：屏幕说出状态、还没有对话时有一个还没有记录的 Chat，第一条可以从那里发）。
- plan 模式不特殊处理：发过去的字会被 agy 改写成 `/plan <原文>`，那是用户在 TUI 里选的模式。
- 长消息粘贴后输入框里是折叠的占位，回车后提交的是全文（实测到 1000 行）。
- 不做：回答批准框和提问（`chat.keys`）、中断、附件、清草稿。批准框里的 3 会写 `settings.json`，要做 `chat.keys` 时这一项永不开放。

### 8. 会话列表

- 候选是每个 `brain/<id>/.system_generated/logs/transcript_full.jsonl`，id 取自路径，更新时间取 mtime，开始时间取首行的 `created_at`。没有发过消息的空会话没有这个文件，自然不出现。
- 先看首行：开头不是 `{"step_index":<n>,"source":"USER_EXPLICIT","type":"USER_INPUT"`（键序是固定的，按前缀比，不要求整行落在读取窗口里）就跳过，并且记住它不用再读：那是子 agent 的会话（以 `SYSTEM_MESSAGE` 开头）。fork 出的会话首行是 `USER_INPUT`，照常列。
- cwd 和标题不在记录里，取自 agy 自己的索引，在读这条记录时一起取（不走只补标题的那个接口，它会把后备的标题盖成空）：
  - cwd 依次找：`cache/conversation_metadata.json` 的 `conversations.<id>.summary.WorkspaceURIs` 第一项（`file://` URI：去前缀、解百分号、必须是绝对路径，别的方案跳过）；`cache/last_conversations.json`（`{工作区: 会话 id}`）里值等于这个 id 的工作区；`history.jsonl` 里 `conversationId` 等于它的最后一行的 `workspace`。
  - 标题依次取：索引的 `Title`、`Preview`、第一条用户消息。
  - **cwd 找不到的这一次不列，也不缓存**：第一份索引只在交互式 TUI 启动时重写，后两份也不全。
- 索引文件在一次扫描里各读一次，走会话扫描现有的按文件缓存。`conversation_metadata.json` 是一整个 JSON 对象，整读，上限 4 MiB，超了当作没有这份索引（退到后两份）；`history.jsonl` 读结尾的窗口。解析失败当作没有。

### 9. 说明

- skill 写到 `config/skills/phroura/SKILL.md`，和 Claude、pi 用同一份，整个文件归 Phroura（ADR-0010 的规则）。只在 `config/` 已经存在时写（第 2 节）。

### 10. 顺带修的一处

- 终端判断"同一条记录的另一种写法"现在比的是文件基名。agy 所有会话的基名都一样，会把换会话当成没换。记录路径的正则加第二个捕获组，取"对话的身份段"：Claude、Codex、pi 是文件名，agy 是 `brain/<id>`。两条路径都取得到身份段就比身份段，否则比整条路径；对现有三个 agent 行为不变。比较的函数因此要知道 kind。

### 取代

- ADR-0009"后续批次"里 agy 的一条（先放宽不变量 6）和"Gemini CLI 冻结为只识别……agy 落地时另写 ADR 决定去留"的后半句，由本 ADR 取代：不变量 6 不放宽，Gemini 保持只识别。
- ADR-0037 说状态栏的上报"只改 Chat 显示的模型设置，不改状态、不发通知、不授权发送"，那是对 Claude 的状态栏说的，仍然成立；agy 的状态栏报的是状态，按第 5 节和 hook 同等对待。
- ADR-0047 里"自述状态只有 Claude 有"的说法：agy 也有了。手机端的通知是对相邻快照的状态做差、不分 kind，所以 agy 读屏得到的等批准和"运行变空闲"在手机上会通知（桌面不会，见第 4 节）。不为 agy 另加规则。

## 后果

- 改动面：
  - `docs/protocol.md`：§2 和 §6.11（状态栏的去重文件）、§5.2、§5.5、§6.5、§6.7、§6.13、§6.15、§6.20、§7.1、§7.5、§7.6（agy 的目标、KIND 的列表和顺序、两条新的固定消息、状态栏按 agent 的三段文本）、附录 B、附录 C。`docs/DESIGN.md` §11.4 的状态栏一块按 agent 写。
  - 一条 `proto.Agents` 和几个通用的新字段（配置根下必须已有的子目录、行尾反斜杠补空格、状态栏是否报窗口、记录的身份段、状态栏的三段文本）；helper 的 `agent_agy*.go` 和三个新的可选接口（hook 的收尾、按屏幕读状态、记录的取时间），一个改了签名的接口（空输入框）；终端的 setup 校验、`applySelf`、记录身份的比较；`view.AgentInfo`、标志、卡片文字。
  - 手机端：kind 枚举、标志、名字、回合划分认 `wake`、工具名表。
  - 测试里写死的清单要跟着加（识别顺序、hook 适配器、setup 的 kind 和文件形状、每个 agent 设环境变量的两处要容得下空的 `SetupEnv`）。夹具取自 S25 的真实记录和截屏，脱敏；截屏要补齐到窗格的高度并带上光标的位置和可见性。
  - 没有新方法；新增的是 kind、setup 目标、固定消息和可选字段，协议版本不升。
- agy 的 hook 文件里多一个 `phroura` key；每次模型调用和回合结束各多一次 helper 的启动，同步地挡在 agent 前面。没连上终端时这条路径 6 ms，包了 shell 约 10 ms（arm64）；连上之后的上报耗时没测（V1），时限仍是 hook 的 800 ms。
- 状态的及时性分两档。默认靠 hook 加读屏：读屏的状态只随快照刷新（默认 2 秒），等批准和取消最迟晚一个间隔看到，桌面上等批准没有通知。开了 statusLine 包装：转移在 0.3 秒内到，等批准有通知。
- 每次快照对每个 agy 窗格多一次 tmux 调用，串行，有超时。
- 读屏是对 TUI 画面的依赖，agy 改版会坏，坏的方式是"不报状态"和"不让发送"，不会发错地方。认不出的情形里已知的两个：用户用 `!cmd` 跑本地命令期间屏幕和空闲一样，会判成 `idle`；排队的消息很多时转圈行可能被挤出 10 行之外。用户把 `/config` 的渲染模式改成全屏（备用屏）时结构相同，照样能认。
- agy 升级很快（本机一天里从 1.5.5 到 1.5.9）。空 stdout 被放行、`{}` 的含义、记录只追加、步骤下标的配对，都不是它承诺的接口；回归清单在 `spikes/25-agy/README.md`，夹具注明版本，解析不了的行只跳过那一行。
- 第一版的 agy Chat 没有模型选择器、图片、"上一轮"、内嵌的提示框和中断；批准和提问要回终端答；新开的会话第一条消息要在终端里发（这一项已被 ADR-0062 取代）。记进 `docs/PROGRESS.md`。

## 考虑过的其他方案

- **读 SQLite。** 库里有记录没有的东西：流式的半成品文字、等批准的步骤、call id、被取消的步骤、每轮结束的标记。S25 写了纯标准库的只读实现（页、溢出页、WAL 重放、无 schema 的 protobuf，约 1100 行）并对 90 个库逐行对拍、压测过无锁并发读；它不违反不变量 7，但要长期维护 WAL 的一致性细节和随版本漂移的字段号，而 Chat 要的行 JSONL 已经给了。等真的要流式文字时再拿出来。
- **引 modernc.org/sqlite。** 违反不变量 7，helper 大 60% 以上，还会作为 WAL 读者去写 agy 的 `-shm`。
- **hook 静默，不包 `printf`。** 实测可行，少一层 shell。用户选了保险的写法。
- **放宽不变量 6，让 `phroura hook` 自己输出 `{}`。** ADR-0009 原来的打算。要改 hook 的 core、处理 SIGPIPE，换来的和 shell 里一个 `printf` 一样。
- **订阅 `PreToolUse` 来认提问和等批准。** 它在框出现之前触发，分不清；输出稍有不对就拒绝或弄坏工具调用。
- **默认就包装 statusLine。** 信号最好，但要改用户的设置、占掉唯一的槽，没有状态栏的用户底栏会变。做成可选。
- **占 `title` 命令的槽而不是 `statusLine`。** agy 把同一份状态 JSON 也给设置里的 `title` 命令，输出变成终端标题，不替换底栏（Entire 这样用）。S25 没测它的输入有没有这两个字段、输出为空时标题怎么变、对 tmux 窗口名的影响，第一版不选。
- **OSC 7501。** 四种状态和取消都有，但默认不发（要在启动前设环境变量）、agy 不做 tmux 的透传包装，只能用 `pipe-pane` 截原始输出，而一个窗格只有一路 `pipe-pane`，消费者不读时 tmux 的内存会涨。
- **走 ACP（T3 Code 的路线）。** 那是另起一个结构化后端的进程，和"同一个 TUI 进程原地换显示"（ADR-0023）相反。T3 Code 为了补 ACP 的缺口也在读同一份记录和库，它踩过的坑（API 错误只是一条普通消息、编辑工具的行号不可信、参数名两套、提问不能当审批）记在 S25 里。
- **由 hook 写 Phroura 自己的会话索引**（ADR-0009 给 opencode 留的办法）。agy 自己的三份索引拼起来够用；找不到 cwd 的那一段不列，比多维护一份索引省事。
- **把 agy 的工具名改写成 Claude 的名字**（`run_command` 写成 `Bash`），省掉三张名字表的改动。界面上显示的就不是 agy 自己的工具名了。
- **把 Gemini 的登记改成 agy。** 两个产品的进程、记录、hook 都不同，约 40 处测试拿 Gemini 当"已登记、无能力"的哨兵。

## 验证项

| 编号 | 内容 | 级别 |
|---|---|---|
| V1 | 全局 `config/hooks.json` 里的 `phroura` key 在已信任的 TUI 里真的触发；运行中的 TUI 下一回合热加载，文件原先不存在、setup 新建的也一样；包装后的命令在 auto 和 accept-edits 下跑一个带工具的回合，`PreInvocation` 和 `Stop` 输出 `{}` 不改变行为；连上终端时每次事件的耗时 | 3 |
| V2 | `config/skills/phroura/SKILL.md` 被 agy 发现（`agy -p /skills` 列得出） | 3 |
| V3 | 读屏分类和输入框识别对 S25 的截屏（补齐后）全部正确，含 60、80、120 列，深色、浅色主题，全屏渲染模式，斜杠命令草稿加 Home，两条排队消息；真实 TUI 里空闲、运行、批准框、提问、Esc 之后、命令转后台期间各走一遍 | 1、3 |
| V4 | `/clear`、`/resume` 之后 Chat 切到新会话的记录，第一个 `PreInvocation` 不被当成子 agent 丢掉 | 3、5 |
| V5 | Windows 真机：从 Chat 发一条、长消息折叠后发出、草稿挡住、shell 模式挡住、行尾反斜杠 | 4、5 |
| V6 | statusLine 包装：三种起点各自的写入和撤销逐字节还原；agy 的 5 秒超时和 300 ms 节流下不丢状态、底栏不坏；helper 不存在时调用 30 次以上 `statusLine` 仍在 | 3 |
| V7 | 子 agent 运行期间父会话的状态不被子的事件带偏 | 3 |

### 验证结果（2026-11-16，agy 1.5.9，开发机）

做法：假的 HOME（`config/` 独立，`antigravity-cli/` 除 `settings.json` 外链到真实目录以沿用登录）、私有的 tmux socket、一个只记录请求的假通道 A 服务端，`phroura serve --stdio` 由脚本驱动。Windows 上的终端没有参与。

| 编号 | 结果 |
|---|---|
| V1 | 通过，缺两项。全局 `hooks.json` 的 `phroura` key 触发，通道 A 收到 `running` 和带 `turnEnd` 的 `idle`；把文件删掉跑一回合没有事件，setup 新建之后运行中的 TUI 下一回合就有（热加载）；auto 下带工具的回合行为不变。没量：accept-edits 下带工具的回合、每次事件的耗时 |
| V2 | 通过 |
| V3 | 第 1 级通过（48 张截屏的三项期望全对）。第 3 级走了空闲、草稿、`/help` 面板、shell 模式、批准框、批准之后、`/resume` 的选择器，状态和 `chat.ready` 都对。没走：提问、Esc 之后、命令转后台期间 |
| V4 | 服务器侧通过：`/clear` 之后快照里的会话立刻换成新的，新会话的第一个 `PreInvocation` 照常上报。`/resume` 只开了选择器，没有真的恢复一个；Chat 界面的切换（第 5 级）没测 |
| V5 | 没测。服务器侧的 `chat.send` 发给真实的 TUI：发出去了，行尾的反斜杠原样到了记录里；草稿、面板、shell 模式挡住（`composer`），批准框挡住（`waiting`）。长消息折叠没测 |
| V6 | 通过，缺两项。三种起点的写入都被真实的 agy 接受（没有键的起点不带 `enabled` 也认），已有命令的输出原样留在底栏；撤销之后没有键、两个空串两种起点逐字节还原，已有命令的起点 JSON 值相等、字节不同（agy 运行期间自己重排了键的顺序）。批准框出现时报 `waiting`，一个回合只多报两次。没测：5 秒超时和 300 ms 节流下的压力、helper 不存在时调用 30 次以上 |
| V7 | 通过：起一个子 agent 的回合，通道 A 只收到父会话的事件，最后的 `Stop` 带 `background.other: 1` |

