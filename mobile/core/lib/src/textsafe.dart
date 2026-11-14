import 'dart:convert';
import 'textsafe_unicode.dart';

/// Display-only cleaning of untrusted text, matching internal/textsafe.
/// Never pass secrets, passwords, private keys, or channel A tokens here.
/// These functions do not validate protocol parameters or security decisions.
abstract final class TextSafe {
  static String line(String source, int max) => truncate(_clean(source, false), max);
  static String block(String source, int max) => truncate(_clean(source, true), max);

  /// Counts Unicode scalar values, including the ellipsis in max. A nonpositive
  /// max is unlimited. Uses Go's approximate clusters, not full grapheme breaks.
  static String truncate(String source, int max) {
    final runes = _runes(source);
    if (max <= 0 || runes.length <= max) return String.fromCharCodes(runes);
    return '${_trimRight(runes.sublist(0, _prefixEnd(runes, max - 1)))}…';
  }

  /// Cleans a server path and preserves its filename/extension when possible.
  /// Splitting uses POSIX '/', independently of the phone's platform.
  static String middlePath(String source, int limit) {
    final path = line(source, 0);
    final runes = _runes(path);
    if (limit <= 0 || runes.length <= limit) return path;
    final budget = limit - 1;
    var front = _min(4, budget ~/ 4);
    if (budget >= 2) front = _max(1, front);
    final name = path.substring(path.lastIndexOf('/') + 1);
    final nameLength = _runes(name).length;
    final dot = name.lastIndexOf('.');
    final extensionLength = dot < 0 ? 0 : _runes(name.substring(dot)).length;
    if (nameLength <= budget) {
      front = _min(front, budget - nameLength);
    } else if (extensionLength <= 10) {
      front = _min(front, _max(0, budget - extensionLength));
    }
    var prefix = _trimRight(runes.sublist(0, _prefixEnd(runes, front)));
    final tailBudget = budget - _runes(prefix).length;
    var start = 0;
    while (runes.length - start > tailBudget) {
      start = _clusterEnd(runes, start);
    }
    if (start == runes.length && prefix.isNotEmpty) {
      start = 0;
      while (runes.length - start > budget) {
        start = _clusterEnd(runes, start);
      }
      if (start < runes.length) prefix = '';
    }
    return '$prefix…${String.fromCharCodes(runes.sublist(start))}';
  }

  /// Preserves layout and shows invisible code points as U+XXXX placeholders.
  /// Removes one leading BOM and converts CRLF to LF.
  static TextSafeCode code(String source) => _code(source.startsWith('\ufeff') ? source.substring(1) : source);

  /// Like code, but shows a leading BOM too, for text to be pasted verbatim.
  static TextSafeCode pasted(String source) => _code(source);

  /// Preserves layout, removes invisible characters and whole CSI/OSC escapes.
  static String reading(String source) {
    // Work in UTF-8 bytes to match Go's escape parser, including broken CSI.
    final bytes = utf8.encode(String.fromCharCodes(_runes(source)));
    final kept = <int>[];
    for (var i = 0; i < bytes.length;) {
      if (bytes[i] != 0x1b) {
        kept.add(bytes[i++]);
        continue;
      }
      if (i + 1 >= bytes.length) break;
      final kind = bytes[i + 1];
      if (kind == 0x5b) {
        var end = i + 2;
        while (end < bytes.length) {
          final c = bytes[end];
          if (c >= 0x40 && c <= 0x7e) {
            end++;
            break;
          }
          if (c < 0x20 || c > 0x3f) break;
          end++;
        }
        i = end;
      } else if (kind == 0x5d) {
        var end = i + 2;
        while (end < bytes.length) {
          if (bytes[end] == 7) {
            end++;
            break;
          }
          if (bytes[end] == 0x1b && end + 1 < bytes.length && bytes[end + 1] == 0x5c) {
            end += 2;
            break;
          }
          end++;
        }
        i = end;
      } else {
        i++;
      }
    }
    final runes = _runes(utf8.decode(kept, allowMalformed: true));
    return String.fromCharCodes([
      for (var i = 0; i < runes.length; i++)
        if (!_invisible(runes[i]) || runes[i] == 10 || runes[i] == 9) runes[i],
    ]);
  }
}

class TextSafeCode {
  const TextSafeCode(this.text, this.hidden);
  final String text;
  final List<TextSafeHidden> hidden;
}

/// Placeholder positions are UTF-8 byte offsets, exactly as in Go (not UTF-16
/// indices). rune is the Unicode scalar value replaced by the placeholder.
class TextSafeHidden {
  const TextSafeHidden(this.start, this.end, this.rune);
  final int start, end, rune;
}

List<int> _runes(String s) => [for (final r in s.runes) r >= 0xd800 && r <= 0xdfff ? 0xfffd : r];
int _min(int a, int b) => a < b ? a : b;
int _max(int a, int b) => a > b ? a : b;
bool _space(int r) =>
    r >= 9 && r <= 13 ||
    r == 0x20 ||
    r == 0x85 ||
    r == 0xa0 ||
    r == 0x1680 ||
    r >= 0x2000 && r <= 0x200a ||
    r == 0x2028 ||
    r == 0x2029 ||
    r == 0x202f ||
    r == 0x205f ||
    r == 0x3000;
bool _control(int r) => r <= 0x1f || r >= 0x7f && r <= 0x9f;
bool _bidi(int r) =>
    r == 0x61c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069;
bool _invisible(int r) {
  if (r == 9 || r == 10) return false;
  return _control(r) ||
      _bidi(r) ||
      r == 0x200b ||
      r >= 0x2060 && r <= 0x2064 ||
      r == 0xfeff ||
      r == 0x180e ||
      r == 0xad ||
      r == 0x115f ||
      r == 0x1160 ||
      r == 0x3164 ||
      r == 0xffa0 ||
      r >= 0xe0000 && r <= 0xe007f ||
      r == 0x2028 ||
      r == 0x2029;
}

String _trimRight(List<int> runes) {
  var end = runes.length;
  while (end > 0 && _space(runes[end - 1])) {
    end--;
  }
  return String.fromCharCodes(runes.sublist(0, end));
}

String _clean(String source, bool block) {
  final out = <int>[];
  for (var r in _runes(source.replaceAll('\r\n', '\n'))) {
    if (const [13, 10, 11, 12, 0x85, 0x2028, 0x2029].contains(r)) {
      r = block ? 10 : 32;
    } else if (r == 9) {
      r = 32;
    } else if (_control(r) || _bidi(r) || r == 0xfeff || r >= 0xe0000 && r <= 0xe007f) {
      continue;
    }
    if (block && r == 10) {
      if (out.isNotEmpty && out.last == 32) out.removeLast();
      if (out.length < 2 || out.last != 10 || out[out.length - 2] != 10) out.add(10);
    } else if (_space(r)) {
      if (out.isNotEmpty && out.last != 32 && out.last != 10) out.add(32);
    } else {
      out.add(r);
    }
  }
  var start = 0;
  while (start < out.length && _space(out[start])) {
    start++;
  }
  return _trimRight(out.sublist(start));
}

int _prefixEnd(List<int> runes, int budget) {
  var end = 0;
  while (end < runes.length) {
    final next = _clusterEnd(runes, end);
    if (next > budget) break;
    end = next;
  }
  return end;
}

bool _regional(int r) => r >= 0x1f1e6 && r <= 0x1f1ff;
bool _mark(int r) {
  var low = 0, high = textSafeMarkRanges.length ~/ 2;
  while (low < high) {
    final mid = (low + high) ~/ 2;
    if (r < textSafeMarkRanges[mid * 2]) {
      high = mid;
    } else if (r > textSafeMarkRanges[mid * 2 + 1]) {
      low = mid + 1;
    } else {
      return true;
    }
  }
  return false;
}

bool _continuation(int r) =>
    _mark(r) ||
    r == 0x200d ||
    r >= 0xfe00 && r <= 0xfe0f ||
    r >= 0xe0100 && r <= 0xe01ef ||
    r >= 0x1f3fb && r <= 0x1f3ff;
int _clusterEnd(List<int> runes, int start) {
  var end = start + 1;
  var riRun = _regional(runes[start]) ? 1 : 0;
  while (end < runes.length) {
    final joined = runes[end - 1] == 0x200d && !_space(runes[end]);
    if (!_continuation(runes[end]) && !joined && !(_regional(runes[end]) && _regional(runes[end - 1]) && riRun.isOdd))
      break;
    riRun = _regional(runes[end]) ? riRun + 1 : 0;
    end++;
  }
  return end;
}

TextSafeCode _code(String source) {
  final runes = _runes(source);
  final out = StringBuffer();
  final hidden = <TextSafeHidden>[];
  var bytes = 0;
  for (var i = 0; i < runes.length; i++) {
    final r = runes[i];
    if (r == 13 && i + 1 < runes.length && runes[i + 1] == 10) continue;
    final text = _invisible(r) ? 'U+${r.toRadixString(16).toUpperCase().padLeft(4, '0')}' : String.fromCharCode(r);
    final start = bytes;
    out.write(text);
    bytes += utf8.encode(text).length;
    if (_invisible(r)) hidden.add(TextSafeHidden(start, bytes, r));
  }
  return TextSafeCode(out.toString(), hidden);
}
