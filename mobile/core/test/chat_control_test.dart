import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

// Split multiline JSONC examples without stripping // inside quoted strings.
List<JsonMap> objects(String text) {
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

String firstExample(String doc, String heading) => doc.split(heading)[1].split('```jsonc\n')[1].split('\n```').first;

const prompt = ChatPromptParams(session: 'ph-web-1', agent: 'claude', content: true);
const ready = ChatReadyParams(session: 'ph-web-1', agent: 'claude', images: 2);
const send = ChatSendParams(
  session: 'ph-web-1',
  agent: 'claude',
  text: 'sentinel-user-text',
  attachments: ['/fixture/file.txt'],
  transcriptPath: '/fixture/transcript.jsonl',
);
const model = ChatModelParams(
  session: 'ph-web-1',
  agent: 'claude',
  model: 'opus',
  transcriptPath: '/fixture/transcript.jsonl',
);
const models = ChatModelsParams(subscriptionId: 'cs_1', session: 'ph-web-2');
const interrupt = ChatInterruptParams(session: 'ph-web-1', agent: 'claude');
const sendNow = ChatSendNowParams(session: 'ph-web-1', agent: 'claude', transcriptPath: '/fixture/transcript.jsonl');
const withdraw = ChatWithdrawParams(session: 'ph-web-1', agent: 'codex');
final keys = ChatKeysParams(session: 'ph-web-1', agent: 'claude', token: 'a' * 64, keys: const ['Down', 'Enter']);
const fillText = 'sentinel-prompt-input-text';
final fill = ChatFillParams(session: 'ph-web-1', agent: 'claude', token: 'a' * 64, text: fillText);

void main() {
  final vectors = jsonMap(jsonDecode(File('test/fixtures/protocol_vectors.json').readAsStringSync()));
  final doc = File('../../docs/protocol.md').readAsStringSync();
  final codexReads = vectors['6.16.0'] as String;
  final codexWrites = vectors['6.23.0'] as String;
  late final agyReads = objects(firstExample(doc, '**agy**（ADR-0090 第 2 条，ADR-0100 第 7 条）'));
  test('control vectors remain verbatim in protocol.md before parsing', () {
    var total = 0;
    for (final section in [
      '6.14.0',
      '6.14.1',
      '6.14.2',
      '6.15.0',
      '6.16.0',
      '6.16.1',
      '6.20.0',
      '6.20.1',
      '6.20.2',
      '6.21.0',
      '6.23.0',
      '6.23.1',
      '6.29.0',
    ]) {
      final block = vectors[section] as String;
      expect(doc, contains(block), reason: section);
      final examples = objects(block);
      total += examples.length;
      // A result is read as its request's agent, as the RPC and the service bridge do.
      String? agent;
      for (final j in examples) {
        if (j.containsKey('session')) agent = j['agent'] as String?;
        JsonMap output;
        if (section.startsWith('6.14')) {
          output = j.containsKey('session')
              ? ChatPromptParams.fromJson(j).toJson()
              : j.containsKey('options')
              ? ChatForm.fromJson(j).toJson()
              : ChatPromptResult.fromJson(j).toJson();
        } else if (section.startsWith('6.15')) {
          output = j.containsKey('session')
              ? ChatReadyParams.fromJson(j).toJson()
              : ChatReadyResult.fromJson(j).toJson();
        } else if (section.startsWith('6.16')) {
          output = j.containsKey('session')
              ? ChatModelsParams.fromJson(j).toJson()
              : ChatModelsResult.fromJson(j, agent: agent).toJson();
        } else if (section.startsWith('6.23')) {
          output = j.containsKey('session')
              ? ChatModelParams.fromJson(j).toJson()
              : ChatModelResult.fromJson(j, agent: agent).toJson();
        } else if (section.startsWith('6.20')) {
          output = j.containsKey('session')
              ? j.containsKey('text')
                    ? ChatSendParams.fromJson(j).toJson()
                    : ChatInterruptParams.fromJson(j).toJson()
              : ChatSendResult.fromJson(j).toJson();
          if (j.containsKey('sent') && !j.containsKey('pasted')) expect(ChatActionResult.fromJson(j).toJson(), j);
        } else if (section.startsWith('6.29')) {
          output = j.containsKey('session') ? ChatFillParams.fromJson(j).toJson() : ChatSendResult.fromJson(j).toJson();
        } else {
          output = j.containsKey('session')
              ? ChatKeysParams.fromJson(j).toJson()
              : ChatActionResult.fromJson(j).toJson();
        }
        expect(output, j, reason: '$section: $j');
      }
    }
    expect(total, 78);
  });
  test('agy model examples roundtrip through RPC and the service bridge, which passes the agent', () {
    for (final j in agyReads) {
      if (j.containsKey('session')) {
        final params = ChatModelsParams.fromJson(j);
        expect(params.validAgy, isTrue);
        expect(params.toJson(), j);
      } else {
        final reply = ChatModelsResult.fromJson(j, agent: 'agy');
        expect(reply.validLiveFor('agy'), isTrue);
        expect(reply.toJson(), j);
        expect(ChatModelsResult.fromJson(reply.toJson(), agent: 'agy').toJson(), j);
        final current = reply.current;
        if (current != null) expect(ChatModelSelection.parse(current.toJson(), agent: 'agy')?.toJson(), j['current']);
      }
    }
    final writes = objects(codexWrites);
    for (var i = 0; i < writes.length; i++) {
      final j = writes[i];
      if (j['agent'] != 'agy') continue;
      final params = ChatModelParams.fromJson(j);
      expect(params.validAgy, isTrue);
      expect(params.toJson(), j);
      final reply = ChatModelResult.fromJson(writes[i + 1], agent: 'agy');
      expect(reply.current?.validAgy, isTrue);
      expect(ChatModelResult.fromJson(reply.toJson(), agent: 'agy').toJson(), writes[i + 1]);
    }
    final singleLevel = {
      'sent': true,
      'current': {'id': 'single-level'},
    };
    expect(ChatModelResult.fromJson(singleLevel, agent: 'agy').toJson(), singleLevel);
    // Without the agent it is not guessed from the shape: Codex's ids have no "/" either.
    expect(ChatModelResult.fromJson(singleLevel).current, isNull);
  });
  test('agy model targets require exactly one clean record path or positive process id', () {
    final target = agyReads.first, process = agyReads[2];
    final write = objects(codexWrites).firstWhere((j) => j['agent'] == 'agy');
    for (final changes in <JsonMap>[
      {'agentPid': 1},
      {'transcriptPath': null},
      {'transcriptPath': '/records//agy.jsonl'},
      {'transcriptPath': '/records/../agy.jsonl'},
      {'transcriptPath': 'records/agy.jsonl'},
      {'agentSessionId': 'session'},
      {'session': 'bad:target'},
    ]) {
      expect(ChatModelsParams.fromJson({...target, ...changes}).validAgy, isFalse, reason: '$changes');
      expect(ChatModelParams.fromJson({...write, ...changes}).validAgy, isFalse, reason: '$changes');
    }
    expect(ChatModelsParams.fromJson({...process, 'agentPid': -1}).validAgy, isFalse);
    expect(ChatModelsParams.fromJson({...process, 'subscriptionId': 'cs_one'}).validAgy, isFalse);
  });
  test('agy validates the whole catalog and keeps empty effort lists', () {
    final catalog = agyReads[1], currentOnly = agyReads[3];
    final option = {'id': 'single-level', 'efforts': <String>[]};
    final orchestrator = {'id': chatOrchestratorModel, 'efforts': <String>[]};
    final options = [orchestrator, option];
    final planners = [
      for (var i = 0; i < 16; i++) {'id': 'model-$i', 'efforts': <String>[]},
    ];
    final valid = {
      ...catalog,
      'models': options,
      'orchestrator': {
        'planners': planners,
        'executors': [option],
      },
      'future': true,
    };
    final reply = ChatModelsResult.fromJson(valid, agent: 'agy');
    expect(reply.validLiveFor('agy'), isTrue);
    expect(reply.models.last.efforts, isEmpty);
    expect(reply.orchestrator?.planners, hasLength(16));
    expect(reply.toJson(), isNot(contains('future')));

    for (final invalid in <JsonMap>[
      {
        ...valid,
        'orchestrator': {
          'planners': [...planners, option],
          'executors': [],
        },
      },
      {
        ...valid,
        'orchestrator': {
          'planners': [],
          'executors': [...planners, option],
        },
      },
      {
        ...valid,
        'orchestrator': {
          'planners': [option, option],
          'executors': [],
        },
      },
      {
        ...valid,
        'orchestrator': {
          'planners': [orchestrator],
          'executors': [],
        },
      },
      {
        ...valid,
        'orchestrator': {'planners': []},
      },
      {
        ...valid,
        'models': [option],
      },
      {
        ...valid,
        'models': [...options, option],
      },
      {
        ...valid,
        'models': [
          orchestrator,
          {'id': 'missing-efforts'},
        ],
      },
      {
        ...valid,
        'models': [
          {
            ...orchestrator,
            'efforts': ['medium'],
          },
        ],
      },
      {
        ...valid,
        'models': [
          {
            ...option,
            'efforts': ['medium', 'medium'],
          },
        ],
      },
      {
        ...valid,
        'models': [
          {
            ...option,
            'efforts': ['persistent'],
          },
        ],
      },
      {
        ...valid,
        'models': [
          {
            ...option,
            'efforts': ['high'],
            'defaultEffort': 'high',
          },
        ],
      },
      {...valid, 'binding': 'B' * 64},
      {...valid, 'mode': 'bad mode'},
      {...valid, 'mode': 'é' * 17},
      {...valid, 'mode': 'bad\u202e'},
      {
        ...currentOnly,
        'current': {...jsonMap(currentOnly['current']), 'effort': 'high'},
      },
      {
        ...currentOnly,
        'current': {
          ...jsonMap(currentOnly['current']),
          'planner': {'effort': 'high'},
        },
      },
      {
        ...currentOnly,
        'current': {...jsonMap(currentOnly['current']), 'id': 'single-level'},
      },
    ]) {
      final r = ChatModelsResult.fromJson(invalid, agent: 'agy');
      expect(r.reason, 'unknown', reason: '$invalid');
      expect(r.current, isNull);
      expect(r.mode, isNull);
      expect(r.models, isEmpty);
    }
    final unknownRole = {
      ...currentOnly,
      'current': {
        ...jsonMap(currentOnly['current']),
        'planner': {'name': 'New Model'},
      },
    };
    expect(ChatModelsResult.fromJson(unknownRole, agent: 'agy').toJson(), unknownRole);
  });
  test('agy writes require both roles for Orchestrator and ordinary writes cannot carry roles', () {
    final writes = objects(codexWrites).where((j) => j['agent'] == 'agy').toList();
    final plain = writes.first, orchestrator = writes.last;
    for (final changes in <JsonMap>[
      {'effort': 'high'},
      {'planner': null},
      {
        'executor': {'id': 'orchestrator'},
      },
      {
        'planner': {'id': 'gemini-4-neon', 'effort': 'ultra'},
      },
      {
        'planner': {'id': 'gemini-4-neon', 'name': 'Neon'},
      },
      {'nativeMenu': true},
      {'ultracode': false},
    ]) {
      expect(ChatModelParams.fromJson({...orchestrator, ...changes}).validAgy, isFalse, reason: '$changes');
    }
    expect(ChatModelParams.fromJson({...plain, 'planner': orchestrator['planner']}).validAgy, isFalse);
    expect(ChatModelParams.fromJson({...plain, 'model': 'provider/model'}).validAgy, isFalse);
    expect(ChatModelParams.fromJson({...plain, 'effort': null}).validAgy, isTrue);
    expect(
      ChatModelParams.fromJson({
        ...orchestrator,
        'planner': {'id': 'single-level'},
      }).validAgy,
      isTrue,
    );
  });
  test('running send and queue action examples roundtrip (§6.20 and §6.34)', () {
    final sendExamples = objects(vectors['6.20.3'] as String);
    expect(ChatSendParams.fromJson(sendExamples.first).running, 'step');
    expect(ChatSendParams.fromJson(sendExamples.first).toJson(), sendExamples.first);
    final afterTurn = {...sendExamples.first, 'running': 'turn'};
    expect(ChatSendParams.fromJson(afterTurn).toJson(), afterTurn);
    expect(send.toJson(), isNot(contains('running')));
    for (final j in sendExamples.skip(1)) {
      final result = ChatSendResult.fromJson(j);
      expect(result.queued, j['queued'] == true);
      expect(result.toJson(), j);
    }

    final queueExamples = objects(vectors['6.34.0'] as String);
    expect(ChatSendNowParams.fromJson(queueExamples[0]).toJson(), queueExamples[0]);
    for (final j in queueExamples.skip(1).take(2)) {
      expect(ChatActionResult.fromJson(j).toJson(), j);
    }
    expect(ChatWithdrawParams.fromJson(queueExamples[3]).transcriptPath, isNull);
    expect(ChatWithdrawParams.fromJson(queueExamples[3]).toJson(), queueExamples[3]);
    for (final j in queueExamples.skip(4)) {
      final result = ChatWithdrawResult.fromJson(j);
      expect(result.left, j['left'] == true);
      expect(result.toJson(), j);
    }
    expect(const ChatWithdrawResult().toJson(), {'withdrawn': []});
  });

  test('pane snapshots ignore unfamiliar steer values (§6.5)', () {
    for (final steer in ['ready', 'restart', 'setup', 'future-value', 1, null]) {
      final expected = switch (steer) {
        'ready' || 'restart' || 'setup' => steer,
        _ => null,
      };
      final agent = PaneAgent.fromJson({'kind': 'codex', 'pid': 42, if (steer != null) 'steer': steer});
      expect(agent.steer, expected);
      expect(agent.toJson(), {'kind': 'codex', 'pid': 42, if (expected != null) 'steer': expected});
    }
  });

  test('queue flags omit false and unfamiliar delivery timing is shown as step (§6.13)', () {
    final queue = ChatQueue.fromJson({
      'items': [
        {'text': 'long message…', 'when': 'future', 'truncated': true, 'unknownItemField': 1},
      ],
      'sendNow': false,
      'unknownQueueField': 1,
    });
    expect(queue.items.single.truncated, isTrue);
    expect(queue.items.single.withdrawable, isFalse);
    expect(queue.sendNow, isFalse);
    expect(queue.toJson(), {
      'items': [
        {'text': 'long message…', 'when': 'step', 'truncated': true},
      ],
    });
    expect(ChatUpdate.fromJson({}).queue, isNull);
  });
  test('the Codex pane examples roundtrip the model read from its status line', () {
    final reads = objects(codexReads);
    final read = reads.indexWhere((j) => j['agent'] == 'codex');
    final params = ChatModelsParams.fromJson(reads[read]);
    expect(params.toJson(), {'session': 'ph-web-2', 'agent': 'codex'});
    final models = ChatModelsResult.fromJson(reads[read + 1]);
    expect(models.binding, isNull);
    expect(models.models.single.tiers, ['priority']);
    expect(models.current?.toJson(), {
      'id': 'gpt-6.1-sol',
      'name': 'GPT-6.1-Sol',
      'effort': 'high',
      'speed': 'priority',
    });

    final writes = objects(codexWrites);
    final write = writes.indexWhere((j) => j['agent'] == 'codex' && !j.containsKey('transcriptPath'));
    final target = ChatModelParams.fromJson(writes[write]);
    final result = ChatModelResult.fromJson(writes[write + 1]);
    expect(result.accepted, isTrue);
    expect(result.current?.speed, 'standard');
    expect(result.current?.id, target.model);
    expect(result.current?.effort, target.effort);

    final fast = ChatModelParams.fromJson(writes.singleWhere((j) => j.containsKey('fast')));
    expect(fast.fast, isTrue);
    expect(fast.valid, isTrue);
    final withSpeed = writes.indexWhere((j) => j['speed'] == 'ultrafast');
    final change = ChatModelParams.fromJson(writes[withSpeed]);
    expect(change.speed, 'ultrafast');
    expect(change.valid, isTrue);
    final switched = ChatModelResult.fromJson(writes[withSpeed + 1], agent: change.agent);
    expect(switched.command, '/model gpt-6.2-sol --reasoning=high --speed=ultrafast');
  });
  test('Codex status line selections require a valid id, effort and optional name', () {
    ChatModelSelection? read(JsonMap current) => ChatModelsResult.fromJson({'current': current}).current;
    ChatModelSelection? write(JsonMap current) => ChatModelResult.fromJson({'current': current}).current;
    const valid = {'id': 'gpt-6.1-sol', 'effort': 'persistent'};
    final named = {...valid, 'name': 'é' * 32};
    expect(read(named)?.toJson(), named);
    expect(write(valid)?.toJson(), valid);
    for (final speed in ['standard', 'priority', 'ultrafast']) {
      final selected = {...named, 'speed': speed};
      expect(read(selected)?.toJson(), selected);
      expect(write(selected)?.toJson(), selected);
    }
    for (final speed in [null, '', 'fast', 'flex', 'PRIORITY', 1]) {
      expect(read({...named, 'speed': speed})?.toJson(), named);
      expect(write({...valid, 'speed': speed})?.toJson(), valid);
    }
    for (final invalid in <JsonMap>[
      {...valid, 'id': '-bad'},
      {...valid, 'id': 'a' * 129},
      {...valid, 'id': 'bad\n'},
      {...valid, 'effort': 'fast'},
      {...valid, 'effort': null},
      {...valid, 'effort': 1},
      {...valid, 'name': 'é' * 33},
      // As Go's hasControl.
      {...valid, 'name': 'GPT\u0007'},
      {...valid, 'name': 'GPT\u200b'},
    ]) {
      expect(read(invalid), isNull, reason: '$invalid');
      expect(write(invalid), isNull, reason: '$invalid');
    }
    const live = {'id': 'local/smart', 'effort': 'fast'};
    expect(read(live), isNull);
    expect(write(live)?.toJson(), live);
    expect(ChatModelsResult.fromJson({'binding': 'a' * 64, 'current': live}).current?.toJson(), live);
    expect(write({...live, 'speed': 'priority'})?.toJson(), live);
    const qualified = {'id': 'vendor/model', 'effort': 'high', 'speed': 'priority'};
    expect(write(qualified)?.toJson(), qualified);
    expect(ChatModelResult.fromJson({'current': qualified}, agent: 'pi').current?.speed, isNull);
  });
  test('OpenCode model reads expose the TUI selection and conflict binding for adoption', () {
    final reads = objects(vectors['6.16.1'] as String);
    final home = ChatModelsResult.fromJson(reads[1]);
    expect(home.current?.effort, 'fast');
    expect(home.models.map((m) => m.id), ['local/smart', 'local/deep']);
    expect(home.models.last.efforts, isEmpty);

    final conflict = ChatModelsResult.fromJson(reads[3]);
    expect(conflict.reason, 'modelConflict');
    expect(conflict.current?.toJson(), reads[3]['current']);
    expect(conflict.binding, reads[3]['binding']);
    final writes = objects(vectors['6.23.1'] as String);
    final adopt = ChatModelParams.fromJson(writes[2]);
    expect(adopt.binding, conflict.binding);
    expect(adopt.model, conflict.current?.id);
    expect(adopt.effort, conflict.current?.effort);
    expect(ChatModelResult.fromJson(writes[3]).current?.toJson(), conflict.current?.toJson());
  });
  test('OpenCode send and interrupt targets work through the typed parameters', () {
    final existing = objects(vectors['6.20.1'] as String).single;
    final first = objects(vectors['6.20.2'] as String).single;
    expect(ChatSendParams.fromJson(existing).agentSessionId, existing['agentSessionId']);
    expect(ChatSendParams.fromJson(first).agentPid, first['agentPid']);
    final stop = {...existing}..remove('text');
    final parsed = ChatInterruptParams.fromJson(stop);
    expect(parsed.agentSessionId, existing['agentSessionId']);
    expect(parsed.toJson(), stop);
    expect(interrupt.toJson(), {'session': 'ph-web-1', 'agent': 'claude'});
  });
  test('styles, empty lines, cut and optional fields roundtrip', () {
    final j = {
      'open': true,
      'first': 0,
      'last': 1,
      'cols': 80,
      'rows': 24,
      'screen': {
        'token': 'a' * 64,
        'cut': 3,
        'lines': [
          [
            {
              'text': 'x',
              'fg': 255,
              'bg': '#aabbcc',
              'bold': true,
              'dim': true,
              'italic': true,
              'underline': true,
              'reverse': true,
            },
          ],
          [],
        ],
        'form': {
          'options': [
            {
              'label': 'x',
              'checked': false,
              'keys': ['1'],
            },
          ],
          'multi': true,
          'next': ['Tab'],
        },
      },
    };
    expect(ChatPromptResult.fromJson(jsonMap(jsonDecode(jsonEncode(j)))).toJson(), j);
    expect(ChatPromptParams.fromJson({...prompt.toJson(), 'future': true}).toJson(), prompt.toJson());
    expect(ChatPromptResult.fromJson({'open': false, 'last': -1, 'cols': 1, 'rows': 1, 'future': true}).screen, isNull);
    expect(ChatSendParams.fromJson(const {'session': 's', 'agent': 'claude'}).toJson(), {
      'session': 's',
      'agent': 'claude',
    });
  });
  test('form inputs retain future kinds and ignore unknown fields', () {
    final form = ChatForm.fromJson({
      'options': [],
      'input': {'kind': 'futureKind', 'submit': false, 'text': 'draft', 'future': true},
      'future': true,
    });
    expect(form.input?.kind, 'futureKind');
    expect(form.toJson(), {
      'options': [],
      'input': {'kind': 'futureKind', 'submit': false, 'text': 'draft'},
    });
    expect(ChatForm.fromJson({'options': []}).input, isNull);
    expect(ChatFillParams.fromJson({...fill.toJson(), 'future': true}).toJson(), fill.toJson());
  });
  test('unknown and contradictory reasons fail closed', () {
    for (final reason in ['changed', 'busy', 'futureReason', '']) {
      expect(ChatReadyResult(ready: true, reason: reason).accepted, isFalse);
      expect(ChatSendResult(sent: true, reason: reason).accepted, isFalse);
      expect(ChatActionResult(sent: true, reason: reason).accepted, isFalse);
      expect(ChatModelResult(sent: true, reason: reason).accepted, isFalse);
    }
    expect(const ChatReadyResult(ready: true).accepted, isTrue);
    expect(const ChatSendResult(sent: true).accepted, isTrue);
    expect(const ChatActionResult(sent: true).accepted, isTrue);
  });

  test('model switches preserve false flags and ignore unknown fields', () {
    for (final enabled in [true, false]) {
      for (final flag in ['ultracode', 'fast']) {
        final params = {'session': 's', 'agent': 'claude', flag: enabled};
        final decoded = ChatModelParams.fromJson({...params, 'future': true});
        expect(decoded.toJson(), params);
        expect(decoded.valid, isTrue);
      }
    }
    expect(ChatModelsParams.fromJson({...models.toJson(), 'future': true}).toJson(), models.toJson());
    expect(ChatModelResult.fromJson({'sent': true, 'command': '/model opus', 'future': true}).toJson(), {
      'sent': true,
      'command': '/model opus',
    });
    expect(const ChatModelResult().accepted, isFalse);
  });
  test('catalog validates tiers, retaining the first eight distinct valid values', () {
    final longest = 'a' * 32;
    final entry = {
      'id': 'gpt-6.1-sol',
      'efforts': ['high'],
      'tiers': [
        'priority',
        'priority',
        'UPPER',
        '',
        'a' * 33,
        'bad\n',
        'é',
        1,
        'ultrafast',
        longest,
        'a_b',
        'b',
        'c',
        'd',
        'e',
        'f',
      ],
    };
    final option = ChatModelOption.fromJson(entry);
    expect(option.tiers, ['priority', 'ultrafast', longest, 'a_b', 'b', 'c', 'd', 'e']);
    expect(option.toJson()['tiers'], option.tiers);
    for (final invalid in [
      'priority',
      [],
      [null, 'bad-value'],
    ]) {
      expect(ChatModelOption.fromJson({...entry, 'tiers': invalid}).toJson(), isNot(contains('tiers')));
    }
    expect(ChatModelOption.fromJson(entry, live: true).tiers, isEmpty);
  });
  test('catalog drops malformed entries and levels, deduplicates levels and checks defaults', () {
    final decoded = ChatModelsResult.fromJson({
      'future': true,
      'models': [
        null,
        42,
        {},
        for (final id in ['', '-bad', 'bad id', 'bad\n', '中文', 'a' * 129, 'a;exit'])
          {
            'id': id,
            'efforts': ['high'],
          },
        {
          'id': 'empty',
          'efforts': ['future', 7, null],
        },
        {'id': 'missing'},
        {
          'id': 'gpt-6.1-sol',
          'name': 'Sol',
          'future': true,
          'efforts': ['high', 'unknown', 'low', 'high', 3],
          'defaultEffort': 'high',
        },
        {
          'id': 'vendor/a:b.c_d-1',
          'efforts': ['none', 'minimal', 'ultra', 'persistent'],
          'defaultEffort': 'high',
        },
      ],
    });
    expect(decoded.toJson(), {
      'models': [
        {
          'id': 'gpt-6.1-sol',
          'name': 'Sol',
          'efforts': ['high', 'low'],
          'defaultEffort': 'high',
        },
        {
          'id': 'vendor/a:b.c_d-1',
          'efforts': ['none', 'minimal', 'ultra', 'persistent'],
        },
      ],
    });
    expect(ChatModelsResult.fromJson({}).models, isEmpty);
    expect(ChatModelsResult.fromJson({'models': 'bad'}).models, isEmpty);
    expect(
      ChatModelsResult.fromJson({
        'models': [
          for (var i = 0; i < 70; i++)
            {
              'id': 'model$i',
              'efforts': ['high'],
            },
        ],
      }).models,
      hasLength(64),
    );
    expect(
      ChatModelsResult.fromJson({
        'models': [
          {
            'id': 'a' * 128,
            'efforts': ['high'],
          },
        ],
      }).models.single.id.length,
      128,
    );
  });

  late FakeConnector connector;
  late MemoryLog log;
  late Link link;
  setUp(() {
    connector = FakeConnector();
    log = MemoryLog();
    link = Link(target: target, log: log, options: fast, connector: connector);
  });
  tearDown(() async {
    await link.dispose();
  });
  Future<FakeTransport> online() async {
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    return connector.transports.last;
  }

  test('chat.model sends valid speed changes and rejects incompatible fields before RPC', () async {
    const claude = {'session': 's', 'agent': 'claude'};
    const codex = {'session': 's', 'agent': 'codex', 'model': 'gpt-6.2-sol', 'effort': 'high'};
    final t = await online();
    t.handler = (request) => t.result(request, {'sent': true});
    final valid = <JsonMap>[
      {...claude, 'fast': false},
      for (final speed in ['standard', 'priority', 'ultrafast']) {...codex, 'speed': speed},
    ];
    for (final j in valid) {
      final params = ChatModelParams.fromJson(j);
      expect((await link.chatModel(params)).accepted, isTrue);
    }
    for (final j in <JsonMap>[
      {...claude, 'speed': 'standard', 'model': 'opus'},
      for (final field in [
        {'model': 'opus'},
        {'effort': 'high'},
        {'ultracode': false},
        {'speed': 'standard'},
      ])
        {...claude, 'fast': false, ...field},
      {...codex, 'fast': false},
      {...codex, 'speed': 'priority', 'fast': true},
      {...codex, 'speed': 'flex'},
      {...codex, 'speed': 'fast'},
      {...codex, 'speed': 'priority', 'model': null},
      {...codex, 'speed': 'priority', 'effort': null},
      {...codex, 'speed': 'priority', 'ultracode': false},
      for (final agent in ['agy', 'pi', 'opencode']) ...[
        {'session': 's', 'agent': agent, 'agentPid': 42, 'binding': 'a' * 64, 'model': 'valid', 'fast': false},
        {'session': 's', 'agent': agent, 'agentPid': 42, 'binding': 'a' * 64, 'model': 'valid', 'speed': 'standard'},
      ],
    ]) {
      await expectLater(link.chatModel(ChatModelParams.fromJson(j)), throwsArgumentError, reason: '$j');
    }
    expect(t.calls.where((r) => r['method'] == 'chat.model').map((r) => r['params']), valid);
  });

  test('chat.rows validates model speed using the subscription agent', () async {
    final feed = link.openChat(agent: 'codex', path: '/fixture/rollout.jsonl');
    final state = ChatState();
    final received = <ChatUpdate>[];
    final sub = feed.updates.listen((update) {
      received.add(update);
      state.apply(update);
    });
    addTearDown(sub.cancel);
    final t = await online();
    for (final speed in ['priority', 'fast']) {
      t.notify('chat.rows', {
        'subscriptionId': feed.subscriptionId,
        'model': {'speed': speed},
      });
    }
    await until(() => received.length == 2);
    expect(received.first.model?['speed'], 'priority');
    expect(received.last.toJson(), isNot(contains('model')));
    expect(state.model?['speed'], 'priority');
  });

  test('chat.rows queue examples reach the ChatFeed as complete updates (§6.13)', () async {
    final feed = link.openChat(agent: 'codex', path: '/fixture/rollout.jsonl', session: 'ph-web-1');
    final received = <ChatUpdate>[];
    final sub = feed.updates.listen(received.add);
    addTearDown(sub.cancel);
    final t = await online();
    final examples = objects(vectors['6.13.5'] as String);
    for (final example in examples) {
      t.notify('chat.rows', {...jsonMap(example['params']), 'subscriptionId': feed.subscriptionId});
    }
    t.notify('chat.rows', {'subscriptionId': feed.subscriptionId, 'start': 52800, 'end': 52800, 'rows': []});
    await until(() => received.length == examples.length + 1);
    for (var i = 0; i < examples.length; i++) {
      final expected = jsonMap(examples[i]['params']);
      expect(received[i].queue?.toJson(), expected['queue']);
      expect(received[i].toJson()['queue'], expected['queue']);
    }
    expect(received.last.queue, isNull);
    expect(received.last.toJson(), isNot(contains('queue')));
    expect(jsonEncode(log.entries), isNot(contains('顺便把 README 也改了')));
  });

  for (final (agent, field, key) in [('claude', 'suggestion', '6.13.6'), ('codex', 'recap', '6.13.7')]) {
    test('chat.rows $field examples reach the ChatFeed as complete updates (§6.13)', () async {
      final feed = link.openChat(agent: agent, path: '/fixture/record.jsonl', session: 'ph-web-1');
      final received = <ChatUpdate>[];
      final sub = feed.updates.listen(received.add);
      addTearDown(sub.cancel);
      final t = await online();
      final examples = objects(vectors[key] as String).map((example) => jsonMap(example['params'])).toList();
      for (final params in examples) {
        t.notify('chat.rows', {...params, 'subscriptionId': feed.subscriptionId});
      }
      t.notify('chat.rows', {'subscriptionId': feed.subscriptionId, 'rows': []});
      await until(() => received.length == examples.length + 1);
      for (var i = 0; i < examples.length; i++) {
        final update = received[i];
        expect(update.rows, isEmpty);
        expect(field == 'suggestion' ? update.suggestion?.toJson() : update.recap?.toJson(), examples[i][field]);
        expect(update.toJson()[field], examples[i][field]);
        expect(ChatUpdate.fromJson(update.toJson()).toJson(), update.toJson());
      }
      expect(received.last.suggestion, isNull);
      expect(received.last.recap, isNull);
      expect(received.last.toJson(), isNot(contains(field)));
      expect(jsonEncode(log.entries), isNot(contains(jsonMap(examples.first[field])['text'] as String)));
    });
  }

  for (final agent in ['codex', 'agy', 'claude']) {
    test('$agent can read transcripts from a helper that rejects the screen subscription session', () async {
      final oldHelper = await online();
      oldHelper.handler = (req) {
        if (req['method'] != 'chat.subscribe') return oldHelper.respond(req);
        final p = jsonMap(req['params']);
        if (p.containsKey('session')) return oldHelper.error(req, -32602, 'invalid_params');
        oldHelper.result(req, {});
        oldHelper.notify('chat.rows', {
          'subscriptionId': p['subscriptionId'],
          'reset': true,
          'file': 'fixture-file',
          'end': 10,
          'rows': [],
        });
      };
      final feed = link.openChat(agent: agent, path: '/fixture/rollout.jsonl', session: 'ph-web-1');
      final initial = await feed.updates.first;
      expect(initial.queue, isNull);
      final attempts = oldHelper.calls.where((r) => r['method'] == 'chat.subscribe').map((r) => jsonMap(r['params']));
      expect(attempts, hasLength(2));
      expect(attempts.first, {...attempts.last, 'session': 'ph-web-1'});
      expect(attempts.last, isNot(contains('session')));

      await oldHelper.disconnect();
      await until(() => connector.transports.length == 2 && link.status.phase == LinkPhase.online);
      final restored = connector.transports.last.calls.singleWhere((r) => r['method'] == 'chat.subscribe');
      expect(jsonMap(restored['params']), {...attempts.first, 'after': 10, 'file': 'fixture-file'});
    });
  }

  final calls = <String, Future<dynamic> Function(Link)>{
    'chat.prompt': (l) => l.chatPrompt(prompt),
    'chat.ready': (l) => l.chatReady(ready),
    'chat.send': (l) => l.chatSend(send),
    'chat.interrupt': (l) => l.chatInterrupt(interrupt),
    'chat.sendNow': (l) => l.chatSendNow(sendNow),
    'chat.withdraw': (l) => l.chatWithdraw(withdraw),
    'chat.keys': (l) => l.chatKeys(keys),
    'chat.fill': (l) => l.chatFill(fill),
    'chat.model': (l) => l.chatModel(model),
    'chat.models': (l) => l.chatModels(models),
  };
  final params = {
    'chat.prompt': prompt.toJson(),
    'chat.ready': ready.toJson(),
    'chat.send': send.toJson(),
    'chat.interrupt': interrupt.toJson(),
    'chat.sendNow': sendNow.toJson(),
    'chat.withdraw': withdraw.toJson(),
    'chat.keys': keys.toJson(),
    'chat.fill': fill.toJson(),
    'chat.model': model.toJson(),
    'chat.models': models.toJson(),
  };
  final results = <String, JsonMap>{
    'chat.prompt': {'open': false, 'last': -1, 'cols': 80, 'rows': 24},
    'chat.ready': {'ready': false, 'reason': 'draft'},
    'chat.send': {'sent': false, 'reason': 'images', 'pasted': true},
    'chat.interrupt': {'sent': false, 'reason': 'busy'},
    'chat.sendNow': {'sent': false, 'reason': 'empty'},
    'chat.withdraw': {
      'withdrawn': ['sentinel-withdrawn-text'],
      'reason': 'waiting',
      'left': true,
    },
    'chat.keys': {'sent': false, 'reason': 'changed'},
    'chat.fill': {'sent': false, 'reason': 'unconfirmed', 'pasted': true},
    'chat.model': {'sent': true, 'command': '/model opus'},
    'chat.models': {'models': <Object>[]},
  };
  for (final entry in calls.entries) {
    final method = entry.key;
    test('$method request shape, result and no payload logging', () async {
      final t = await online();
      t.handler = (req) {
        if (req['method'] == method) {
          t.result(req, results[method]!);
        } else {
          t.respond(req);
        }
      };
      final result = await entry.value(link);
      expect(result.toJson(), results[method]);
      final req = t.calls.singleWhere((r) => r['method'] == method);
      expect(req, {'jsonrpc': '2.0', 'id': isA<int>(), 'method': method, 'params': params[method]});
      expect(jsonEncode(log.entries), isNot(contains('sentinel-user-text')));
      expect(jsonEncode(log.entries), isNot(contains(fillText)));
      expect(jsonEncode(log.entries), isNot(contains('sentinel-withdrawn-text')));
      expect(jsonEncode(log.entries), isNot(contains('/fixture/')));
    });
    for (final error in {
      if (method == 'chat.fill') -32601: 'method_not_found',
      -32602: 'invalid_params',
      3001: 'not_found',
      4001: 'unsupported',
      -32603: 'internal_error',
    }.entries) {
      test('$method preserves RPC ${error.value}', () async {
        final t = await online();
        t.handler = (req) {
          if (req['method'] == method) {
            t.error(req, error.key, error.value);
          } else {
            t.respond(req);
          }
        };
        await expectLater(
          entry.value(link),
          throwsA(
            isA<RpcError>()
                .having((e) => e.code, 'code', error.key)
                .having((e) => e.reason, 'reason', error.value)
                .having((e) => e.toString(), 'safe string', isNot(contains('sensitive'))),
          ),
        );
      });
    }
    test('$method uses request timeout', () async {
      final t = await online();
      t.handler = (req) {
        if (req['method'] != method) t.respond(req);
      };
      final deadline = fast.requestTimeout + Duration(seconds: method == 'chat.withdraw' ? 32 : 0);
      final timers = <Duration>[];
      await runZoned(
        () => expectLater(entry.value(link), throwsA(isA<TimeoutException>())),
        zoneSpecification: ZoneSpecification(
          createTimer: (self, parent, zone, duration, callback) {
            timers.add(duration);
            return parent.createTimer(zone, duration == deadline ? Duration.zero : duration, callback);
          },
        ),
      );
      expect(timers, contains(deadline));
      expect(link.status.phase, LinkPhase.online);
    });
    test('$method fails on disconnect and is never replayed', () async {
      final t = await online();
      t.handler = (req) {
        if (req['method'] != method) t.respond(req);
      };
      final failure = expectLater(entry.value(link), throwsA(isA<LinkFailure>()));
      await until(() => t.calls.any((r) => r['method'] == method));
      await t.disconnect();
      await failure;
      await until(() => connector.transports.length == 2 && link.status.phase == LinkPhase.online);
      expect(connector.transports.last.calls.where((r) => r['method'] == method), isEmpty);
    });
    test('$method fails while offline', () async {
      await expectLater(entry.value(link), throwsA(isA<LinkFailure>()));
      expect(connector.transports, isEmpty);
    });
  }
  test('all failure reasons remain distinguishable', () async {
    final t = await online();
    for (final reason in [
      'noAgent',
      'background',
      'inMode',
      'composer',
      'draft',
      'waiting',
      'running',
      'idle',
      'images',
      'busy',
      'unknown',
      'conversation',
      'command',
      'paste',
      'changed',
      'futureReason',
    ]) {
      t.handler = (req) {
        if (req['method'] == 'chat.keys') {
          t.result(req, {'sent': false, 'reason': reason});
        } else {
          t.respond(req);
        }
      };
      final result = await link.chatKeys(keys);
      expect(result.reason, reason);
      expect(result.accepted, isFalse);
    }
  });
  test('send extends timeout for each Claude image', () async {
    final t = await online();
    t.handler = (req) {
      if (req['method'] == 'chat.send') {
        unawaited(Future<void>.delayed(const Duration(milliseconds: 260), () => t.result(req, {'sent': true})));
      } else {
        t.respond(req);
      }
    };
    final result = await link.chatSend(
      const ChatSendParams(session: 's', agent: 'claude', attachments: ['/fixture/a.PNG']),
    );
    expect(result.accepted, isTrue);
  });
  test('agy prompt result and form examples in protocol.md roundtrip', () {
    final section614 = doc.split('### 6.14 `chat.prompt`')[1].split('### 6.15 ')[0];
    final agyBlock = section614.split('**agy 的 `form`**')[1].split('```jsonc\n')[1].split('\n```').first;
    final items = objects(agyBlock);
    expect(items, hasLength(3));
    final promptRes = ChatPromptResult.fromJson(items[0]);
    expect(promptRes.toJson(), items[0]);
    expect(promptRes.id, hasLength(64));
    final forms = items.sublist(1);
    for (final j in forms) {
      expect(ChatForm.fromJson(j).toJson(), j);
    }
    final perm = ChatForm.fromJson(forms[0]);
    expect(perm.options.map((o) => o.keys), [
      ['1'],
      ['2'],
      ['4'],
    ]);
    expect(perm.input?.toJson(), {'kind': 'deny', 'submit': true});
    final multi = ChatForm.fromJson(forms[1]);
    expect(multi.multi, isTrue);
    expect(multi.next, ['Enter']);
    expect(multi.input?.toJson(), {'kind': 'answer', 'submit': true});
  });
}
