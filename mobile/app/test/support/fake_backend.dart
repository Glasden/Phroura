import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura_core/phroura_core.dart';

class FakeBackend implements Backend {
  @override
  final ValueNotifier<LinkStatus> status = ValueNotifier(const LinkStatus(phase: LinkPhase.online));
  @override
  final ValueNotifier<TmuxSnapshot?> snapshot = ValueNotifier<TmuxSnapshot?>(null);
  @override
  final ValueNotifier<Map<String, PaneTurns>> turns = ValueNotifier<Map<String, PaneTurns>>({});
  final calls = <String>[];
  final promptRequests = <ChatPromptParams>[];
  final sendRequests = <ChatSendParams>[];
  final modelRequests = <ChatModelParams>[];
  final liveModelRequests = <ChatModelsParams>[];
  final interruptRequests = <ChatInterruptParams>[];
  final sendNowRequests = <ChatSendNowParams>[];
  final withdrawRequests = <ChatWithdrawParams>[];
  Future<ChatModelsResult> Function(ChatModelsParams)? onLiveModels;
  @override
  Future<ChatModelsResult> liveModels(ChatModelsParams p) async {
    liveModelRequests.add(p);
    return await onLiveModels?.call(p) ?? const ChatModelsResult();
  }

  final keysRequests = <ChatKeysParams>[];
  final fillRequests = <ChatFillParams>[];
  final listRequests = <SessionsListParams>[];
  final sessionsSearchRequests = <SessionsSearchParams>[];
  final launchRequests = <LaunchStartParams>[];
  final killRequests = <TmuxKillSessionParams>[];
  Future<LaunchGetResult> Function()? onLaunchGet;
  Future<LaunchStartResult> Function(LaunchStartParams)? onLaunchStart;
  Future<void> Function(TmuxKillSessionParams)? onKill;
  final feeds = <FakeBackendChat>[];
  Future<ChatPromptResult> Function(ChatPromptParams)? onPrompt;
  Future<ChatSendResult> Function(ChatSendParams)? onSend;
  Future<ChatModelResult> Function(ChatModelParams)? onModel;
  Future<ChatActionResult> Function(ChatKeysParams)? onKeys;
  Future<ChatSendResult> Function(ChatFillParams)? onFill;
  Future<ChatActionResult> Function(ChatInterruptParams)? onInterrupt;
  Future<ChatActionResult> Function(ChatSendNowParams)? onSendNow;
  Future<ChatWithdrawResult> Function(ChatWithdrawParams)? onWithdraw;
  Future<List<SessionRecord>> Function(SessionsListParams)? onList;
  Future<SessionsSearchResult> Function(SessionsSearchParams)? onSessionsSearch;
  void Function(FakeBackendChat)? onOpen;
  final uploads = <FakeUpload>[];
  final removedUploads = <String>[];
  Future<void> Function(String)? onRemoveUpload;
  @override
  Upload upload({required String localPath, required String name, required String day}) {
    final upload = FakeUpload(localPath, name, day);
    uploads.add(upload);
    return upload;
  }

  @override
  Future<void> removeUpload(String remotePath) async {
    removedUploads.add(remotePath);
    await onRemoveUpload?.call(remotePath);
  }

  @override
  Stream<String> get opened => const Stream.empty();
  @override
  void setSteps(bool on) => calls.add('steps:$on');
  @override
  Future<ChatPromptResult> chatPrompt(ChatPromptParams params) async {
    calls.add('prompt');
    promptRequests.add(params);
    return onPrompt == null ? const ChatPromptResult() : await onPrompt!(params);
  }

  @override
  Future<ChatReadyResult> chatReady(ChatReadyParams params) async => const ChatReadyResult();
  @override
  Future<ChatSendResult> chatSend(ChatSendParams params) async {
    calls.add('send');
    sendRequests.add(params);
    return onSend == null ? const ChatSendResult(sent: true) : await onSend!(params);
  }

  @override
  Future<ChatModelResult> chatModel(ChatModelParams params) async {
    calls.add('model');
    modelRequests.add(params);
    return onModel == null ? const ChatModelResult(sent: true, command: '/effort high') : await onModel!(params);
  }

  @override
  Future<ChatActionResult> chatKeys(ChatKeysParams params) async {
    calls.add('keys');
    keysRequests.add(params);
    return onKeys == null ? const ChatActionResult(sent: true) : await onKeys!(params);
  }

  @override
  Future<ChatSendResult> chatFill(ChatFillParams params) async {
    calls.add('fill');
    fillRequests.add(params);
    return onFill == null ? const ChatSendResult(sent: true) : await onFill!(params);
  }

  @override
  Future<ChatActionResult> chatInterrupt(ChatInterruptParams params) async {
    calls.add('interrupt');
    interruptRequests.add(params);
    return onInterrupt == null ? const ChatActionResult(sent: true) : await onInterrupt!(params);
  }

  @override
  Future<ChatActionResult> chatSendNow(ChatSendNowParams params) async {
    calls.add('sendNow');
    sendNowRequests.add(params);
    return await onSendNow?.call(params) ?? const ChatActionResult(sent: true);
  }

  @override
  Future<ChatWithdrawResult> chatWithdraw(ChatWithdrawParams params) async {
    calls.add('withdraw');
    withdrawRequests.add(params);
    return await onWithdraw?.call(params) ?? const ChatWithdrawResult(reason: 'empty');
  }

  @override
  Future<List<SessionRecord>> sessionsList(SessionsListParams params) async {
    calls.add('list');
    listRequests.add(params);
    return onList == null ? [] : await onList!(params);
  }

  @override
  Future<SessionsSearchResult> sessionsSearch(SessionsSearchParams params) async {
    sessionsSearchRequests.add(params);
    return onSessionsSearch == null ? const SessionsSearchResult() : await onSessionsSearch!(params);
  }

  @override
  Future<LaunchGetResult> launchGet() async {
    calls.add('launch.get');
    return onLaunchGet == null ? const LaunchGetResult() : await onLaunchGet!();
  }

  @override
  Future<LaunchStartResult> launchStart(LaunchStartParams params) async {
    calls.add('launch.start');
    launchRequests.add(params);
    return onLaunchStart == null ? const LaunchStartResult(name: 'ph-new-1') : await onLaunchStart!(params);
  }

  @override
  Future<void> tmuxKillSession(TmuxKillSessionParams params) async {
    calls.add('kill');
    killRequests.add(params);
    await onKill?.call(params);
  }

  @override
  BackendChat openChat({
    required String agent,
    String path = '',
    int maxRows = 200,
    String? session,
    String? agentSessionId,
  }) {
    calls.add('open:${agentSessionId ?? path}');
    final feed = FakeBackendChat(agent, path, maxRows, session: session, agentSessionId: agentSessionId);
    feeds.add(feed);
    // A real feed delivers its first update after the caller subscribed.
    scheduleMicrotask(() => onOpen?.call(feed));
    return feed;
  }

  void dispose() {
    status.dispose();
    snapshot.dispose();
    turns.dispose();
    for (final feed in feeds) {
      unawaited(feed.close());
    }
  }
}

class FakeBackendChat implements BackendChat {
  FakeBackendChat(this.agent, this.path, this.maxRows, {this.session, this.agentSessionId});
  final String agent, path;
  final int maxRows;
  final String? session, agentSessionId;
  final controller = StreamController<ChatUpdate>.broadcast(sync: true);
  final before = <int>[];
  final after = <int>[];
  final searchRequests = <(String, SearchScope, int?)>[];
  final imageRequests = <(int, String?, int)>[];
  Future<ChatHistoryPage> Function(int)? onHistory;
  Future<ChatHistoryPage> Function(int after)? onHistoryAfter;
  Future<ChatSearchResult> Function(String text, SearchScope scope, int? before)? onSearch;
  final modelSessions = <String>[];
  Future<ChatModelsResult> Function(String)? onModels;
  ChatImage? picture;
  bool closed = false;
  @override
  Stream<ChatUpdate> get updates => controller.stream;
  void add(ChatUpdate update) => controller.add(update);
  @override
  Future<ChatHistoryPage> history({int? before, int? after, int maxRows = 200}) async {
    if ((before == null) == (after == null)) throw ArgumentError('exactly one of before or after is required');
    if (after != null) {
      this.after.add(after);
      return onHistoryAfter == null ? ChatHistoryPage(start: after, end: after) : await onHistoryAfter!(after);
    }
    final cursor = before!;
    this.before.add(cursor);
    return onHistory == null ? const ChatHistoryPage() : await onHistory!(cursor);
  }

  @override
  Future<ChatSearchResult> search({
    required String text,
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async {
    searchRequests.add((text, scope, before));
    return onSearch == null ? const ChatSearchResult() : await onSearch!(text, scope, before);
  }

  @override
  Future<ChatImage?> image({required int offset, String? toolId, required int index}) async {
    imageRequests.add((offset, toolId, index));
    return picture;
  }

  @override
  Future<ChatModelsResult> models({required String session}) async {
    modelSessions.add(session);
    return onModels == null ? const ChatModelsResult() : await onModels!(session);
  }

  @override
  Future<void> close() async {
    if (closed) return;
    closed = true;
    await controller.close();
  }
}

final epoch = DateTime.utc(2026, 11, 14, 12);
TmuxSession testSession({
  String id = r'$1',
  String name = 'ph-test-1',
  String path = '/home/u/app',
  String? state = 'idle',
  String? waiting,
  String? steer,
  String? transcript = '/records/main.jsonl',
  String? sessionId = 'conversation',
  int pid = 10,
  String kind = 'claude',
  bool agent = true,
  DateTime? created,
  JsonMap? spawn,
  int attached = 0,
  List<TmuxWindow>? windows,
}) => TmuxSession(
  id: id,
  name: name,
  path: path,
  created: created ?? epoch.subtract(const Duration(days: 1)),
  spawn: spawn,
  attached: attached,
  windows:
      windows ??
      [
        TmuxWindow(
          active: true,
          panes: [
            TmuxPane(
              id: '%$id',
              active: true,
              cwd: path,
              agent: agent
                  ? PaneAgent(
                      kind: kind,
                      pid: pid,
                      state: state,
                      waiting: waiting,
                      steer: steer,
                      sessionId: sessionId,
                      transcriptPath: transcript,
                    )
                  : null,
            ),
          ],
        ),
      ],
);

PaneTurns testTurns(
  List<TurnSummary> turns, {
  String id = r'$1',
  String path = '/records/main.jsonl',
  DateTime? lastAt,
}) => PaneTurns(pane: '%$id', path: path, agent: 'claude', turns: turns, lastAt: lastAt);

Future<void> flush() async {
  for (var i = 0; i < 3; i++) {
    await Future<void>.delayed(Duration.zero);
  }
}

class FakeUpload implements Upload {
  FakeUpload(this.localPath, this.name, this.day);
  final String localPath, name, day;
  final controller = StreamController<int>.broadcast();
  final completer = Completer<String>();
  bool cancelled = false;
  @override
  Stream<int> get progress => controller.stream;
  @override
  Future<String> get result => completer.future;
  void finish(String path) {
    completer.complete(path);
    unawaited(controller.close());
  }

  void fail() {
    completer.completeError(const LinkFailure('connection lost'));
    unawaited(controller.close());
  }

  @override
  Future<void> cancel() async {
    cancelled = true;
    if (!completer.isCompleted) completer.completeError(const UploadCancelled());
    unawaited(controller.close());
  }
}
