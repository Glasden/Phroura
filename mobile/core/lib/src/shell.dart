import 'models.dart';

/// Run the command the user submitted in Chat (§6.41).
class ShellRunParams {
  const ShellRunParams({required this.session, required this.agent, required this.command});
  final String session, agent, command;

  factory ShellRunParams.fromJson(JsonMap j) =>
      ShellRunParams(session: j['session'] as String, agent: j['agent'] as String, command: j['command'] as String);
  JsonMap toJson() => {'session': session, 'agent': agent, 'command': command};
}

class ShellRunResult {
  const ShellRunResult({this.job, this.cwd, this.reason});
  final String? job, cwd, reason;
  bool get accepted => reason == null && job != null && cwd != null;

  factory ShellRunResult.fromJson(JsonMap j) =>
      ShellRunResult(job: j['job'] as String?, cwd: j['cwd'] as String?, reason: j['reason'] as String?);
  JsonMap toJson() => {if (job != null) 'job': job, if (cwd != null) 'cwd': cwd, if (reason != null) 'reason': reason};
}

/// A job ID from this serve connection, for cancellation or forwarding.
class ShellJobParams {
  const ShellJobParams({required this.job});
  final String job;

  factory ShellJobParams.fromJson(JsonMap j) => ShellJobParams(job: j['job'] as String);
  JsonMap toJson() => {'job': job};
}

class ShellForwardResult {
  const ShellForwardResult({required this.text, this.file});

  /// Markdown to put in the user's draft.
  final String text;

  /// Absolute server path, when serve saved the output to a file.
  final String? file;

  factory ShellForwardResult.fromJson(JsonMap j) =>
      ShellForwardResult(text: j['text'] as String, file: j['file'] as String?);
  JsonMap toJson() => {'text': text, if (file != null) 'file': file};
}

/// Parameters of a shell.job notification (§6.41).
class ShellJobEvent {
  const ShellJobEvent({
    required this.job,
    required this.state,
    this.output,
    this.tail,
    this.omittedBytes,
    this.exit,
    this.signal,
    this.reason,
    this.env,
    this.elapsedMs,
    this.bytes,
  });

  final String job;

  /// running, done (including nonzero exit or signal), failed, or canceled.
  final String state;

  /// Untrusted head delta and replacement tail snapshot. Apply TextSafe.reading
  /// to the accumulated text for display.
  final String? output, tail;
  final int? omittedBytes;

  /// Final metadata. Zero is a valid exit code and byte count.
  final int? exit, elapsedMs, bytes;
  final String? signal;

  /// Failure detail, such as timeout or start.
  final String? reason;

  /// login or serve.
  final String? env;
  bool get isFinished => state == 'done' || state == 'failed' || state == 'canceled';

  factory ShellJobEvent.fromJson(JsonMap j) => ShellJobEvent(
    job: j['job'] as String,
    state: j['state'] as String,
    output: j['output'] as String?,
    tail: j['tail'] as String?,
    omittedBytes: j['omittedBytes'] as int?,
    exit: j['exit'] as int?,
    signal: j['signal'] as String?,
    reason: j['reason'] as String?,
    env: j['env'] as String?,
    elapsedMs: j['elapsedMs'] as int?,
    bytes: j['bytes'] as int?,
  );
  JsonMap toJson() => {
    'job': job,
    'state': state,
    if (output != null) 'output': output,
    if (tail != null) 'tail': tail,
    if (omittedBytes != null) 'omittedBytes': omittedBytes,
    if (exit != null) 'exit': exit,
    if (signal != null) 'signal': signal,
    if (reason != null) 'reason': reason,
    if (env != null) 'env': env,
    if (elapsedMs != null) 'elapsedMs': elapsedMs,
    if (bytes != null) 'bytes': bytes,
  };
}

/// Accumulates ordered events for one job on one serve connection.
class ShellJobState {
  ShellJobState(this.job);
  final String job;

  final _head = StringBuffer();
  ShellJobEvent? _latest;
  String _tail = '';
  int _omittedBytes = 0;

  String get state => _latest?.state ?? 'running';
  bool get isFinished => _latest?.isFinished ?? false;

  /// Raw command output. Clean each part for display using TextSafe.reading.
  String get head => _head.toString();
  String get tail => _tail;

  int get omittedBytes => _omittedBytes;
  int? get exit => _latest?.exit;
  String? get signal => _latest?.signal;
  String? get reason => _latest?.reason;
  String? get env => _latest?.env;
  int? get elapsedMs => _latest?.elapsedMs;
  int? get bytes => _latest?.bytes;

  /// Feed events in arrival order. Other jobs and events after completion are ignored.
  void apply(ShellJobEvent event) {
    if (event.job != job || isFinished) return;
    final output = event.output;
    if (output != null) _head.write(output);
    _tail = event.tail ?? _tail;
    _omittedBytes = event.omittedBytes ?? _omittedBytes;
    _latest = event;
  }
}
