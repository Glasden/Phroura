import 'dart:async';

import 'package:phroura_core/phroura_core.dart'
    show ChatFilesResult, RpcError, ShellCompleteResult, ShellForwardResult, ShellRunResult;

import '../models.dart' show AgentKind;
import '../shell.dart';

// The quick shell's fixtures (ADR-0134, DESIGN-mobile §18): scripted commands
// for the tests and the demo, and runs in each state for the screenshots.

/// The fake quick shells, one per session, as on one server.
class FakeShells implements ShellSource {
  FakeShells(this.now, {String Function(String sessionId)? dirOf, this.seeds = const {}})
    : dirOf = dirOf ?? ((_) => '/home/u/atlas/web');

  final DateTime now;

  /// Where each session's agent runs.
  final String Function(String sessionId) dirOf;

  /// Runs a session starts with, by session id.
  final Map<String, List<ShellRun>> seeds;

  /// The one server's events.
  final router = ShellJobRouter();
  final opened = <String, FakeQuickShell>{};

  @override
  FakeQuickShell of(String sessionId) => opened.putIfAbsent(sessionId, () {
    final shell = FakeQuickShell(now: () => now, cwd: dirOf(sessionId), router: router);
    final seed = seeds[sessionId];
    if (seed != null) shell.seedRuns(seed, dir: dirOf(sessionId));
    return shell;
  });

  /// The connection went: what ran on it is lost.
  void dropConnection() => router.lostConnection();

  /// Stops every script where it is: a test ends with no timer pending.
  void stopTimers() {
    for (final s in opened.values) {
      s.stopTimers();
    }
  }
}

/// A session's quick shell over scripted commands (see [_script]). Its
/// answers and events come on timers: the tests pump through them.
class FakeQuickShell extends ShellRuns {
  FakeQuickShell({super.now, required this.cwd, super.router});

  /// Where the agent runs.
  final String cwd;

  /// What was asked, in order, for the tests: "run" and the command,
  /// "cancel", "forward" and the job, "complete" and the text, "files" and
  /// the query.
  final calls = <String>[];

  /// How long shell.run, shell.forward, shell.complete and chat.files take
  /// to answer.
  Duration answerAfter = const Duration(milliseconds: 80);

  /// What shell.forward gives, when set: in place of the text made of the
  /// run (the tests' text that begins with !).
  String? forwardText;

  var _jobs = 0;
  final _timers = <String, List<Timer>>{};

  /// Sets the runs as they stand, for the screenshots.
  void seedRuns(List<ShellRun> runs, {String? dir}) => seed(runs, dir: dir);

  /// The server's events go through the router, as the live one's do.
  void _emit(ShellJobEvent e) => router == null ? apply(e) : router!.event(e);

  @override
  Future<ShellRunResult> submit(String command, AgentKind agent) async {
    calls.add('run $command');
    await Future<void>.delayed(answerAfter);
    final script = _script(command.trim());
    if (script.refuse != null) throw script.refuse!;
    if (script.noAgent) return const ShellRunResult(reason: 'noAgent');
    final job = 'sj_${++_jobs}';
    var at = Duration.zero;
    final timers = _timers[job] = [];
    for (final step in script.steps) {
      at += step.after;
      timers.add(Timer(at, () => _emit(step.event(job))));
    }
    return ShellRunResult(job: job, cwd: cwd);
  }

  @override
  Future<void> stop(String job) async {
    calls.add('cancel $job');
    for (final t in _timers.remove(job) ?? const <Timer>[]) {
      t.cancel();
    }
    Timer(const Duration(milliseconds: 60), () {
      _emit(ShellJobEvent(job: job, state: 'canceled', env: 'login', elapsedMs: 4200, bytes: 0));
    });
  }

  @override
  Future<ShellForwardResult> forwardJob(String job) async {
    calls.add('forward $job');
    await Future<void>.delayed(answerAfter);
    final fixed = forwardText;
    if (fixed != null) return ShellForwardResult(text: fixed);
    final run = runs.where((r) => r.job == job).firstOrNull;
    if (run == null) throw const RpcError(ShellErrors.notFound, 'not_found');
    final out = run.head.trimRight();
    final took = ((run.took?.inMilliseconds ?? 0) / 1000).toStringAsFixed(1);
    final ended = switch (run.state) {
      ShellRunState.timeout => 'Timed out after 600 s.',
      ShellRunState.canceled => 'Stopped after $took s.',
      _ when run.signal != null => 'Killed by signal ${run.signal} after $took s.',
      _ => 'Exit code ${run.exit} after $took s.',
    };
    const fence = '\x60\x60\x60';
    final body = out.isEmpty ? ' No output.' : ' Output:\n\n${fence}text\n$out\n$fence';
    return ShellForwardResult(
      text: 'I ran this in \x60${run.dir ?? cwd}\x60:\n\n${fence}sh\n${run.command}\n$fence\n\n$ended$body',
    );
  }

  @override
  Future<ShellCompleteResult> completeText(String text, AgentKind agent) async {
    calls.add('complete $text');
    await Future<void>.delayed(answerAfter);
    final first = text.trimLeft();
    final inFirst = first.isNotEmpty && !first.contains(RegExp(r'\s'));
    var history = <ShellHistoryItem>[];
    for (final c in fakeShellHistory) {
      final m = fakeMatch(c, text);
      if (m != null) history.add(ShellHistoryItem(command: c, match: m));
    }
    // Those that begin with it first, each the latest first.
    if (text.isNotEmpty) {
      bool starts(ShellHistoryItem h) => h.command.toLowerCase().startsWith(text.toLowerCase());
      history = [...history.where(starts), ...history.where((h) => !starts(h))];
    }
    final commands = inFirst ? fakeShellCommands.where((c) => c.startsWith(first)).toList() : <String>[];
    commands.sort((a, b) => a.length != b.length ? a.length - b.length : a.compareTo(b));
    return ShellCompleteResult(cwd: cwd, env: 'login', history: history, commands: commands);
  }

  @override
  Future<ChatFilesResult> listFiles(String query, AgentKind agent) async {
    calls.add('files $query');
    await Future<void>.delayed(answerAfter);
    final files = <ChatFileCandidate>[];
    for (final p in fakeShellFiles) {
      final m = fakeMatch(p, query);
      if (m != null && m.isNotEmpty) files.add(ChatFileCandidate(path: p, dir: p.endsWith('/'), match: m));
    }
    files.sort((a, b) => a.path.length - b.path.length);
    return ChatFilesResult(root: cwd, files: files.take(20).toList(), complete: true);
  }

  /// Stops the scripts where they are.
  void stopTimers() {
    for (final ts in _timers.values) {
      for (final t in ts) {
        t.cancel();
      }
    }
    _timers.clear();
  }

  @override
  void dispose() {
    stopTimers();
    super.dispose();
  }
}

/// The code points of [text] that [query] matches in order, not minding case;
/// null when it does not, empty for an empty [query].
List<int>? fakeMatch(String text, String query) {
  if (query.isEmpty) return const [];
  final t = text.toLowerCase().runes.toList(), q = query.toLowerCase().runes.toList();
  final at = <int>[];
  var j = 0;
  for (var i = 0; i < t.length && j < q.length; i++) {
    if (t[i] == q[j]) {
      at.add(i);
      j++;
    }
  }
  return j == q.length ? at : null;
}

/// The commands run before in the fixtures' workspace, the latest first.
const fakeShellHistory = [
  'git status',
  'go test ./internal/proto -run TestVectors',
  'go test ./...',
  'npm run build',
  'tail -n 50 logs/dev.log',
  'git log --oneline -5',
];

/// The names on PATH.
const fakeShellCommands = ['gh', 'go', 'git', 'gio', 'gitk', 'gofmt', 'git-lfs', 'grep', 'gzip', 'npm', 'node', 'npx'];

/// What chat.files lists under the agent's directory.
const fakeShellFiles = [
  'src/',
  'src/app.ts',
  'src/search/',
  'src/search/tags.ts',
  'src/search/tags.test.ts',
  'logs/',
  'logs/dev.log',
  'docs/release notes.md',
  'package.json',
  '-rf',
];

class _Step {
  const _Step(this.after, this.event);
  final Duration after;
  final ShellJobEvent Function(String job) event;
}

class _Script {
  const _Script(this.steps, {this.refuse, this.noAgent = false});
  final List<_Step> steps;
  final RpcError? refuse;
  final bool noAgent;
}

_Step _out(int ms, String output) =>
    _Step(Duration(milliseconds: ms), (job) => ShellJobEvent(job: job, state: 'running', output: output));

_Step _done(int ms, {int exit = 0, String? signal, String output = '', int elapsed = 0, String env = 'login'}) => _Step(
  Duration(milliseconds: ms),
  (job) => ShellJobEvent(
    job: job,
    state: 'done',
    exit: signal == null ? exit : null,
    signal: signal,
    env: env,
    elapsedMs: elapsed,
    bytes: output.length,
    output: output.isEmpty ? null : output,
  ),
);

_Step _failed(int ms, String reason, {int elapsed = 0, String env = 'login'}) => _Step(
  Duration(milliseconds: ms),
  (job) => ShellJobEvent(job: job, state: 'failed', reason: reason, env: env, elapsedMs: elapsed, bytes: 0),
);

/// What a command does in the fakes: a few by name, the rest say they are ok.
_Script _script(String command) {
  if (command == 'busy') return const _Script([], refuse: RpcError(ShellErrors.busy, 'busy'));
  if (command == 'gone') return const _Script([], refuse: RpcError(ShellErrors.notFound, 'not_found'));
  if (command == 'old') return const _Script([], refuse: RpcError(ShellErrors.methodNotFound, 'method_not_found'));
  if (command == 'noagent') return const _Script([], noAgent: true);
  if (command.startsWith('git status')) return _Script([_done(240, output: fakeGitStatus, elapsed: 120)]);
  if (command.startsWith('go test')) {
    return _Script([
      _out(300, 'ok  \tatlas/internal/api\t0.412s\n'),
      _out(400, 'ok  \tatlas/internal/search\t1.208s\n'),
      _out(500, '--- FAIL: TestTags (0.02s)\n    tags_test.go:41: got 2 tags, want 3\n'),
      _done(300, exit: 1, output: 'FAIL\tatlas/internal/tags\t0.031s\nFAIL\n', elapsed: 3412),
    ]);
  }
  if (command.startsWith('npm run build') || command.startsWith('sleep')) {
    // Runs on till it is stopped.
    return _Script([for (var i = 0; i < 600; i++) _out(1000, 'vite: transforming (${(i + 1) * 37}) src/…\n')]);
  }
  if (command == 'timeout') return _Script([_failed(400, 'timeout', elapsed: 600000)]);
  if (command == 'nostart') return _Script([_failed(200, 'start', env: 'serve')]);
  if (command == 'kill') return _Script([_done(300, signal: 'KILL', elapsed: 2100)]);
  if (command == 'true') return _Script([_done(150, elapsed: 4)]);
  if (command == 'serve-env') return _Script([_done(150, output: 'v22.11.0\n', elapsed: 40, env: 'serve')]);
  if (command == 'big') {
    final head = StringBuffer();
    for (var i = 1; head.length < 256 * 1024; i++) {
      head.writeln('line $i of a long build log: compiled module $i in ${i % 97} ms');
    }
    return _Script([
      _out(200, head.toString()),
      _Step(
        const Duration(milliseconds: 300),
        (job) => ShellJobEvent(
          job: job,
          state: 'done',
          exit: 0,
          env: 'login',
          elapsedMs: 8300,
          bytes: 5 * 1024 * 1024,
          omittedBytes: 5 * 1024 * 1024 - 256 * 1024 - 64 * 1024,
          tail: 'built in 8.3s\n',
        ),
      ),
    ]);
  }
  return _Script([_done(200, output: '$command: ok\n', elapsed: 180)]);
}

const fakeGitStatus = '''On branch tags-filter
Your branch is up to date with 'origin/tags-filter'.

Changes not staged for commit:
  (use "git add <file>..." to update what will be committed)
\tmodified:   src/search/tags.ts
\tmodified:   src/search/tags.test.ts

Untracked files:
\tdocs/release notes.md

no changes added to commit (use "git add" and/or "git commit -a")
''';

/// [Scenario.shell]'s runs: in the atlas-api session, a test run that
/// failed, a status that was fine, and a build still running.
Map<String, List<ShellRun>> fakeShellSeeds(DateTime now) {
  final runs = fakeShellRuns(now, dir: '/home/u/atlas/api');
  return {
    r'$3': [runs['failed']!, runs['ok']!, runs['running']!],
  };
}

/// Runs in each state the panel shows (DESIGN-mobile §18), ended by [now] or
/// started a while before it: for the screenshots and the demo.
Map<String, ShellRun> fakeShellRuns(DateTime now, {String dir = '/home/u/atlas/web'}) {
  DateTime ago(int s) => now.subtract(Duration(seconds: s));
  final head = StringBuffer();
  for (var i = 1; i <= 40; i++) {
    head.writeln('vite v6.2.0 building for production... chunk ${i.toString().padLeft(2, '0')} ok');
  }
  return {
    'running': ShellRun(
      key: 1,
      command: 'npm run build',
      started: ago(12),
      state: ShellRunState.running,
      job: 'sj_1',
      dir: dir,
      head: '> atlas-web@0.9.0 build\n> vite build\n\nvite v6.2.0 building for production...\ntransforming (418) src/search/tags.ts\n',
    ),
    'ok': ShellRun(
      key: 2,
      command: 'git status',
      started: ago(40),
      state: ShellRunState.done,
      job: 'sj_2',
      dir: dir,
      exit: 0,
      env: 'login',
      took: const Duration(milliseconds: 120),
      head: fakeGitStatus,
      bytes: fakeGitStatus.length,
    ),
    'failed': ShellRun(
      key: 3,
      command: 'go test ./...',
      started: ago(90),
      state: ShellRunState.done,
      job: 'sj_3',
      dir: dir,
      exit: 1,
      env: 'login',
      took: const Duration(milliseconds: 3412),
      head: 'ok  \tatlas/internal/api\t0.412s\nok  \tatlas/internal/search\t1.208s\n--- FAIL: TestTags (0.02s)\n    tags_test.go:41: got 2 tags, want 3\nFAIL\tatlas/internal/tags\t0.031s\nFAIL\n',
      bytes: 172,
    ),
    'timeout': ShellRun(
      key: 4,
      command: 'npm run dev',
      started: ago(700),
      state: ShellRunState.timeout,
      job: 'sj_4',
      dir: dir,
      env: 'login',
      took: const Duration(minutes: 10),
      head: '  VITE v6.2.0  ready in 412 ms\n\n  ➜  Local:   http://localhost:5173/\n',
      bytes: 64,
    ),
    'omitted': ShellRun(
      key: 5,
      command: 'npm run build -- --debug',
      started: ago(30),
      state: ShellRunState.done,
      job: 'sj_5',
      dir: dir,
      exit: 0,
      env: 'login',
      took: const Duration(milliseconds: 8300),
      head: head.toString(),
      omitted: 4911104,
      tail: 'dist/assets/index-4f2c.js   412.08 kB │ gzip: 131.20 kB\n✓ built in 8.30s\n',
      bytes: 5242880,
    ),
    'lost': ShellRun(
      key: 6,
      command: 'tail -f logs/dev.log',
      started: ago(200),
      state: ShellRunState.lost,
      job: 'sj_6',
      dir: dir,
      head: '[14:16:02] GET /api/search?tags=a,b 200 12ms\n[14:16:05] GET /api/search?tags=a 200 9ms\n',
      stale: true,
    ),
    'canceled': ShellRun(
      key: 7,
      command: 'npm run build',
      started: ago(60),
      state: ShellRunState.canceled,
      job: 'sj_7',
      dir: dir,
      env: 'login',
      took: const Duration(milliseconds: 4200),
      head: '> atlas-web@0.9.0 build\n> vite build\n',
      bytes: 38,
    ),
    'signal': ShellRun(
      key: 8,
      command: 'node scripts/seed.js',
      started: ago(20),
      state: ShellRunState.done,
      job: 'sj_8',
      dir: dir,
      signal: 'KILL',
      env: 'serve',
      took: const Duration(milliseconds: 2100),
      bytes: 0,
    ),
    'refused': ShellRun(
      key: 9,
      command: 'pnpm lint',
      started: ago(5),
      state: ShellRunState.refused,
      refusal: ShellRefusal.busy,
    ),
    'quiet': ShellRun(
      key: 10,
      command: 'true',
      started: ago(3),
      state: ShellRunState.done,
      job: 'sj_10',
      dir: dir,
      exit: 0,
      env: 'login',
      took: const Duration(milliseconds: 4),
      bytes: 0,
    ),
  };
}
