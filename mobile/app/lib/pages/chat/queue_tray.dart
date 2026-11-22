import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/chat.dart';
import '../../theme/tokens.dart';
import 'format.dart';

/// The TUI's own queue above the input (DESIGN-mobile §5.4 "待发队列",
/// ADR-0098): what it holds and has not delivered yet, terminal and phone
/// alike. A glass block as wide as the input: its head says how many, with
/// the TUI's send-now and withdraw on the right, then at most two of them and
/// how many more. Both act on the whole queue, as the TUIs do.
class QueueTray extends StatelessWidget {
  const QueueTray({
    super.key,
    required this.queue,
    required this.labels,
    this.onSendNow,
    this.onWithdraw,
    this.busy = false,
  });

  final ChatQueue queue;

  /// Codex says when each goes: each row ends with "插话" or "这一轮之后".
  final bool labels;

  final VoidCallback? onSendNow, onWithdraw;

  /// An action is under way: neither button takes a tap.
  final bool busy;

  static const radius = 20.0;

  /// Items shown; the rest are counted.
  static const shown = 2;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final items = queue.items;
    final withdraw = onWithdraw != null && items.any((item) => item.withdrawable);
    final sendNow = onSendNow != null && queue.sendNow;
    final muted = t.caption.copyWith(fontSize: 13, height: 1.3, color: t.color.textMuted);
    return Glass(
      radius: radius,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 0, 6, 12),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SizedBox(
              height: TraySize.head,
              child: Row(
                children: [
                  Expanded(child: Text(l.chatQueueTitle(items.length), maxLines: 1, style: muted)),
                  if (sendNow) _TrayButton(l.chatQueueSendNow, onTap: busy ? null : onSendNow),
                  if (withdraw) _TrayButton(l.chatQueueWithdraw, onTap: busy ? null : onWithdraw),
                ],
              ),
            ),
            for (final (i, item) in items.take(shown).indexed) ...[
              if (i > 0) const SizedBox(height: TraySize.rowGap),
              Padding(
                padding: const EdgeInsets.only(right: 10),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.baseline,
                  textBaseline: TextBaseline.alphabetic,
                  children: [
                    Expanded(
                      child: Text(
                        _oneLine(item),
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.ellipsis,
                        style: t.body.copyWith(fontSize: 14, height: 1.35, color: t.color.textSecondary),
                      ),
                    ),
                    if (labels) ...[
                      const SizedBox(width: 10),
                      Text(
                        item.when == 'turn' ? l.chatAfterTurn : l.chatQueueStep,
                        style: t.tiny.copyWith(color: t.color.textMuted),
                      ),
                    ],
                  ],
                ),
              ),
            ],
            if (items.length > shown) ...[
              const SizedBox(height: TraySize.rowGap),
              Text(l.chatQueueMore(items.length - shown), style: muted),
            ],
          ],
        ),
      ),
    );
  }

  /// An item in one line: its lines run together; one the screen cut short
  /// says so.
  static String _oneLine(ChatQueueItem item) {
    final text = item.text.replaceAll(RegExp(r'\s+'), ' ').trim();
    return item.truncated ? '$text…' : text;
  }
}

abstract final class TraySize {
  /// The head's height, which is also its buttons' tap height.
  static const head = 40.0;

  /// Between the items.
  static const rowGap = 4.0;

  /// Between the block and the input under it.
  static const gap = 8.0;
}

/// A word on the tray that acts: dimmed while it can't.
class _TrayButton extends StatelessWidget {
  const _TrayButton(this.label, {this.onTap});
  final String label;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Target(
      label: label,
      height: TraySize.head,
      width: 0,
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 10),
        child: Text(
          label,
          style: t.control.copyWith(fontSize: 13.5, color: onTap == null ? t.color.textMuted : t.color.text),
        ),
      ),
    );
  }
}
