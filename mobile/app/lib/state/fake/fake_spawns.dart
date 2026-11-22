import 'package:flutter/foundation.dart';

import '../spawns.dart';

// The spawn cards' fixtures, and a source that answers them after a delay,
// or fails as scripted.

/// The fixtures' source. Answering removes the card after [latency] and
/// keeps what it trusted and allowed, as the live one does with the server's
/// reply.
class FakeSpawns extends ChangeNotifier implements SpawnSource {
  FakeSpawns({
    List<SpawnCard> cards = const [],
    this.latency = const Duration(milliseconds: 450),
    Map<String, StandinState> states = const {},
    Map<String, List<SpawnTrust>> trusted = const {},
    Map<String, List<SpawnPlace>> places = const {},
    DateTime Function()? now,
  }) : _cards = [...cards],
       _states = {...states},
       _trusted = {
         for (final e in trusted.entries) e.key: [...e.value],
       },
       _places = {
         for (final e in places.entries) e.key: [...e.value],
       },
       _now = now ?? DateTime.now;

  final Duration latency;
  final List<SpawnCard> _cards;
  final Map<String, StandinState> _states;
  final Map<String, List<SpawnTrust>> _trusted;
  final Map<String, List<SpawnPlace>> _places;
  final _ends = <String, SpawnEnd>{};
  final _off = <String>{};
  final DateTime Function() _now;

  /// What the next [answer] does instead of sending.
  SpawnAnswer? nextAnswer;

  /// The answers given, in order.
  final answers = <({String requestId, bool allow, bool trust, bool allowPlaces})>[];

  @override
  List<SpawnCard> get cards => List.unmodifiable(_cards);

  /// A card arrives.
  void show(SpawnCard card) {
    _cards.add(card);
    notifyListeners();
  }

  /// A card ends somewhere else.
  void end(String requestId, SpawnEnd end) {
    _cards.removeWhere((c) => c.requestId == requestId);
    _ends[requestId] = end;
    notifyListeners();
  }

  @override
  SpawnEnd? endOf(String requestId) => _ends[requestId];

  @override
  Future<SpawnAnswer> answer(
    SpawnCard card, {
    required bool allow,
    bool trust = false,
    bool allowPlaces = false,
  }) async {
    answers.add((requestId: card.requestId, allow: allow, trust: trust, allowPlaces: allowPlaces));
    await Future<void>.delayed(latency);
    final scripted = nextAnswer;
    nextAnswer = null;
    if (scripted == SpawnAnswer.failed) return SpawnAnswer.failed;
    if (scripted == SpawnAnswer.gone || !_cards.any((c) => c.requestId == card.requestId)) return SpawnAnswer.gone;
    final at = _now();
    if (allow && trust) {
      final list = _trusted.putIfAbsent(card.serverId, () => []);
      for (final c in card.children.where((c) => c.trustable)) {
        list.removeWhere((t) => t.kind == c.kind && t.name == c.preset);
        list.add(SpawnTrust(kind: c.kind, name: c.preset, fp: c.fp, at: at));
      }
    }
    if (allow && allowPlaces) {
      final list = _places.putIfAbsent(card.serverId, () => []);
      for (final c in card.children.where((c) => c.outside)) {
        if (list.any((p) => p.path == c.place)) continue;
        list.add(c.repo.isNotEmpty ? SpawnPlace(repo: c.repo, at: at) : SpawnPlace(dir: c.cwd, at: at));
      }
    }
    end(card.requestId, allow ? SpawnEnd.allowed : SpawnEnd.denied);
    return SpawnAnswer.sent;
  }

  @override
  bool enabled(String serverId) => !_off.contains(serverId);

  @override
  void setEnabled(String serverId, bool on) {
    on ? _off.remove(serverId) : _off.add(serverId);
    notifyListeners();
  }

  @override
  StandinState state(String serverId) =>
      _off.contains(serverId) ? StandinState.off : _states[serverId] ?? StandinState.listening;

  /// Sets what the server reports.
  void setState(String serverId, StandinState state) {
    _states[serverId] = state;
    notifyListeners();
  }

  @override
  List<SpawnTrust> trusted(String serverId) => List.unmodifiable(_trusted[serverId] ?? const []);

  @override
  void revokeTrust(String serverId, SpawnTrust trust) {
    _trusted[serverId]?.removeWhere((t) => t.kind == trust.kind && t.name == trust.name);
    notifyListeners();
  }

  @override
  List<SpawnPlace> places(String serverId) => List.unmodifiable(_places[serverId] ?? const []);

  @override
  void revokePlace(String serverId, SpawnPlace place) {
    _places[serverId]?.removeWhere((p) => p.path == place.path);
    notifyListeners();
  }
}

/// A delegation's child as the fixtures show it.
SpawnChild fakeSpawnChild({
  String name = 'auth-login',
  String kind = 'codex',
  String preset = 'impl',
  String level = 'auto',
  bool trustable = true,
  bool outside = false,
  bool recentInput = false,
  int round = 1,
  String replaces = '',
  List<SpawnField> changed = const [],
  String? prompt,
}) {
  final text =
      prompt ??
      '# auth-login\n\n'
          '实现登录接口：POST /api/login，校验用户名和密码，成功后签发 30 分钟的会话令牌，失败按次数限流。\n\n'
          '## 已知上下文\n\n'
          '- 用户表在 internal/store/users.go，密码用 argon2id。\n'
          '- 令牌的签发和校验放进 internal/auth/token.go。\n'
          '- 现有的中间件在 internal/http/middleware.go。\n\n'
          '## 约束\n\n'
          '- 只改 internal/auth/** 和它的测试。\n'
          '- 不要改数据库结构。\n';
  return SpawnChild(
    name: name,
    kind: kind,
    preset: preset,
    mode: 'tui',
    level: level,
    fp: '9c1d0b4e6f703f2a',
    command: 'codex --no-daemon -m gpt-6.1-sol',
    resume: 'codex --no-daemon -m gpt-6.1-sol resume {id}',
    system: '只改列出的文件。不做 git 写操作，不跑整套测试，只跑定向的。',
    systemPayload: '"只改列出的文件。不做 git 写操作，不跑整套测试，只跑定向的。"',
    run: 'codex --no-daemon -m gpt-6.1-sol -c model_reasoning_effort=high',
    cwd: outside ? '/srv/scratch/login-spike' : '/home/u/proj/.phroura/worktrees/$name',
    worktree: outside ? '' : '/home/u/proj/.phroura/worktrees/$name',
    repo: outside ? '' : '/home/u/proj/.git',
    prompt: text,
    promptBytes: utf8Length(text),
    round: round,
    replaces: replaces,
    recentInput: recentInput,
    outside: outside,
    writes: round > 0 ? const ['internal/auth/**'] : const [],
    checks: round > 0 ? const ['go test ./internal/auth'] : const [],
    trustable: trustable,
    changed: changed,
  );
}

/// [s]'s length in UTF-8 bytes.
int utf8Length(String s) {
  var n = 0;
  for (final r in s.runes) {
    n += r < 0x80
        ? 1
        : r < 0x800
        ? 2
        : r < 0x10000
        ? 3
        : 4;
  }
  return n;
}

/// A card of two children on [session], as the fixtures show it.
SpawnCard fakeSpawnCard({
  String serverId = '',
  String requestId = 'rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70',
  required String session,
  String? sessionId,
  bool offered = true,
  List<SpawnChild>? children,
  required DateTime expiresAt,
}) => SpawnCard(
  serverId: serverId,
  requestId: requestId,
  session: session,
  sessionId: sessionId,
  agent: 'claude',
  offered: offered,
  expiresAt: expiresAt,
  children:
      children ??
      [
        fakeSpawnChild(),
        fakeSpawnChild(
          name: 'review-auth',
          preset: 'audit',
          level: 'confirm',
          trustable: false,
          outside: true,
          round: 0,
          prompt: '审查 internal/auth 的改动：令牌的有效期、限流和错误信息是否泄露用户存在与否。',
        ),
      ],
);

/// The spawning scenario's cards and lists on FakeServers.one's server: a card on ph-atlas-web-1 that came
/// three minutes ago, one trusted preset and one allowed place.
FakeSpawns fakeSpawning(DateTime now) => FakeSpawns(
  cards: [
    fakeSpawnCard(
      serverId: 'main',
      session: 'ph-atlas-web-1',
      sessionId: r'$2',
      expiresAt: now.add(spawnCardLife - const Duration(minutes: 3)),
    ),
  ],
  states: const {'main': StandinState.listening},
  trusted: {
    'main': [
      SpawnTrust(kind: 'claude', name: 'review', fp: '5be0c7a1d2f39e48', at: now.subtract(const Duration(days: 6))),
    ],
  },
  places: {
    'main': [SpawnPlace(dir: '/srv/scratch', at: now.subtract(const Duration(days: 2)))],
  },
  now: () => now,
);
