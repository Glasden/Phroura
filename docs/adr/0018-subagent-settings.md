# ADR-0018：设置页的"子代理"分组：总开关、结构化预设、按调用方的可见性

状态：已采纳（2026-11-06；实测见 `spikes/08-preset-flags`）

## 背景

ADR-0016 的预设只能关掉 Phroura、手写 `settings.json` 的 `presets`，每条是一整行命令。用户的真实用法是几个预设只差模型和思考强度；想覆盖内置的 `default`，要把启动命令抄一遍，并且和 agent 页的启动命令失去同步。和子代理有关的设置还散在通用（自动分屏）和 agent 权限（`agent.spawn`、`agent.presets`）里。

用户要一个"子代理"分组，把这些收进来，并新增四样：

1. 总开关：关闭后 Phroura 不再负责子代理，相关 skill 也隐藏。
2. 预设正式实现：按 harness 分类，可配模型、思考强度、服务等级、调用提示词、系统提示词、自定义参数。
3. 按预设粒度控制可见，比如 Claude Code 只能看到 Codex 的 A、B 两个预设。
4. 派发时可以隐藏 agent 的底栏，省空间。

对真实二进制的实测（Claude Code 2.1.318、Codex 0.166.0，隔离环境配假模型，详见 spike）改变了其中几项的做法：

- `claude --settings '{"statusLine": null}'` 不能用：schema 不收 null，TUI 弹 Settings Error 框，整份 `--settings` 被丢弃，hook 不触发，首条 prompt 不提交，子 agent 读成 `no_signal`。能用的 `{"statusLine":{"type":"command","command":"true"}}` 留一行空行：N 行状态行省 N-1 行，没配状态行的多 1 行。
- `--settings` 重复时后者整份替换，所以 Phroura 要合成的只能是一份，用户在自定义参数里再写一个就把它盖掉了。
- `codex -c 'tui.status_line=[]'` 整行消失，省 1 行，`exec` 不受影响。
- 服务等级不是两档：Codex 的 `fast` 是 `priority` 的别名，请求体都是 `priority`；Claude 没有 `priority`，只有 `fastMode`，实测只对部分 Opus 模型发 `speed:"fast"`。
- 系统提示词有追加和替换两种。替换丢掉默认的工具和安全说明（Claude 约 6100 字符变 280，Codex 丢约 21 KB）。Codex 的 `-c` 值先按 TOML 解析，以引号开头、`true`、纯数字的正文会被改写或报错。
- 启动行超过 4095 字节时，shell 没就绪的 tty 规范模式会截断它，截断的前缀照样执行。

## 决定

**分组。** 设置页在 agent 之后加"子代理"。搬进来：子 agent 自动分屏、`agent.spawn` 的级别（存储键 `general.autoSplit`、`permissions["agent.spawn"]` 不动，不迁移）。`agent.presets` 不再单列，并入总开关，文件里手写的值仍生效。权限页的分组从五组变四组。agent 页的启动和恢复命令不搬：它同时驱动新建、恢复和内置 `default`，子代理页只读显示并链过去。

**新增的存储。** `settings.json` 加 `subagents` 对象，缺省即默认：

```jsonc
"subagents": {
  "enabled": false,                               // 缺省开，只在关时写 false
  "visibility": {"claude": ["codex/a", "codex/b"]}, // 键是调用方的 kind，缺省是全部；[] 表示都看不到
  "hideFooter": {"codex": true},                   // 按派发出去的 harness，缺省关
  "systemPrompt": "…",                             // 公共系统提示词，缺省空
  "maxRunning": 4,                                 // 1–8，缺省 8，只能调小
  "autoClose": "15m"                               // off（缺省）、5m、15m、60m
}
```

**总开关。** 关闭的语义是"这台电脑的 Phroura 不再接受 agent 的派发请求"，不写服务器。

- 请求：`agent.spawn`、`agent.presets` 入口和批准后的复核都查它，关闭时返回 `policy_denied`，`data.cause` 为 `off`，message 含 `sub-agents are turned off in the terminal's settings`，退出码 4。它压过可见性和预设查找，所以 agent 看到的总是这一句。不并进方法级的 levels，不覆盖用户存的 `agent.spawn` 级别，重新打开时全部原样回来。
- 待批准的卡片立刻结束（`EndSpawnOff`），不抢焦点，活动流里记"设置已关闭"。方法级改成 `disabled` 时同样结束（`EndMethodDisabled`），修掉"点了允许、归档成已允许，agent 却收到拒绝"的缺口。已经批准、正在启动的一批跑完。
- 活着的子会话不关不藏；`join`、`children`、`close`、`hook`、`--help` 不连终端，照常。自动分屏不再触发。
- 界面文案写"不再接受 agent 的派发请求"，不写"agent 看不到"。

**skill 隐藏是自门控。** Phroura 不知道用户把 delegate skill 拷到了哪、叫什么（ADR-0016），也不往用户配置写 `skillOverrides`。参考 skill 第 2 步 `phroura presets`，看到 `cause=off` 就整份不再动作。设置是本机的、说明文件是每台服务器每个配置目录的，按开关写文件会在多终端之间来回漂移，还要重新弹首次设置卡片。代价是 skill 的描述仍占一小段 token，页面上写明这一点。

agent 收到 `cause=off` 时告诉用户一次、不重试，不说成"被拒绝"。要不要走别的委派方式由用户的其它 skill 决定，参考 skill 既不禁止也不鼓励：ADR-0016 的"不要退回直接跑"讲的是绕开用户要看的卡片，这里用户已经关掉了整个功能，没有卡片可绕。

**预设的字段。** `presets[]` 加 `base`、`model`、`effort`、`tier`、`permission`、`system`、`args`、`disabled`、`split`，`command`、`resume` 变成可选。

| 字段 | 含义 |
|---|---|
| `description` | 就是用户说的"调用提示词"：agent 决定何时选这个预设的唯一依据，`presets` 原样给它看。单行，≤200 字，保存时清洗（§9.13 的不可信文本规则同样管显示）。不做拼进任务的前后缀，提示词结构归 skill（ADR-0016 的分工） |
| `base` | 启动命令的基底。空时 `tui` 跟随 agent 页的启动命令，`exec` 用内置的程序名。用来写包装器 |
| `model` | 自由文本加静态建议，不做动态目录。留空继承服务器上的配置 |
| `effort` | 枚举，按 harness 给选项，不暴露 Codex 的 `ultra`（实际发 `xhigh`，还会让它主动派原生子代理） |
| `tier` | 三态：继承、标准、快速。不并列 fast 和 priority。Codex 编译成 `service_tier="priority"` 或 `"default"`，Claude 是 `fastMode` |
| `permission` | 按 harness 的下拉，危险档（`--yolo`、`danger-full-access`、`bypassPermissions`）不进下拉，用户要写就进 `args`。它和 `level` 是两条轴：一个是子 agent 自己的权限，一个是派发要不要弹卡片 |
| `system` | 只追加，不做替换模式 |
| `args` | 自定义参数，放在结构化字段之后，所以后者生效。里面出现字面的 `{id}` 或第二个 `--settings`（对声明了它的 harness）时拒绝保存；会让 hook 失效的参数（`--bare`、`--disable hooks` 等）和危险参数只警告不拦：有包装器的用户可能有合法写法 |
| `level` | 界面只给 auto、confirm；手写 `disabled` 仍生效 |
| `disabled` | 只在停用时写 `true`。停用的不列出、点名 `not_found`，和不存在同形 |
| `split` | 自动分屏时：缺省跟随预设（内置 Claude `exec` 不参与，它的 stdout 重定向进文件，窗格是空的）、`skip`、`join` |

**手写命令和结构化互斥。** 有 `command` 的条目是 raw 模式：整条替换同 key 的内置，结构化字段不生效，不反解析，界面标"自定义命令"。没有 `command` 的是结构化：同 key 有内置时按字段叠加（不用抄命令），否则是新预设。结构化条目 `command` 是空的，旧版本读到按无效条目原样保留，不会误跑。

内置的 `default`、`exec` 不能删、不能改名，有"复制为新预设"和"恢复默认"（去掉叠加条目）。`kind` 创建后锁定。同 kind 内名字唯一，和内置同名时明示是覆盖；改名提示 skill 里按名字引用的要同步改。文件里读不懂的字段跟着预设走：条目记着读进来时的键，改名时编辑器保留它，复制不带；存储层不靠"一删一增"猜，猜不准。

**编译在终端侧。** flag 的写法放进 `view.AgentInfo` 的一张模板（指针字段，表保持可比较），函数按模板走、不写 kind 分支。命令和续接由同一组字段生成：内置 `exec` 拆成头、续接段、尾，插入点不靠在整串里找。引号只用三种：裸 token、不含 `'` 和 `\` 的单引号字面量、`"$PHROURA_*"`，这样 sh 系和 fish 都对。Claude 的 `fastMode`、`statusLine` 合成唯一一份 `--settings` JSON。编译结果 ≤3072 字节，超了拒绝保存；helper 的 `spawnLine` 再加一道 ≤4095 字节的守卫，超了 `invalid_params`，不建会话。确认卡片显示完整的最终命令，不再截断（DESIGN §9.3 本来就这么要求，代码是 2000 字符）。

**系统提示词走文件。** 命令是单行、禁控制字符，多行正文进不去。`agent.launch` 加可选的 `system`，helper 写 `system.md`（0600），环境变量 `PHROURA_SYSTEM_FILE` 指向它，`__spawn exited` 时和 `prompt.md` 一起删；命令里是 `"$(cat "$PHROURA_SYSTEM_FILE")"`。模板声明正文要不要编码：Codex 的 `-c` 走 TOML，终端把正文编码成 JSON 引号形式再交给 `system`，卡片显示原文。全局的公共系统提示词加在预设的前面。和 prompt 一样会进 argv（ADR-0016 已接受），界面写"不要放密钥"，归档的卡片不留正文。预设的命令、续接、系统提示词含通道 A 的 token 时拒绝派发：卡片会把它脱敏，执行却不会，批准的就不是要跑的。字段下写明续接时的实际行为：Claude 冻结在首请求，Codex 新旧并存。

**可见性。** 调用方的 kind 取快照里已验证窗格的 `PaneAgent.Kind`，不用 hello 的 `origin` 自报。不进 `samePermissionRoutes`，否则 agent 一启停就递增路由版本。没配规则的调用方（普通 shell、other、gemini、解析不到）看全部。嵌套时（外层 Claude、内层 codex）按快照算，也就是外层。

隐藏的预设 `presets` 不列，`spawn` 返回和不存在逐字相同的 `not_found`（`--resume` 也先走这条），消息加 `run phroura presets`。批准后的复核用请求时记下的调用方，等待期间被藏了等于预设没了。"仅所选"下新预设默认不可见，失效的键忽略，界面显示"N 项已失效"。

求值链固定：总开关 → 预设启用 → 对调用方可见 → 方法级 → 预设级 → 同仓库下限。可见性只决定在不在，级别只决定怎么批准，**不因调用方的 kind 放宽任何级别**。这不是权限边界：同 uid 的进程能改 tmux 选项，也能换父进程。页面上写明。批准后的复核读设置和占名额在同一把锁里，设置也在这把锁里发布，所以一次改动之后不会再有按旧设置启动的请求。

**隐藏底栏。** 按 harness 的开关，默认关，只作用于派发的 `tui` 预设（含续接），不碰手动开的会话，raw 不注入，`exec` 没有底栏所以不显示。Claude 用 `command:"true"`，开关旁写明留空行和没配状态行时多 1 行的副作用，绝不写 `null`。

隐藏后看不出是哪个预设，所以补上预设名：`agent.launch` 同一次 tmux 调用写 `@phroura-preset`，快照的 `spawn` 加可选的 `preset`，左栏行和并排格子的标题显示"名字 · 预设"。不从设置推断模型和强度：启动后预设被编辑，标题就在撒谎。顺带把标签条的标题统一成显示名。

**另外两项设置。**

- 同时运行上限（全局 1–8，默认 8）：和硬上限取 min，只能调小。一批超过它时，`limit_reached` 的 message 说清上限是多少、来自设置。
- 已结束子会话自动关闭（全局，默认关）：只动 `idle` 和 `exited`，不动打开着标签的（在布局里的会话，关掉会改几何，DESIGN 原则 3）和等处理的，关之前按 socket、session ID、创建时间核对还是同一个会话。helper 也按身份关（`tmux.killSession` 可选的 `id`、`created`），对不上返回 `not_found`：快照还没到的同名新会话不能被关掉。比较创建时间和关闭是 tmux 里的一步（`if-shell -F`），中途重启的服务器不会丢掉恰好同 ID 的会话。调用途中用户打开了它，回复回来也不摘标签。失败隔一分钟重试，不等下一个快照：内容不变时 helper 不发。计时从进入该状态算，只在内存里，换状态就清零。回复已经写进结果目录，关掉不影响 `join`（ADR-0016）。

**附带。** 预设改完立即生效：`syncSpawnSettings` 活读，不再只在连接时取一次。`tui` 预设的行上显示 hook 状态（待批准、需要更新，数据来自已有的 setup 检查，链到 agent 页）。`no_signal` 走已有的"会话等待时发系统通知"，不加新开关，通知标题用显示名。

## 后果

- 取代 ADR-0017 里"设置页通用的布局分组"一句；ADR-0016 的"不写结构化预设""预设命令原样执行"对结构化预设不再成立（raw 条目仍是原样），`default` 可以按字段叠加。
- 改协议（不升版本，都是可选字段或新 cause）：`agent.launch.system`、`TmuxSpawn.preset`、`@phroura-preset`、`data.cause=off`。
- `AgentInfo` 多一张会腐烂的表：flag 写法、强度取值和危险参数都随 agent 版本变（ADR-0009 的代价）。写错 `tui.*` 键静默忽略、值类型错 TUI 拒启，所以模板要有实测，版本变了重测。
- Claude 底栏省的行数看用户的状态行，只有多行状态行才划算。
- 关掉总开关不会让 skill 从 agent 的上下文消失，只会让它用不了。
- 多个 Windows 终端连同一台服务器时，总开关、预设、可见性各算各的，后连的抢走 socket（protocol §5.1），谁连着谁说了算。
- 手写 `settings.json` 后运行中不读回，要重启，和别的设置一样。

## 考虑过的其他方案

- **skill 由 Phroura 接管、按开关装卸**：要推翻 ADR-0016 的分工，多配置目录、多终端下说明文件会漂移，每次切换都要走展示和确认。不做。
- **往 Claude 的 `skillOverrides`、Codex 的 `skills.config` 注入隐藏 skill**：要用户填 skill 名，只影响 Phroura 新开的进程，还占掉 `--settings` 的唯一槽位。不做。
- **调用提示词做成任务前后缀**：和 agent 写的 prompt 混在一起，占 120 KiB 的预算，这个上限还是批准之后才校验。固定要求放系统提示词。
- **系统提示词替换模式**：丢掉默认的工具和安全说明；Codex 的文件缺失或为空时启动就退出。不做。
- **用 `level: disabled` 表示关掉预设**：agent 还看得到，点名得 4，读成"问用户"。`disabled` 和不存在同形。
- **调用方取 hello 的 `origin.agent.kind`**：自报，改个环境变量就变，ADR-0016 已经不用它做决定。
- **把总开关并进方法级 levels**：关闭时要改用户存的级别，重开时还原不了；而且错误文字和 `disabled` 分不开。
- **动态模型目录**：要加通道 B 方法，`codex debug models` 约 745 KB 还带指令正文；静态建议过期不致命。以后再说。
- **试运行按钮**：`phroura spawn <kind> --preset X --prompt hi` 走同样的卡片，已经能试。
- **超时、保留时长、回复长度可调**：都要进 `meta.json` 或通道 B，没有场景证据。
