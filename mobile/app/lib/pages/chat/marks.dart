import 'package:flutter/rendering.dart' show RenderParagraph;
import 'package:markdown/markdown.dart' as md;
import 'package:material_ui/material_ui.dart';

import '../../theme/tokens.dart';
import 'follow_list.dart' show RowAt;

// The words found by a search, marked where they are read (DESIGN-mobile
// §5.7): in the row that holds the current hit, its first match in inverse
// and the others underlined. Only that row's widgets depend on the marks, so
// stepping from one hit to the next builds two rows again, not the lists.

/// Where the current hit is drawn: the paragraph's element and the hit's
/// place in its text, for scrolling it into view. One for each side of the
/// conversation; the paragraph that draws the hit sets it as it is built.
class MarkAnchor {
  BuildContext? context;
  int start = 0, end = 0;

  void clear() {
    context = null;
    start = end = 0;
  }

  /// The paragraph and the hit's box in it, once laid out.
  (RenderParagraph, Rect)? get box {
    final ro = context?.mounted == true ? context!.findRenderObject() : null;
    if (ro is! RenderParagraph || !ro.attached || !ro.hasSize || end <= start) return null;
    final boxes = ro.getBoxesForSelection(TextSelection(baseOffset: start, extentOffset: end));
    if (boxes.isEmpty) return null;
    var rect = boxes.first.toRect();
    for (final b in boxes.skip(1)) {
      rect = rect.expandToInclude(b.toRect());
    }
    return (ro, rect);
  }
}

/// The search above the lists of one side: what is searched for and which
/// row holds the current hit. Null [query]: nothing is marked.
class SearchMarks extends InheritedModel<RowAt> {
  const SearchMarks({
    super.key,
    required this.query,
    required this.current,
    required this.anchor,
    required super.child,
  });
  final String? query;
  final RowAt? current;
  final MarkAnchor anchor;

  @override
  bool updateShouldNotify(SearchMarks old) => old.query != query || old.current != current || old.anchor != anchor;

  @override
  bool updateShouldNotifyDependent(SearchMarks old, Set<RowAt> aspects) =>
      updateShouldNotify(old) && (aspects.contains(old.current) || aspects.contains(current));
}

/// Hands [TextMark] to [child] while one of [rows] holds the current hit.
class RowMark extends StatelessWidget {
  const RowMark({super.key, required this.rows, required this.child});
  final List<RowAt> rows;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    SearchMarks? marks;
    for (final row in rows) {
      final m = InheritedModel.inheritFrom<SearchMarks>(context, aspect: row);
      if (m != null && m.query != null && m.current == row) marks = m;
    }
    if (marks == null) return child;
    return TextMark(query: marks.query!, anchor: marks.anchor, row: marks.current, child: child);
  }
}

/// The words to mark in the text under it. In Markdown, [node] is the piece
/// whose first match is the hit; matches elsewhere are only underlined.
/// [row]: the row that holds the hit, for text that joins several.
class TextMark extends InheritedWidget {
  const TextMark({super.key, required this.query, required this.anchor, this.node, this.row, required super.child});
  final String query;
  final MarkAnchor anchor;
  final Object? node;
  final RowAt? row;

  static TextMark? of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<TextMark>();

  RegExp get pattern => RegExp(RegExp.escape(query), caseSensitive: false, unicode: true);

  /// The first piece of [nodes] the words are in: a run of text, or inline
  /// code. Code blocks are not marked.
  Object? firstIn(List<md.Node> nodes) {
    final find = pattern;
    Object? walk(List<md.Node> nodes) {
      for (final n in nodes) {
        if (n is md.Text) {
          if (find.hasMatch(n.text)) return n;
        } else if (n is md.Element) {
          if (n.tag == 'pre' || n.tag == 'img') continue;
          if (n.tag == 'code') {
            if (find.hasMatch(n.textContent)) return n;
            continue;
          }
          final hit = walk(n.children ?? const []);
          if (hit != null) return hit;
        }
      }
      return null;
    }

    return walk(nodes);
  }

  @override
  bool updateShouldNotify(TextMark old) =>
      old.query != query || old.node != node || old.anchor != anchor || old.row != row;
}

/// The hit: inverse, as a selection the user did not make (§5.7).
TextStyle hitStyle(Tokens t) => TextStyle(color: t.color.onInverse, background: Paint()..color = t.color.inverse);

/// Another match: underlined.
TextStyle matchStyle(Tokens t) =>
    TextStyle(decoration: TextDecoration.underline, decorationColor: t.color.text, decorationThickness: 1.4);

/// [text] cut at the matches of [mark]: the first in inverse when [current],
/// the rest underlined. A current hit's place is noted on the anchor, [at]
/// characters into the paragraph, for [context]'s paragraph.
List<InlineSpan> markSpans(
  Tokens t,
  String text,
  TextMark mark, {
  required bool current,
  BuildContext? context,
  int at = 0,
  TextStyle? style,
}) {
  final spans = <InlineSpan>[];
  var from = 0;
  var first = current;
  for (final m in mark.pattern.allMatches(text)) {
    if (m.end == m.start) continue;
    if (m.start > from) spans.add(TextSpan(text: text.substring(from, m.start), style: style));
    final word = text.substring(m.start, m.end);
    if (first) {
      first = false;
      spans.add(TextSpan(text: word, style: (style ?? const TextStyle()).merge(hitStyle(t))));
      if (context != null) {
        mark.anchor
          ..context = context
          ..start = at + m.start
          ..end = at + m.end;
      }
    } else {
      spans.add(TextSpan(text: word, style: (style ?? const TextStyle()).merge(matchStyle(t))));
    }
    from = m.end;
  }
  if (from < text.length) spans.add(TextSpan(text: text.substring(from), style: style));
  return spans;
}

/// Plain text with the search's words marked when its row holds the hit
/// (under a [RowMark]); otherwise a plain [Text].
class MarkedText extends StatelessWidget {
  const MarkedText(this.text, {super.key, this.style, this.maxLines, this.overflow});
  final String text;
  final TextStyle? style;
  final int? maxLines;
  final TextOverflow? overflow;

  @override
  Widget build(BuildContext context) {
    final mark = TextMark.of(context);
    if (mark == null) return Text(text, style: style, maxLines: maxLines, overflow: overflow);
    final t = Tokens.of(context);
    return Text.rich(
      TextSpan(children: markSpans(t, text, mark, current: true, context: context)),
      style: style,
      maxLines: maxLines,
      overflow: overflow,
    );
  }
}
