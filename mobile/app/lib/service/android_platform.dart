import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../l10n/app_localizations.dart';
import 'notices.dart';

/// Tiny Android bridge for Notification.publicVersion (not exposed by the
/// notification plugin) and manifest version. Registered in both engines.
class AndroidPlatform {
  static const channel = MethodChannel('dev.phroura.mobile/service');
  static L10n get l10n {
    final locale = WidgetsBinding.instance.platformDispatcher.locale;
    return lookupL10n(locale.languageCode == 'zh' ? const Locale('zh') : const Locale('en'));
  }

  Future<void> bootEnabled(bool enabled) => channel.invokeMethod('bootEnabled', enabled);
  Future<String> version() async => (await channel.invokeMethod<String>('version'))!;
  Future<void> initNotices(L10n l) =>
      channel.invokeMethod('channels', {waitingChannel: l.noticeWaitingChannel, endedChannel: l.noticeEndedChannel});
  Future<void> post(AgentNotice notice) => channel.invokeMethod('notice', notice.toJson());
  Future<void> cancelNotices() => channel.invokeMethod('cancelNotices');
  Future<String?> consumeOpened() => channel.invokeMethod<String>('consumeOpened');
}
