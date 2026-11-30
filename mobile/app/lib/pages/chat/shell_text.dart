import 'dart:math' as math;

import 'package:flutter/foundation.dart' show compute;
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
String shellQuote(String path) => _quoteWord(path.startsWith('-') ? './$path' : path);

// Reserved words of the shells serve can use. Quoting makes the selection a
// command word even when it has the spelling of a keyword.
const _reservedCommands = {
  'always',
  'and',
  'begin',
  'case',
  'coproc',
  'do',
  'done',
  'elif',
  'else',
  'end',
  'esac',
  'fi',
  'for',
  'foreach',
  'function',
  'if',
  'in',
  'nocorrect',
  'not',
  'or',
  'repeat',
  'select',
  'switch',
  'then',
  'time',
  'until',
  'while',
};

String _quoteWord(String word, {bool force = false}) {
  const special = '\'"\x60\$&;|<>()*?[]{}!#~\\=%^';
  final plain =
      !force &&
      word.isNotEmpty &&
      !word.runes.any((r) {
        final c = String.fromCharCode(r);
        return c.trim().isEmpty || r < 0x20 || (r >= 0x7f && r < 0xa0) || special.contains(c);
      });
  if (plain) return word;
  return "'${word.replaceAll("'", r"'\''")}'";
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
    PickCommand(:final name) => put(_quoteWord(name, force: _reservedCommands.contains(name)), space: true),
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
/// piece at a time. The head grows by deltas, each cleaned and laid out once.
/// A long line continues in the rows after it, each at most [rowMost] code
/// units. Only the last display row and the escape parser can be unfinished.
class ShellLines {
  static const rowMost = 1000;
  static const tabStop = 8;

  int? _key;
  int _rawHead = 0;
  int _rawTail = 0;
  String _tailRaw = '';
  var _head = _ShellRows();
  var _tail = _ShellRows();
  _ShellRows? _nextTail;

  /// Completed display rows, including wraps of the line still coming.
  List<String> get head => _head.rows;

  /// Bytes between the head and the tail.
  int omitted = 0;

  /// The widest row in columns, a wide character two (see [columns]): how
  /// far the rows scroll sideways.
  int get widest => math.max(_head.widest, _tail.widest);

  /// Whether a line says what was omitted, between the head and the tail.
  bool get gap => omitted > 0 || _tail.length > 0;

  /// How many rows: the head's, the gap's, the tail's.
  int get length => _head.length + (gap ? 1 : 0) + _tail.length;

  /// Processes up to [budget] raw UTF-16 units, returning whether more is
  /// queued. A new tail is published together once its snapshot is readable.
  bool update(ShellRun run, {int budget = 0x7fffffff}) {
    assert(budget >= 2);
    if (_key != run.key || run.head.length < _rawHead) {
      _key = run.key;
      _rawHead = 0;
      _rawTail = 0;
      _tailRaw = '';
      _head = _ShellRows();
      _tail = _ShellRows();
      _nextTail = null;
    }
    final before = _rawHead;
    _rawHead = _read(_head, run.head, _rawHead, budget);
    if (run.tail != _tailRaw) {
      _tailRaw = run.tail;
      _rawTail = 0;
      _nextTail = _ShellRows();
    }
    if (_nextTail case final next?) {
      _rawTail = _read(next, _tailRaw, _rawTail, budget - (_rawHead - before));
      if (_rawTail == _tailRaw.length) {
        _tail = next;
        if (next.length == 1 && next.row(0).isEmpty) next.rows.clear();
        _nextTail = null;
      }
    }
    omitted = run.omitted;
    return _rawHead < run.head.length || _nextTail != null;
  }

  static int _read(_ShellRows rows, String raw, int from, int budget) {
    var end = math.min(from + budget, raw.length);
    if (end > from && end < raw.length) {
      final unit = raw.codeUnitAt(end - 1);
      if (unit >= 0xd800 && unit <= 0xdbff) end--;
    }
    if (end > from) rows.append(raw.substring(from, end));
    return end;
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
    if (i < _head.length) return _head.row(i);
    i -= _head.length;
    if (gap) {
      if (i == 0) return null;
      i--;
    }
    return _tail.row(i);
  }
}

class _ShellRows {
  final rows = <String>[];
  final _clean = _ShellOutputCleaner();
  final _row = StringBuffer();
  int _lineColumn = 0;
  bool _continued = false;
  String? _open;
  int widest = 0;

  int get length => rows.length + (_open == null ? 0 : 1);
  String row(int i) => i < rows.length ? rows[i] : _open!;

  void append(String raw) {
    final clean = _clean.read(raw);
    for (final r in clean.runes) {
      if (r == 10) {
        if (_row.isNotEmpty || !_continued) _finishRow();
        _continued = false;
        _lineColumn = 0;
      } else if (r == 9) {
        final spaces = ShellLines.tabStop - _lineColumn % ShellLines.tabStop;
        for (var i = 0; i < spaces; i++) {
          _appendRune(32);
        }
        _lineColumn += spaces;
      } else {
        _appendRune(r);
        _lineColumn++;
      }
    }
    _open = _row.isEmpty ? null : _row.toString();
    if (_open case final open?) _measure(open);
  }

  void _appendRune(int r) {
    final units = r > 0xffff ? 2 : 1;
    if (_row.length + units > ShellLines.rowMost) _wrapRow();
    _row.writeCharCode(r);
    if (_row.length == ShellLines.rowMost) _wrapRow();
  }

  void _wrapRow() {
    _finishRow();
    _continued = true;
  }

  void _finishRow() {
    final row = _row.toString();
    rows.add(row);
    _measure(row);
    _row.clear();
  }

  void _measure(String row) {
    // Never more columns than twice its code units.
    if (row.length * 2 > widest) widest = math.max(widest, ShellLines.columns(row));
  }
}

enum _Escape { text, esc, csi, osc, oscEsc }

/// The CSI/OSC boundaries of TextSafe.reading, carried across output deltas.
/// An unfinished escape needs only its parser state, even for a long OSC.
class _ShellOutputCleaner {
  static final _needsReading = RegExp(r'[^\x09\x0a\x20-\x7e]');
  var _state = _Escape.text;

  String read(String raw) {
    if (_state == _Escape.text && !raw.contains('\x1b')) return _reading(raw);
    final text = StringBuffer();
    for (var i = 0; i < raw.length;) {
      final c = raw.codeUnitAt(i);
      switch (_state) {
        case _Escape.text:
          final next = raw.indexOf('\x1b', i);
          if (next < 0) {
            text.write(raw.substring(i));
            i = raw.length;
          } else {
            text.write(raw.substring(i, next));
            _state = _Escape.esc;
            i = next + 1;
          }
        case _Escape.esc:
          _state = switch (c) {
            0x5b => _Escape.csi,
            0x5d => _Escape.osc,
            _ => _Escape.text,
          };
          if (_state != _Escape.text) i++;
        case _Escape.csi:
          if (c >= 0x20 && c <= 0x7e) i++;
          if (c < 0x20 || c >= 0x40) _state = _Escape.text;
        case _Escape.osc || _Escape.oscEsc:
          if (c == 7 || (_state == _Escape.oscEsc && c == 0x5c)) {
            _state = _Escape.text;
          } else {
            _state = c == 0x1b ? _Escape.oscEsc : _Escape.osc;
          }
          i++;
      }
    }
    return _reading(text.toString());
  }

  static String _reading(String text) => _needsReading.hasMatch(text) ? TextSafe.reading(text) : text;
}

/// What copying [run] puts on the clipboard: its output made safe, the bytes
/// omitted said between the head and the tail, as serve writes the file it
/// forwards; with the command, a line of it first, as a shell's prompt shows
/// it.
Future<String> shellCopyText(ShellRun run, {bool command = false}) => compute(_formatCopy, {
  'head': run.head,
  'tail': run.tail,
  'omitted': run.omitted,
  if (command) 'command': run.command,
}, debugLabel: 'shell-copy');

String _formatCopy(Map<String, Object> data) {
  final tail = data['tail'] as String;
  final omitted = data['omitted'] as int;
  final command = data['command'] as String?;
  var out = TextSafe.reading(data['head'] as String);
  if (omitted > 0 || tail.isNotEmpty) {
    if (out.isNotEmpty && !out.endsWith('\n')) out += '\n';
    out += '[… $omitted bytes omitted …]\n${TextSafe.reading(tail)}';
  }
  return command == null ? out : '\$ $command\n$out';
}
