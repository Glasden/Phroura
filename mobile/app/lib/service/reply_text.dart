import 'package:markdown/markdown.dart' as md;
import 'package:phroura_core/phroura_core.dart';

final _link = RegExp(r'\[([^\]]*)\]\([^)]*\)');
final _marker = RegExp(r'^(?:>\s*)*(?:(?:[-*+]|\d+[.)])\s+)?');
final _skipped = RegExp(r'^(?:#{1,6}\s|\||[-*_]{3,}$)');

/// Plain text for a session row; unlike notifications, headings count.
String replyLine(String markdown) {
  final out = StringBuffer();
  void plain(md.Node node) {
    if (node is md.Text) {
      out.write(node.text);
    } else if (node is md.Element) {
      for (final child in node.children ?? <md.Node>[]) {
        plain(child);
      }
      if (const {
        'p',
        'li',
        'pre',
        'blockquote',
        'br',
        'tr',
        'th',
        'td',
        'h1',
        'h2',
        'h3',
        'h4',
        'h5',
        'h6',
      }.contains(node.tag)) {
        out.write(' ');
      }
    }
  }

  for (final node in md.Document(extensionSet: md.ExtensionSet.gitHubFlavored).parseLines(markdown.split('\n'))) {
    plain(node);
  }
  return TextSafe.line(out.toString(), 0);
}

const _stops = '。！？';
const _ascii = '.!?';
const _closers = '"\'”’）)」』】';
const _wide = '。！？”’）」』】';

/// Port of internal/app/notifications.go's replyOpening (including its
/// 200-rune hook truncation rule): at most three sentences and 120 runes.
String? replyOpening(String markdown) {
  final sentences = <String>[];
  var fence = false;
  for (var line in TextSafe.block(markdown, 0).split('\n')) {
    line = line.trim();
    if (line.startsWith('```') || line.startsWith('~~~')) {
      fence = !fence;
      continue;
    }
    if (fence || line.isEmpty || _skipped.hasMatch(line)) continue;
    line = line.replaceFirst(_marker, '').replaceAllMapped(_link, (m) => m[1]!);
    line = line.replaceAll('**', '').replaceAll('`', '');
    final chars = line.runes.map(String.fromCharCode).toList();
    var start = 0;
    for (var i = 0; i < chars.length; i++) {
      bool next(String set) => i + 1 < chars.length && set.contains(chars[i + 1]);
      var end = _stops.contains(chars[i]);
      if (_ascii.contains(chars[i])) {
        end = i + 1 == chars.length || chars[i + 1].trim().isEmpty || next(_closers);
      }
      if (!end) continue;
      while (next('$_closers$_stops$_ascii')) {
        i++;
      }
      sentences.add(chars.sublist(start, i + 1).join().trim());
      start = i + 1;
    }
    final rest = chars.sublist(start).join().trim();
    if (rest.isNotEmpty) sentences.add(rest);
  }
  if (sentences.length > 1 && markdown.runes.length >= 200) sentences.removeLast();
  var opening = '';
  for (var i = 0; i < sentences.length; i++) {
    var s = sentences[i];
    if (i > 0 && !_wide.contains(String.fromCharCode(sentences[i - 1].runes.last))) s = ' $s';
    if (i == 3 || (i > 0 && (opening + s).runes.length > 120)) break;
    opening += s;
  }
  final result = TextSafe.line(opening, 120);
  return result.isEmpty ? null : result;
}
