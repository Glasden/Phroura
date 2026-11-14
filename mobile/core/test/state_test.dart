import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

TmuxSnapshot snap(
  String? state, {
  int pid = 10,
  bool hasPane = true,
  String socket = '/socket',
}) => TmuxSnapshot(
  socket: socket,
  sessions: [
    TmuxSession(
      name: 'fixture',
      path: '/fixture',
      windows: [
        TmuxWindow(
          panes: hasPane
              ? [
                  TmuxPane(
                    id: '%1',
                    agent: PaneAgent(kind: 'claude', pid: pid, state: state),
                  ),
                ]
              : [],
        ),
      ],
    ),
  ],
);
void main() {
  for (final row in <(String?, String?, AgentEventKind?)>[
    ('running', 'waiting', AgentEventKind.needsYou),
    ('idle', 'waiting', AgentEventKind.needsYou),
    (null, 'waiting', AgentEventKind.needsYou),
    ('waiting', 'waiting', null),
    ('running', 'idle', AgentEventKind.turnEnded),
    ('waiting', 'idle', null),
    ('idle', 'running', null),
    ('running', null, null),
  ]) {
    for (final offline in [false, true]) {
      test('${row.$1} -> ${row.$2}, offline=$offline', () {
        final now = DateTime.utc(2026);
        final events = diffAgentStates(
          snap(row.$1),
          snap(row.$2),
          whileOffline: offline,
          at: now,
        );
        expect(
          events.map((e) => e.kind).toList(),
          row.$3 == null ? [] : [row.$3],
        );
        if (events.isNotEmpty) {
          expect(events.single.whileOffline, offline);
          expect(events.single.at, now);
          expect(events.single.sessionName, 'fixture');
          expect(events.single.path, '/fixture');
        }
      });
    }
  }
  test(
    'first snapshot, replaced process, removed/new pane, changed socket establish baselines',
    () {
      expect(diffAgentStates(null, snap('waiting')), isEmpty);
      expect(
        diffAgentStates(snap('running'), snap('waiting', pid: 11)),
        isEmpty,
      );
      expect(
        diffAgentStates(snap('running'), snap('waiting', hasPane: false)),
        isEmpty,
      );
      expect(
        diffAgentStates(snap('running', hasPane: false), snap('waiting')),
        isEmpty,
      );
      expect(
        diffAgentStates(snap('running'), snap('waiting', socket: '/other')),
        isEmpty,
      );
    },
  );
}
