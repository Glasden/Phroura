import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  test('tmux snapshots carry the coordinator role across JSON', () {
    final snapshot = TmuxSnapshot.fromJson({
      'sessions': [
        {'id': r'$1', 'role': 'coordinator'},
      ],
    });

    expect(snapshot.sessions.single.role, 'coordinator');
    expect(TmuxSnapshot.fromJson(snapshot.toJson()).sessions.single.role, 'coordinator');
  });

  test('session records carry the coordinator role across JSON', () {
    final record = SessionRecord.fromJson({'id': 'conversation', 'role': 'coordinator'});

    expect(record.role, 'coordinator');
    expect(SessionRecord.fromJson(record.toJson()).role, 'coordinator');
  });

  test('snapshots and records omit absent or unknown roles', () {
    for (final json in <JsonMap>[
      {},
      {'role': null},
      {'role': ''},
      {'role': 'future'},
      {'role': 42},
      {
        'role': ['coordinator'],
      },
    ]) {
      final session = TmuxSession.fromJson(json);
      final record = SessionRecord.fromJson(json);
      expect(session.role, isNull);
      expect(record.role, isNull);
      expect(session.toJson(), isNot(contains('role')));
      expect(record.toJson(), isNot(contains('role')));
    }
  });
}
