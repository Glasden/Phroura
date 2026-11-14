import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:phroura/service/device_picker.dart';
import 'package:phroura/state/attachments.dart';

class _Images extends ImagePicker {
  List<XFile> files = [];
  final sources = <ImageSource>[];
  final limits = <int?>[];
  Object? error;
  @override
  Future<XFile?> pickImage({
    required ImageSource source,
    double? maxWidth,
    double? maxHeight,
    int? imageQuality,
    CameraDevice preferredCameraDevice = CameraDevice.rear,
    bool requestFullMetadata = true,
  }) async {
    sources.add(source);
    expect([maxWidth, maxHeight, imageQuality], [null, null, null]);
    if (error != null) throw error!;
    return files.firstOrNull;
  }

  @override
  Future<List<XFile>> pickMultiImage({
    double? maxWidth,
    double? maxHeight,
    int? imageQuality,
    int? limit,
    bool requestFullMetadata = true,
  }) async {
    limits.add(limit);
    expect([maxWidth, maxHeight, imageQuality], [null, null, null]);
    if (error != null) throw error!;
    return files;
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('test/attachments');
  late Directory temp;
  late _Images images;
  late DevicePicker picker;
  final calls = <MethodCall>[];
  setUp(() async {
    temp = await Directory.systemTemp.createTemp('ph-picker-');
    images = _Images();
    picker = DevicePicker(images: images, channel: channel, now: () => DateTime(2026, 1, 2, 3, 4, 5));
    calls.clear();
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
      calls.add(call);
      if (call.method == 'files') return [];
      final output = await File('${temp.path}/encoded-${calls.length}.jpg').writeAsBytes([1, 2, 3]);
      return {'path': output.path, 'size': 3};
    });
  });
  tearDown(() async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, null);
    await temp.delete(recursive: true);
  });
  test('names remove separators, C0/C1 controls, trim and preserve extensions within 200 bytes', () {
    expect(cleanAttachmentName(' /a\x00\n\u0085b.txt '), 'ab.txt');
    expect(cleanAttachmentName(' /\x00 '), 'file');
    expect(cleanAttachmentName('.'), 'file');
    expect(cleanAttachmentName('..'), 'file');
    expect(cleanAttachmentName('.env'), '.env');
    final name = cleanAttachmentName('${'界😀' * 100}.tar.gz');
    expect(utf8.encode(name).length, lessThanOrEqualTo(200));
    expect(name.endsWith('.gz'), true);
    expect(name.contains('\uFFFD'), false);
    expect(utf8.encode(cleanAttachmentName('a.${'界' * 100}')).length, lessThanOrEqualTo(200));
    expect(jpegAttachmentName('IMG_1.HEIC'), 'IMG_1.jpg');
    expect(jpegAttachmentName('.photo'), '.photo.jpg');
    expect(cameraAttachmentName(DateTime(2026, 1, 2, 3, 4, 5)), 'photo-20260102-030405.jpg');
  });
  test('camera re-encodes without picker resizing and deletes its original cache copy', () async {
    final original = await File('${temp.path}/original.heic').writeAsBytes([9, 8, 7]);
    images.files = [XFile(original.path)];
    final files = await picker.pick(AttachSource.camera, limit: 5);
    expect(images.sources, [ImageSource.camera]);
    expect(files.single.name, 'photo-20260102-030405.jpg');
    expect(files.single.size, 3);
    expect(calls.single.method, 'encode');
    expect(calls.single.arguments, {'path': original.path});
    expect(await original.exists(), false);
    expect(await File(files.single.path).readAsBytes(), [1, 2, 3]);
  });
  test('photos use single select at one, multi select otherwise; duplicate names get unique copies', () async {
    final original = await File('${temp.path}/IMG_1.png').writeAsBytes([9]);
    images.files = [XFile(original.path)];
    final single = await picker.pick(AttachSource.photos, limit: 1);
    expect(images.sources, [ImageSource.gallery]);
    expect(images.limits, isEmpty);
    expect(single.single.name, 'IMG_1.jpg');
    await original.writeAsBytes([9]);
    images.files = [XFile(original.path), XFile(original.path)];
    final multiple = await picker.pick(AttachSource.photos, limit: 2);
    expect(images.limits, [2]);
    expect(multiple.map((f) => f.name), ['IMG_1.jpg', 'IMG_1.jpg']);
    expect(multiple[0].path, isNot(multiple[1].path));
  });
  test('SAF files retain bytes, sanitize display names and pass limit', () async {
    final copy = await File('${temp.path}/unique.bin').writeAsBytes([0, 255, 19]);
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
      expect(call.method, 'files');
      expect(call.arguments, {'limit': 3});
      return [
        {'path': copy.path, 'name': ' /report\n.dat ', 'size': 3},
      ];
    });
    final files = await picker.pick(AttachSource.files, limit: 3);
    expect(files.single.name, 'report.dat');
    expect(await copy.readAsBytes(), [0, 255, 19]);
  });
  test('cancel and no capacity return empty; unavailable and unreadable have fixed reasons', () async {
    expect(await picker.pick(AttachSource.camera, limit: 0), isEmpty);
    expect(images.sources, isEmpty);
    expect(await picker.pick(AttachSource.photos, limit: 2), isEmpty);
    expect(await picker.pick(AttachSource.files, limit: 2), isEmpty);
    images.error = PlatformException(code: 'no_available_camera', message: 'private');
    await expectLater(
      picker.pick(AttachSource.camera, limit: 1),
      throwsA(isA<PickFailure>().having((e) => e.reason, 'reason', 'unavailable')),
    );
    images.error = PlatformException(code: 'missing_valid_image_uri');
    await expectLater(
      picker.pick(AttachSource.photos, limit: 2),
      throwsA(isA<PickFailure>().having((e) => e.reason, 'reason', 'unreadable')),
    );
    images.error = null;
    final original = await File('${temp.path}/bad.heic').writeAsBytes([9]);
    images.files = [XFile(original.path)];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (_) async {
      throw PlatformException(code: 'unreadable');
    });
    await expectLater(
      picker.pick(AttachSource.photos, limit: 1),
      throwsA(isA<PickFailure>().having((e) => e.reason, 'reason', 'unreadable')),
    );
    expect(await original.exists(), false);
  });
  test('encoding a later photo fails: delete prior output and every picker original', () async {
    final a = await File('${temp.path}/a').writeAsBytes([1]);
    final b = await File('${temp.path}/b').writeAsBytes([2]);
    final output = File('${temp.path}/output.jpg');
    images.files = [XFile(a.path), XFile(b.path)];
    var encoded = 0;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (_) async {
      if (++encoded == 2) throw PlatformException(code: 'unreadable');
      await output.writeAsBytes([3]);
      return {'path': output.path, 'size': 1};
    });
    await expectLater(picker.pick(AttachSource.photos, limit: 2), throwsA(isA<PickFailure>()));
    for (final f in [a, b, output]) {
      expect(await f.exists(), false);
    }
  });
}
