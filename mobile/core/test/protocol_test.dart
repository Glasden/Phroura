import 'dart:convert';
import 'dart:io';
import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  final copies = jsonMap(
    jsonDecode(File('test/fixtures/protocol_vectors.json').readAsStringSync()),
  );
  test('frozen §6.2, §6.5, §6.13 vectors remain verbatim in protocol.md', () {
    final doc = File('../../docs/protocol.md').readAsStringSync();
    for (final entry in copies.entries) {
      expect(doc, contains(entry.value as String), reason: entry.key);
    }
  });
  test('hello and tmux session examples', () {
    // Remove JSONC comments, then isolate the multiline result/session objects.
    final hello = (copies['6.2.0'] as String).split('// ← 终端\n')[1];
    expect(jsonMap(jsonMap(jsonDecode(hello))['result'])['protocol'], 1);
    final tmux = (copies['6.5.1'] as String).replaceAll(
      RegExp(r'//[^\n]*'),
      '',
    );
    final s = TmuxSession.fromJson(jsonMap(jsonDecode(tmux)));
    expect(s.name, 'ph-web-1');
    expect(s.windows.single.panes.single.agent!.pid, 4712);
    expect(TmuxSession.fromJson(s.toJson()).toJson(), s.toJson());
    final snapshot = TmuxSnapshot(socket: '/fixture', sessions: [s]);
    expect(
      TmuxSnapshot.fromJson(snapshot.toJson()).toJson(),
      snapshot.toJson(),
    );
  });
  test('every chat.rows, history and ChatRow vector roundtrips', () {
    int updates = 0, rows = 0;
    for (final key in ['6.13.0', '6.13.1']) {
      for (final line in (copies[key] as String).split('\n')) {
        if (!line.startsWith('{')) continue;
        final j = jsonMap(jsonDecode(line));
        if (j['method'] == 'chat.rows') {
          final u = ChatUpdate.fromJson(jsonMap(j['params']));
          expect(ChatUpdate.fromJson(u.toJson()).toJson(), u.toJson());
          updates++;
        } else if (j.containsKey('offset')) {
          final r = ChatRow.fromJson(j);
          for (final e in j.entries) {
            expect(r.toJson()[e.key], e.value);
          }
          rows++;
        } else if (j.containsKey('start')) {
          final h = ChatHistoryPage.fromJson(j);
          expect(h.toJson(), j);
        }
      }
    }
    expect(updates, greaterThan(10));
    expect(rows, greaterThan(10));
  });
  test('the agent says what it waits for (§6.5, ADR-0050)', () {
    final a = PaneAgent.fromJson({
      'kind': 'claude',
      'pid': 4712,
      'state': 'waiting',
      'waiting': 'question',
    });
    expect(a.waiting, 'question');
    expect(PaneAgent.fromJson(a.toJson()).toJson(), a.toJson());
    expect(PaneAgent.fromJson({'kind': 'claude', 'pid': 1}).waiting, isNull);
  });
  test('unknown row kinds and fields survive isolate JSON roundtrip', () {
    final j = {
      'offset': 9,
      'kind': 'futureKind',
      'futureField': {
        'a': [1, 2],
      },
    };
    final r = ChatRow.fromJson(jsonMap(jsonDecode(jsonEncode(j))));
    expect(r.kind, 'futureKind');
    expect(r.raw['futureField'], j['futureField']);
    expect(ChatRow.fromJson(r.toJson()).raw['futureField'], j['futureField']);
  });
  test('status and agent events roundtrip', () {
    final now = DateTime.utc(2026);
    final s = LinkStatus(
      phase: LinkPhase.online,
      hostKey: 'SHA256:x',
      hello: {'protocol': 1},
      onlineSince: now,
    );
    expect(LinkStatus.fromJson(s.toJson()).toJson(), s.toJson());
    final e = AgentEvent(
      kind: AgentEventKind.needsYou,
      sessionName: 'fixture',
      paneId: '%1',
      agent: 'claude',
      path: '/fixture',
      at: now,
      whileOffline: true,
    );
    expect(AgentEvent.fromJson(e.toJson()).toJson(), e.toJson());
  });
  test('model replacement discards stale display name/window', () {
    final state = ChatState();
    state.apply(
      const ChatUpdate(
        model: {'id': 'a', 'name': 'A', 'window': 100, 'effort': 'high'},
      ),
    );
    state.apply(const ChatUpdate(model: {'id': 'b'}));
    expect(state.model, {'id': 'b', 'effort': 'high'});
    state.apply(const ChatUpdate(model: {'name': 'B', 'window': 200}));
    state.apply(const ChatUpdate(model: {'name': 'C'}));
    expect(state.model, {'name': 'C', 'effort': 'high'});
  });
  test(
    'chat accumulator applies reset, row identity, metadata, compaction',
    () {
      final state = ChatState();
      state.apply(
        const ChatUpdate(
          reset: true,
          rows: [ChatRow(offset: 1, text: 'a')],
          model: {'id': 'a', 'effort': 'high'},
          context: {'used': 50},
          meta: {'cwd': '/a'},
          agents: {'subagents': []},
        ),
      );
      state.apply(
        const ChatUpdate(
          rows: [
            ChatRow(offset: 1, text: 'b'),
            ChatRow(offset: 1, index: 1, notice: 'compacted'),
          ],
          model: {'effort': 'low'},
        ),
      );
      expect(state.rows.length, 2);
      expect(state.rows.first.text, 'b');
      expect(state.context, isNull);
      expect(state.model, {'id': 'a', 'effort': 'low'});
      state.apply(const ChatUpdate(reset: true));
      expect(state.rows, isEmpty);
      expect(state.meta, isNull);
      expect(state.model, isNull);
      expect(state.agents, isNull);
    },
  );
}
