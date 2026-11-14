import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import 'attachments.dart';
import 'prompt.dart' show Sent;

export 'attachments.dart';

export 'prompt.dart' show NotSent, Sent;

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

  /// The files in the input (ADR-0055): each uploads as soon as it is
  /// added. Empty and inert for a read-only transcript.
  Attachments get attachments;

  /// Sends [text] as the user's next message, with the uploaded
  /// [attachments] (server paths, pasted before the words) (protocol §6.20
  /// chat.send): sent, or why not, as the waiting-for-you panel reads it.
  /// The text may be empty when there are attachments.
  Future<Sent> send(String text, {List<String> attachments = const []});

  /// Interrupts the running turn (chat.interrupt).
  Future<Sent> interrupt();

  /// A subagent's own transcript, read-only (protocol §6.13, ADR-0044), or
  /// null when it cannot be opened. Close it like this one.
  ChatHandle? openAgent(String agentId);

  void close();
}

/// Conversations, by session.
abstract class ChatSource {
  ChatHandle open(String sessionId);
}
