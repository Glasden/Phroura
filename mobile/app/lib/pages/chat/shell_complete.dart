import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatFileCandidate, ShellHistoryItem, TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'shell_panel.dart' show ShellSize;
import 'shell_text.dart';

// The quick shell's completion list (ADR-0134 §5, DESIGN-mobile §18.4): over
// the input in command mode, what completes the word at the caret. A tap
// puts it in the input; nothing runs.

/// What the list offers, made fit to show: entries whose text a reader
/// would not see as it is (controls, invisible characters, escapes) are
/// left out, so nothing goes into the input that the user can't read.
class ShellOffer {
  ShellOffer({
    List<ShellHistoryItem> history = const [],
    List<String> commands = const [],
    List<ChatFileCandidate> files = const [],
    this.typed = '',
    this.envServe = false,
  }) : commands = [
         for (final c in commands)
           if (c.isNotEmpty && TextSafe.line(c, 0) == c && !c.contains(' ')) c,
       ].take(commandsMost).toList(),
       files = [
         for (final f in files)
           if (f.path.isNotEmpty && TextSafe.line(f.path, 0) == f.path) f,
       ].take(filesMost).toList() {
    // Fewer of them while names on PATH come too: the names show without
    // scrolling.
    this.history = [
      for (final h in history)
        if (h.command.trim().isNotEmpty && TextSafe.reading(h.command) == h.command) h,
    ].take(this.commands.isEmpty ? historyMost : historyWithNames).toList();
  }

  static const historyMost = 5, historyWithNames = 3, commandsMost = 8, filesMost = 12;

  late final List<ShellHistoryItem> history;
  final List<String> commands;
  final List<ChatFileCandidate> files;

  /// The first word as typed: the part of each name it matched.
  final String typed;

  /// PATH came from serve's own environment, not the login shell's.
  final bool envServe;

  bool get isEmpty => history.isEmpty && commands.isEmpty && files.isEmpty;
}

/// The list: a glass pane of groups, "用过的命令", "PATH 里的命令", "文件",
/// each row 44 tall with the matched characters in Text and bold, the rest
/// in TextSecondary; it scrolls past five rows and a half.
class ShellCompletions extends StatelessWidget {
  const ShellCompletions({super.key, required this.offer, required this.onPick});
  final ShellOffer offer;
  final ValueChanged<ShellPick> onPick;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scaler = MediaQuery.textScalerOf(context);
    final o = offer;
    final rows = <Widget>[
      if (o.history.isNotEmpty) ...[
        _head(t, l.chatShellPopHistory),
        for (final h in o.history)
          _row(
            t,
            icon: PhIcon.history,
            text: h.command,
            marks: h.matchUtf16,
            onTap: () => onPick(PickHistory(h.command)),
          ),
      ],
      if (o.commands.isNotEmpty) ...[
        _head(t, l.chatShellPopCommands, note: o.envServe ? l.chatShellPopEnvServe : null),
        for (final c in o.commands)
          _row(
            t,
            icon: PhIcon.squareTerminal,
            text: c,
            marks: o.typed.isNotEmpty && c.startsWith(o.typed) ? [(start: 0, end: o.typed.length)] : const [],
            onTap: () => onPick(PickCommand(c)),
          ),
      ],
      if (o.files.isNotEmpty) ...[
        _head(t, l.chatShellPopFiles),
        for (final f in o.files)
          _row(
            t,
            icon: f.dir ? PhIcon.folder : PhIcon.file,
            text: f.path,
            marks: f.matchUtf16,
            onTap: () => onPick(PickFile(f.path, dir: f.dir)),
          ),
      ],
    ];
    return Semantics(
      container: true,
      label: l.chatShellPop,
      explicitChildNodes: true,
      // Strong, like the model list's: rows of text over the conversation.
      child: Glass(
        radius: ShellSize.popRadius,
        strong: true,
        child: ConstrainedBox(
          constraints: BoxConstraints(maxHeight: scaler.scale(ShellSize.popRow) * ShellSize.popMost + 12),
          child: ListView(shrinkWrap: true, padding: const EdgeInsets.symmetric(vertical: 6), children: rows),
        ),
      ),
    );
  }

  Widget _head(Tokens t, String words, {String? note}) => Padding(
    padding: const EdgeInsets.fromLTRB(16, 8, 16, 4),
    child: Text.rich(
      TextSpan(
        children: [
          TextSpan(text: words),
          if (note != null)
            TextSpan(
              text: ' · $note',
              style: const TextStyle(fontWeight: FontWeight.w400),
            ),
        ],
      ),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: t.caption.copyWith(fontWeight: FontWeight.w500, color: t.color.textSecondary),
    ),
  );

  Widget _row(
    Tokens t, {
    required PhIcon icon,
    required String text,
    required List<({int start, int end})> marks,
    required VoidCallback onTap,
  }) {
    // One line: a command of several shows them run together.
    final shown = TextSafe.line(text, 200);
    final base = t.monoText(13.5, height: 1.3).copyWith(color: t.color.textSecondary);
    final hit = base.copyWith(color: t.color.text, fontWeight: FontWeight.w600);
    return Semantics(
      button: true,
      label: shown,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: ShellSize.popRow),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16),
            child: Row(
              children: [
                PhIconView(icon, size: 16, color: t.color.textSecondary),
                const SizedBox(width: 10),
                Expanded(
                  child: Text.rich(
                    // The marks are of the text as it came: kept only while
                    // what shows is that text.
                    marked(shown, shown == text ? marks : const [], base, hit),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// [text] in [base], its [marks] (UTF-16 ranges, in order) in [hit].
TextSpan marked(String text, List<({int start, int end})> marks, TextStyle base, TextStyle hit) {
  if (marks.isEmpty) return TextSpan(text: text, style: base);
  final spans = <TextSpan>[];
  var at = 0;
  for (final m in marks) {
    final start = m.start.clamp(at, text.length), end = m.end.clamp(start, text.length);
    if (start > at) spans.add(TextSpan(text: text.substring(at, start)));
    if (end > start) spans.add(TextSpan(text: text.substring(start, end), style: hit));
    at = end;
  }
  if (at < text.length) spans.add(TextSpan(text: text.substring(at)));
  return TextSpan(style: base, children: spans);
}
