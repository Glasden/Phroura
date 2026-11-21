import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/android_platform.dart';
import 'package:phroura/service/storage.dart';
import 'package:phroura/service/task.dart';

const _key = 'private fixture';

PhoneConfig _server(String id, {bool activated = true, bool stopped = false}) => PhoneConfig(id: id)
  ..host = '$id.example'
  ..user = 'fixture'
  ..trustedKey = 'SHA256:$id'
  ..activated = activated
  ..stopped = stopped;

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('configure contains all activated servers in order and targets only live servers', () {
    final off = _server('off', stopped: true);
    final unfinished = _server('draft', activated: false);
    final online = _server('dev')
      ..name = 'Dev Box'
      ..port = 2222;
    final unsigned = _server('unsigned')..trustedKey = null;
    final saved = PhoneServers(servers: [off, unfinished, online, unsigned]);
    expect(configureServers(saved, _key, lang: 'zh', terminal: 'mobile test'), {
      'op': 'configure',
      'lang': 'zh',
      'configured': true,
      'servers': [
        {'id': 'off', 'name': 'off'},
        {
          'id': 'dev',
          'name': 'Dev Box',
          'link': {
            'host': 'dev.example',
            'port': 2222,
            'user': 'fixture',
            'key': _key,
            'hostKey': 'SHA256:dev',
            'terminal': 'mobile test',
          },
        },
        {'id': 'unsigned', 'name': 'unsigned'},
      ],
    });
    expect(configureServers(saved, null, lang: 'en', terminal: 'mobile'), {
      'op': 'configure',
      'lang': 'en',
      'configured': false,
      'servers': [
        {'id': 'off', 'name': 'off'},
        {'id': 'dev', 'name': 'Dev Box'},
        {'id': 'unsigned', 'name': 'unsigned'},
      ],
    });
    expect(
      configureServers(
        PhoneServers(servers: [off]),
        _key,
        lang: 'en',
        terminal: 'mobile',
      )['configured'],
      true,
    );
  });

  test('only histories for IDs absent from the whole list are deleted', () {
    final saved = PhoneServers(servers: [_server('dev'), _server('draft', activated: false)]);
    expect(removedHistoryIds(saved, ['gone', 'draft', 'dev', 'missing', 'gone']), {'gone', 'missing'});
  });

  test('notification opens carry the server and decode legacy session strings', () async {
    final messenger = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    addTearDown(() => messenger.setMockMethodCallHandler(AndroidPlatform.channel, null));
    final platform = AndroidPlatform();
    Object? response = {'server': 'box', 'session': 'ph-dev-1'};
    messenger.setMockMethodCallHandler(AndroidPlatform.channel, (MethodCall call) async {
      expect(call.method, 'consumeOpened');
      return response;
    });

    expect(await platform.consumeOpened(), (server: 'box', session: 'ph-dev-1'));
    response = 'ph-dev-1';
    expect(await platform.consumeOpened(), (server: '', session: 'ph-dev-1'));
    response = null;
    expect(await platform.consumeOpened(), isNull);
  });
}
