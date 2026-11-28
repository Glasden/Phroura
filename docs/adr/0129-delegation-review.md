# ADR-0129 委派的复核：派活时指定复核者，整批结束后由 Phroura 启动并合成结论

- 状态：已采纳（2026-11-28，用户同意，修复环按用户的修改定为第 10 条；S40 见"验证"）
- 日期：2026-11-28

## 背景

用户要在 Phroura 里用**协调者模式**：主会话只派活（原生子代理或 `phroura delegate`）、把控整体进度，长时间保持上下文干净。委派的寻址本来就不依赖对话（protocol §7.8：父会话加名字，父会话按 tmux 认），协调者 `/clear` 或重启之后照样能 `send`、`await`、`show`，这一块不用做。

协调者上下文里最大的一块是验收。用户现在的 delegate skill 要求主会话自己 `git diff`、自己跑受影响的验证；ADR-0027 的 `audit` 预设是协调者需要时另派的第二意见，结论仍由协调者逐条核实。协调者模式下这两件事都要从协调者身上拿走。

用户 2026-11-28 在对话里定下的结构：

1. 协调者派活时同时指定一个复核委派。复核者直接拿到 worker 的工作结果，对照协调者的要求和 worker 的改动审查，再把结论交给协调者；协调者直接采用复核者的结论。
2. 一个复核者可以审一批 worker，几个 worker 都结束之后统一交给它。

讨论中补上的几条：

- 复核者不看 worker 的自述（`claim`、回复）。ADR-0027 记下的用法和用户的 skill 都是"不要把实施方的自述给审核"，免得锚定；自述里最常见的假话（"测试都过了"）Phroura 的事实已经能揭穿（`unmet`）。
- "直接采用"采用的是复核者的判断。不靠模型的几项事实（check、越界、复核者零改动、复核期间没人写）由 Phroura 判，任一项不成立就不算通过。
- 合批的价值主要在跨块的问题（接口对不上、重复实现、语义冲突），所以要把几块合起来看、合起来测。

只靠 skill 加协调者写的脚本也串得起来，但这个状态机（等整批、剔出没做完的、合进一棵树、按块出结论、攒批复验）每次由模型现写，没有测试；状态在脚本的变量里，协调者被压缩或重启就断；注入给复核者的内容全凭脚本自觉，容易把自述带进去。用户决定直接做成功能。

前提要实测：复核者只拿要求、事实和改动时判得准不准，一次审几块会不会稀释。S40 回答这些，结论出来之前是待验证。

## 决定

### 1. 复核是一种委派：简报头 `reviews`

- 新键 `reviews`（只用于 `delegate` 和复核的 `send`）：逗号分隔的委派名，1 到 8 个，都是同一父会话里的委派。带它的委派是**复核**，它审的委派叫**块**。复核本身是普通委派：名字、轮次、`send`、`show`、`close`、`await` 照旧，§7.8 的结论表照旧算它自己这一轮。
- 复核只读：写了 `writes`、`cwd`、`worktree` 是用法错误（退出码 2），目录由 Phroura 定（第 4 条）。
- `check` 不写时取各块当前一轮 check 的并集（按文本去重，按块的顺序），超过 16 条退出码 2，请协调者自己写合起来的 check；写了就用写的。check 照 §7.8 在复核的工作目录（集成树）里跑，测的是合起来的代码。
- 块必须是写代码的委派（`writes` 非空），并且有自己的工作树：不能是调用方当前所在的那棵，同一份复核的两块也不能共用一棵。用 `--review` 一起派的批，派发时就查，不合规则退出码 2；事后才出现的共用（`facts.git.shared`）按第 6 条处理。只读的委派不能被复核：要审它就得给复核者看它的回复，那正是第 5 条不给的东西。
- 递归规则不变：复核者和块都不能再委派（§5.3）。

### 2. 派发和登记

- `phroura delegate a.md b.md c.md --review r.md`：照常派 a、b、c（同一张卡片），再登记一份 `reviews: a, b, c` 的复核。`r.md` 里写了 `reviews` 就必须和这一批一致。
- 也可以单独 `phroura delegate r.md`，`r.md` 里写 `reviews`，审已经在跑或已经结束的委派。
- **登记**：复核不马上启动，先在 `~/.phroura/spawn/reviews/<登记 id>/` 写一份待启动记录（目录 0700，文件 0600，原子写）：父会话（§6.12 区分父会话的那几项）、复核的名字、简报全文、块的名单、caller、登记时刻。简报在登记之前查完（预设存在、只读、check 合规），有问题整批都不发，同 §7.8"查完所有简报才退出"。登记随 `spawn/` 的清理在 24 小时后删除。
- 名册（`show`）列出待启动的复核，如 `auth-review  review pending  waiting: store, api`；块那一行注明 `held for review auth-review`。

### 3. 什么时候启动、由谁启动

- 每一块的当前一轮都结算了（结论不是 `working`、`needs_user`），复核启动。
- 结论是 `done`、`claimed` 的块**进复核**。其余的（`unmet`、`partial`、`question`、`failed`、`no_report`、`no_reply`、`interrupted`、`crashed`、`closed`）**剔出**：照现在的方式作为结果交给协调者，复核不等它；修好之后用第 7 条的复验补进来。一块都没进的，复核不启动，登记作废，结果里写明。
- **只由父会话的 CLI 推进**：等待中的 `delegate`、`send`、`await` 每次读结果目录时顺带看这个父会话的待启动复核，条件满足就在登记目录里用 `O_EXCL` 建 `launched` 抢到启动权，再照常调 `agent.spawn`。`show` 不推进，它不阻塞、没有副作用。serve 不代为启动：`agent.spawn` 走通道 A，带调用方身份、父会话和卡片，由 serve 发起等于多一条不经 CLI 的派活路径，§5.3 的分级要重新论证。代价是协调者的等待进程不在时（命令被杀、重启后还没 `await`），复核要等它下次 `await` 才启动；这期间结束的块没被认领，父会话那一行照常显示"有未读结果"。
- 进复核的块，由启动复核的那个进程替它们建 `announced`（caller 记 `{"review": "<复核名>"}`），所以不各自唤醒协调者，它们的事实写进复核的结果。待启动复核名单里的块不算 §7.8 的"顺带"，不点名的 `await` 也不单独打印它们；点名的 `await <块>` 照旧打印，那是协调者自己要的。
- **权限**：复核那一轮照 §5.3 在启动时判级别、目录下限、无人代接。登记不是预先批准，派 a、b、c 的那张卡片也不包括复核。`confirm` 的预设这时才弹卡片；设备都不在时要确认的复核 `policy_denied`（cause `unattended`），结果写 `review <名字>: not started (unattended)`，退出码 4。

### 4. 复核看的树

- **集成树**：Phroura 为这一轮复核建一棵托管 worktree（ADR-0091）`<主工作树>/.phroura/worktrees/<复核名>`，分离 HEAD，起点是各块 `base.json` 的 `head.start`。各块起点不同时，取其中一个、其余都是它祖先的那个；没有这样的提交就不建集成树（见下面的"合不起来"）。名字被别的 worktree 占着时退出码 1。
- **取改动**：在每块自己的工作树里，用 Phroura 的临时索引文件（`GIT_INDEX_FILE`）`add -A`、`write-tree`，再取它和 `head.start` 之间的二进制 diff。含未跟踪的文件（不含被忽略的）、删除、改名、权限位，worker 提交过也一样。不动块的索引、HEAD 和文件。
- **应用**：在集成树里按块的顺序 `git apply --binary`，结果留成未提交的改动，复核者 `git diff` 就看得到全部。取改动和应用都不运行仓库配置里的程序（过滤器、fsmonitor；`apply` 不触发 hook），git 走 ADR-0121 的受控配置视图。
- **合不起来**（起点对不上，或某一块应用失败）：删掉集成树，复核者改看各块自己的树（工作目录是第一块的树，prompt 里列出每棵树的路径），不跑合起来的 check，结果写 `integration: failed (<原因>)`，按第 6 条算成要协调者判断。
- 集成树是看和测用的临时树，不是合并的结果，不从它提交。协调者在通过之后照常合并各块的分支。`close <复核名>` 时，集成树和 Phroura 最后一次记下的指纹（第 6 条）一致就删掉，不一致就留着、打印路径。复验（第 7 条）每次重建。

### 5. 给复核者的内容

CLI 拼好 prompt 交给 `agent.spawn`，卡片上看到的就是全文（serve 照旧在最前面加来源行）：

1. `[phroura] Review "auth-review", round 1. The sender sees only your final message.`
2. 协调者写的复核简报正文：要证明或找出反例的结论（编号的清单），以及已判为不改、不算问题的几条（第 10 条）。
3. Phroura 生成的一段，开头写明 `[phroura] Computed by Phroura, not written by the sender or the workers:`。每块一节：块名、工作树路径、起点、这一块各轮的简报正文（协调者写的要求，取自各轮的 `brief.md`），以及事实（改动的文件和增删、越界、`othersWrites`、check 的结果和失败的末尾几行）；最后是集成树的路径、应用了哪几块。**不放 worker 的 `claim` 和回复。** 这一段超过 48 KiB 时写进登记目录里的一个文件，prompt 里只给路径。
4. 固定的尾段，代替 §7.8 给 worker 的那段：

```
[phroura] Review each block on its own, then how the blocks fit together. You see the sender's requirements and Phroura's measurements, not the workers' accounts of their work.
When you stop, begin your final message with exactly one line:
  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
then exactly one line per block:
  REVIEW <block>: pass | fix | escalate
then your findings, one per line, at most 10 per block and 10 across blocks:
  FINDING <block>-<n> <path>:<line> <one sentence>
  FINDING cross-<n> <path>:<line> <one sentence>
then a blank line and your full report.
fix: the worker can correct it within its requirements. escalate: it needs the sender's decision (a requirement is unclear or wrong, blocks conflict, the scope must change).
Scope: read-only; do not change any file, and do not run formatters or generators that write. Changes are reported to the sender.
```

协调者在块的简报里给要求编号（R1、R2……）时，复核者可以在发现里引用，Phroura 不解析编号。

### 6. 合成结论

Phroura 按块合成**复核结论**，复核者的话只是其中一项输入：

| 块的复核结论 | 条件 |
|---|---|
| `excluded` | 第 3 条剔出的块（它自己的结果已经单独交给协调者） |
| `escalate` | 复核者给它的 `REVIEW` 行缺了、解析不了或者说 `escalate`；这块的工作树在复核期间变了（指纹不同，分不出是谁写的）；它的事实是 `shared`；它的 `othersWrites` 非空（和别的块写了同一处） |
| `fix` | 复核者说 `fix`，上一行都不成立 |
| `pass` | 复核者说 `pass`，上面都不成立 |

整批另有几道门，任一道不过，这一批的 `pass` 一律改成 `escalate`，原因逐条写出：

- 复核者这一轮的 §7.8 结论不是 `done` 或 `claimed`。`unmet` 是合起来的 check 没过：各块的 check 在自己的树里过了、合起来没过，是跨块的问题；`question`、`partial`、`failed`、`no_report` 等是复核没做完。
- 复核者看过的任何一棵树（集成树和各块的树）的指纹变了。
- 集成树合不起来。

**指纹**是一棵树此刻的完整内容：同"取改动"的临时索引做 `write-tree` 得到的树对象，加上 HEAD。复核启动前记下各棵树的；复核者这一轮结算后、跑 check 之前再取一次比较。单字节的改动、新的未跟踪文件都会改变它，被忽略的文件不算。集成树里本来就有应用进去的未提交改动，§7.8 的事实分不清复核者有没有再改它们，所以复核者有没有写只看指纹。

整批的结论：有一道门不过、有块是 `escalate`、或者有跨块的发现，是 `escalate`；否则有块是 `fix` 就是 `fix`；进了复核的块全都 `pass` 才是 `pass`。

复核者写的发现照 §7.8 标 `(untrusted)`、清洗后再输出，Phroura 不替任何 agent 的文字担保。协调者"直接采用"复核结论是协调者 skill 里的规则；Phroura 保证的是那几道门。

文本输出（复核的结果代替进了复核的各块单独的结果）：

```
auth-review  round 1  review fix  codex/audit gpt-6.1-sol xhigh  14m10s
  blocks:
    auth   pass      done, 3 files +120 -8, checks 2/2
    store  fix       done, 2 files +40 -3, checks 1/1
      store-1 internal/store/refresh.go:40 the token is written before the lock is taken (untrusted)
    api    excluded  question, reported separately
  cross: none
  integration: .phroura/worktrees/auth-review, 2 blocks applied, checks 3/3 pass
  gates: ok
  report: phroura show auth-review
still working: api
next: phroura send store <brief>
next: phroura send auth-review <brief> --reviews store
```

发现每块最多 10 条、跨块最多 10 条，每条最多 300 字节，多了写 `and N more`，全文用 `show <复核名>`。`--json` 的信封加可选的 `review`：`{"verdict", "blocks": [{"name", "round", "verdict", "reasons", "findings"}], "cross": [...], "integration": {"path", "applied", "error"}, "gates": [{"name", "ok", "detail"}]}`，`claim` 和 `facts` 不变。

### 7. 复验

- `phroura send <复核名> <简报> [--reviews a,b]`：同一个复核者的下一轮。`--reviews`（或简报头）点名要复验的块；不点名时取上一轮结论是 `fix`、`escalate`、`excluded` 的块，加上当前一轮比上次审的那一轮新的块。点名的块要等当前一轮结算，同第 3 条：先登记，由等待进程启动。
- 每次重建集成树，含进过复核的全部块的当前状态，合起来的 check 重新跑。复验的块在第 5 条那一段里给出最新的要求、事实，以及上次审的那一轮以来改动的路径（同 `send --changes`）；其余的块写 `unchanged since review round N`，指纹变了的自动算作复验。
- 修复环由协调者推动：把块内的发现原样 `send` 给对应的 worker，修完再 `send` 复核。Phroura 不把复核者的文字自动转给 worker：那是不可信的数据，自动转成另一个 agent 的指令就没有人判断了，还可能来回转个没完。几轮之后升级给用户，由协调者的 skill 定。

### 8. 显示

- serve 的委派轮次（`chat.rows` 和 `subagents.subscribe` 的 `delegations`）加可选字段：复核那一轮的 `reviews`（块名）和 `review`（整批和各块的结论），块那一轮的 `reviewedBy`。手机忽略未知字段（不变量 2）。
- 桌面的卡片和子代理面板把块和复核显示成一组、写出"实现 → 复核"的阶段，界面另按 DESIGN 设计，放第二期。

### 9. 不变的

- 不变量 4：复核的启动照常经过 `agent.spawn` 和 §5.3，不放宽、不预先批准。
- 不变量 3：prompt、登记、输出里的通道 A token 照 §7.8 替换。
- 核心不认 kind（ADR-0027 第 7 条）：全部规则只用结果目录、事件文件和 git。
- worker 的 STATUS 约定不变。

### 10. 协调者怎么用（skill 的规则，Phroura 不检查）

S40 的结果定下这几条，写进协调者的 skill：

- **复核简报写结论清单。** 逐条写"要证明或找出反例的结论"：要求、不变量、并发和失败路径上要成立的性质，像 `audit` 预设一直以来的简报那样。只写"审一审、侧重正确性"的通用正文，13 条已知缺陷单次只找到 4 条；同样的样本换成当时的结论清单，找到 10 条。
- **写明已判不改的。** 协调者或用户判为不改的发现（已知限制、不构成越权），在之后的复核简报里列出来并写一句理由。S40 里没列的被重复报出，列了的一条都没再报。
- **每批最多 2 块，起点相同；高风险的单独复核。** S40 没测出合批真正的代价（样本的快照不同，复核者会拿一棵树对照另一棵），先取保守的上限。Phroura 照第 1 条接受 1 到 8 块，以后实测过再放宽 skill。
- **修复环**：复核者几乎不判 `pass`（S40 里 14 次 0 次，修好的对照也一样，报的里面确实有成立的新问题），所以不能等到 `pass` 才停。用户 2026-11-28 定下：
  1. `fix` 时，协调者把块的发现原样 `send` 给对应的 worker。worker 修它认为该修的；认为不该改的，在 STATUS 行后面逐条写"不改 <发现编号>：一句理由"。
  2. "不改"是整体的决策，由**协调者**定，不交给复核者：同意的进上一条"已判不改"的清单，写上理由；不同意的再 `send` 回去修；理由是事实之争（"这个时序不会发生"）、协调者判断不了的，写成下一轮复核的一条结论让复核者证明或反驳，只写协调者自己的表述，不附 worker 的理由；超出协调者权限的（改要求、改范围、安全上的取舍）交给用户。复核者因此始终看不到 worker 的说法，第 5 条不给自述的原则不破。
  3. 修完由协调者 `send <复核> --reviews <块>` 复验，简报是原来的结论清单加上更新后的"已判不改"。
  4. 最多两轮修复：修过两轮之后的复核仍是 `fix` 或 `escalate`，交给用户，附上剩下的发现（每条一句），用户逐条定"修"或"不改"。
  5. `escalate` 先由协调者看：是自己的要求写得不清，就改要求重派；否则交给用户。

## 后果

- 协调者每批收到一份复核结果：每块一行加有限条发现，不再是 N 份 worker 结果加上自己读 diff、跑测试。skill 写清：复核简报的写法，什么时候合批，看到 `pass`、`fix`、`escalate` 各做什么，修复环什么时候交给用户，进度账本。
- 复核代替不了第 3 到 5 级。S40 里，当时针对性的审核漏掉、装到真机才发现的手机缺陷（派活消息跨 isolate 组），通用的复核两次都找到了；但单次复核只能找到已知缺陷的一部分（针对性简报也漏掉 13 条里的 3 条），用户要的真机验证照旧。
- 每批多一个复核者和一遍合起来的 check。check 全局串行（§7.8 的锁），整批的总时长变长。
- 复核只由父会话的等待进程推进，协调者重启后要 `await` 一次。
- helper 多了 git 写操作：建、删集成树，在里面应用补丁。块的工作树从不被改动（临时索引）。补丁和 check 跑的都是 worker 写的东西，同现在的 check 一样以用户身份运行。
- 被审的块要有自己的工作树。小任务也得开 worktree，或者不进复核。
- 要改的文档：protocol §7.8（`reviews` 键、`--review`、登记、启动、集成树、尾段、合成结论、输出、`--json`、`send --reviews`、名册、`close`），§6.12（结果目录和 `spawn/reviews/`），§6.13 和 `subagents.subscribe` 的新字段，附录 C；`docs/skills/delegate`；`delegate`、`send`、`show`、`close` 的 `--help`。第二期加 DESIGN 的卡片和面板。
- PROGRESS"委派的缺口"里有两条在协调者模式下会变成常态，第一期一起修：父会话的"没取走"标记随子会话自动关闭而丢失（要 serve 另列已关闭的委派）；`chat.rows` 的委派和子代理没有整体上限。

## 考虑过的其他方案

- **只改 skill，协调者写脚本串联**：见背景。
- **serve 代为启动复核**：协调者不在时也能推进，但多一条不经 CLI 的派活路径，§5.3 要重新论证；"有未读结果"已经能提醒协调者回来。
- **通用的复核简报**（只说"审这些块、侧重正确性"，由 Phroura 补上要求和事实）：协调者省事，但 S40 里单次召回只有 31%，针对性的结论清单是 77%。
- **复核者也看自述**：会锚定；"测试都过了"这类假话 Phroura 的事实已经能查出来。S40 先不给自述跑，结果不够好再考虑两步走：先独立审一遍，再对照自述找"说做了却没做"的。
- **worker 和复核者之间自动来回**：省协调者的回合，但把不可信的文字自动变成指令，还要防死循环。先不做，以后要做另写 ADR，带轮数上限。
- **每块一个复核者**：看不到跨块的问题，会话也更多。要这样用，每批只放一块就是。
- **只在各块自己的树里看，不建集成树**：复核者得在脑子里合，合起来的代码也没人测过。只作合不起来时的退路。
- **把块提交、合并进协调者的分支再审**：helper 在用户的分支上提交和合并，风险大，冲突还要人处理。集成树只在 Phroura 自己的临时树里应用补丁。
- **一个复核者贯穿整个项目**：上下文膨胀只是从协调者挪到了复核者身上。一批一个，复验沿用，通过就关。
- **Phroura 把复核结论标成可信**：所有 agent 的文字都是不可信数据，这条不破例；Phroura 能保证的是不靠模型的那几道门。

## 验证

- **S40**（2026-11-28 跑完，`spikes/40-review-chain/README.md`）：通用正文的单审 V1 不过（召回 4/13），补跑针对性的结论清单通过（10/13）；对照没有因无效发现误判（V2）；格式全部能解析（V4）；取改动和集成树成立（V5）；跨块的缺口一次就报出（V6）；复核者没有写过任何一棵树（V7）；合批的代价没测出来（V3，快照不同的样本互相污染）。复核者几乎不判 `pass`，所以有了第 10 条的修复环。
- **第 1 级**：简报（`reviews` 的规则和冲突）；登记和启动的状态机，作为文件的纯函数（剔出、`launched` 的抢占、待复核的块不算顺带）；合成结论的表和门；`REVIEW`、`FINDING` 行的解析（回复里伪造的行造不出 Phroura 的输出）；取改动和应用（临时仓库里的未跟踪、二进制、删除、改名、权限位、worker 提交过）；指纹（单字节、未跟踪、忽略的文件）；块的树前后不变。
- **第 3 级**：开发机上用真实的 Codex `impl` 派两块，`audit` 复核（针对性的简报），种一处问题，走到 `fix`，再走完一次修复环（`pass` 或交给用户）；再派一批合不起来的。
- 第 4、5 级随第二期。
