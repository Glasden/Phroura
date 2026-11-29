import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/state/fake/fake_shell.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/shell.dart';
import 'package:phroura_core/phroura_core.dart';

// The quick shell's bookkeeping (ADR-0134, protocol §6.41): runs kept,
// events applied, refusals read, a lost connection, forwarding.

/// A quick shell whose calls the test answers.
class Manual extends ShellRuns {
  Manual({super.router}) : super(now: () => DateTime(2026, 11, 14, 14, 20));
  final runs$ = <Completer<ShellRunResult>>[];
  final forwards = <Completer<ShellForwardResult>>[];
  final stopped = <String>[];
  var forwardCalls = 0;

  @override
  Future<ShellRunResult> submit(String command, AgentKind agent) {
    final c = Completer<ShellRunResult>();
    runs$.add(c);
    return c.future;
  }

  @override
  Future<void> stop(String job) async => stopped.add(job);

  @override
  Future<ShellForwardResult> forwardJob(String job) {
    forwardCalls++;
    final c = Completer<ShellForwardResult>();
    forwards.add(c);
    return c.future;
  }

  @override
  Future<ShellCompleteResult> completeText(String text, AgentKind agent) async =>
      const ShellCompleteResult(cwd: '/home/u/atlas/web', env: 'login', history: [], commands: ['git']);

  @override
  Future<ChatFilesResult> listFiles(String query, AgentKind agent) async =>
      const ChatFilesResult(root: '/home/u/atlas/web', files: [], complete: true);
}

ShellJobEvent ev(
  String job,
  String state, {
  String? output,
  String? tail,
  int omitted = 0,
  int? exit,
  String? reason,
}) => ShellJobEvent(
  job: job,
  state: state,
  output: output,
  tail: tail ?? '',
  omittedBytes: omitted,
  exit: exit,
  reason: reason,
  env: state == 'running' ? null : 'login',
  elapsedMs: state == 'running' ? null : 1200,
);

void main() {
  const agent = AgentKind.claude;

  test('a run starts, takes its job and directory, and its events in order', () async {
    final s = Manual();
    final key = s.run('make', agent: agent);
    expect(s.runs.single.state, ShellRunState.starting);
    s.runs$.single.complete(const ShellRunResult(job: 'sj_1', cwd: '/home/u/atlas/web'));
    await pumpEventQueue();
    expect(s.runOf(key)!.state, ShellRunState.running);
    expect(s.runOf(key)!.job, 'sj_1');
    expect(s.dir, '/home/u/atlas/web');
    expect(s.apply(ev('sj_1', 'running', output: 'a\n')), isTrue);
    expect(s.apply(ev('sj_1', 'running', output: 'b\n')), isTrue);
    expect(s.apply(ev('sj_1', 'done', exit: 2)), isTrue);
    final r = s.runOf(key)!;
    expect(
      (r.state, r.exit, r.head, r.env, r.took),
      (ShellRunState.done, 2, 'a\nb\n', 'login', const Duration(milliseconds: 1200)),
    );
    expect(s.apply(ev('sj_1', 'running', output: 'late')), isFalse, reason: 'it ended');
  });

  test('each tail takes the place of the one before; failed is a timeout or a start', () async {
    final s = Manual();
    s.run('a', agent: agent);
    s.run('b', agent: agent);
    s.runs$[0].complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    s.runs$[1].complete(const ShellRunResult(job: 'sj_2', cwd: '/w'));
    await pumpEventQueue();
    s.apply(ev('sj_1', 'running', tail: 'x', omitted: 10));
    s.apply(ev('sj_1', 'failed', tail: 'y', omitted: 20, reason: 'timeout'));
    s.apply(ev('sj_2', 'failed', reason: 'start'));
    expect((s.runs[0].state, s.runs[0].tail, s.runs[0].omitted), (ShellRunState.timeout, 'y', 20));
    expect(s.runs[1].state, ShellRunState.startFailed);
  });

  test('events that come before shell.run answers wait in the router', () async {
    final router = ShellJobRouter();
    final s = Manual(router: router);
    final key = s.run('make', agent: agent);
    router.event(ev('sj_7', 'running', output: 'early\n'));
    router.event(ev('sj_7', 'done', exit: 0));
    s.runs$.single.complete(const ShellRunResult(job: 'sj_7', cwd: '/w'));
    await pumpEventQueue();
    expect((s.runOf(key)!.state, s.runOf(key)!.head), (ShellRunState.done, 'early\n'));
  });

  test('refusals: what each answer means', () async {
    final s = Manual();
    final keys = [for (var i = 0; i < 5; i++) s.run('c$i', agent: agent)];
    s.runs$[0].completeError(const RpcError(ShellErrors.busy, 'busy'));
    s.runs$[1].completeError(const RpcError(ShellErrors.notFound, 'not_found'));
    s.runs$[2].completeError(const RpcError(ShellErrors.methodNotFound, 'method_not_found'));
    s.runs$[3].completeError(const LinkFailure('closed'));
    s.runs$[4].complete(const ShellRunResult(reason: 'noAgent'));
    await pumpEventQueue();
    expect(
      [for (final k in keys) s.runOf(k)!.refusal],
      [ShellRefusal.busy, ShellRefusal.noDir, ShellRefusal.unsupported, ShellRefusal.offline, ShellRefusal.noAgent],
    );
    expect(s.runs.every((r) => r.state == ShellRunState.refused && r.ended), isTrue);
  });

  test('five are kept; those still running stay past them', () async {
    final s = Manual();
    final first = s.run('long', agent: agent);
    s.runs$.single.complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    await pumpEventQueue();
    for (var i = 0; i < 6; i++) {
      s.run('quick $i', agent: agent);
      s.runs$.last.completeError(const RpcError(ShellErrors.busy, 'busy'));
      await pumpEventQueue();
    }
    expect(s.runs, hasLength(QuickShell.kept));
    expect(s.runs.first.key, first, reason: 'running, it stays');
    expect(s.runs.map((r) => r.command).skip(1), ['quick 2', 'quick 3', 'quick 4', 'quick 5']);
  });

  test('a lost connection ends what ran on it; its results can no longer be forwarded', () async {
    final s = Manual();
    final done = s.run('a', agent: agent), going = s.run('b', agent: agent), asked = s.run('c', agent: agent);
    s.runs$[0].complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    s.runs$[1].complete(const ShellRunResult(job: 'sj_2', cwd: '/w'));
    await pumpEventQueue();
    s.apply(ev('sj_1', 'done', exit: 0));
    expect(s.runOf(done)!.forwardable, isTrue);
    s.lostConnection();
    expect(s.runOf(going)!.state, ShellRunState.lost);
    expect(s.runOf(done)!.stale, isTrue);
    expect(s.apply(ev('sj_2', 'done', exit: 0)), isFalse, reason: 'a job number of the old serve');
    // Answered after the connection went: it died with that serve.
    s.runs$[2].complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    await pumpEventQueue();
    expect(s.runOf(asked)!.state, ShellRunState.lost);
    expect(await s.forward(done), isNull);
    expect(s.runOf(done)!.forward, ShellForward.gone);
    expect(s.forwardCalls, 0, reason: 'not asked of the new serve');
  });

  test('forward: the text, or why not', () async {
    final s = Manual();
    final a = s.run('a', agent: agent), b = s.run('b', agent: agent);
    s.runs$[0].complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    s.runs$[1].complete(const ShellRunResult(job: 'sj_2', cwd: '/w'));
    await pumpEventQueue();
    expect(await s.forward(a), isNull, reason: 'still running');
    expect(s.forwardCalls, 0);
    s.apply(ev('sj_1', 'done', exit: 0));
    s.apply(ev('sj_2', 'canceled'));
    final got = s.forward(a);
    expect(s.runOf(a)!.forward, ShellForward.busy);
    s.forwards.single.complete(const ShellForwardResult(text: 'I ran this'));
    expect(await got, 'I ran this');
    expect(s.runOf(a)!.forward, ShellForward.none);
    final gone = s.forward(b);
    s.forwards.last.completeError(const RpcError(ShellErrors.notFound, 'not_found'));
    expect(await gone, isNull);
    expect(s.runOf(b)!.forward, ShellForward.gone);
  });

  test('seen: only what has ended, once', () async {
    final s = Manual();
    final a = s.run('a', agent: agent), b = s.run('b', agent: agent);
    s.runs$[0].complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    s.runs$[1].complete(const ShellRunResult(job: 'sj_2', cwd: '/w'));
    await pumpEventQueue();
    s.apply(ev('sj_1', 'done', exit: 0));
    var heard = 0;
    s.addListener(() => heard++);
    s.see([a, b]);
    expect((s.runOf(a)!.seen, s.runOf(b)!.seen), (true, false), reason: 'b still runs');
    s.see([a]);
    expect(heard, 1, reason: 'nothing changed the second time');
  });

  test('stop asks to cancel a running job only', () async {
    final s = Manual();
    final a = s.run('a', agent: agent);
    s.cancel(a);
    expect(s.stopped, isEmpty, reason: 'no job yet');
    s.runs$.single.complete(const ShellRunResult(job: 'sj_1', cwd: '/w'));
    await pumpEventQueue();
    s.cancel(a);
    await pumpEventQueue();
    expect(s.stopped, ['sj_1']);
  });

  test('completion and files say where commands run; failures are failures', () async {
    final s = Manual();
    final c = await s.complete('g', agent: agent);
    expect((c.text, c.failed), ('g', false));
    expect(c.commands, ['git']);
    expect(s.dir, '/home/u/atlas/web');
    expect((await NoShells().of('x').complete('g', agent: agent)).failed, isTrue);
    expect(NoShells().of('x').available, isFalse);
  });

  testWidgets('the fakes: a scripted run goes through the router to its end', (tester) async {
    final shells = FakeShells(DateTime(2026, 11, 14));
    final s = shells.of('a');
    final key = s.run('go test ./...', agent: agent);
    await tester.pump(const Duration(milliseconds: 100));
    expect(s.runOf(key)!.state, ShellRunState.running);
    await tester.pump(const Duration(seconds: 2));
    final r = s.runOf(key)!;
    expect((r.state, r.exit), (ShellRunState.done, 1));
    expect(r.head, contains('--- FAIL: TestTags'));
    expect(identical(shells.of('a'), s), isTrue, reason: 'one per session');
  });
}
