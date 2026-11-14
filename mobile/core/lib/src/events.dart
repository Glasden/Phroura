import 'dart:async';
import 'dart:convert';
import 'dart:io';

abstract class EventSink {
  void add(String kind, [Map<String, Object?> data = const {}]);
}

/// Serial asynchronous writes; filesystem/encoding errors never escape add().
/// flush/close drain queued work and also swallow I/O failures. dropped counts
/// failures and queue overflow, allowing callers to surface logging health.
class FileEventSink implements EventSink {
  FileEventSink(this.path, {this.maxBytes = 4 << 20});
  final String path;
  final int maxBytes;
  Future<void> _tail = Future.value();
  bool _closed = false;
  int _queued = 0;
  int dropped = 0;

  @override
  void add(String kind, [Map<String, Object?> data = const {}]) {
    if (_closed) return;
    if (_queued >= 4096) {
      dropped++;
      return;
    }
    try {
      final now = DateTime.now().toUtc();
      final stamp = DateTime.fromMillisecondsSinceEpoch(
        now.millisecondsSinceEpoch,
        isUtc: true,
      ).toIso8601String();
      final bytes = utf8.encode(
        '${jsonEncode({...data, 't': stamp, 'kind': kind})}\n',
      );
      _queued++;
      _tail = _tail
          .then((_) async {
            final file = File(path);
            await file.parent.create(recursive: true);
            if (await file.exists() &&
                await file.length() + bytes.length > maxBytes) {
              final old = File('$path.1');
              if (await old.exists()) await old.delete();
              await file.rename(old.path);
            }
            await file.writeAsBytes(bytes, mode: FileMode.append, flush: true);
          })
          .catchError((Object _) {
            dropped++;
          })
          .whenComplete(() {
            _queued--;
          });
    } catch (_) {
      dropped++;
    }
  }

  Future<void> flush() => _tail;
  Future<void> close() {
    _closed = true;
    return flush();
  }
}
