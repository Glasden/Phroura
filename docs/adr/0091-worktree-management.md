# ADR-0091：统一 Worktree 管理、可视化、CLI 与 AI 指引

状态：已采纳（2026-11-21）

## 背景

目前 Phroura 对 Git worktree 只有只读感知能力（`git.worktrees`、右栏 Git 标签按会话工作目录跟随以及选择 worktree 切换），缺少创建、清理和整体可视化：

1. **创建与清理分散且不跨 harness**：并行开发或委派任务需要 worktree 时，依赖用户手敲命令或各家 harness 的私有机制（如 Claude Code 的 `.claude/worktrees/`），Codex、pi、agy、OpenCode 各自没有通用方案；通过 `phroura delegate` 跨 harness 派活时也无法统一声明并制备隔离工作树。
2. **左栏归属断层与不可见**：左栏项目只按字面路径前缀归入会话与历史对话（ADR-0032）。建在项目文件夹外的 worktree 会话和历史会掉进默认折叠的"其他会话"；同时项目里展开不出目前有哪些 worktree、哪些还没开会话、是否已经合入默认分支、有没有活跃会话占用。
3. **ADR-0031 阶段 3 的前置待决事项**：[ADR-0031](0031-git-panel.md) 已将 `worktree.add`、`worktree.remove` 列入阶段 3，并在阶段 3 前置里要求定下"worktree 里开的会话在左栏归到哪个分组，新 worktree 默认建在哪里"（[PROGRESS.md](file:///workspace/phroura/docs/PROGRESS.md)）。

## 决定

### 1. 受控存放位置与自动排除

- **位置**：所有由 Phroura 托管创建的新 worktree（无论来自桌面端还是 CLI）一律经 `--git-common-dir` 定位仓库主工作树，建在 `<主工作树>/.phroura/worktrees/<name>`，即使在某个子 worktree 里发起也不套娃；默认分支名为 `wt/<name>`（支持显式指定 `--branch`、`--base` 或 `--detach`）。
- **自动写 `.git/info/exclude`**：每次创建托管 worktree 前，幂等地确保 `<git-common-dir>/info/exclude` 包含独立一行 `/.phroura/`（仅当 `info/exclude` 不存在或为普通文件时追加，不跟随符号链接）。绝不修改仓库受版本控制的 `.gitignore`。
- **`fs.watch` 默认忽略**：`fs.watch` 的默认忽略列表加入 `.phroura`，避免主工作树的递归监听将托管 worktree 内的文件变更一并计入或耗尽 inotify 名额。
- **纯工作树行为**：第一版保持纯 `git worktree` 行为，不自动复制 `.env*` 等未跟踪本地文件。

### 2. 安全与执行边界

- **`phroura worktree` CLI 本地直调 git**：在服务器 CLI 进程内以调用方自己的身份和沙箱上下文直接运行 git 与本地 tmux 查询，**不走通道 A、不经 `serve` 代写**，也不进 Codex `rules/phroura.rules` 自动放行表（守不变量 4 与 ADR-0031 沙箱边界）。
- **桌面端写操作走通道 B `git.run`**：`git.run` 实现 `worktree.add` 与 `worktree.remove`，仅由用户在桌面端的点击与确认发起，按用户的登录环境与仓库设置执行，遵循同一仓库单作业互斥；底层路径校验、命名规则与排除逻辑和 CLI 共用同一份 helper 实现。
- **`git.worktrees` 补齐默认分支合入状态**：在现有 `upstream`/`ahead`/`behind` 基础上，补充相对仓库默认分支（复用 `git.refs` 的默认分支判定）的 `base`、`baseAhead`、`baseBehind`，使未设上游的本地临时 worktree 也能看清是否已合入主干。

### 3. `phroura worktree` CLI、`delegate` 语法糖与 AI 指引

- **CLI 子命令**：提供 `phroura worktree create <name> [--base REV] [--branch B] [--detach] [--reuse] [--json]`、`list [--json]`（额外标出各 worktree 当前占用的 Phroura 会话与默认分支合入状态）、`remove <name|path> [--force] [--delete-branch] [--json]`（默认拦截未提交改动、未合入且未推送的提交以及活跃会话占用，拒绝移除主工作树）、`path <name> [--json]`。
- **`phroura delegate` 简报语法糖**：简报头新增 `worktree: <name|auto>` 与 CLI `--worktree` 参数（与 `cwd` 互斥）。派发前在连接到终端且 presets 校验通过后自动制备或复用 `<主工作树>/.phroura/worktrees/<name>` 作为子 agent 的 `cwd`（`auto` 取委派的 `name`，并支持批内不同 brief 各用独立目录）；`send` 禁止改 `worktree:`。若审批卡片被拒绝、过期或禁用（非 `pending`），自动清理本次新建的空 worktree。
- **AI 指引**：
  - 常驻文档（`phroura setup` 写入的 `SKILL.md` 与 `AGENTS.md`）增加简洁指引：需要隔离、并行或实验性修改仓库时使用 `phroura worktree`（细节见 `phroura worktree --help`），优先于各家 harness 私有目录或 `/tmp`，并明确提示 `.phroura` 已自动写入 `.git/info/exclude`，**不要**将其写入 `.gitignore`；不改变"单任务默认原地修改"的原则（ADR-0027）。
  - 委派参考技能（`docs/skills/delegate/SKILL.md`）更新示例为 `worktree: auth` 并说明 `worktree:` 与 `cwd:` 的使用。

### 4. 桌面端左栏与 Git 面板可视化管理

- **左栏项目归属与零噪音展示**：
  - **归属兜底**：除原有字面路径前缀外，利用项目已知的 `git.worktrees` 列表（同 `git common dir`）将仓库所有 worktree（包括用户手动建在项目目录外的）下的会话与历史对话归入该项目，不再掉入"其他会话"。
  - **项目内 worktree 可视化**：项目只有主工作树（或非 git 仓库）时，左栏结构与现在完全一致；只要存在 linked worktree，就在展开的项目下按 worktree 分节展示（包括尚无会话的空闲 worktree），每节显示分支/短哈希、改动与合入状态，并提供在该 worktree 内新建会话、浏览文件、打开 Git 标签及安全移除的快捷操作，下面列出该 worktree 的会话行。
- **新建会话与 Git 面板联动**：
  - 项目新建会话弹出层在所选项目支持 worktree 时，支持直接选择已有 worktree 或触发新建 worktree 并在其中启动选定的 agent / shell。
  - Git 面板头部 worktree 弹层扩展为管理面板：顶部提供"+ 新建工作树…"，行内显示分支、改动数、相对默认分支合入状态与当前占用会话数，并提供"在此新建会话"与"移除工作树…"。
  - **危险动作确认与配色约束**：有未提交改动、未合入提交或仍有会话占用的 worktree 删除时，确认框逐项说明风险并以"强制移除"危险按钮二次确认，默认焦点落在"取消"；worktree 状态不使用窑红（仅等待用户处理的请求使用窑红，守不变量 9 与 DESIGN §5）。

## 后果

- 回答了 ADR-0031 阶段 3 关于会话归属和默认存放位置的前置问题；本 ADR 先落地阶段 3 中的 worktree 管理与可视化部分，其余分支切换与分支增删仍按 ADR-0031 推进。
- `phroura` CLI 与桌面端共用 `<主工作树>/.phroura/worktrees/<name>` 命名约定与 `/.phroura/` 排除规则，无论用户在界面点开还是 agent 经命令行建树，双方立即可见、可审计、可安全清理。
- `fs.watch` 默认忽略 `.phroura` 后，不传递自定义 `ignore` 的仓库监听不会把子 worktree 的编辑传回主 worktree 的刷新触发器（用户主动传入自定义 `ignore` 时照旧覆盖默认值）。
- 协议变更均为向后兼容的新增字段、新 `git.run` 操作与新 CLI 子命令，不提升协议版本号（不变量 2）。

## 考虑过的其他方案

- **将托管 worktree 放在用户家目录（`~/.phroura/worktrees/<repo>-<hash>/<name>`）**：主工作树目录更整洁，但落在工作区外部，在严格的工作区沙箱下 agent 写代码和跑测试每次都要申请沙箱外权限，且无法天然命中项目路径前缀；改用 `<主工作树>/.phroura/worktrees/<name>` 并自动写入 `.git/info/exclude` 兼顾沙箱友好与仓库干净。
- **左栏仅保持扁平会话列表、行内贴标签**：可以少一层小节行，但尚无会话的空闲 worktree（刚建好或会话已关）看不见也删不掉，仍要去右栏找；采用"单树保持原样、多树才展开"既保留单树零噪音，也让并行 worktree 一目了然。
- **在 `agent.spawn` 里让 `serve` 替 `delegate` 建 worktree**：会把仓库写操作和可能的 git hook 拉进通道 A（沙箱外执行），违反不变量 4 与 ADR-0031；保持由调用方 CLI 本地创建，既守住沙箱边界，也能在审批拒绝时由 CLI 自己干净回滚。
- **自动复制 `.env*` 等未跟踪文件**：涉及各项目构建工具和密钥文件边界，放在第一版之后再按需单独设计。
