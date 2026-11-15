import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/format.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura_core/phroura_core.dart';

// The conversation read as turns (DESIGN §9.20, DESIGN-mobile §5.2, §5.3),
// without a screen.

Transcript of(String id) {
  final s = FakeChats(fixedNow).open(id).state;
  return Transcript(s.rows, agents: s.agents, delegations: s.delegations);
}

var _offset = 0;
ChatRow row(String kind, Map<String, Object?> fields) =>
    ChatRow.fromJson({'offset': _offset += 10, 'kind': kind, ...fields});

void main() {
  test('a user row starts a turn; the reply is the text after the last step', () {
    final tr = of(r'$2');
    expect(tr.turns, hasLength(2));
    final done = tr.turns[0];
    expect(done.end, TurnEnd.done);
    expect(done.took, const Duration(seconds: 94));
    expect(done.steps, 5);
    expect(done.replyText.single.text, startsWith('修好了'));
    expect(done.process.where((r) => r.kind == 'text'), isEmpty);

    final open = tr.turns[1];
    expect(open.end, TurnEnd.open);
    expect(open.steps, 3);
    expect(open.subagents.single.id, 'a1f0c2');
  });

  test('changes are merged by path, in the order first seen', () {
    final changes = of(r'$2').turns[0].changes;
    expect(changes.map((c) => c.path), [
      '/home/u/atlas/web/src/search/useTagFilter.ts',
      '/home/u/atlas/web/src/search/useTagFilter.test.ts',
    ]);
    expect([changes[0].added, changes[0].removed], [1, 1]);
    expect([changes[1].added, changes[1].removed], [9, 0]);
  });

  test('a failed edit is not a change', () {
    final tr = Transcript([
      row('user', {'text': 'go'}),
      row('toolUse', {'toolId': 'e1', 'tool': 'Edit', 'summary': '/a.go'}),
      row('toolResult', {'toolId': 'e1', 'error': true, 'text': 'no match'}),
      row('text', {'text': 'done'}),
      row('notice', {'notice': 'turnEnd', 'durationMs': 1000}),
    ]);
    expect(tr.turns.single.changes, isEmpty);
    expect(tr.turns.single.steps, 1);
  });

  test('the text before a question it waits on is the reply so far', () {
    final t = of(r'$1').turns.single;
    expect(t.end, TurnEnd.open);
    expect(t.interim.single.text, startsWith('\x60GET /orders\x60'));
    expect(t.reply, isEmpty);
  });

  test('while a turn is open, what it said last among its steps is shown; ended, none', () {
    final rows = [
      row('user', {'text': 'go'}),
      row('text', {'text': 'first'}),
      row('toolUse', {'toolId': 'a', 'tool': 'Read', 'summary': '/a.go'}),
      row('toolResult', {'toolId': 'a', 'text': 'x'}),
      row('text', {'text': 'second'}),
      row('thinking', {'text': 'hm'}),
      row('toolUse', {'toolId': 'b', 'tool': 'Bash', 'summary': 'go test'}),
    ];
    final open = Transcript(rows).turns.single;
    expect(open.interim.single.text, 'second');
    expect(open.reply, isEmpty);

    // Words at its end are the reply so far, and take the place of the rest.
    final saying = Transcript([
      ...rows,
      row('toolResult', {'toolId': 'b', 'text': 'ok'}),
      row('text', {'text': 'third'}),
    ]);
    expect(saying.turns.single.interim, isEmpty);
    expect(saying.turns.single.replyText.single.text, 'third');

    final stopped = Transcript([
      ...rows,
      row('notice', {'notice': 'interrupted'}),
    ]);
    expect(stopped.turns.single.interim, isEmpty);
    expect(stopped.turns.single.live, isNull);
  });

  test('an open turn says what it does now', () {
    final at = DateTime.utc(2026, 11, 15, 10);
    String time(int s) => at.add(Duration(seconds: s)).toIso8601String();
    final rows = [
      row('user', {'text': 'go', 'at': time(0)}),
    ];
    LiveStep live() => Transcript(rows).turns.single.live!;
    expect(live().kind, LiveKind.thinking);
    expect(live().since, at);

    // Two calls at once: the later one still running is the one it says.
    rows.addAll([
      row('toolUse', {'toolId': 'a', 'tool': 'Read', 'summary': '/a.go', 'at': time(1)}),
      row('toolUse', {'toolId': 'b', 'tool': 'Bash', 'summary': 'go test', 'at': time(2)}),
    ]);
    expect(live().use!.toolId, 'b');
    expect(live().since, at.add(const Duration(seconds: 2)));
    rows.add(row('toolResult', {'toolId': 'b', 'text': 'ok', 'at': time(3)}));
    expect(live().use!.toolId, 'a');
    rows.add(row('toolResult', {'toolId': 'a', 'text': 'x', 'at': time(4)}));
    expect(live().kind, LiveKind.thinking);
    expect(live().since, at.add(const Duration(seconds: 4)));

    // A call that never got its result stops counting once the agent went on.
    rows.addAll([
      row('toolUse', {'toolId': 'lost', 'tool': 'Bash', 'summary': 'sleep 1', 'at': time(5)}),
      row('text', {'text': 'next', 'at': time(6)}),
    ]);
    expect(live().kind, LiveKind.thinking);

    // Code Mode: Poll waits for the code before it, and says that code's words.
    rows.addAll([
      row('toolUse', {'toolId': 'r', 'tool': 'REPL', 'script': true, 'title': 'Run the tests', 'at': time(7)}),
      row('toolResult', {'toolId': 'r', 'text': '(dispatched #1)', 'at': time(8)}),
      row('toolUse', {'toolId': 'p', 'tool': 'Poll', 'script': true, 'at': time(9)}),
    ]);
    expect(live().kind, LiveKind.tool);
    expect(live().use!.title, 'Run the tests');
    expect(live().since, at.add(const Duration(seconds: 9)));

    // A question it waits on is not a call that runs.
    rows.addAll([
      row('toolResult', {'toolId': 'p', 'text': 'done', 'at': time(10)}),
      row('toolUse', {'toolId': 'q', 'tool': 'AskUserQuestion', 'summary': 'which?', 'at': time(11)}),
    ]);
    expect(live().kind, LiveKind.asking);
  });

  test('a turn that ended on an API error failed; one interrupted says so', () {
    final tr = of(r'$6');
    expect(tr.turns.last.end, TurnEnd.failed);
    final interrupted = Transcript([
      row('user', {'text': 'go'}),
      row('toolUse', {'toolId': 'b', 'tool': 'Bash', 'summary': 'sleep 60'}),
      row('notice', {'notice': 'interrupted', 'durationMs': 4000}),
    ]);
    expect(interrupted.turns.single.end, TurnEnd.interrupted);
    expect(interrupted.turns.single.took, const Duration(seconds: 4));
  });

  test('a delegated result heads the turn its notice began, with the pictures read', () {
    final t = of(r'$6').turns.first;
    expect(t.user, isNull);
    expect(t.notice, isNotNull);
    final head = t.heads.single as DelegationResultHead;
    expect(head.round.verdict, 'done');
    expect(head.round.files, hasLength(4));
    expect(t.images, hasLength(2));
    expect(t.images.first.label, '/home/u/atlas/api/shots/export-button.png');
  });

  test('a delegation, a workflow and subagents are placed where they were called', () {
    final tr = of('f2');
    final t = tr.turns.single;
    expect(t.tasks.single.name, 'orders-export');
    expect(t.unreported, isEmpty);
    expect(t.workflows.single.name, 'review-export');
    expect(t.subagents.map((s) => s.id), ['b11a', 'b22b']);
    expect(awaitedDelegation(t.process.last), 'orders-export');
  });

  test('a settled round no notice brought back shows under its task', () {
    final s = FakeChats(fixedNow).open('f2').state;
    final rounds = (FakeChats(fixedNow).open(r'$6').state.delegations!['rounds']! as List).cast<Map<String, Object?>>();
    final unreported = {...rounds.single}..remove('reported');
    final tr = Transcript(
      s.rows,
      agents: s.agents,
      delegations: {
        'rounds': [unreported],
      },
    );
    expect(tr.turns.single.unreported.single.verdict, 'done');
  });

  test('a script that wraps calls shown on their own is no step', () {
    final tr = Transcript([
      row('user', {'text': 'go'}),
      row('toolUse', {'toolId': 's', 'tool': 'exec_command', 'summary': 'python3 run.py', 'script': true}),
      row('toolUse', {'toolId': 'n1', 'tool': 'exec_command', 'summary': 'ls', 'nested': true}),
      row('toolResult', {'toolId': 'n1', 'text': 'a'}),
      row('toolResult', {'toolId': 's', 'text': ''}),
    ]);
    final t = tr.turns.single;
    expect(tr.isWrapper(tr.uses['s']!, t), isTrue);
    expect(t.steps, 1);
  });

  test('rows before the first user row make a turn of their own; compactions go with them', () {
    final tr = of(r'$7');
    expect(tr.turns.first.user, isNull);
    expect(tr.turns.first.reply.last.notice, 'compacted');
    expect(tr.turns, hasLength(3));
  });

  test('the words of a step', () {
    expect(toolKind('Read'), ToolKind.read);
    expect(toolKind('apply_patch'), ToolKind.edit);
    expect(toolKind('exec_command'), ToolKind.run);
    expect(toolKind('Task'), ToolKind.agent);
    expect(toolKind('Mystery'), ToolKind.other);
    expect(lineCount('a\nb\n'), 2);
    expect(lineCount(''), 0);
    expect(passedCount('Tests  14 passed (14)'), 14);
    expect(passedCount('ok'), isNull);
  });

  group('given the transcript it replaces', () {
    List<ChatRow> two() => [
      row('user', {'text': 'one'}),
      row('toolUse', {'toolId': 'a', 'tool': 'Read', 'summary': '/a.go'}),
      row('toolResult', {'toolId': 'a', 'text': 'x'}),
      row('text', {'text': 'done'}),
      row('notice', {'notice': 'turnEnd', 'durationMs': 1000}),
      row('user', {'text': 'two'}),
      row('toolUse', {'toolId': 'b', 'tool': 'Bash', 'summary': 'go test'}),
    ];

    test('turns that show the same are the turns they were', () {
      final rows = two();
      final was = Transcript(rows);
      final now = Transcript(rows, previous: was);
      expect(now.turns[0], same(was.turns[0]));
      expect(now.turns[1], same(was.turns[1]));
    });

    test('a result, a row or an end makes its turn another one, and no other', () {
      final rows = two();
      var was = Transcript(rows);
      rows.add(row('toolResult', {'toolId': 'b', 'text': 'ok'}));
      var now = Transcript(rows, previous: was);
      expect(now.turns[0], same(was.turns[0]));
      expect(now.turns[1], isNot(same(was.turns[1])));
      expect(now.results['b'], isNotNull);

      was = now;
      rows.add(row('text', {'text': 'passed'}));
      now = Transcript(rows, previous: was);
      expect(now.turns[0], same(was.turns[0]));
      expect(now.turns[1], isNot(same(was.turns[1])));

      // No row of its own changed, but it is no longer the last: it ended.
      was = now;
      expect(was.turns[1].ended, isFalse);
      rows.add(row('user', {'text': 'three'}));
      now = Transcript(rows, previous: was);
      expect(now.turns[0], same(was.turns[0]));
      expect(now.turns[1], isNot(same(was.turns[1])));
      expect(now.turns[1].ended, isTrue);
    });

    test('earlier rows leave the later turns as they were, at their new places', () {
      final rows = two();
      final was = Transcript(rows.skip(5));
      final now = Transcript(rows, previous: was);
      expect(now.turns, hasLength(2));
      expect(now.turns[1], same(was.turns[0]));
      expect(now.turns[1].index, 1);
      expect(now.turnOf(rows.last), same(now.turns[1]));
    });

    test('rows that join a turn at its top make it another one', () {
      final rows = two();
      final was = Transcript(rows.skip(2));
      final now = Transcript(rows, previous: was);
      expect(now.turns[0], isNot(same(was.turns[0])));
      expect(now.turns[0].user, isNotNull);
      expect(now.turns[1], same(was.turns[1]));
    });

    test('the snapshot beside the rows replaces the turns that show it', () {
      final rows = [
        row('user', {'text': 'one'}),
        row('text', {'text': 'done'}),
        row('notice', {'notice': 'turnEnd'}),
        row('user', {'text': 'two'}),
        row('toolUse', {'toolId': 'ag', 'tool': 'Task', 'summary': 'look'}),
      ];
      Map<String, Object?> agents(String state) => {
        'subagents': [
          {'id': 's1', 'toolId': 'ag', 'state': state},
        ],
      };
      final running = agents('running');
      final was = Transcript(rows, agents: running);
      expect(was.turns[1].subagents.single.state, 'running');

      // The same snapshot: it is not read again.
      final again = Transcript(rows, agents: running, previous: was);
      expect(again.subagents, same(was.subagents));
      expect(again.turns[1], same(was.turns[1]));

      final now = Transcript(rows, agents: agents('done'), previous: again);
      expect(now.turns[0], same(was.turns[0]));
      expect(now.turns[1], isNot(same(was.turns[1])));
      expect(now.turns[1].subagents.single.state, 'done');
    });
  });

  test('paths and times as the page writes them', () {
    expect(relPath('/home/u/atlas/web/src/a.ts', '/home/u/atlas/web'), 'src/a.ts');
    expect(relPath('/home/u/other/b.ts', '/home/u/atlas/web'), '~/other/b.ts');
    expect(relPath('/etc/hosts', null), '/etc/hosts');
    expect(clock(const Duration(seconds: 12)), '0:12');
    expect(clock(const Duration(minutes: 4, seconds: 31)), '4:31');
    expect(clock(const Duration(hours: 1, minutes: 2, seconds: 3)), '1:02:03');
  });
}
