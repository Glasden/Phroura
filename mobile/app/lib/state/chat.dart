import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import 'attachments.dart';
import 'model.dart';
import 'models.dart' show AgentKind;
import 'prompt.dart' show NotSent, Sent;

export 'package:phroura_core/phroura_core.dart' show ChatQueue, ChatQueueItem;

export 'attachments.dart';
export 'model.dart';

export 'prompt.dart' show NotSent, Sent;

enum Steer { ready, restart, setup }

enum SendWhen { step, turn }

@immutable
class Withdrawal {
  const Withdrawal({required this.texts, required this.left, this.reason});

  /// The recovered messages, oldest first.
  final List<String> texts;

  /// Text remains in the TUI's input, usually the last recovered message.
  final bool left;
  final NotSent? reason;
}

/// A session's conversation, opened while its page is.
abstract class ChatHandle implements Listenable {
  /// The rows so far, in order (protocol §6.13), accumulated by
  /// [ChatState.apply]; earlier rows from [loadOlder] go in front.
  ChatState get state;

  /// The live subscription's state, unaffected while [windowed] shows a
  /// historical search stretch.
  ChatState get liveState;

  /// Identifies the current conversation: stays the same when an empty
  /// pre-record chat enters its first record in the same process (ADR-0062),
  /// and becomes a new object when switching to another conversation.
  Object get conversationKey;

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

  /// Whether the foreground agent takes the submit chords (protocol §6.5).
  /// Null when the helper does not say, for another agent, or for read-only chat.
  Steer? get steer;

  /// The TUI's undelivered messages (protocol §6.13), oldest first. Empty for
  /// read-only chat and cleared on conversation change, feed end or link loss.
  ChatQueue get queue;

  /// The prompt Claude offers in its input box, or the empty string.
  String get suggestion;

  /// Codex's current on-screen recap and the local time its text arrived.
  ChatRecap? get screenRecap;
  DateTime? get screenRecapAt;

  /// Sends [text] as the user's next message, with the uploaded
  /// [attachments] (server paths, pasted before the words) (protocol §6.20
  /// chat.send): sent, or why not, as the waiting-for-you panel reads it.
  /// The text may be empty when there are attachments.
  /// Use [when] to steer the running turn or, in Codex, queue a follow-up
  /// after it. Leave it null for an idle agent.
  Future<Sent> send(String text, {List<String> attachments = const [], SendWhen? when});

  /// Asks the TUI to deliver its queued messages now (chat.sendNow).
  Future<Sent> sendNow();

  /// Pulls back the messages the TUI can withdraw (chat.withdraw).
  Future<Withdrawal> withdraw();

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

  /// OpenCode's TUI holds a model selection its session lacks: sending waits
  /// until it is adopted ([ModelConflict.adopt]) or sent from the terminal.
  ModelConflict? get modelConflict;

  /// agy's current TUI mode, from the latest successful model read (§6.16).
  String? get mode;

  /// A subagent's own transcript, read-only (protocol §6.13, ADR-0044), or
  /// null when it cannot be opened. Close it like this one.
  ChatHandle? openAgent(String agentId);

  /// What the rows are a stretch of: another object when they become another
  /// stretch of the transcript (the stretch around a search hit, or back to
  /// the latest rows), and the lists center themselves anew (DESIGN-mobile
  /// §5.7).
  Object get epoch;

  /// The transcript can be searched (protocol §6.28): Claude, Codex and agy,
  /// once there is a record.
  bool get searchable;

  /// Searches the record (chat.search): matches newest first, from the end of
  /// its last complete record, or from [before]. Throws what the server says
  /// ([RpcError]: an old helper's method_not_found, unsupported, cancelled) or
  /// [LinkFailure].
  Future<ChatSearchResult> search(
    String text, {
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  });

  /// Makes sure the row [offset]/[index] is held: when it is not, the rows
  /// become the stretch around it, a page before it and a page from it
  /// (DESIGN-mobile §5.7), and [epoch] changes. False when that stretch could
  /// not be read; what was there stays.
  Future<bool> reveal(int offset, int index);

  /// The rows are such a stretch: they do not reach the latest ones.
  bool get windowed;

  /// [loadNewer] is under way, or failed (what was there stays).
  bool get loadingNewer;
  Object? get newerError;

  /// Asks for the rows after the stretch; once they reach the latest rows,
  /// the stretch joins them and [windowed] is false again, with [epoch] as
  /// it was.
  void loadNewer();

  /// Drops the stretch: the latest rows again, and another [epoch].
  void toLatest();

  void close();
}

/// A handle that cannot be searched and is never a stretch: read-only
/// placeholders.
mixin Unsearchable implements ChatHandle {
  @override
  ChatState get liveState => state;
  @override
  Object get conversationKey => this;
  @override
  Object get epoch => this;
  @override
  bool get searchable => false;
  @override
  Future<ChatSearchResult> search(
    String text, {
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async => throw const RpcError(4001, 'unsupported');
  @override
  Future<bool> reveal(int offset, int index) async => state.rows.any((r) => r.offset == offset && r.index == index);
  @override
  bool get windowed => false;
  @override
  bool get loadingNewer => false;
  @override
  Object? get newerError => null;
  @override
  void loadNewer() {}
  @override
  void toLatest() {}
}

/// Conversations, by session.
abstract class ChatSource {
  ChatHandle open(String sessionId);

  /// A conversation by its record alone, read-only: one no session has open
  /// (DESIGN-mobile §5.8), on [server] ([HistoryEntry.server]).
  ChatHandle openRecord({required AgentKind agent, required String path, String server = ''});
}

/// A conversation that cannot be opened (a record that cannot be read, a
/// session whose server is gone): it reads, sends and uploads nothing.
class UnavailableChat extends ChangeNotifier with Unsearchable implements ChatHandle {
  @override
  final state = ChatState();
  @override
  Object? get error => 'unavailable';
  @override
  bool get opening => false;
  @override
  bool get hasOlder => false;
  @override
  bool get loadingOlder => false;
  @override
  Object? get olderError => null;
  @override
  void loadOlder() {}
  @override
  Future<Uint8List?> image({required int offset, String? toolId, required int index}) async => null;
  @override
  Future<Sent> send(String text, {List<String> attachments = const [], SendWhen? when}) async =>
      const Sent.not(NotSent.other);
  @override
  Steer? get steer => null;
  @override
  ChatQueue get queue => const ChatQueue();
  @override
  String get suggestion => '';
  @override
  ChatRecap? get screenRecap => null;
  @override
  DateTime? get screenRecapAt => null;
  @override
  Future<Sent> sendNow() async => const Sent.not(NotSent.noAgent);
  @override
  Future<Withdrawal> withdraw() async => const Withdrawal(texts: [], left: false);
  @override
  final Attachments attachments = NoAttachments();
  @override
  Future<Sent> interrupt() async => const Sent.not(NotSent.other);
  @override
  Future<ModelCatalog> models() async => ModelCatalog.empty;
  @override
  Future<ModelSent> switchModel(ModelChange change) async => const ModelSent(Sent.not(NotSent.other));
  @override
  ModelConflict? get modelConflict => null;
  @override
  String? get mode => null;
  @override
  ChatHandle? openAgent(String agentId) => null;
  @override
  void close() {}
}
