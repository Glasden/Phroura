import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/shell_text.dart';
import 'package:phroura/state/shell.dart';

// What the quick shell's page parts work out of text (ADR-0134 §5, §3;
// DESIGN-mobile §18): the word at the caret, quoting, what a choice puts in
// the input, the output's rows.

ShellRun run({String head = '', String tail = '', int omitted = 0, int key = 1}) => ShellRun(
  key: key,
  command: 'make',
  started: DateTime(2026),
  state: ShellRunState.running,
  head: head,
  tail: tail,
  omitted: omitted,
);

void main() {
  group('shellWordAt', () {
    test('the word the caret is in or at the end of, by its place', () {
      final w = shellWordAt('git status', 3);
      expect((w.start, w.end, w.index, w.value), (0, 3, 0, 'git'));
      final second = shellWordAt('git status', 6);
      expect((second.start, second.end, second.index, second.value), (4, 10, 1, 'status'));
    });

    test('an empty word where the caret stands between words or at the end', () {
      final after = shellWordAt('git ', 4);
      expect((after.start, after.end, after.index, after.value), (4, 4, 1, ''));
      final empty = shellWordAt('', 0);
      expect((empty.index, empty.value), (0, ''));
    });

    test('quotes and escapes are taken out of its value, and keep a space in it', () {
      final w = shellWordAt("cat 'docs/release notes.md'", 20);
      expect((w.start, w.index, w.value), (4, 1, 'docs/release notes.md'));
      final esc = shellWordAt(r'cat a\ b', 8);
      expect(esc.value, 'a b');
      final dq = shellWordAt('cat "x y"', 9);
      expect(dq.value, 'x y');
    });

    test('a pipe, a list or a redirection ends a word as a space does', () {
      final w = shellWordAt('ls|grep sr', 10);
      expect((w.start, w.index, w.value), (8, 2, 'sr'));
      final r = shellWordAt('echo hi>out', 11);
      expect(r.value, 'out');
    });
  });

  group('shellQuote', () {
    test('bare while nothing in it means anything to the shell', () {
      expect(shellQuote('src/app.ts'), 'src/app.ts');
      expect(shellQuote('路径/文件.md'), '路径/文件.md');
    });

    test('single quotes otherwise, a quote in it closed and escaped', () {
      expect(shellQuote('docs/release notes.md'), "'docs/release notes.md'");
      expect(shellQuote("it's"), "'it'\\''s'");
      expect(shellQuote(r'$HOME'), r"'$HOME'");
      expect(shellQuote('a*b'), "'a*b'");
    });

    test('one that begins with a dash goes after ./', () {
      expect(shellQuote('-rf'), './-rf');
      expect(shellQuote('-a b'), "'./-a b'");
    });
  });

  group('shellInsert', () {
    test('a command run before takes the input whole and shuts the list', () {
      final r = shellInsert('gi', shellWordAt('gi', 2), const PickHistory('git status'));
      expect(r, (text: 'git status', caret: 10, shut: true));
    });

    test('a name on PATH takes the first word, a space after it', () {
      final r = shellInsert('gi', shellWordAt('gi', 2), const PickCommand('git'));
      expect(r, (text: 'git ', caret: 4, shut: false));
      // A space already there is not doubled; the caret goes past it.
      final mid = shellInsert('gi status', shellWordAt('gi status', 2), const PickCommand('git'));
      expect(mid, (text: 'git status', caret: 4, shut: false));
    });

    test('PATH names with shell syntax and keywords are inserted as literal words', () {
      for (final (name, expected) in [
        ('tool(2)', "'tool(2)' "),
        ('if', "'if' "),
        ('a\'b', "'a'\\''b' "),
        ('-tool', '-tool '),
      ]) {
        final result = shellInsert('t', shellWordAt('t', 1), PickCommand(name));
        expect(result, (text: expected, caret: expected.length, shut: false));
      }
    });

    test('a file takes the word, quoted, a space after it', () {
      final r = shellInsert('cat do', shellWordAt('cat do', 6), const PickFile('docs/release notes.md'));
      expect(r.text, "cat 'docs/release notes.md' ");
      expect(r.caret, r.text.length);
    });

    test('a directory takes the word with a / and no space; the list goes on', () {
      final r = shellInsert('ls sr', shellWordAt('ls sr', 5), const PickFile('src/', dir: true));
      expect(r, (text: 'ls src/', caret: 7, shut: false));
    });
  });

  test('files are asked for a word past the first, typed, not an option', () {
    expect(shellFilesFor(shellWordAt('cat sr', 6)), isTrue);
    expect(shellFilesFor(shellWordAt('ca', 2)), isFalse, reason: 'the first word');
    expect(shellFilesFor(shellWordAt('cat ', 4)), isFalse, reason: 'nothing typed');
    expect(shellFilesFor(shellWordAt('rm -r', 5)), isFalse, reason: 'an option');
  });

  group('ShellLines', () {
    test('the head grows by lines; its last line comes as it comes', () {
      final lines = ShellLines()..update(run(head: 'one\ntw'));
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['one', 'tw']);
      lines.update(run(head: 'one\ntwo\nthree\n'));
      // A last newline ends a line; no empty row after it.
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['one', 'two', 'three']);
    });

    test('what it shows is made safe: escapes and invisible characters go', () {
      final lines = ShellLines()..update(run(head: '\x1b[31mred\x1b[0m\u202eevil\n'));
      expect(lines.row(0), 'redevil');
    });

    test('tabs line up at stops of eight', () {
      final lines = ShellLines()..update(run(head: 'ok\tatlas/api\t0.4s\n'));
      expect(lines.row(0), 'ok      atlas/api       0.4s');
    });

    test('a long line goes on in the rows after it', () {
      final lines = ShellLines()..update(run(head: '${'x' * 2500}\n'));
      expect(lines.head.take(3).map((r) => r.length), [1000, 1000, 500]);
      expect(lines.widest, 1000);
    });

    test('four output blocks complete rows incrementally without waiting for a newline', () {
      final lines = ShellLines();
      const block = 64 * 1024;
      var raw = '';
      for (var n = 1; n <= 4; n++) {
        final before = lines.head.length;
        raw += 'x' * block;
        lines.update(run(head: raw));
        expect(lines.head.length - before, n * block ~/ ShellLines.rowMost - before);
        expect(lines.length - lines.head.length, 1);
        expect(lines.row(lines.length - 1)!.length, n * block % ShellLines.rowMost);
      }
      final length = lines.length;
      lines.update(run(head: '$raw\n'));
      expect(lines.length, length);
      expect(lines.length, lines.head.length);
      expect(lines.head.join(), raw);
    });

    test('split escape sequences, tabs and surrogate pairs survive output block boundaries safely', () {
      final lines = ShellLines();
      final prefix = 'x' * (ShellLines.rowMost - 1);
      lines.update(run(head: '$prefix\x1b'));
      lines.update(run(head: '$prefix\x1b[31'));
      lines.update(run(head: '$prefix\x1b[31m😀\t\x1b]hidden\n\x1b'));
      lines.update(run(head: '$prefix\x1b[31m😀\t\x1b]hidden\n\x1b\\ok\n'));
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], [prefix, '😀        ok']);
    });

    test('a bounded read accounts for both head and tail and publishes the tail together', () {
      final lines = ShellLines();
      final sample = run(head: 'abc😀\n', tail: 'xy\tz', omitted: 1);
      expect(lines.update(sample, budget: 4), isTrue);
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['abc', null]);
      expect(lines.update(sample, budget: 4), isTrue);
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['abc😀', null]);
      expect(lines.update(sample, budget: 4), isFalse);
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['abc😀', null, 'xy      z']);
    });

    test('wide characters take two columns', () {
      expect(ShellLines.columns('中文ab'), 6);
    });

    test('between the head and the tail, a row says what was left out', () {
      final lines = ShellLines()..update(run(head: 'a\n', tail: 'y\nz\n', omitted: 4096));
      expect(lines.gap, isTrue);
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['a', null, 'y', 'z']);
      expect(lines.omitted, 4096);
    });

    test('another run starts the rows again', () {
      final lines = ShellLines()..update(run(head: 'a\nb\n'));
      lines.update(run(key: 2, head: 'c\n'));
      expect([for (var i = 0; i < lines.length; i++) lines.row(i)], ['c']);
    });
  });

  test('copy: the output made safe, the omitted bytes said, with the command if asked', () async {
    final r = run(head: 'a\n\x1b[1mb\x1b[0m', tail: 'z\n', omitted: 10);
    expect(await shellCopyText(r), 'a\nb\n[… 10 bytes omitted …]\nz\n');
    expect(await shellCopyText(r, command: true), '\$ make\na\nb\n[… 10 bytes omitted …]\nz\n');
  });

  test('dispatching a full clipboard copy stays short on the caller isolate', () async {
    await shellCopyText(run(head: 'warm up'));
    final head = 'x' * (256 * 1024), tail = 'y' * (64 * 1024);
    final sample = run(head: head, tail: tail, omitted: 10);
    final timer = Stopwatch()..start();
    final copy = shellCopyText(sample);
    timer.stop();

    expect(await copy, '$head\n[… 10 bytes omitted …]\n$tail');
    expect(timer.elapsed, lessThan(const Duration(milliseconds: 80)));
  });
}
