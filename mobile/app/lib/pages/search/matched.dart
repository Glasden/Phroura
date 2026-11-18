import 'package:material_ui/material_ui.dart';

import '../../theme/tokens.dart';

// How a list shows the words a search found (DESIGN-mobile §2.3): in titles,
// previews and the hits' words alike.

/// The words found: Text, 600, underlined. Never the accent.
TextStyle searchMatchStyle(Tokens t) => TextStyle(
  color: t.color.text,
  fontWeight: FontWeight.w600,
  decoration: TextDecoration.underline,
  decorationColor: t.color.text,
);

RegExp _pattern(String query) => RegExp(RegExp.escape(query.trim()), caseSensitive: false, unicode: true);

/// Whether [text] holds [query], case aside, as the lists compare.
bool searchHolds(String? text, String query) =>
    text != null && query.trim().isNotEmpty && _pattern(query).hasMatch(text);

/// [text] with each place it holds [query] in [searchMatchStyle].
List<InlineSpan> searchMatched(String text, String query, Tokens t) {
  if (query.trim().isEmpty) return [TextSpan(text: text)];
  final spans = <InlineSpan>[];
  var from = 0;
  for (final m in _pattern(query).allMatches(text)) {
    if (m.end == m.start) continue;
    if (m.start > from) spans.add(TextSpan(text: text.substring(from, m.start)));
    spans.add(TextSpan(text: text.substring(m.start, m.end), style: searchMatchStyle(t)));
    from = m.end;
  }
  if (from < text.length) spans.add(TextSpan(text: text.substring(from)));
  return spans;
}
