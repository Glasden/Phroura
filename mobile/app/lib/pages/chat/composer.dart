import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../../glass/controls.dart';
import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/attachments.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'attach.dart';
import 'format.dart';

/// The input at the bottom (DESIGN-mobile §5.4): a glass capsule that grows
/// a few lines, the attachment and model buttons, and send, or interrupt
/// while the agent works and nothing is typed or attached. Attachments sit
/// in it above the words (ADR-0055).
class Composer extends StatefulWidget {
  const Composer({
    super.key,
    required this.controller,
    required this.placeholder,
    required this.running,
    required this.onSend,
    required this.onInterrupt,
    this.model,
    this.attachments = const [],
    this.sending = false,
    this.onAttach,
    this.onRemove,
    this.onRetry,
  });

  final TextEditingController controller;
  final String placeholder;

  /// The agent works: an empty input offers to interrupt it.
  final bool running;
  final String? model;
  final VoidCallback onSend;
  final VoidCallback onInterrupt;

  /// The files in the input, in order.
  final List<Attachment> attachments;

  /// A send is under way: the button turns, nothing can be taken out.
  final bool sending;

  /// The "+": opens the menu.
  final VoidCallback? onAttach;
  final ValueChanged<String>? onRemove;
  final ValueChanged<String>? onRetry;

  @override
  State<Composer> createState() => _ComposerState();
}

class _ComposerState extends State<Composer> {
  @override
  void initState() {
    super.initState();
    widget.controller.addListener(_changed);
  }

  @override
  void didUpdateWidget(Composer old) {
    super.didUpdateWidget(old);
    if (old.controller != widget.controller) {
      old.controller.removeListener(_changed);
      widget.controller.addListener(_changed);
    }
  }

  @override
  void dispose() {
    widget.controller.removeListener(_changed);
    super.dispose();
  }

  void _changed() => setState(() {});

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final words = widget.controller.text.trim().isNotEmpty;
    final attached = widget.attachments.isNotEmpty;
    final ready = readyPaths(widget.attachments) != null;
    final interrupt = !words && !attached && widget.running && !widget.sending;
    final canSend = (words || attached) && ready && !widget.sending;
    final buttonPad = (ChatSize.input - ChatSize.inputButton) / 2;
    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        Padding(
          padding: EdgeInsets.symmetric(vertical: buttonPad),
          child: Target(
            label: l.chatAttach,
            width: ChatSize.inputButton,
            height: ChatSize.inputButton,
            onTap: widget.onAttach,
            child: const AttachPlus(),
          ),
        ),
        const SizedBox(width: 4),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 15),
            child: TextField(
              controller: widget.controller,
              minLines: 1,
              maxLines: ChatSize.inputLines,
              keyboardType: TextInputType.multiline,
              textInputAction: TextInputAction.newline,
              style: t.body.copyWith(fontSize: 15.5, height: 1.4),
              cursorColor: t.color.text,
              decoration: InputDecoration.collapsed(
                hintText: widget.placeholder,
                hintStyle: t.body.copyWith(fontSize: 15.5, height: 1.4, color: t.color.textSecondary),
              ),
            ),
          ),
        ),
        if (widget.model != null) ...[
          const SizedBox(width: 4),
          Padding(
            padding: EdgeInsets.symmetric(vertical: buttonPad),
            child: Target(
              label: l.chatModel(widget.model!),
              height: ChatSize.inputButton,
              width: 0,
              onTap: () {},
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 96),
                      child: Text(
                        widget.model!,
                        style: t.caption.copyWith(color: t.color.textSecondary),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    const SizedBox(width: 2),
                    PhIconView(PhIcon.chevronDown, size: 13, color: t.color.textSecondary),
                  ],
                ),
              ),
            ),
          ),
        ],
        const SizedBox(width: 4),
        Padding(
          padding: EdgeInsets.symmetric(vertical: buttonPad),
          child: _SendButton(
            interrupt: interrupt,
            sending: widget.sending,
            enabled: canSend || interrupt,
            onTap: interrupt ? widget.onInterrupt : (canSend ? widget.onSend : null),
          ),
        ),
      ],
    );
    return Glass(
      radius: ChatSize.input / 2,
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: ChatSize.input),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: ChatSize.inputPadding),
          // One shape with or without attachments: the field keeps its
          // element, and so the keyboard and what is being typed, when the
          // first card comes or the last one goes.
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (attached)
                Padding(
                  key: const ValueKey('cards'),
                  padding: const EdgeInsets.only(top: 12, left: 4, right: 4),
                  child: AttachmentStrip(
                    attachments: widget.attachments,
                    locked: widget.sending,
                    onRemove: widget.onRemove ?? (_) {},
                    onRetry: widget.onRetry ?? (_) {},
                  ),
                ),
              KeyedSubtree(key: const ValueKey('input'), child: row),
            ],
          ),
        ),
      ),
    );
  }
}

class _SendButton extends StatelessWidget {
  const _SendButton({required this.interrupt, required this.sending, required this.enabled, this.onTap});
  final bool interrupt, sending, enabled;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final lit = enabled || sending;
    final fill = lit ? t.color.inverse : t.chip;
    final ink = lit ? t.color.onInverse : t.color.textSecondary;
    return Semantics(
      button: true,
      enabled: enabled,
      label: sending ? l.chatSending : (interrupt ? l.chatInterrupt : l.chatSend),
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          width: ChatSize.inputButton,
          height: ChatSize.inputButton,
          decoration: BoxDecoration(color: fill, shape: BoxShape.circle),
          alignment: Alignment.center,
          child: sending
              ? Spinner(size: 16, stroke: 1.8, color: ink)
              : interrupt
              ? Container(
                  width: 14,
                  height: 14,
                  decoration: BoxDecoration(color: ink, borderRadius: BorderRadius.circular(3.5)),
                )
              : PhIconView(PhIcon.arrowUp, size: 18, color: ink),
        ),
      ),
    );
  }
}

/// A glass capsule of the row above the input.
class Capsule extends StatelessWidget {
  const Capsule({
    super.key,
    required this.child,
    this.warm = false,
    this.onTap,
    this.label,
    this.padding = const EdgeInsets.only(left: 12, right: 14),
  });
  final Widget child;
  final bool warm;
  final VoidCallback? onTap;
  final String? label;
  final EdgeInsets padding;

  @override
  Widget build(BuildContext context) {
    Widget glass(ValueListenable<double>? lift) => Glass(
      radius: ChatSize.capsule / 2,
      warm: warm,
      lift: lift,
      child: SizedBox(
        height: ChatSize.capsule,
        child: Padding(
          padding: padding,
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [Flexible(child: child)],
          ),
        ),
      ),
    );
    if (onTap == null) return Semantics(label: label, child: glass(null));
    return Semantics(
      button: true,
      label: label,
      excludeSemantics: label != null,
      child: Pressable(onTap: onTap, builder: (context, lift) => glass(lift)),
    );
  }
}

/// What the agent does now (§5.4): a spinner, the verb, its object, the
/// turn's time.
class ActivityCapsule extends StatelessWidget {
  const ActivityCapsule({super.key, required this.verb, this.object, this.elapsed});
  final String verb;
  final String? object;
  final Duration? elapsed;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final mono = t.monoText(12, height: 1.3);
    return Capsule(
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Spinner(size: 12, color: t.color.textSecondary),
          const SizedBox(width: 8),
          Text(verb, style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary)),
          if (object != null) ...[
            const SizedBox(width: 8),
            Flexible(
              child: MiddleEllipsis(object!, style: mono.copyWith(color: t.color.text)),
            ),
          ],
          if (elapsed != null) ...[
            const SizedBox(width: 8),
            Text(clock(elapsed!), style: mono.copyWith(color: t.color.textSecondary)),
          ],
        ],
      ),
    );
  }
}

/// Other sessions wait for you: the warm capsule on the right (§5.4).
class OthersWaitingCapsule extends StatelessWidget {
  const OthersWaitingCapsule({super.key, required this.count, required this.onTap});
  final int count;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final text = L10n.of(context).chatWaitingOthers(count);
    return Capsule(
      warm: true,
      onTap: onTap,
      label: text,
      padding: const EdgeInsets.only(left: 12, right: 13),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Dot(t.color.accentDot),
          const SizedBox(width: 7),
          Text(text, style: t.callout.copyWith(fontSize: 13, color: t.color.text)),
        ],
      ),
    );
  }
}

/// Back to the newest line, while the user reads further up.
class ToLatestButton extends StatelessWidget {
  const ToLatestButton({super.key, required this.onTap});
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final text = L10n.of(context).chatToLatest;
    return Capsule(
      onTap: onTap,
      label: text,
      padding: const EdgeInsets.symmetric(horizontal: 14),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          PhIconView(PhIcon.arrowDown, size: 16, color: t.color.text),
          const SizedBox(width: 6),
          Text(text, style: t.callout.copyWith(color: t.color.text)),
        ],
      ),
    );
  }
}
