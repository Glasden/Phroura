import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/rendering.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../glass/controls.dart';
import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/chat.dart';
import '../../state/models.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../prompt/prompt_panel.dart';
import 'agent_page.dart';
import 'composer.dart';
import 'conversation.dart';
import 'follow_list.dart';
import 'format.dart';
import 'scope.dart';
import 'steps.dart';
import 'turns.dart';

/// The conversation and its steps, the two sides of one switch
/// (DESIGN-mobile §5, canvas D2, D3, F row), over a session's chat or a
/// subagent's record.
class ChatView extends StatefulWidget {
  const ChatView({
    super.key,
    required this.handle,
    required this.subtitle,
    this.session,
    this.agent,
    this.live = false,
    this.record = false,
    this.preselect,
    this.others = const [],
    this.onOpenSession,
    this.sessionNamed,
  });

  final ChatHandle handle;

  /// Under the switch: the title and the project.
  final String subtitle;

  /// The session, for a session's chat; null for a record.
  final SessionView? session;
  final AgentKind? agent;

  /// Whether the agent can still move: spinners turn, timers run.
  final bool live;

  /// A subagent's record: read-only, nothing to send or answer.
  final bool record;
  final int? preselect;

  /// Other sessions that wait for the user.
  final List<SessionView> others;
  final ValueChanged<String>? onOpenSession;
  final SessionView? Function(String name)? sessionNamed;

  @override
  State<ChatView> createState() => _ChatViewState();
}

class _ChatViewState extends State<ChatView> {
  late Transcript _tr;
  final _folds = Folds();
  final _chat = FollowController(), _steps = FollowController();
  final _drive = ValueNotifier(0);
  final _input = TextEditingController();
  final _images = <ImageRef, Future<Uint8List?>>{};
  int _side = 0;

  /// The first row there was when the page opened: earlier ones grow upward.
  (int, int)? _anchor;
  Timer? _tick;
  bool _later = false;
  double _composer = ChatSize.input;
  double _panel = 0;

  @override
  void initState() {
    super.initState();
    widget.handle.addListener(_changed);
    _read();
  }

  @override
  void didUpdateWidget(ChatView old) {
    super.didUpdateWidget(old);
    if (old.handle != widget.handle) {
      old.handle.removeListener(_changed);
      widget.handle.addListener(_changed);
      _anchor = null;
      _images.clear();
      _read();
    }
  }

  @override
  void dispose() {
    widget.handle.removeListener(_changed);
    _tick?.cancel();
    _folds.dispose();
    _chat.dispose();
    _steps.dispose();
    _drive.dispose();
    _input.dispose();
    super.dispose();
  }

  void _changed() => setState(_read);

  void _read() {
    final s = widget.handle.state;
    _tr = Transcript(s.rows, agents: s.agents, delegations: s.delegations);
    final first = _tr.rows.firstOrNull;
    if (first != null && _anchor == null) _anchor = (first.offset, first.index);
  }

  int _split() {
    final a = _anchor;
    if (a == null) return 0;
    var i = 0;
    while (i < _tr.turns.length) {
      final last = _tr.turns[i].rows.last;
      if (last.offset > a.$1 || last.offset == a.$1 && last.index >= a.$2) break;
      i++;
    }
    return i;
  }

  /// Timers tick once a second while the agent moves.
  void _ticking(bool on) {
    if (on && _tick == null) {
      _tick = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
    } else if (!on) {
      _tick?.cancel();
      _tick = null;
    }
  }

  void _show(int side) {
    if (_side == side) return;
    setState(() => _side = side);
    _drive.value = side;
  }

  void _showSteps(int index) {
    if (index >= _tr.turns.length) return;
    final id = _tr.turns[index].id;
    _show(1);
    WidgetsBinding.instance.addPostFrameCallback((_) => _steps.showTurn(id));
  }

  void _showTurn(int index) {
    if (index >= _tr.turns.length) return;
    final id = _tr.turns[index].id;
    _show(0);
    WidgetsBinding.instance.addPostFrameCallback((_) => _chat.showTurn(id));
  }

  /// A subagent's record, read-only, pushed over this page (ADR-0044).
  void _openAgent(String id, String title) {
    final sub = _tr.subagents.where((s) => s.id == id).firstOrNull;
    final member = _tr.workflows.expand((w) => w.agents).where((a) => a.id == id).firstOrNull;
    final state = sub?.state ?? member?.state;
    openAgentRecord(
      context,
      parent: widget.handle,
      agentId: id,
      subtitle: [title, L10n.of(context).chatStepSubagent, ?sub?.type].join(' · '),
      live: widget.live && state == 'running',
    );
  }

  Future<Uint8List?> _image(ImageRef ref) =>
      _images[ref] ??= widget.handle.image(offset: ref.offset, toolId: ref.toolId, index: ref.index);

  void _nearTop() {
    final h = widget.handle;
    if (h.hasOlder && !h.loadingOlder) h.loadOlder();
  }

  Future<void> _send() async {
    final text = _input.text.trim();
    if (text.isEmpty) return;
    final result = await widget.handle.send(text);
    if (!mounted) return;
    if (result.sent && _input.text.trim() == text) _input.clear();
    _chat.toLatest();
  }

  Future<void> _interrupt() async {
    // Interrupted before the agent wrote anything: the words go back into
    // the input, as the terminal does.
    final turn = _tr.turns.lastOrNull;
    final back = turn != null && !turn.ended && turn.process.isEmpty && turn.reply.isEmpty ? turn.user?.text : null;
    final result = await widget.handle.interrupt();
    if (!mounted) return;
    if (result.sent && back != null && _input.text.isEmpty) {
      _input.text = back;
      _input.selection = TextSelection.collapsed(offset: back.length);
    }
  }

  /// The agent's words for what it does, or that it waits on a delegation.
  (String, String?)? _activity(L10n l) {
    final turn = _tr.turns.lastOrNull;
    if (turn != null && !turn.ended) {
      final use = turn.process.lastWhere((r) => r.kind == 'toolUse', orElse: () => const ChatRow());
      if (use.kind == 'toolUse' && _tr.results[use.toolId] == null) {
        final name = awaitedDelegation(use);
        if (name != null) return (l.chatAwaitingDelegation, name.isEmpty ? null : name);
      }
    }
    final step = widget.session?.step;
    if (step != null) return (step.verb, step.object);
    return (l.chatProcessWorking, null);
  }

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final keyboard = MediaQuery.viewInsetsOf(context).bottom;
    final now = store.now();
    final session = widget.session;
    final handle = widget.handle;

    final gone = handle.error != null;
    final noAgent = !widget.record && session != null && session.agent == null && _tr.isEmpty;
    final prompt = widget.record || session == null ? null : store.prompts.current(session.id);
    if (prompt == null) _later = false;
    final panelOpen = prompt != null && !_later && !gone;
    final running = !widget.record && session?.state == SessionState.running;
    final waiting = session?.state == SessionState.waiting;
    final composing = !widget.record && !gone && !noAgent && !panelOpen;
    final live = widget.live && !handle.state.ended;
    _ticking(live);

    final base = keyboard > 0 ? keyboard + ChatSize.panelInset : pad.bottom + ChatSize.inputBottom;
    final activity = composing && running && _side == 0 ? _activity(l) : null;
    final laterChip = prompt != null && _later;
    final others = widget.record ? const <SessionView>[] : widget.others;
    final capsules = composing && (activity != null || laterChip || others.isNotEmpty);
    final aboveComposer = base + _composer + ChatSize.capsuleGap;
    final double floor;
    if (panelOpen) {
      floor = pad.bottom + ChatSize.panelInset + _panel;
    } else if (composing) {
      floor = aboveComposer - ChatSize.capsuleGap + (capsules ? ChatSize.capsuleGap + ChatSize.capsule : 0);
    } else {
      floor = pad.bottom;
    }
    final contentTop = pad.top + ChatSize.contentTop;
    final contentBottom = floor + ChatSize.restBelow;

    final follow = _side == 0 ? _chat : _steps;
    final split = _split();
    final agentName = _agentName(l, widget.agent ?? session?.agent);
    final model = handle.state.model;
    final modelName = (model?['name'] ?? model?['id']) as String?;

    Widget content;
    if (gone) {
      content = _StateNotice(
        icon: Transform.rotate(
          angle: math.pi,
          child: PhIconView(PhIcon.info, size: 28, color: t.color.textSecondary),
        ),
        title: l.chatGoneTitle,
        body: l.chatGoneDesc,
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (noAgent) {
      content = _StateNotice(
        icon: PhIconView(PhIcon.squareTerminal, size: 28, color: t.color.textSecondary),
        title: l.chatNoAgentTitle,
        body: l.chatNoAgentDesc,
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (_tr.isEmpty && !handle.hasOlder) {
      content = Padding(
        padding: EdgeInsets.only(top: contentTop, bottom: contentBottom),
        child: Center(
          child: Semantics(
            label: l.chatEmptyMark(agentName),
            child: AgentMark(widget.agent ?? session?.agent ?? AgentKind.other, size: 48, color: t.color.textMuted),
          ),
        ),
      );
    } else {
      final loading = handle.loadingOlder
          ? SizedBox(
              height: 40,
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Spinner(size: 13, color: t.color.textMuted),
                  const SizedBox(width: 8),
                  Text(l.chatLoadingOlder, style: t.callout.copyWith(fontSize: 13, color: t.color.textMuted)),
                ],
              ),
            )
          : null;
      content = IndexedStack(
        index: _side,
        sizing: StackFit.expand,
        children: [
          FollowList(
            key: const ValueKey('chat'),
            controller: _chat,
            turns: _tr.turns,
            split: split,
            top: contentTop,
            bottom: contentBottom,
            header: loading,
            onNearTop: _nearTop,
            itemBuilder: (context, turn, last) => TurnView(turn: turn, last: last),
          ),
          FollowList(
            key: const ValueKey('steps'),
            controller: _steps,
            turns: _tr.turns,
            split: split,
            top: contentTop,
            bottom: contentBottom,
            side: ChatSize.stepsSide,
            gap: 0,
            header: loading,
            onNearTop: _nearTop,
            itemBuilder: (context, turn, last) => StepsTurnView(turn: turn, last: last),
          ),
        ],
      );
    }

    final fadeHeight = pad.top + ChatSize.fade;
    final solid = (pad.top + ChatSize.fade * .42) / fadeHeight;

    return ChatScope(
      handle: handle,
      transcript: _tr,
      now: now,
      folds: _folds,
      image: _image,
      session: session,
      cwd: session?.path,
      live: live,
      waiting: waiting,
      onShowSteps: _showSteps,
      onShowTurn: _showTurn,
      onOpenAgent: _openAgent,
      onOpenSession: widget.onOpenSession,
      sessionNamed: widget.sessionNamed,
      child: GlassPage(
        child: BackdropGroup(
          child: Stack(
            children: [
              Positioned.fill(child: content),
              Positioned(
                top: 0,
                left: 0,
                right: 0,
                height: fadeHeight,
                child: IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [
                          t.page.withValues(alpha: .97),
                          t.page.withValues(alpha: .97),
                          t.page.withValues(alpha: 0),
                        ],
                        stops: [0, solid, 1],
                      ),
                    ),
                  ),
                ),
              ),
              Positioned(
                top: pad.top + ChatSize.subtitleTop,
                left: ChatSize.subtitleSide,
                right: ChatSize.subtitleSide,
                child: Text(
                  widget.subtitle,
                  textAlign: TextAlign.center,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: t.caption.copyWith(color: t.color.textSecondary),
                ),
              ),
              Positioned(top: pad.top + Floating.top, left: Floating.gap, child: const GlassBackButton()),
              if (!gone && !noAgent)
                Positioned(
                  top: pad.top + Floating.top,
                  left: 0,
                  right: 0,
                  child: Center(
                    child: SizedBox(
                      width: ChatSize.toggleWidth,
                      child: GlassTabs(
                        count: 2,
                        height: Floating.control,
                        drive: _drive,
                        initial: _side,
                        onChanged: _show,
                        semanticLabels: [l.chatToggleChat, l.chatToggleSteps],
                        itemBuilder: (context, i, on) => Center(
                          child: Text(
                            i == 0 ? l.chatToggleChat : l.chatToggleSteps,
                            style: t.body.copyWith(
                              fontSize: 14.5,
                              fontWeight: on ? FontWeight.w600 : FontWeight.w400,
                              color: on ? t.color.text : t.color.textSecondary,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              if (!widget.record)
                Positioned(
                  top: pad.top + Floating.top,
                  right: Floating.gap,
                  child: Semantics(
                    button: true,
                    label: l.chatMenu,
                    child: Pressable(
                      onTap: () {},
                      builder: (context, lift) => Glass(
                        radius: Floating.control / 2,
                        lift: lift,
                        child: const SizedBox.square(
                          dimension: Floating.control,
                          child: Center(child: PhIconView(PhIcon.ellipsis, size: 20)),
                        ),
                      ),
                    ),
                  ),
                ),
              if (gone || noAgent)
                Positioned(
                  left: 0,
                  right: 0,
                  bottom: pad.bottom + ChatSize.inputBottom,
                  child: Center(child: _OutlineButton(l.chatGoneBack, onTap: () => Navigator.of(context).maybePop())),
                ),
              ListenableBuilder(
                listenable: follow,
                builder: (context, _) {
                  if (follow.following || gone || noAgent || _tr.isEmpty) return const SizedBox.shrink();
                  final bottom = panelOpen
                      ? floor + ChatSize.gap
                      : composing
                      ? aboveComposer + (capsules ? ChatSize.capsule + ChatSize.capsuleGap : 0) + 2
                      : pad.bottom + ChatSize.inputBottom;
                  return Positioned(
                    left: 0,
                    right: 0,
                    bottom: bottom,
                    child: Center(child: ToLatestButton(onTap: follow.toLatest)),
                  );
                },
              ),
              if (capsules)
                Positioned(
                  left: Floating.gap,
                  right: Floating.gap,
                  bottom: aboveComposer,
                  child: Row(
                    children: [
                      Expanded(
                        child: Align(
                          alignment: Alignment.centerLeft,
                          child: laterChip
                              ? PromptLaterChip(sessionId: session!.id, onTap: () => setState(() => _later = false))
                              : activity != null
                              ? ActivityCapsule(
                                  verb: activity.$1,
                                  object: activity.$2,
                                  elapsed: session?.turnStartedAt == null
                                      ? null
                                      : now.difference(session!.turnStartedAt!),
                                )
                              : const SizedBox.shrink(),
                        ),
                      ),
                      if (others.isNotEmpty) ...[
                        const SizedBox(width: 8),
                        OthersWaitingCapsule(
                          count: others.length,
                          onTap: () => widget.onOpenSession?.call(others.first.name),
                        ),
                      ],
                    ],
                  ),
                ),
              if (composing)
                Positioned(
                  left: Floating.gap,
                  right: Floating.gap,
                  bottom: base,
                  child: _Measure(
                    onSize: (s) {
                      if ((s.height - _composer).abs() > .5) setState(() => _composer = s.height);
                    },
                    child: Composer(
                      controller: _input,
                      placeholder: l.chatPlaceholder(agentName),
                      running: running,
                      model: modelName,
                      onSend: _send,
                      onInterrupt: _interrupt,
                    ),
                  ),
                ),
              if (panelOpen)
                Positioned(
                  left: ChatSize.panelInset,
                  right: ChatSize.panelInset,
                  bottom: (keyboard > 0 ? keyboard : pad.bottom) + ChatSize.panelInset,
                  child: _Measure(
                    onSize: (s) {
                      if ((s.height - _panel).abs() > .5) setState(() => _panel = s.height);
                    },
                    child: PromptPanel(
                      sessionId: session!.id,
                      preselect: widget.preselect,
                      onLater: () => setState(() => _later = true),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }

  static String _agentName(L10n l, AgentKind? k) => switch (k) {
    AgentKind.claude => l.agentClaude,
    AgentKind.codex => l.agentCodex,
    AgentKind.pi => 'Pi',
    _ => 'agent',
  };
}

/// Why there is no conversation to show (canvas F4): an icon in a Surface
/// circle, a title, a line under it.
class _StateNotice extends StatelessWidget {
  const _StateNotice({
    required this.icon,
    required this.title,
    required this.body,
    required this.top,
    required this.bottom,
  });
  final Widget icon;
  final String title, body;
  final double top, bottom;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: EdgeInsets.fromLTRB(32, top, 32, bottom + Floating.target),
      child: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 64,
              height: 64,
              decoration: BoxDecoration(color: t.surface, shape: BoxShape.circle),
              alignment: Alignment.center,
              child: icon,
            ),
            const SizedBox(height: 16),
            Text(
              title,
              textAlign: TextAlign.center,
              style: t.body.copyWith(fontSize: 18, fontWeight: FontWeight.w500),
            ),
            const SizedBox(height: 8),
            Text(
              body,
              textAlign: TextAlign.center,
              style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textMuted),
            ),
          ],
        ),
      ),
    );
  }
}

class _OutlineButton extends StatelessWidget {
  const _OutlineButton(this.label, {required this.onTap});
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          height: Floating.target,
          padding: const EdgeInsets.symmetric(horizontal: 22),
          decoration: BoxDecoration(
            border: Border.all(color: t.color.border),
            borderRadius: BorderRadius.circular(Floating.target / 2),
          ),
          child: Center(widthFactor: 1, child: Text(label, style: t.body.copyWith(fontSize: 14.5))),
        ),
      ),
    );
  }
}

/// Tells its child's size after layout, when it changed.
class _Measure extends SingleChildRenderObjectWidget {
  const _Measure({required this.onSize, required super.child});
  final ValueChanged<Size> onSize;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderMeasure(onSize);

  @override
  void updateRenderObject(BuildContext context, _RenderMeasure renderObject) => renderObject.onSize = onSize;
}

class _RenderMeasure extends RenderProxyBox {
  _RenderMeasure(this.onSize);
  ValueChanged<Size> onSize;
  Size? _last;

  @override
  void performLayout() {
    super.performLayout();
    if (size != _last) {
      _last = size;
      final s = size;
      WidgetsBinding.instance.addPostFrameCallback((_) => onSize(s));
    }
  }
}
