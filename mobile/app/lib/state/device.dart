import 'package:flutter/foundation.dart';

/// A switch of the phone's that staying connected while locked needs
/// (DESIGN-mobile §14.5).
enum SystemSwitch {
  /// The app may post notifications.
  notifications,

  /// Battery optimization leaves the app alone.
  battery,

  /// Background running and auto-start (ColorOS keeps these to itself).
  background,

  /// Notifications show on the lock screen.
  lockScreen,
}

/// What the app knows of a switch (§14.5).
enum SwitchState {
  /// The system says it is on.
  on,

  /// The system says it is off.
  off,

  /// The system does not tell: the user has to look.
  unknown,

  /// The system does not tell, and the user said it is on. Can be taken back.
  confirmed;

  /// Something the user should go and do.
  bool get wanting => this == off || this == unknown;
}

/// How the lock screen shows notifications, when the system tells.
enum LockScreenNotices { all, hideContent, none }

@immutable
class SwitchView {
  const SwitchView(this.kind, this.state, {this.lockScreen});
  final SystemSwitch kind;
  final SwitchState state;

  /// [SystemSwitch.lockScreen]: what the lock screen shows, when known. With
  /// [LockScreenNotices.hideContent] the notices' public version reads only
  /// "有会话在等你".
  final LockScreenNotices? lockScreen;
}

/// A stretch of time.
@immutable
class Span {
  const Span(this.from, this.to);
  final DateTime from, to;
  Duration get length => to.difference(from);
}

/// One server's connection over the window, with several (DESIGN-mobile
/// §16.5).
@immutable
class ServerTrack {
  const ServerTrack({
    this.id = '',
    required this.name,
    required this.since,
    this.online = const [],
    this.drops = 0,
    this.longestDrop,
    this.allRecovered = true,
  });

  /// The server's id (its detail finds its track by it).
  final String id;

  /// What the interface calls the server.
  final String name;

  /// When its record starts: a server added later has none before.
  final DateTime since;

  /// As [KeepAliveView]'s.
  final List<Span> online;
  final int drops;
  final Duration? longestDrop;
  final bool allRecovered;
}

/// The connection over the last 24 hours, kept on the phone only, and the
/// switches (§14.5).
@immutable
class KeepAliveView {
  const KeepAliveView({
    this.switches = const [],
    required this.since,
    required this.until,
    this.online = const [],
    this.drops = 0,
    this.longestDrop,
    this.allRecovered = true,
    this.longestScreenOff,
    this.servers = const [],
  });

  /// In the order §14.5 lists them.
  final List<SwitchView> switches;

  /// The timeline's ends: 24 hours ago, or when the app started keeping the
  /// record if later; and now.
  final DateTime since, until;

  /// When the connection was up, oldest first, clipped to [since]..[until].
  /// The gaps between are drops.
  final List<Span> online;

  /// Drops in the window, the longest, and whether each ended in the link
  /// coming back by itself (not the user pressing "connect").
  final int drops;
  final Duration? longestDrop;
  final bool allRecovered;

  /// The longest the screen stayed off in the window.
  final Duration? longestScreenOff;

  /// With several servers, each one's track in the order the user added
  /// them; empty with one, whose track is [online] and the rest.
  final List<ServerTrack> servers;

  /// How many switches the user should go and see to (§14.5: the settings
  /// row's warning).
  int get wanting => switches.where((s) => s.state.wanting).length;
}

/// The phone itself, for "锁屏后保持连接" and the system pages the settings
/// link to (§14.5, §14.6).
abstract class DeviceSource implements ValueListenable<KeepAliveView> {
  /// Checks the switches again: each time the page comes back (§14.5).
  Future<void> refresh();

  /// Goes to where the switch is set: the system's page, or its permission
  /// request (notifications).
  Future<void> open(SystemSwitch kind);

  /// The user says a switch the system does not tell is on, or takes it back.
  void confirm(SystemSwitch kind, bool on);

  /// The system's page of the persistent notice's channel.
  Future<void> openChannel();

  /// The system's pages for text size and for removing animations (§14.6).
  Future<void> openTextSize();
  Future<void> openAnimations();
}
