# phroura_core

手机端的连接核心，从 spike S23 移植（`spikes/23-mobile-flutter/core`）。

只依赖 `dart:`、dartssh2 4.1.x；没有 Flutter 依赖。`lib/phroura_core.dart` 是公开入口，Flutter 工程用 `path: ../core` 引用。hello 里的 `terminal` 默认是 `mobile`，可经 `LinkOptions.terminal` 换。适合在独立 isolate 中持有 `Link`，通过模型的 `toJson` / `fromJson` 与 UI 通信。时间属性为 `DateTime`，序列化为 UTC RFC 3339；未知 ChatRow kind/字段保留在 `raw`。

```dart
final link = Link(target: target, log: FileEventSink(logPath));
final statuses = link.statuses.listen((s) { /* s.toJson() */ });
final snapshots = link.snapshots.listen((s) { /* s.toJson() */ });
unawaited(link.start());
// start() 的 Future 到 stop() 或永久失败才完成；用 statuses 判断在线。
final feed = link.openChat(agent: 'claude', path: transcriptPath);
final updates = feed.updates.listen((u) { /* u.toJson() */ }, onError: (e) {});
// 断线时 snapshot 保留，开着的 feed 自动用 after/file 续订。
await feed.close();
await link.stop(); // 可再次 start；保留开着的 feed。
await link.dispose(); // 最后关闭全部流；之后不能重启。
```

`agentEvents` 的 `kind` 是 `AgentEventKind.needsYou` / `turnEnded`；事件有 `sessionName`、`paneId`、`agent`（agent kind）、`path`、`at`、`whileOffline`。只对连续可见的同一 tmux socket、同一窗格和同一 agent pid 比较。第一次快照只建基线；断线后第一张快照与上次对照。整个回合在两次采样之间完成而前后状态相同的情况无法推断。

`ChatFeed.updates` 每条原样发送，不预先合并；可选的 `ChatState.apply` 处理 reset、行身份 `(offset,index)` 去重、元数据和模型字段合并、压缩点清除 context。工具调用和结果各保留为行，由界面按 toolId 关联。`agents`、`delegations` 为完整替换，`model`、`context` 为字段合并，`meta` 为整体替换。订阅错误经 updates 的 error 事件传递；读取历史的错误经 Future 传递。

## 回合摘要

`Link.turns` 是按窗格 ID 索引的 `Map<String, PaneTurns>`；`turnsChanges` 每次发出整份不可变的 Map 副本。连接在 `tmux.subscribe` 之后、恢复 Chat 之前调用 `turns.subscribe`，默认 `steps: false`；`turns.changed` 按窗格替换，先删除 `gone` 再写入 `panes`，因此同一事件可以替换换了记录的窗格。断线期间保留上一份，重连成功后用订阅结果整份替换。流是广播流，界面重新连接服务时先读取 `turns`。

前台服务用 `link.setTurnSteps(true)` 切到带步数和当前工具的档位，回到后台用 `false`；在线时重新订阅并整份替换，离线时记住档位、下次连上生效。旧 helper 回 `method_not_found`（-32601）或 `unsupported` 时摘要为空，本次连接不再尝试，重连时重新探测；其他订阅错误也不影响连接，只记不带正文的日志事件。`turnsChanges` 随 `dispose()` 关闭。

`PaneTurns.path` 要和快照中该窗格的 `agent.transcriptPath` 相同才可展示，避免切换对话时短暂显示旧摘要。`turns` 旧的在前、最多五个；`TurnSummary.end` 为 null 表示尚未结束，未知结束值映射成 `TurnEnding.other` 并在 `raw` 保留原值。`PaneTurns`、`TurnSummary`、`TurnStep` 和 `TurnsUpdate` 可经 `toJson` / `fromJson` 在服务与界面 isolate 之间传递。摘要文字是不可信文本，展示前清洗；摘要文字、路径、会话名均不进日志。

项目候选记录用 `await link.sessionsList(SessionsListParams(...))`，返回 `List<SessionRecord>`，可带 `agents`、`since`、`limit`、`roots`。图片用 `await link.chatImage(ChatImageParams(subscriptionId: feed.subscriptionId, offset: row.offset, toolId: row.toolId))`，用户行省略 `toolId`，多图用 `image` 选择；结果为完整的 `ChatImage(mediaType, bytes)`。从 0 起按返回块的字节长度继续读取，最大 20 MiB；类型或大小变化、损坏的块、`not_found`、`unsupported`、`too_large` 返回 null，离线或读取中断抛 `LinkFailure`，其他服务器错误抛 `RpcError`，请求超时抛 `TimeoutException`。一次读取固定在同一条连接上，不随重连重发；图片不记日志、不落盘。

`ChatRow` 可直接读 `durationMs`、`ref`、`task`、`patch`、`command`、`nested`、`script`、`bytes`。`task` 是 `ChatTask`，含可选的 `status`、`result`、`tokens`、`toolUses`、`durationMs` 和默认 false 的 `resultTruncated`；三种行标记也默认 false，其余新增字段默认 null。行与任务的 `raw` 保留未知字段，`toJson` 往返时继续传递。

## 作答与发送

`Link.chatPrompt(ChatPromptParams)`、`chatReady(ChatReadyParams)`、`chatSend(ChatSendParams)`、`chatInterrupt(ChatInterruptParams)`、`chatKeys(ChatKeysParams)` 经同一个请求通道调用，参数、结果和 `ChatScreen` / `ChatSpan` / `ChatForm` / `ChatFormOption` / `ChatColor` 都有 `fromJson` / `toJson`。手机用 `content: true` 读提示框，用户确认后把该屏的 `token` 和选项的 `keys` 交给 `chatKeys`；`changed` 要重新读屏、重新确认，不能自动重试。未知字段忽略。

`ChatReadyResult.ready`、`ChatSendResult.sent`、`ChatActionResult.sent` 保留原始标记，调用方用 `accepted` 判断成功：有 `reason`（包括未知值）就不算成功。`reason` 保留原字符串，能区分 `busy`、`changed`、`conversation` 等；JSON-RPC 错误继续抛 `RpcError(code, reason)`，不暴露服务器的错误正文。断线、离线和超时沿用现有请求的失败类型；动作不会随重连重发。发送的文字应留在 UI 草稿里直到确认成功，调用失败时按可能已经粘贴处理。Claude 的图片附件每个给默认请求超时再加 20 秒（大小写不敏感的图片扩展名），其余请求用 `LinkOptions.requestTimeout`。

## Chat 快捷终端

- `Link.shellRun(ShellRunParams(session: ..., agent: ..., command: ...))` 返回 `ShellRunResult`。用 `accepted` 判断是否接下作业，成功时 `job` 和 `cwd` 有值。没有 agent 时 `reason` 是 `noAgent`。
- `Link.shellCancel(ShellJobParams(job: ...))` 返回 `Future<void>`。是否结束、怎样结束都由事件决定。
- `Link.shellComplete(ShellCompleteParams(session: ..., agent: ..., text: ..., limit: ...))` 返回 `ShellCompleteResult`，含 `cwd`、`env`、`history`（`ShellHistoryItem`）、`commands` 和可选的 `reason`。用 `accepted` 判断成功。
- `Link.shellForward(ShellJobParams(job: ...))` 返回 `ShellForwardResult`。`text` 是可原样填进草稿的 Markdown，`file` 是服务端保存输出时的绝对路径。
- `Link.chatFiles(ChatFilesParams(session: ..., agent: ..., query: ..., limit: ...))` 返回 `ChatFilesResult`，含 `root`、`files`（`ChatFileCandidate`）、`complete` 和可选的 `reason`。`accepted` 为 true 时，`complete: false` 表示只列了部分候选。`query` 不带 `@`。

补全的 `limit` 可省略，由 serve 取默认值。`ShellHistoryItem.match` 和 `ChatFileCandidate.match` 保存从 0 起的 Unicode 码点位置，`matchUtf16` 返回原始字符串的 UTF-16 半开区间 `(start, end)`，可直接用于 Dart 的 `substring`。上述请求、结果和 `ShellJobEvent` 支持 `fromJson` / `toJson`，未知字段忽略。

先订阅广播流 `Link.shellJobs` 再发运行请求，暂存早到的 `ShellJobEvent`，拿到作业号之后按到达顺序交给 `ShellJobState(job).apply(event)`。累积状态提供 `head`、`tail`、`omittedBytes`、`state`、`isFinished` 和结束元数据。展示时分别经 `TextSafe.reading` 清洗头和尾。作业号只在当前连接里有效，重连可能用回同一号码。断线时服务层应结束旧作业的跟踪，旧号码不能再用来停止或转述。流在 `dispose()` 时关闭。

`noAgent` 是 `shell.run`、`shell.complete` 和 `chat.files` 的结果。服务器的 JSON-RPC 错误经 `RpcError.code` / `reason` 区分，包括 `busy`、`not_found`、`unsupported`、`invalid_params` 和旧 helper 的 `method_not_found`。连接失败抛 `LinkFailure`，请求超时抛 `TimeoutException`。五个方法均沿用 `requestTimeout`，重连时不重发，命令、输出和候选不进日志。

## 会话生命周期

`await link.launchGet()` 返回 `LaunchGetResult(agents, order, at)`；每个 `LaunchAgent` 包含 `kind`、`command`、可空的恢复命令 `resume`、`roots` 和来源 `source`（`terminal` / `default`，未知值保留）。`at` 为可空的 `DateTime`。按 `order` 展示，把各项 `roots` 按 `kind` 组成 Map 传给 `sessionsList`，不在 Dart 中复制默认命令。命令、路径按不可信文本显示。

`await link.launchStart(LaunchStartParams(agent: kind, cwd: projectPath, resume: conversationId, cols: 120, rows: 36))` 返回 `LaunchStartResult.name`。新建时省略 `resume`，恢复时给对话 ID；尺寸可选，手机按 ADR-0068 传 120×36。返回只表示会话已经建好，agent 是否起来由快照判断。

`await link.tmuxKillSession(TmuxKillSessionParams(name: session.name, id: session.id, created: session.created!))` 返回 `Future<void>`，参数强制带快照身份。缺少 `created` 的快照不可用于关闭，空 `id` 在发请求前抛 `ArgumentError`；`not_found` 表示会话已消失或身份变化。所有新模型都有 `fromJson` / `toJson`，未知字段忽略。三个调用沿用 `requestTimeout`、离线或断线的 `LinkFailure` 和服务器的 `RpcError`（含旧 helper 的 `method_not_found`），超时抛 `TimeoutException`；不会在重连后自动重发，不把参数或结果写进日志。

## 不可信文本

`TextSafe.line` / `block` / `truncate` / `middlePath` / `code` / `pasted` / `reading` 对应 Go 的七个同名函数。`code`、`pasted` 返回 `TextSafeCode(text, hidden)`，`TextSafeHidden.start/end` 和 Go 一样是 **UTF-8 字节偏移**，不是 Dart 的 UTF-16 索引。长度限制按 rune（Unicode scalar value）计，保留 Go 的近似字符簇；不按 UTF-16 或完整 grapheme 切分。孤立代理码位替换为 U+FFFD。仅用于显示，不能代替参数校验，不接收 secret、口令、私钥或通道 A token。

两边测试都读 `internal/textsafe/testdata/vectors.json`，非法 UTF-8 用 `inputUtf8` 字节数组保留。组合字符的 Mn/Me 表从 Go 工具链的 Unicode 表生成，避免 Dart 引擎的 Unicode 版本差异。更新工具链时在仓库根运行 `go run internal/textsafe/gen_dart_unicode.go`，再在 core 运行 `dart format lib/src/textsafe_unicode.dart`，和 Go/Dart 的定向测试一起检查。

`probeHostKeyInfo(host, port)` 在认证前拒绝握手，返回 `HostKeyInfo(fingerprint, algorithm)`，算法使用 SSH 的名字（如 `ssh-ed25519`）；原 `probeHostKey` 保留，只返回同一探测的指纹。协议协商失败时 `LinkStatus.helperProtocol` 保存 helper 的实际协议号，随 `toJson/fromJson` 传递；不存在 helper 或没有可读版本时为 null。`RpcError.data` 保留结构化错误数据，`toString` 仍只含错误码；不要把 data 或服务器错误正文写入日志、通知标题和诊断输出。

## 心跳与重连

关闭 dartssh2 自带 keepalive。在唯一的 exec 通道发固定的未知 RPC `mobile.heartbeat`，期待 `-32601`（method_not_found）响应：这证明 SSH、exec、NDJSON 和 serve 的整个往返都通。没有给 helper 增加方法；通道 B 目前缺少正式的无副作用 ping。重复 hello 会触发维护，重复 tmux.subscribe 会重置轮询，因此没有选这两种方式。

每次探测有自己的 `heartbeatTimeout`，不会因 dartssh2 的 ping Future 卡住而静默停止。心跳、订阅与 Chat 历史都用递增整数 id；普通请求默认 15 秒超时（新增 `LinkOptions.requestTimeout` 可调）。网络失败按 1、2、4…60 秒重试，可 `poke()` 提前唤醒；在线时 poke 立即探测，已经有探测时不重叠。

认证拒绝、主机指纹不符、protocol mismatch、exec 127 均永久失败。私钥无法解析也是永久失败。用 `SSHIdentity.custom` 的 signer 回调记下首次密钥提交：提交后的认证中断无法确定服务器是否记了失败，因此也永久失败 `authentication interrupted`，避免重复提交密钥。提交前的握手/网络中断仍可重试。用户处理后用 `retryNow()`。

## 验证

```sh
dart pub get
dart analyze
dart test
```

`test/fixtures/protocol_vectors.json` 冻结复制了 protocol 的 JSONC 块，包括 §6.40 的文件候选和 §6.41 的快捷终端。测试先确认文档仍逐字包含，再解析具体例子。单元测试覆盖半开、超长行、拆开的 UTF-8、重连游标、请求清理、状态转移及日志滚动。

SSH 集成需当前用户的 localhost sshd、tmux、Go 和测试密钥。以下夹具只建临时 helper、HOME、Claude 记录目录和 `-S <临时目录>/tmux.socket` 私有 tmux server；不用默认 server、不覆盖已安装 helper。自建进程只通过保存的 Process 对象结束；tmux 只对自有 socket 执行 kill-server。记录目录只需匹配 `<临时配置>/projects/<项目>/<记录>.jsonl`，无需碰真实 agent 配置。

```sh
PHROURA_IT_SSH=1 dart test test/integration
# 默认 ~/.ssh/phroura_test_ed25519；可用 PHROURA_IT_KEY 替换。
```

默认的 dart test 跳过集成测试（tag integration），要显式 PHROURA_IT_SSH=1。断线注入用 `test/integration/harness.dart` 的 `FaultConnector`。

不使用凭据的真实 helper 进程测试可独立运行：

```sh
PHROURA_IT_SERVE=1 dart test test/integration/serve_process_test.dart
```

它编当前仓库的 helper，验证 hello、真实心跳、私有 tmux 变更、Chat 追加和进程中断后续订。它不替代 SSH 认证、exec 和长时间网络验证。

## 日志

`FileEventSink.add` 串行异步写入并轮转到 `.1`；写失败不抛，`dropped` 可检测丢失。为防离线文件系统拖垮 isolate，队列超过 4096 条会丢弃新条目并计数。事件 root 的 `kind` 留给日志标识，agent.event 的状态转移名放在 `eventKind`；不含会话名、路径或 Chat 内容。

长时间的真实网络（Wi-Fi、蜂窝、锁屏）在 S23 的 K1 里验证过，结论见 `spikes/23-mobile-flutter/README.md`。
