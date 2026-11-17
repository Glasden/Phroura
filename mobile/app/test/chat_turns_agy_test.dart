import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura_core/phroura_core.dart';

void main() {
  test('wake begins a turn; info remains in that turn', () {
    var offset = 0;
    ChatRow row(String kind, Map<String, Object?> fields) =>
        ChatRow.fromJson({'offset': offset += 10, 'kind': kind, ...fields});
    final user = row('user', {'text': 'go', 'at': '2026-11-16T10:00:00Z'});
    final done = row('text', {'text': 'done'});
    final wake = row('notice', {'notice': 'wake', 'text': 'child reply', 'at': '2026-11-16T10:00:10Z'});
    final info = row('notice', {'notice': 'info', 'text': 'still this turn'});
    final ack = row('text', {'text': 'ack', 'at': '2026-11-16T10:00:13Z'});
    final end = row('notice', {'notice': 'turnEnd'});
    final task = row('notice', {'notice': 'task', 'toolId': 's11', 'text': 'task finished'});
    final tr = Transcript([
      user,
      done,
      wake,
      info,
      ack,
      end,
      task,
      row('text', {'text': 'working'}),
    ]);
    expect(tr.turns, hasLength(3));
    expect(tr.turns[0].user, same(user));
    expect(tr.turns[0].end, TurnEnd.done);
    final t = tr.turns[1];
    expect(t.user, isNull);
    expect(t.notice, same(wake));
    expect(t.rows, contains(info));
    expect(t.startedAt, DateTime.utc(2026, 11, 16, 10, 0, 10));
    expect(t.took, const Duration(seconds: 3));
    expect(t.end, TurnEnd.done);
    expect(tr.turnOf(wake), same(t));
    expect(tr.turnOf(info), same(t));
    expect(tr.turns[2].notice, same(task));
    expect(tr.turns[2].end, TurnEnd.open);
    expect(Transcript([wake]).turns.single.notice, same(wake));
  });

  test('native tool names classify and count successful file changes', () {
    const groups = {
      ToolKind.read: ['read_file', 'view_file'],
      ToolKind.write: ['write_file', 'write_to_file'],
      ToolKind.edit: ['edit_file', 'replace_file_content', 'multi_replace_file_content'],
      ToolKind.run: ['run_command'],
    };
    for (final entry in groups.entries) {
      for (final tool in entry.value) {
        expect(toolKind(tool), entry.key, reason: tool);
        var offset = 0;
        ChatRow row(String kind, Map<String, Object?> fields) =>
            ChatRow.fromJson({'offset': offset += 10, 'kind': kind, ...fields});
        final tr = Transcript([
          row('user', {'text': 'go'}),
          row('toolUse', {'tool': tool, 'toolId': 's1', 'summary': '/a'}),
          row('toolResult', {'toolId': 's1', 'added': 3, 'removed': 1}),
          row('toolUse', {'tool': tool, 'toolId': 's2', 'summary': '/failed'}),
          row('toolResult', {'toolId': 's2', 'error': true}),
        ]);
        final changes = tr.turns.single.changes;
        if (entry.key == ToolKind.write || entry.key == ToolKind.edit) {
          expect(changes, hasLength(1));
          expect(changes.single.path, '/a');
          expect(changes.single.added, 3);
          expect(changes.single.removed, 1);
        } else {
          expect(changes, isEmpty);
        }
      }
    }
  });
}
