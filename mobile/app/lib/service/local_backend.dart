import 'dart:async';

import 'package:phroura_core/phroura_core.dart';

import 'bridge.dart';
import 'wire.dart';

/// Uses exactly the service wire codec, with a Link in the caller's isolate;
/// both directions go through [checkWire], as strict as the phone's wire.
/// The caller owns construction (including its fake connector); dispose owns
/// shutdown. start's long-running Future is deliberately not awaited.
class LocalBackend extends BridgeBackend {
  factory LocalBackend(Link link, {Duration timeout = const Duration(seconds: 20)}) {
    late LocalBackend backend;
    final bridge = LinkBridge((j) {
      checkWire(j);
      scheduleMicrotask(() => backend.receive(j));
    });
    backend = LocalBackend._(link, bridge, timeout);
    unawaited(
      bridge.attach(link).then((_) {
        unawaited(link.start());
      }),
    );
    return backend;
  }
  LocalBackend._(this.link, this.bridge, Duration timeout)
    : super(
        send: (j) {
          checkWire(j);
          scheduleMicrotask(() => unawaited(bridge.receive(j)));
        },
        timeout: timeout,
      );
  final Link link;
  final LinkBridge bridge;
  @override
  Future<void> dispose() async {
    await super.dispose();
    await link.stop();
    await bridge.dispose();
    await link.dispose();
  }
}
