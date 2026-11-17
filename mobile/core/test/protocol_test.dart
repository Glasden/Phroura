import 'dart:convert';
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  final copies = jsonMap(jsonDecode(File('test/fixtures/protocol_vectors.json').readAsStringSync()));
  test('frozen protocol vectors remain verbatim in protocol.md', () {
    final doc = File('../../docs/protocol.md').readAsStringSync();
    for (final entry in copies.entries) {
      expect(doc, contains(entry.value as String), reason: entry.key);
    }
  });
  test('hello and tmux session examples', () {
    // Remove JSONC comments, then isolate the multiline result/session objects.
    final hello = (copies['6.2.0'] as String).split('// ← 终端\n')[1];
    expect(jsonMap(jsonMap(jsonDecode(hello))['result'])['protocol'], 1);
    final tmux = (copies['6.5.1'] as String).replaceAll(RegExp(r'//[^\n]*'), '');
    final s = TmuxSession.fromJson(jsonMap(jsonDecode(tmux)));
    expect(s.name, 'ph-web-1');
    expect(s.windows.single.panes.single.agent!.pid, 4712);
    expect(TmuxSession.fromJson(s.toJson()).toJson(), s.toJson());
    final snapshot = TmuxSnapshot(socket: '/fixture', sessions: [s]);
    expect(TmuxSnapshot.fromJson(snapshot.toJson()).toJson(), snapshot.toJson());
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
  test('launch.get and launch.start examples (§6.26)', () {
    final block = copies['6.26.0'] as String;
    expect(File('../../docs/protocol.md').readAsStringSync(), contains(block));
    final examples = _objects(block);
    expect(examples, hasLength(8));
    for (final index in [3, 4]) {
      final input = examples[index];
      final result = LaunchGetResult.fromJson(input);
      expect(result.order, ['claude', 'codex', 'pi', 'agy']);
      expect(result.agents.map((a) => a.kind), result.order);
      expect(result.agents.map((a) => a.source), everyElement(index == 3 ? 'terminal' : 'default'));
      expect(result.agents.first.roots, ['~/.claude', '~/.claude-profiles/*']);
      expect(result.agents[1].command, index == 3 ? 'command codex --yolo' : 'codex --no-daemon');
      expect(
        result.agents[1].resume,
        index == 3 ? 'command codex --yolo resume {id}' : 'codex --no-daemon resume {id}',
      );
      expect(result.at, index == 3 ? DateTime.utc(2026, 11, 17, 9) : isNull);
      final expected = {...input, if (result.at != null) 'at': result.at!.toIso8601String()};
      expect(result.toJson(), expected);
      expect(LaunchGetResult.fromJson(result.toJson()).toJson(), expected);
    }
    for (final index in [5, 6]) {
      final params = LaunchStartParams.fromJson(examples[index]);
      expect(params.toJson(), examples[index]);
      expect(LaunchStartParams.fromJson(params.toJson()).toJson(), examples[index]);
      expect(params.resume, index == 5 ? isNull : '0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b');
      expect(params.cols, index == 5 ? isNull : 120);
      expect(params.rows, index == 5 ? isNull : 36);
    }
    final started = LaunchStartResult.fromJson(examples[7]);
    expect(started.name, 'ph-proj-2');
    expect(started.toJson(), examples[7]);
    expect(LaunchStartResult.fromJson(started.toJson()).toJson(), examples[7]);
  });
  test('tmux.killSession snapshot identity roundtrips verbatim (§6.5)', () {
    final block = copies['6.5.2'] as String;
    expect(File('../../docs/protocol.md').readAsStringSync(), contains(block));
    final input = jsonMap(
      jsonDecode(block.split('\n').singleWhere((line) => line.startsWith('{') && line.contains('"id"'))),
    );
    final params = TmuxKillSessionParams.fromJson(input);
    expect(params.name, 'ph-web-2');
    expect(params.id, r'$5');
    expect(params.created, DateTime.utc(2026, 11, 6, 1));
    expect(params.toJson(), input);
    expect(TmuxKillSessionParams.fromJson(params.toJson()).toJson(), input);
  });
  test('the agent says what it waits for (§6.5, ADR-0050)', () {
    final a = PaneAgent.fromJson({'kind': 'claude', 'pid': 4712, 'state': 'waiting', 'waiting': 'question'});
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
    final s = LinkStatus(phase: LinkPhase.online, hostKey: 'SHA256:x', hello: {'protocol': 1}, onlineSince: now);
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
    state.apply(const ChatUpdate(model: {'id': 'a', 'name': 'A', 'window': 100, 'effort': 'high'}));
    state.apply(const ChatUpdate(model: {'id': 'b'}));
    expect(state.model, {'id': 'b', 'effort': 'high'});
    state.apply(const ChatUpdate(model: {'name': 'B', 'window': 200}));
    state.apply(const ChatUpdate(model: {'name': 'C'}));
    expect(state.model, {'name': 'C', 'effort': 'high'});
  });
  test('chat accumulator applies reset, row identity, metadata, compaction', () {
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
  });
}

// Parse successive multiline JSONC objects while preserving // inside strings.
List<JsonMap> _objects(String text) {
  final result = <JsonMap>[];
  var buffer = StringBuffer();
  var depth = 0, i = 0;
  var quoted = false, escaped = false;
  while (i < text.length) {
    final c = text[i++];
    if (!quoted && c == '/' && i < text.length && text[i] == '/') {
      while (i < text.length && text[i] != '\n') {
        i++;
      }
      continue;
    }
    if (depth == 0 && c != '{') continue;
    buffer.write(c);
    if (quoted) {
      if (escaped) {
        escaped = false;
      } else if (c == r'\') {
        escaped = true;
      } else if (c == '"') {
        quoted = false;
      }
    } else if (c == '"') {
      quoted = true;
    } else if (c == '{') {
      depth++;
    } else if (c == '}') {
      depth--;
      if (depth == 0) {
        result.add(jsonMap(jsonDecode(buffer.toString())));
        buffer = StringBuffer();
      }
    }
  }
  expect(depth, 0);
  return result;
}
