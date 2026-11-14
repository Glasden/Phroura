import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/attachments.dart';
import 'backend.dart';

/// Drafts own both the cached copy and the unsent remote file (ADR-0055 §4).
class LiveAttachments extends ValueNotifier<List<Attachment>> implements Attachments {
  LiveAttachments({required this.backend, DateTime Function()? now}) : now = now ?? DateTime.now, super(const []);
  final Backend backend;
  final DateTime Function() now;
  final _uploads = <String, Upload>{};
  final _hosts = <String, String?>{};
  final _subscriptions = <String, StreamSubscription<int>>{};
  bool _disposed = false;
  int _next = 0;
  @override
  List<String>? get ready => readyPaths(value);
  @override
  int add(List<LocalFile> files) {
    final room = _disposed ? 0 : Attachments.max - value.length;
    final accepted = files.take(room).map((file) => Attachment(id: '${++_next}', file: file)).toList();
    for (final file in files.skip(room)) {
      _delete(file);
    }
    if (accepted.isEmpty) return 0;
    value = List.unmodifiable([...value, ...accepted]);
    for (final a in accepted) {
      _start(a);
    }
    return accepted.length;
  }

  void _replace(Attachment a) {
    if (_disposed || !value.any((v) => v.id == a.id)) return;
    value = List.unmodifiable(value.map((v) => v.id == a.id ? a : v));
  }

  void _start(Attachment a) {
    final date = now();
    final day =
        '${date.year.toString().padLeft(4, '0')}${date.month.toString().padLeft(2, '0')}${date.day.toString().padLeft(2, '0')}';
    final hostKey = backend.status.value.hostKey;
    _hosts[a.id] = hostKey;
    try {
      final upload = backend.upload(localPath: a.file.path, name: a.file.name, day: day);
      _uploads[a.id] = upload;
      bool current() => !_disposed && identical(_uploads[a.id], upload) && value.any((v) => v.id == a.id);
      _subscriptions[a.id] = upload.progress.listen((bytes) {
        if (current()) _replace(a.copyWith(uploaded: bytes));
      });
      upload.result
          .then<void>(
            (path) {
              if (current()) {
                _replace(a.copyWith(phase: AttachPhase.done, uploaded: a.file.size, remote: path));
              } else {
                _removeRemote(path, hostKey);
              }
            },
            onError: (Object _) {
              if (current()) _replace(a.copyWith(phase: AttachPhase.failed));
            },
          )
          .whenComplete(() {
            if (identical(_uploads[a.id], upload)) {
              _uploads.remove(a.id);
              unawaited(_subscriptions.remove(a.id)?.cancel());
            }
          });
    } catch (_) {
      _replace(a.copyWith(phase: AttachPhase.failed));
    }
  }

  @override
  void retry(String id) {
    if (_disposed) return;
    final a = value.where((a) => a.id == id).firstOrNull;
    if (a == null || a.phase != AttachPhase.failed || _uploads.containsKey(id)) return;
    final next = Attachment(id: a.id, file: a.file);
    _replace(next);
    _start(next);
  }

  void _delete(LocalFile file) => unawaited(File(file.path).delete().then<void>((_) {}, onError: (Object _) {}));
  void _removeRemote(String path, String? hostKey) {
    // A server switch disposes the previous page after its new store appears.
    // Never remove an old draft's path on the newly connected server.
    if (backend.status.value.hostKey != hostKey) return;
    // A fake or a backend shutting down may throw before returning its Future.
    try {
      unawaited(backend.removeUpload(path).catchError((Object _) {}));
    } catch (_) {}
  }

  void _forget(Attachment a, {required bool sent}) {
    final upload = _uploads.remove(a.id);
    if (upload != null) unawaited(upload.cancel().catchError((Object _) {}));
    unawaited(_subscriptions.remove(a.id)?.cancel());
    final hostKey = _hosts.remove(a.id);
    if (!sent && a.remote != null) _removeRemote(a.remote!, hostKey);
    _delete(a.file);
  }

  @override
  void remove(String id) {
    if (_disposed) return;
    final a = value.where((a) => a.id == id).firstOrNull;
    if (a == null) return;
    value = List.unmodifiable(value.where((a) => a.id != id));
    _forget(a, sent: false);
  }

  @override
  void sent(List<String> paths) {
    if (_disposed) return;
    final removed = value.where((a) => a.remote != null && paths.contains(a.remote)).toList();
    value = List.unmodifiable(value.where((a) => !removed.contains(a)));
    for (final a in removed) {
      _forget(a, sent: true);
    }
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    for (final a in value) {
      _forget(a, sent: false);
    }
    super.dispose();
  }
}
