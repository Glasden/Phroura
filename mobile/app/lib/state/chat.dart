import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

// Track B (the chat page, DESIGN-mobile §5) owns this file and may reshape it.

/// A session's conversation, opened while its page is.
abstract class ChatHandle implements Listenable {
  /// The rows so far, in order (protocol §6.13), accumulated by
  /// [ChatState.apply].
  ChatState get state;

  /// The transcript could not be read (§5.6).
  Object? get error;

  void close();
}

/// Conversations, by session.
abstract class ChatSource {
  ChatHandle open(String sessionId);
}
