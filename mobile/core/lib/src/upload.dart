import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'transport.dart';

/// Bytes read and written per step. Large blocks: writeBytes pipelines a
/// block's packets, and each block waits for its acknowledgements; 64 KiB
/// blocks capped a slow link at a block per round trip.
const uploadBlock = 512 * 1024;

/// One upload, shared by the Link and the service bridge. Progress counts
/// acknowledged bytes, including a final event even for an empty file.
abstract class Upload {
  Stream<int> get progress;
  Future<String> get result;
  Future<void> cancel();
}

class UploadCancelled implements Exception {
  const UploadCancelled();
  @override
  String toString() => 'UploadCancelled';
}

enum UploadEntry { file, directory, other }

/// The small SFTP surface uploads need. A missing lstat returns null; an
/// exclusive create collision throws [UploadConflict], including symlinks.
abstract class UploadSftp {
  Future<String> absolute(String path);
  Future<UploadEntry?> lstat(String path);
  Future<void> mkdir(String path);
  Future<UploadFile> createExclusive(String path);
  Future<void> remove(String path);
}

abstract class UploadFile {
  Future<void> write(Uint8List bytes, int offset);
  Future<void> close();
}

class UploadConflict implements Exception {
  const UploadConflict();
}

bool validUploadDay(String day) => day.length == 8 && RegExp(r'^[0-9]{8}$').hasMatch(day);
bool validUploadName(String name) =>
    name.isNotEmpty &&
    name != '.' &&
    name != '..' &&
    !RegExp(r'[/\x00-\x1f\x7f-\x9f]').hasMatch(name) &&
    utf8.encode(name).length <= 255;

bool _cleanAbsolute(String path) =>
    path.startsWith('/') &&
    (path == '/' || path.substring(1).split('/').every((p) => p.isNotEmpty && p != '.' && p != '..')) &&
    !RegExp(r'[\x00-\x1f\x7f-\x9f]').hasMatch(path);

Future<String> uploadHome(UploadSftp sftp, String? home) async {
  final value = home == null || home.isEmpty ? await sftp.absolute('.') : home;
  // A home from hello is absolute; do not silently normalize unsafe paths.
  if (!_cleanAbsolute(value)) throw const LinkFailure('invalid upload home');
  return value == '/' ? '' : value;
}

Future<void> removeUploadedFile(UploadSftp sftp, String? home, String remotePath) async {
  // Reject obviously invalid inputs before even resolving the fallback home.
  if (!_cleanAbsolute(remotePath)) throw ArgumentError('invalid upload path');
  final parts = remotePath.split('/');
  if (parts.length < 5 ||
      parts[parts.length - 4] != '.phroura' ||
      parts[parts.length - 3] != 'uploads' ||
      !validUploadDay(parts[parts.length - 2]) ||
      !validUploadName(parts.last))
    throw ArgumentError('invalid upload path');
  final base = await uploadHome(sftp, home);
  final root = '$base/.phroura/uploads/';
  final tail = remotePath.startsWith(root) ? remotePath.substring(root.length).split('/') : <String>[];
  if (tail.length != 2 || !validUploadDay(tail[0]) || !validUploadName(tail[1])) {
    throw ArgumentError('invalid upload path');
  }
  // Do not traverse a substituted uploads/day symlink on deletion.
  for (final dir in ['$base/.phroura', '$base/.phroura/uploads', '$root${tail[0]}']) {
    final type = await sftp.lstat(dir);
    if (type == null) return;
    if (type != UploadEntry.directory) throw ArgumentError('invalid upload directory');
  }
  final entry = await sftp.lstat(remotePath);
  if (entry == null) return;
  if (entry != UploadEntry.file) throw ArgumentError('invalid upload file');
  await sftp.remove(remotePath);
}

/// Internal implementation; the transport belongs to the Link, never the task.
class SftpUpload implements Upload {
  SftpUpload({
    required this.localPath,
    required this.name,
    required this.day,
    required this.sftp,
    required this.home,
    required Future<LinkFailure> disconnected,
    required this.log,
    this.timeout = const Duration(seconds: 15),
  }) {
    disconnected.then((e) => _abort(e), onError: (Object _) => _abort(const LinkFailure('connection lost')));
    scheduleMicrotask(_run);
  }
  final String localPath, name, day;
  final Future<UploadSftp> Function() sftp;
  final String? home;
  final Duration timeout;
  final void Function(String, Map<String, Object?>) log;
  final _progress = StreamController<int>.broadcast();
  final _result = Completer<String>();
  final _stops = StreamController<Object>.broadcast(sync: true);
  final _finished = Completer<void>();
  bool _ended = false;
  Object? _reason;
  UploadSftp? _sftp;
  UploadFile? _remote;
  String? _path;
  int _written = 0;
  @override
  Stream<int> get progress => _progress.stream;
  @override
  Future<String> get result => _result.future;
  void _abort(Object error) {
    if (_ended || _reason != null) return;
    _reason = error;
    _stops.add(error);
  }

  @override
  Future<void> cancel() {
    _abort(const UploadCancelled());
    return _finished.future;
  }

  void _check() {
    if (_reason != null) throw _reason!;
  }

  Future<T> _step<T>(Future<T> action) async {
    final stopped = Completer<T>();
    final sub = _stops.stream.listen((e) {
      if (!stopped.isCompleted) stopped.completeError(e);
    });
    final work = Future.any<T>([action.timeout(timeout), stopped.future]);
    if (_reason != null) stopped.completeError(_reason!);
    try {
      return await work;
    } finally {
      await sub.cancel();
    }
  }

  Future<void> _cleanup(UploadFile file, String path, {required bool remove}) async {
    try {
      await file.close().timeout(timeout);
    } catch (_) {}
    if (remove) {
      try {
        await _sftp?.remove(path).timeout(timeout);
      } catch (_) {}
    }
  }

  Future<void> _run() async {
    RandomAccessFile? local;
    Object? failure;
    final watch = Stopwatch()..start();
    var lastProgress = 0;
    try {
      if (!validUploadDay(day) || !validUploadName(name)) throw ArgumentError('invalid upload name or day');
      _check();
      local = await File(localPath).open();
      final size = await local.length();
      log('upload.start', {'size': size});
      final client = await _step(sftp());
      _sftp = client;
      final root = await _step(uploadHome(client, home));
      final dir = '$root/.phroura/uploads/$day';
      for (final path in ['$root/.phroura', '$root/.phroura/uploads', dir]) {
        final entry = await _step(client.lstat(path));
        if (entry == null) {
          try {
            await _step(client.mkdir(path));
          } catch (_) {
            _check();
            if (await _step(client.lstat(path)) != UploadEntry.directory) rethrow;
          }
        } else if (entry != UploadEntry.directory) {
          throw const LinkFailure('invalid upload directory');
        }
      }
      final dot = name.lastIndexOf('.');
      final ext = dot > 0 ? name.substring(dot) : '';
      final base = ext.isEmpty ? name : name.substring(0, dot);
      for (var suffix = 0; suffix <= 1000; suffix++) {
        final path = '$dir/${suffix == 0 ? name : '$base-$suffix$ext'}';
        if (await _step(client.lstat(path)) != null) continue;
        try {
          final opening = client.createExclusive(path).then((file) {
            if (_ended) {
              unawaited(_cleanup(file, path, remove: _reason is UploadCancelled));
            } else {
              _remote = file;
              _path = path;
            }
            return file;
          });
          await _step(opening);
          break;
        } on UploadConflict {
          continue;
        }
      }
      if (_remote == null) throw const LinkFailure('upload names exhausted');
      while (true) {
        _check();
        final bytes = await local.read(uploadBlock);
        if (bytes.isEmpty) break;
        await _step(_remote!.write(bytes, _written));
        _written += bytes.length;
        if (watch.elapsedMilliseconds - lastProgress >= 100) {
          _progress.add(_written);
          lastProgress = watch.elapsedMilliseconds;
        }
      }
      await _step(_remote!.close());
      _check();
    } catch (e) {
      failure = _reason ?? (e is ArgumentError || e is LinkFailure ? e : const LinkFailure('upload failed'));
    } finally {
      _ended = true;
      try {
        await local?.close();
      } catch (_) {}
      if (failure != null && _remote != null) {
        await _cleanup(_remote!, _path!, remove: failure is UploadCancelled);
      }
      _progress.add(_written);
      unawaited(_progress.close());
      log('upload.end', {
        'size': _written,
        'result': failure == null
            ? 'done'
            : failure is UploadCancelled
            ? 'cancelled'
            : 'failed',
      });
      if (failure == null) {
        _result.complete(_path!);
      } else {
        _result.completeError(failure);
      }
      unawaited(_stops.close());
      _finished.complete();
    }
  }
}
