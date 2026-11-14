import 'package:flutter/widgets.dart';

import 'chat.dart';
import 'connection.dart';
import 'device.dart';
import 'prompt.dart';
import 'sessions.dart';
import 'settings.dart';

/// Everything the interface reads and asks, one source per area so that each
/// area changes its own file. The live store is backed by the foreground
/// service (lib/service/); lib/state/fake/ is the fixed one of the tests and
/// the demo.
class PhoneStore {
  PhoneStore({
    required this.connection,
    required this.sessions,
    required this.chats,
    required this.prompts,
    required this.settings,
    required this.device,
    this.picker = const NoPicker(),
    DateTime Function()? now,
  }) : now = now ?? DateTime.now;

  final ConnectionSource connection;
  final SessionsSource sessions;
  final ChatSource chats;
  final PromptSource prompts;
  final AppSettings settings;
  final DeviceSource device;

  /// The system's screens for choosing attachments (ADR-0055 §2).
  final Picker picker;

  /// The clock the interface reads: fixed in the tests, for the screenshots.
  final DateTime Function() now;
}

/// Hands the store down the tree.
class StoreScope extends InheritedWidget {
  const StoreScope({super.key, required this.store, required super.child});
  final PhoneStore store;

  static PhoneStore of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<StoreScope>()!.store;

  @override
  bool updateShouldNotify(StoreScope old) => old.store != store;
}
