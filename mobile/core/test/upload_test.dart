import 'dart:async';
import 'dart:io';
import 'dart:typed_data';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

class MemorySftp implements UploadSftp {
  final entries = <String, UploadEntry>{};
  final files = <String, MemoryFile>{};
  final removed = <String>[];
  final opened = <String>[];
  final collisions = <String>{};
  Completer<void>? writeGate;
  Completer<void>? openGate;
  int absolutes = 0, stats = 0;
  @override
  Future<String> absolute(String path) async {
    absolutes++;
    return '/private';
  }

  @override
  Future<UploadEntry?> lstat(String path) async {
    stats++;
    return entries[path];
  }

  @override
  Future<void> mkdir(String path) async {
    entries[path] = UploadEntry.directory;
  }

  @override
  Future<UploadFile> createExclusive(String path) async {
    opened.add(path);
    if (entries.containsKey(path) || collisions.remove(path)) {
      entries[path] = UploadEntry.other;
      throw const UploadConflict();
    }
    if (openGate != null) await openGate!.future;
    entries[path] = UploadEntry.file;
    return files[path] = MemoryFile(writeGate);
  }

  @override
  Future<void> remove(String path) async {
    removed.add(path);
    entries.remove(path);
  }
}

class MemoryFile implements UploadFile {
  MemoryFile(this.gate);
  final Completer<void>? gate;
  final chunks = <Uint8List>[];
  bool closed = false;
  @override
  Future<void> write(Uint8List bytes, int offset) async {
    expect(offset, chunks.fold<int>(0, (n, b) => n + b.length));
    chunks.add(bytes);
    if (gate != null) await gate!.future;
  }

  @override
  Future<void> close() async {
    closed = true;
  }
}

class UploadTransport extends FakeTransport {
  UploadTransport(this.sftp);
  final MemorySftp sftp;
  int opens = 0;
  @override
  Future<UploadSftp> uploadSftp() async {
    opens++;
    return sftp;
  }
}

void main() {
  late Directory temp;
  late File local;
  late MemorySftp sftp;
  late UploadTransport transport;
  late MemoryLog log;
  late Link link;
  setUp(() async {
    temp = await Directory.systemTemp.createTemp('ph-upload-test-');
    local = await File('${temp.path}/local').writeAsBytes(List.generate(uploadBlock * 2 + 180000, (i) => i % 251));
    sftp = MemorySftp();
    transport = UploadTransport(sftp);
    log = MemoryLog();
    link = Link(
      target: target,
      log: log,
      connector: FakeConnector()..create = (_) => transport,
      options: const LinkOptions(
        heartbeatInterval: Duration(hours: 1),
        backoffMin: Duration(hours: 1),
        backoffMax: Duration(hours: 1),
      ),
    );
  });
  tearDown(() async {
    await link.dispose();
    await temp.delete(recursive: true);
  });
  Future<void> online() async {
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
  }

  Upload upload([String name = 'data.txt']) => link.upload(localPath: local.path, name: name, day: '20261114');
  const root = '/private/.phroura/uploads/20261114';

  test('offline and invalid names/day fail without touching SFTP', () async {
    await expectLater(upload().result, throwsA(isA<LinkFailure>()));
    await online();
    for (final name in ['', '.', '..', 'a/b', 'a\x00', 'a\n', 'a\x7f', 'a\u0085', '界' * 86]) {
      await expectLater(upload(name).result, throwsArgumentError);
    }
    await expectLater(link.upload(localPath: local.path, name: 'x', day: '2026/114').result, throwsArgumentError);
    expect(transport.opens, 0);
  });
  test('occupied names and exclusive-open races skip; dotfiles keep their base', () async {
    await online();
    sftp.entries['$root/data.txt'] = UploadEntry.other; // A dangling symlink occupies the name.
    sftp.collisions.add('$root/data-1.txt');
    final task = upload();
    final progress = <int>[];
    final sub = task.progress.listen(progress.add);
    expect(await task.result, '$root/data-2.txt');
    await until(() => progress.isNotEmpty);
    expect(progress.last, await local.length());
    final file = sftp.files['$root/data-2.txt']!;
    expect(file.chunks.length, 3);
    expect(file.chunks.every((c) => c.length <= uploadBlock), true);
    expect(file.chunks.expand((c) => c).toList(), await local.readAsBytes());
    expect(file.closed, true);
    sftp.entries['$root/.env'] = UploadEntry.file;
    expect(await upload('.env').result, '$root/.env-1');
    expect(sftp.absolutes, 0); // hello home wins.
    expect(log.entries.toString(), isNot(contains('data.txt')));
    expect(log.entries.toString(), isNot(contains(local.path)));
    await sub.cancel();
  });
  test('cancel stops pending writes, closes handle and deletes partial file', () async {
    await online();
    sftp.writeGate = Completer<void>();
    final task = upload();
    final check = expectLater(task.result, throwsA(isA<UploadCancelled>()));
    await until(() => sftp.files.values.any((f) => f.chunks.isNotEmpty));
    await task.cancel();
    await check;
    expect(sftp.removed, ['$root/data.txt']);
    expect(sftp.files.values.single.closed, true);
    sftp.writeGate!.complete();
  });
  test('a late exclusive-open reply after cancellation is closed and removed', () async {
    await online();
    sftp.openGate = Completer<void>();
    final task = upload();
    final check = expectLater(task.result, throwsA(isA<UploadCancelled>()));
    await until(() => sftp.opened.isNotEmpty);
    await task.cancel();
    await check;
    sftp.openGate!.complete();
    await until(() => sftp.removed.isNotEmpty);
    expect(sftp.removed.single, '$root/data.txt');
    expect(sftp.files.values.single.closed, true);
  });
  test('disconnect fails pending writes and leaves partial file', () async {
    await online();
    sftp.writeGate = Completer<void>();
    final task = upload();
    final check = expectLater(task.result, throwsA(isA<LinkFailure>()));
    await until(() => sftp.files.values.any((f) => f.chunks.isNotEmpty));
    await transport.disconnect();
    await check;
    expect(sftp.removed, isEmpty);
    expect(sftp.entries['$root/data.txt'], UploadEntry.file);
    sftp.writeGate!.complete();
  });
  test('removal rejects outside, unclean, deep paths and non-regular files', () async {
    await online();
    for (final path in [
      '/outside/file',
      '/other/.phroura/uploads/20261114/x',
      '$root/../x',
      '$root/a/b',
      '$root//x',
      '$root/.',
      '$root/..',
      '${root}x/x',
      '$root/${'a' * 256}',
      '/private/.phroura/uploads/not-a-day/x',
      '$root/a\n',
    ]) {
      await expectLater(link.removeUpload(path), throwsArgumentError);
    }
    expect(transport.opens, 0);
    expect(await upload().result, '$root/data.txt');
    await link.removeUpload('$root/data.txt');
    await link.removeUpload('$root/data.txt'); // Already gone.
    expect(sftp.removed, ['$root/data.txt']);
    for (final type in [UploadEntry.directory, UploadEntry.other]) {
      sftp.entries['$root/link'] = type;
      await expectLater(link.removeUpload('$root/link'), throwsArgumentError);
    }
    sftp.entries[root] = UploadEntry.other;
    await expectLater(link.removeUpload('$root/link'), throwsArgumentError);
  });
  test('empty upload reports final zero and falls back to SFTP home', () async {
    transport.handler = (r) {
      if (r['method'] == 'hello') {
        transport.result(r, {'protocol': 1});
      } else {
        transport.respond(r);
      }
    };
    await local.writeAsBytes([]);
    await online();
    final task = upload(), progress = <int>[];
    final sub = task.progress.listen(progress.add);
    expect(await task.result, '$root/data.txt');
    await until(() => progress.isNotEmpty);
    expect(progress, [0]);
    expect(sftp.absolutes, 1);
    await link.removeUpload('$root/data.txt');
    await sub.cancel();
  });
}
