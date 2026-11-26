# ADR-0121 serve 的 git 读走受控配置视图

- 状态：已采纳
- 日期：2026-11-25

## 背景

ADR-0031 定了 serve 的 git 读不执行仓库配置的任何程序，自动发生的调用只走读。现在的做法是每次采集先枚举仓库配置里的过滤器（`config --get-regexp '^filter\.'`），再给后面每条命令加 `-c filter.<名字>.clean=` 之类清空它们，另外用参数关掉 fsmonitor、hook、pager、外部 diff、textconv（protocol §6.8、§6.12）。三个缺口：

1. **竞态**：枚举和运行之间，agent 往 `.git/config` 加一个新名字的过滤器、往 `info/attributes` 加 `* filter=…`，后面的 `status`、`diff` 就会运行它。S39 在 2.25、2.43、2.55 的九种仓库布局上都复现了。protocol §6.12 把它记成已知限制。
2. **覆盖不全**：枚举只在 `git.changes` 带 `split` 时和快照里做；不分组的旧比较、文件树、变更预览的 git 调用不中和过滤器。
3. **子模块**：`git.changes` 的 `status` 会进已初始化的子模块，子模块自己配置的过滤器不在中和范围里，开着自动显示变更时自动打开的 Git 标签就会走到。

`docs/PROGRESS.md` 一直记着"换成只读系统、全局、仓库三层白名单键的受控视图"。git 没有"不读仓库配置"的开关（`GIT_CONFIG_NOSYSTEM`、`GIT_CONFIG_GLOBAL` 只管另外两层），所以只能让 git 读到的仓库目录本身是受控的。

## 决定

### 1. 影子 git 目录

serve 的每次 git 读（一个请求、一张快照里的一棵树）先建一个影子 git 目录，之后这一次的所有 git 命令都带 `GIT_DIR=<影子>`、`GIT_WORK_TREE=<工作树根>`：

- common dir 的每个条目链进影子的 `common/`，除了 `config`、`config.worktree`、`HEAD`；`HEAD` 复制（git 不认指向绝对路径的符号链接 HEAD），`config` 按下一节生成。
- linked worktree 另建 `wt/`：它自己 git 目录的条目照样链过来，`HEAD` 复制，`commondir` 写影子 `common/` 的绝对路径。
- 对象库用 `GIT_OBJECT_DIRECTORY` 指向 common dir 里 `objects` 的真实路径：`objects/info/alternates` 里的相对路径按对象库的路径解析，经符号链接会解析错。
- 影子建在 `~/.phroura/run/gitview/view-<boot_id>-<PID 命名空间>-<serve 的进程号>-<随机名>/`，这一次读结束就删。前提是 agent 写不到 `~/.phroura`：能改那里的影子、或在检查之后换掉路径上的目录的 agent 不在威胁模型里（沙箱通常只放开项目目录和临时目录）。`~/.phroura`、`run`、`gitview` 都要是自己的真目录（不是符号链接），`gitview` 是 0700。影子里生成和复制的文件用独占创建写，已经存在（包括大小写不敏感的文件系统上同名的链接）就失败，不会经链接写回原仓库；跳过的条目名按不分大小写比较。serve 启动时清掉同一次开机（`/proc/sys/kernel/random/boot_id`，几台主机可能共享一个 HOME）、同一 PID 命名空间里建它的进程已经不在的影子，以及一天以前的条目（视图只活一次读，不会这么久）；几个 serve 可能同时在跑，比如桌面和手机各连一个，不能清掉别人正在用的。
- 视图只活在一个阶段里：写作业的进程启动之前关掉受理和预检用的视图，写完要读就新开；做安全决定的读（移除 worktree 前的未合入检查之类）用当场新开的视图，视图里的 `HEAD` 是建它那一刻的。
- git 由此读不到仓库里活的配置：建好之后仓库配置怎么改都不影响这一次读，竞态没有了。S39 在 2.25 到 2.55 的 main、linked、`extensions.worktreeConfig`、分割索引、稀疏检出、SHA-256、reftable、子模块、全局过滤器九种场景下和现在的输出逐字节一致，影子目录下没有任何程序运行。

### 2. 仓库层只留白名单

生成的 `config` 来自 `git config --local --includes --list -z`，开着 `extensions.worktreeConfig` 时再接 `--worktree` 那一层，按原顺序只留：

- 仓库格式：`core.repositoryformatversion`、`core.bare`，`extensions` 里的 `objectformat`、`refstorage`、`compatobjectformat`、`preciousobjects`、`noop`；
- 读工作区要用的：`core` 的 `ignorecase`、`precomposeunicode`、`protectntfs`、`protecthfs`、`filemode`、`symlinks`、`trustctime`、`checkstat`、`autocrlf`、`eol`、`safecrlf`、`checkroundtripencoding`、`excludesfile`、`attributesfile`、`sparsecheckout`、`sparsecheckoutcone`、`splitindex`、`sharedrepository`、`commitgraph`、`multipackindex`、`abbrev`，`index` 的 `sparse`、`skiphash`、`version`，`feature.manyfiles`；
- 改名检测：`status.renames`、`status.renamelimit`、`diff.renames`、`diff.renamelimit`；
- 跟踪关系：`remote.<名>.fetch`、`remote.<名>.url`（值换成固定的占位：URL 里可能有凭据，读不联网，只要远端存在）、`branch.<名>.remote`、`branch.<名>.merge`；
- 子模块：`submodule.<名>.path`、`.url`、`.active`、`.ignore`，`submodule.active`。

其余一律不进：过滤器、diff 和 merge 驱动、hook、fsmonitor、pager、颜色、别名、凭据、签名、URL 改写、include（`--includes` 已经展开）、`core.worktree`（`GIT_WORK_TREE` 给定）。`extensions` 里不认识的键、部分克隆（`extensions.partialclone` 或 `remote.<名>.promisor`，仓库层、worktree 层，以及建好视图后经视图看到的全局和系统层）照旧不运行 git，返回现在的错误；这些判断在丢弃名字异常的键之前做。白名单只会因为某个只读调用需要而加键，加之前确认这个键不让 git 执行程序、不联网、不写文件。

### 3. 全局和系统配置照常读

两层不随 agent 变：agent 能写 `~/.gitconfig` 时已经不受沙箱约束，不在威胁模型里。但它们里面可能有程序（`git lfs install` 在全局写 `filter.lfs.*`），所以照现在的办法清空过滤器：经影子目录枚举 `filter.*`（这时仓库层是生成的配置，没有过滤器，枚举到的只有这两层的），每个加 `-c`；名字里带 `=` 的照旧不能这样覆盖，按现在的规则处理。fsmonitor、hook、pager、外部 diff、textconv、签名的参数照旧。

### 4. 子模块

读工作区的命令（`status`、工作区和暂存区的 `diff`）一律带 `--ignore-submodules=dirty`：只比子模块检出的提交，不在子模块里起 git（`is_submodule_modified` 会在那里跑 `status`，用子模块自己的配置）。`git.worktrees` 已经这样做，`git.changes` 跟上；子模块里未提交的改动不再计入，和 `git.worktrees` 一致。

### 5. 报路径的命令在影子外跑

git 由 common dir 的位置推出主 worktree，`worktree list` 在影子里会把主 worktree 报成影子目录，`rev-parse --git-dir`、`--git-common-dir`、`--absolute-git-dir` 同样报影子的路径。这几条只读布局、不读工作区内容、不执行配置的程序，在影子外照现在的样子跑；建影子本身要的布局和配置快照也在影子外取。serve 里别的调用一律走影子。

### 6. 失败关闭

影子建不起来（目录不可写、读不了 git 目录、生成配置失败），这一次读不运行 git，按现有的错误返回，不退回不受控的运行。

### 7. 范围

serve 的所有 git 读：`git.changes`、`git.fileVersions`、`git.log`、`git.refs`、`git.worktrees`、`git.ignored`、`git.branch`、文件树和预览里的 git 调用、`agent.launch` 的事实（§6.12 的 `base.json`）。`git.version` 只问版本，不进仓库。不分组的旧比较因此同样不跑过滤器，stat 信息过期的过滤文件（被 touch 过的 LFS 文件）在旧比较里也显示成改动，和分组时一样。写（`git.run`）不变，按用户自己的环境执行（ADR-0031）。`phroura worktree`、`phroura delegate` 等 agent 在自己进程里调的 CLI 不经 serve，按 agent 自己的权限运行，在那里运行 agent 配置的程序越不过任何边界，保持现在的做法（它们的沙箱也未必能写 `~/.phroura/run`）；和 serve 共用的代码按调用方决定走不走视图。

## 后果

- protocol §6.8、§6.12 改写"不执行仓库配置的程序"一节，去掉竞态那条已知限制；`git.changes` 带不带 `split` 都不跑过滤器；`status` 不进子模块。
- 每次读多一次 readdir、十几个符号链接和一个小文件，相对 git 本身的开销可以忽略；轮询的 `git.worktrees` 每棵树一份。
- 仓库配置里改变输出的设置（`color.ui=always`、`status.showUntrackedFiles` 之类）也一起挡在外面，不再依赖每条命令都记得给参数（S39 其它发现 2、3）。
- 新增的只读调用不需要再各自想"会不会执行程序"，除了第 5 节那几条报路径的命令。
- 全局配置里按仓库位置或远端地址生效的条件 include（`includeIf "gitdir:…"`、`"hasconfig:remote.*.url:…"`）在视图里按影子目录和占位地址判断，通常不生效。常见用法（按目录换 `user.email`、签名密钥）和读无关；要是有人靠它给仓库配上游，面板读到的跟踪关系会和 shell 里不一样。接受这个限制。
- 分割索引的共享索引被读时，git 会刷新它的 mtime，这一下经符号链接落在原仓库上。git 平常的读也这样做，不是执行程序，不处理。

## 考虑过的其他方案

- **枚举两次，前后不一致就丢弃结果**：程序在第二次枚举之前已经运行了，只能发现，挡不住。
- **只设 `GIT_CONFIG_NOSYSTEM`、`GIT_CONFIG_GLOBAL`**：管不到仓库那一层，而 agent 能改的正是那一层；`GIT_CONFIG_GLOBAL` 也要 2.32。
- **`--attr-source` / `GIT_ATTR_SOURCE` 指向空树，让过滤器没有路径可用**：要 2.40 以上；`info/attributes` 仍然生效；textconv 之类的驱动还得另想办法。
- **把 `HOME` 也换成影子**：能把全局、系统层一起收进白名单，但默认位置的全局忽略文件（`~/.config/git/ignore`）、`safe.directory` 都要另外搬，换来的只是威胁模型之外的那两层。
- **helper 里用纯 Go 的 git 实现读**：ADR-0031 已经否掉（不认用户的配置和格式扩展、二进制大）。
