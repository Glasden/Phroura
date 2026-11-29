import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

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
    int updates = 0, rows = 0, recapNotices = 0;
    final speeds = <Object?>[];
    for (final key in ['6.13.0', '6.13.1']) {
      for (final line in (copies[key] as String).split('\n')) {
        if (!line.startsWith('{')) continue;
        final j = jsonMap(jsonDecode(line));
        if (j['method'] == 'chat.rows') {
          final params = jsonMap(j['params']);
          final u = ChatUpdate.fromJson(params, agent: params['subscriptionId'] == 'cs_4' ? 'codex' : null);
          expect(ChatUpdate.fromJson(u.toJson()).toJson(), u.toJson());
          if (u.model?.containsKey('speed') == true) speeds.add(u.model!['speed']);
          updates++;
        } else if (j.containsKey('offset')) {
          final r = ChatRow.fromJson(j);
          for (final e in j.entries) {
            final value = e.key == 'at' ? DateTime.parse(e.value as String).toUtc().toIso8601String() : e.value;
            expect(r.toJson()[e.key], value);
          }
          if (r.notice == 'recap') {
            expect(r.kind, 'notice');
            expect(r.text, isNotEmpty);
            recapNotices++;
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
    expect(recapNotices, 1);
    expect(speeds, ['priority']);
  });
  test('screen updates ignore unknown fields and tolerate malformed values', () {
    final wrongObjects = ChatUpdate.fromJson({'suggestion': true, 'recap': 'summary'});
    expect(wrongObjects.suggestion, isNull);
    expect(wrongObjects.recap, isNull);
    expect(wrongObjects.toJson(), isNot(contains('suggestion')));
    expect(wrongObjects.toJson(), isNot(contains('recap')));

    final wrongText = ChatUpdate.fromJson({
      'suggestion': {'text': 10, 'future': 'value'},
      'recap': {'text': false, 'next': 'stray next', 'truncated': true},
    });
    expect(wrongText.suggestion?.text, isEmpty);
    expect(wrongText.recap?.text, isEmpty);
    expect(wrongText.toJson()['suggestion'], isEmpty);
    expect(wrongText.toJson()['recap'], isEmpty);
    expect(ChatSuggestion.fromJson({'text': '汉' * 342}).text, isEmpty);
    expect(ChatRecap.fromJson({'text': 'one\nline'}).text, isEmpty);

    final recap = ChatRecap.fromJson({'text': 'summary', 'next': 4, 'truncated': true, 'future': false});
    expect(recap.toJson(), {'text': 'summary', 'truncated': true});
    expect(ChatRecap.fromJson(recap.toJson()).toJson(), recap.toJson());
  });
  test('OpenCode subscribes by session and reloads the latest page on reconnect (§6.13)', () async {
    final subscription = jsonMap(jsonDecode(copies['6.13.3'] as String));
    final event = jsonMap(jsonDecode(copies['6.13.4'] as String));
    final params = jsonMap(event['params']);
    final connector = FakeConnector();
    final link = Link(target: target, log: MemoryLog(), options: fast, connector: connector);
    addTearDown(link.dispose);
    final feed = link.openChat(
      agent: subscription['agent'] as String,
      session: subscription['session'] as String,
      agentSessionId: subscription['agentSessionId'] as String,
    );
    expect(feed.path, isEmpty);
    expect(feed.agentSessionId, subscription['agentSessionId']);
    final state = ChatState();
    final updates = feed.updates.listen(state.apply);
    addTearDown(updates.cancel);
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    final initial = connector.transports.single;
    initial.notify('chat.rows', {
      'subscriptionId': feed.subscriptionId,
      'reset': true,
      'file': params['file'],
      'state': 'idle',
      'start': 1,
      'end': 5,
      'rows': [
        {'offset': 1, 'kind': 'user'},
        {'offset': 3, 'kind': 'text', 'text': 'Old reply'},
        {'offset': 3, 'index': 1, 'kind': 'text'},
        {'offset': 4, 'kind': 'text'},
      ],
    });
    await until(() => state.state == 'idle');
    initial.notify(event['method'] as String, {...params, 'subscriptionId': feed.subscriptionId});
    await until(() => state.state == 'running');
    expect(state.rows.map((row) => row.offset), [1, 3]);
    expect(state.rows.last.text, jsonMap((params['rows'] as List).single)['text']);

    await initial.disconnect();
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    for (final transport in connector.transports) {
      expect(transport.calls.singleWhere((request) => request['method'] == 'chat.subscribe')['params'], {
        ...subscription,
        'subscriptionId': feed.subscriptionId,
        'maxRows': 200,
      });
    }
    final reconnected = connector.transports.last;
    reconnected.notify('chat.rows', {
      'subscriptionId': feed.subscriptionId,
      'reset': true,
      'start': 6,
      'end': 7,
      'rows': [
        {'offset': 6, 'kind': 'user'},
      ],
    });
    await until(() => state.rows.firstOrNull?.offset == 6);
    expect(state.state, isNull);
    expect(state.rows, hasLength(1));
    reconnected.handler = (request) {
      switch (request['method']) {
        case 'chat.history':
          if (jsonMap(request['params']).containsKey('before')) {
            reconnected.result(request, {'start': 5, 'rows': []});
          } else {
            reconnected.error(request, 4001, 'unsupported');
          }
        case 'chat.search':
          reconnected.error(request, 4001, 'unsupported');
        default:
          reconnected.respond(request);
      }
    };
    expect((await feed.history(before: 6)).start, 5);
    expect(reconnected.calls.singleWhere((request) => request['method'] == 'chat.history')['params'], {
      'subscriptionId': feed.subscriptionId,
      'before': 6,
      'maxRows': 200,
    });
    final unsupported = throwsA(
      isA<RpcError>().having((e) => e.code, 'code', 4001).having((e) => e.reason, 'reason', 'unsupported'),
    );
    await expectLater(feed.history(after: 7), unsupported);
    await expectLater(feed.search(text: 'reply'), unsupported);
  });
  test('OpenCode subscription rejects invalid targets and mixed subscription fields', () {
    final link = Link(target: target, log: MemoryLog(), options: fast, connector: FakeConnector());
    addTearDown(link.dispose);
    for (final id in [null, '', 'ses_', 'other_7b1', 'ses_7b1\n', 'ses_中文', 'ses_${'x' * 125}']) {
      expect(() => link.openChat(agent: 'opencode', session: 'ph-demo-1', agentSessionId: id), throwsArgumentError);
    }
    for (final session in [null, '', 'ph-demo:1', 'ph-demo.1', 'ph-demo\u200d-1', 'x' * 257]) {
      expect(() => link.openChat(agent: 'opencode', session: session, agentSessionId: 'ses_7b1'), throwsArgumentError);
    }
    expect(
      () => link.openChat(agent: 'opencode', path: '/fixture', session: 'ph-demo-1', agentSessionId: 'ses_7b1'),
      throwsArgumentError,
    );
    expect(() => link.openChat(agent: 'claude', path: '/fixture', agentSessionId: 'ses_7b1'), throwsArgumentError);
  });
  test('OpenCode chat.rows roundtrips replacement and recognizes only known states', () {
    final params = jsonMap(jsonMap(jsonDecode(copies['6.13.4'] as String))['params']);
    final update = ChatUpdate.fromJson({...params, 'future': 1});
    expect(update.replace, isTrue);
    expect(update.state, 'running');
    final encoded = update.toJson();
    expect(encoded['replace'], params['replace']);
    expect(encoded['state'], params['state']);
    expect(encoded['future'], 1);
    expect(ChatUpdate.fromJson(encoded).toJson(), encoded);

    final state = ChatState()..apply(const ChatUpdate(state: 'waiting'));
    expect(const ChatUpdate(state: 'waiting').toJson()['state'], 'waiting');
    expect(const ChatUpdate(replace: true).toJson()['replace'], isTrue);
    for (final value in [null, 'futureState', 42]) {
      final ignored = ChatUpdate.fromJson({'replace': false, 'state': value});
      expect(ignored.replace, isFalse);
      expect(ignored.state, isNull);
      expect(ignored.toJson()['replace'], isFalse);
      expect(ignored.toJson(), isNot(contains('state')));
      state.apply(ignored);
      expect(state.state, 'waiting');
    }
  });
  test('chat.search and forward chat.history request and result vectors (§6.13, §6.28)', () async {
    final history = _objects(copies['6.13.2'] as String);
    final search = _objects(copies['6.28.0'] as String);
    expect(history, hasLength(2));
    expect(search, hasLength(10));
    final connector = FakeConnector();
    final link = Link(target: target, log: MemoryLog(), options: fast, connector: connector);
    addTearDown(link.dispose);
    final chat = link.openChat(agent: 'claude', path: '/fixture/record.jsonl');
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    final transport = connector.transports.single;
    var reply = 2;
    transport.handler = (request) {
      switch (request['method']) {
        case 'chat.search':
          transport.result(request, search[reply++]);
        case 'chat.history':
          transport.result(request, history[1]);
        default:
          transport.respond(request);
      }
    };
    for (var i = 0; i < 2; i++) {
      final example = search[i];
      final result = await chat.search(
        text: example['text'] as String,
        scope: SearchScope.values.byName(example['scope'] as String),
        before: example['before'] as int?,
        maxHits: example['maxHits'] as int,
      );
      expect(transport.calls.lastWhere((r) => r['method'] == 'chat.search')['params'], {
        ...example,
        'subscriptionId': chat.subscriptionId,
      });
      expect(result.toJson(), search[i + 2]);
    }
    expect(ChatSearchResult.fromJson(search[4]).toJson(), search[4]);
    final historyRequest = history[0];
    final page = await chat.history(after: historyRequest['after'] as int, maxRows: historyRequest['maxRows'] as int);
    expect(transport.calls.singleWhere((r) => r['method'] == 'chat.history')['params'], {
      ...historyRequest,
      'subscriptionId': chat.subscriptionId,
    });
    expect(page.toJson(), history[1]);
  });
  test('sessions.search request and result vectors (§6.28)', () {
    final search = _objects(copies['6.28.0'] as String);
    for (final input in search.sublist(5, 8)) {
      final params = SessionsSearchParams.fromJson(input);
      // Dart's ISO 8601 encoder writes .000 for whole seconds.
      final expected = {
        ...input,
        if (input.containsKey('since')) 'since': jsonTime(input['since'])!.toIso8601String(),
        if (input.containsKey('before')) 'before': jsonTime(input['before'])!.toIso8601String(),
      };
      expect(params.toJson(), expected);
      expect(SessionsSearchParams.fromJson(params.toJson()).toJson(), expected);
    }
    final result = SessionsSearchResult.fromJson(search[8]);
    final conversation = jsonMap((search[8]['conversations'] as List).single);
    final expected = {
      ...search[8],
      'reached': jsonTime(search[8]['reached'])!.toIso8601String(),
      'conversations': [
        {
          ...conversation,
          'startedAt': jsonTime(conversation['startedAt'])!.toIso8601String(),
          'updatedAt': jsonTime(conversation['updatedAt'])!.toIso8601String(),
        },
      ],
    };
    expect(result.toJson(), expected);
    expect(SessionsSearchResult.fromJson(result.toJson()).toJson(), expected);
    expect(SessionsSearchResult.fromJson(search[9]).toJson(), search[9]);
  });
  test('search defaults and unknown response fields', () {
    final hit = ChatSearchHit.fromJson({'offset': 12, 'index': 0, 'kind': 'thinking', 'future': 'ignored'});
    expect(hit.toJson(), {'offset': 12, 'index': 0, 'kind': 'thinking', 'before': '', 'match': '', 'after': ''});
    expect(SessionsSearchParams.fromJson({'text': 'match'}).scope, SearchScope.conversation);
  });
  test('chat.files request and result vectors (§6.40)', () async {
    final examples = _objects(copies['6.40.0'] as String);
    final connector = FakeConnector();
    final link = Link(target: target, log: MemoryLog(), options: fast, connector: connector);
    addTearDown(link.dispose);
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    final transport = connector.transports.single;
    final params = ChatFilesParams.fromJson(examples[0]);
    expect(params.toJson(), examples[0]);
    for (final result in [
      ...examples.skip(1),
      {...examples[1], 'complete': false},
    ]) {
      transport.handler = (request) {
        if (request['method'] == 'chat.files') {
          expect(request['params'], examples[0]);
          transport.result(request, {...result, 'futureField': 'ignored'});
        } else {
          transport.respond(request);
        }
      };
      final files = await link.chatFiles(params);
      expect(files.toJson(), result);
      expect(files.accepted, result['reason'] == null);
    }
  });
  test('shell calls and ordered job notifications use the §6.41 vectors', () async {
    final examples = _objects(copies['6.41.0'] as String);
    expect(examples, hasLength(18));
    final connector = FakeConnector();
    final link = Link(target: target, log: MemoryLog(), options: fast, connector: connector);
    addTearDown(link.dispose);
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    final transport = connector.transports.single;
    final events = <ShellJobEvent>[];
    final subscription = link.shellJobs.listen(events.add);
    addTearDown(subscription.cancel);

    transport.handler = (request) {
      if (request['method'] != 'shell.run') {
        transport.respond(request);
        return;
      }
      expect(request['params'], examples[0]);
      // The first notification precedes the result and the rest share its SSH chunk.
      final messages = [
        examples[5],
        {'jsonrpc': '2.0', 'id': request['id'], 'result': examples[1]},
        ...examples.sublist(6, 11),
      ];
      transport.output.add(utf8.encode('${messages.map(jsonEncode).join('\n')}\n'));
    };
    final params = ShellRunParams.fromJson(examples[0]);
    final run = await link.shellRun(params);
    expect(run.toJson(), examples[1]);
    expect(run.accepted, isTrue);
    await until(() => events.length == 6);
    expect(events.map((event) => event.toJson()), examples.sublist(5, 11).map((event) => event['params']));
    final state = ShellJobState(run.job!);
    events.forEach(state.apply);
    expect(state.head, events.first.output);
    expect(state.exit, 0);

    void respondTo(String method, int input, int output) {
      transport.handler = (request) {
        if (request['method'] == method) {
          expect(request['params'], examples[input]);
          transport.result(request, examples[output]);
        } else {
          transport.respond(request);
        }
      };
    }

    respondTo('shell.run', 0, 2);
    final missing = await link.shellRun(params);
    expect(missing.toJson(), examples[2]);
    expect(missing.accepted, isFalse);
    respondTo('shell.cancel', 3, 4);
    await link.shellCancel(ShellJobParams.fromJson(examples[3]));
    for (final input in [11, 13]) {
      respondTo('shell.complete', input, input + 1);
      final result = await link.shellComplete(ShellCompleteParams.fromJson(examples[input]));
      expect(result.toJson(), examples[input + 1]);
      expect(result.accepted, isTrue);
    }
    respondTo('shell.complete', 11, 2);
    final missingCompletion = await link.shellComplete(ShellCompleteParams.fromJson(examples[11]));
    expect(missingCompletion.toJson(), examples[2]);
    expect(missingCompletion.accepted, isFalse);
    for (final output in [16, 17]) {
      respondTo('shell.forward', 15, output);
      final result = await link.shellForward(ShellJobParams.fromJson(examples[15]));
      expect(result.toJson(), examples[output]);
    }
  });
  test('launch.get and launch.start examples (§6.26)', () {
    final block = copies['6.26.0'] as String;
    expect(File('../../docs/protocol.md').readAsStringSync(), contains(block));
    final examples = _objects(block);
    expect(examples, hasLength(9));
    for (final index in [3, 4]) {
      final input = examples[index];
      final result = LaunchGetResult.fromJson(input);
      expect(result.order, ['claude', 'codex', 'pi', 'agy']);
      expect(result.agents.map((a) => a.kind), result.order);
      expect(result.agents.map((a) => a.source), everyElement(index == 3 ? 'terminal' : 'default'));
      expect(result.agents.first.roots, ['~/.claude', '~/.claude-profiles/*']);
      expect(result.agents.first.roles, ['coordinator']);
      expect(result.agents[1].roles, isEmpty);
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
    for (final index in [5, 6, 7]) {
      final params = LaunchStartParams.fromJson(examples[index]);
      expect(params.toJson(), examples[index]);
      expect(LaunchStartParams.fromJson(params.toJson()).toJson(), examples[index]);
      expect(params.resume, index == 6 ? '0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b' : isNull);
      expect(params.role, index == 7 ? 'coordinator' : isNull);
      expect(params.cols, index == 6 ? 120 : isNull);
      expect(params.rows, index == 6 ? 36 : isNull);
    }
    final started = LaunchStartResult.fromJson(examples[8]);
    expect(started.name, 'ph-proj-2');
    expect(started.toJson(), examples[8]);
    expect(LaunchStartResult.fromJson(started.toJson()).toJson(), examples[8]);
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
  test('model speed merges fieldwise and reset replaces it', () {
    final state = ChatState();
    void apply(JsonMap model, {bool reset = false}) =>
        state.apply(ChatUpdate.fromJson({'model': model, if (reset) 'reset': true}, agent: 'claude'));

    apply({'id': 'a', 'speed': 'fast'});
    apply({'id': 'b', 'effort': 'high'});
    expect(state.model, {'id': 'b', 'effort': 'high', 'speed': 'fast'});
    for (final speed in [null, true, 'priority', 'ultrafast', 'unknown']) {
      apply({'effort': 'low', 'speed': speed});
      expect(state.model, {'id': 'b', 'effort': 'low', 'speed': 'fast'});
    }
    state.apply(const ChatUpdate(model: {'speed': 1}));
    expect(state.model?['speed'], 'fast');
    apply({'speed': 'standard'});
    expect(state.model?['speed'], 'standard');
    apply({'id': 'c', 'speed': 'unknown'}, reset: true);
    expect(state.model, {'id': 'c'});
    apply({'speed': 'fast'}, reset: true);
    expect(state.model, {'speed': 'fast'});
    apply({'speed': 'priority'}, reset: true);
    expect(state.model, isNull);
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
