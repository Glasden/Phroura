import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/reply_text.dart';

void main() {
  // The complete TestReplyOpening vectors in internal/app/notifications_test.go.
  final cases = <String, (String, String?)>{
    'empty': ('', null),
    'one': ('修好了。', '修好了。'),
    'three of four': ('第一句。第二句！第三句？第四句。', '第一句。第二句！第三句？'),
    'english': (
      'Fixed it. All tests pass! One issue remains? A fourth.',
      'Fixed it. All tests pass! One issue remains?',
    ),
    'names keep their dots': ('See main.go and v1.2 for it. Done.', 'See main.go and v1.2 for it. Done.'),
    'markdown': (
      '## Result\n\n**Fixed it**: the check in `main.go` was reversed.',
      'Fixed it: the check in main.go was reversed.',
    ),
    'a real reply': (
      '## Result\n\n**Fixed it**: the check in `main.go` was reversed. All tests pass! One small issue remains open.',
      'Fixed it: the check in main.go was reversed. All tests pass! One small issue remains open.',
    ),
    'list and quote': ('- first item\n1. second item\n> third item', 'first item second item third item'),
    'lines are sentences': ('修好了\n测试也过了', '修好了 测试也过了'),
    'code is skipped': ('```go\nx := 1.\n```\n改好了。', '改好了。'),
    'tables and rules': ('| a | b |\n|---|---|\n---\n表格之后。', '表格之后。'),
    'only code': ('```\nx\n```', null),
    'only a heading': ('# Title', null),
    'link': ('See [the doc](https://example.com/a) now.', 'See the doc now.'),
    'closers': ('他说“好了。”然后走了。', '他说“好了。”然后走了。'),
    'stops together': ('真的吗？！是的。', '真的吗？！是的。'),
    'a long first sentence is cut': ('长' * 300, '${'长' * 119}…'),
    'stops before overflowing': ('${'短' * 100}。${'长' * 40}。', '${'短' * 100}。'),
    'cleaned': ('a\u202eb\x00c。', 'abc。'),
    'a cut reply loses its partial sentence': ('第一句。${'长' * 196}', '第一句。'),
  };
  for (final entry in cases.entries) {
    test(entry.key, () => expect(replyOpening(entry.value.$1), entry.value.$2));
  }
  test('row preview keeps headings, removes marks and folds whitespace', () {
    expect(
      replyLine('# Done\n\n**Fixed** _it_ in `main.go`.\n- See [doc](https://example.com).'),
      'Done Fixed it in main.go. See doc.',
    );
  });
  test('row preview preserves literal punctuation in code and paths', () {
    expect(replyLine('Read `my_file.dart` in ~/app; *done*.'), 'Read my_file.dart in ~/app; done.');
  });
  test('unicode length counts runes', () {
    expect(replyOpening('😀' * 130), '${'😀' * 119}…');
  });
}
