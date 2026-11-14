// What mobile/app shares with the desktop, and the rules the code keeps.
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import '../tool/gen_icons.dart';

const _repo = '../..';

void main() {
  test('the fonts are the desktop\'s', () {
    final ours = Directory('assets/fonts').listSync().whereType<File>().toList();
    expect(ours.map((f) => _base(f.path)), unorderedEquals(['OFL.txt', ..._desktopFonts()]));
    for (final f in ours) {
      final theirs = File('$_repo/internal/ui/fonts/${_base(f.path)}');
      expect(f.readAsBytesSync(), theirs.readAsBytesSync(), reason: '${_base(f.path)}: copy it from internal/ui/fonts');
    }
  });

  test('the icons are the desktop\'s', () {
    expect(
      File(output).readAsStringSync(),
      renderIcons('$_repo/internal/ui/icons'),
      reason: 'run dart run tool/gen_icons.dart',
    );
  });

  test('colors come only from lib/theme', () {
    // Same rule as the desktop's TestNoColorLiteralsOutsideTheme (AGENTS.md
    // invariant 9): kiln red means "needs you" only while it is kept in one place.
    final literal = RegExp(r'\bColor(\.fromARGB|\.fromRGBO)?\(\s*0x|\bColors\.(?!transparent\b)\w+');
    final found = <String>[];
    for (final f in _dartFiles('lib')) {
      if (f.path.startsWith('lib/theme/') || f.path.startsWith('lib/l10n/')) continue;
      final lines = f.readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        final code = lines[i].split('//').first;
        if (literal.hasMatch(code)) found.add('${f.path}:${i + 1}: ${lines[i].trim()}');
      }
    }
    expect(found, isEmpty, reason: 'take colors from Tokens or GlassStyle');
  });

  test('Chinese has every English string, and nothing else', () {
    Set<String> keys(String path) => (jsonDecode(File(path).readAsStringSync()) as Map<String, dynamic>).keys
        .where((k) => !k.startsWith('@'))
        .toSet();
    final en = keys('lib/l10n/app_en.arb');
    final zh = keys('lib/l10n/app_zh.arb');
    expect(en.difference(zh), isEmpty, reason: 'missing in app_zh.arb');
    expect(zh.difference(en), isEmpty, reason: 'not in app_en.arb');
  });
}

String _base(String path) => path.split('/').last;

Iterable<String> _desktopFonts() =>
    Directory('$_repo/internal/ui/fonts')
        .listSync()
        .whereType<File>()
        .map((f) => _base(f.path))
        .where((n) => n.endsWith('.ttf'));

Iterable<File> _dartFiles(String dir) =>
    Directory(dir)
        .listSync(recursive: true)
        .whereType<File>()
        .where((f) => f.path.endsWith('.dart'))
        .map((f) => File(f.path.replaceAll(r'\', '/')));
