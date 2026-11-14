import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/live_attachments.dart';
import 'package:phroura/state/attachments.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

void main() {
  late Directory temp;
  late FakeBackend backend;
  late LiveAttachments attachments;
  setUp(() async {
    temp = await Directory.systemTemp.createTemp('ph-attachments-');
    backend = FakeBackend();
    attachments = LiveAttachments(backend: backend, now: () => DateTime(2026, 11, 14, 23, 59));
  });
  tearDown(() async {
    attachments.dispose();
    await flush();
    backend.dispose();
    await temp.delete(recursive: true);
  });
  Future<LocalFile> file(String name) async {
    final f = await File('${temp.path}/$name').writeAsString('fixture');
    return LocalFile(path: f.path, name: name, size: 7);
  }

  test('add uploads immediately with local date, progress and ordered ready paths', () async {
    final a = await file('a.jpg'), b = await file('b.txt');
    expect(attachments.add([a, b]), 2);
    expect(attachments.ready, null);
    expect(backend.uploads.first.day, '20261114');
    expect(backend.uploads.first.localPath, a.path);
    backend.uploads.first.controller.add(3);
    await flush();
    expect(attachments.value.first.uploaded, 3);
    backend.uploads.last.finish('/remote/b');
    await flush();
    expect(attachments.ready, null);
    backend.uploads.first.finish('/remote/a');
    await flush();
    expect(attachments.ready, ['/remote/a', '/remote/b']);
    expect(attachments.value.first.progress, 1);
  });
  test('failure stays in draft, retry starts fresh and can get another remote name', () async {
    attachments.add([await file('a.jpg')]);
    final id = attachments.value.single.id;
    backend.uploads.single.fail();
    await flush();
    expect(attachments.value.single.phase, AttachPhase.failed);
    expect(attachments.ready, null);
    attachments.retry(id);
    expect(backend.uploads.length, 2);
    expect(attachments.value.single.phase, AttachPhase.uploading);
    backend.uploads.last.finish('/remote/a-1.jpg');
    await flush();
    expect(attachments.ready, ['/remote/a-1.jpg']);
  });
  test('twenty maximum deletes rejected copies, including after disposal', () async {
    final files = [for (var i = 0; i < 22; i++) await file('$i.txt')];
    expect(attachments.add(files), 20);
    expect(backend.uploads.length, 20);
    await flush();
    expect(await File(files[20].path).exists(), false);
    expect(await File(files[21].path).exists(), false);
    attachments.dispose();
    final extra = await file('extra');
    expect(attachments.add([extra]), 0);
    await flush();
    expect(await File(extra.path).exists(), false);
  });
  test('remove cancels uploading, removes completed remote and deletes copies', () async {
    final a = await file('a'), b = await file('b');
    attachments.add([a, b]);
    final id = attachments.value.first.id;
    attachments.remove(id);
    expect(backend.uploads.first.cancelled, true);
    backend.uploads.last.finish('/remote/b');
    await flush();
    backend.onRemoveUpload = (_) async => throw const FileSystemException('fixture');
    attachments.remove(attachments.value.single.id);
    await flush();
    expect(backend.removedUploads, ['/remote/b']);
    expect(await File(a.path).exists(), false);
    expect(await File(b.path).exists(), false);
    expect(attachments.ready, isEmpty);
  });
  test('sent forgets only its paths and leaves remote files; dispose cleans the rest', () async {
    final a = await file('a'), b = await file('b'), c = await file('c');
    attachments.add([a, b, c]);
    backend.uploads[0].finish('/remote/a');
    backend.uploads[1].finish('/remote/b');
    await flush();
    attachments.sent(['/remote/a']);
    await flush();
    expect(await File(a.path).exists(), false);
    expect(backend.removedUploads, isEmpty);
    attachments.dispose();
    await flush();
    expect(backend.removedUploads, ['/remote/b']);
    expect(backend.uploads[2].cancelled, true);
    expect(await File(b.path).exists(), false);
    expect(await File(c.path).exists(), false);
  });
  test('a server switch does not remove the old upload path on the new server', () async {
    backend.status.value = const LinkStatus(phase: LinkPhase.online, hostKey: 'first');
    attachments.add([await file('old-server')]);
    backend.uploads.single.finish('/remote/old-server');
    await flush();
    backend.status.value = const LinkStatus(phase: LinkPhase.online, hostKey: 'second');
    attachments.dispose();
    expect(backend.removedUploads, isEmpty);
  });
  test('dispose ignores late progress and removes a remote success racing cancellation', () async {
    final race = _RaceBackend();
    attachments.dispose();
    attachments = LiveAttachments(backend: race);
    attachments.add([await file('race')]);
    var changes = 0;
    attachments.addListener(() => changes++);
    attachments.dispose();
    race.uploads.single.controller.add(5);
    race.uploads.single.finish('/remote/race');
    await flush();
    expect(changes, 0);
    expect(race.removedUploads, ['/remote/race']);
    race.dispose();
  });
}

class _RaceUpload extends FakeUpload {
  _RaceUpload(super.localPath, super.name, super.day);
  @override
  Future<void> cancel() async {
    cancelled = true;
  }
}

class _RaceBackend extends FakeBackend {
  @override
  FakeUpload upload({required String localPath, required String name, required String day}) {
    final upload = _RaceUpload(localPath, name, day);
    uploads.add(upload);
    return upload;
  }
}
