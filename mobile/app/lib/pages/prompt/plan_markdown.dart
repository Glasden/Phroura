import 'dart:convert';

import 'package:markdown/markdown.dart' as md;
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../theme/tokens.dart';

/// A plan waiting for approval, in Markdown (DESIGN-mobile §6.2, §13): read
/// only, links are plain text and cannot be followed. Untrusted text.
class PlanMarkdown extends StatelessWidget {
  const PlanMarkdown(this.source, {super.key});
  final String source;

  static const size = 14.5;
  static const lineHeight = 1.55;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final doc = md.Document(extensionSet: md.ExtensionSet.gitHubFlavored, encodeHtml: false);
    // Layout kept, as the desktop's chat reads Markdown: indents are content.
    final nodes = doc.parseLines(const LineSplitter().convert(TextSafe.reading(source)));
    return _Blocks(nodes, _Styles(t));
  }
}

class _Styles {
  _Styles(this.t)
    : body = t.body.copyWith(fontSize: PlanMarkdown.size, height: PlanMarkdown.lineHeight, letterSpacing: 0),
      code = t.monoText(12.5, height: PlanMarkdown.lineHeight).copyWith(letterSpacing: 0);

  final Tokens t;
  final TextStyle body, code;

  TextStyle get h1 => body.copyWith(fontSize: 16.5, fontWeight: FontWeight.w600, height: 1.35);
  TextStyle get h3 => body.copyWith(fontWeight: FontWeight.w600);
}

bool _heading(md.Node n) => n is md.Element && RegExp(r'^h[1-6]$').hasMatch(n.tag);

class _Blocks extends StatelessWidget {
  const _Blocks(this.nodes, this.s);
  final List<md.Node> nodes;
  final _Styles s;

  @override
  Widget build(BuildContext context) {
    final children = <Widget>[];
    md.Node? prev;
    for (final n in nodes) {
      final w = _block(n);
      if (w == null) continue;
      if (prev != null) {
        children.add(SizedBox(height: _heading(n) ? 10 : (_heading(prev) ? 2 : 6)));
      }
      children.add(w);
      prev = n;
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: children);
  }

  Widget? _block(md.Node n) {
    if (n is md.Text) {
      final text = n.text.trim();
      return text.isEmpty ? null : Text(text, style: s.body);
    }
    if (n is! md.Element) return null;
    final c = s.t.color;
    switch (n.tag) {
      case 'h1' || 'h2':
        return Text.rich(_inline(n.children, s.h1));
      case 'h3' || 'h4' || 'h5' || 'h6':
        return Text.rich(_inline(n.children, s.h3));
      case 'ul' || 'ol':
        return _List(n, s);
      case 'pre':
        return DecoratedBox(
          decoration: BoxDecoration(color: c.stateActive, borderRadius: BorderRadius.circular(8)),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
            child: Text(n.textContent.trimRight(), style: s.code.copyWith(color: c.text)),
          ),
        );
      case 'blockquote':
        return DecoratedBox(
          decoration: BoxDecoration(
            border: Border(left: BorderSide(color: c.border, width: 2)),
          ),
          child: Padding(
            padding: const EdgeInsets.only(left: 10),
            child: DefaultTextStyle.merge(
              style: TextStyle(color: c.textSecondary),
              child: _Blocks(n.children ?? const [], s),
            ),
          ),
        );
      case 'hr':
        return Padding(
          padding: const EdgeInsets.symmetric(vertical: 4),
          child: SizedBox(height: 1, child: ColoredBox(color: c.border)),
        );
      case 'table':
        return _table(n);
      default:
        return Text.rich(_inline(n.children, s.body));
    }
  }

  Widget _table(md.Element table) {
    final rows = <md.Element>[];
    void collect(md.Node n) {
      if (n is! md.Element) return;
      if (n.tag == 'tr') {
        rows.add(n);
      } else {
        n.children?.forEach(collect);
      }
    }

    collect(table);
    if (rows.isEmpty) return const SizedBox.shrink();
    final cols = rows.map((r) => r.children?.length ?? 0).reduce((a, b) => a > b ? a : b);
    return Table(
      border: TableBorder.all(color: s.t.color.hairline),
      defaultColumnWidth: const FlexColumnWidth(),
      children: [
        for (final r in rows)
          TableRow(
            children: [
              for (var i = 0; i < cols; i++)
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
                  child: i < (r.children?.length ?? 0)
                      ? Text.rich(
                          _inline(
                            (r.children![i] as md.Element).children,
                            (r.children![i] as md.Element).tag == 'th' ? s.h3 : s.body,
                          ),
                        )
                      : const SizedBox.shrink(),
                ),
            ],
          ),
      ],
    );
  }

  TextSpan _inline(List<md.Node>? nodes, TextStyle style) =>
      TextSpan(style: style, children: [for (final n in nodes ?? const <md.Node>[]) ..._spans(n)]);

  List<InlineSpan> _spans(md.Node n) {
    if (n is md.Text) return [TextSpan(text: n.text)];
    if (n is! md.Element) return const [];
    List<InlineSpan> kids([TextStyle? st]) => [
      TextSpan(style: st, children: [for (final k in n.children ?? const <md.Node>[]) ..._spans(k)]),
    ];
    switch (n.tag) {
      case 'strong':
        return kids(const TextStyle(fontWeight: FontWeight.w600));
      case 'em':
        return kids(const TextStyle(fontStyle: FontStyle.italic));
      case 'del':
        return kids(const TextStyle(decoration: TextDecoration.lineThrough));
      case 'code':
        return [
          TextSpan(
            text: n.textContent,
            style: s.code.copyWith(backgroundColor: s.t.color.stateActive),
          ),
        ];
      case 'br':
        return const [TextSpan(text: '\n')];
      case 'img':
        return [TextSpan(text: n.attributes['alt'] ?? '')];
      case 'input':
        return [TextSpan(text: n.attributes.containsKey('checked') ? '☑ ' : '☐ ')];
      // Links show their words only: they cannot be followed here (§6.2).
      default:
        return kids();
    }
  }
}

class _List extends StatelessWidget {
  const _List(this.list, this.s);
  final md.Element list;
  final _Styles s;

  @override
  Widget build(BuildContext context) {
    final ordered = list.tag == 'ol';
    final start = int.tryParse(list.attributes['start'] ?? '') ?? 1;
    final items = [
      for (final n in list.children ?? const <md.Node>[])
        if (n is md.Element && n.tag == 'li') n,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < items.length; i++) ...[
          if (i > 0) const SizedBox(height: 3),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(width: 20, child: Text(ordered ? '${start + i}.' : '•', style: s.body)),
              Expanded(child: _item(items[i])),
            ],
          ),
        ],
      ],
    );
  }

  /// A tight item holds its words directly; a loose one, paragraphs.
  Widget _item(md.Element li) {
    final blocks = <md.Node>[];
    final inline = <md.Node>[];
    void flush() {
      if (inline.isEmpty) return;
      blocks.add(md.Element('p', List.of(inline)));
      inline.clear();
    }

    for (final n in li.children ?? const <md.Node>[]) {
      final block =
          n is md.Element &&
          const {
            'p',
            'ul',
            'ol',
            'pre',
            'blockquote',
            'h1',
            'h2',
            'h3',
            'h4',
            'h5',
            'h6',
            'hr',
            'table',
          }.contains(n.tag);
      if (block) {
        flush();
        blocks.add(n);
      } else {
        inline.add(n);
      }
    }
    flush();
    return _Blocks(blocks, s);
  }
}
