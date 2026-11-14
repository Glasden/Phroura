import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'package:phroura_core/phroura_core.dart';

bool get sshIntegrationEnabled => Platform.environment['PHROURA_IT_SSH'] == '1';
String shellQuote(String value) => "'${value.replaceAll("'", "'\\''")}'";

/// Isolated helper, HOME, Claude-shaped transcript and tmux socket. It never
/// touches the default tmux server, installed helper, or real agent configs.
class IntegrationHarness {
  late Directory temp;
  late SshTarget target;
  late String socket, record, helper, mainSession;
  Future<void> setup({bool loadSshIdentity = true}) async {
    temp = await Directory.systemTemp.createTemp('ph-mobile-it-$pid-');
    socket = '${temp.path}/tmux.socket';
    helper = '${temp.path}/phroura';
    record = '${temp.path}/config/projects/mobile/fixture.jsonl';
    mainSession = 'ph-mobile-it-main';
    try {
      await _run(
        'go',
        ['build', '-o', helper, './cmd/phroura-helper'],
        cwd: Directory('../../').absolute.path,
        environment: {'CGO_ENABLED': '0'},
      );
      await Directory('${temp.path}/home').create();
      await File(record).parent.create(recursive: true);
      await File(record).writeAsString(userLine('initial fixture row'));
      await tmux([
        'new-session',
        '-d',
        '-s',
        mainSession,
        '-c',
        temp.path,
        'sleep 3600',
      ]);
      final keyPath =
          Platform.environment['PHROURA_IT_KEY'] ??
          '${Platform.environment['HOME']}/.ssh/phroura_test_ed25519';
      target = SshTarget(
        host: '127.0.0.1',
        port: 22,
        user: Platform.environment['USER'] ?? 'ubuntu',
        privateKeyPem: loadSshIdentity
            ? await File(keyPath).readAsString()
            : '',
        serveCommand:
            'env HOME=${shellQuote('${temp.path}/home')} CLAUDE_CONFIG_DIR=${shellQuote('${temp.path}/config')} ${shellQuote(helper)} serve --stdio --tmux-socket ${shellQuote(socket)}',
      );
    } catch (_) {
      await cleanup();
      rethrow;
    }
  }

  Future<void> tmux(List<String> args) =>
      _run('tmux', ['-S', socket, '-f', '/dev/null', ...args]);
  Future<void> cleanup() async {
    // Only the socket this harness created; never a process-name kill.
    await Process.run('tmux', ['-S', socket, 'kill-server']);
    if (await temp.exists()) await temp.delete(recursive: true);
  }

  SshTarget withIdentity({String? pem, String? hostKey, String? command}) =>
      SshTarget(
        host: target.host,
        port: target.port,
        user: target.user,
        privateKeyPem: pem ?? target.privateKeyPem,
        hostKey: hostKey,
        serveCommand: command ?? target.serveCommand,
      );
  Future<String> unauthorizedKey() async {
    final file = '${temp.path}/unauthorized';
    await _run('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-f', file]);
    return File(file).readAsString();
  }

  Future<void> append(String text) => File(
    record,
  ).writeAsString(userLine(text), mode: FileMode.append, flush: true);
  static String userLine(String text) =>
      '${jsonEncode({
        'type': 'user',
        'message': {'content': text},
      })}\n';
}

Future<void> _run(
  String command,
  List<String> args, {
  String? cwd,
  Map<String, String>? environment,
}) async {
  final result = await Process.run(
    command,
    args,
    workingDirectory: cwd,
    environment: environment,
  );
  if (result.exitCode != 0)
    throw StateError('$command failed with exit ${result.exitCode}');
}

class IntegrationLog implements EventSink {
  final events = <Map<String, Object?>>[];
  @override
  void add(String kind, [Map<String, Object?> data = const {}]) =>
      events.add({...data, 'kind': kind});
}

/// Owns only transports it created; disconnectNow destroys that SSH socket.
class FaultConnector extends ServeConnector {
  FaultConnector([ServeConnector? delegate])
    : delegate = delegate ?? SshServeConnector();
  final ServeConnector delegate;
  ServeTransport? active;
  int injected = 0;
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    return active = await delegate.connect(target, options);
  }

  Future<void> disconnectNow() async {
    final t = active;
    if (t != null) {
      active = null;
      injected++;
      await t.close();
    }
  }

  @override
  void cancelPending() => delegate.cancelPending();
}

Future<void> waitFor(
  bool Function() condition, {
  Duration timeout = const Duration(seconds: 25),
}) async {
  final watch = Stopwatch()..start();
  while (!condition()) {
    if (watch.elapsed > timeout)
      throw TimeoutException('integration condition timed out');
    await Future<void>.delayed(const Duration(milliseconds: 25));
  }
}
