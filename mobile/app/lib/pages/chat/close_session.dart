import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/toast.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';

// Closing a session from the phone (ADR-0068 §5, DESIGN-mobile §5.1): only
// from the conversation page's session menu, after a dialog whose button
// waits five seconds.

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

  /// The connection of the session's server.
  ConnectionSource? _link;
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
      _link?.removeListener(_linkChanged);
      _store = store;
      _session ??= store.sessions.sessions.where((s) => s.id == widget.sessionId).firstOrNull;
      store.sessions.addListener(_sessionsChanged);
      _link = store.linkOf(widget.sessionId)?..addListener(_linkChanged);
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
    _link?.removeListener(_linkChanged);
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
    final online = _link?.value.state == LinkState.online;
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
