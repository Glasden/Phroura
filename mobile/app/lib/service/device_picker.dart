import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:image_picker/image_picker.dart';
import 'package:image_picker_android/image_picker_android.dart';
import 'package:image_picker_platform_interface/image_picker_platform_interface.dart';

import '../state/attachments.dart';

/// Server names have a byte limit. Truncate at Unicode scalar boundaries,
/// preserving an ordinary extension when it fits.
String cleanAttachmentName(String name) {
  final cleaned = name.replaceAll(RegExp(r'[/\x00-\x1f\x7f-\x9f]'), '').trim();
  if (cleaned.isEmpty || cleaned == '.' || cleaned == '..') return 'file';
  if (utf8.encode(cleaned).length <= 200) return cleaned;
  final dot = cleaned.lastIndexOf('.');
  final extension = dot > 0 ? cleaned.substring(dot) : '';
  final ext = utf8.encode(extension).length < 200 ? extension : '';
  final base = ext.isEmpty ? cleaned : cleaned.substring(0, dot);
  final kept = StringBuffer();
  var left = 200 - utf8.encode(ext).length;
  for (final rune in base.runes) {
    final char = String.fromCharCode(rune), count = utf8.encode(char).length;
    if (count > left) break;
    kept.write(char);
    left -= count;
  }
  return '$kept$ext';
}

String jpegAttachmentName(String original) {
  final name = cleanAttachmentName(original);
  final dot = name.lastIndexOf('.');
  return cleanAttachmentName('${dot > 0 ? name.substring(0, dot) : name}.jpg');
}

String cameraAttachmentName(DateTime date) {
  String two(int n) => n.toString().padLeft(2, '0');
  return 'photo-${date.year.toString().padLeft(4, '0')}${two(date.month)}${two(date.day)}-'
      '${two(date.hour)}${two(date.minute)}${two(date.second)}.jpg';
}

class DevicePicker implements Picker {
  DevicePicker({ImagePicker? images, MethodChannel? channel, DateTime Function()? now})
    : images = images ?? ImagePicker(),
      channel = channel ?? const MethodChannel('dev.phroura.mobile/attachments'),
      now = now ?? DateTime.now {
    final platform = ImagePickerPlatform.instance;
    if (platform is ImagePickerAndroid) platform.useAndroidPhotoPicker = true;
  }
  final ImagePicker images;
  final MethodChannel channel;
  final DateTime Function() now;

  Future<void> _delete(String path) async {
    try {
      await File(path).delete();
    } catch (_) {}
  }

  @override
  Future<List<LocalFile>> pick(AttachSource source, {required int limit}) async {
    if (limit <= 0) return const [];
    limit = limit.clamp(1, Attachments.max);
    final copies = <LocalFile>[];
    final originals = <XFile>[];
    var choosing = true;
    try {
      if (source == AttachSource.files) {
        final rows = await channel.invokeListMethod<Object?>('files', {'limit': limit}) ?? [];
        choosing = false;
        for (final row in rows) {
          final data = (row as Map).cast<String, Object?>();
          copies.add(
            LocalFile(
              path: data['path'] as String,
              name: cleanAttachmentName(data['name'] as String),
              size: data['size'] as int,
            ),
          );
        }
      } else {
        if (source == AttachSource.camera) {
          final image = await images.pickImage(source: ImageSource.camera);
          if (image != null) originals.add(image);
        } else if (limit == 1) {
          final image = await images.pickImage(source: ImageSource.gallery);
          if (image != null) originals.add(image);
        } else {
          originals.addAll(await images.pickMultiImage(limit: limit));
        }
        choosing = false;
        for (final original in originals.take(limit)) {
          final data = await channel.invokeMapMethod<String, Object?>('encode', {'path': original.path});
          if (data == null) throw const PickFailure('unreadable');
          copies.add(
            LocalFile(
              path: data['path'] as String,
              name: source == AttachSource.camera ? cameraAttachmentName(now()) : jpegAttachmentName(original.name),
              size: data['size'] as int,
            ),
          );
        }
      }
      return copies;
    } catch (e) {
      for (final copy in copies) {
        await _delete(copy.path);
      }
      if (e is PickFailure) rethrow;
      if (e is PlatformException &&
          const {
            'unreadable',
            'no_valid_image_uri',
            'no_valid_media_uri',
            'missing_valid_image_uri',
            'missing_valid_media_uri',
            'invalid_image',
            'create_error',
            'invalid_tmp_directory',
          }.contains(e.code)) {
        throw const PickFailure('unreadable');
      }
      if (choosing && (e is PlatformException || e is MissingPluginException)) throw const PickFailure('unavailable');
      throw const PickFailure('unreadable');
    } finally {
      for (final original in originals) {
        await _delete(original.path);
      }
    }
  }
}
