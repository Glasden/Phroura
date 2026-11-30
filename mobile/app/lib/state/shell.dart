import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart'
    show
        ChatFileCandidate,
        ChatFilesResult,
        LinkFailure,
        RpcError,
        ShellCompleteResult,
        ShellForwardResult,
        ShellHistoryItem,
        ShellJobEvent,
        ShellRunResult;

import 'models.dart' show AgentKind;

export 'package:phroura_core/phroura_core.dart' show ChatFileCandidate, ShellHistoryItem, ShellJobEvent;

// The Chat's quick shell (ADR-0134, protocol §6.41, DESIGN-mobile §18): a
// command the user writes in the input's command mode runs on the server, in
// the agent's directory, by the user's own environment, never through the
// agent. Its runs show in a panel over the input; what serve makes of one
// can be put in the input for the agent.
//
// The page reads a session's [QuickShell] from [ShellSource.of]. [ShellRuns]
// is the bookkeeping both the fake and the live one share: the runs kept, the
// events applied, what a lost connection does to them. The live one adds the
// calls (shell.run, shell.cancel, shell.forward, shell.complete, chat.files)
// and hands it the server's shell.job events through a [ShellJobRouter].

/// Where a run of the quick shell stands.
enum ShellRunState {
  /// The user ran it and shell.run has not answered yet.
  starting,

  /// shell.run took it ([ShellRun.job]); its shell.job events come.
  running,

  /// The shell exited (shell.job's done), with [ShellRun.exit], or killed by
  /// [ShellRun.signal].
  done,

  /// Killed at the ten minutes (failed, reason timeout).
  timeout,

  /// The shell could not start (failed, reason start).
  startFailed,

  /// Stopped by shell.cancel (canceled).
  canceled,

  /// shell.run took no job, [ShellRun.refusal] says why. Nothing ran.
  refused,

  /// The connection, or its serve, went while it ran: serve kills its jobs as
  /// it exits and sends nothing (protocol §6.41), so the phone ends them so.
  lost,
}

/// Why shell.run took no job.
enum ShellRefusal {
  /// The call failed, or what came back made no sense.
  failed,

  /// Not connected.
  offline,

  /// busy: four commands run already on this server's serve.
  busy,

  /// The reason noAgent: no agent among the pane's processes.
  noAgent,

  /// not_found: the agent's directory is gone.
  noDir,

  /// method_not_found: the server's helper is older than the quick shell.
  unsupported,
}

/// What came of the last [QuickShell.forward] of a run.
enum ShellForward {
  none,

  /// shell.forward is on its way.
  busy,

  /// not_found, or the run is from a connection since gone: the server keeps
  /// it no more (its last eight, none from before reconnecting).
  gone,

  /// Anything else.
  failed,
}

/// A run of a command of the quick shell, as it is now. Each change makes a
/// new one: compare by identity to tell whether it changed.
@immutable
class ShellRun {
  const ShellRun({
    required this.key,
    required this.command,
    required this.started,
    this.state = ShellRunState.starting,
    this.job,
    this.dir,
    this.refusal,
    this.exit,
    this.signal,
    this.env,
    this.took,
    this.head = '',
    this.tail = '',
    this.omitted = 0,
    this.bytes,
    this.forward = ShellForward.none,
    this.stale = false,
    this.seen = false,
  });

  /// Tells the run apart in its session: [QuickShell.run] gives it, and
  /// [QuickShell.cancel] and [QuickShell.forward] take it.
  final int key;

  /// What the user ran, as given to shell.run.
  final String command;

  /// When the user ran it, by the phone's clock.
  final DateTime started;
  final ShellRunState state;

  /// The server's job ("sj_1"), once shell.run took it, and where it runs,
  /// shell.run's cwd.
  final String? job, dir;

  /// Why nothing ran, with [ShellRunState.refused].
  final ShellRefusal? refusal;

  /// The shell's exit code, with [ShellRunState.done], unless [signal] names
  /// the signal that killed it ("KILL", "TERM": without SIG).
  final int? exit;
  final String? signal;

  /// The environment it ran in, "login" or "serve" (shell.job's env), once it
  /// ended.
  final String? env;

  /// How long it ran, shell.job's elapsedMs, once it ended.
  final Duration? took;

  /// The output as it came: [head] its first 256 KiB, the events' output
  /// appended in order; [tail] the last snapshot of its end past them (each
  /// event's tail takes the place of the one before), [omitted] the bytes
  /// between the two, [bytes] all it wrote, once it ended. All of it is the
  /// command's, untrusted: the page makes it safe as it shows it
  /// (TextSafe.reading).
  final String head, tail;
  final int omitted;
  final int? bytes;

  /// What came of the last [QuickShell.forward] of it.
  final ShellForward forward;

  /// It ran on a connection since gone: its job number may be another job's
  /// now, and the server no longer has it to forward.
  final bool stale;

  /// The user has seen it ended ([QuickShell.see]): its capsule no longer
  /// shows over the input. Kept with the session, not the page, so a Chat
  /// opened again does not bring back what was put away.
  final bool seen;

  /// It is over: it ran and stopped, or never ran.
  bool get ended => state != ShellRunState.starting && state != ShellRunState.running;

  /// The server can make a message of it: it ran and ended, on this
  /// connection's serve, which keeps it (its last eight).
  bool get forwardable =>
      !stale && (state == ShellRunState.done || state == ShellRunState.timeout || state == ShellRunState.canceled);

  /// It wrote something to show: its head, or a tail past it.
  bool get hasOutput => head.isNotEmpty || tail.isNotEmpty || omitted > 0;

  ShellRun copyWith({
    ShellRunState? state,
    String? job,
    String? dir,
    ShellRefusal? refusal,
    int? exit,
    String? signal,
    String? env,
    Duration? took,
    String? head,
    String? tail,
    int? omitted,
    int? bytes,
    ShellForward? forward,
    bool? stale,
    bool? seen,
  }) => ShellRun(
    key: key,
    command: command,
    started: started,
    state: state ?? this.state,
    job: job ?? this.job,
    dir: dir ?? this.dir,
    refusal: refusal ?? this.refusal,
    exit: exit ?? this.exit,
    signal: signal ?? this.signal,
    env: env ?? this.env,
    took: took ?? this.took,
    head: head ?? this.head,
    tail: tail ?? this.tail,
    omitted: omitted ?? this.omitted,
    bytes: bytes ?? this.bytes,
    forward: forward ?? this.forward,
    stale: stale ?? this.stale,
    seen: seen ?? this.seen,
  );
}

/// What shell.complete gave for [text], the input's text before its caret
/// in command mode (ADR-0134 §5).
@immutable
class ShellCompletion {
  const ShellCompletion({
    required this.text,
    this.history = const [],
    this.commands = const [],
    this.env,
    this.failed = false,
  });

  /// The text it is of.
  final String text;

  /// The commands run in this directory's workspace, the latest first, with
  /// the code points [text] matched; the names on PATH the first word begins.
  /// Untrusted, from the server.
  final List<ShellHistoryItem> history;
  final List<String> commands;

  /// Where PATH came from: "login" or "serve" (serve's own: the login
  /// shell's has not been had yet).
  final String? env;

  /// The read failed: the call, an invalid result, or no agent in the pane.
  final bool failed;

  static const none = ShellCompletion(text: '');
}

/// What chat.files gave for [query], the word at the caret past the first
/// (ADR-0134 §5, protocol §6.40).
@immutable
class ShellFiles {
  const ShellFiles({required this.query, this.files = const [], this.failed = false});
  final String query;

  /// Paths relative to the agent's directory, a directory's with a trailing
  /// /. Untrusted, from the server.
  final List<ChatFileCandidate> files;
  final bool failed;

  static const none = ShellFiles(query: '');
}

/// A session's quick shell, as its Chat reads it (ADR-0134). Listeners hear
/// whenever [runs] or [dir] change.
abstract class QuickShell implements Listenable {
  /// How many runs a session keeps for its panel to page through (§3); runs
  /// not ended are kept past it.
  static const kept = 5;

  /// Whether commands can run here at all. False where there is no quick
  /// shell ([NoShells]): the input never goes into command mode, and a typed
  /// ! is plain text, as before ADR-0134.
  bool get available;

  /// Where a command runs now, as the server last said: shell.run's or
  /// shell.complete's cwd, or chat.files' root (the same directory). Empty
  /// while not known; the input's placeholder names it.
  String get dir;

  /// The runs, oldest first.
  List<ShellRun> get runs;

  /// Runs [command] for [agent], the session's, as the user asked: a run in
  /// [ShellRunState.starting] is added at once, and its key returned. Never
  /// throws: what comes of it shows in the run.
  int run(String command, {required AgentKind agent});

  /// Stops the run [key] (shell.cancel); its end comes as an event.
  void cancel(int key);

  /// The user has seen these runs ended: those of them that are ended are
  /// [ShellRun.seen] from now on. Runs not ended are left as they are.
  void see(Iterable<int> keys);

  /// What serve makes of the ended run [key] for the agent (shell.forward):
  /// the text, or null when it could not (the run's [ShellRun.forward] says
  /// why).
  Future<String?> forward(int key);

  /// What completes [text] (shell.complete). Never throws: a failure is
  /// [ShellCompletion.failed].
  Future<ShellCompletion> complete(String text, {required AgentKind agent});

  /// The files under the agent's directory [query] names (chat.files). Never
  /// throws: a failure is [ShellFiles.failed].
  Future<ShellFiles> files(String query, {required AgentKind agent});
}

/// The quick shells, by session.
abstract class ShellSource {
  /// The session's quick shell: the same one each time for a session, its
  /// runs kept while the page is closed (the jobs go on on the server).
  QuickShell of(String sessionId);
}

/// No quick shell anywhere: the phone before one is wired.
class NoShells implements ShellSource {
  NoShells();
  final _none = _NoShell();

  @override
  QuickShell of(String sessionId) => _none;
}

class _NoShell extends ChangeNotifier implements QuickShell {
  @override
  bool get available => false;
  @override
  String get dir => '';
  @override
  List<ShellRun> get runs => const [];
  @override
  int run(String command, {required AgentKind agent}) => 0;
  @override
  void cancel(int key) {}
  @override
  void see(Iterable<int> keys) {}
  @override
  Future<String?> forward(int key) async => null;
  @override
  Future<ShellCompletion> complete(String text, {required AgentKind agent}) async =>
      ShellCompletion(text: text, failed: true);
  @override
  Future<ShellFiles> files(String query, {required AgentKind agent}) async => ShellFiles(query: query, failed: true);
}

/// The error codes of protocol §4.4 that the quick shell reads.
abstract final class ShellErrors {
  static const methodNotFound = -32601;
  static const busy = 2006;
  static const notFound = 3001;
}

/// The connection closed after shell.run was sent, before its answer arrived.
class ShellRunInterrupted implements Exception {
  const ShellRunInterrupted();
}

/// The bookkeeping of a session's quick shell: the runs kept, shell.job's
/// events applied in order, a lost connection ending what ran on it. A
/// subclass makes the calls: [submit], [stop], [forwardJob], [completeText],
/// [listFiles], each throwing what the call threw ([RpcError] with the
/// server's code, [LinkFailure] when not connected, or [ShellRunInterrupted]
/// when a sent run lost its reply).
abstract class ShellRuns extends ChangeNotifier implements QuickShell {
  ShellRuns({DateTime Function()? now, this.router}) : _now = now ?? DateTime.now {
    router?._add(this);
  }

  final DateTime Function() _now;

  /// Where this server's shell.job events come from, if a router hands them
  /// out ([apply] otherwise).
  final ShellJobRouter? router;

  var _runs = <ShellRun>[];
  var _next = 0;
  var _dir = '';
  var _dirRequest = 0;
  // serve allocates these IDs from a uint64 counter.
  static final _jobId = RegExp(r'^sj_[0-9]{1,20}$');

  /// The connection the runs ask on: [lostConnection] makes a new one.
  var _epoch = 0;

  @override
  bool get available => true;

  @override
  String get dir => _dir;

  @override
  List<ShellRun> get runs => _runs;

  /// shell.run: the job, or the reason none was made.
  @protected
  Future<ShellRunResult> submit(String command, AgentKind agent);

  /// shell.cancel.
  @protected
  Future<void> stop(String job);

  /// shell.forward.
  @protected
  Future<ShellForwardResult> forwardJob(String job);

  /// shell.complete.
  @protected
  Future<ShellCompleteResult> completeText(String text, AgentKind agent);

  /// chat.files.
  @protected
  Future<ChatFilesResult> listFiles(String query, AgentKind agent);

  /// Sets the runs as they stand, and where commands run: the fakes' fixed
  /// states. Keys go on past theirs.
  @protected
  void seed(List<ShellRun> runs, {String? dir}) {
    _runs = [...runs];
    for (final r in runs) {
      if (r.key > _next) _next = r.key;
    }
    _dir = dir ?? _dir;
    notifyListeners();
  }

  /// The run [key], null once it went past [QuickShell.kept].
  ShellRun? runOf(int key) {
    for (final r in _runs) {
      if (r.key == key) return r;
    }
    return null;
  }

  void _put(ShellRun run) {
    final i = _runs.indexWhere((r) => r.key == run.key);
    if (i < 0) return;
    _runs = [..._runs]..[i] = run;
    notifyListeners();
  }

  void _setDir(String? dir, int request) {
    if (request != _dirRequest || dir == null || dir.isEmpty || dir == _dir) return;
    _dir = dir;
    notifyListeners();
  }

  static bool _absoluteDir(String? dir) => dir != null && dir.startsWith('/') && !dir.contains('\x00');

  @override
  int run(String command, {required AgentKind agent}) {
    final key = ++_next;
    final epoch = _epoch;
    final dirRequest = ++_dirRequest;
    final runs = [..._runs, ShellRun(key: key, command: command, started: _now())];
    // The oldest that ended go past what is kept; those still running stay.
    while (runs.length > QuickShell.kept) {
      final i = runs.indexWhere((r) => r.ended);
      if (i < 0) break;
      runs.removeAt(i);
    }
    _runs = runs;
    notifyListeners();
    unawaited(_submit(key, command, agent, epoch, dirRequest).whenComplete(() => router?._prune()));
    return key;
  }

  Future<void> _submit(int key, String command, AgentKind agent, int epoch, int dirRequest) async {
    ShellRunResult result;
    try {
      result = await submit(command, agent);
    } on ShellRunInterrupted {
      final run = runOf(key);
      if (run?.state == ShellRunState.starting) _put(run!.copyWith(state: ShellRunState.lost, stale: true));
      return;
    } on LinkFailure {
      return _refuse(key, ShellRefusal.offline);
    } on RpcError catch (e) {
      return _refuse(key, switch (e.code) {
        ShellErrors.busy => ShellRefusal.busy,
        ShellErrors.notFound => ShellRefusal.noDir,
        ShellErrors.methodNotFound => ShellRefusal.unsupported,
        _ => ShellRefusal.failed,
      });
    } catch (_) {
      return _refuse(key, ShellRefusal.failed);
    }
    final run = runOf(key);
    if (run == null) return;
    if (result.reason == 'noAgent') return _refuse(key, ShellRefusal.noAgent);
    final job = result.job, cwd = result.cwd;
    if (!result.accepted || job == null || !_jobId.hasMatch(job) || !_absoluteDir(cwd)) {
      return _refuse(key, ShellRefusal.failed);
    }
    if (epoch != _epoch) {
      // A late acknowledgement can identify the lost job, without claiming
      // events from the current serve or changing its directory.
      if (run.state == ShellRunState.lost) _put(run.copyWith(job: job, dir: cwd));
      return;
    }
    if (run.state != ShellRunState.starting) return;
    final early = router?._claim(job);
    final lost = early == null && router?._mayHaveDropped(job) == true;
    _put(run.copyWith(state: lost ? ShellRunState.lost : ShellRunState.running, job: job, dir: cwd, stale: lost));
    _setDir(cwd, dirRequest);
    if (early != null) apply(early);
  }

  void _refuse(int key, ShellRefusal why) {
    final run = runOf(key);
    if (run == null || run.state != ShellRunState.starting) return;
    _put(run.copyWith(state: ShellRunState.refused, refusal: why));
  }

  /// Applies a shell.job event, in the order they came, to the run of its
  /// job on this connection: whether one took it. Events of an ended run and
  /// of other jobs are not taken.
  bool apply(ShellJobEvent e) {
    final i = _runs.indexWhere((r) => r.job == e.job && r.state == ShellRunState.running && !r.stale);
    if (i < 0) return false;
    final r = _runs[i];
    final output = e.output;
    final head = output == null || output.isEmpty ? r.head : r.head + output;
    final state = switch (e.state) {
      'done' => ShellRunState.done,
      'canceled' => ShellRunState.canceled,
      'failed' => e.reason == 'timeout' ? ShellRunState.timeout : ShellRunState.startFailed,
      _ => ShellRunState.running,
    };
    final ms = e.elapsedMs;
    _put(
      r.copyWith(
        state: state,
        head: head,
        tail: e.tail,
        omitted: e.omittedBytes,
        exit: e.exit,
        signal: e.signal,
        env: e.env,
        took: ms == null ? null : Duration(milliseconds: ms),
        bytes: e.bytes,
      ),
    );
    return true;
  }

  /// The connection went (or its serve): what starts or runs on it is lost,
  /// and the job numbers of what ended there name nothing now.
  void lostConnection() {
    _epoch++;
    _dirRequest++;
    var changed = false;
    final runs = [
      for (final r in _runs)
        if (r.state == ShellRunState.starting || r.state == ShellRunState.running)
          r.copyWith(state: ShellRunState.lost, stale: true)
        else if (r.forward == ShellForward.busy || r.forward == ShellForward.failed)
          r.copyWith(stale: true, forward: ShellForward.gone)
        else if (!r.stale && r.job != null)
          r.copyWith(stale: true)
        else
          r,
    ];
    for (var i = 0; i < runs.length; i++) {
      changed |= !identical(runs[i], _runs[i]);
    }
    if (!changed) return;
    _runs = runs;
    notifyListeners();
  }

  @override
  void cancel(int key) {
    final run = runOf(key);
    final job = run?.job;
    if (run == null || job == null || run.state != ShellRunState.running) return;
    // The end comes as an event; a failed call changes nothing to show.
    unawaited(stop(job).catchError((Object _) {}));
  }

  @override
  void see(Iterable<int> keys) {
    final those = keys.toSet();
    var changed = false;
    final runs = [
      for (final r in _runs)
        if (r.ended && !r.seen && those.contains(r.key)) r.copyWith(seen: true) else r,
    ];
    for (var i = 0; i < runs.length; i++) {
      changed |= !identical(runs[i], _runs[i]);
    }
    if (!changed) return;
    _runs = runs;
    notifyListeners();
  }

  @override
  Future<String?> forward(int key) async {
    final run = runOf(key);
    if (run == null || !run.ended || run.forward == ShellForward.busy) return null;
    final job = run.job;
    if (job == null || run.stale || !run.forwardable) {
      _put(run.copyWith(forward: ShellForward.gone));
      return null;
    }
    _put(run.copyWith(forward: ShellForward.busy));
    String? text;
    var outcome = ShellForward.failed;
    try {
      final result = await forwardJob(job);
      if (result.text.isNotEmpty) {
        text = result.text;
        outcome = ShellForward.none;
      }
    } on RpcError catch (e) {
      outcome = e.code == ShellErrors.notFound ? ShellForward.gone : ShellForward.failed;
    } catch (_) {
      outcome = ShellForward.failed;
    }
    final now = runOf(key);
    if (now == null || now.stale) return null;
    _put(now.copyWith(forward: outcome));
    return text;
  }

  @override
  Future<ShellCompletion> complete(String text, {required AgentKind agent}) async {
    final request = ++_dirRequest;
    try {
      final r = await completeText(text, agent);
      if (!r.accepted || !_absoluteDir(r.cwd)) return ShellCompletion(text: text, failed: true);
      _setDir(r.cwd, request);
      return ShellCompletion(text: text, history: r.history, commands: r.commands, env: r.env);
    } catch (_) {
      return ShellCompletion(text: text, failed: true);
    }
  }

  @override
  Future<ShellFiles> files(String query, {required AgentKind agent}) async {
    final request = ++_dirRequest;
    try {
      final r = await listFiles(query, agent);
      if (!r.accepted || !_absoluteDir(r.root)) return ShellFiles(query: query, failed: true);
      _setDir(r.root, request);
      return ShellFiles(query: query, files: r.files);
    } catch (_) {
      return ShellFiles(query: query, failed: true);
    }
  }

  @override
  void dispose() {
    router?._remove(this);
    super.dispose();
  }
}

/// Hands one server's shell.job events to the session whose run they are of
/// (protocol §6.41: events may come before shell.run's answer names their
/// job, so they wait here until it does). One for each connection's serve.
class ShellJobRouter {
  final _shells = <ShellRuns>{};
  final _early = <String, _EarlyShellJob>{};
  static const _earlyJobs = 16;

  // IDs increase within a serve. If overflowing the cache could have lost
  // a job's events, don't leave an untracked job apparently running forever.
  BigInt? _droppedThrough;

  void _add(ShellRuns s) => _shells.add(s);
  void _remove(ShellRuns s) {
    _shells.remove(s);
    _prune();
  }

  bool get _awaitingReply => _shells.any((s) => s.runs.any((r) => r.state == ShellRunState.starting));

  void _prune() {
    if (_awaitingReply) return;
    _clearEarly();
  }

  /// A shell.job event, in the order they came.
  void event(ShellJobEvent e) {
    for (final s in _shells) {
      if (s.apply(e)) return;
    }
    if (!_awaitingReply || !ShellRuns._jobId.hasMatch(e.job)) return;
    if (_early[e.job] case final kept?) {
      kept.add(e);
    } else if (_early.length < _earlyJobs && !_mayHaveDropped(e.job)) {
      _early[e.job] = _EarlyShellJob()..add(e);
    } else {
      final id = BigInt.parse(e.job.substring(3));
      if (_droppedThrough == null || id > _droppedThrough!) _droppedThrough = id;
    }
  }

  bool _mayHaveDropped(String job) => _droppedThrough != null && BigInt.parse(job.substring(3)) <= _droppedThrough!;

  ShellJobEvent? _claim(String job) => _early.remove(job)?.event;

  void _clearEarly() {
    _early.clear();
    _droppedThrough = null;
  }

  /// The connection went: every session's runs on it are lost, and early
  /// events of the old serve name nothing.
  void lostConnection() {
    _clearEarly();
    for (final s in [..._shells]) {
      s.lostConnection();
    }
  }
}

/// The observable result so far, with output deltas collected in wire order.
/// Its size depends on the protocol's output limits, not the number of events.
class _EarlyShellJob {
  final _head = StringBuffer();
  ShellJobEvent? _last;
  String? _tail;
  int? _omitted;

  void add(ShellJobEvent e) {
    if (_last?.isFinished ?? false) return;
    if (e.output case final output? when _head.length + output.length <= 256 * 1024) _head.write(output);
    if (e.tail case final tail? when tail.length <= 64 * 1024) _tail = tail;
    _omitted = e.omittedBytes ?? _omitted;
    _last = e;
  }

  ShellJobEvent get event {
    final last = _last!;
    return ShellJobEvent(
      job: last.job,
      state: last.state,
      output: _head.toString(),
      tail: _tail,
      omittedBytes: _omitted,
      exit: last.exit,
      signal: last.signal,
      reason: last.reason,
      env: last.env,
      elapsedMs: last.elapsedMs,
      bytes: last.bytes,
    );
  }
}
