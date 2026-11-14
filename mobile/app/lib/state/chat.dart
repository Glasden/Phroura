import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

// Track B (the chat page, DESIGN-mobile §5) owns this file and may reshape it.

/// Why a message was not sent (protocol §6.20 `reason`), or null when it was.
@immutable
class ChatSendResult {
  const ChatSendResult.sent() : sent = true, reason = null, pasted = false;
  const ChatSendResult.notSent(this.reason, {this.pasted = false}) : sent = false;

  final bool sent;
  final String? reason;

  /// Something was pasted into the agent's input and Enter not pressed.
  final bool pasted;
}

/// A session's conversation, opened while its page is.
abstract class ChatHandle implements Listenable {
  /// The rows so far, in order (protocol §6.13), accumulated by
  /// [ChatState.apply]; earlier rows from [loadOlder] go in front.
  ChatState get state;

  /// The transcript could not be read (§5.6).
  Object? get error;

  /// Rows before the first one are still on the server (chat.history).
  bool get hasOlder;

  /// [loadOlder] is under way.
  bool get loadingOlder;

  /// Asks for the rows before the first one; listeners hear when they came.
  void loadOlder();

  /// A picture a tool result carried, or a user message's when [toolId] is
  /// null (protocol §6.17): its bytes, or null when it cannot be had.
  Future<Uint8List?> image({required int offset, String? toolId, required int index});

  /// Sends [text] as the user's next message (protocol §6.20 chat.send).
  Future<ChatSendResult> send(String text);

  /// Interrupts the running turn (chat.interrupt).
  Future<ChatSendResult> interrupt();

  /// A subagent's own transcript, read-only (protocol §6.13, ADR-0044), or
  /// null when it cannot be opened. Close it like this one.
  ChatHandle? openAgent(String agentId);

  void close();
}

/// Conversations, by session.
abstract class ChatSource {
  ChatHandle open(String sessionId);
}
