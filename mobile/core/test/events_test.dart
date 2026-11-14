import 'dart:convert';
import 'dart:io';
import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  test(
    'JSONL UTC milliseconds, serial rotation, reserved keys, close',
    () async {
      final dir = await Directory.systemTemp.createTemp('phroura-log-');
      addTearDown(() => dir.delete(recursive: true));
      final sink = FileEventSink('${dir.path}/events.jsonl', maxBytes: 170);
      for (var i = 0; i < 5; i++) {
        sink.add('fixture', {'i': i, 't': 'bad', 'kind': 'bad'});
      }
      await sink.flush();
      await sink.close();
      expect(await File('${sink.path}.1').exists(), true);
      final lines = await File(sink.path).readAsLines();
      final last = jsonMap(jsonDecode(lines.last));
      expect(last['i'], 4);
      expect(last['kind'], 'fixture');
      expect(
        last['t'],
        matches(RegExp(r'^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$')),
      );
      sink.add('after.close');
      await sink.flush();
      expect(await File(sink.path).readAsLines(), lines);
    },
  );
  test('encoding and IO failures never throw', () async {
    final dir = await Directory.systemTemp.createTemp('phroura-log-fail-');
    addTearDown(() => dir.delete(recursive: true));
    final sink = FileEventSink(dir.path);
    sink.add('invalid', {'bad': Object()});
    sink.add('io.fail');
    await sink.flush();
    expect(sink.dropped, 2);
    await sink.close();
  });
}
