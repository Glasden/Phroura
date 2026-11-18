import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import 'attachments.dart';
import 'model.dart';
import 'prompt.dart' show Sent;

export 'attachments.dart';
export 'model.dart';

export 'prompt.dart' show NotSent, Sent;

/// A session's conversation, opened while its page is.
abstract class ChatHandle implements Listenable {
  /// The rows so far, in order (protocol §6.13), accumulated by
  /// [ChatState.apply]; earlier rows from [loadOlder] go in front.
  ChatState get state;

  /// The transcript could not be read (§5.6).
  Object? get error;

  /// The first rows are on their way: what was asked for has not answered
  /// yet. An empty [state] says nothing then, not that the conversation is
  /// empty (DESIGN-mobile §5.2, §5.6).
  bool get opening;

  /// Rows before the first one are still on the server (chat.history).
  bool get hasOlder;

  /// [loadOlder] is under way.
  bool get loadingOlder;

  /// The last [loadOlder] failed. What was there stays; the next
  /// [loadOlder] tries again.
  Object? get olderError;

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

  /// What this agent's picker offers (ADR-0056): Claude's fixed table
  /// ([claudeCatalog]), or Codex's catalog read now (protocol §6.16
  /// chat.models). [ModelCatalog.empty] for a read-only transcript, an agent
  /// with no picker, or a catalog that cannot be read.
  Future<ModelCatalog> models();

  /// Asks the server to switch the agent's model or level (protocol §6.23
  /// chat.model): sent with the command that went, or why not.
  Future<ModelSent> switchModel(ModelChange change);

  /// A subagent's own transcript, read-only (protocol §6.13, ADR-0044), or
  /// null when it cannot be opened. Close it like this one.
  ChatHandle? openAgent(String agentId);

  void close();
}

/// Conversations, by session.
abstract class ChatSource {
  ChatHandle open(String sessionId);
}
