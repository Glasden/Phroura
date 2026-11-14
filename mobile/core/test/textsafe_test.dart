import 'dart:convert';
import 'dart:io';
import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  final fixtures = jsonMap(jsonDecode(File('../../internal/textsafe/testdata/vectors.json').readAsStringSync()));
  String source(JsonMap j) => j['inputUtf8'] == null
      ? j['input'] as String
      : utf8.decode((j['inputUtf8'] as List).cast<int>(), allowMalformed: true);
  for (final group in fixtures.entries) {
    for (final raw in group.value as List) {
      final j = jsonMap(raw);
      test('${group.key}: ${j['name']}', () {
        final input = source(j);
        final max = j['max'] as int? ?? 0;
        switch (group.key) {
          case 'clean':
            expect(TextSafe.line(input, 0), j['line']);
            expect(TextSafe.block(input, 0), j['block']);
          case 'truncate':
            final result = TextSafe.truncate(input, max);
            expect(result, j['want']);
            if (max > 0) expect(result.runes.length, lessThanOrEqualTo(max));
          case 'middlePath':
            final result = TextSafe.middlePath(input, max);
            expect(result, j['want']);
            if (max > 0) expect(result.runes.length, lessThanOrEqualTo(max));
          case 'limits':
            expect(j['name'] == 'Line' ? TextSafe.line(input, max) : TextSafe.block(input, max), j['want']);
          case 'code' || 'pasted':
            final result = group.key == 'code' ? TextSafe.code(input) : TextSafe.pasted(input);
            expect(result.text, j['want']);
            expect(result.hidden.map((h) => h.rune).toList(), j['runes']);
            expect(result.hidden.map((h) => {'start': h.start, 'end': h.end, 'rune': h.rune}).toList(), j['hidden']);
            final bytes = utf8.encode(result.text);
            for (final h in result.hidden) {
              expect(utf8.decode(bytes.sublist(h.start, h.end)), startsWith('U+'));
            }
          case 'reading':
            expect(TextSafe.reading(input), j['want']);
          default:
            fail('unhandled fixture group ${group.key}');
        }
      });
    }
  }
  test('unpaired UTF-16 surrogates become replacement scalars', () {
    final bad = String.fromCharCodes([0x61, 0xd800, 0x62, 0xdc00]);
    expect(TextSafe.line(bad, 0), 'a\ufffdb\ufffd');
    expect(TextSafe.truncate(bad, 3), 'a\ufffd…');
    expect(TextSafe.code(bad).text, 'a\ufffdb\ufffd');
    expect(TextSafe.reading(bad), 'a\ufffdb\ufffd');
  });
}
