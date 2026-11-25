import 'package:flutter_test/flutter_test.dart';
import 'package:phroura_core/phroura_core.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/prompt.dart';

// PromptView's reading of chat.prompt (protocol §6.14) and the rules the
// panel draws by (DESIGN-mobile §6.2, §6.5). The JSON is protocol.md's,
// decoded by phroura_core as the live link does.

// The example's top edge is written "────────…" there; a pane draws it
// across its width.
final _edge = '─' * 80;

PromptView? _read(Map<String, Object?> json, {String? plan}) =>
    PromptView.fromPrompt(ChatPromptResult.fromJson(json), plan: plan);

Map<String, Object?> _bashResult() => {
  'open': true,
  'first': 11,
  'last': 22,
  'cols': 80,
  'rows': 24,
  'agent': {'kind': 'claude', 'pid': 4712, 'state': 'waiting', 'waiting': 'permission'},
  'screen': {
    'token': 'e209c419d4b9019715b5a95764d10abc9a354fd0edab96fd7ea278c5691af1e0',
    'lines': [
      [
        {'text': _edge},
      ],
      [
        {'text': ' Bash command', 'bold': true},
      ],
      [],
      [
        {'text': '   echo s10 > bash.txt'},
      ],
      [
        {'text': '   Write a marker', 'dim': true},
      ],
      [],
      [
        {'text': ' Do you want to proceed?'},
      ],
      [
        {'text': ' ❯ 1. Yes', 'fg': 4},
      ],
      [
        {'text': "   2. Yes, and don't ask again for echo commands in /home/u/proj"},
      ],
      [
        {'text': '   3. No, and tell Claude what to do differently ('},
        {'text': 'esc', 'bold': true},
        {'text': ')'},
      ],
      [],
      [
        {'text': ' Esc to cancel · Tab to amend', 'fg': '#999999'},
      ],
    ],
    'form': {
      'question': 'Do you want to proceed?',
      'options': [
        {
          'label': 'Yes',
          'current': true,
          'keys': ['1'],
        },
        {
          'label': "Yes, and don't ask again for echo commands in /home/u/proj",
          'keys': ['2'],
        },
        {
          'label': 'No, and tell Claude what to do differently (esc)',
          'keys': ['3'],
        },
      ],
      'cancel': ['Escape'],
    },
  },
};

void main() {
  group('fromPrompt', () {
    test('reads a recognized permission box', () {
      final v = _read(_bashResult())!;
      expect(v.kind, WaitKind.permission);
      expect(v.recognized, isTrue);
      expect(v.question, 'Do you want to proceed?');
      expect(v.token, 'e209c419d4b9019715b5a95764d10abc9a354fd0edab96fd7ea278c5691af1e0');
      expect(v.options.map((o) => o.label), [
        'Yes',
        "Yes, and don't ask again for echo commands in /home/u/proj",
        'No, and tell Claude what to do differently (esc)',
      ]);
      expect(v.options.first.current, isTrue);
      expect(v.options.map((o) => o.keys), [
        ['1'],
        ['2'],
        ['3'],
      ]);
      expect(v.cancel, ['Escape']);
      expect(v.lines, hasLength(12));
      expect(v.lines[1].single.bold, isTrue);
      expect(v.lines[4].single.dim, isTrue);
      expect(v.lines[7].single.fg!.index, 4);
      expect(v.lines[11].single.fg!.rgb, '#999999');
      expect(v.lines[9], hasLength(3));
    });

    test('takes the rows above the question as the upper part', () {
      final v = _read(_bashResult())!;
      expect(v.upper.map(lineText), [' Bash command', '', '   echo s10 > bash.txt', '   Write a marker']);
      // Plain and without the terminal's margin, for the Messages card.
      expect(v.frame, ['Bash command', '', '  echo s10 > bash.txt', '  Write a marker']);
    });

    test('reads known input kinds, submit and existing text; ignores future kinds', () {
      PromptInput? readInput(Map<String, Object?> input) {
        final r = _bashResult();
        final screen = jsonMap(r['screen']);
        final form = jsonMap(screen['form']);
        r['screen'] = {
          ...screen,
          'form': {...form, 'input': input},
        };
        return _read(r)?.input;
      }

      for (final kind in InputKind.values) {
        expect(readInput({'kind': kind.name, 'submit': true}), PromptInput(kind));
      }
      expect(
        readInput({'kind': 'answer', 'submit': false, 'text': 'Exports\nReports'}),
        const PromptInput(InputKind.answer, submit: false, text: 'Exports\nReports'),
      );
      expect(readInput({'kind': 'futureKind', 'submit': true}), isNull);
      expect(_read(_bashResult())!.input, isNull);
    });

    test('reads a multiple choice form, without "Chat about this"', () {
      final v = _read({
        'open': true,
        'agent': {'kind': 'claude', 'state': 'waiting', 'waiting': 'question'},
        'screen': {
          'token': 't',
          'lines': [],
          'form': {
            'question': 'Which features do you want?',
            'options': [
              {
                'label': 'Auth',
                'detail': 'logins',
                'current': true,
                'checked': false,
                'keys': ['1'],
              },
              {
                'label': 'Search',
                'detail': 'full text',
                'checked': true,
                'keys': ['2'],
              },
              {
                'label': 'Chat about this',
                'keys': ['5'],
              },
            ],
            'multi': true,
            'next': ['Tab'],
            'cancel': ['Escape'],
          },
        },
      })!;
      expect(v.kind, WaitKind.question);
      expect(v.multi, isTrue);
      expect(v.next, ['Tab']);
      expect(v.options.map((o) => o.label), ['Auth', 'Search']);
      expect(v.options.map((o) => o.checked), [false, true]);
      expect(v.options.map((o) => o.description), ['logins', 'full text']);
    });

    test('agy\'s "Chat about this" is an answer like any (ADR-0090 §1)', () {
      final v = _read({
        'open': true,
        'agent': {'kind': 'agy', 'state': 'waiting'},
        'screen': {
          'token': 't',
          'lines': [],
          'form': {
            'question': 'Question 1/1: What next?',
            'options': [
              {
                'label': 'Ship it',
                'current': true,
                'keys': ['1'],
              },
              {
                'label': 'Chat about this',
                'keys': ['2'],
              },
            ],
            'cancel': ['Escape'],
          },
        },
      })!;
      expect(v.options.map((o) => o.label), ['Ship it', 'Chat about this']);
      expect(v.options.last.keys, ['2']);
    });

    test('two boxes the helper tells apart are two, whatever their words', () {
      Map<String, Object?> perm(String? id) => {..._bashResult(), 'id': ?id};
      final a = _read(perm('a' * 64))!;
      final b = _read(perm('b' * 64))!;
      expect(a.id, 'a' * 64);
      expect(a.sameForm(b), isFalse);
      expect(a.sameForm(_read(perm('a' * 64))!), isTrue);
      // A helper that gives no id leaves it to the words, and a permission's
      // command is among them.
      expect(_read(perm(null))!.sameForm(b), isTrue);
      Map<String, Object?> other() {
        final r = _bashResult();
        final screen = Map<String, Object?>.of(r['screen']! as Map<String, Object?>);
        final lines = List<Object?>.of(screen['lines']! as List<Object?>);
        lines[3] = [
          {'text': '   echo s11 > other.txt'},
        ];
        screen['lines'] = lines;
        screen['token'] = 'f' * 64;
        return {...r, 'screen': screen};
      }

      expect(_read(perm(null))!.sameForm(_read(other())!), isFalse);
      // Nor when what differs is cut off, or out of the rows above the question.
      Map<String, Object?> cut() {
        final r = _bashResult();
        final screen = Map<String, Object?>.of(r['screen']! as Map<String, Object?>);
        screen['token'] = 'f' * 64;
        return {...r, 'screen': screen};
      }

      expect(_read(perm(null))!.sameForm(_read(cut())!), isFalse);
    });

    test('a read that leaves its agent out takes the wait the session has', () {
      final json = {..._bashResult()}..remove('agent');
      final v = PromptView.fromPrompt(ChatPromptResult.fromJson(json), agent: 'agy', waiting: 'question')!;
      expect(v.kind, WaitKind.question);
    });

    test('an unrecognized box has rows and no choices', () {
      final r = _bashResult();
      (r['screen']! as Map<String, Object?>).remove('form');
      final v = _read(r)!;
      expect(v.recognized, isFalse);
      expect(v.upper, isEmpty);
      expect(v.lines, hasLength(12));
      // Esc is what closes a box the helper cannot read.
      expect(v.cancel, ['Escape']);
    });

    test("a form without cancel has no key that closes it, and takes no words (agy's file box)", () {
      final r = _bashResult();
      final screen = Map<String, Object?>.of(r['screen']! as Map<String, Object?>);
      screen['form'] = {
        'question': 'Accept this file edit?',
        'options': [
          {
            'label': 'Yes, accept this change',
            'current': true,
            'keys': ['1'],
          },
          {
            'label': 'No, reject this change',
            'keys': ['2'],
          },
        ],
      };
      final v = _read({
        ...r,
        'agent': {'kind': 'agy', 'pid': 4712, 'state': 'waiting', 'waiting': 'permission'},
        'screen': screen,
      })!;
      expect(v.recognized, isTrue);
      expect(v.cancel, isEmpty);
      expect(v.input, isNull);
      expect(v.takesWords, isFalse);
      // A box with either way in still takes them.
      expect(_read(_bashResult())!.takesWords, isTrue);
    });

    test('no box, or no content, is null', () {
      expect(_read({'open': false, 'last': 30, 'cols': 120, 'rows': 40}), isNull);
      expect(_read({'open': true, 'first': 11, 'last': 22, 'cols': 120, 'rows': 40}), isNull);
    });

    test('a waiting value it does not know reads as a permission', () {
      expect(WaitKind.of('question'), WaitKind.question);
      expect(WaitKind.of('dialog'), WaitKind.dialog);
      expect(WaitKind.of('permission'), WaitKind.permission);
      expect(WaitKind.of('something-new'), WaitKind.permission);
      expect(WaitKind.of(null), WaitKind.permission);
    });
  });

  group('upper part', () {
    test('drops the top edge and the rules and blanks at either end', () {
      final v = promptBash();
      final rows = v.upper.map(lineText).toList();
      expect(rows.first, ' Bash command');
      expect(rows.last, ' npm run test -- src/orders --reporter=dot');
      expect(rows.where(isRule), hasLength(1));
    });

    test('a question box without rows above has none', () {
      expect(promptQuestion().upper, isEmpty);
    });

    test('agy permission keeps Command header and command above > 1. while agy question omits lone Question label', () {
      final perm = _read({
        'open': true,
        'agent': {'kind': 'agy', 'state': 'waiting', 'waiting': 'permission'},
        'screen': {
          'token': 'a' * 64,
          'lines': [
            [
              {'text': 'Command', 'bold': true},
            ],
            [
              {'text': _edge},
            ],
            [],
            [
              {'text': 'Requesting permission for:', 'bold': true},
            ],
            [
              {'text': '   touch fx-alpha.txt'},
            ],
            [],
            [
              {'text': 'Run this command?', 'bold': true},
            ],
            [
              {'text': '> 1. Yes, run command'},
            ],
            [
              {'text': '  4. No, cancel'},
            ],
          ],
          'form': {
            'question': 'Run this command?',
            'options': [
              {
                'label': 'Yes, run command',
                'current': true,
                'keys': ['1'],
              },
              {
                'label': 'No, cancel',
                'keys': ['4'],
              },
            ],
            'input': {'kind': 'deny', 'submit': true},
            'cancel': ['Escape'],
          },
        },
      })!;
      expect(perm.upper.map(lineText), ['Command', _edge, '', 'Requesting permission for:', '   touch fx-alpha.txt']);
      expect(perm.options.last.keys, ['4']);
      expect(perm.input, const PromptInput(InputKind.deny));

      final question = _read({
        'open': true,
        'agent': {'kind': 'agy', 'state': 'waiting', 'waiting': 'question'},
        'screen': {
          'token': 'b' * 64,
          'lines': [
            [
              {'text': 'Question', 'bold': true},
            ],
            [
              {'text': _edge},
            ],
            [],
            [
              {'text': 'Question 1/1: Which fruit?', 'bold': true},
            ],
            [],
            [
              {'text': '> 1. Apple'},
            ],
            [
              {'text': '  2. Banana'},
            ],
          ],
          'form': {
            'question': 'Question 1/1: Which fruit?',
            'options': [
              {
                'label': 'Apple',
                'current': true,
                'keys': ['1'],
              },
              {
                'label': 'Banana',
                'keys': ['2'],
              },
            ],
            'input': {'kind': 'answer', 'submit': true},
            'cancel': ['Escape'],
          },
        },
      })!;
      expect(question.upper, isEmpty);
      expect(question.question, 'Question 1/1: Which fruit?');
    });

    test('rules and top edges', () {
      expect(isRule('─' * 40), isTrue);
      expect(isRule('╌' * 40), isTrue);
      expect(isRule(' Bash command'), isFalse);
      expect(isTopEdge('▔' * 40), isTrue);
      expect(isTopEdge('${'▔' * 12} Select model ${'▔' * 12}'), isTrue);
    });
  });

  group('plan', () {
    test('the transcript plan shows when it matches the screen', () {
      final v = promptPlan();
      expect(v.plan, planText);
      expect(v.planCut, isFalse);
    });

    test('a plan that does not match shows only the screen', () {
      final v = promptPlan(cut: true);
      expect(v.plan, isNull);
      expect(v.planCut, isTrue);
      expect(v.upper, isNotEmpty);
    });

    test('matching looks past Markdown marks', () {
      final upper = [
        [ChatSpan(text: '─' * 40)],
        [const ChatSpan(text: ' Here is the plan:')],
        [ChatSpan(text: '╌' * 40)],
        [const ChatSpan(text: ' 订单导出 CSV', bold: true)],
      ];
      expect(planMatches('## 订单导出 **CSV**\n\n正文', upper), isTrue);
      expect(planMatches('## 别的计划', upper), isFalse);
    });
  });

  group('not sent', () {
    test('reasons', () {
      expect(NotSent.of('changed'), NotSent.changed);
      expect(NotSent.of('busy'), NotSent.busy);
      expect(NotSent.of('inMode'), NotSent.inMode);
      expect(NotSent.of('noAgent'), NotSent.noAgent);
      expect(NotSent.of('noInput'), NotSent.noInput);
      expect(NotSent.of('focus'), NotSent.focus);
      // Not the server's to say; unknown values are not sent all the same.
      expect(NotSent.of('offline'), NotSent.other);
      expect(NotSent.of('other'), NotSent.other);
      expect(NotSent.of('something-new'), NotSent.other);
      expect(NotSent.of(null), NotSent.other);
    });

    test('results', () {
      Sent keys(Map<String, Object?> j) => Sent.action(ChatActionResult.fromJson(j));
      Sent send(Map<String, Object?> j) => Sent.send(ChatSendResult.fromJson(j));
      expect(keys({'sent': true}).sent, isTrue);
      final busy = keys({'sent': false, 'reason': 'changed'});
      expect(busy.sent, isFalse);
      expect(busy.reason, NotSent.changed);
      expect(send({'sent': false, 'reason': 'paste', 'pasted': true}).pasted, isTrue);
      expect(send({'sent': true}).sent, isTrue);
      final fill = Sent.fill(ChatSendResult.fromJson({'sent': false, 'reason': 'unconfirmed', 'pasted': true}));
      expect(fill.reason, NotSent.unconfirmed);
      expect(fill.pasted, isTrue);
      // Neither sent nor a reason, or sent with one: not sent.
      expect(keys(const {}).sent, isFalse);
      expect(keys({'sent': true, 'reason': 'busy'}).reason, NotSent.busy);
      expect(keys({'sent': false, 'reason': 'something-new'}).reason, NotSent.other);
    });
  });

  group('same box', () {
    test('a tick is the same form, another screen', () {
      final a = promptMulti();
      final b = promptMulti(checked: const [true, true, true]);
      expect(b.sameForm(a), isTrue);
      expect(b.sameScreen(a), isFalse);
    });

    test('another question is another form', () {
      expect(promptMigrate().sameForm(promptBash()), isFalse);
      expect(promptBash().sameForm(promptBash()), isTrue);
      expect(promptBash().sameScreen(promptBash()), isTrue);
    });

    test('editing input changes the screen; adding or changing the input kind changes the form', () {
      final original = promptMulti();
      expect(original.copyWith(token: 'next').input, original.input);
      final edited = original.copyWith(input: const PromptInput(InputKind.answer, submit: false, text: 'Exports'));
      expect(edited.sameForm(original), isTrue);
      expect(edited.sameScreen(original), isFalse);
      expect(original.copyWith(input: const PromptInput(InputKind.deny)).sameForm(original), isFalse);
      const withoutInput = PromptView(kind: WaitKind.question, question: 'Continue?');
      expect(withoutInput.copyWith(input: const PromptInput(InputKind.answer)).sameForm(withoutInput), isFalse);
    });
  });

  test('fake fill closes submitted pages and keeps multiple choice open with a new token and text', () async {
    final sessions = FakeSessions(const []);
    addTearDown(sessions.dispose);
    const id = 'session';
    const text = 'Exports';
    final fake = FakePrompts(sessions, latency: Duration.zero);

    for (final screen in [promptQuestion(), promptBash(), promptEdit(), promptPlan()]) {
      fake.show(id, screen);
      final token = fake.current(id)!.token!;
      expect((await fake.fill(id, token: token, text: text)).sent, isTrue);
      expect(fake.filled.last, (id, token, text));
      expect(fake.current(id), isNull);
    }

    fake.show(id, promptMulti());
    final before = fake.current(id)!;
    final token = before.token!;
    expect((await fake.fill(id, token: token, text: text)).sent, isTrue);
    final after = fake.current(id)!;
    expect(after.token, isNot(token));
    expect(after.input?.text, text);
    expect(after.sameForm(before), isTrue);
    expect((await fake.fill(id, token: token, text: text)).reason, NotSent.changed);
    expect((await fake.fill(id, token: after.token!, text: text)).reason, NotSent.draft);

    fake.fillReplies[id] = [FakeFill.failed(NotSent.unconfirmed, pasted: true)];
    final scripted = await fake.fill(id, token: after.token!, text: text);
    expect(scripted.reason, NotSent.unconfirmed);
    expect(scripted.pasted, isTrue);
  });
}
