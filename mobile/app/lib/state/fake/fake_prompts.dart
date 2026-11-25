import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart'
    show ChatColor, ChatForm, ChatFormInput, ChatFormOption, ChatPromptResult, ChatScreen, ChatSpan, PaneAgent;

import '../prompt.dart';
import '../sessions.dart';

// The prompts' fixtures, and a source that answers
// them after a delay, or fails the way the protocol says, as scripted.

/// What the next chat.keys does in [FakePrompts], instead of its default.
class FakeKeys {
  /// Sent; the screen then shows [next], or no box when null.
  FakeKeys.answered([this.next]) : outcome = const Sent.ok(), replace = true;

  /// Not sent. [screen] (or no box, with [gone]) replaces what the screen
  /// shows; otherwise it stays.
  FakeKeys.failed(NotSent reason, {PromptView? screen, bool gone = false})
    : outcome = Sent.not(reason),
      next = screen,
      replace = gone || screen != null;

  final Sent outcome;
  final PromptView? next;
  final bool replace;
}

/// What the next chat.fill does in [FakePrompts], instead of its default.
class FakeFill {
  /// Sent; the screen then shows [next], or no box when null.
  FakeFill.answered([this.next]) : outcome = const Sent.ok(), replace = true;

  FakeFill.failed(NotSent reason, {bool pasted = false, PromptView? screen, bool gone = false})
    : outcome = Sent.not(reason, pasted: pasted),
      next = screen,
      replace = gone || screen != null;

  final Sent outcome;
  final PromptView? next;
  final bool replace;
}

/// The fixtures' source. Answers after [latency]; unscripted, a choice closes
/// the box, a tick toggles, an arrow moves the cursor.
class FakePrompts implements PromptSource {
  FakePrompts(this.sessions, {Map<String, PromptView?> screens = const {}, this.latency = defaultLatency}) {
    screens.forEach(show);
  }

  static const defaultLatency = Duration(milliseconds: 450);

  final SessionsSource sessions;
  final Duration latency;

  /// Scripted replies to chat.keys, per session, used in order.
  final keyReplies = <String, List<FakeKeys>>{};

  /// Scripted replies to chat.fill, per session, used in order.
  final fillReplies = <String, List<FakeFill>>{};

  /// Scripted replies to Esc followed by chat.send, per session, used in order.
  final wordReplies = <String, List<WordsSent>>{};

  /// What was pressed and said, for the tests.
  final pressed = <(String, List<String>)>[];
  final filled = <(String, String, String)>[];
  final said = <(String, String)>[];

  final _screens = <String, PromptView?>{};
  final _notifiers = <String, ValueNotifier<PromptView?>>{};
  var _serial = 0;

  String _token(String id) => 'fake-$id-${_serial++}';

  PromptView? _screen(String id) {
    if (!_screens.containsKey(id)) {
      PromptView? p;
      for (final s in sessions.sessions) {
        if (s.id == id) p = s.prompt;
      }
      _screens[id] = p == null ? null : (p.token == null ? p.copyWith(token: _token(id)) : p);
    }
    return _screens[id];
  }

  /// Puts [view] on the session's screen, as if the terminal drew it.
  void show(String id, PromptView? view) {
    _screens[id] = view == null ? null : (view.token == null ? view.copyWith(token: _token(id)) : view);
    _notifiers[id]?.value = _screens[id];
  }

  ValueNotifier<PromptView?> _notifier(String id) => _notifiers.putIfAbsent(id, () => ValueNotifier(_screen(id)));

  @override
  PromptView? current(String sessionId) => _screen(sessionId);

  @override
  PromptWatch watch(String sessionId) => _FakeWatch(this, sessionId);

  @override
  Future<Sent> sendKeys(String sessionId, {required String token, required List<String> keys}) async {
    pressed.add((sessionId, keys));
    await Future<void>.delayed(latency);
    final script = keyReplies[sessionId];
    if (script != null && script.isNotEmpty) {
      final r = script.removeAt(0);
      if (r.replace) show(sessionId, r.next);
      return r.outcome;
    }
    final screen = _screen(sessionId);
    if (screen == null || screen.token != token) return const Sent.not(NotSent.changed);
    show(sessionId, _after(sessionId, screen, keys));
    return const Sent.ok();
  }

  /// The screen after [keys], unscripted.
  PromptView? _after(String id, PromptView p, List<String> keys) {
    if (p.kind != WaitKind.dialog && p.multi) {
      final i = p.options.indexWhere((o) => listEquals(o.keys, keys));
      if (i >= 0) {
        return p.copyWith(
          token: _token(id),
          options: [for (var j = 0; j < p.options.length; j++) j == i ? _toggled(p.options[j]) : p.options[j]],
        );
      }
    }
    // Moving the cursor or the page leaves the box open.
    if (keys.every((k) => k == 'Up' || k == 'Down' || (k == 'Tab' && !p.multi))) return p.copyWith(token: _token(id));
    return null;
  }

  static PromptOption _toggled(PromptOption o) => PromptOption(
    o.label,
    description: o.description,
    keys: o.keys,
    current: o.current,
    checked: !(o.checked ?? false),
  );

  @override
  Future<Sent> fill(String sessionId, {required String token, required String text}) async {
    filled.add((sessionId, token, text));
    await Future<void>.delayed(latency);
    final script = fillReplies[sessionId];
    if (script != null && script.isNotEmpty) {
      final r = script.removeAt(0);
      if (r.replace) show(sessionId, r.next);
      return r.outcome;
    }
    final screen = _screen(sessionId);
    if (screen == null || screen.token != token) return const Sent.not(NotSent.changed);
    final input = screen.input;
    if (input == null) return const Sent.not(NotSent.noInput);
    if (input.text != null) return const Sent.not(NotSent.draft);
    show(
      sessionId,
      input.submit
          ? null
          : screen.copyWith(
              token: _token(sessionId),
              input: PromptInput(input.kind, submit: false, text: text, checked: true),
            ),
    );
    return const Sent.ok();
  }

  @override
  Future<WordsSent> answerInWords(
    String sessionId, {
    required String token,
    required List<String> cancel,
    required String text,
  }) async {
    said.add((sessionId, text));
    await Future<void>.delayed(latency);
    final script = wordReplies[sessionId];
    if (script != null && script.isNotEmpty) {
      final r = script.removeAt(0);
      if (r.closing == null) show(sessionId, null);
      return r;
    }
    final screen = _screen(sessionId);
    if (screen == null || screen.token != token) return const WordsSent(closing: NotSent.changed);
    show(sessionId, null);
    return const WordsSent();
  }
}

class _FakeWatch implements PromptWatch {
  _FakeWatch(this.fake, this.id);
  final FakePrompts fake;
  final String id;
  final _mine = <VoidCallback>[];

  @override
  PromptView? get value => fake._screen(id);

  @override
  void addListener(VoidCallback listener) {
    _mine.add(listener);
    fake._notifier(id).addListener(listener);
  }

  @override
  void removeListener(VoidCallback listener) {
    _mine.remove(listener);
    fake._notifiers[id]?.removeListener(listener);
  }

  @override
  Future<PromptView?> reread({String? after}) async {
    await Future<void>.delayed(fake.latency ~/ 3);
    return fake._screen(id);
  }

  @override
  void close() {
    for (final l in _mine) {
      fake._notifiers[id]?.removeListener(l);
    }
    _mine.clear();
  }
}

// The fixtures: canvas D4 and the I row, as the helper would read them.

TermLine _row(String text, {bool bold = false, bool dim = false, ChatColor? fg, ChatColor? bg}) => [
  if (text.isNotEmpty) ChatSpan(text: text, bold: bold, dim: dim, fg: fg, bg: bg),
];

final TermLine _edge = _row('─' * 60);
final TermLine _dash = _row('╌' * 60);
const _gray = ChatColor.rgb('#999999');
const _blue = ChatColor.index(4);

/// Builds a fixture the way PromptView.fromPrompt reads one.
PromptView _view(
  WaitKind kind,
  List<TermLine> lines, {
  String question = '',
  List<PromptOption> options = const [],
  bool multi = false,
  PromptInput? input,
  List<String> next = const [],
  List<String> cancel = const ['Escape'],
  List<PromptTab> tabs = const [],
  String? plan,
  bool planCut = false,
}) {
  final frame = plainLines(upperPart(lines, question));
  return PromptView(
    kind: kind,
    question: question,
    options: options,
    multi: multi,
    input: input,
    frame: frame,
    plan: plan,
    lines: lines,
    next: next,
    cancel: cancel,
    tabs: tabs,
    planCut: planCut,
    // As the helper gives it (protocol §6.14): the box's words, not its cursor nor
    // its ticks.
    id: [kind.name, question, ...options.map((o) => o.label), ...frame].join('\n'),
  );
}

List<PromptOption> _choices(List<String> labels, {List<String?> details = const []}) => [
  for (var i = 0; i < labels.length; i++)
    PromptOption(labels[i], description: i < details.length ? details[i] : null, keys: ['${i + 1}'], current: i == 0),
];

List<TermLine> _choiceRows(List<String> labels, {int cursor = 0}) => [
  for (var i = 0; i < labels.length; i++)
    _row(i == cursor ? ' ❯ ${i + 1}. ${labels[i]}' : '   ${i + 1}. ${labels[i]}', fg: i == cursor ? _blue : null),
];

/// D4: a question with three answers.
PromptView promptQuestion() {
  const labels = ['游标（推荐）', '偏移量', '两种都支持'];
  const details = ['稳定，适合无限滚动；不能直接跳到第 N 页', '实现简单，能跳页；翻页时数据有增删会重复或漏项', '接口复杂一些，前端按场景选'];
  return _view(
    WaitKind.question,
    [
      _edge,
      _row('分页用哪种方式？'),
      [],
      for (var i = 0; i < labels.length; i++) ...[
        _row(i == 0 ? '❯ 1. ${labels[i]}' : '  ${i + 1}. ${labels[i]}', fg: i == 0 ? _blue : null),
        _row('     ${details[i]}'),
      ],
      _row('  4. Type something.'),
      _edge,
      _row('  5. Chat about this'),
      [],
      _row('Enter to select · Tab/Arrow keys to navigate · Esc to cancel', fg: _gray),
    ],
    question: '分页用哪种方式？',
    options: _choices(labels, details: details),
    input: const PromptInput(InputKind.answer),
  );
}

const _bashLabels = [
  'Yes',
  "Yes, and don't ask again for npm run test commands in /home/u/atlas/api",
  'Yes, and switch to auto mode · auto mode handles these prompts for you',
  'No',
];

/// I1: running a command.
PromptView promptBash() => _view(
  WaitKind.permission,
  [
    _edge,
    _row(' Bash command', bold: true),
    _row(' Run the orders test suite'),
    _dash,
    _row(' npm run test -- src/orders --reporter=dot'),
    _dash,
    _row(' Do you want to proceed?'),
    ..._choiceRows(_bashLabels),
    [],
    _row(' Esc to cancel · Tab to amend', fg: _gray),
  ],
  question: 'Do you want to proceed?',
  options: _choices(_bashLabels),
  input: const PromptInput(InputKind.deny),
);

/// I7: the box that replaced the one the user chose on.
PromptView promptMigrate() {
  const labels = ['Yes', "Yes, and don't ask again for npx prisma commands in /home/u/atlas/api", 'No'];
  return _view(
    WaitKind.permission,
    [
      _edge,
      _row(' Bash command', bold: true),
      _row(' Apply a new migration to the dev database'),
      _dash,
      _row(' npx prisma migrate dev --name orders_cursor'),
      _dash,
      _row(' Do you want to proceed?'),
      ..._choiceRows(labels),
      [],
      _row(' Esc to cancel · Tab to amend', fg: _gray),
    ],
    question: 'Do you want to proceed?',
    options: _choices(labels),
    input: const PromptInput(InputKind.deny),
  );
}

const _add = ChatColor.rgb('#1e3a22');
const _del = ChatColor.rgb('#4a2220');

/// I2: an edit, with its diff.
PromptView promptEdit() {
  const labels = ['Yes', 'Yes, allow all edits during this session (shift+tab)', 'No'];
  TermLine same(String s) => _row(s);
  TermLine add(String s) => _row(s, bg: _add);
  TermLine del(String s) => _row(s, bg: _del);
  return _view(
    WaitKind.permission,
    [
      _edge,
      _row(' Edit file', bold: true),
      _row(' src/orders/list.ts'),
      _dash,
      same(' 41   export async function listOrders(db: Db, q: ListQuery) {'),
      del(" 42 -   const rows = await db.orders.findMany({ orderBy: { id: 'desc' } })"),
      add(' 42 +   const take = Math.min(q.limit ?? 50, 200)'),
      add(' 43 +   const rows = await db.orders.findMany({'),
      add(' 44 +     where: q.cursor ? { id: { lt: q.cursor } } : undefined,'),
      add(" 45 +     orderBy: { id: 'desc' },"),
      add(' 46 +     take: take + 1,'),
      add(' 47 +   })'),
      add(' 48 +   const next = rows.length > take ? rows[take - 1].id : null'),
      del(' 49 -   return rows'),
      add(' 49 +   return { items: rows.slice(0, take), next }'),
      same(' 50   }'),
      _dash,
      _row(' Do you want to make this edit to list.ts?'),
      ..._choiceRows(labels),
      [],
      _row(' Esc to cancel · Tab to amend', fg: _gray),
    ],
    question: 'Do you want to make this edit to list.ts?',
    options: _choices(labels),
    input: const PromptInput(InputKind.deny),
  );
}

/// agy's file box (protocol §6.14): two choices, no input of its own, and Esc
/// does nothing there.
PromptView promptAgyEdit() {
  const labels = ['Yes, accept this change', 'No, reject this change'];
  return _view(
    WaitKind.permission,
    [
      _row('Pending edit', bold: true),
      _edge,
      [],
      _row('/home/u/atlas/api/src/orders/list.ts  +1', bold: true),
      _row('  41     export async function listOrders(db: Db, q: ListQuery) {'),
      _row('  42  +    // Newest first: the cursor is the last id of the page.', bg: _add),
      _row("  43       const rows = await db.orders.findMany({ orderBy: { id: 'desc' } })"),
      [],
      _row('  shift+tab to auto-approve file edits', fg: _gray),
      _row('Accept this file edit?', bold: true),
      ..._choiceRows(labels),
      [],
      _row('  ↑/↓ Navigate · f full diff', fg: _gray),
    ],
    question: 'Accept this file edit?',
    options: _choices(labels),
    cancel: const [],
  );
}

/// I3: the second of two questions, several answers allowed.
PromptView promptMulti({List<bool> checked = const [true, false, true]}) {
  const labels = ['登录', '全文搜索', '审计日志'];
  const details = ['邮箱加密码，带找回密码', '订单号、客户名、备注', '谁在什么时候改了什么'];
  return _view(
    WaitKind.question,
    [
      _edge,
      [],
      _row('这次要做哪些功能？'),
      [],
      for (var i = 0; i < labels.length; i++) ...[
        _row('${i == 0 ? '❯' : ' '} ${i + 1}. [${checked[i] ? '✔' : ' '}] ${labels[i]}'),
        _row('         ${details[i]}'),
      ],
      _row('  4. [ ] Type something'),
      _row('     Submit'),
    ],
    question: '这次要做哪些功能？',
    multi: true,
    input: const PromptInput(InputKind.answer, submit: false),
    next: const ['Tab'],
    options: [
      for (var i = 0; i < labels.length; i++)
        PromptOption(labels[i], description: details[i], keys: ['${i + 1}'], current: i == 0, checked: checked[i]),
    ],
    tabs: const [PromptTab('存储', TabState.done), PromptTab('功能', TabState.current), PromptTab('Submit', TabState.todo)],
  );
}

/// I4: the last page of several questions.
PromptView promptReview() {
  const labels = ['Submit answers', 'Cancel'];
  return _view(
    WaitKind.question,
    [
      _edge,
      [],
      _row('Review your answers', bold: true),
      [],
      _row(' ● 存储用哪个数据库？'),
      _row('   → PostgreSQL'),
      _row(' ● 这次要做哪些功能？'),
      _row('   → 登录, 审计日志'),
      [],
      _row('Ready to submit your answers?'),
      [],
      ..._choiceRows(labels),
    ],
    question: 'Ready to submit your answers?',
    options: _choices(labels),
    tabs: const [PromptTab('存储', TabState.done), PromptTab('功能', TabState.done), PromptTab('Submit', TabState.current)],
  );
}

/// The plan of I5, as the transcript holds it.
const planText = '''## 订单导出 CSV

### 背景

后台要按当前的筛选条件导出订单，现在只能一页页复制。数据量最大的客户有 6 万多条。

### 步骤

1. 新增 `GET /orders/export`，复用 `ListQuery` 的筛选，流式写 CSV，不分页。
2. 列：订单号、下单时间、客户、金额、状态；金额从分换成元，保留两位小数。
3. 文件名带筛选条件和导出时间，响应头加 `Content-Disposition`。
4. 前端在筛选栏加“导出”，带上当前的查询参数，导出中按钮转圈。
5. 超过 10 万行返回 413，提示缩小范围。

### 不做的

- Excel 格式、异步导出和邮件发送。
- 导出历史。

### 验证

用 2000 条测试数据比对行数和金额合计；跑 orders 的测试；在 staging 上导一次最大的客户。
''';

/// I5: leaving plan mode. With [cut], the transcript's plan did not match the
/// screen and only the screen's start is shown (§6.2).
PromptView promptPlan({bool cut = false}) {
  const labels = ['Yes, and use auto mode', 'Yes, manually approve edits'];
  const question = 'Claude has written up a plan and is ready to execute. Would you like to proceed?';
  final lines = <TermLine>[
    _row('▔' * 60),
    [],
    _edge,
    _row(' Ready to code?', bold: true),
    [],
    _row(" Here is Claude's plan:"),
    _dash,
    _row(' 订单导出 CSV', bold: true),
    [],
    _row(' 背景', bold: true),
    [],
    _row(' 后台要按当前的筛选条件导出订单，现在只能一页页复制。数据量最大的客户有 6 万多条。'),
    [],
    _row(' 步骤', bold: true),
    [],
    _row(' 1. 新增 GET /orders/export，复用 ListQuery 的筛选，流式写 CSV，不分页。'),
    _row('                                                                   ↓'),
    _edge,
    _row(' $question'),
    [],
    ..._choiceRows(labels),
    _row('   3. Tell Claude what to change'),
    _row('      shift+tab to approve with this feedback', fg: _gray),
    [],
    _row(' ctrl+g to edit in nano · ~/.claude/plans/orders-export.md', fg: _gray),
  ];
  return PromptView.fromPrompt(
    ChatPromptResult(
      open: true,
      agent: const PaneAgent(kind: 'claude', state: 'waiting', waiting: 'permission'),
      screen: ChatScreen(
        token: 'fake-plan',
        lines: lines,
        form: ChatForm(
          question: question,
          options: [
            for (var i = 0; i < labels.length; i++)
              ChatFormOption(label: labels[i], keys: ['${i + 1}'], current: i == 0),
          ],
          input: const ChatFormInput(kind: 'revise', submit: true),
          cancel: const ['Escape'],
        ),
      ),
    ),
    plan: cut ? '# 订单导出\n\n改成异步导出，导出完发邮件。' : planText,
  )!;
}

const _unknownLabels = [
  'Yes',
  "Yes, and don't ask again for docker compose commands in /home/u/atlas/api",
  'No, and tell Claude what to do differently',
];

/// I8: a box the helper does not recognize: no form, only its rows.
PromptView promptUnknown({int cursor = 0}) => _view(WaitKind.permission, [
  _edge,
  _row(' Bash command', bold: true),
  [],
  _row('   docker compose down -v'),
  _row('   Stop containers and remove volumes', dim: true),
  [],
  _row(' Do you want to proceed?'),
  for (var i = 0; i < _unknownLabels.length; i++)
    _row(i == cursor ? ' › ${_unknownLabels[i]}' : '   ${_unknownLabels[i]}', bold: i == cursor),
  [],
  _row(' ↑↓ to select · Enter to confirm · Esc to cancel', dim: true),
]);

/// J5: the confirmation Claude raises when a switch from the phone changes
/// the model mid-conversation (ADR-0024): a dialog whose choices the helper
/// reads.
PromptView promptSwitch() {
  const labels = ['Yes, switch to Opus 5.5', 'No, go back'];
  return _view(
    WaitKind.dialog,
    [
      _row('▔' * 60),
      _row('   Switch model?', bold: true),
      _row('   Your next response will be slower and use more tokens', dim: true),
      _row(
        '   This conversation is cached for the current model. Switching to Opus 5.5 means the full history gets re-read.',
        dim: true,
      ),
      [],
      ..._choiceRows(labels),
    ],
    question: 'Switch model?',
    options: _choices(labels),
  );
}

/// I8: a dialog the user opened in the terminal (/model).
PromptView promptDialog() => _view(WaitKind.dialog, [
  _row('▔' * 60),
  _row('   Select model', bold: true),
  _row('   Switch between Claude models. Your pick becomes the default for new sessions.', dim: true),
  [],
  _row('     1. Default (recommended)  Use the default model (currently Opus 5.5)'),
  _row('     2. Opus     Opus 5.5 · Best for everyday, complex tasks'),
  _row('     3. Sonnet   Sonnet 5.5 · Efficient for routine tasks'),
  _row('     4. Haiku    Haiku 5.5 · Fastest for quick answers'),
  _row('   ❯ 5. Sonnet 4.5 ✔', fg: _blue),
  [],
  _row('   Enter to set as default · s to use this session only · Esc to cancel', dim: true),
]);
