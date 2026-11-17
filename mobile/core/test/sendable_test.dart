import 'dart:async';
import 'dart:isolate';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

/// The app hands toJson() of what the link isolate read to the activity, in
/// another isolate group (flutter_foreground_task): only plain lists and maps
/// cross. A `.cast<String>()` view kept from fromJson does not (ADR-0068).
Future<SendPort> otherGroup() async {
  final reply = ReceivePort();
  const code =
      "import 'dart:isolate';\n"
      'void main(List<String> args, SendPort to) { final r = ReceivePort(); to.send(r.sendPort); r.listen((_) {}); }';
  final isolate = await Isolate.spawnUri(
    Uri.dataFromString(code, mimeType: 'application/dart'),
    const [],
    reply.sendPort,
  );
  addTearDown(() => isolate.kill(priority: Isolate.immediate));
  final port = await reply.first as SendPort;
  return port;
}

void main() {
  test('results and params read from JSON cross isolate groups', () async {
    final port = await otherGroup();
    // The port is really in another group: a cast view is refused.
    expect(() => port.send(<Object?>['a'].cast<String>()), throwsArgumentError);
    final values = <String, JsonMap>{
      'launch.get': LaunchGetResult.fromJson({
        'agents': [
          {
            'kind': 'claude',
            'command': 'claude',
            'roots': ['~/.claude'],
            'source': 'terminal',
          },
        ],
        'order': ['claude'],
      }).toJson(),
      'form': ChatForm.fromJson({
        'kind': 'select',
        'options': [
          {
            'label': 'Yes',
            'keys': ['Enter'],
          },
        ],
        'next': ['Tab'],
        'cancel': ['Escape'],
      }).toJson(),
      'keys': ChatKeysParams.fromJson({
        'session': 's',
        'agent': 'claude',
        'token': 't',
        'keys': ['Enter'],
      }).toJson(),
      'send': ChatSendParams.fromJson({
        'session': 's',
        'agent': 'claude',
        'attachments': ['/tmp/a.png'],
      }).toJson(),
    };
    for (final entry in values.entries) {
      expect(() => port.send(entry.value), returnsNormally, reason: entry.key);
    }
  });
}
