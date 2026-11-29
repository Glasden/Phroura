import 'dart:math' as math;

import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../state/shell.dart';

// What the quick shell's page parts work out of text (ADR-0134,
// DESIGN-mobile §18): the word at the input's caret as a shell splits it, a
// path quoted for the shell, what choosing a completion puts in the input,
// and a run's output as the panel's rows, made safe a piece at a time.
//
// Offsets are the input's: UTF-16 code units, as TextSelection counts them.
// A shell's breaks and quotes are all ASCII, so no word starts or ends inside
// a surrogate pair.

/// A word of the input's text in command mode, as a shell splits it: [start]
/// to [end] of the text, its place among the words, and its [value] with its
/// quotes and escapes taken out.
class ShellWord {
  const ShellWord({required this.start, required this.end, required this.index, this.value = ''});
  final int start, end, index;
  final String value;

  @override
  String toString() => 'ShellWord($start, $end, #$index, $value)';
}

/// What ends a word outside quotes, as a space does: a pipe, a list, a
/// redirection.
const _operators = '|&;<>()';

bool _breaks(String c) => c.trim().isEmpty || _operators.contains(c);

/// The word at [caret] in [text]: the one the caret is in or at the end of,
/// else an empty one where the caret is.
ShellWord shellWordAt(String text, int caret) {
  caret = caret.clamp(0, text.length);
  var index = 0;
  for (var i = 0; i < text.length;) {
    if (_breaks(text[i])) {
      if (i >= caret) break;
      i++;
      continue;
    }
    if (i > caret) break;
    final start = i;
    final value = StringBuffer();
    String? quote;
    for (; i < text.length; i++) {
      final ch = text[i];
      if (quote == "'") {
        if (ch == "'") {
          quote = null;
        } else {
          value.write(ch);
        }
      } else if (quote == '"') {
        if (ch == '"') {
          quote = null;
        } else if (ch == r'\' && i + 1 < text.length) {
          value.write(text[++i]);
        } else {
          value.write(ch);
        }
      } else if (ch == "'" || ch == '"') {
        quote = ch;
      } else if (ch == r'\' && i + 1 < text.length) {
        value.write(text[++i]);
      } else if (_breaks(ch)) {
        break;
      } else {
        value.write(ch);
      }
    }
    if (caret >= start && caret <= i) return ShellWord(start: start, end: i, index: index, value: value.toString());
    index++;
  }
  return ShellWord(start: caret, end: caret, index: index);
}

/// [path] as a shell reads it back as it is: bare while nothing in it means
/// anything to the shell, else in single quotes, a single quote in it ending
/// them, put with a backslash and opening them again. One that begins with a
/// dash goes after ./, not to be read as an option.
String shellQuote(String path) {
  if (path.startsWith('-')) path = './$path';
  const special = '\'"\x60\$&;|<>()*?[]{}!#~\\=%^';
  final plain =
      path.isNotEmpty &&
      !path.runes.any((r) {
        final c = String.fromCharCode(r);
        return c.trim().isEmpty || r < 0x20 || (r >= 0x7f && r < 0xa0) || special.contains(c);
      });
  if (plain) return path;
  return "'${path.replaceAll("'", r"'\''")}'";
}

/// What the user chose in the completion list.
sealed class ShellPick {
  const ShellPick();
}

/// A command run before: it takes the input's place whole.
class PickHistory extends ShellPick {
  const PickHistory(this.command);
  final String command;
}

/// A name on PATH: it takes the first word's place.
class PickCommand extends ShellPick {
  const PickCommand(this.name);
  final String name;
}

/// A file or directory under the agent's directory: it takes the word's
/// place.
class PickFile extends ShellPick {
  const PickFile(this.path, {this.dir = false});
  final String path;
  final bool dir;
}

/// The input after a choice: its [text], where its [caret] goes, and whether
/// the list stays shut on it ([shut]: a command taken whole).
typedef ShellInsert = ({String text, int caret, bool shut});

/// What choosing [pick] does to [text], [word] the word at the caret: a
/// command run before takes the input whole; a name on PATH the first word,
/// a space after it; a file the word, quoted as the shell needs it, a space
/// after it; a directory the word with no space, the list going on into it.
ShellInsert shellInsert(String text, ShellWord word, ShellPick pick) {
  final start = word.start.clamp(0, text.length), end = word.end.clamp(start, text.length);
  final before = text.substring(0, start), after = text.substring(end);
  ShellInsert put(String s, {required bool space}) {
    var caret = start + s.length;
    if (space) {
      if (after.isEmpty || after[0].trim().isNotEmpty) s += ' ';
      caret++;
    }
    return (text: before + s + after, caret: caret, shut: false);
  }

  return switch (pick) {
    PickHistory(:final command) => (text: command, caret: command.length, shut: true),
    PickCommand(:final name) => put(name, space: true),
    PickFile(:final path, dir: true) => put(shellQuote(path.endsWith('/') ? path : '$path/'), space: false),
    PickFile(:final path) => put(shellQuote(path), space: true),
  };
}

/// Whether the list offers files for [word]: a word past the first,
/// something typed of it, not an option, short enough to ask for
/// (protocol §6.40: 256 bytes), no control characters.
bool shellFilesFor(ShellWord word) {
  final v = word.value;
  return word.index > 0 &&
      v.isNotEmpty &&
      !v.startsWith('-') &&
      v.length <= 256 &&
      !v.runes.any((r) => r < 0x20 || (r >= 0x7f && r < 0xa0));
}

/// A run's output as the panel lays it out, made safe (TextSafe.reading) a
/// piece at a time: rows of its head, those of the head's last line still
/// coming, whether something was omitted, and rows of its tail. Tabs are
/// spaces to the next stop of eight; a long line goes on in the rows after
/// it, each at most [rowMost] code units.
///
/// The head only grows (each event appends to it), so what came before its
/// last line is made safe once: a run's 256 KiB never go through the cleaner
/// again with each event, on the thread that draws.
class ShellLines {
  static const rowMost = 1000;
  static const tabStop = 8;

  int? _key;
  int _rawHead = 0;
  String _pending = '';
  String _tailRaw = '';

  /// Rows of the head's complete lines.
  final head = <String>[];

  /// Rows of its last line, the one still coming (no newline yet).
  List<String> open = const [];

  /// Rows of the tail past what was omitted.
  List<String> tail = const [];

  /// Bytes between the head and the tail.
  int omitted = 0;

  /// The widest row in columns, a wide character two (see [columns]): how
  /// far the rows scroll sideways.
  int widest = 0;

  /// Whether a line says what was omitted, between the head and the tail.
  bool get gap => omitted > 0 || tail.isNotEmpty;

  /// How many rows: the head's, the gap's, the tail's.
  int get length => head.length + open.length + (gap ? 1 : 0) + tail.length;

  /// Brings the rows up to [run]: another run starts them again.
  void update(ShellRun run) {
    if (_key != run.key || run.head.length < _rawHead) {
      _key = run.key;
      _rawHead = 0;
      _pending = '';
      _tailRaw = '';
      head.clear();
      open = const [];
      tail = const [];
      widest = 0;
    }
    if (run.head.length > _rawHead) {
      final raw = _pending + run.head.substring(_rawHead);
      _rawHead = run.head.length;
      final nl = raw.lastIndexOf('\n');
      if (nl >= 0) {
        final done = TextSafe.reading(raw.substring(0, nl));
        for (final line in done.split('\n')) {
          head.addAll(_widen(rowsOf(line)));
        }
        _pending = raw.substring(nl + 1);
      } else {
        _pending = raw;
      }
      open = _pending.isEmpty ? const [] : _widen(rowsOf(TextSafe.reading(_pending)));
    }
    if (run.tail != _tailRaw) {
      _tailRaw = run.tail;
      final clean = TextSafe.reading(run.tail);
      final trimmed = clean.endsWith('\n') ? clean.substring(0, clean.length - 1) : clean;
      tail = trimmed.isEmpty ? const [] : _widen([for (final l in trimmed.split('\n')) ...rowsOf(l)]);
    }
    omitted = run.omitted;
  }

  List<String> _widen(List<String> rows) {
    for (final r in rows) {
      // Never more columns than twice its code units.
      if (r.length * 2 > widest) widest = math.max(widest, columns(r));
    }
    return rows;
  }

  /// How many columns [row] takes in a terminal: two for a wide character
  /// (CJK, fullwidth forms, most emoji), one for the rest.
  static int columns(String row) {
    var n = 0;
    for (final r in row.runes) {
      n +=
          (r >= 0x1100 && r <= 0x115f) ||
              (r >= 0x2e80 && r <= 0xa4cf) ||
              (r >= 0xac00 && r <= 0xd7a3) ||
              (r >= 0xf900 && r <= 0xfaff) ||
              (r >= 0xfe30 && r <= 0xfe4f) ||
              (r >= 0xff00 && r <= 0xff60) ||
              (r >= 0xffe0 && r <= 0xffe6) ||
              (r >= 0x1f300 && r <= 0x1faff) ||
              (r >= 0x20000 && r <= 0x3fffd)
          ? 2
          : 1;
    }
    return n;
  }

  /// Row [i] of [length]: a string, or null for the gap's.
  String? row(int i) {
    if (i < head.length) return head[i];
    i -= head.length;
    if (i < open.length) return open[i];
    i -= open.length;
    if (gap) {
      if (i == 0) return null;
      i--;
    }
    return tail[i];
  }

  /// [line] as rows: its tabs spaces, cut at [rowMost], never inside a pair.
  static List<String> rowsOf(String line) {
    final s = expandTabs(line);
    if (s.length <= rowMost) return [s];
    final rows = <String>[];
    var at = 0;
    while (s.length - at > rowMost) {
      var cut = at + rowMost;
      final unit = s.codeUnitAt(cut - 1);
      if (unit >= 0xd800 && unit <= 0xdbff) cut--;
      rows.add(s.substring(at, cut));
      at = cut;
    }
    rows.add(s.substring(at));
    return rows;
  }

  /// [s]'s tabs as the spaces to the next stop, which text lays out as
  /// nothing: "ok\tatlas" lines up as a terminal shows it.
  static String expandTabs(String s) {
    if (!s.contains('\t')) return s;
    final b = StringBuffer();
    var col = 0;
    for (final r in s.runes) {
      if (r == 9) {
        final n = tabStop - col % tabStop;
        b.write(' ' * n);
        col += n;
      } else {
        b.writeCharCode(r);
        col++;
      }
    }
    return b.toString();
  }
}

/// What copying [run] puts on the clipboard: its output made safe, the bytes
/// omitted said between the head and the tail, as serve writes the file it
/// forwards; with the command, a line of it first, as a shell's prompt shows
/// it.
String shellCopyText(ShellRun run, {bool command = false}) {
  var out = TextSafe.reading(run.head);
  if (run.omitted > 0 || run.tail.isNotEmpty) {
    if (out.isNotEmpty && !out.endsWith('\n')) out += '\n';
    out += '[… ${run.omitted} bytes omitted …]\n${TextSafe.reading(run.tail)}';
  }
  return command ? '\$ ${run.command}\n$out' : out;
}
