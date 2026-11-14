import 'package:flutter/foundation.dart';

// Track C (waiting for you, DESIGN-mobile §6) owns this file and may reshape
// it. The Messages page's card (§3.3) reads PromptView too.
//
// The live PromptSource sits on phroura_core: chat.prompt with content for
// the screen (protocol §6.14), chat.keys to answer (§6.21), chat.send for
// "write another answer" (§6.20, ADR-0050 §3). Interrupting belongs to the
// chat page's input (§5.4), not to prompts.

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

/// A color read off the pane (protocol §6.14 `fg`, `bg`): a palette index, or
/// a true color 0xRRGGBB. The panel maps it to the phone's terminal palette.
@immutable
class TermColor {
  const TermColor.index(int this.index) : rgb = null;
  const TermColor.rgb(int this.rgb) : index = null;

  final int? index;
  final int? rgb;

  static TermColor? parse(Object? v) {
    if (v is int && v >= 0 && v <= 255) return TermColor.index(v);
    if (v is String && _hex.hasMatch(v)) return TermColor.rgb(int.parse(v.substring(1), radix: 16));
    return null;
  }

  static final _hex = RegExp(r'^#[0-9a-fA-F]{6}$');

  @override
  bool operator ==(Object other) => other is TermColor && other.index == index && other.rgb == rgb;

  @override
  int get hashCode => Object.hash(index, rgb);
}

/// A run of text with one style, as the pane drew it. Untrusted text.
@immutable
class TermSpan {
  const TermSpan(
    this.text, {
    this.fg,
    this.bg,
    this.bold = false,
    this.dim = false,
    this.italic = false,
    this.underline = false,
    this.reverse = false,
  });

  factory TermSpan.fromJson(Map<String, Object?> j) => TermSpan(
    j['text'] as String? ?? '',
    fg: TermColor.parse(j['fg']),
    bg: TermColor.parse(j['bg']),
    bold: j['bold'] == true,
    dim: j['dim'] == true,
    italic: j['italic'] == true,
    underline: j['underline'] == true,
    reverse: j['reverse'] == true,
  );

  final String text;
  final TermColor? fg, bg;
  final bool bold, dim, italic, underline, reverse;

  TermSpan withText(String t) =>
      TermSpan(t, fg: fg, bg: bg, bold: bold, dim: dim, italic: italic, underline: underline, reverse: reverse);

  @override
  bool operator ==(Object other) =>
      other is TermSpan &&
      other.text == text &&
      other.fg == fg &&
      other.bg == bg &&
      other.bold == bold &&
      other.dim == dim &&
      other.italic == italic &&
      other.underline == underline &&
      other.reverse == reverse;

  @override
  int get hashCode => Object.hash(text, fg, bg, bold, dim, italic, underline, reverse);
}

/// One row of the box: its runs, left to right; an empty row is [].
typedef TermLine = List<TermSpan>;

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
    this.frame = const [],
    this.plan,
    this.token,
    this.lines = const [],
    this.next = const [],
    this.cancel = const ['Escape'],
    this.tabs = const [],
    this.planCut = false,
  });

  final WaitKind kind;

  /// The line above the choices; empty when the box is not recognized.
  final String question;
  final List<PromptOption> options;
  final bool multi;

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

  /// The keys that close the box (`form.cancel`).
  final List<String> cancel;

  /// Several questions: where this one stands, when known (§6.4, §15).
  final List<PromptTab> tabs;

  /// Leaving plan mode, but the transcript's plan does not match the screen
  /// (§6.2): [frame] holds only the start the terminal shows.
  final bool planCut;

  /// The helper recognized the box's choices (`form`); otherwise only its
  /// rows can be shown (§6.6).
  bool get recognized => options.isNotEmpty;

  /// The upper part, styled: from [lines] when the screen came with them.
  List<TermLine> get upper => lines.isNotEmpty
      ? upperPart(lines, question)
      : [
          for (final l in frame) [TermSpan(l)],
        ];

  /// The same choices, ticks aside: a redraw, not another box (§6.5).
  bool sameForm(PromptView o) =>
      o.kind == kind &&
      o.question == question &&
      o.multi == multi &&
      o.options.length == options.length &&
      [for (var i = 0; i < options.length; i++) o.options[i].label == options[i].label].every((x) => x);

  /// Nothing on the screen changed: same rows, same choices.
  bool sameScreen(PromptView o) =>
      sameForm(o) &&
      listEquals(o.options, options) &&
      o.lines.length == lines.length &&
      [for (var i = 0; i < lines.length; i++) listEquals(o.lines[i], lines[i])].every((x) => x) &&
      listEquals(o.frame, frame) &&
      o.plan == plan &&
      listEquals(o.tabs, tabs);

  PromptView copyWith({String? token, List<PromptOption>? options}) => PromptView(
    kind: kind,
    question: question,
    options: options ?? this.options,
    multi: multi,
    frame: frame,
    plan: plan,
    token: token ?? this.token,
    lines: lines,
    next: next,
    cancel: cancel,
    tabs: tabs,
    planCut: planCut,
  );

  /// Reads a chat.prompt result with content (protocol §6.14). [plan] is the
  /// `plan` of the transcript's last ExitPlanMode without a result, when there
  /// is one: shown only if it matches the screen (§6.2). Null when no box is
  /// open.
  static PromptView? fromPrompt(Map<String, Object?> result, {String? plan}) {
    final screen = result['screen'];
    if (result['open'] != true || screen is! Map<String, Object?>) return null;
    final agent = result['agent'];
    final kind = WaitKind.of(agent is Map<String, Object?> ? agent['waiting'] as String? : null);
    final lines = <TermLine>[
      for (final l in (screen['lines'] as List?) ?? const [])
        [for (final s in l as List) TermSpan.fromJson(s as Map<String, Object?>)],
    ];
    List<String> keys(Object? v) => [for (final k in (v as List?) ?? const []) k as String];
    final form = screen['form'];
    var question = '';
    var multi = false;
    var options = <PromptOption>[];
    var next = <String>[];
    var cancel = const ['Escape'];
    if (form is Map<String, Object?>) {
      question = form['question'] as String? ?? '';
      multi = form['multi'] == true;
      next = keys(form['next']);
      if (form['cancel'] != null) cancel = keys(form['cancel']);
      options = [
        for (final o in (form['options'] as List?) ?? const [])
          if (o is Map<String, Object?> && o['label'] != chatAboutThis)
            PromptOption(
              o['label'] as String? ?? '',
              description: o['detail'] as String?,
              keys: keys(o['keys']),
              current: o['current'] == true,
              checked: o['checked'] as bool?,
            ),
      ];
    }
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
      multi: multi,
      frame: plainLines(upper),
      plan: shown,
      token: screen['token'] as String?,
      lines: lines,
      next: next,
      cancel: cancel,
      planCut: cut,
    );
  }

  /// `form`'s "Chat about this" is not shown: it does what "write another
  /// answer" does (§6.1).
  static const chatAboutThis = 'Chat about this';
}

final _firstChoice = RegExp(r'^[\s ]*(?:❯[\s ]+)?1\.[\s ]');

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
  final out = <TermSpan>[];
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
      out.add(s.withText(s.text.substring(i)));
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

/// Why chat.keys or chat.send pressed nothing (protocol §6.15, §6.20, §6.21).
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

  /// The phone's link was down: nothing reached the server.
  offline,

  /// A reason this app does not know, or an error: taken as not sent.
  other;

  static NotSent of(String? reason) =>
      values.firstWhere((v) => v.name == reason && v != offline && v != other, orElse: () => other);
}

/// What chat.keys did.
@immutable
class Sent {
  const Sent.ok() : reason = null, pasted = false;
  const Sent.not(NotSent this.reason, {this.pasted = false});

  /// chat.keys' or chat.send's result.
  factory Sent.fromJson(Map<String, Object?> j) =>
      j['sent'] == true ? const Sent.ok() : Sent.not(NotSent.of(j['reason'] as String?), pasted: j['pasted'] == true);

  final NotSent? reason;

  /// chat.send: something already sits in the agent's input.
  final bool pasted;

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
