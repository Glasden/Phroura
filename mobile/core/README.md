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

## 作答与发送

`Link.chatPrompt(ChatPromptParams)`、`chatReady(ChatReadyParams)`、`chatSend(ChatSendParams)`、`chatInterrupt(ChatInterruptParams)`、`chatKeys(ChatKeysParams)` 经同一个请求通道调用，参数、结果和 `ChatScreen` / `ChatSpan` / `ChatForm` / `ChatFormOption` / `ChatColor` 都有 `fromJson` / `toJson`。手机用 `content: true` 读提示框，用户确认后把该屏的 `token` 和选项的 `keys` 交给 `chatKeys`；`changed` 要重新读屏、重新确认，不能自动重试。未知字段忽略。

`ChatReadyResult.ready`、`ChatSendResult.sent`、`ChatActionResult.sent` 保留原始标记，调用方用 `accepted` 判断成功：有 `reason`（包括未知值）就不算成功。`reason` 保留原字符串，能区分 `busy`、`changed`、`conversation` 等；JSON-RPC 错误继续抛 `RpcError(code, reason)`，不暴露服务器的错误正文。断线、离线和超时沿用现有请求的失败类型；动作不会随重连重发。发送的文字应留在 UI 草稿里直到确认成功，调用失败时按可能已经粘贴处理。Claude 的图片附件每个给默认请求超时再加 20 秒（大小写不敏感的图片扩展名），其余请求用 `LinkOptions.requestTimeout`。

## 不可信文本

`TextSafe.line` / `block` / `truncate` / `middlePath` / `code` / `pasted` / `reading` 对应 Go 的七个同名函数。`code`、`pasted` 返回 `TextSafeCode(text, hidden)`，`TextSafeHidden.start/end` 和 Go 一样是 **UTF-8 字节偏移**，不是 Dart 的 UTF-16 索引。长度限制按 rune（Unicode scalar value）计，保留 Go 的近似字符簇；不按 UTF-16 或完整 grapheme 切分。孤立代理码位替换为 U+FFFD。仅用于显示，不能代替参数校验，不接收 secret、口令、私钥或通道 A token。

两边测试都读 `internal/textsafe/testdata/vectors.json`，非法 UTF-8 用 `inputUtf8` 字节数组保留。组合字符的 Mn/Me 表从 Go 工具链的 Unicode 表生成，避免 Dart 引擎的 Unicode 版本差异。更新工具链时在仓库根运行 `go run internal/textsafe/gen_dart_unicode.go`，再在 core 运行 `dart format lib/src/textsafe_unicode.dart`，和 Go/Dart 的定向测试一起检查。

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

`test/fixtures/protocol_vectors.json` 冻结复制了 protocol §6.2、§6.5、§6.13–§6.15、§6.20–§6.21 的 JSONC 块；测试先确认文档仍逐字包含，再解析具体例子。单元测试覆盖半开、超长行、拆开的 UTF-8、重连游标、请求清理、状态转移及日志滚动。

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
