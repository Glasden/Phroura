# 手机端

Android 上的 Phroura：手机自己经 SSH 连服务器，看会话、读 Chat、回答等你处理的问题（ADR-0047、0049、0050）。界面规范在 `docs/DESIGN-mobile.md`，写界面之前先读它和 `docs/DESIGN.md`。

| 目录 | 内容 |
|---|---|
| `core/` | 纯 Dart 包 `phroura_core`，不依赖 Flutter：SSH 拨号（dartssh2）、exec `phroura serve --stdio`、JSON-RPC、心跳、退避重连、订阅的续订、从快照算出"等你处理"和"一轮结束"。接口见 `core/README.md` |
| `app/` | Flutter 应用 `phroura` |

工具链：Flutter 3.50（Dart 3.14）。Material 组件来自 `material_ui` 包，不是 `package:flutter/material.dart`。

## 命令

在各自的目录里跑。

| 命令 | 用途 |
|---|---|
| `core$ dart test` | 单元和协议测试（第 1 级） |
| `core$ PHROURA_IT_SERVE=1 dart test test/integration/serve_process_test.dart` | 起真实的 helper 进程（私有 tmux socket），要 Go |
| `core$ PHROURA_IT_SSH=1 dart test test/integration` | 再加上连本机 sshd（第 3 级），密钥同 `spikes/01-mainlink/README.md`，`PHROURA_IT_KEY` 可换 |
| `app$ flutter test` | widget 测试，截图写到 `build/shots`（`PHROURA_SHOTS` 可换），玻璃画成不透明的那一档 |
| `app$ flutter test --enable-impeller` | 同上，再画真的玻璃（`shaders/bevel.frag`）；改了外观两种都看 |
| `app$ flutter run` | 连真实的服务器（首次运行先填服务器、核对指纹，把手机的公钥加进服务器的 `authorized_keys`） |
| `app$ flutter run --dart-define=PHROURA_DEMO=<场景>` | 不连服务器，用假数据跑，场景见 `lib/state/fake/scenario.dart` |
| `app$ flutter build apk --release --target-platform android-arm64` | 构建 APK，偏离模板的地方见 `spikes/23-mobile-flutter/README.md` 的"构建" |

格式：`dart format`，行宽 120 写在各自的 `analysis_options.yaml` 里。提交前 `flutter analyze`（core 是 `dart analyze`）要干净。

## 和桌面共用的东西

不手改，改了源就重新生成，测试会查是否最新：

| 生成物 | 源 | 怎么生成 |
|---|---|---|
| `app/lib/theme/palette.g.dart` | `internal/ui/theme` 的颜色 | 仓库根目录 `PHROURA_MOBILE_PALETTE=1 go test ./internal/ui/theme -run TestMobilePalette` |
| `app/lib/ui/icons.g.dart` | `internal/ui/icons`（`names.txt`、`brands.txt`） | 先 `python3 scripts/icons/build.py`，再 `app$ dart run tool/gen_icons.dart` |
| `app/assets/fonts/` | `internal/ui/fonts` | 照原样复制 |
| `app/lib/l10n/app_localizations*.dart` | `app/lib/l10n/*.arb` | `flutter pub get`、`test`、`run` 时自动生成，不进仓库 |

## app 的结构

- `lib/theme/`：颜色、字体、尺寸（`Tokens`、`Floating`、`Space`）和玻璃的材质（`GlassStyle`）。**颜色只从这里取**，别处不写颜色字面量（`test/sync_test.dart`，桌面不变量 9 的同一条）。
- `lib/glass/`：玻璃。`Glass`、`GlassLens`、`GlassTabs`、`Pressable`；页面的根用 `GlassPage`，玻璃只有共享背景这一种画法（ADR-0051）。设置里关掉玻璃时同一套组件画成不透明的。
- `lib/ui/`：图标（`PhIconView`）和小组件。
- `lib/state/`：页面读的接口（`ValueListenable`），一个领域一个文件；`PhoneStore` 把它们放在一起，页面用 `StoreScope.of(context)` 取。`fake/` 是假实现和场景，测试和 `PHROURA_DEMO` 用。
- `lib/service/`：真实现（ADR-0053、0058）。`task.dart` 跑在前台服务的 isolate 里，只做要插件的事：读配置和私钥、发通知、记连接历史（`keep_alive.dart`），并 spawn 出连接 isolate（`link_isolate.dart`）。连接 isolate 里是 `link_host.dart`：持有 `Link`，决定通知什么时候发、写什么（`notices.dart`），不调插件。界面这一侧的 `ServiceBackend` 经 `bridge.dart` 的消息和它说话，实现 `Backend`：界面发出的经服务 isolate 转给连接 isolate，连接 isolate 发出的直接到界面。`live_sessions.dart`、`live_chats.dart`、`live_prompts.dart` 只经 `Backend` 把快照和回合摘要换算成页面的接口；`live_connection.dart`、`live_device.dart` 是连接和手机本身。`live.dart` 的 `startLive()` 起服务，`live_root.dart` 组装 `PhoneStore`。测试里 `Backend` 用 `test/support/fake_backend.dart` 或同一 isolate 的 `LocalBackend`；`LinkHost` 和连接 isolate 的测试在 `test/service_link_host_test.dart`。
- `android/`：前台服务的插件（`PhoneServicePlugin.kt`）、手机开关的读取和系统页入口（`DevicePlugin.kt`）、息屏记录（`ScreenHistory.kt`）。只能在真机上验证。
- **界面线程**：Android 上 Flutter 的界面线程就是进程的主线程，前台服务那个引擎的 isolate 也跑在这条线程上（`DisableMergedPlatformUIThread` 已被引擎禁用，写进 manifest 启动就崩）。放在那个 isolate 里的事都占界面的帧时间，所以 `Link`（SSH 解密、JSON 解析、建模型）在它 spawn 出来的连接 isolate 里（ADR-0058），服务 isolate 只收几种小消息；往 `task.dart` 里加东西之前先想它在主线程上。界面这一侧收消息（反序列化、`fromJson`）仍在主线程：传得多，界面就卡多久，页面不要一次要一批大的东西。另外 `core` 指定 ChaCha20-Poly1305（dartssh2 默认协商到的 AES-GCM 是纯 Dart 实现，不到 1 MiB/s，守护在 `core/test/integration/sshx_test.dart`），RPC 的行从字节直接解析成 JSON。
- `lib/shell/`：外壳。顶上的服务器胶囊和搜索、底下的导航、页签切换；浮层占的空间经 `FloatingInsets` 告诉页面。
- `lib/pages/`：一页一个文件或目录。
- `lib/l10n/`：文字只从 ARB 取，英文和中文两份都要有（`sync_test`）。

测试的夹具在 `test/support/shots.dart`：`pumpApp` 按 390 × 844 的手机起应用，`shot` 导出 PNG，`looks` 列出要截的主题和材质组合。

## 验证阶梯

对应 AGENTS.md 的验证阶梯（ADR-0047）：第 1 级是 `core` 的单元和协议测试；第 2 级是 widget 测试加导出 PNG，自己看过才算；第 3 级是 `core` 的集成测试；第 4 级是真机（一加 Ace 6）。玻璃的观感、动画、通知和锁屏只能在真机上判断。
