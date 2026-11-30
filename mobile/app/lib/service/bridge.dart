import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/shell.dart' show ShellRunInterrupted;
import '../state/spawns.dart';
import 'backend.dart';
import 'spawn_bridge.dart';

// Let the 20-second link search deadline elapse before the bridge times out.
const _searchTimeout = Duration(seconds: 25);
const _shellOps = {'shell.run', 'shell.cancel', 'shell.forward', 'shell.complete', 'chat.files'};

/// The same wire format is used in-process and over the foreground-task port.
/// Only known error fields cross it; exception text (and SSH keys) never does.
JsonMap bridgeError(Object error) => switch (error) {
  UploadCancelled _ => {'kind': 'cancelled'},
  RpcError e => {'kind': 'rpc', 'code': e.code, 'reason': e.reason},
  LinkFailure e => {'kind': 'link', 'reason': e.reason, 'permanent': e.permanent},
  UnsupportedError _ => {'kind': 'unsupported'},
  _ => {'kind': 'link', 'reason': 'service unavailable'},
};
Object readBridgeError(Object? value) {
  final j = jsonMap(value);
  return switch (j['kind']) {
    'cancelled' => const UploadCancelled(),
    'rpc' => RpcError(j['code'] as int, j['reason'] as String?),
    'unsupported' => UnsupportedError('not available in core'),
    'invalidReply' => const FormatException('invalid service reply'),
    'shellRunInterrupted' => const ShellRunInterrupted(),
    _ => LinkFailure(j['reason'] as String? ?? 'service unavailable', permanent: j['permanent'] == true),
  };
}

class _Pending {
  _Pending(this.op);
  final String op;
  final result = Completer<JsonMap>();
  Timer? timer;
}

/// Interface-isolate half of the bridge. Pairing and Chat dispatch live here,
/// shared by ServiceBackend and LocalBackend.
class BridgeBackend implements ShellBackend, SpawnBackend {
  BridgeBackend({required this.send, this.timeout = const Duration(seconds: 20)});
  final void Function(JsonMap) send;
  final Duration timeout;
  final _status = ValueNotifier(const LinkStatus(phase: LinkPhase.stopped));
  final _snapshot = ValueNotifier<TmuxSnapshot?>(null);
  final _turns = ValueNotifier<Map<String, PaneTurns>>(const {});
  final _spawnView = ValueNotifier(const SpawnView());
  final _shellJobs = StreamController<ShellJobEvent>.broadcast(sync: true);
  final _pending = <String, _Pending>{};
  final _chats = <String, BridgeChat>{};
  final _uploads = <String, BridgeUpload>{};
  final _client = List.generate(4, (_) => Random.secure().nextInt(1 << 32).toRadixString(16)).join('_');
  final _unopened = <String>[];
  late final StreamController<String> _opened = StreamController<String>.broadcast(
    onListen: () {
      scheduleMicrotask(() {
        if (_disposed || !_opened.hasListener) return;
        for (final session in _unopened) {
          _opened.add(session);
        }
        _unopened.clear();
      });
    },
  );
  int _next = 0;
  bool _disposed = false, steps = false;
  @override
  ValueListenable<LinkStatus> get status => _status;
  @override
  ValueListenable<TmuxSnapshot?> get snapshot => _snapshot;
  @override
  ValueListenable<Map<String, PaneTurns>> get turns => _turns;
  @override
  Stream<String> get opened => _opened.stream;
  @override
  Stream<ShellJobEvent> get shellJobs => _shellJobs.stream;
  @override
  ValueListenable<SpawnView> get spawnView => _spawnView;

  @override
  void editSpawns(String key, JsonMap edit) => send({'op': 'spawnEdit', 'key': key, 'edit': edit});

  @override
  Future<SpawnAnswer> answerSpawn(String handle, {required bool allow, required bool allowPlaces}) async {
    try {
      final result = await request('spawnAnswer', {'handle': handle, 'allow': allow, 'allowPlaces': allowPlaces});
      return SpawnAnswer.values.byName(result['answer'] as String);
    } catch (_) {
      return SpawnAnswer.failed;
    }
  }

  void receive(Object data) {
    if (_disposed || data is! Map) return;
    final j = jsonMap(data);
    switch (j['type']) {
      case 'uploadProgress':
        _uploads[j['upload']]?._progress.add(j['bytes'] as int);
      case 'uploadDone' || 'uploadFailed':
        final upload = _uploads.remove(j['upload']);
        if (upload == null) return;
        if (j['type'] == 'uploadDone') {
          upload._result.complete(j['path'] as String);
        } else {
          upload._result.completeError(readBridgeError(j['error']));
        }
        unawaited(upload._progress.close());
      case 'result':
        final pending = _pending.remove(j['id']);
        if (pending == null) return; // Late/duplicate replies cannot match another request.
        pending.timer?.cancel();
        if (j['error'] != null) {
          pending.result.completeError(readBridgeError(j['error']));
        } else {
          pending.result.complete(optionalMap(j['result']) ?? {});
        }
      case 'state' || 'status':
        _status.value = LinkStatus.fromJson(jsonMap(j['status']));
        if (_status.value.phase != LinkPhase.online) {
          _spawnDisconnected();
          // A late shell.run acknowledgement identifies a job that died
          // with this connection. Let ShellRuns handle it in its old epoch.
          failPending(const LinkFailure('connection lost'), keepShellRuns: true);
          for (final upload in _uploads.values) {
            upload._result.completeError(const LinkFailure('connection lost'));
            unawaited(upload._progress.close());
          }
          _uploads.clear();
        }
        if (j['turns'] is Map) _readTurns(j['turns']);
        if (j.containsKey('snapshot') && j['snapshot'] != null) {
          _snapshot.value = TmuxSnapshot.fromJson(jsonMap(j['snapshot']));
        }
      case 'turns':
        _readTurns(j['turns']);
      case 'snapshot':
        _snapshot.value = TmuxSnapshot.fromJson(jsonMap(j['snapshot']));
      case 'shellJob':
        if (_status.value.phase == LinkPhase.online) {
          _shellJobs.add(ShellJobEvent.fromJson(jsonMap(j['event'])));
        }
      case 'chat':
        _chats[j['chat']]?._updates.add(ChatUpdate.fromJson(jsonMap(j['update'])));
      case 'chatError':
        _chats[j['chat']]?._updates.addError(readBridgeError(j['error']));
      case 'opened':
        if (_opened.hasListener) {
          _opened.add(j['session'] as String);
        } else {
          _unopened
            ..clear()
            ..add(j['session'] as String);
        }
      case 'spawnSettings' || 'spawnReset' || 'spawnCard' || 'spawnEnd':
        _receiveSpawns(j);
    }
  }

  void _spawnDisconnected() {
    final old = _spawnView.value;
    final settings = old.settings;
    final state = settings?.preferences.enabled == false ? StandinState.off : StandinState.idle;
    if (old.cards.isEmpty && (settings == null || settings.state == state)) return;
    final now = DateTime.now();
    _spawnView.value = SpawnView(
      settings: settings == null ? null : (key: settings.key, preferences: settings.preferences, state: state),
      ended: {
        for (final e in old.ended.entries)
          if (e.value.until.isAfter(now)) e.key: e.value,
        for (final entry in old.cards.values)
          entry.card.requestId: (reason: SpawnEnd.lost, until: now.add(const Duration(seconds: 30))),
      },
    );
  }

  void _receiveSpawns(JsonMap j) {
    final current = _spawnView.value;
    final now = DateTime.now();
    var settings = current.settings;
    final cards = Map<String, SpawnEntry>.of(current.cards);
    final ended = <String, SpawnEnding>{
      for (final e in current.ended.entries)
        if (e.value.until.isAfter(now)) e.key: e.value,
    };
    switch (j['type']) {
      case 'spawnSettings':
        final next = spawnSettingsFromJson(jsonMap(j['settings']));
        if (settings != null && settings.key != next.key) {
          cards.clear();
          ended.clear();
        }
        settings = next;
      case 'spawnReset':
        final handles = (j['handles'] as List).toSet();
        cards.removeWhere((id, _) => !handles.contains(id));
        ended.addAll({for (final e in jsonMap(j['ended']).entries) e.key: spawnEndingFromJson(jsonMap(e.value))});
      case 'spawnCard':
        if (_status.value.phase != LinkPhase.online) return;
        final entry = spawnEntryFromJson(jsonMap(j['entry']));
        cards.putIfAbsent(entry.handle, () => entry);
        ended.remove(entry.card.requestId);
      case 'spawnEnd':
        cards.remove(j['handle']);
        ended[j['requestId'] as String] = spawnEndingFromJson(jsonMap(j['ending']));
    }
    _spawnView.value = SpawnView(settings: settings, cards: Map.unmodifiable(cards), ended: Map.unmodifiable(ended));
  }

  void _readTurns(Object? data) {
    _turns.value = Map.unmodifiable(jsonMap(data).map((id, value) => MapEntry(id, PaneTurns.fromJson(jsonMap(value)))));
  }

  void failPending(LinkFailure error, {bool keepShellRuns = false}) {
    for (final entry in _pending.entries.toList()) {
      final p = entry.value;
      if (keepShellRuns && p.op == 'shell.run') continue;
      _pending.remove(entry.key);
      p.timer?.cancel();
      p.result.completeError(p.op == 'shell.run' ? const ShellRunInterrupted() : error);
    }
  }

  Future<JsonMap> request(String op, [JsonMap params = const {}, Duration? deadline]) {
    if (_disposed) return Future.error(const LinkFailure('service unavailable'));
    final id = '$_client:${++_next}', p = _Pending(op);
    _pending[id] = p;
    p.timer = Timer(deadline ?? timeout, () {
      if (_pending.remove(id) != null) p.result.completeError(const LinkFailure('request timed out'));
    });
    try {
      send({'op': op, 'id': id, 'params': params});
    } catch (_) {
      _pending.remove(id);
      p.timer?.cancel();
      p.result.completeError(const LinkFailure('service unavailable'));
    }
    return p.result.future;
  }

  /// On foreground resume ask for all state and re-open Chats: rows sent while
  /// the activity was absent must not leave holes in the visible transcript.
  void sync() => send({
    'op': 'sync',
    'client': _client,
    'uploads': _uploads.keys.toList(),
    'steps': steps,
    'chats': _chats.values.map((c) => c.descriptor).toList(),
  });
  @override
  void setSteps(bool on) {
    steps = on;
    send({'op': 'steps', 'on': on});
  }

  @override
  Upload upload({required String localPath, required String name, required String day}) {
    final id = 'upload_${_client}_${++_next}';
    final upload = BridgeUpload._(this, id);
    _uploads[id] = upload;
    try {
      if (_disposed) throw const LinkFailure('service unavailable');
      send({
        'op': 'upload',
        'client': _client,
        'upload': id,
        'params': {'localPath': localPath, 'name': name, 'day': day},
      });
    } catch (_) {
      _uploads.remove(id);
      scheduleMicrotask(() {
        upload._result.completeError(const LinkFailure('service unavailable'));
        unawaited(upload._progress.close());
      });
    }
    return upload;
  }

  @override
  Future<void> removeUpload(String remotePath) async {
    await request('removeUpload', {'path': remotePath, 'hostKey': status.value.hostKey});
  }

  @override
  Future<ChatPromptResult> chatPrompt(ChatPromptParams p) async =>
      ChatPromptResult.fromJson(await request('chat.prompt', p.toJson()));
  @override
  Future<ChatReadyResult> chatReady(ChatReadyParams p) async =>
      ChatReadyResult.fromJson(await request('chat.ready', p.toJson()));
  @override
  Future<ChatSendResult> chatSend(ChatSendParams p) async {
    final images = p.agent == 'claude'
        ? p.attachments.where((a) => RegExp(r'\.(png|jpe?g|gif|webp)$', caseSensitive: false).hasMatch(a)).length
        : 0;
    return ChatSendResult.fromJson(await request('chat.send', p.toJson(), timeout + Duration(seconds: 20 * images)));
  }

  @override
  Future<ChatModelResult> chatModel(ChatModelParams p) async =>
      ChatModelResult.fromJson(await request('chat.model', p.toJson()), agent: p.agent);

  @override
  Future<ChatModelsResult> liveModels(ChatModelsParams p) async =>
      ChatModelsResult.fromJson(await request('chat.models', p.toJson()), agent: p.agent);

  @override
  Future<ChatActionResult> chatInterrupt(ChatInterruptParams p) async =>
      ChatActionResult.fromJson(await request('chat.interrupt', p.toJson()));
  @override
  Future<ChatActionResult> chatSendNow(ChatSendNowParams p) async =>
      ChatActionResult.fromJson(await request('chat.sendNow', p.toJson()));
  @override
  Future<ChatWithdrawResult> chatWithdraw(ChatWithdrawParams p) async =>
      ChatWithdrawResult.fromJson(await request('chat.withdraw', p.toJson(), timeout + const Duration(seconds: 32)));
  @override
  Future<ChatActionResult> chatKeys(ChatKeysParams p) async =>
      ChatActionResult.fromJson(await request('chat.keys', p.toJson()));
  @override
  Future<ChatSendResult> chatFill(ChatFillParams p) async =>
      ChatSendResult.fromJson(await request('chat.fill', p.toJson()));

  Future<JsonMap> _shellRequest(String op, JsonMap params) async {
    final current = status.value;
    if (current.phase != LinkPhase.online) throw const LinkFailure('shell unavailable');
    // In particular, a job ID must go to the same serve that issued it.
    return request(op, {...params, 'onlineSince': current.onlineSince?.toIso8601String()});
  }

  @override
  Future<ShellRunResult> shellRun(ShellRunParams p) async =>
      ShellRunResult.fromJson(await _shellRequest('shell.run', p.toJson()));
  @override
  Future<void> shellCancel(ShellJobParams p) async {
    await _shellRequest('shell.cancel', p.toJson());
  }

  @override
  Future<ShellForwardResult> shellForward(ShellJobParams p) async =>
      ShellForwardResult.fromJson(await _shellRequest('shell.forward', p.toJson()));
  @override
  Future<ShellCompleteResult> shellComplete(ShellCompleteParams p) async =>
      ShellCompleteResult.fromJson(await _shellRequest('shell.complete', p.toJson()));
  @override
  Future<ChatFilesResult> chatFiles(ChatFilesParams p) async =>
      ChatFilesResult.fromJson(await _shellRequest('chat.files', p.toJson()));

  @override
  Future<List<SessionRecord>> sessionsList(SessionsListParams p) async =>
      jsonList((await request('sessions.list', p.toJson()))['sessions'], SessionRecord.fromJson);

  @override
  Future<SessionsSearchResult> sessionsSearch(SessionsSearchParams params) async =>
      SessionsSearchResult.fromJson(await request('sessions.search', params.toJson(), _searchTimeout));

  @override
  Future<LaunchGetResult> launchGet() async => LaunchGetResult.fromJson(await request('launch.get'));
  @override
  Future<LaunchStartResult> launchStart(LaunchStartParams p) async =>
      LaunchStartResult.fromJson(await request('launch.start', p.toJson()));
  @override
  Future<void> tmuxKillSession(TmuxKillSessionParams p) async {
    await request('tmux.killSession', p.toJson());
  }

  @override
  BackendChat openChat({
    required String agent,
    String path = '',
    int maxRows = 200,
    String? session,
    String? agentSessionId,
  }) {
    if (_disposed) throw const LinkFailure('service unavailable');
    if (maxRows < 1 || maxRows > 1000) throw ArgumentError.value(maxRows, 'maxRows');
    final chat = BridgeChat._(this, 'chat_${_client}_${++_next}', agent, path, maxRows, session, agentSessionId);
    _chats[chat.id] = chat;
    send({'op': 'openChat', ...chat.descriptor});
    return chat;
  }

  Future<void> dispose() async {
    if (_disposed) return;
    send({'op': 'detach', 'client': _client});
    for (final upload in _uploads.values) {
      upload._result.completeError(const UploadCancelled());
      unawaited(upload._progress.close());
    }
    _uploads.clear();
    _disposed = true;
    failPending(const LinkFailure('service unavailable'));
    for (final chat in _chats.values.toList()) {
      await chat.close();
    }
    await _opened.close();
    await _shellJobs.close();
    _status.dispose();
    _snapshot.dispose();
    _turns.dispose();
    _spawnView.dispose();
  }
}

class BridgeUpload implements Upload {
  BridgeUpload._(this.backend, this.id);
  final BridgeBackend backend;
  final String id;
  final _progress = StreamController<int>.broadcast();
  final _result = Completer<String>();
  bool _cancelled = false;
  @override
  Stream<int> get progress => _progress.stream;
  @override
  Future<String> get result => _result.future;
  @override
  Future<void> cancel() async {
    if (!_cancelled && !_result.isCompleted) {
      _cancelled = true;
      backend.send({'op': 'cancelUpload', 'upload': id});
    }
    try {
      await result;
    } catch (_) {}
  }
}

class BridgeChat implements BackendChat {
  BridgeChat._(this.backend, this.id, this.agent, this.path, this.maxRows, this._session, this._agentSessionId);
  final BridgeBackend backend;
  final String id, agent, path;
  final int maxRows;
  final String? _session, _agentSessionId;
  bool _closed = false;
  final _updates = StreamController<ChatUpdate>.broadcast();
  JsonMap get descriptor => {
    'chat': id,
    'agent': agent,
    'path': path,
    'maxRows': maxRows,
    if (_session != null) 'session': _session,
    if (_agentSessionId != null) 'agentSessionId': _agentSessionId,
  };
  @override
  Stream<ChatUpdate> get updates => _updates.stream;
  @override
  Future<ChatHistoryPage> history({int? before, int? after, int maxRows = 200}) async {
    if ((before == null) == (after == null)) throw ArgumentError('exactly one of before or after is required');
    if (_closed) throw const LinkFailure('chat unavailable');
    return ChatHistoryPage.fromJson(
      await backend.request('chat.history', {'chat': id, 'before': ?before, 'after': ?after, 'maxRows': maxRows}),
    );
  }

  @override
  Future<ChatSearchResult> search({
    required String text,
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async {
    if (_closed) throw const LinkFailure('chat unavailable');
    return ChatSearchResult.fromJson(
      await backend.request('chat.search', {
        'chat': id,
        'text': text,
        'scope': scope.name,
        'before': ?before,
        'maxHits': maxHits,
      }, _searchTimeout),
    );
  }

  @override
  Future<ChatImage?> image({required int offset, String? toolId, required int index}) async {
    if (_closed) throw const LinkFailure('chat unavailable');
    // Up to 40 chunks of 512 KiB; core applies a deadline to each chunk.
    final result = await backend.request('chat.image', {
      'chat': id,
      'offset': offset,
      'toolId': toolId,
      'index': index,
    }, backend.timeout * 40);
    final data = result['bytes'];
    if (data == null) return null;
    return ChatImage(
      mediaType: result['mediaType'] as String,
      bytes: data is Uint8List ? data : Uint8List.fromList((data as List).cast<int>()),
    );
  }

  @override
  Future<ChatModelsResult> models({required String session}) async {
    if (_closed) throw const LinkFailure('chat unavailable');
    return ChatModelsResult.fromJson(await backend.request('chat.models', {'chat': id, 'session': session}));
  }

  @override
  Future<void> close() async {
    if (_closed) return;
    _closed = true;
    backend._chats.remove(id);
    backend.send({'op': 'closeChat', 'chat': id});
    await _updates.close();
  }
}

class _ServiceChat {
  _ServiceChat(this.descriptor, this.feed, this.subscription);
  final JsonMap descriptor;
  final ChatFeed feed;
  final StreamSubscription<ChatUpdate> subscription;

  /// Never throws: whatever the server answers, the Chat is gone here, and
  /// the ones after it in a sync or attach are still reopened.
  Future<void> close() async {
    try {
      await subscription.cancel();
      await feed.close();
    } catch (_) {}
  }
}

/// Link-owning half; contains no plugin calls. Replacing a Link preserves the
/// interface's Chat identities and lets core handle subsequent SSH reconnects.
class LinkBridge {
  LinkBridge(this.send, {this.leaseDuration = const Duration(seconds: 45), this.onSessions});
  final Duration leaseDuration;

  /// Each whole listing the interface asked for (no agents, no limit): the
  /// titles that name sessions in notices come from it.
  final void Function(List<SessionRecord>)? onSessions;
  Timer? _lease;
  final void Function(JsonMap) send;
  Link? _link;
  Map<String, PaneTurns> _lastTurns = const {};
  final _subs = <StreamSubscription<Object?>>[];
  final _chats = <String, _ServiceChat>{};
  bool steps = false;
  String? _uploadClient;
  final _uploads = <String, Upload>{};

  Future<void> _cancelUploads({Link? owner}) async {
    final link = owner ?? _link;
    final uploads = _uploads.values.toList();
    _uploads.clear();
    await Future.wait(
      uploads.map((u) async {
        await u.cancel();
        // Completion can win the race with detaching the UI. Nobody owns this
        // unsent file now, so remove that successful upload as well.
        try {
          final path = await u.result;
          await link?.removeUpload(path);
        } catch (_) {}
      }),
    );
  }

  Future<void> _client(String? client) async {
    if (client == null || client == _uploadClient) return;
    _uploadClient = client;
    await _cancelUploads();
  }

  void _upload(JsonMap j) {
    final id = j['upload'] as String;
    try {
      final link = _link;
      if (link == null) throw const LinkFailure('connection lost');
      final p = jsonMap(j['params']);
      final upload = link.upload(
        localPath: p['localPath'] as String,
        name: p['name'] as String,
        day: p['day'] as String,
      );
      _uploads[id] = upload;
      final sub = upload.progress.listen((bytes) => send({'type': 'uploadProgress', 'upload': id, 'bytes': bytes}));
      upload.result
          .then<void>(
            (path) => send({'type': 'uploadDone', 'upload': id, 'path': path}),
            onError: (Object e) => send({'type': 'uploadFailed', 'upload': id, 'error': bridgeError(e)}),
          )
          .whenComplete(() {
            if (identical(_uploads[id], upload)) _uploads.remove(id);
            unawaited(sub.cancel());
          });
    } catch (e) {
      send({'type': 'uploadFailed', 'upload': id, 'error': bridgeError(e)});
    }
  }

  Future<void> attach(Link? link) async {
    final old = _link;
    _link = null;
    await _cancelUploads(owner: old);
    final descriptors = _chats.values.map((c) => c.descriptor).toList();
    for (final sub in _subs) {
      await sub.cancel();
    }
    _subs.clear();
    for (final chat in _chats.values) {
      await chat.close();
    }
    _chats.clear();
    _link = link;
    if (link != null) {
      link.setTurnSteps(steps);
      if (link.turns.isNotEmpty) _lastTurns = link.turns;
      _subs.add(
        link.turnsChanges.listen((turns) {
          _lastTurns = turns;
          send({'type': 'turns', 'turns': _turnsJson(turns)});
        }),
      );
      _subs.add(link.statuses.listen((s) => send({'type': 'status', 'status': s.toJson()})));
      _subs.add(link.snapshots.listen((s) => send({'type': 'snapshot', 'snapshot': s.toJson()})));
      _subs.add(
        link.shellJobs.listen((e) {
          if (identical(_link, link)) send({'type': 'shellJob', 'event': e.toJson()});
        }),
      );
      for (final d in descriptors) {
        _reopen(d);
      }
    }
    state();
  }

  void state() => send({
    'type': 'state',
    'status': (_link?.status ?? const LinkStatus(phase: LinkPhase.stopped)).toJson(),
    'snapshot': _link?.snapshot?.toJson(),
    'turns': _turnsJson(_lastTurns),
  });

  Future<void> receive(JsonMap j) async {
    final id = j['id'], op = j['op'];
    final shell = _shellOps.contains(op);
    try {
      final p = optionalMap(j['params']) ?? {};
      final link = _link;
      switch (op) {
        case 'upload':
          await _client(j['client'] as String?);
          _upload(j);
          return;
        case 'cancelUpload':
          await _uploads[j['upload']]?.cancel();
          return;
        case 'detach':
          if (j['client'] == _uploadClient) await _cancelUploads();
          return;
        case 'sync':
          await _client(j['client'] as String?);
          final wantedUploads = (j['uploads'] as List? ?? const []).cast<String>().toSet();
          for (final id in _uploads.keys.where((id) => !wantedUploads.contains(id)).toList()) {
            await _uploads.remove(id)?.cancel();
          }
          _steps(j['steps'] == true);
          state();
          final descriptors = jsonList(j['chats'], (v) => v);
          final wanted = descriptors.map((d) => d['chat']).toSet();
          for (final orphan in _chats.keys.where((id) => !wanted.contains(id)).toList()) {
            await _close(orphan);
          }
          for (final d in descriptors) {
            await _close(d['chat'] as String);
            _reopen(d);
          }
          return;
        case 'steps' || 'uiLease':
          _steps(j['on'] == true);
          return;
        case 'openChat':
          _open(j);
          return;
        case 'closeChat':
          await _close(j['chat'] as String);
          return;
      }
      if (link == null || link.status.phase != LinkPhase.online) throw const LinkFailure('chat unavailable');
      if (shell && p['onlineSince'] != link.status.onlineSince?.toIso8601String()) {
        throw const LinkFailure('connection changed');
      }
      final JsonMap result;
      switch (op) {
        case 'removeUpload':
          if (p.containsKey('hostKey') && p['hostKey'] != link.status.hostKey) {
            throw const LinkFailure('connection changed');
          }
          await link.removeUpload(p['path'] as String);
          result = {};
        case 'chat.prompt':
          result = (await link.chatPrompt(ChatPromptParams.fromJson(p))).toJson();
        case 'chat.ready':
          result = (await link.chatReady(ChatReadyParams.fromJson(p))).toJson();
        case 'chat.send':
          result = (await link.chatSend(ChatSendParams.fromJson(p))).toJson();
        case 'chat.model':
          result = (await link.chatModel(ChatModelParams.fromJson(p))).toJson();
        case 'chat.interrupt':
          result = (await link.chatInterrupt(ChatInterruptParams.fromJson(p))).toJson();
        case 'chat.sendNow':
          result = (await link.chatSendNow(ChatSendNowParams.fromJson(p))).toJson();
        case 'chat.withdraw':
          result = (await link.chatWithdraw(ChatWithdrawParams.fromJson(p))).toJson();
        case 'chat.keys':
          result = (await link.chatKeys(ChatKeysParams.fromJson(p))).toJson();
        case 'chat.fill':
          result = (await link.chatFill(ChatFillParams.fromJson(p))).toJson();
        case 'shell.run':
          try {
            result = (await link.shellRun(ShellRunParams.fromJson(p))).toJson();
          } on LinkFailure catch (e) {
            // RpcPeer can fail a sent request before Link publishes its new
            // phase. A preflight refusal from Link itself sent nothing.
            if (e.reason == 'chat unavailable') rethrow;
            throw const ShellRunInterrupted();
          }
        case 'shell.cancel':
          await link.shellCancel(ShellJobParams.fromJson(p));
          result = {};
        case 'shell.forward':
          result = (await link.shellForward(ShellJobParams.fromJson(p))).toJson();
        case 'shell.complete':
          result = (await link.shellComplete(ShellCompleteParams.fromJson(p))).toJson();
        case 'chat.files':
          result = (await link.chatFiles(ChatFilesParams.fromJson(p))).toJson();
        case 'launch.get':
          result = (await link.launchGet()).toJson();
        case 'launch.start':
          result = (await link.launchStart(LaunchStartParams.fromJson(p))).toJson();
        case 'tmux.killSession':
          await link.tmuxKillSession(TmuxKillSessionParams.fromJson(p));
          result = {};
        case 'sessions.list':
          final records = await link.sessionsList(
            SessionsListParams(
              agents: (p['agents'] as List?)?.cast<String>(),
              since: jsonTime(p['since']),
              limit: p['limit'] as int?,
              roots: optionalMap(p['roots'])?.map((k, v) => MapEntry(k, (v as List).cast<String>())),
            ),
          );
          if (p['agents'] == null && p['limit'] == null) onSessions?.call(records);
          result = {'sessions': records.map((s) => s.toJson()).toList()};
        case 'sessions.search':
          result = (await link.sessionsSearch(SessionsSearchParams.fromJson(p))).toJson();
        case 'chat.models':
          // Pi and OpenCode are read through their pane, not a subscription.
          if (p['agent'] != null) {
            result = (await link.chatModels(ChatModelsParams.fromJson(p))).toJson();
            break;
          }
          final chat = _chats[p['chat']];
          if (chat == null) throw const LinkFailure('chat unavailable');
          result = (await link.chatModels(
            ChatModelsParams(subscriptionId: chat.feed.subscriptionId, session: p['session'] as String),
          )).toJson();
        case 'chat.image':
          final chat = _chats[p['chat']];
          if (chat == null) throw const LinkFailure('chat unavailable');
          final image = await link.chatImage(
            ChatImageParams(
              subscriptionId: chat.feed.subscriptionId,
              offset: p['offset'] as int,
              toolId: p['toolId'] as String?,
              image: p['index'] as int,
            ),
          );
          result = image == null ? {} : {'mediaType': image.mediaType, 'bytes': image.bytes};
        case 'chat.history':
          final chat = _chats[p['chat']];
          if (chat == null) throw const LinkFailure('chat unavailable');
          result = (await chat.feed.history(
            before: p['before'] as int?,
            after: p['after'] as int?,
            maxRows: p['maxRows'] as int? ?? 200,
          )).toJson();
        case 'chat.search':
          final chat = _chats[p['chat']];
          if (chat == null) throw const LinkFailure('chat unavailable');
          result = (await chat.feed.search(
            text: p['text'] as String,
            scope: SearchScope.values.byName(p['scope'] as String? ?? SearchScope.conversation.name),
            before: p['before'] as int?,
            maxHits: p['maxHits'] as int? ?? 50,
          )).toJson();
        default:
          throw UnsupportedError('unknown operation');
      }
      if (id != null) send({'type': 'result', 'id': id, 'result': result});
    } catch (e) {
      if (id != null) {
        final error = shell
            ? switch (e) {
                RpcError() => {'kind': 'rpc', 'code': e.code},
                LinkFailure() => bridgeError(e),
                ShellRunInterrupted() => {'kind': 'shellRunInterrupted'},
                _ => {'kind': 'invalidReply'},
              }
            : bridgeError(e);
        send({'type': 'result', 'id': id, 'error': error});
      }
      if (op == 'openChat') send({'type': 'chatError', 'chat': j['chat'], 'error': bridgeError(e)});
    }
  }

  void _open(JsonMap d) {
    final link = _link, id = d['chat'] as String;
    if (link == null) throw const LinkFailure('chat unavailable');
    if (_chats.containsKey(id)) return;
    final feed = link.openChat(
      agent: d['agent'] as String,
      path: d['path'] as String? ?? '',
      maxRows: d['maxRows'] as int? ?? 200,
      session: d['session'] as String?,
      agentSessionId: d['agentSessionId'] as String?,
    );
    final sub = feed.updates.listen(
      (u) => send({'type': 'chat', 'chat': id, 'update': u.toJson()}),
      onError: (Object e) => send({'type': 'chatError', 'chat': id, 'error': bridgeError(e)}),
    );
    _chats[id] = _ServiceChat(d, feed, sub);
  }

  /// Opens [d] again, or tells the interface why not: sync and attach have no
  /// reply, and a Chat it shows must not wait for rows that will never come.
  /// The next sync once online opens it again, and its rows clear the error.
  void _reopen(JsonMap d) {
    try {
      _open(d);
    } catch (e) {
      send({'type': 'chatError', 'chat': d['chat'], 'error': bridgeError(e)});
    }
  }

  Future<void> _close(String id) async => _chats.remove(id)?.close();
  void _steps(bool on) {
    _lease?.cancel();
    steps = on;
    _link?.setTurnSteps(on);
    if (on) _lease = Timer(leaseDuration, () => _steps(false));
  }

  Future<void> dispose() async {
    _steps(false);
    await attach(null);
  }
}

JsonMap _turnsJson(Map<String, PaneTurns> turns) => turns.map((id, value) => MapEntry(id, value.toJson()));
