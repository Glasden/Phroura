import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/toast.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';

// Closing a session from the phone (ADR-0068 §5, DESIGN-mobile §5.1): only
// from the conversation page's session menu, after a dialog whose button
// waits five seconds.

/// The conversation page's session menu (§5.1): a solid sheet from the
/// bottom, as a project's actions are (§8).
Future<void> showSessionMenu(BuildContext context, SessionView session) async {
  final l = L10n.of(context);
  final home = StoreScope.of(context).connection.value.home;
  final picked = await showModalBottomSheet<String>(
    context: context,
    backgroundColor: Colors.transparent,
    barrierColor: Tokens.of(context).color.scrim,
    elevation: 0,
    builder: (context) {
      final t = Tokens.of(context);
      final where = session.agent == null && session.launching == null
          ? homePath(session.path, home)
          : '${session.project} · ${homePath(session.path, home)}';
      return SafeArea(
        child: Container(
          margin: const EdgeInsets.fromLTRB(8, 0, 8, 8),
          decoration: BoxDecoration(color: t.color.overlay, borderRadius: BorderRadius.circular(24)),
          clipBehavior: Clip.antiAlias,
          child: Material(
            type: MaterialType.transparency,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(18, 18, 18, 10),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        TextSafe.line(session.title, rowTextMost),
                        style: t.title,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                      const SizedBox(height: 2),
                      Text(
                        TextSafe.line(where, pathTextMost),
                        style: t.monoText(12, height: 1.4).copyWith(color: t.color.textMuted),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
                InkWell(
                  onTap: () => Navigator.of(context).pop('close'),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(minHeight: 52),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 18),
                      child: Row(
                        children: [
                          PhIconView(PhIcon.circleX, size: 18, color: t.color.danger),
                          const SizedBox(width: 14),
                          Expanded(
                            child: Text(l.chatCloseSession, style: t.body.copyWith(color: t.color.danger)),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
                Padding(
                  padding: const EdgeInsets.fromLTRB(12, 6, 12, 12),
                  child: PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop()),
                ),
              ],
            ),
          ),
        ),
      );
    },
  );
  if (picked == 'close' && context.mounted) await closeSession(context, session.id);
}

/// How the dialog ended.
enum _Outcome { closed, vanished, notFound, offline, failed }

/// Asks before closing [sessionId] (§5.1): the button counts down five
/// seconds first. Closed, the page it was asked from goes back.
Future<void> closeSession(BuildContext context, String sessionId) async {
  final l = L10n.of(context);
  final outcome = await showDialog<_Outcome>(
    context: context,
    barrierColor: Tokens.of(context).color.scrim,
    builder: (_) => CloseDialog(sessionId: sessionId),
  );
  if (!context.mounted || outcome == null) return;
  switch (outcome) {
    case _Outcome.closed:
      await Navigator.of(context).maybePop();
    case _Outcome.vanished:
      showToast(context, l.closeGone);
    case _Outcome.notFound:
      showToast(context, l.closeNotFound);
    case _Outcome.offline:
      showToast(context, l.newSessionOffline);
    case _Outcome.failed:
      showToast(context, l.closeFailed);
  }
}

/// The dialog itself; public for the tests.
class CloseDialog extends StatefulWidget {
  const CloseDialog({super.key, required this.sessionId});
  final String sessionId;

  /// How long the button waits.
  static const wait = 5;

  @override
  State<CloseDialog> createState() => _CloseDialogState();
}

class _CloseDialogState extends State<CloseDialog> with WidgetsBindingObserver {
  PhoneStore? _store;
  SessionView? _session;
  Animation<double>? _entrance;
  Timer? _tick;
  int _left = CloseDialog.wait;
  bool _busy = false, _ended = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final store = StoreScope.of(context);
    if (store != _store) {
      _store?.sessions.removeListener(_sessionsChanged);
      _store?.connection.removeListener(_linkChanged);
      _store = store;
      _session ??= store.sessions.sessions.where((s) => s.id == widget.sessionId).firstOrNull;
      store.sessions.addListener(_sessionsChanged);
      store.connection.addListener(_linkChanged);
      WidgetsBinding.instance.addPostFrameCallback((_) => _sessionsChanged());
    }
    final entrance = ModalRoute.of(context)?.animation;
    if (entrance != _entrance) {
      _entrance?.removeStatusListener(_entered);
      _entrance = entrance;
      entrance?.addStatusListener(_entered);
      if (entrance == null || entrance.isCompleted) _count();
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _store?.sessions.removeListener(_sessionsChanged);
    _store?.connection.removeListener(_linkChanged);
    _entrance?.removeStatusListener(_entered);
    _tick?.cancel();
    super.dispose();
  }

  /// The count starts once the dialog is all there.
  void _entered(AnimationStatus status) {
    if (status == AnimationStatus.completed) _count();
  }

  /// Away from the app, the count starts again from five on the way back.
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      _count();
    } else {
      _tick?.cancel();
      _tick = null;
      if (_left != CloseDialog.wait) setState(() => _left = CloseDialog.wait);
    }
  }

  void _count() {
    if (_tick != null || _left == 0 || _ended) return;
    _tick = Timer.periodic(const Duration(seconds: 1), (timer) {
      if (!mounted) return;
      setState(() => _left--);
      if (_left <= 0) {
        timer.cancel();
        _tick = null;
      }
    });
  }

  void _end(_Outcome outcome) {
    if (_ended || !mounted) return;
    _ended = true;
    _tick?.cancel();
    Navigator.of(context).pop(outcome);
  }

  /// The session went, or its name is now another one's: nothing to close.
  void _sessionsChanged() {
    if (_busy || _ended || !mounted) return;
    final was = _session;
    final now = _store!.sessions.sessions.where((s) => s.id == widget.sessionId).firstOrNull;
    if (was == null || now == null || now.created != was.created) {
      _end(_Outcome.vanished);
      return;
    }
    setState(() => _session = now);
  }

  void _linkChanged() {
    if (mounted) setState(() {});
  }

  Future<void> _close() async {
    setState(() => _busy = true);
    final closed = await _store!.sessions.close(widget.sessionId);
    if (!mounted) return;
    _end(switch (closed) {
      Closed.closed => _Outcome.closed,
      Closed.gone => _Outcome.notFound,
      Closed.offline => _Outcome.offline,
      Closed.failed => _Outcome.failed,
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final s = _session;
    if (s == null) return const SizedBox.shrink();
    final online = _store!.connection.value.state == LinkState.online;
    final notes = [
      if (s.state == SessionState.running) l.closeWorking(agentName(l, s.agent)),
      if (s.attached) l.closeAttached,
      if (s.spawned) l.closeSpawned,
    ];
    final body = t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary);
    final PillButton confirm;
    if (!online) {
      confirm = PillButton(label: l.newSessionOffline, kind: PillKind.disabled, height: 44, onTap: null);
    } else if (_left > 0) {
      confirm = PillButton(label: l.closeCountdown(_left), kind: PillKind.disabled, height: 44, onTap: null);
    } else {
      confirm = PillButton(
        label: l.closeConfirm,
        kind: _busy ? PillKind.disabled : PillKind.danger,
        height: 44,
        onTap: _busy ? null : _close,
      );
    }
    return Dialog(
      backgroundColor: t.color.overlay,
      surfaceTintColor: Colors.transparent,
      insetPadding: const EdgeInsets.symmetric(horizontal: 24),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(20, 20, 20, 16),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(l.closeTitle(TextSafe.line(s.title, rowTextMost)), style: t.title),
            const SizedBox(height: 8),
            Text(l.closeBody, style: body),
            for (final n in notes) ...[const SizedBox(height: 6), Text(n, style: body)],
            const SizedBox(height: 16),
            PillRow(
              children: [
                PillButton(
                  label: l.messagesCancel,
                  height: 44,
                  onTap: _busy ? null : () => Navigator.of(context).pop(),
                ),
                confirm,
              ],
            ),
          ],
        ),
      ),
    );
  }
}
