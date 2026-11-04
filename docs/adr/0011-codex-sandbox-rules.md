# ADR-0011 为 Codex 启用 Phroura 时一并写沙箱规则：`rules/phroura.rules` 放行已实现的 agent 命令

- 状态：已采纳（放行表的收录标准已被 ADR-0016 部分取代：还要求结果不会在沙箱外执行 agent 指定的内容，所以 `spawn`、`close`、`__spawn` 永不进表）
- 日期：2026-11-03

## 背景

- Codex 默认的 `workspace-write` 沙箱（`read-only` 也一样）用 seccomp 拦掉 `connect`，`phroura` 的命令连不上通道 A 的 socket（S3 实测，ADR-0003）。用户不配置的话，agent 每次用 `phroura` 都要批准沙箱外执行，否则命令以退出码 3 失败。
- 现在的办法只写在 protocol 附录 C 里：用户自己在 `~/.codex/rules/` 加一条 `prefix_rule`。S3 在真实的 Codex 会话里验证过：规则命中的命令在沙箱外执行、不再询问，Codex 把命令包成 `bash -lc` 也照样命中；有变量赋值、重定向、`$(...)`、通配符的命令不参与匹配；规则按命令名匹配，`phroura` 要在 PATH 里，绝对路径调用不命中。
- protocol §7.6 写明 setup "不修改沙箱配置"。
- `phroura secret run NAME -- <命令>` 会在沙箱外执行任意命令，不能放行。
- 首次设置的写入已经放进设置页：先展示精确的变更，可以一键撤销（ADR-0010）。整文件归 Phroura 的写法已有先例：pi 的 `extensions/phroura.ts`，第一行是标记。

用户 2026-11-03 选定：Codex 的"启用"一并写规则文件，不只在界面上给出规则让用户复制。

## 决定

- **新的目标**：Codex 的每个配置目录多一个文件目标 `rules/phroura.rules`，kind `rules`，和 hooks、notify 同属 `--no-hooks` 排除的一类（它们都是让 agent 能用上 `phroura` 的运行时配置，说明文件归 `--no-docs`）。报告里排在 Codex 的说明之后。
- **文件归 Phroura**，规则同 pi 扩展：第一行是标记 `# phroura:managed`（后面可以跟说明文字）。不存在就创建，`rules/` 不存在时在已有的配置目录里新建（报告列为 `mkdir`）；第一行是标记就整体替换为当前版本，相同则不写；存在但第一行不是标记（包括空文件）为 `conflict`，不覆盖。撤销时删掉第一行是标记的普通文件（Lstat，符号链接报 `keep`、reason `symlink`），`rules/` 是真目录且因此变空时 rmdir。
- **内容**：标记行、一行说明，加一条 `prefix_rule`，只放行当前已实现、只经 socket 和终端对话的 agent 子命令：`ping`、`preview`、`wait`、`cancel`、`status`。helper 里放行的子命令列成一张表，测试把它和命令表绑在一起：放行的命令必须已经实现；`secret`、`serve`、`setup`、`hook` 永不放行。以后实现一个可以放行的命令就加进表里；文件内容随之改变，已经启用过的配置目录检查时报"需要更新"。
- **界面**：Codex 标签的说明加上"沙箱规则"；规则文件和说明文件一样整文件折叠成一行，点"查看"展开。冲突时写"rules/phroura.rules 已有不是 Phroura 写的文件"。
- Claude Code 的沙箱默认不开，不写它的 `sandbox.excludedCommands`，仍只在附录 C 里说明。要写的话另写 ADR。

## 后果

- protocol §7.6 "不修改沙箱配置"改为"沙箱配置只写 Codex 的规则文件"。已经为 Codex 启用过的配置目录，下次检查多出 `rules` 目标（`missing`），agent 页显示"需要更新"。
- 放行的命令在沙箱外执行。这几个子命令只读 token、连 socket、往 stdout 写结果，影响本机的动作仍走终端的权限分级（不变量 4），所以放行不扩大 agent 对本机的权限。
- 规则认的是命令名，命中的是 PATH 里第一个叫 `phroura` 的程序。PATH 里有沙箱内可写的目录时（相对路径的条目、工作区里的 `bin`），agent 可以在那里放一个同名程序，借规则跑到沙箱外。这对任何 `prefix_rule` 都成立，不是这条规则特有的；变更框里能看到这条规则，用户点"启用"才写。
- 规则放行的命令列表要随 helper 的命令一起维护，由测试守着。

## 考虑过的其他方案

- **只在 Codex 标签里显示规则和复制按钮**：不写文件，但每个用户都要自己找到 `~/.codex/rules/`、自己维护命令列表，实现了新命令也不会跟着更新。
- **写进用户的 `default.rules`**：要在用户的文件里插入、撤销时识别自己的条目；单独的文件整删整写，简单得多。
- **打开沙箱网络**（`network.enabled`）：沙箱里就能连 socket，但整个沙箱随之能联网，代价太大。
- **规则里写 helper 的绝对路径**：绝对路径调用才命中，而 skill 和 `AGENTS.md` 教 agent 写 `phroura`；`~` 开头的写法会被当成展开、不参与匹配。没实测，不采用。
