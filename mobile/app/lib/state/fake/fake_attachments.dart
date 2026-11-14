import 'dart:async';

import 'package:flutter/foundation.dart';

import '../attachments.dart';

/// Attachments that upload when told to (or after [uploadTime]), for the
/// tests and the demo. The server paths are made up.
class FakeAttachments extends ValueNotifier<List<Attachment>> implements Attachments {
  FakeAttachments({this.uploadTime}) : super(const []);

  /// Each upload finishes after this; null holds them until [finish].
  final Duration? uploadTime;

  /// What the page did, for the tests.
  final removed = <String>[], retried = <String>[];
  final sentPaths = <List<String>>[];
  bool disposed = false;

  int _next = 0;
  final _timers = <String, Timer>{};

  @override
  int add(List<LocalFile> files) {
    final room = Attachments.max - value.length;
    final taken = files.take(room < 0 ? 0 : room).toList();
    final added = [for (final f in taken) Attachment(id: 'a${_next++}', file: f)];
    value = [...value, ...added];
    for (final a in added) {
      _schedule(a.id);
    }
    return taken.length;
  }

  void _schedule(String id) {
    final time = uploadTime;
    if (time != null) _timers[id] = Timer(time, () => finish(id));
  }

  /// Puts [list] in as it is: the screenshots' states.
  void set(List<Attachment> list) => value = list;

  /// [id]'s upload reached [bytes].
  void advance(String id, int bytes) => _update(id, (a) => a.copyWith(uploaded: bytes));

  void finish(String id) => _update(
    id,
    (a) => a.copyWith(
      phase: AttachPhase.done,
      uploaded: a.file.size,
      remote: '/home/u/.phroura/uploads/20261114/${a.file.name}',
    ),
  );

  void fail(String id) => _update(id, (a) => a.copyWith(phase: AttachPhase.failed));

  void _update(String id, Attachment Function(Attachment) change) {
    if (disposed) return;
    value = [for (final a in value) a.id == id ? change(a) : a];
  }

  @override
  void retry(String id) {
    retried.add(id);
    _update(id, (a) => a.copyWith(phase: AttachPhase.uploading, uploaded: 0));
    _schedule(id);
  }

  @override
  void remove(String id) {
    removed.add(id);
    _timers.remove(id)?.cancel();
    value = [
      for (final a in value)
        if (a.id != id) a,
    ];
  }

  @override
  List<String>? get ready => readyPaths(value);

  @override
  void sent(List<String> paths) {
    sentPaths.add(paths);
    value = [
      for (final a in value)
        if (!paths.contains(a.remote)) a,
    ];
  }

  @override
  void dispose() {
    if (disposed) return;
    disposed = true;
    for (final t in _timers.values) {
      t.cancel();
    }
    super.dispose();
  }
}

/// A picker that hands out what it was given.
class FakePicker implements Picker {
  FakePicker([Map<AttachSource, List<LocalFile>>? files]) : files = files ?? {};

  /// What each source gives; a missing source fails as [failure].
  final Map<AttachSource, List<LocalFile>> files;
  PickFailure failure = const PickFailure('unavailable');

  /// What was asked, for the tests.
  final asked = <(AttachSource, int)>[];

  @override
  Future<List<LocalFile>> pick(AttachSource source, {required int limit}) async {
    asked.add((source, limit));
    final given = files[source];
    if (given == null) throw failure;
    return given.take(limit).toList();
  }
}
