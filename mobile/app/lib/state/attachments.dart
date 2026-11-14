import 'package:flutter/foundation.dart';

/// Where an attachment comes from (ADR-0055 §2).
enum AttachSource { camera, photos, files }

/// A file the phone holds and will upload: the app's own copy in its cache,
/// made from what the user chose (ADR-0055 §2, §3).
@immutable
class LocalFile {
  const LocalFile({required this.path, required this.name, required this.size});

  /// The app's copy. The attachment deletes it when it goes.
  final String path;

  /// Its name on the server: the chosen one made safe, `.jpg` for what the
  /// camera and the photos gave (they are re-encoded).
  final String name;

  /// Bytes.
  final int size;

  /// The server pastes it as a picture (protocol §6.20 step 5).
  bool get image => isImageName(name);

  @override
  bool operator ==(Object other) =>
      other is LocalFile && other.path == path && other.name == name && other.size == size;

  @override
  int get hashCode => Object.hash(path, name, size);
}

/// Names serve pastes as pictures: png, jpg, jpeg, gif, webp, in any case.
bool isImageName(String name) => _imageName.hasMatch(name);
final _imageName = RegExp(r'\.(png|jpe?g|gif|webp)$', caseSensitive: false);

/// Nothing came of a pick.
class PickFailure implements Exception {
  const PickFailure(this.reason);

  /// `unavailable`: the system screen could not open (no camera app, say).
  /// `unreadable`: what was chosen could not be read, copied or decoded.
  final String reason;

  @override
  String toString() => 'PickFailure($reason)';
}

/// The system's own screens for choosing files (ADR-0055 §2).
abstract class Picker {
  /// What the user chose, at most [limit] files, already copied into the
  /// app's cache (the camera's and the photos' re-encoded, §3); empty when
  /// they backed out. Throws [PickFailure].
  Future<List<LocalFile>> pick(AttachSource source, {required int limit});
}

/// No screens to choose from: every pick fails as unavailable.
class NoPicker implements Picker {
  const NoPicker();

  @override
  Future<List<LocalFile>> pick(AttachSource source, {required int limit}) async =>
      throw const PickFailure('unavailable');
}

enum AttachPhase { uploading, done, failed }

/// One file in the input, and how its upload goes.
@immutable
class Attachment {
  const Attachment({
    required this.id,
    required this.file,
    this.phase = AttachPhase.uploading,
    this.uploaded = 0,
    this.remote,
  });

  /// Unique within its list.
  final String id;
  final LocalFile file;
  final AttachPhase phase;

  /// Bytes on the server so far.
  final int uploaded;

  /// The server's absolute path, once [AttachPhase.done].
  final String? remote;

  /// 0 to 1.
  double get progress {
    if (phase == AttachPhase.done) return 1;
    if (file.size <= 0) return 0;
    return (uploaded / file.size).clamp(0.0, 1.0);
  }

  Attachment copyWith({AttachPhase? phase, int? uploaded, String? remote}) => Attachment(
    id: id,
    file: file,
    phase: phase ?? this.phase,
    uploaded: uploaded ?? this.uploaded,
    remote: remote ?? this.remote,
  );

  @override
  bool operator ==(Object other) =>
      other is Attachment &&
      other.id == id &&
      other.file == file &&
      other.phase == phase &&
      other.uploaded == uploaded &&
      other.remote == remote;

  @override
  int get hashCode => Object.hash(id, file, phase, uploaded, remote);
}

/// The files in one conversation's input, in the order added (ADR-0055 §4).
/// Each uploads as soon as it is added.
abstract class Attachments implements ValueListenable<List<Attachment>> {
  /// The most one message carries (ADR-0025).
  static const max = 20;

  /// Puts [files] after the others and starts uploading each. Files past
  /// [max] are not taken, and their copies are deleted. How many it took.
  int add(List<LocalFile> files);

  /// Uploads a failed one again.
  void retry(String id);

  /// Takes one out: stops its upload and removes what reached the server,
  /// or removes the uploaded file from the server; deletes the phone's copy.
  void remove(String id);

  /// The server paths, in order, once every attachment is uploaded; null
  /// while one is still going or has failed. Empty when there are none.
  List<String>? get ready;

  /// A message carried [paths]: forgets those attachments and deletes the
  /// phone's copies. The server's files stay: the agent reads them, and the
  /// transcript points at them.
  void sent(List<String> paths);

  /// The page went: stops the uploads, removes from the server what was
  /// not sent, deletes the copies.
  void dispose();
}

/// [Attachments.ready] of [list].
List<String>? readyPaths(List<Attachment> list) {
  final paths = <String>[];
  for (final a in list) {
    final remote = a.remote;
    if (a.phase != AttachPhase.done || remote == null) return null;
    paths.add(remote);
  }
  return paths;
}

/// Where there is no input (a subagent's transcript, a conversation that
/// cannot be had): always empty, takes nothing.
class NoAttachments extends ValueNotifier<List<Attachment>> implements Attachments {
  NoAttachments() : super(const []);

  @override
  int add(List<LocalFile> files) => 0;

  @override
  void retry(String id) {}

  @override
  void remove(String id) {}

  @override
  List<String>? get ready => const [];

  @override
  void sent(List<String> paths) {}
}
