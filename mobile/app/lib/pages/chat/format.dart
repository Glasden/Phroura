import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatRow, TextSafe;

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import 'turns.dart';

/// The chat page's own measures (DESIGN-mobile §5, canvas D2, D3, F row):
/// logical px of the 390 × 844 canvas. Shared ones are in Floating and Space.
abstract final class ChatSize {
  /// The top: the switch's width, the subtitle's top and side insets, and
  /// the fade under them (§2.2).
  static const toggleWidth = 168.0;
  static const subtitleTop = 62.0;
  static const subtitleSide = 64.0;
  static const fade = 132.0;

  /// Content: its first line rests here below the status bar, and its side
  /// inset; the steps side is a little wider.
  static const contentTop = 112.0;
  static const side = 20.0;
  static const stepsSide = 16.0;

  /// Between blocks of a turn, and between turns.
  static const gap = 12.0;
  static const turnGap = 16.0;

  /// The input: its bottom above the gesture bar, least height, inner
  /// padding, buttons, and lines before it scrolls.
  static const inputBottom = 24.0;
  static const input = 56.0;
  static const inputPadding = 8.0;
  static const inputButton = 40.0;
  static const inputLines = 5;

  /// The model button's gauge in the short capsule; open, it gives way to the
  /// words (§5.4).
  static const inputGauge = 30.0;

  /// Folded (ADR-0056): the short capsule's inset from the screen's edges
  /// and its words' top. Open: least height, corner, the words' top and side
  /// insets, the gap between them and the buttons' row, and the motion
  /// between the two.
  static const inputFolded = 44.0;
  static const inputFoldedTop = 17.0;
  static const inputOpen = 96.0;
  static const inputOpenRadius = 26.0;
  static const inputOpenTop = 15.0;
  static const inputTextSide = 18.0;
  static const inputRowGap = 11.0;
  static const inputMotion = Duration(milliseconds: 280);
  static const inputCurve = Cubic(.2, .8, .2, 1);

  /// The "这一轮之后" chip in the model's place while Codex works (ADR-0098).
  static const afterTurn = 32.0;

  /// The row above the input: capsules' height and the gap under them.
  static const capsule = 38.0;
  static const capsuleGap = 10.0;

  /// Clear space between the last line and the floating things under it.
  static const restBelow = 16.0;

  /// The panel's inset from the screen's edges (§6.1).
  static const panelInset = 8.0;

  /// A user's bubble: widest share of the column, corner, padding.
  static const bubbleShare = .8;
  static const bubbleRadius = 22.0;

  /// The process line and its icons.
  static const processLine = 32.0;

  /// New words of a turn under way fade in over the ones they replace.
  static const saidFade = Duration(milliseconds: 180);

  /// Motion in the lists (§12): a line that comes at the end grows in, a
  /// step's output unfolds and folds, a mark turns into another.
  static const arrive = Duration(milliseconds: 220);
  static const unfold = Duration(milliseconds: 240);
  static const fold = Duration(milliseconds: 200);
  static const markFade = Duration(milliseconds: 150);

  /// At most this many lines that come at once grow in; more, as when the
  /// phone catches up, are there at once.
  static const arriveMost = 12;

  /// The row above the oldest line while there is more (§5.2): its height,
  /// which is also its tap's, and how its words fade.
  static const olderRow = 44.0;
  static const olderFade = Duration(milliseconds: 200);

  /// Solid cards in the conversation: corners of a full and a compact card,
  /// their icon boxes.
  static const cardRadius = 18.0;
  static const compactRadius = 16.0;
  static const iconBox = 32.0;
  static const compactIconBox = 28.0;

  /// Code blocks and tables: corner, head, the fade that says there is more.
  static const blockRadius = 16.0;
  static const codeHead = 38.0;
  static const moreFade = 44.0;

  /// Thumbnails of what the agent read (§5.2).
  static const shotWidth = 124.0;
  static const shotHeight = 76.0;
  static const shotRadius = 14.0;
  static const shotsShown = 6;

  /// How long a thumbnail stays where it is before it asks for its picture.
  static const shotSettle = Duration(milliseconds: 300);

  /// Between one thumbnail asking for its picture and the next.
  static const shotSpacing = Duration(milliseconds: 120);

  /// Files a change summary lists before "show more".
  static const changeFiles = 5;

  /// The steps side's columns: time, mark, and where the line runs.
  static const stepTime = 38.0;
  static const stepMark = 14.0;
  static const stepGap = 6.0;
}

/// A duration as a timer: 0:12, 4:12, 1:02:03 (monospace figures).
String clock(Duration d) {
  final s = d.inSeconds < 0 ? 0 : d.inSeconds;
  final h = s ~/ 3600, m = (s % 3600) ~/ 60, sec = s % 60;
  String two(int n) => n.toString().padLeft(2, '0');
  return h > 0 ? '$h:${two(m)}:${two(sec)}' : '$m:${two(sec)}';
}

/// A tool call's verb (§5.3). A tool of no known kind goes by its [tool]
/// name, as on the desktop (DESIGN §9.20).
String toolVerb(L10n l, ToolKind k, [String? tool]) => switch (k) {
  ToolKind.read => l.chatVerbRead,
  ToolKind.search => l.chatVerbSearch,
  ToolKind.edit => l.chatVerbEdit,
  ToolKind.write => l.chatVerbWrite,
  ToolKind.run => l.chatVerbRun,
  ToolKind.web => l.chatVerbWeb,
  ToolKind.agent => l.chatVerbAgent,
  ToolKind.workflow => l.chatVerbWorkflow,
  ToolKind.todo => l.chatVerbTodo,
  ToolKind.image => l.chatVerbImage,
  ToolKind.skill => l.chatVerbSkill,
  ToolKind.other => toolName(tool),
};

/// A tool's name as a line says it: an MCP tool's (mcp__server__tool)
/// without its server's.
String toolName(String? tool) {
  if (tool == null) return '';
  var name = tool;
  if (name.startsWith('mcp__')) {
    final rest = name.substring(5);
    final i = rest.indexOf('__');
    name = i > 0 ? rest.substring(i + 2) : rest;
  }
  return TextSafe.line(name, 0);
}

/// What a tool call worked on: its summary, a file's path written from the
/// session's directory.
String toolObject(ChatRow use, String? cwd) {
  final s = use.summary ?? (use.text ?? '').split('\n').first;
  final kind = toolKind(use.tool);
  if (kind == ToolKind.read || kind == ToolKind.edit || kind == ToolKind.write) return relPath(s, cwd);
  return s;
}

/// A duration in words: 48 秒, 1 分 34 秒, 1 小时 2 分.
String spoken(L10n l, Duration d) {
  final s = d.inSeconds < 0 ? 0 : d.inSeconds;
  if (s < 60) return l.chatSeconds(s);
  if (s < 3600) return l.chatMinutes(s ~/ 60, (s % 60).toString().padLeft(2, '0'));
  return l.chatHours(s ~/ 3600, ((s % 3600) ~/ 60).toString().padLeft(2, '0'));
}

/// The wall clock of [t] on the phone: 13:58.
String hhmm(DateTime t) {
  final l = t.toLocal();
  return '${l.hour.toString().padLeft(2, '0')}:${l.minute.toString().padLeft(2, '0')}';
}

/// [path] from the session's directory, as DESIGN §9.20 writes paths.
String relPath(String path, String? cwd) {
  if (cwd != null && cwd.isNotEmpty) {
    final base = cwd.endsWith('/') ? cwd : '$cwd/';
    if (path.startsWith(base)) return path.substring(base.length);
  }
  return homePath(path);
}

/// A home directory written as ~.
String homePath(String path) {
  final m = RegExp(r'^/(?:home/[^/]+|root)(?=/|$)').firstMatch(path);
  return m == null ? path : '~${path.substring(m.end)}';
}

/// Tokens in the locale's units: 1.8 万, 18K.
String tokenCount(L10n l, int n) {
  final digits = int.tryParse(l.chatTokensDigits) ?? 3;
  var unit = 1;
  for (var i = 0; i < digits; i++) {
    unit *= 10;
  }
  String short(double v) {
    final s = v >= 100 ? v.round().toString() : v.toStringAsFixed(1);
    return s.endsWith('.0') ? s.substring(0, s.length - 2) : s;
  }

  if (n < unit) return '$n';
  if (n < unit * unit) return l.chatTokensUnit1(short(n / unit));
  return l.chatTokensUnit2(short(n / (unit * unit)));
}

/// One line of text that, when too long, gives up its middle and keeps its
/// end: a path keeps its file name, a command its tail (DESIGN §3.2 item 7).
class MiddleEllipsis extends StatelessWidget {
  const MiddleEllipsis(this.text, {super.key, required this.style});
  final String text;
  final TextStyle style;

  @override
  Widget build(BuildContext context) {
    final scaler = MediaQuery.textScalerOf(context);
    final direction = Directionality.of(context);
    return LayoutBuilder(
      builder: (context, box) {
        final flat = text.replaceAll('\n', ' ');
        double width(String s) {
          final p = TextPainter(
            text: TextSpan(text: s, style: style),
            textDirection: direction,
            textScaler: scaler,
            maxLines: 1,
          )..layout();
          final w = p.width;
          p.dispose();
          return w;
        }

        if (!box.maxWidth.isFinite || width(flat) <= box.maxWidth) {
          return Text(flat, style: style, maxLines: 1, softWrap: false, overflow: TextOverflow.clip);
        }
        final runes = flat.runes.toList();
        String cut(int keep) {
          final tail = (keep * .6).ceil();
          final head = keep - tail;
          return '${String.fromCharCodes(runes.take(head))}…${String.fromCharCodes(runes.skip(runes.length - tail))}';
        }

        var lo = 0, hi = runes.length;
        while (lo < hi) {
          final mid = (lo + hi + 1) ~/ 2;
          if (width(cut(mid)) <= box.maxWidth) {
            lo = mid;
          } else {
            hi = mid - 1;
          }
        }
        return Text(cut(lo), style: style, maxLines: 1, softWrap: false, overflow: TextOverflow.clip);
      },
    );
  }
}

/// What the page's owner decides for the conversation: how a confirmed link
/// opens. Without one, links go nowhere. The two settings of DESIGN-mobile
/// §5 live in AppSettings.
class ChatHooks extends InheritedWidget {
  const ChatHooks({super.key, required super.child, this.onOpenLink});

  /// Called with a link the user confirmed (ADR-0023).
  final ValueChanged<Uri>? onOpenLink;

  static const _none = ChatHooks(child: SizedBox());

  static ChatHooks of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<ChatHooks>() ?? _none;

  @override
  bool updateShouldNotify(ChatHooks old) => old.onOpenLink != onOpenLink;
}

/// A tappable area at least [Floating.target] big around a smaller thing
/// (§1 principle 5).
class Target extends StatelessWidget {
  const Target({super.key, required this.child, this.onTap, this.label, this.width, this.height = Floating.target});
  final Widget child;
  final VoidCallback? onTap;
  final String? label;
  final double? width, height;

  @override
  Widget build(BuildContext context) => Semantics(
    button: true,
    label: label,
    excludeSemantics: label != null,
    child: GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: onTap,
      child: ConstrainedBox(
        constraints: BoxConstraints(minWidth: width ?? Floating.target, minHeight: height ?? Floating.target),
        child: Center(widthFactor: 1, heightFactor: 1, child: child),
      ),
    ),
  );
}

extension ChatTokens on Tokens {
  /// Small print inside cards.
  TextStyle get small => caption.copyWith(fontSize: 12.5, height: 1.35);

  /// Second lines of cards and rows.
  TextStyle get tiny => caption.copyWith(fontSize: 12, height: 1.35);
}
