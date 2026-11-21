import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/servers.dart';
import '../../ui/widgets.dart';
import '../settings/server_page.dart' show openServer;
import 'session_bits.dart';

/// The command that prints the server's host key fingerprint, to check it
/// against the phone's (§3.5).
const hostKeyCommand = 'ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub';

/// The file the phone's public key goes into.
const authorizedKeys = '~/.ssh/authorized_keys';

/// The banner over a list kept from before the link went down (§3.5):
/// reconnecting, which attempt, when the next one starts and when it went
/// down, with "retry now"; or stopped by the user, with "connect".
class LinkBanner extends StatelessWidget {
  const LinkBanner({super.key, required this.view, required this.source});
  final ConnectionView view;
  final ConnectionSource source;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final v = view;
    final stopped = v.state == LinkState.stopped;
    final muted = t.caption.copyWith(color: t.color.textMuted);
    final figure = t.monoText(12.5, height: 1.4).copyWith(color: t.color.textMuted);
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, 10),
      padding: const EdgeInsets.fromLTRB(16, 14, 14, 14),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(20)),
      child: Row(
        children: [
          PhIconView(stopped ? PhIcon.unplug : PhIcon.wifiOff, size: 20, color: t.color.textSecondary),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  stopped ? l.messagesStoppedTitle : l.messagesReconnectTitle,
                  style: t.body.copyWith(fontWeight: FontWeight.w500),
                ),
                const SizedBox(height: 2),
                Ticking(
                  active: !stopped,
                  builder: (context) {
                    final now = store.now();
                    final left = v.nextRetryAt == null
                        ? 0
                        : (v.nextRetryAt!.difference(now).inMilliseconds / 1000).ceil();
                    final down = v.downSince == null ? null : hhmm(v.downSince!);
                    final parts = [
                      if (stopped)
                        l.messagesStoppedNoRetry
                      else ...[
                        l.messagesReconnectAttempt('${v.attempt}'),
                        left > 0 ? l.messagesReconnectIn('$left') : l.messagesReconnectNowTrying,
                      ],
                      if (down != null) l.messagesReconnectSnapshot(down),
                    ];
                    final text = parts.join(' · ');
                    return Text.rich(
                      TextSpan(
                        style: muted,
                        children: spansWith(text, {
                          if (!stopped) ' ${v.attempt} ': figure,
                          if (left > 0 && !stopped) '$left ': figure,
                          ?down: figure,
                        }),
                      ),
                    );
                  },
                ),
              ],
            ),
          ),
          const SizedBox(width: 12),
          PillButton(
            label: stopped ? l.messagesConnect : l.messagesRetryNow,
            kind: stopped ? PillKind.filled : PillKind.outlined,
            height: 40,
            fontSize: 13.5,
            side: 14,
            // Stopped by the user: only "connect" starts it again.
            onTap: stopped ? source.connect : source.retryNow,
          ),
        ],
      ),
    );
  }
}

/// With several servers, one line over the list for each that is not well
/// (DESIGN-mobile §16.2): connecting, reconnecting with "retry now", can't
/// connect with "view", disconnected with "connect". The others go on.
class ServerBanner extends StatelessWidget {
  const ServerBanner({super.key, required this.server});
  final PhoneServer server;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final source = server.connection;
    final v = source.value;
    final name = TextSafe.line(v.server, serverNameShown);
    final muted = t.callout.copyWith(fontSize: 13.5, color: t.color.textSecondary);
    final strong = t.callout.copyWith(fontSize: 13.5, fontWeight: FontWeight.w500, color: t.color.text);
    final figure = t.monoText(12.5, height: 1.35).copyWith(color: t.color.textSecondary);
    final (Widget mark, Widget words, Widget? action) = switch (v.state) {
      LinkState.reconnecting => (
        const Spinner(size: 12),
        Ticking(
          builder: (context) {
            final left = v.nextRetryAt == null
                ? 0
                : (v.nextRetryAt!.difference(store.now()).inMilliseconds / 1000).ceil();
            final rest = [
              l.connReconnecting,
              l.messagesReconnectAttempt('${v.attempt}'),
              if (left > 0) l.messagesReconnectIn('$left'),
            ].join(' · ');
            return Text.rich(
              TextSpan(
                children: [
                  TextSpan(text: name, style: strong),
                  TextSpan(text: ' · ', style: muted),
                  TextSpan(
                    style: muted,
                    children: spansWith(rest, {' ${v.attempt} ': figure, if (left > 0) '$left ': figure}),
                  ),
                ],
              ),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            );
          },
        ),
        _BannerPill(label: l.messagesRetryNow, onTap: source.retryNow),
      ),
      LinkState.failed => (
        Dot(t.color.danger),
        _line(name, [l.connFailed, ?problemWords(l, v.problem)].join(' · '), strong, muted),
        _BannerPill(label: l.serverView, onTap: () => openServer(context, server)),
      ),
      LinkState.stopped => (
        Dot(t.color.textMuted),
        _line(name, l.serverStopped, strong, muted),
        _BannerPill(label: l.messagesConnect, filled: true, onTap: source.connect),
      ),
      _ => (
        const Spinner(size: 12),
        Text(l.messagesConnecting(name), style: muted, maxLines: 1, overflow: TextOverflow.ellipsis),
        null,
      ),
    };
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, 8),
      padding: EdgeInsets.fromLTRB(16, action == null ? 13 : 7, action == null ? 16 : 7, action == null ? 13 : 7),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(20)),
      child: Row(
        children: [
          SizedBox(width: 12, child: Center(child: mark)),
          const SizedBox(width: 10),
          Expanded(child: words),
          if (action != null) ...[const SizedBox(width: 10), action],
        ],
      ),
    );
  }

  static Widget _line(String name, String rest, TextStyle strong, TextStyle muted) => Text.rich(
    TextSpan(
      children: [
        TextSpan(text: name, style: strong),
        TextSpan(text: ' · $rest', style: muted),
      ],
    ),
    maxLines: 1,
    overflow: TextOverflow.ellipsis,
  );
}

class _BannerPill extends StatelessWidget {
  const _BannerPill({required this.label, required this.onTap, this.filled = false});
  final String label;
  final VoidCallback onTap;
  final bool filled;

  @override
  Widget build(BuildContext context) => PillButton(
    label: label,
    kind: filled ? PillKind.filled : PillKind.outlined,
    height: 34,
    fontSize: 13,
    side: 13,
    onTap: onTap,
  );
}

/// In place of the list when the link failed and is not retried (§3.5):
/// what happened and what to do, by reason.
class FailureCard extends StatefulWidget {
  const FailureCard({super.key, required this.view, required this.source});
  final ConnectionView view;
  final ConnectionSource source;

  @override
  State<FailureCard> createState() => _FailureCardState();
}

class _FailureCardState extends State<FailureCard> with CopyFeedback {
  ConnectionSource get source => widget.source;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = widget.view;
    final server = TextSafe.line(v.server, rowTextMost);
    final body = t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary);
    final bodyMono = t.monoText(13, height: 1.55).copyWith(color: t.color.textSecondary);
    final note = t.caption.copyWith(height: 1.5, color: t.color.textMuted);
    final noteMono = t.monoText(12.5, height: 1.5).copyWith(color: t.color.textMuted);
    final wellText = t.monoText(12, height: 1.55).copyWith(color: t.color.textSecondary);

    final (icon, iconColor, title, children) = switch (v.problem) {
      LinkProblem.authRejected => (
        PhIcon.keyRound,
        t.color.textSecondary,
        l.messagesAuthTitle,
        <Widget>[
          Text.rich(
            TextSpan(
              style: body,
              children: spansWith(l.messagesAuthBody(server, TextSafe.line(v.address, rowTextMost), authorizedKeys), {
                TextSafe.line(v.address, rowTextMost): bodyMono,
                authorizedKeys: bodyMono,
              }),
            ),
          ),
          if (v.publicKeyLine != null)
            WellBlock(child: Text(TextSafe.line(v.publicKeyLine!, pathTextMost), style: wellText)),
          Text(l.messagesAuthNoRetry, style: note),
          PillRow(
            children: [
              PillButton(
                label: copied ? l.messagesCopied : l.messagesCopyKey,
                kind: PillKind.filled,
                icon: copied ? PhIcon.check : PhIcon.copy,
                onTap: v.publicKeyLine == null ? null : () => copy(v.publicKeyLine!),
              ),
              PillButton(label: l.messagesRetry, icon: PhIcon.rotateCw, onTap: source.retryNow),
            ],
          ),
        ],
      ),
      LinkProblem.hostKeyChanged => (
        PhIcon.shieldAlert,
        t.color.danger,
        l.messagesHostKeyTitle,
        <Widget>[
          Text(l.messagesHostKeyBody(server), style: body),
          WellBlock(
            child: Table(
              columnWidths: const {0: IntrinsicColumnWidth(), 1: FlexColumnWidth()},
              defaultVerticalAlignment: TableCellVerticalAlignment.top,
              children: [
                for (final (label, value, color) in [
                  (l.messagesHostKeyTrusted, v.trustedHostKey ?? '', t.color.textSecondary),
                  (l.messagesHostKeySeen, v.seenHostKey ?? '', t.color.danger),
                ])
                  TableRow(
                    children: [
                      Padding(
                        padding: const EdgeInsets.only(right: 10),
                        child: Text(
                          label,
                          style: t.caption.copyWith(fontSize: 12, height: 1.7, color: t.color.textMuted),
                        ),
                      ),
                      Text(
                        TextSafe.line(value, pathTextMost),
                        style: t.monoText(12, height: 1.7).copyWith(color: color),
                      ),
                    ],
                  ),
              ],
            ),
          ),
          Text.rich(
            TextSpan(
              style: note,
              children: spansWith(l.messagesHostKeyCheck(hostKeyCommand), {hostKeyCommand: noteMono}),
            ),
          ),
          PillRow(
            children: [
              PillButton(label: l.messagesDisconnect, onTap: source.disconnect),
              PillButton(
                label: l.messagesTrustNew,
                kind: PillKind.danger,
                onTap: v.seenHostKey == null ? null : () => _confirmTrust(context, v),
              ),
            ],
          ),
        ],
      ),
      LinkProblem.helperMissing => (
        PhIcon.unplug,
        t.color.textSecondary,
        l.messagesHelperTitle,
        <Widget>[
          Text.rich(
            TextSpan(
              style: body,
              children: v.helperProtocol == null
                  ? [TextSpan(text: l.messagesHelperMissing(server))]
                  : spansWith(l.messagesHelperMismatch(server, '${v.helperProtocol}', '${v.appProtocol ?? ''}'), {
                      ' ${v.helperProtocol}': bodyMono,
                      ' ${v.appProtocol}': bodyMono,
                    }),
            ),
          ),
          PillButton(label: l.messagesHelperRetry, icon: PhIcon.rotateCw, onTap: source.retryNow),
        ],
      ),
      _ => (
        PhIcon.triangleAlert,
        t.color.textSecondary,
        l.messagesOtherTitle(server),
        <Widget>[
          if (v.detail != null && v.detail!.trim().isNotEmpty)
            Text(TextSafe.block(v.detail!, rowTextMost), style: body, maxLines: 6, overflow: TextOverflow.ellipsis),
          Text(l.messagesOtherNoRetry, style: note),
          PillButton(label: l.messagesRetry, icon: PhIcon.rotateCw, onTap: source.retryNow),
        ],
      ),
    };

    return Container(
      margin: const EdgeInsets.symmetric(horizontal: Space.card),
      padding: const EdgeInsets.fromLTRB(18, 20, 18, 18),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(24)),
      child: Semantics(
        container: true,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Align(
              alignment: Alignment.centerLeft,
              child: Container(
                width: 44,
                height: 44,
                decoration: BoxDecoration(color: t.page, shape: BoxShape.circle),
                alignment: Alignment.center,
                child: PhIconView(icon, size: 22, color: iconColor),
              ),
            ),
            const SizedBox(height: 12),
            Semantics(header: true, child: Text(title, style: t.title.copyWith(fontSize: 19))),
            for (final c in children) ...[const SizedBox(height: 12), c],
          ],
        ),
      ),
    );
  }

  /// "Trust the new fingerprint…" asks once more (§3.5).
  Future<void> _confirmTrust(BuildContext context, ConnectionView v) async {
    final l = L10n.of(context);
    final ok = await showDialog<bool>(
      context: context,
      barrierColor: Tokens.of(context).color.scrim,
      builder: (context) {
        final t = Tokens.of(context);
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
                Text(l.messagesTrustNewTitle, style: t.title),
                const SizedBox(height: 8),
                Text(
                  l.messagesTrustNewBody(TextSafe.line(v.server, rowTextMost)),
                  style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary),
                ),
                const SizedBox(height: 10),
                WellBlock(
                  child: Text(
                    TextSafe.line(v.seenHostKey ?? '', pathTextMost),
                    style: t.monoText(12, height: 1.55).copyWith(color: t.color.danger),
                  ),
                ),
                const SizedBox(height: 16),
                PillRow(
                  children: [
                    PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop(false)),
                    PillButton(
                      label: l.messagesTrustNewConfirm,
                      kind: PillKind.danger,
                      height: 44,
                      onTap: () => Navigator.of(context).pop(true),
                    ),
                  ],
                ),
              ],
            ),
          ),
        );
      },
    );
    if (ok == true && v.seenHostKey != null) source.trustHostKey(v.seenHostKey!);
  }
}

/// Copies text and says so on the button that did it, for two seconds.
mixin CopyFeedback<T extends StatefulWidget> on State<T> {
  Timer? _copiedTimer;
  bool get copied => _copiedTimer?.isActive ?? false;

  void copy(String text) {
    unawaited(Clipboard.setData(ClipboardData(text: text)));
    _copiedTimer?.cancel();
    setState(() => _copiedTimer = Timer(const Duration(seconds: 2), () => mounted ? setState(() {}) : null));
  }

  @override
  void dispose() {
    _copiedTimer?.cancel();
    super.dispose();
  }
}
