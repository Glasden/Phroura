/// Text from an agent or a screen, made safe to show as plain text (DESIGN
/// §3.2 rule 7): no control characters, no bidirectional controls. Tabs
/// become spaces; newlines stay unless [oneLine].
String untrusted(String s, {bool oneLine = false}) {
  final b = StringBuffer();
  for (final r in s.runes) {
    if (r == 0x0A) {
      b.write(oneLine ? ' ' : '\n');
    } else if (r == 0x09) {
      b.write('    ');
    } else if (r < 0x20 || (r >= 0x7F && r < 0xA0) || _bidi(r)) {
      continue;
    } else {
      b.writeCharCode(r);
    }
  }
  return b.toString();
}

bool _bidi(int r) =>
    r == 0x061C || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069);
