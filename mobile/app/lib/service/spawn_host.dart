import 'dart:async';

import 'package:phroura_core/phroura_core.dart';

import '../state/sessions.dart' show sessionKey;
import '../state/spawns.dart';
import 'notices.dart';
import 'spawn_bridge.dart';
import 'spawn_preferences.dart';
import 'storage.dart' show newServerId;

/// Spawn policy, active cards, and notice decisions in the connection isolate.
class SpawnHost {
  SpawnHost({required this.server, required this.toUi, required this.toService, required this.noticeFor});

  final String server;
  final void Function(JsonMap) toUi, toService;
  final AgentNotice Function(SpawnsPendingParams card) noticeFor;
  final _instance = newServerId();
  final _pending = <String, _PendingCard>{};
  final _ended = <String, SpawnEnding>{};
  final _subs = <StreamSubscription<Object?>>[];
  String? _storageKey;
  SpawnSettings? _publishedSettings;
  SpawnPreferences _preferences = const SpawnPreferences();
  Link? _link;
  int _next = 0;

  void configure(String? key, String? saved) {
    if (_storageKey != key) {
      _storageKey = key;
      _preferences = SpawnPreferences.decode(saved);
    }
    _publishSettings();
  }

  void attach(Link link) {
    _link = link;
    _subs.addAll([
      link.spawnsPending.listen(_add),
      link.spawnsEnded.listen((event) => _end(event.requestId, SpawnEnd.of(event.reason))),
      link.spawnsListeningChanges.listen((_) => _publishSettings()),
    ]);
    _configureLink();
    _publishSettings();
  }

  Future<void> detach() async {
    _link = null;
    for (final sub in _subs) {
      await sub.cancel();
    }
    _subs.clear();
    for (final id in _pending.keys.toList()) {
      _end(id, SpawnEnd.gone);
    }
    _publishSettings();
  }

  void edit(String key, JsonMap edit) {
    if (key != _storageKey) return;
    _save(_preferences.edit(edit));
  }

  void _save(SpawnPreferences next) {
    if (identical(next, _preferences)) return;
    _preferences = next;
    if (_storageKey case final key?) {
      toService({'type': 'spawnSave', 'key': key, 'data': next.encode()});
    }
    _configureLink();
    _publishSettings();
  }

  void _configureLink() {
    if (_preferences.enabled) {
      _link?.spawnsAccept(_preferences.params);
    } else {
      _link?.spawnsStop();
    }
  }

  StandinState get _state {
    if (!_preferences.enabled) return StandinState.off;
    return switch (_link?.spawnsListening) {
      SpawnsListening.listening => StandinState.listening,
      SpawnsListening.replaced => StandinState.replaced,
      SpawnsListening.failed => StandinState.failed,
      SpawnsListening.unsupported => StandinState.unsupported,
      _ => StandinState.idle,
    };
  }

  void _publishSettings({bool force = false}) {
    if (_storageKey case final key?) {
      final SpawnSettings settings = (key: key, preferences: _preferences, state: _state);
      if (!force && settings == _publishedSettings) return;
      _publishedSettings = settings;
      toUi({'type': 'spawnSettings', 'settings': settings});
    }
  }

  void sync() {
    _pruneEnded();
    _publishSettings(force: true);
    toUi({
      'type': 'spawnReset',
      'handles': [for (final pending in _pending.values) pending.entry.handle],
      'ended': Map<String, SpawnEnding>.of(_ended),
    });
    for (final pending in _pending.values) {
      _publishCard(pending);
    }
  }

  void _publishCard(_PendingCard pending) => toUi({'type': 'spawnCard', 'entry': pending.entry});

  void _add(SpawnsPendingParams data) {
    if (_pending.containsKey(data.requestId)) return;
    final tmuxId = _link?.snapshot?.sessions.where((s) => s.name == data.session).firstOrNull?.id;
    final card = SpawnCard(
      serverId: server,
      requestId: data.requestId,
      session: data.session,
      sessionId: tmuxId == null || tmuxId.isEmpty ? null : sessionKey(server, tmuxId),
      agent: data.agent,
      offered: data.offered,
      quiet: data.quiet,
      expiresAt: data.expiresAt,
      children: List.unmodifiable(data.children.map(_projectChild)),
    );
    final pending = _PendingCard(
      (handle: '$_instance:${++_next}', card: card, receivedAt: DateTime.now()),
      data,
      data.quiet ? null : noticeFor(data),
    );
    _ended.remove(data.requestId);
    _pending[data.requestId] = pending;
    _publishCard(pending);
    if (pending.notice case final notice?) {
      toService({'type': 'notice', 'notice': notice.toJson(), 'spawn': true});
    }
  }

  SpawnChild _projectChild(SpawnsPendingChild c) {
    final saved = _preferences.trust.where((t) => t.kind == c.kind && t.name == c.preset).firstOrNull;
    final fields = saved == null || saved.fp == c.fp ? const <SpawnField, String>{} : spawnFields(c);
    return SpawnChild(
      name: c.name,
      kind: c.kind,
      preset: c.preset,
      mode: c.mode,
      level: c.level,
      fp: c.fp,
      command: c.command,
      resume: c.resume,
      delegateCommand: c.delegateCommand,
      delegateResume: c.delegateResume,
      system: c.system,
      systemCut: c.systemCut,
      run: c.run,
      cwd: c.cwd,
      worktree: c.worktree,
      repo: c.repo,
      others: c.others,
      prompt: c.prompt,
      promptBytes: c.promptBytes,
      round: c.round,
      replaces: c.replaces,
      recentInput: c.recentInput,
      outside: c.outside,
      writes: c.writes,
      checks: c.checks,
      trustable: c.trustable,
      changed: List.unmodifiable([
        for (final field in fields.keys)
          if (saved!.fields.containsKey(field) && saved.fields[field] != fields[field]) field,
      ]),
    );
  }

  void _pruneEnded() {
    final now = DateTime.now();
    _ended.removeWhere((_, end) => !end.until.isAfter(now));
  }

  void _end(String id, SpawnEnd reason) {
    final pending = _pending.remove(id);
    if (pending == null) return;
    _pruneEnded();
    final SpawnEnding ending = (reason: reason, until: DateTime.now().add(const Duration(seconds: 30)));
    _ended[id] = ending;
    toUi({'type': 'spawnEnd', 'handle': pending.entry.handle, 'requestId': id, 'ending': ending});
    if (pending.notice case final notice?) {
      toService({'type': 'spawnCancel', 'id': notice.id, 'tag': notice.tag});
    }
  }

  Future<SpawnAnswer> answer(JsonMap params) async {
    final link = _link;
    final pending = _pending.values.where((c) => c.entry.handle == params['handle']).firstOrNull;
    if (pending == null) return SpawnAnswer.gone;
    if (link == null || link.status.phase != LinkPhase.online || pending.answering) return SpawnAnswer.failed;
    final id = pending.entry.card.requestId;
    final allow = params['allow'] == true;
    pending.answering = true;
    try {
      final result = await link.spawnsAnswer(
        SpawnsAnswerParams(
          requestId: id,
          allow: allow,
          trust: allow && params['trust'] == true,
          allowPlaces: allow && params['allowPlaces'] == true,
        ),
        card: pending.data,
      );
      if (allow) _save(_preferences.withAnswer(result, pending.data.children, DateTime.now()));
      return SpawnAnswer.sent;
    } on RpcError catch (e) {
      if (e.code == 3001 || e.reason == 'not_found') return SpawnAnswer.gone;
      return SpawnAnswer.failed;
    } catch (_) {
      return SpawnAnswer.failed;
    } finally {
      pending.answering = false;
    }
  }
}

class _PendingCard {
  _PendingCard(this.entry, this.data, this.notice);
  final SpawnEntry entry;
  final SpawnsPendingParams data;
  final AgentNotice? notice;
  bool answering = false;
}
