import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/fake_two.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/merged.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart' show LinkFailure;

HistoryEntry _entry(String title, DateTime at) =>
    HistoryEntry(title: title, at: at, agent: AgentKind.claude, id: title, cwd: '/w', path: '/r/$title.jsonl');

ContentConversation _found(String title, DateTime at) => ContentConversation(entry: _entry(title, at));

void main() {
  final now = fixedNow;
  late FakeSessions a, b;
  late ServerSessions wa, wb;
  late MergedSessions merged;

  setUp(() {
    a = FakeSessions(typicalSessions(now));
    b = FakeSessions(secondSessions(now));
    wa = ServerSessions('hk', a, name: ValueNotifier('dev-hk'));
    wb = ServerSessions('sg', b, name: ValueNotifier('gpu-sg'));
    merged = MergedSessions()..parts = [wa, wb];
  });

  test('ids carry their server; each session goes back to its own', () {
    final ids = merged.sessions.map((s) => s.id).toList();
    expect(ids, contains(sessionKey('hk', r'$1')));
    expect(ids, contains(sessionKey('sg', r'$1')));
    expect(merged.sessions.where((s) => s.server == 'sg').map((s) => s.serverName).toSet(), {'gpu-sg'});
    merged.markSeen(sessionKey('sg', r'$3'));
    expect(b.seen, [r'$3']);
    expect(a.seen, isEmpty);
    // A server no longer kept finds nothing.
    expect(wa.sessions.where((s) => s.id == sessionKey('sg', r'$1')), isEmpty);
  });

  test('what belongs to one server is not asked of several', () {
    expect(() => merged.addProject('/x'), throwsStateError);
    expect(() => merged.start(AgentKind.claude, '/x'), throwsStateError);
    expect(merged.candidates, isEmpty);
    expect(merged.launching, Launching.unknown);
    merged.parts = [wa];
    merged.addProject('/x');
    expect(a.projects.map((p) => p.path), contains('/x'));
  });

  test('a search asks both; the newest first, how far it reached, the server not searched', () async {
    a.contentPages.add(
      ContentPage(
        conversations: [_found('older', now.subtract(const Duration(days: 3)))],
        next: 'a1',
        reached: now.subtract(const Duration(days: 5)),
      ),
    );
    b.contentPages.add(
      ContentPage(
        conversations: [_found('newer', now.subtract(const Duration(days: 1)))],
        next: 'b1',
        reached: now.subtract(const Duration(days: 2)),
      ),
    );
    final first = await merged.searchContent('x');
    expect(first.conversations.map((c) => c.entry.title), ['newer', 'older']);
    expect(first.conversations.first.entry.server, 'sg');
    // What is older than the latest of the two is not searched on both yet.
    expect(first.reached, now.subtract(const Duration(days: 2)));
    expect(first.skipped, isEmpty);

    // The next round: dev-hk is done, gpu-sg has gone.
    a.contentPages.add(const ContentPage());
    b.contentError = const LinkFailure('stream closed');
    final second = await merged.searchContent('x', cursor: first.next);
    expect(a.contentSearches.last.$4, 'a1');
    expect(b.contentSearches.last.$4, 'b1');
    expect(second.next, isNull);
    expect(second.skipped, [(name: 'gpu-sg', offline: true)]);

    // Neither answers: as the server says.
    a.contentError = StateError('x');
    expect(() => merged.searchContent('x'), throwsStateError);
  });

  test('one server keeps the cursor as the server wrote it', () async {
    merged.parts = [wa];
    a.contentPages.add(const ContentPage(next: 'plain'));
    final page = await merged.searchContent('x');
    expect(page.next, 'plain');
    await merged.searchContent('x', cursor: 'plain');
    expect(a.contentSearches.last.$4, 'plain');
  });

  test('the two-server fixture: activity of both, newest first', () {
    final two = FakeTwo();
    final at = [for (final e in two.store.sessions.activity) e.at];
    expect(at, [...at]..sort((x, y) => y.compareTo(x)));
  });

  test('an id without its server, with several, or of one not kept, reaches no server', () async {
    expect(await merged.close(r'$1'), Closed.gone);
    merged.markSeen(r'$1');
    expect(a.seen, isEmpty);
    expect(b.seen, isEmpty);
    expect(await merged.close(sessionKey('gone', r'$1')), Closed.gone);
    // With one server it is that one's, as before.
    merged.parts = [wa];
    merged.markSeen(r'$3');
    expect(a.seen, [r'$3']);
  });

  test('chats and prompts of a server not kept: nothing read, sent, pressed or thrown', () async {
    final two = FakeTwo();
    for (final id in [r'$1', sessionKey('gone', r'$1')]) {
      final chat = two.store.chats.open(id);
      expect(chat, isA<UnavailableChat>());
      expect((await chat.send('x')).reason, isNotNull);
      expect(chat.attachments, isA<NoAttachments>());
      expect(two.store.prompts.current(id), isNull);
      expect((await two.store.prompts.sendKeys(id, token: 't', keys: const ['1'])).reason, isNotNull);
    }
    expect(
      two.store.chats.openRecord(agent: AgentKind.claude, path: '/r/x.jsonl', server: 'gone'),
      isA<UnavailableChat>(),
    );
    // None left at all.
    final none = MergedPrompts(() => {});
    expect(none.current(r'$1'), isNull);
    none.watch(r'$1').close();
    expect(MergedChats(() => {}).open(r'$1'), isA<UnavailableChat>());
  });
}
