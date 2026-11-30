import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

/// What the live sources read and ask (ADR-0053 §4). On the phone the
/// connection lives in the foreground service and this is its other end in
/// the interface's isolate; tests put a Link in the same isolate, or a fake.
///
/// Requests made while the link is down fail with core's [LinkFailure]; an
/// error the server returned is core's [RpcError].
abstract class Backend {
  /// The link: phase, retries, the last hello (`LinkStatus.hello`: the
  /// server's user, home and helper version).
  ValueListenable<LinkStatus> get status;

  /// The last tmux snapshot (protocol §6.5), kept while the link is down;
  /// null before the first.
  ValueListenable<TmuxSnapshot?> get snapshot;

  /// The turn summaries by pane id (protocol §6.22), kept while the link is
  /// down. A pane's entry counts only while its `path` is the pane's
  /// transcriptPath in [snapshot].
  ValueListenable<Map<String, PaneTurns>> get turns;

  /// turns.subscribe's `steps`: every step of the running turns while the
  /// app is in front, only turn-level changes behind it.
  void setSteps(bool on);

  Upload upload({required String localPath, required String name, required String day});
  Future<void> removeUpload(String remotePath);

  Future<ChatPromptResult> chatPrompt(ChatPromptParams params);
  Future<ChatReadyResult> chatReady(ChatReadyParams params);
  Future<ChatSendResult> chatSend(ChatSendParams params);
  Future<ChatModelResult> chatModel(ChatModelParams params);
  Future<ChatModelsResult> liveModels(ChatModelsParams params);
  Future<ChatActionResult> chatInterrupt(ChatInterruptParams params);
  Future<ChatActionResult> chatSendNow(ChatSendNowParams params);
  Future<ChatWithdrawResult> chatWithdraw(ChatWithdrawParams params);
  Future<ChatActionResult> chatKeys(ChatKeysParams params);
  Future<ChatSendResult> chatFill(ChatFillParams params);

  /// Agent conversations (protocol §6.7), for the projects' history and the
  /// rows' titles.
  Future<List<SessionRecord>> sessionsList(SessionsListParams params);

  /// Search persisted conversations (protocol §6.28).
  Future<SessionsSearchResult> sessionsSearch(SessionsSearchParams params);

  Future<LaunchGetResult> launchGet();
  Future<LaunchStartResult> launchStart(LaunchStartParams params);
  Future<void> tmuxKillSession(TmuxKillSessionParams params);

  /// Opens a transcript (protocol §6.13). It resubscribes by itself after a
  /// reconnect, from where it was.
  BackendChat openChat({
    required String agent,
    String path = '',
    int maxRows = 200,
    String? session,
    String? agentSessionId,
  });

  /// Sessions whose notification the user tapped (tmux session names): the
  /// interface opens that conversation.
  Stream<String> get opened;
}

/// A server's quick shell (protocol §6.41) over the same connection as Chat.
abstract interface class ShellBackend implements Backend {
  Stream<ShellJobEvent> get shellJobs;
  Future<ShellRunResult> shellRun(ShellRunParams params);
  Future<void> shellCancel(ShellJobParams params);
  Future<ShellForwardResult> shellForward(ShellJobParams params);
  Future<ShellCompleteResult> shellComplete(ShellCompleteParams params);
  Future<ChatFilesResult> chatFiles(ChatFilesParams params);
}

/// An open transcript.
abstract class BackendChat {
  /// Each chat.rows as it came, not merged; a subscription that failed is an
  /// error event.
  Stream<ChatUpdate> get updates;

  /// Rows before [before] or from [after] onward (chat.history). Supply exactly one cursor.
  Future<ChatHistoryPage> history({int? before, int? after, int maxRows = 200});

  Future<ChatSearchResult> search({
    required String text,
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  });

  /// A picture of the transcript (chat.image), its chunks put together; null
  /// when it cannot be had.
  Future<ChatImage?> image({required int offset, String? toolId, required int index});

  /// Reads the catalog for this subscription and the named tmux session (§6.16).
  Future<ChatModelsResult> models({required String session});

  Future<void> close();
}

/// Small values the phone keeps (projects, unread marks), as strings by key.
/// The live one is the app's private preferences; tests keep a map.
abstract class PhoneStorage {
  Future<String?> read(String key);

  /// Null removes the key.
  Future<void> write(String key, String? value);
}

/// [PhoneStorage] in memory.
class MemoryStorage implements PhoneStorage {
  MemoryStorage([Map<String, String>? values]) : values = values ?? {};
  final Map<String, String> values;

  @override
  Future<String?> read(String key) async => values[key];

  @override
  Future<void> write(String key, String? value) async {
    if (value == null) {
      values.remove(key);
    } else {
      values[key] = value;
    }
  }
}
