import 'dart:async';

import 'package:phroura_core/phroura_core.dart';

import '../l10n/app_localizations.dart';
import '../state/settings.dart';
import 'bridge.dart';
import 'notices.dart';
import 'session_title.dart';
import 'spawn_host.dart';
import 'storage.dart' show settingsFromJson;

class _QuietLog implements EventSink {
  @override
  void add(String kind, [Map<String, Object?> data = const {}]) {}
}

typedef _Target = ({String host, int port, String user, String key, String? hostKey, String terminal});

class _ServerLink {
  _ServerLink(this.id, this.name, void Function(JsonMap) toUi) {
    bridge = LinkBridge((j) => toUi({...j, 'server': id}), onSessions: titles.learn);
  }

  final String id;
  String name;
  final titles = ConversationTitles();
  late final LinkBridge bridge;
  late final SpawnHost spawns;
  _Target? target;
  Link? link;

  /// Stopped for reload and still attached to the bridge until configure or drop.
  Link? halted;
  NoticeCoordinator? notices;
  final subscriptions = <StreamSubscription<Object?>>[];

  NoticeServer get notice => (
    name: name,
    status: link?.status ?? LinkStatus(phase: halted == null ? LinkPhase.stopped : LinkPhase.connecting),
    snapshot: link?.snapshot,
    stopped: target == null,
  );

  Future<void> halt() async {
    notices?.dispose();
    notices = null;
    final old = link;
    link = null;
    if (old != null) halted = old;
    await Future.wait(subscriptions.map((sub) => sub.cancel()));
    subscriptions.clear();
    // Stop first so that later Chat cleanup need not wait on dead SSH.
    await old?.stop();
    await spawns.detach();
  }

  Future<Link?> detach() async {
    await halt();
    final old = halted;
    halted = null;
    target = null;
    return old;
  }

  Future<void> disconnect({bool remove = false}) async {
    final old = await detach();
    try {
      if (remove) {
        await bridge.dispose();
      } else {
        await bridge.attach(null);
      }
    } finally {
      await old?.dispose();
    }
  }
}

/// Replies immediately when a tagged request has no server to run on.
void sendUnavailableServer(JsonMap j, void Function(JsonMap) send) {
  final server = j['server'];
  if (server is! String) return;
  final id = j['id'];
  final error = bridgeError(const LinkFailure('chat unavailable'));
  if (id != null) send({'type': 'result', 'id': id, 'server': server, 'error': error});
  switch (j['op']) {
    case 'sync':
      send({'type': 'state', 'server': server, 'status': const LinkStatus(phase: LinkPhase.stopped).toJson()});
    case 'openChat':
      send({'type': 'chatError', 'server': server, 'chat': j['chat'], 'error': error});
    case 'upload':
      send({'type': 'uploadFailed', 'server': server, 'upload': j['upload'], 'error': error});
  }
}

/// Keeps each server's connection, bridge and notices in the same link isolate
/// (ADR-0058), off the thread that draws. [toUi] carries tagged bridge messages.
/// [toService] carries only the phase, notices and control acknowledgements.
/// The private key comes in with configure and stays in this isolate.
class LinkHost {
  LinkHost({required this.toUi, required this.toService, this.connector});
  final void Function(JsonMap) toUi, toService;

  /// Tests give a fake; null is SSH.
  final ServeConnector Function()? connector;
  var _servers = <String, _ServerLink>{};
  AppSettings _settings = AppSettings();
  String _language = 'en';
  L10n _l10n = noticeL10n('en');
  String? _shown;
  bool _configured = false, _showOngoing = false, _closing = false;
  Future<void> _controls = Future.value();
  final _closed = Completer<void>();

  /// Completes after shutdown has disposed all the links and bridges.
  Future<void> get closed => _closed.future;

  void receive(JsonMap j) {
    if (_closing) return;
    final server = _servers[j['server']];
    switch (j['op']) {
      case 'halt':
        _control(() => _halt((j['servers'] as List?)?.toSet()), j['id']);
      case 'configure':
        _control(() => _configure(j), j['id']);
      case 'drop':
        _control(_drop, j['id']);
      case 'shutdown':
        _closing = true;
        // Interrupt SSH before waiting for controls that may be using it.
        final stopping = Future.wait(_servers.values.map((s) async => s.link?.stop()));
        _control(() async {
          await stopping;
          await _shutdown();
        }, j['id']);
      case 'retry':
        server?.link?.retryNow();
      case 'poke':
        for (final s in _servers.values) {
          s.link?.poke();
        }
      case 'settings':
        _setSettings(j['settings']);
      case 'server':
        if (server != null) {
          server.name = j['name'] as String;
          _refresh();
        }
      case 'tick':
        if (_setLanguage(j['lang'])) _refresh();
        for (final s in _servers.values) {
          s.bridge.state();
        }
      case 'sync' || 'openChat' || 'closeChat':
        _control(() => _forward(j));
      default:
        // A hung RPC cannot block a newer one, shutdown or a heartbeat.
        unawaited(_forward(j));
    }
  }

  Future<void> _forward(JsonMap j) async {
    if (!j.containsKey('server') && (j['op'] == 'steps' || j['op'] == 'uiLease')) {
      await Future.wait(_servers.values.map((s) => s.bridge.receive(j)));
      return;
    }
    final server = _servers[j['server']];
    if (server == null) {
      sendUnavailableServer(j, toUi);
    } else {
      switch (j['op']) {
        case 'spawnEdit':
          server.spawns.edit(j['key'] as String, jsonMap(j['edit']));
        case 'spawnAnswer':
          final answer = await server.spawns.answer(jsonMap(j['params']));
          toUi({
            'type': 'result',
            'id': j['id'],
            'server': server.id,
            'result': {'answer': answer.name},
          });
        case 'sync':
          await server.bridge.receive(j);
          server.spawns.sync();
        default:
          await server.bridge.receive(j);
      }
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

  Future<void> _halt(Set<Object?>? ids) async {
    await Future.wait(_servers.values.where((s) => ids == null || ids.contains(s.id)).map((s) => s.halt()));
  }

  Future<void> _drop() async {
    // The task publishes the error after it fails to read the configuration.
    _showOngoing = false;
    await Future.wait(_servers.values.map((s) => s.disconnect()));
  }

  Future<void> _configure(JsonMap j) async {
    if (_closing) return;
    _setLanguage(j['lang']);
    _configured = j['configured'] == true;
    _showOngoing = false;
    _shown = null;

    final configs = jsonList(j['servers'], (v) => v);
    final previous = _servers;
    _servers = {
      for (final config in configs)
        (config['id'] as String):
            previous[config['id']] ?? _newServer(config['id'] as String, config['name'] as String),
    };
    await Future.wait([
      for (final s in previous.values)
        if (!_servers.containsKey(s.id)) s.disconnect(remove: true),
      for (final config in configs) _configureServer(_servers[config['id']]!, config),
    ]);

    _showOngoing = true;
    _refresh();
  }

  _ServerLink _newServer(String id, String name) {
    final server = _ServerLink(id, name, toUi);
    server.spawns = SpawnHost(
      server: id,
      toUi: (j) => toUi({...j, 'server': id}),
      toService: toService,
      noticeFor: (card) => spawnNotice(
        card,
        server.link?.snapshot,
        _l10n,
        server: id,
        subText: _servers.length > 1 ? server.name : null,
        titles: server.titles,
      ),
    );
    return server;
  }

  Future<void> _configureServer(_ServerLink server, JsonMap config) async {
    server.name = config['name'] as String;
    final t = optionalMap(config['link']);
    final target = t == null
        ? null
        : (
            host: t['host'] as String,
            port: t['port'] as int,
            user: t['user'] as String,
            key: t['key'] as String,
            hostKey: t['hostKey'] as String?,
            terminal: t['terminal'] as String,
          );
    if (server.link != null && target == server.target) return;
    if (target == null) {
      await server.disconnect();
      server.spawns.configure(config['spawnKey'] as String?, config['spawns'] as String?);
      return;
    }

    final old = await server.detach();
    server.spawns.configure(config['spawnKey'] as String?, config['spawns'] as String?);
    server.target = target;
    final link = server.link = Link(
      target: SshTarget(
        host: target.host,
        port: target.port,
        user: target.user,
        privateKeyPem: target.key,
        hostKey: target.hostKey,
      ),
      log: _QuietLog(),
      options: LinkOptions(terminal: target.terminal),
      connector: connector?.call(),
    );
    try {
      await server.bridge.attach(link);
    } finally {
      await old?.dispose();
    }
    if (_closing) return;
    final coordinator = server.notices = NoticeCoordinator(
      server: server.id,
      subText: () => _servers.length > 1 ? server.name : null,
      snapshot: () => link.snapshot,
      turns: () => link.turns,
      settings: () => _settings,
      l10n: () => _l10n,
      emit: (notice) => toService({'type': 'notice', 'notice': notice.toJson()}),
      titles: server.titles,
    );
    server.subscriptions.addAll([
      link.statuses.listen((s) {
        toService({'type': 'phase', 'server': server.id, 'phase': s.phase.name});
        _refresh();
      }),
      link.snapshots.listen((_) => _refresh()),
      link.agentEvents.listen(coordinator.event),
      link.turnsChanges.listen((_) => coordinator.changed()),
    ]);
    server.spawns.attach(link);
    unawaited(link.start());
  }

  /// The task shares the interface's thread, so send only changes in text.
  void _refresh() {
    if (!_showOngoing || _closing) return;
    final text = ongoingNotice(_servers.values.map((s) => s.notice).toList(), _l10n, configured: _configured);
    final shown = '${text.title}\n${text.body}';
    if (shown == _shown) return;
    _shown = shown;
    toService({'type': 'ongoing', 'title': text.title, 'body': text.body});
  }

  Future<void> _shutdown() async {
    await Future.wait(_servers.values.map((s) => s.disconnect(remove: true)));
    _servers.clear();
    _settings.dispose();
    _closed.complete();
  }
}
