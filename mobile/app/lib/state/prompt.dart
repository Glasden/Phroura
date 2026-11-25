import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart'
    show ChatActionResult, ChatColor, ChatPromptResult, ChatSendResult, ChatSpan;

// The Messages page's card (§3.3) reads PromptView too.
//
// The live PromptSource sits on phroura_core: chat.prompt with content for
// the screen (protocol §6.14), chat.keys to choose an option (§6.21), and
// chat.fill to write an answer (§6.29). The fallback closes the box before
// chat.send (§6.20).

/// What the agent waits for (protocol §6.5 `agent.waiting`).
enum WaitKind {
  permission,
  question,

  /// A dialog the user opened in the terminal (/model…): not the agent asking
  /// (DESIGN-mobile §6.6).
  dialog;

  /// A value this app does not know reads as a permission: the panel says
  /// "waits for your approval" and shows the box.
  static WaitKind of(String? waiting) => switch (waiting) {
    'question' => question,
    'dialog' => dialog,
    _ => permission,
  };
}

/// One row of the box: its runs, left to right, as phroura_core read them
/// (protocol §6.14 `lines`); an empty row is []. Untrusted text.
typedef TermLine = List<ChatSpan>;

/// [s] with other words, its style kept.
ChatSpan spanWithText(ChatSpan s, String text) => ChatSpan(
  text: text,
  fg: s.fg,
  bg: s.bg,
  bold: s.bold,
  dim: s.dim,
  italic: s.italic,
  underline: s.underline,
  reverse: s.reverse,
);

bool sameColor(ChatColor? a, ChatColor? b) => a?.index == b?.index && a?.rgb?.toLowerCase() == b?.rgb?.toLowerCase();

bool sameSpan(ChatSpan a, ChatSpan b) =>
    a.text == b.text &&
    sameColor(a.fg, b.fg) &&
    sameColor(a.bg, b.bg) &&
    a.bold == b.bold &&
    a.dim == b.dim &&
    a.italic == b.italic &&
    a.underline == b.underline &&
    a.reverse == b.reverse;

bool sameLine(TermLine a, TermLine b) {
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (!sameSpan(a[i], b[i])) return false;
  }
  return true;
}

String lineText(TermLine line) => line.map((s) => s.text).join();

/// A row that is all `─` or `╌`: the panel draws it as a thin line (§6.2).
bool isRule(String text) {
  final t = text.trim();
  return t.length >= 3 && t.runes.every((r) => r == 0x2500 || r == 0x254C);
}

/// The box's top edge (protocol §6.14): a rule, or a run of `▔`.
bool isTopEdge(String text) => isRule(text) || text.contains('▔▔▔▔▔▔▔▔');

/// One choice of a recognized box (protocol §6.14 `form.options`).
@immutable
class PromptOption {
  const PromptOption(this.label, {this.description, this.keys = const [], this.current = false, this.checked});

  /// As the terminal shows it, untranslated (§6.1). Untrusted text.
  final String label;

  /// The lines under it (`detail`). Untrusted text.
  final String? description;

  /// What chat.keys presses to choose it on this screen; given by the helper.
  final List<String> keys;

  /// The cursor is on it.
  final bool current;

  /// Multiple choice: whether it is ticked, as read back (§6.4).
  final bool? checked;

  @override
  bool operator ==(Object other) =>
      other is PromptOption &&
      other.label == label &&
      other.description == description &&
      listEquals(other.keys, keys) &&
      other.current == current &&
      other.checked == checked;

  @override
  int get hashCode => Object.hash(label, description, Object.hashAll(keys), current, checked);
}

enum InputKind { answer, deny, revise }

@immutable
class PromptInput {
  const PromptInput(this.kind, {this.submit = true, this.text, this.checked});
  final InputKind kind;

  /// Fill submits the page; false for multiple choice, where form.next follows.
  final bool submit;

  /// What the box's own input already holds; null when empty. Untrusted text.
  final String? text;

  /// Multiple choice: whether the input's item is ticked; words in an
  /// unticked input do not go with "next". Null elsewhere.
  final bool? checked;

  @override
  bool operator ==(Object other) =>
      other is PromptInput &&
      kind == other.kind &&
      submit == other.submit &&
      text == other.text &&
      checked == other.checked;

  @override
  int get hashCode => Object.hash(kind, submit, text, checked);
}

/// Where a question of several stands (§6.4). The form does not carry these
/// yet (§15): without them the row is not drawn.
enum TabState { done, current, todo }

@immutable
class PromptTab {
  const PromptTab(this.label, this.state);
  final String label;
  final TabState state;

  @override
  bool operator ==(Object other) => other is PromptTab && other.label == label && other.state == state;

  @override
  int get hashCode => Object.hash(label, state);
}

/// A prompt open in a session, as read off its pane (protocol §6.14's
/// `screen`) and, for a plan, from the transcript (§6.2).
@immutable
class PromptView {
  const PromptView({
    required this.kind,
    required this.question,
    this.options = const [],
    this.multi = false,
    this.input,
    this.frame = const [],
    this.plan,
    this.token,
    this.lines = const [],
    this.next = const [],
    this.cancel = const ['Escape'],
    this.tabs = const [],
    this.planCut = false,
    this.id,
  });

  final WaitKind kind;

  /// The box's identity from the read (protocol §6.14), when the helper gives
  /// one: another box can show the same words, as a second command's
  /// permission. Opaque.
  final String? id;

  /// The line above the choices; empty when the box is not recognized.
  final String question;
  final List<PromptOption> options;
  final bool multi;
  final PromptInput? input;

  /// The box's upper part: what is to be approved (a command, a diff), as
  /// plain lines. Untrusted text.
  final List<String> frame;

  /// Leaving plan mode: the plan in full, Markdown, from the transcript
  /// (§6.2). The Messages card shows its start in place of [frame].
  /// Untrusted text.
  final String? plan;

  /// The read's token: chat.keys presses only while the screen is still this
  /// one (protocol §6.21). Opaque.
  final String? token;

  /// The whole box, styled, from its top edge to its last row. Untrusted text.
  final List<TermLine> lines;

  /// Multiple choice: the keys that finish the page (`form.next`).
  final List<String> next;

  /// The keys that close the box (`form.cancel`). Empty when no key does:
  /// agy's file boxes refuse Esc (protocol §6.14), and nothing here offers to
  /// close them.
  final List<String> cancel;

  /// Several questions: where this one stands, when known (§6.4, §15).
  final List<PromptTab> tabs;

  /// Leaving plan mode, but the transcript's plan does not match the screen
  /// (§6.2): [frame] holds only the start the terminal shows.
  final bool planCut;

  /// The helper recognized the box's choices (`form`); otherwise only its
  /// rows can be shown (§6.6).
  bool get recognized => options.isNotEmpty;

  /// "Write another answer" has a way in (§6.3): the box's own input, or
  /// closing the box and sending the words as a message.
  bool get takesWords => input != null || cancel.isNotEmpty;

  /// The upper part, styled: from [lines] when the screen came with them.
  List<TermLine> get upper => lines.isNotEmpty
      ? upperPart(lines, question)
      : [
          for (final l in frame) [ChatSpan(text: l)],
        ];

  /// The same choices, ticks aside: a redraw, not another box (§6.5). Two
  /// boxes the helper tells apart are two, whatever their words. From a helper
  /// that gives no id a permission is the same only while nothing in it
  /// changed (the token covers the rows cut off too): its words can be the
  /// same for another command, out of sight.
  bool sameForm(PromptView o) =>
      (id != null && o.id != null ? id == o.id : kind != WaitKind.permission || token == o.token) &&
      o.kind == kind &&
      o.question == question &&
      o.multi == multi &&
      o.input?.kind == input?.kind &&
      o.options.length == options.length &&
      [for (var i = 0; i < options.length; i++) o.options[i].label == options[i].label].every((x) => x);

  /// Nothing on the screen changed: same rows, same choices.
  bool sameScreen(PromptView o) =>
      sameForm(o) &&
      o.input == input &&
      listEquals(o.options, options) &&
      o.lines.length == lines.length &&
      [for (var i = 0; i < lines.length; i++) sameLine(o.lines[i], lines[i])].every((x) => x) &&
      listEquals(o.frame, frame) &&
      o.plan == plan &&
      listEquals(o.tabs, tabs);

  PromptView copyWith({String? token, List<PromptOption>? options, PromptInput? input}) => PromptView(
    kind: kind,
    question: question,
    options: options ?? this.options,
    multi: multi,
    input: input ?? this.input,
    frame: frame,
    plan: plan,
    token: token ?? this.token,
    lines: lines,
    next: next,
    cancel: cancel,
    tabs: tabs,
    planCut: planCut,
    id: id,
  );

  /// Reads a chat.prompt result with content (protocol §6.14), as
  /// phroura_core decoded it. [plan] is the `plan` of the transcript's last
  /// ExitPlanMode without a result, when there is one: shown only if it
  /// matches the screen (§6.2). Null when no box is open.
  /// [agent] and [waiting] are the session's as the snapshot has them, for a
  /// read that leaves its `agent` out.
  static PromptView? fromPrompt(ChatPromptResult result, {String? plan, String? agent, String? waiting}) {
    final screen = result.screen;
    if (!result.open || screen == null) return null;
    final kind = WaitKind.of(result.agent?.waiting ?? waiting);
    final lines = [for (final l in screen.lines) List<ChatSpan>.unmodifiable(l)];
    final form = screen.form;
    final input = form?.input;
    final inputKind = switch (input?.kind) {
      'answer' => InputKind.answer,
      'deny' => InputKind.deny,
      'revise' => InputKind.revise,
      _ => null,
    };
    // agy's "Chat about this" is an answer the model wrote (ADR-0090 §1). The
    // agent asked for says whose box it is where the read leaves it out.
    final hideChatAbout = (result.agent?.kind ?? agent) != 'agy';
    final options = <PromptOption>[
      for (final o in form?.options ?? const [])
        if (!hideChatAbout || o.label != chatAboutThis)
          PromptOption(o.label, description: o.detail, keys: o.keys, current: o.current, checked: o.checked),
    ];
    final question = form?.question ?? '';
    final upper = options.isEmpty ? const <TermLine>[] : upperPart(lines, question);
    String? shown;
    var cut = false;
    if (plan != null && plan.trim().isNotEmpty) {
      if (planMatches(plan, upper)) {
        shown = plan;
      } else {
        cut = true;
      }
    }
    return PromptView(
      kind: kind,
      question: question,
      options: options,
      multi: form?.multi ?? false,
      input: input == null || inputKind == null
          ? null
          : PromptInput(inputKind, submit: input.submit, text: input.text, checked: input.checked),
      frame: plainLines(upper),
      plan: shown,
      token: screen.token,
      lines: lines,
      next: form?.next ?? const [],
      // Esc closes the boxes the helper cannot read. A form without `cancel`
      // has no key that closes it (agy's file boxes, protocol §6.14).
      cancel: form == null ? const ['Escape'] : form.cancel,
      planCut: cut,
      id: result.id == null || result.id!.isEmpty ? null : result.id,
    );
  }

  /// Claude's "Chat about this" in `form` is not shown: it does what "write
  /// another answer" does (§6.1).
  static const chatAboutThis = 'Chat about this';
}

final _firstChoice = RegExp(r'^[\s ]*(?:[❯>][\s ]+)?1\.[\s ]');

/// The rows above the question (§6.2): the box's top edge, and blank rows and
/// rules at either end, dropped. The question is the nearest row above the
/// last list that starts at 1, as the helper reads it.
List<TermLine> upperPart(List<TermLine> lines, String question) {
  if (question.isEmpty) return const [];
  final texts = lines.map(lineText).toList();
  var choices = texts.length;
  for (var i = texts.length - 1; i >= 0; i--) {
    if (_firstChoice.hasMatch(texts[i])) {
      choices = i;
      break;
    }
  }
  var q = -1;
  for (var i = choices - 1; i >= 0; i--) {
    final t = texts[i].trim();
    if (t.isEmpty || isRule(t)) continue;
    q = i;
    break;
  }
  if (q < 0) return const [];
  var start = 0;
  if (start < q && isTopEdge(texts[start])) start++;
  while (start < q && (texts[start].trim().isEmpty || isRule(texts[start]))) {
    start++;
  }
  var end = q;
  while (end > start && (texts[end - 1].trim().isEmpty || isRule(texts[end - 1]))) {
    end--;
  }
  if (start == 0 && end == 1 && q > 1 && isRule(texts[1])) return const [];
  return lines.sublist(start, end);
}

/// Rows without their common indent: the terminal's margin is not content.
List<TermLine> dedent(List<TermLine> lines) {
  int? indent;
  for (final l in lines) {
    final t = lineText(l);
    if (t.trim().isEmpty || isRule(t)) continue;
    final n = t.length - t.trimLeft().length;
    if (indent == null || n < indent) indent = n;
  }
  if (indent == null || indent == 0) return lines;
  return [for (final l in lines) isRule(lineText(l)) ? l : _dropLeading(l, indent)];
}

TermLine _dropLeading(TermLine line, int n) {
  final out = <ChatSpan>[];
  var left = n;
  for (final s in line) {
    if (left == 0) {
      out.add(s);
      continue;
    }
    var i = 0;
    while (i < s.text.length && left > 0 && s.text[i] == ' ') {
      i++;
      left--;
    }
    if (i < s.text.length) {
      left = 0;
      out.add(spanWithText(s, s.text.substring(i)));
    }
  }
  return out;
}

/// Plain rows, for the Messages card.
List<String> plainLines(List<TermLine> lines) => [for (final l in dedent(lines)) lineText(l)];

/// Whether the transcript's plan is the one on the screen (§6.2): the first
/// row of the box's plan area must appear in it. The area starts after the
/// dashed rule (`╌`), or after the first rule when there is none.
bool planMatches(String plan, List<TermLine> upper) {
  final texts = upper.map(lineText).toList();
  var at = texts.indexWhere((t) => t.contains('╌╌╌'));
  if (at < 0) at = texts.indexWhere(isRule);
  if (at < 0) return false;
  String norm(String s) => s.replaceAll(RegExp(r'[*_\x60#>]'), '').replaceAll(RegExp(r'\s+'), ' ').trim();
  for (var i = at + 1; i < texts.length; i++) {
    final t = texts[i].trim();
    if (t.isEmpty || isRule(t) || t == '↓' || t == '↑') continue;
    return norm(plan).contains(norm(t));
  }
  return false;
}

/// Why a chat action did not complete.
enum NotSent {
  /// The screen is no longer the one the token names.
  changed,

  /// Another serve is sending to this pane.
  busy,
  inMode,
  noAgent,
  background,
  idle,
  running,
  waiting,

  /// The agent's own state could not be read.
  unknown,
  conversation,
  command,
  paste,
  composer,
  draft,
  images,
  noInput,
  focus,
  unconfirmed,

  /// The TUI did not take the chord for the requested action (ADR-0098).
  keys,

  /// Codex was started before the submit chords were installed (ADR-0098).
  restart,

  /// The TUI has nothing to send immediately or withdraw (ADR-0098).
  empty,

  /// OpenCode's TUI and its session disagree on the model (ADR-0080).
  modelConflict,

  /// The phone's link was down: nothing reached the server.
  offline,

  /// A reason this app does not know, or an error: taken as not sent.
  other;

  static NotSent of(String? reason) =>
      values.firstWhere((v) => v.name == reason && v != offline && v != other, orElse: () => other);
}

/// The outcome of a chat action.
@immutable
class Sent {
  const Sent.ok({this.queued = false}) : reason = null, pasted = false;
  const Sent.not(NotSent this.reason, {this.pasted = false}) : queued = false;

  /// chat.keys' result. Not accepted (not sent, or sent with a reason) is
  /// not sent; a reason this app does not know is [NotSent.other].
  factory Sent.action(ChatActionResult r) => r.accepted ? const Sent.ok() : Sent.not(NotSent.of(r.reason));

  /// chat.send's result, the same way.
  factory Sent.send(ChatSendResult r) =>
      r.accepted ? Sent.ok(queued: r.queued) : Sent.not(NotSent.of(r.reason), pasted: r.pasted);

  factory Sent.fill(ChatSendResult r) => Sent.send(r);

  final NotSent? reason;

  /// chat.send or chat.fill: something already sits in the agent's input.
  final bool pasted;

  /// The TUI accepted this message into its pending queue (chat.send).
  final bool queued;

  bool get sent => reason == null;
}

/// What "write another answer" did (ADR-0050 §3): close the box, then send
/// the words as a new message.
@immutable
class WordsSent {
  const WordsSent({this.closing, this.sending, this.pasted = false});

  /// The box was not closed, and nothing was pressed.
  final NotSent? closing;

  /// The box was closed and the words were not sent: they go back to the
  /// chat's input.
  final NotSent? sending;
  final bool pasted;

  bool get sent => closing == null && sending == null;
}

/// Reading and answering prompts (ADR-0050).
abstract class PromptSource {
  /// The prompt open in the session now, or null.
  PromptView? current(String sessionId);

  /// Follows the session's prompt while the panel is open: the live source
  /// rereads the box about once a second (§6.3). Close it when done.
  PromptWatch watch(String sessionId);

  /// Presses [keys] on the box, if its screen is still [token]'s (chat.keys).
  Future<Sent> sendKeys(String sessionId, {required String token, required List<String> keys});

  /// Fills the box's own input with [text] and submits it (chat.fill), if its
  /// screen is still [token]'s. NotSent.noInput: this box or helper has no
  /// such input; answer in words the old way.
  Future<Sent> fill(String sessionId, {required String token, required String text});

  /// Presses [cancel] on [token]'s box, waits for the agent to be idle, and
  /// sends [text] as a new message (chat.keys, then chat.send).
  Future<WordsSent> answerInWords(
    String sessionId, {
    required String token,
    required List<String> cancel,
    required String text,
  });
}

/// A session's prompt while something shows it.
abstract class PromptWatch implements ValueListenable<PromptView?> {
  /// Reads the box now. After pressing keys, [after] is the token pressed on:
  /// the live source waits a little for the screen to move off it.
  Future<PromptView?> reread({String? after});

  void close();
}
