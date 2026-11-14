import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/prompt.dart';

// PromptView's reading of chat.prompt (protocol §6.14) and the rules the
// panel draws by (DESIGN-mobile §6.2, §6.5). The JSON is protocol.md's.

// The example's top edge is written "────────…" there; a pane draws it
// across its width.
final _edge = '─' * 80;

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
      final v = PromptView.fromPrompt(_bashResult())!;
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
      expect(v.lines[7].single.fg, const TermColor.index(4));
      expect(v.lines[11].single.fg, const TermColor.rgb(0x999999));
      expect(v.lines[9], hasLength(3));
    });

    test('takes the rows above the question as the upper part', () {
      final v = PromptView.fromPrompt(_bashResult())!;
      expect(v.upper.map(lineText), [' Bash command', '', '   echo s10 > bash.txt', '   Write a marker']);
      // Plain and without the terminal's margin, for the Messages card.
      expect(v.frame, ['Bash command', '', '  echo s10 > bash.txt', '  Write a marker']);
    });

    test('reads a multiple choice form, without "Chat about this"', () {
      final v = PromptView.fromPrompt({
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

    test('an unrecognized box has rows and no choices', () {
      final r = _bashResult();
      (r['screen']! as Map<String, Object?>).remove('form');
      final v = PromptView.fromPrompt(r)!;
      expect(v.recognized, isFalse);
      expect(v.upper, isEmpty);
      expect(v.lines, hasLength(12));
    });

    test('no box, or no content, is null', () {
      expect(PromptView.fromPrompt({'open': false, 'last': 30, 'cols': 120, 'rows': 40}), isNull);
      expect(PromptView.fromPrompt({'open': true, 'first': 11, 'last': 22, 'cols': 120, 'rows': 40}), isNull);
    });

    test('a waiting value it does not know reads as a permission', () {
      expect(WaitKind.of('question'), WaitKind.question);
      expect(WaitKind.of('dialog'), WaitKind.dialog);
      expect(WaitKind.of('permission'), WaitKind.permission);
      expect(WaitKind.of('something-new'), WaitKind.permission);
      expect(WaitKind.of(null), WaitKind.permission);
    });

    test('colors other than an index or #rrggbb are the default', () {
      expect(TermColor.parse(256), isNull);
      expect(TermColor.parse('red'), isNull);
      expect(TermColor.parse('#12345'), isNull);
      expect(TermColor.parse(15), const TermColor.index(15));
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
        [TermSpan('─' * 40)],
        [TermSpan(' Here is the plan:')],
        [TermSpan('╌' * 40)],
        [TermSpan(' 订单导出 CSV', bold: true)],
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
      // Not the server's to say; unknown values are not sent all the same.
      expect(NotSent.of('offline'), NotSent.other);
      expect(NotSent.of('other'), NotSent.other);
      expect(NotSent.of('something-new'), NotSent.other);
      expect(NotSent.of(null), NotSent.other);
    });

    test('results', () {
      expect(Sent.fromJson({'sent': true}).sent, isTrue);
      final busy = Sent.fromJson({'sent': false, 'reason': 'busy'});
      expect(busy.sent, isFalse);
      expect(busy.reason, NotSent.busy);
      expect(Sent.fromJson({'sent': false, 'reason': 'paste', 'pasted': true}).pasted, isTrue);
      // Neither sent nor a reason: not sent.
      expect(Sent.fromJson(const {}).sent, isFalse);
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
  });
}
