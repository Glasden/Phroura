import 'dart:typed_data';

/// On the phone the foreground service runs in a Flutter engine of its own:
/// the link isolate's messages reach the interface across isolate groups, and
/// the interface's reach the service over a platform channel. Neither carries
/// records, enums, DateTime or other objects (SendPort.send throws
/// ArgumentError), while a test's isolates share one group and let them
/// through. [checkWire] throws the same way, so a test's wire is as strict as
/// the phone's. Only the type and the depth are told: values can be server text.
void checkWire(Object? message) {
  final problem = _problem(message, 0);
  if (problem != null) throw ArgumentError(problem);
}

String? _problem(Object? v, int depth) {
  switch (v) {
    case null || bool() || num() || String() || TypedData():
      return null;
    case List():
      for (final item in v) {
        if (_problem(item, depth + 1) case final p?) return p;
      }
      return null;
    case Map():
      for (final e in v.entries) {
        if (_problem(e.key, depth + 1) ?? _problem(e.value, depth + 1) case final p?) return p;
      }
      return null;
    default:
      return 'a ${v.runtimeType} at depth $depth cannot cross to another isolate group';
  }
}
