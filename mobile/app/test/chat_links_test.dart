import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/markdown.dart';

void main() {
  test('only plain http and https links can be followed', () {
    bool ok(String s) => openableLink(Uri.parse(s));
    expect(ok('https://example.com/a?b=c#d'), isTrue);
    expect(ok('http://localhost:5173/'), isTrue);
    expect(ok('HTTPS://EXAMPLE.COM/'), isTrue);
    // What the dialog could not show as it opens.
    expect(ok('https://name:password@example.com/'), isFalse);
    expect(ok('http://localhost@evil.com/'), isFalse);
    expect(ok('https://\u0430.com/'), isFalse);
    expect(ok('https://例子.测试/'), isFalse);
    // Not a web page.
    expect(ok('intent://scan/#Intent;scheme=zxing;end'), isFalse);
    expect(ok('tel:123'), isFalse);
    expect(ok('file:///etc/passwd'), isFalse);
    expect(ok('javascript:alert(1)'), isFalse);
    expect(ok('/relative/path'), isFalse);
    expect(ok('https:///no-host'), isFalse);
  });
}
