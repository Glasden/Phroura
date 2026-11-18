import 'dart:async';

import 'package:phroura_core/phroura_core.dart';

import '../l10n/app_localizations.dart';
import '../state/settings.dart';
import 'bridge.dart';
import 'notices.dart';
import 'session_title.dart';
import 'storage.dart' show settingsFromJson;

class _QuietLog implements EventSink {
  @override
  void add(String kind, [Map<String, Object?> data = const {}]) {}
}

/// The Link and everything around it that needs no plugin: the bridge to the
/// interface, when a notice is due and what it says, the text of the ongoing
/// notification. It lives in the link isolate (ADR-0058, link_isolate.dart),
/// off the thread that draws; tests run it in their own isolate.
///
/// [toUi] carries the bridge's wire format, straight to the interface.
/// [toService] carries only what the service isolate must do with a plugin
/// or write down: `phase`, `ongoing`, `notice`, and `done` for a command that
/// came with an `id`. No diagnostic uploads, no chat content logs; the private
/// key comes in with `configure` and goes nowhere but the Link.
///
/// A reload is `halt`, then `settings` as the service read them, then
/// `configure` (or `drop` when reading failed): the settings are not part of
/// configure, so one the user changed meanwhile is not put back.
class LinkHost {
  LinkHost({required this.toUi, required this.toService, this.connector});
  final void Function(JsonMap) toUi, toService;

  /// Tests give a fake; null is SSH.
  final ServeConnector Function()? connector;
  // Kept across reloads: a listing of another server names none of its sessions,
  // and the next listing takes its place.
  final _titles = ConversationTitles();
  late final _bridge = LinkBridge(toUi, onSessions: _titles.learn);
  Link? _link;

  /// Stopped for a reload and still what the bridge is attached to, until
  /// configure or drop says what comes next.
  Link? _halted;
  NoticeCoordinator? _notices;
  AppSettings _settings = AppSettings();
  String _language = 'en';
  L10n _l10n = noticeL10n('en');
  String _server = '', _shown = '';
  bool _configured = false, _closing = false;
  final _subscriptions = <StreamSubscription<Object?>>[];
  Future<void> _controls = Future.value();
  final _closed = Completer<void>();

  /// Completes after `shutdown`: the Link is disposed and nothing more is sent.
  Future<void> get closed => _closed.future;

  void receive(JsonMap j) {
    if (_closing) return;
    switch (j['op']) {
      case 'halt':
        _control(_halt, j['id']);
      case 'configure':
        _control(() => _configure(j), j['id']);
      case 'drop':
        _control(_drop, j['id']);
      case 'shutdown':
        _closing = true;
        // stop first: a control waiting on a dead SSH must not hold this up.
        final stopping = _link?.stop();
        _control(() async {
          await stopping;
          await _shutdown();
        }, j['id']);
      case 'retry':
        _link?.retryNow();
      case 'poke':
        _link?.poke();
      case 'settings':
        _setSettings(j['settings']);
      case 'server':
        // Renamed on the phone: only the ongoing notification says it.
        _server = j['server'] as String? ?? '';
        _refresh();
      case 'tick':
        // Sync is also an acknowledged readiness handshake. If the activity's
        // first sync preceded the link isolate, later ticks bring it up to date.
        if (_setLanguage(j['lang'])) _refresh();
        _bridge.state();
      case 'sync' || 'openChat' || 'closeChat':
        _control(() => _bridge.receive(j));
      default:
        // Do not serialize RPCs behind one another: a hung request cannot block
        // a newer one, sync, shutdown or a network-change heartbeat.
        unawaited(_bridge.receive(j));
    }
  }

  void _control(Future<void> Function() work, [Object? id]) {
    // Only whether it worked goes back: exception text can carry server text.
    void done(bool ok) {
      if (id != null) toService({'type': 'done', 'id': id, 'ok': ok});
    }

    _controls = _controls.then((_) => work()).then((_) => done(true), onError: (Object _) => done(false));
  }

  void _setSettings(Object? value) {
    _settings.dispose();
    _settings = settingsFromJson(optionalMap(value) ?? {});
  }

  bool _setLanguage(Object? value) {
    final next = value == 'zh' ? 'zh' : 'en';
    if (next == _language) return false;
    _language = next;
    _l10n = noticeL10n(next);
    return true;
  }

  /// Stops the link before the service reads what to connect to next. Until
  /// configure, no request acts on the old connection (the bridge answers
  /// that it is not online) and a retry finds nothing to start again.
  Future<void> _halt() async {
    _notices?.dispose();
    _notices = null;
    final old = _link;
    _link = null;
    for (final sub in _subscriptions) {
      await sub.cancel();
    }
    _subscriptions.clear();
    if (old == null) return;
    _halted = old;
    // stop first: Chat unsubscribe must not keep teardown waiting on a dead SSH.
    await old.stop();
  }

  /// The link to dispose once the bridge has let go of it.
  Future<Link?> _detach() async {
    await _halt();
    final old = _halted;
    _halted = null;
    return old;
  }

  /// The service could not read what to connect to: no link, and nothing said
  /// about it here (the service reports the failure itself).
  Future<void> _drop() async {
    final old = await _detach();
    await _bridge.attach(null);
    await old?.dispose();
  }

  Future<void> _configure(JsonMap j) async {
    if (_closing) return;
    final old = await _detach();
    _setLanguage(j['lang']);
    _server = j['server'] as String? ?? '';
    _configured = j['configured'] == true;
    // Whatever the service showed meanwhile, the next text is sent.
    _shown = '';
    final t = optionalMap(j['link']);
    if (t == null) {
      await _bridge.attach(null);
      await old?.dispose();
      _refresh();
      return;
    }
    final link = _link = Link(
      target: SshTarget(
        host: t['host'] as String,
        port: t['port'] as int,
        user: t['user'] as String,
        privateKeyPem: t['key'] as String,
        hostKey: t['hostKey'] as String?,
      ),
      log: _QuietLog(),
      options: LinkOptions(terminal: t['terminal'] as String),
      connector: connector?.call(),
    );
    await _bridge.attach(link);
    await old?.dispose();
    _subscriptions.add(
      link.statuses.listen((s) {
        toService({'type': 'phase', 'phase': s.phase.name});
        _refresh();
      }),
    );
    _subscriptions.add(link.snapshots.listen((_) => _refresh()));
    final coordinator = _notices = NoticeCoordinator(
      snapshot: () => link.snapshot,
      turns: () => link.turns,
      settings: () => _settings,
      l10n: () => _l10n,
      emit: (notice) => toService({'type': 'notice', 'notice': notice.toJson()}),
      titles: _titles,
    );
    _subscriptions.add(link.agentEvents.listen(coordinator.event));
    _subscriptions.add(link.turnsChanges.listen((_) => coordinator.changed()));
    if (_closing) {
      await link.stop();
      return;
    }
    unawaited(link.start());
  }

  /// The ongoing notification's text, sent when it changes: the service
  /// isolate shares the interface's thread and is not told about each snapshot.
  void _refresh() {
    final text = ongoingNotice(_link?.status, _link?.snapshot, _server, _l10n, configured: _configured);
    final shown = '${text.title}\n${text.body}';
    if (shown == _shown) return;
    _shown = shown;
    toService({'type': 'ongoing', 'title': text.title, 'body': text.body});
  }

  Future<void> _shutdown() async {
    final old = await _detach();
    await _bridge.dispose();
    await old?.dispose();
    _settings.dispose();
    _closed.complete();
  }
}
