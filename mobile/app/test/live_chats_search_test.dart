import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

// The live side of the conversation search (ADR-0074, DESIGN-mobile §5.7):
// the search goes to the subscription, and a hit outside the rows held
// brings the stretch around it, which joins the live rows as it reaches them.

void main() {
  late FakeBackend backend;
  late LiveChats chats;
  setUp(() {
    backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    chats = LiveChats(backend: backend);
  });
  tearDown(() {
    chats.dispose();
    backend.dispose();
  });

  List<String?> texts(List<ChatRow> rows) => [for (final r in rows) r.text];

  /// The subscription's first load: rows from 1000 on.
  FakeBackendChat live() {
    final f = backend.feeds.single;
    f.add(
      const ChatUpdate(
        reset: true,
        start: 1000,
        end: 1200,
        rows: [
          ChatRow(offset: 1000, text: 'live a'),
          ChatRow(offset: 1100, text: 'live b'),
        ],
      ),
    );
    return f;
  }

  test('the search asks the subscription, once it has loaded', () async {
    final h = chats.open(r'$1');
    final f = backend.feeds.single;
    final hit = ChatSearchHit.fromJson(const {'offset': 400, 'index': 0, 'kind': 'user', 'match': 'tag'});
    f.onSearch = (text, scope, before) async => ChatSearchResult(hits: [hit], start: 0, end: 1200);
    final pending = h.search('tag', scope: SearchScope.all, before: 900);
    await flush();
    expect(f.searchRequests, isEmpty, reason: 'not before the first load');
    live();
    final r = await pending;
    expect(f.searchRequests.single, ('tag', SearchScope.all, 900));
    expect(r.hits.single.offset, 400);
  });

  test('a held row is there already; one outside them brings its stretch', () async {
    final h = chats.open(r'$1');
    final f = live();
    final first = h.epoch;
    expect(await h.reveal(1100, 0), isTrue);
    expect(f.before, isEmpty);
    expect(f.after, isEmpty);
    expect(h.windowed, isFalse);

    f.onHistory = (before) async => const ChatHistoryPage(start: 300, rows: [ChatRow(offset: 300, text: 'before')]);
    f.onHistoryAfter = (after) async => const ChatHistoryPage(
      start: 400,
      end: 600,
      rows: [
        ChatRow(offset: 400, text: 'hit'),
        ChatRow(offset: 500, text: 'after'),
      ],
    );
    expect(await h.reveal(400, 0), isTrue);
    expect(f.before, [400]);
    expect(f.after, [400]);
    expect(h.windowed, isTrue);
    expect(texts(h.state.rows), ['before', 'hit', 'after']);
    expect(h.hasOlder, isTrue);
    expect(h.epoch, isNot(same(first)), reason: 'the lists start anew at the hit');

    // The live rows go on meanwhile, out of sight.
    f.add(
      const ChatUpdate(
        start: 1200,
        end: 1300,
        rows: [ChatRow(offset: 1200, text: 'live c')],
        queue: ChatQueue(
          items: [ChatQueueItem(text: 'pending', when: 'step')],
        ),
      ),
    );
    expect(texts(h.state.rows), ['before', 'hit', 'after']);
    expect(h.queue.items.single.text, 'pending');

    // Newer rows until the stretch reaches the live ones: it joins them,
    // under its own epoch, so the lists stay where they are.
    final stretch = h.epoch;
    f.onHistoryAfter = (after) async =>
        const ChatHistoryPage(start: 600, end: 1000, rows: [ChatRow(offset: 600, text: 'between')]);
    h.loadNewer();
    expect(h.loadingNewer, isTrue);
    await flush();
    expect(f.after, [400, 600]);
    expect(h.windowed, isFalse);
    expect(h.loadingNewer, isFalse);
    expect(texts(h.state.rows), ['before', 'hit', 'after', 'between', 'live a', 'live b', 'live c']);
    expect(h.epoch, same(stretch));
    expect(h.hasOlder, isTrue);
    expect(h.queue.items.single.text, 'pending');

    // Older pages now go on from the stretch's start.
    f.onHistory = (before) async => const ChatHistoryPage(rows: [ChatRow(offset: 0, text: 'first')]);
    h.loadOlder();
    await flush();
    expect(f.before, [400, 300]);
    expect(texts(h.state.rows).first, 'first');
    expect(h.hasOlder, isFalse);
  });

  test('a stretch that reaches the live rows at once joins them at once', () async {
    final h = chats.open(r'$1');
    final f = live();
    f.onHistory = (before) async => const ChatHistoryPage(start: 800, rows: [ChatRow(offset: 800, text: 'before')]);
    f.onHistoryAfter = (after) async =>
        const ChatHistoryPage(start: 900, end: 1000, rows: [ChatRow(offset: 900, text: 'hit')]);
    expect(await h.reveal(900, 0), isTrue);
    expect(h.windowed, isFalse);
    expect(texts(h.state.rows), ['before', 'hit', 'live a', 'live b']);
  });

  test('back to the latest drops the stretch, with a new epoch', () async {
    final h = chats.open(r'$1');
    final f = live();
    final first = h.epoch;
    f.onHistory = (before) async => const ChatHistoryPage(start: 300, rows: [ChatRow(offset: 300, text: 'before')]);
    f.onHistoryAfter = (after) async =>
        const ChatHistoryPage(start: 400, end: 500, rows: [ChatRow(offset: 400, text: 'hit')]);
    expect(await h.reveal(400, 0), isTrue);
    final stretch = h.epoch;
    f.add(const ChatUpdate(start: 1200, end: 1300, rows: [ChatRow(offset: 1200, text: 'live c')]));
    h.toLatest();
    expect(h.windowed, isFalse);
    expect(texts(h.state.rows), ['live a', 'live b', 'live c']);
    expect(h.epoch, isNot(same(stretch)));
    expect(h.epoch, isNot(same(first)));

    // A live row from a stretch: back to the latest as well.
    expect(await h.reveal(400, 0), isTrue);
    expect(h.windowed, isTrue);
    expect(await h.reveal(1100, 0), isTrue);
    expect(h.windowed, isFalse);
  });

  test('a row the stretch does not hold, or a failed read, is not found', () async {
    final h = chats.open(r'$1');
    final f = live();
    f.onHistoryAfter = (after) async =>
        const ChatHistoryPage(start: 400, end: 500, rows: [ChatRow(offset: 400, index: 1)]);
    expect(await h.reveal(400, 0), isFalse);
    expect(h.windowed, isFalse);
    f.onHistoryAfter = (after) async => throw const RpcError(-32602, 'invalid_params');
    expect(await h.reveal(400, 0), isFalse);
    expect(texts(h.state.rows), ['live a', 'live b']);
  });

  test('a newer page that fails says so, and the stretch stays', () async {
    final h = chats.open(r'$1');
    final f = live();
    f.onHistory = (before) async => const ChatHistoryPage(start: 300, rows: [ChatRow(offset: 300, text: 'before')]);
    f.onHistoryAfter = (after) async =>
        const ChatHistoryPage(start: 400, end: 500, rows: [ChatRow(offset: 400, text: 'hit')]);
    expect(await h.reveal(400, 0), isTrue);
    f.onHistoryAfter = (after) async => throw const LinkFailure('gone');
    h.loadNewer();
    await flush();
    expect(h.windowed, isTrue);
    expect(h.newerError, isNotNull);
    expect(h.loadingNewer, isFalse);
  });

  test('a record opened by path is read only and searchable', () async {
    final h = chats.openRecord(agent: AgentKind.claude, path: '/records/old.jsonl');
    final f = backend.feeds.single;
    expect(f.path, '/records/old.jsonl');
    expect(f.agent, 'claude');
    f.add(const ChatUpdate(reset: true, rows: [ChatRow(offset: 0, text: 'old')]));
    expect(h.searchable, isTrue);
    expect(texts(h.state.rows), ['old']);
    h.close();
    expect(f.closed, isTrue);
  });
}
