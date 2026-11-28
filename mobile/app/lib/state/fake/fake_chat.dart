import 'dart:async';
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../theme/palette.g.dart';
import '../chat.dart';
import '../models.dart' show AgentKind;
import 'fake_attachments.dart';

// The conversations' fixtures. Contents follow the
// design canvas (D2–D4, F1–F4) in the real shape of chat.rows (protocol
// §6.13), so the screenshots can be held against it.

/// The fixtures, by session id: the typical sessions of fake_sessions.dart,
/// and a few the chat tests add (`f2`, `empty`). Unknown ids are empty
/// conversations.
class FakeChats implements ChatSource {
  FakeChats(this.now, {this.olderAfter = const Duration(seconds: 1), this.steerDemo = false, this.reviewDemo = false});
  final DateTime now;
  final bool steerDemo;
  final bool reviewDemo;

  /// How long loading older rows takes; null holds it until
  /// [FakeChat.finishOlder] (the tests' screenshots of it).
  final Duration? olderAfter;

  /// Every handle opened, for the tests.
  final opened = <String, FakeChat>{};

  @override
  ChatHandle open(String sessionId) {
    final f = _Fixture(now);
    final chat = switch (sessionId) {
      r'$1' => FakeChat(f.waiting()),
      r'$2' => FakeChat(f.searchTags(), agents: f.searchAgents, model: f.opus, agentRows: f.subagentRows),
      r'$3' => FakeChat(f.longReply(), model: f.opus),
      r'$4' => FakeChat(
        f.codexRunning(),
        model: f.codex,
        steer: steerDemo ? Steer.ready : null,
        queue: steerDemo
            ? const ChatQueue(
                items: [
                  ChatQueueItem(text: '先别改测试', when: 'step'),
                  ChatQueueItem(text: '做完以后跑一遍 lint', when: 'turn', withdrawable: true),
                  ChatQueueItem(text: '再更新 CHANGELOG', when: 'turn', withdrawable: true),
                ],
              )
            : const ChatQueue(),
      ),
      r'$5' => FakeChat(const [], error: 'gone'),
      r'$6' => FakeChat(
        f.results(includeReview: reviewDemo),
        delegations: f.settledRounds(includeReview: reviewDemo),
        model: f.opus,
      ),
      r'$7' => FakeChat(f.older(), model: f.codex, older: f.olderStill(), olderAfter: olderAfter),
      'attach' => FakeChat(f.attached(), model: f.opus),
      'orch' => FakeChat(f.orchestrator(), model: f.orchestratorModel),
      'claude-recap' => FakeChat(f.claudeRecap(), model: f.opus, suggestion: '把筛选条件同步到 URL'),
      'codex-recap' => FakeChat(
        f.codexRecap(),
        model: f.codex,
        screenRecap: const ChatRecap(text: '标签筛选和测试已经补齐，多个标签现在可以同时生效。', next: '确认刷新后是否需要保留选中的标签。'),
        screenRecapAt: f.ago(const Duration(minutes: 2)),
      ),
      'f2' => FakeChat(
        f.delegating(),
        agents: f.exportAgents,
        delegations: f.workingRound,
        model: f.opus,
        agentRows: f.subagentRows,
      ),
      _ => FakeChat(const [], model: f.opus),
    };
    opened[sessionId] = chat;
    return chat;
  }

  /// Records opened by path, for the tests.
  final records = <String, FakeChat>{};

  @override
  ChatHandle openRecord({required AgentKind agent, required String path, String server = ''}) {
    final f = _Fixture(now);
    final chat = agent == AgentKind.codex
        ? FakeChat(f.codexRunning(), model: f.codex, readOnly: true)
        : FakeChat(f.searchTags(), agents: f.searchAgents, model: f.opus, readOnly: true);
    records[path] = chat;
    return chat;
  }
}

/// What a record opened by path holds in the fakes ([FakeChats.openRecord]).
List<ChatRow> fakeRecordRows(DateTime now, AgentKind agent) {
  final f = _Fixture(now);
  return agent == AgentKind.codex ? f.codexRunning() : f.searchTags();
}

/// The hits the server finds in [rows] (protocol §6.28): one a row, newest
/// first.
List<ChatSearchHit> fakeSearchRows(Iterable<ChatRow> rows, String text, SearchScope scope) {
  final sorted = rows.toList()
    ..sort((a, b) => a.offset != b.offset ? b.offset.compareTo(a.offset) : b.index.compareTo(a.index));
  final hits = <ChatSearchHit>[];
  final find = RegExp(RegExp.escape(text.trim()), caseSensitive: false, unicode: true);
  for (final r in sorted) {
    final fields = switch (r.kind) {
      'user' || 'text' => [r.text],
      'thinking' || 'toolResult' when scope == SearchScope.all => [r.text],
      'toolUse' when scope == SearchScope.all => [r.title, r.summary, r.text],
      _ => const <String?>[],
    };
    for (final field in fields) {
      final m = field == null ? null : find.firstMatch(field);
      if (m == null) continue;
      hits.add(fakeHit(r, field!, m.start, m.end));
      break;
    }
  }
  return hits;
}

class FakeChat extends ChangeNotifier implements ChatHandle {
  FakeChat(
    List<ChatRow> rows, {
    this.error,
    Map<String, Object?>? agents,
    Map<String, Object?>? delegations,
    Map<String, Object?>? model,
    this.older,
    List<List<ChatRow>>? earlier,
    this.olderAfter,
    this.agentRows,
    this.readOnly = false,
    this._steer,
    this._queue = const ChatQueue(),
    this._suggestion = '',
    this._screenRecap,
    this._screenRecapAt,
    this._mode,
  }) : earlier = [...?earlier],
       _codex = (model?['id'] as String? ?? '').startsWith('gpt-') {
    state.apply(ChatUpdate(reset: true, rows: rows, agents: agents, delegations: delegations, model: model));
  }

  @override
  final state = ChatState();

  @override
  ChatState get liveState => state;

  @override
  Object get conversationKey => this;

  @override
  Object? error;

  @override
  bool get opening => false;

  /// Rows chat.history would return next.
  List<ChatRow>? older;

  /// The pages after [older], the nearest first.
  final List<List<ChatRow>> earlier;

  /// How many times loading older rows began.
  int olderLoads = 0;
  final Duration? olderAfter;
  final List<ChatRow> Function(String agentId)? agentRows;
  Timer? olderTimer;

  bool closed = false;
  final bool readOnly, _codex;
  Steer? _steer;
  ChatQueue _queue;
  final String _suggestion;
  final ChatRecap? _screenRecap;
  final DateTime? _screenRecapAt;
  String? _mode;
  final _modelTimers = <Timer>[];

  @override
  Steer? get steer => closed || readOnly ? null : _steer;

  @override
  ChatQueue get queue => closed || readOnly ? const ChatQueue() : _queue;

  @override
  String get suggestion => closed || readOnly ? '' : _suggestion;

  @override
  ChatRecap? get screenRecap => !closed && !readOnly && _screenRecap?.text.isNotEmpty == true ? _screenRecap : null;

  @override
  DateTime? get screenRecapAt => screenRecap == null ? null : _screenRecapAt;

  @override
  String? get mode => closed || readOnly ? null : _mode;

  void setMode(String? mode) {
    if (_mode == mode) return;
    _mode = mode;
    notifyListeners();
  }

  /// For the tests: what the snapshot says of the chords, and the TUI's queue.
  void setSteer(Steer? steer) {
    _steer = steer;
    notifyListeners();
  }

  void setQueue(List<ChatQueueItem> items) => _updateQueue(items);

  /// What the page sent (and the attachments each carried) and how often
  /// it interrupted.
  final sent = <String>[];
  final sentAttachments = <List<String>>[];
  final sentWhen = <SendWhen?>[];

  @override
  final FakeAttachments attachments = FakeAttachments();

  /// What the next send answers.
  Sent nextSent = const Sent.ok();

  /// Holds sends until completed, for the screenshots of sending.
  Completer<void>? holdSends;
  int interrupts = 0;
  int sendNows = 0, withdrawals = 0;
  final agentsOpened = <String>[];

  /// The pictures asked for, by the call that read each (null: the user's).
  final imagesAsked = <String?>[];

  @override
  bool get hasOlder => older != null;

  @override
  bool loadingOlder = false;

  @override
  Object? olderError;

  @override
  void loadOlder() {
    if (older == null || loadingOlder) return;
    loadingOlder = true;
    olderError = null;
    olderLoads++;
    notifyListeners();
    if (olderAfter != null) olderTimer = Timer(olderAfter!, finishOlder);
  }

  /// The older rows arrive.
  void finishOlder() {
    final rows = older;
    if (rows == null || closed) return;
    older = earlier.isEmpty ? null : earlier.removeAt(0);
    loadingOlder = false;
    state.rows.insertAll(0, rows);
    notifyListeners();
  }

  /// The older rows do not come.
  void failOlder() {
    if (!loadingOlder || closed) return;
    olderTimer?.cancel();
    loadingOlder = false;
    olderError = 'history failed';
    notifyListeners();
  }

  @override
  Future<Uint8List?> image({required int offset, String? toolId, required int index}) {
    imagesAsked.add(toolId);
    return _shots[(offset, toolId, index)] ??= _shot(offset + index);
  }

  @override
  Future<Sent> send(String text, {List<String> attachments = const [], SendWhen? when}) async {
    if (when != null && attachments.isNotEmpty) return const Sent.not(NotSent.other);
    sent.add(text);
    sentAttachments.add(attachments);
    sentWhen.add(when);
    await holdSends?.future;
    if (when != null && nextSent.sent && steer == Steer.ready) {
      final item = ChatQueueItem(text: text, when: when.name, withdrawable: !_codex || when == SendWhen.turn);
      final items = [...queue.items];
      final firstFollowUp = when == SendWhen.step ? items.indexWhere((item) => item.when == 'turn') : -1;
      items.insert(firstFollowUp < 0 ? items.length : firstFollowUp, item);
      _updateQueue(items);
      return const Sent.ok(queued: true);
    }
    return nextSent;
  }

  void _updateQueue(List<ChatQueueItem> items) {
    _queue = ChatQueue(
      items: List.unmodifiable(items),
      sendNow: items.isNotEmpty && (!_codex || items.every((item) => item.when == 'step')),
    );
    notifyListeners();
  }

  @override
  Future<Sent> sendNow() async {
    sendNows++;
    if (closed || readOnly) return const Sent.not(NotSent.noAgent);
    if (!queue.sendNow) return const Sent.not(NotSent.empty);
    _updateQueue([]);
    return const Sent.ok();
  }

  @override
  Future<Withdrawal> withdraw() async {
    withdrawals++;
    if (closed || readOnly) return const Withdrawal(texts: [], left: false);
    final texts = [
      for (final item in queue.items)
        if (item.withdrawable) item.text,
    ];
    if (texts.isEmpty) return const Withdrawal(texts: [], left: false, reason: NotSent.empty);
    _updateQueue([
      for (final item in queue.items)
        if (!item.withdrawable) item,
    ]);
    return Withdrawal(texts: List.unmodifiable(texts), left: false);
  }

  @override
  Future<Sent> interrupt() async {
    interrupts++;
    return const Sent.ok();
  }

  @override
  Future<ModelCatalog> models() async =>
      closed || readOnly ? ModelCatalog.empty : (_codex ? _codexCatalog : claudeCatalog);

  @override
  ModelConflict? modelConflict;

  @override
  Future<ModelSent> switchModel(ModelChange change) async {
    if (closed || readOnly) return const ModelSent(Sent.not(NotSent.other));
    final conflict = modelConflict;
    if (change.binding != null) {
      // Only OpenCode's adoption is a live switch here (ADR-0080).
      if (conflict == null || change != conflict.adopt) return const ModelSent(Sent.not(NotSent.modelConflict));
      modelConflict = null;
      state.apply(ChatUpdate(model: {'id': conflict.model, 'name': ?conflict.name, 'effort': ?conflict.effort}));
      notifyListeners();
      return const ModelSent(Sent.ok());
    }
    final String command;
    final JsonMap model;
    if (_codex) {
      final option = _codexCatalog.models.where((m) => m.id == change.model).firstOrNull;
      final speed = change.speed;
      if (option == null ||
          !option.efforts.contains(change.effort) ||
          change.ultracode != null ||
          change.fast != null ||
          (speed != null && speed != 'standard' && !option.tiers.contains(speed))) {
        return const ModelSent(Sent.not(NotSent.other));
      }
      command = '/model ${change.model} --reasoning=${change.effort}${speed == null ? '' : ' --speed=$speed'}';
      model = {'id': change.model, 'effort': change.effort, 'speed': ?speed};
    } else {
      if (change.speed != null || [change.model, change.effort, change.ultracode, change.fast].nonNulls.length != 1) {
        return const ModelSent(Sent.not(NotSent.other));
      }
      if (change.model != null) {
        final target = switch (change.model) {
          'default' || 'opus' => ('claude-opus-5-5', 'Opus 5.5'),
          'fable' => ('claude-fable-5-2', 'Fable 5.2'),
          'sonnet' => ('claude-sonnet-5-5', 'Sonnet 5.5'),
          'haiku' => ('claude-haiku-5-5', 'Haiku 5.5'),
          _ => null,
        };
        if (target == null) return const ModelSent(Sent.not(NotSent.other));
        command = '/model ${change.model}';
        model = {'id': target.$1, 'name': target.$2};
      } else if (change.effort != null) {
        if (change.effort != 'auto' && !claudeCatalog.efforts.contains(change.effort)) {
          return const ModelSent(Sent.not(NotSent.other));
        }
        command = '/effort ${change.effort}';
        model = {'effort': change.effort};
      } else if (change.fast != null) {
        command = '/fast ${change.fast! ? 'on' : 'off'}';
        model = {'speed': change.fast! ? 'fast' : 'standard'};
      } else {
        command = '/effort ultracode ${change.ultracode! ? 'on' : 'off'}';
        model = {'ultracode': change.ultracode};
      }
    }
    late final Timer timer;
    timer = Timer(const Duration(milliseconds: 800), () {
      _modelTimers.remove(timer);
      if (closed) return;
      state.apply(
        ChatUpdate(
          model: model,
          rows: _codex
              ? const []
              : [
                  ChatRow(
                    offset: state.rows.fold<int>(0, (max, row) => row.offset > max ? row.offset : max) + 700,
                    kind: 'user',
                    at: DateTime.now(),
                    text: command,
                  ),
                ],
        ),
      );
      notifyListeners();
    });
    _modelTimers.add(timer);
    return ModelSent(const Sent.ok(), command: command);
  }

  @override
  Object get epoch => this;

  @override
  bool get searchable => error == null;

  /// What the page searched for, and with which scope.
  final searches = <(String, SearchScope, int?)>[];

  /// Holds searches until completed, for the screenshots of searching.
  Completer<void>? holdSearches;

  /// Every row there is: the older pages, then those held.
  List<ChatRow> get _allRows => [for (final page in earlier.reversed) ...page, ...?older, ...state.rows];

  @override
  Future<ChatSearchResult> search(
    String text, {
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async {
    searches.add((text, scope, before));
    await holdSearches?.future;
    final rows = _allRows.where((r) => before == null || r.offset < before).toList();
    final hits = fakeSearchRows(rows, text, scope);
    final end = rows.isEmpty ? 0 : rows.fold<int>(0, (n, r) => r.offset >= n ? r.offset + 1 : n);
    if (hits.length <= maxHits) return ChatSearchResult(hits: hits, start: 0, end: end);
    return ChatSearchResult(hits: hits.take(maxHits).toList(), start: hits[maxHits - 1].offset, end: end);
  }

  @override
  Future<bool> reveal(int offset, int index) async {
    bool held() => state.rows.any((r) => r.offset == offset && r.index == index);
    while (!held() && older != null) {
      olderTimer?.cancel();
      loadingOlder = true;
      finishOlder();
    }
    return held();
  }

  @override
  bool get windowed => false;
  @override
  bool get loadingNewer => false;
  @override
  Object? get newerError => null;
  @override
  void loadNewer() {}
  @override
  void toLatest() {}

  @override
  ChatHandle? openAgent(String agentId) {
    agentsOpened.add(agentId);
    final rows = agentRows?.call(agentId);
    return rows == null ? null : FakeChat(rows, readOnly: true);
  }

  @override
  void close() {
    closed = true;
    olderTimer?.cancel();
    for (final timer in _modelTimers) {
      timer.cancel();
    }
    _modelTimers.clear();
  }
}

const _codexCatalog = ModelCatalog(
  models: [
    ModelOption(
      id: 'gpt-6.1-sol',
      name: 'GPT-6.1-Sol',
      efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'],
      defaultEffort: 'high',
      tiers: ['priority', 'ultrafast'],
    ),
    ModelOption(
      id: 'gpt-6.1-terra',
      name: 'GPT-6.1-Terra',
      efforts: ['low', 'medium', 'high', 'xhigh'],
      defaultEffort: 'medium',
    ),
    ModelOption(
      id: 'gpt-6-astra',
      name: 'GPT-6-Astra',
      efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'],
      defaultEffort: 'high',
      tiers: ['priority'],
    ),
    ModelOption(
      id: 'gpt-6-luna',
      name: 'GPT-6-Luna',
      efforts: ['minimal', 'low', 'medium', 'high'],
      defaultEffort: 'low',
    ),
  ],
);

final _shots = <(int, String?, int), Future<Uint8List?>>{};

/// A made-up screenshot of a web page: a header, lines of text, a button.
Future<Uint8List?> _shot(int seed) async {
  const w = 640.0, h = 400.0;
  final p = Palette.light;
  final rec = ui.PictureRecorder();
  final c = ui.Canvas(rec);
  ui.Paint fill(ui.Color color) => ui.Paint()..color = color;
  c.drawRect(const ui.Rect.fromLTWH(0, 0, w, h), fill(p.overlay));
  c.drawRect(const ui.Rect.fromLTWH(0, 0, w, 56), fill(p.raised));
  c.drawRRect(ui.RRect.fromLTRBR(24, 20, 140, 36, const ui.Radius.circular(8)), fill(p.border));
  c.drawRRect(ui.RRect.fromLTRBR(w - 140, 14, w - 24, 42, const ui.Radius.circular(14)), fill(p.text));
  for (var i = 0; i < 6; i++) {
    final width = 360.0 + ((seed * 37 + i * 53) % 200);
    c.drawRRect(
      ui.RRect.fromLTRBR(24, 84.0 + i * 36, 24 + width, 100.0 + i * 36, const ui.Radius.circular(8)),
      fill(p.base),
    );
  }
  if (seed.isOdd) {
    c.drawRRect(ui.RRect.fromLTRBR(160, 310, 480, 370, const ui.Radius.circular(12)), fill(p.stage));
    c.drawCircle(const ui.Offset(190, 340), 9, fill(p.success));
    c.drawRRect(ui.RRect.fromLTRBR(212, 334, 440, 346, const ui.Radius.circular(6)), fill(p.border));
  }
  final image = await rec.endRecording().toImage(w.toInt(), h.toInt());
  final data = await image.toByteData(format: ui.ImageByteFormat.png);
  image.dispose();
  return data?.buffer.asUint8List();
}

/// Builds rows the way chat.rows sends them: offsets go up, fields as the
/// protocol names them.
class _Fixture {
  _Fixture(this.now);
  final DateTime now;
  var _offset = 1000;

  ChatRow row(String kind, DateTime? at, Map<String, Object?> fields) {
    _offset += 700;
    return ChatRow.fromJson({'offset': _offset, 'kind': kind, 'at': ?at?.toUtc().toIso8601String(), ...fields});
  }

  DateTime t(int h, int m, [int s = 0]) => DateTime(now.year, now.month, now.day, h, m, s);
  DateTime ago(Duration d) => now.subtract(d);

  ChatRow user(DateTime at, String text, {int images = 0}) =>
      row('user', at, {'text': text, if (images > 0) 'images': images});
  ChatRow text(DateTime at, String text) => row('text', at, {'text': text});
  ChatRow thinking(DateTime at, String text, int ms) => row('thinking', at, {'text': text, 'durationMs': ms});
  ChatRow use(
    DateTime at,
    String id,
    String tool,
    String summary, {
    String? text,
    String? title,
    Map<String, Object?> extra = const {},
  }) => row('toolUse', at, {
    'toolId': id,
    'tool': tool,
    'summary': summary,
    'text': text ?? summary,
    'title': ?title,
    ...extra,
  });
  ChatRow result(
    DateTime at,
    String id,
    String text, {
    bool error = false,
    int? added,
    int? removed,
    int images = 0,
    String? ref,
    String? patch,
  }) => row('toolResult', at, {
    'toolId': id,
    'text': text,
    'error': error,
    'added': ?added,
    'removed': ?removed,
    if (images > 0) 'images': images,
    'ref': ?ref,
    'patch': ?patch,
  });
  ChatRow notice(DateTime? at, String notice, {String? text, Map<String, Object?> extra = const {}}) =>
      row('notice', at, {'notice': notice, 'text': ?text, ...extra});
  ChatRow turnEnd(DateTime at, int ms) => notice(at, 'turnEnd', extra: {'durationMs': ms});

  String _lines(int n, String Function(int) line) => [for (var i = 1; i <= n; i++) line(i)].join('\n');

  final opus = const <String, Object?>{'id': 'claude-opus-5-5', 'name': 'Opus 5.5', 'effort': 'high'};
  final codex = const <String, Object?>{'id': 'gpt-6-astra', 'effort': 'high', 'speed': 'standard'};

  final orchestratorModel = const <String, Object?>{'id': 'orchestrator', 'name': 'Orchestrator'};

  static const web = '/home/u/atlas/web';
  static const api = '/home/u/atlas/api';

  // D2, D3: a turn done, the next one reading.
  List<ChatRow> searchTags() => [
    user(t(13, 58, 56), '搜索结果页的标签筛选有时候不生效：选中两个标签后，列表还是显示全部结果，刷新一下才对。帮我看看。'),
    thinking(t(13, 59, 0), '先确认选中的标签存在哪里，再看第二次选择为什么不触发更新。', 6000),
    use(t(13, 59, 8), 'toolu_r1', 'Read', '$web/src/search/useTagFilter.ts'),
    result(t(13, 59, 9), 'toolu_r1', _lines(84, (i) => '$i\tline $i')),
    use(t(13, 59, 15), 'toolu_g1', 'Grep', '"selectedTags" in src/'),
    result(t(13, 59, 16), 'toolu_g1', _lines(7, (i) => 'src/search/file$i.ts:$i: selectedTags')),
    use(t(13, 59, 30), 'toolu_e1', 'Edit', '$web/src/search/useTagFilter.ts'),
    result(
      t(13, 59, 31),
      'toolu_e1',
      'Updated',
      added: 1,
      removed: 1,
      patch: '@@ -12,1 +12,1 @@\n-  const selected = useRef<string[]>([]);\n+  const [selected, setSelected] = useState<string[]>([]);',
    ),
    use(t(13, 59, 45), 'toolu_e2', 'Edit', '$web/src/search/useTagFilter.test.ts'),
    result(t(13, 59, 46), 'toolu_e2', 'Updated', added: 9, removed: 0),
    use(t(14, 0, 0), 'toolu_b1', 'Bash', 'pnpm test search', title: 'Run the search tests'),
    result(
      t(14, 0, 10),
      'toolu_b1',
      'PASS src/search/useTagFilter.test.ts\nPASS src/search/SearchPage.test.tsx\nTests  14 passed (14)\nTime   2.31 s',
    ),
    text(
      t(14, 0, 28),
      '修好了，搜索相关的 14 个测试都通过。\n\n'
      '- **原因**：`useTagFilter` 把选中的标签放在 ref 里，第二次选择不触发重渲染。\n'
      '- **改法**：换成 state，补了同时选中两个标签的用例。',
    ),
    turnEnd(t(14, 0, 30), 94000),
    user(t(14, 18, 30), '再把筛选条件同步到 URL，刷新和分享链接都要保得住。'),
    use(t(14, 18, 40), 'toolu_a1', 'Agent', '找出所有读 query 参数的地方', title: '找出所有读 query 参数的地方'),
    result(t(14, 19, 21), 'toolu_a1', 'src/router/query.ts 和 src/search/SearchPage.tsx 读 query 参数。'),
    text(t(14, 19, 23), '读 query 参数的只有两处：`src/router/query.ts` 和 `SearchPage.tsx`。先看现成的解析函数，再决定筛选条件怎么并进去。'),
    use(t(14, 19, 25), 'toolu_r2', 'Read', '$web/src/router/query.ts'),
    result(t(14, 19, 26), 'toolu_r2', _lines(120, (i) => '$i\tline $i')),
    use(ago(const Duration(seconds: 12)), 'toolu_r3', 'Read', '$web/src/search/SearchPage.tsx'),
  ];

  /// agy's Orchestrator at work (ADR-0112): the execution model hands back
  /// with its report, the planning model hands a plan back, and a review comes
  /// due again, agy writing it without the report.
  List<ChatRow> orchestrator() {
    const report =
        '进度汇报：\n\n1. **已完成**：worktree 列表和 `phroura worktree add`，`go test ./internal/helper` 通过。\n2. **剩下**：新建对话框。';
    const plan = '按计划进行。接着做新建对话框：\n\n1. 在 `internal/ui/view` 加对话框。\n2. 跑界面测试。';
    return [
      user(t(14, 15, 0), '给 worktree 加上新建对话框。'),
      use(
        t(14, 15, 10),
        's3',
        'run_command',
        'go test ./internal/helper',
        text: 'CommandLine: go test ./internal/helper',
      ),
      result(t(14, 15, 40), 's3', 'ok  phroura/internal/helper  31.2s'),
      use(t(14, 16, 0), 's5', 'enter_plan_mode', '', text: 'reason: $report'),
      result(t(14, 16, 0), 's5', 'Entered plan mode.'),
      notice(t(14, 16, 5), 'toPlanner', text: report),
      use(t(14, 16, 20), 's8', 'read_file', '$web/internal/ui/view/worktrees.go'),
      result(t(14, 16, 21), 's8', _lines(80, (i) => '$i\tline $i')),
      use(t(14, 17, 0), 's10', 'exit_plan_mode', '', text: 'plan: $plan'),
      result(t(14, 17, 0), 's10', 'Exited plan mode.'),
      notice(t(14, 17, 5), 'toExecutor', text: plan),
      use(t(14, 17, 30), 's13', 'write_to_file', '$web/internal/ui/view/worktreedialog.go'),
      result(t(14, 17, 31), 's13', 'Created file.'),
      notice(ago(const Duration(seconds: 8)), 'toPlanner'),
    ];
  }

  Map<String, Object?> get searchAgents => {
    'subagents': [
      {
        'id': 'a1f0c2',
        'toolId': 'toolu_a1',
        'type': 'Explore',
        'label': '找出所有读 query 参数的地方',
        'model': 'haiku',
        'state': 'done',
      },
    ],
  };

  /// A subagent's own transcript.
  List<ChatRow> subagentRows(String id) {
    final f = _Fixture(now);
    return [
      f.user(t(14, 18, 40), '找出所有读 query 参数的地方，列出文件和行号，不要改代码。'),
      f.use(t(14, 18, 44), 'toolu_x1', 'Grep', 'useSearchParams|URLSearchParams in src/'),
      f.result(t(14, 18, 45), 'toolu_x1', 'src/router/query.ts:8\nsrc/search/SearchPage.tsx:31'),
      f.use(t(14, 18, 50), 'toolu_x2', 'Read', '$web/src/router/query.ts'),
      f.result(t(14, 18, 51), 'toolu_x2', _lines(40, (i) => '$i\tline $i')),
      f.text(
        t(14, 19, 20),
        '两处读 query 参数：\n\n- `src/router/query.ts:8`：`parseQuery`\n- `src/search/SearchPage.tsx:31`：直接用 `useSearchParams`',
      ),
    ];
  }

  // D4: the turn asks a question.
  List<ChatRow> waiting() => [
    user(t(14, 15, 30), '订单列表加上分页，默认每页 50 条。前端的表格组件已经支持翻页了。'),
    for (var i = 0; i < 6; i++) ...[
      use(t(14, 15, 40 + i * 2), 'toolu_w$i', 'Read', '$api/internal/orders/file$i.go'),
      result(t(14, 15, 41 + i * 2), 'toolu_w$i', _lines(60, (n) => '$n\tline')),
    ],
    use(t(14, 16, 10), 'toolu_wg1', 'Grep', 'ListOrders in internal/'),
    result(t(14, 16, 11), 'toolu_wg1', 'internal/orders/handler.go:20'),
    use(t(14, 16, 20), 'toolu_wg2', 'Grep', 'Paginate in web/src/'),
    result(t(14, 16, 21), 'toolu_wg2', 'web/src/table/Table.tsx:44'),
    text(t(14, 17, 38), '`GET /orders` 现在一次返回全部订单，生产库里有 4.1 万条。两种做法都接得上前端的表格，区别在翻页期间数据有变动时的表现，所以先问一下。'),
    use(t(14, 17, 40), 'toolu_q1', 'AskUserQuestion', '分页用哪种方式？'),
  ];

  // ADR-0055 §5: messages that carried pictures, with words and without.
  List<ChatRow> attached() => [
    user(t(13, 50), '登录页在手机上按钮被键盘挡住了，截了两张图。', images: 2),
    use(t(13, 50, 20), 'toolu_a1', 'Read', '$web/src/pages/Login.tsx'),
    result(t(13, 50, 21), 'toolu_a1', _lines(80, (i) => '$i\tline')),
    text(t(13, 51, 30), '键盘弹起时表单没有跟着上移：外层容器是 `height: 100vh`，改成 `100dvh` 并让按钮区 `position: sticky` 就好。'),
    user(t(14, 2), '', images: 5),
    text(t(14, 2, 40), '五张都看过了，iOS 和安卓上按钮都露出来了。'),
    turnEnd(t(14, 2, 41), 41000),
  ];

  // F1: a long reply with a heading, code and a wide table; a later turn
  // under it.
  List<ChatRow> longReply() => [
    user(t(13, 30), '导出订单的接口太吃内存了，看看怎么改。'),
    use(t(13, 30, 20), 'toolu_l1', 'Read', '$api/internal/export/handler.go'),
    result(t(13, 30, 21), 'toolu_l1', _lines(140, (i) => '$i\tline')),
    use(t(13, 31, 0), 'toolu_l2', 'Edit', '$api/internal/export/handler.go'),
    result(t(13, 31, 1), 'toolu_l2', 'Updated', added: 38, removed: 21),
    use(t(13, 32, 0), 'toolu_l3', 'Bash', 'go test ./internal/export/...'),
    result(t(13, 32, 30), 'toolu_l3', 'ok  \tatlas/internal/export\t3.1s'),
    text(
      t(13, 33, 10),
      '导出现在一次把全部订单读进内存，4.1 万条时峰值 380 MB，所以换成边读边写。\n\n'
      '### 导出接口的改法\n\n'
      '新增 `GET /orders/export`，按游标每次读 500 条，读一批写一批，内存和订单数无关。\n\n'
      '```go internal/export/handler.go\n'
      'func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {\n'
      '    w.Header().Set("Content-Type", "text/csv; charset=utf-8")\n'
      '    cw := csv.NewWriter(w)\n'
      '    for page := range h.store.OrdersAfter(r.Context(), cursorFrom(r), 500) {\n'
      '        for _, o := range page {\n'
      '            cw.Write([]string{o.ID, o.CreatedAt.Format(time.RFC3339), o.Total.String()})\n'
      '        }\n'
      '        cw.Flush()\n'
      '    }\n'
      '}\n'
      '```\n\n'
      '三种做法的对比：\n\n'
      '| 做法 | 内存 | 首字节 | 断点续传 | 备注 |\n'
      '|---|---|---|---|---|\n'
      '| 一次读完 | `O(n)` | 慢 | 不能 | 4.1 万条时 380 MB |\n'
      '| 游标分批 | `O(批)` | 快 | 能 | 这次用的 |\n'
      '| 后台生成文件 | `O(批)` | 要等 | 能 | 要定期清理 |\n\n'
      '细节见 [Go 的 csv 包](https://pkg.go.dev/encoding/csv)。',
    ),
    turnEnd(t(13, 33, 12), 192000),
    user(t(14, 2), '好，提交吧。'),
    use(t(14, 2, 10), 'toolu_l4', 'Bash', 'git commit -am "export: stream orders"'),
    result(t(14, 2, 11), 'toolu_l4', '[main 4f2a1c9] export: stream orders'),
    text(t(14, 2, 15), '提交了：`4f2a1c9`。'),
    turnEnd(t(14, 2, 16), 16000),
  ];

  // Codex, running a command.
  List<ChatRow> codexRunning() => [
    user(t(14, 15), '给种子数据补上 tags 字段，然后跑一遍 seed 的测试。'),
    use(t(14, 15, 20), 'call_c1', 'apply_patch', '$api/seed/orders.json', extra: {'nested': true}),
    result(t(14, 15, 21), 'call_c1', '', added: 42, removed: 0),
    text(t(14, 15, 25), '补好了，接着跑测试。'),
    use(
      ago(const Duration(minutes: 4, seconds: 31)),
      'call_c2',
      'exec_command',
      'go test ./seed/...',
      extra: {'command': true},
    ),
  ];

  List<ChatRow> claudeRecap() => [
    user(ago(const Duration(minutes: 10)), '搜索结果页需要支持多个标签同时筛选。'),
    text(ago(const Duration(minutes: 9)), '已修复标签筛选，选择多个标签后列表会立即更新。'),
    turnEnd(ago(const Duration(minutes: 9)), 24000),
    notice(ago(const Duration(minutes: 2)), 'recap', text: '搜索页的多标签筛选已经修好，回归测试也通过了。现在刷新页面会清空筛选条件。'),
  ];

  List<ChatRow> codexRecap() => [
    user(ago(const Duration(minutes: 40)), '把标签筛选的逻辑和测试都补齐。'),
    text(ago(const Duration(minutes: 38)), '已补上多个标签的筛选逻辑，相关测试通过。'),
    turnEnd(ago(const Duration(minutes: 38)), 48000),
  ];

  // F2: a subagent finished and one running, a workflow, a delegated round
  // that the parent waits on.
  List<ChatRow> delegating() => [
    user(t(14, 10), '订单导出拆一下：先摸清现有调用方，实现交给 Codex，评审交给工作流。'),
    for (var i = 0; i < 3; i++) ...[
      use(t(14, 10, 10 + i), 'toolu_d$i', 'Read', '$api/internal/export/part$i.go'),
      result(t(14, 10, 11 + i), 'toolu_d$i', _lines(50, (n) => '$n\tline')),
    ],
    use(t(14, 10, 30), 'toolu_da1', 'Agent', '找出所有调用导出接口的地方'),
    use(t(14, 10, 31), 'toolu_da2', 'Agent', '梳理 export 包的依赖'),
    result(t(14, 11, 12), 'toolu_da1', 'internal/admin/menu.go、cmd/export/main.go 调用了导出接口。'),
    use(t(14, 11, 20), 'toolu_dw', 'Workflow', 'review-export'),
    result(t(14, 11, 21), 'toolu_dw', 'Workflow launched in background.', ref: 'wf_77a1c0-12'),
    use(t(14, 15, 40), 'toolu_dd', 'Bash', 'phroura delegate orders-export --preset codex/impl --brief brief.md'),
    result(t(14, 15, 41), 'toolu_dd', 'Command running in background with ID: bq7k2m1.', ref: 'bq7k2m1'),
    use(t(14, 15, 50), 'toolu_daw', 'Bash', 'phroura await orders-export'),
  ];

  Map<String, Object?> get exportAgents => {
    'subagents': [
      {
        'id': 'b11a',
        'toolId': 'toolu_da1',
        'type': 'Explore',
        'label': '找出所有调用导出接口的地方',
        'model': 'haiku',
        'state': 'done',
      },
      {
        'id': 'b22b',
        'toolId': 'toolu_da2',
        'type': 'Explore',
        'label': '梳理 export 包的依赖',
        'model': 'haiku',
        'state': 'running',
      },
    ],
    'workflows': [
      {
        'run': 'wf_77a1c0-12',
        'name': 'review-export',
        'summary': '从正确性、性能两个角度评审导出',
        'state': 'running',
        'phases': ['收集', '评审'],
        'agents': [
          {'id': 'c1', 'label': '调用方', 'phase': '收集', 'model': 'haiku', 'state': 'done'},
          {'id': 'c2', 'label': '基准', 'phase': '收集', 'model': 'haiku', 'state': 'done'},
          {'id': 'r1', 'label': '正确性', 'phase': '评审', 'model': 'opus', 'state': 'running'},
          {'id': 'r2', 'label': '性能', 'phase': '评审', 'model': 'sonnet', 'state': 'running'},
        ],
      },
    ],
  };

  Map<String, Object?> _round({required bool settled}) => {
    'id': 'sp_5c1e9a04b7d2',
    'name': 'orders-export',
    'round': 1,
    'task': 'bq7k2m1',
    'reported': ?(settled ? 'bq7k2m1' : null),
    'kind': 'codex',
    'preset': 'impl',
    'model': 'gpt-6.1-sol',
    'effort': 'high',
    'mode': 'tui',
    'session': 'ph-atlas-api-3',
    'cwd': api,
    'writes': ['internal/export/', 'cmd/export/'],
    'checks': ['go test ./internal/export/...'],
    'brief': '# orders-export\n把订单导出改成按游标分批读、边读边写 CSV；列和顺序保持不变，补一个 4.1 万条的基准测试。\n',
    'verdict': settled ? 'done' : 'working',
    'startedAt': (settled ? t(13, 40) : ago(const Duration(minutes: 4, seconds: 12))).toUtc().toIso8601String(),
    'settledAt': ?(settled ? t(13, 51, 2).toUtc().toIso8601String() : null),
    'seconds': settled ? 662 : 252,
    if (settled) ...{
      'claim': {'status': 'done', 'summary': '导出改成游标分批，列和顺序没变；基准测试 4.1 万条峰值 22 MB，原来是 380 MB。'},
      'checkResults': [
        {
          'cmd': 'go test ./internal/export/...',
          'exit': 0,
          'seconds': 21.4,
          'timedOut': false,
          'tail': 'ok  \tatlas/internal/export\t21.4s',
        },
      ],
      'changes': {
        'files': [
          {'path': 'internal/export/handler.go', 'status': 'M', 'added': 96, 'deleted': 31},
          {'path': 'internal/export/cursor.go', 'status': 'A', 'added': 54, 'deleted': 0},
          {'path': 'internal/export/handler_test.go', 'status': 'M', 'added': 30, 'deleted': 9},
          {'path': 'cmd/export/main.go', 'status': 'M', 'added': 6, 'deleted': 0},
        ],
        'dirtyAtStart': 0,
      },
    },
  };

  Map<String, Object?> get workingRound => {
    'rounds': [_round(settled: false)],
  };
  Map<String, Object?> settledRounds({required bool includeReview}) => {
    'rounds': [_round(settled: true), if (includeReview) ..._reviewRounds],
  };

  Map<String, Object?> _tagRound(String id, String name, String task, DateTime start, DateTime end) => {
    'id': id,
    'name': name,
    'round': 1,
    'task': task,
    'reported': 'b-tags-review',
    'kind': 'codex',
    'model': 'gpt-6.1-sol',
    'verdict': 'done',
    'startedAt': start.toUtc().toIso8601String(),
    'settledAt': end.toUtc().toIso8601String(),
    'seconds': end.difference(start).inSeconds,
  };

  List<Map<String, Object?>> get _reviewRounds => [
    {
      ..._tagRound('sp_7c5bc376554e', 'search-tags', 'b-search-tags', t(14, 1), t(14, 9)),
      'preset': 'impl',
      'reviewedBy': 'tags-review',
      'checks': ['go test ./internal/search/...', 'go vet ./internal/search/...'],
      'checkResults': [
        {'cmd': 'go test ./internal/search/...', 'exit': 0, 'seconds': 3.2},
        {'cmd': 'go vet ./internal/search/...', 'exit': 0, 'seconds': 1.1},
      ],
    },
    {
      ..._tagRound('sp_3cfe5447c05a', 'seed-tags', 'b-seed-tags', t(14, 1, 5), t(14, 7)),
      'preset': 'impl',
      'reviewedBy': 'tags-review',
    },
    {
      ..._tagRound('sp_14088595da9b', 'tags-review', 'b-tags-review', t(14, 10), t(14, 17)),
      'preset': 'audit',
      'reviews': ['search-tags', 'seed-tags'],
      'review': {
        'verdict': 'fix',
        'blocks': [
          {'name': 'search-tags', 'verdict': 'fix', 'findings': 2},
          {'name': 'seed-tags', 'verdict': 'pass', 'findings': 0},
        ],
        'cross': 0,
        'integration': {
          'applied': ['search-tags', 'seed-tags'],
        },
        'gates': [
          {'name': 'verdict', 'ok': true},
          {'name': 'trees', 'ok': true},
          {'name': 'integration', 'ok': true},
        ],
      },
    },
  ];

  // F3: a delegated round's result heads a turn with two screenshots; the
  // next turn stops on an API error.
  List<ChatRow> results({required bool includeReview}) => [
    notice(
      t(13, 51, 5),
      'task',
      text: 'Background command "Delegate orders-export" completed (exit code 0)',
      extra: {
        'toolId': 'toolu_dd',
        'ref': 'bq7k2m1',
        'task': {'status': 'completed'},
      },
    ),
    use(t(13, 51, 20), 'toolu_f1', 'Bash', 'curl -s staging/orders/export -o /tmp/orders.csv'),
    result(t(13, 51, 29), 'toolu_f1', ''),
    use(t(13, 51, 40), 'toolu_f2', 'Read', '$api/shots/export-button.png'),
    result(t(13, 51, 41), 'toolu_f2', '[image]', images: 1),
    use(t(13, 51, 50), 'toolu_f3', 'Read', '$api/shots/download-done.png'),
    result(t(13, 51, 51), 'toolu_f3', '[image]', images: 1),
    text(t(13, 52, 10), '导出在 staging 上跑通了：4.1 万条 9 秒下完，内存平稳。截图是导出按钮和下载完成的提示。'),
    turnEnd(t(13, 52, 12), 67000),
    user(t(13, 55), '再把导出加进后台的菜单'),
    use(t(13, 55, 10), 'toolu_f4', 'Read', '$api/internal/admin/menu.go'),
    result(t(13, 55, 11), 'toolu_f4', _lines(80, (i) => '$i\tline')),
    use(t(13, 55, 20), 'toolu_f5', 'Read', '$api/internal/admin/routes.go'),
    result(t(13, 55, 21), 'toolu_f5', _lines(64, (i) => '$i\tline')),
    notice(t(13, 56), 'apiError', text: 'API 错误 529 · Overloaded'),
    if (includeReview) ...[
      user(t(14, 0), '把搜索和种子数据的标签改动分两块做，合起来复核一次。'),
      use(t(14, 0, 20), 'toolu_tags_search', 'Bash', 'phroura delegate search-tags'),
      result(t(14, 0, 21), 'toolu_tags_search', '', ref: 'b-search-tags'),
      use(t(14, 0, 30), 'toolu_tags_seed', 'Bash', 'phroura delegate seed-tags'),
      result(t(14, 0, 31), 'toolu_tags_seed', '', ref: 'b-seed-tags'),
      use(t(14, 0, 40), 'toolu_tags_review', 'Bash', 'phroura delegate --review tags-review'),
      result(t(14, 0, 41), 'toolu_tags_review', '', ref: 'b-tags-review'),
      text(t(14, 0, 45), '两块已派出，等它们结束后开始复核。'),
      turnEnd(t(14, 0, 46), 46000),
      notice(
        t(14, 17, 5),
        'task',
        text: 'Background command "Review tags-review" completed (exit code 0)',
        extra: {
          'toolId': 'toolu_tags_review',
          'ref': 'b-tags-review',
          'task': {'status': 'completed'},
        },
      ),
      text(t(14, 17, 10), '种子数据这块通过了。搜索这块还有两处要修。'),
      turnEnd(t(14, 17, 11), 6000),
    ],
  ];

  // F4: the rows from the latest compaction on, with more before them.
  List<ChatRow> older() {
    _offset = 90000;
    return [
      text(t(13, 38), '……最后把旧的导出脚本删掉了，cron 里那一条也一起去掉。'),
      turnEnd(t(13, 38, 2), 31000),
      notice(t(13, 40), 'compacted'),
      user(t(13, 41), '导出的文件名带上日期和筛选条件。'),
      use(t(13, 41, 10), 'call_o1', 'exec_command', 'rg -n "filename" internal/export', extra: {'command': true}),
      result(t(13, 41, 11), 'call_o1', 'internal/export/handler.go:14'),
      use(t(13, 41, 20), 'call_o2', 'apply_patch', '$api/internal/export/handler.go', extra: {'nested': true}),
      result(t(13, 41, 21), 'call_o2', '', added: 12, removed: 2),
      use(t(13, 41, 30), 'call_o3', 'exec_command', 'go test ./internal/export/...', extra: {'command': true}),
      result(t(13, 41, 46), 'call_o3', 'ok  \tatlas/internal/export\t1.2s'),
      text(t(13, 41, 48), '文件名现在是 `orders-2026-11-13-paid.csv`，筛选条件按字母序拼在日期后面，没有筛选时只有日期。'),
      turnEnd(t(13, 41, 48), 48000),
      user(t(13, 50), '好，再跑一遍全部测试。'),
      use(t(13, 50, 5), 'call_o4', 'exec_command', 'go test ./...', extra: {'command': true}),
      result(t(13, 52, 8), 'call_o4', 'ok  \tatlas/...\t118.0s\n312 passed'),
      text(t(13, 52, 10), '全部 312 个测试通过。'),
      turnEnd(t(13, 52, 10), 125000),
    ];
  }

  List<ChatRow> olderStill() {
    _offset = 40000;
    return [
      user(t(13, 20), '把旧的导出脚本删掉，cron 里的也去掉。'),
      use(t(13, 20, 10), 'call_p1', 'exec_command', 'git rm scripts/export.sh', extra: {'command': true}),
      result(t(13, 20, 11), 'call_p1', "rm 'scripts/export.sh'"),
    ];
  }
}

/// A hit as the server cuts it (protocol §6.28): up to 40 characters before
/// the match and 80 after, spaces folded.
ChatSearchHit fakeHit(ChatRow r, String field, int start, int end) {
  String fold(String s) => s.replaceAll(RegExp(r'\s+'), ' ');
  final runes = field.runes.toList();
  final from = field.substring(0, start).runes.length, to = from + field.substring(start, end).runes.length;
  final left = from - 40 < 0 ? 0 : from - 40, right = to + 80 > runes.length ? runes.length : to + 80;
  return ChatSearchHit(
    offset: r.offset,
    index: r.index,
    at: r.at,
    kind: r.kind,
    tool: r.kind == 'toolUse' ? r.tool : null,
    before: (left > 0 ? '…' : '') + fold(String.fromCharCodes(runes.sublist(left, from))),
    match: fold(String.fromCharCodes(runes.sublist(from, to))),
    after: fold(String.fromCharCodes(runes.sublist(to, right))) + (right < runes.length ? '…' : ''),
  );
}
