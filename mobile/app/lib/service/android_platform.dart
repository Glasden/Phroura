import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:phroura_core/phroura_core.dart' show JsonMap;

import '../l10n/app_localizations.dart';
import 'notices.dart';

/// Tiny Android bridge for Notification.publicVersion (not exposed by the
/// notification plugin) and manifest version. Registered in both engines.
class AndroidPlatform {
  static const channel = MethodChannel('dev.phroura.mobile/service');
  static String get language => WidgetsBinding.instance.platformDispatcher.locale.languageCode == 'zh' ? 'zh' : 'en';
  static L10n get l10n => noticeL10n(language);

  Future<void> bootEnabled(bool enabled) => channel.invokeMethod('bootEnabled', enabled);
  Future<String> version() async => (await channel.invokeMethod<String>('version'))!;
  Future<void> initNotices(L10n l) =>
      channel.invokeMethod('channels', {waitingChannel: l.noticeWaitingChannel, endedChannel: l.noticeEndedChannel});

  /// [notice] is an AgentNotice's toJson, as the link isolate sent it.
  Future<void> post(JsonMap notice) => channel.invokeMethod('notice', notice);
  Future<void> cancelNotices() => channel.invokeMethod('cancelNotices');
  Future<String?> consumeOpened() => channel.invokeMethod<String>('consumeOpened');
}
