import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/theme/tokens.dart';
import 'package:phroura/ui/back_button.dart';

/// Stands in for the chat page around the panel, the way the
/// comment at the top of prompt_panel.dart asks it to place it: a
/// conversation under the glass, the panel risen from the bottom, "later"
/// folding it into a capsule over the input.
class PromptHost extends StatefulWidget {
  const PromptHost({
    super.key,
    required this.sessionId,
    this.preselect,
    this.folded = false,
    this.ends,
    this.switchTarget,
  });

  final String sessionId;
  final int? preselect;

  /// Starts folded, as after "later".
  final bool folded;

  /// Collects what the panel reports.
  final List<PromptEnd>? ends;

  /// As the chat page passes it while its own switch is under way.
  final String? switchTarget;

  @override
  State<PromptHost> createState() => PromptHostState();
}

class PromptHostState extends State<PromptHost> {
  late bool folded = widget.folded;
  PromptEnd? ended;
  bool gone = false;
  Timer? _goneTimer;

  @override
  void dispose() {
    _goneTimer?.cancel();
    super.dispose();
  }

  void _end(PromptEnd e) {
    widget.ends?.add(e);
    setState(() {
      ended = e;
      if (e.kind == PromptEndKind.elsewhere) {
        gone = true;
        _goneTimer = Timer(PromptGoneChip.shown, () {
          if (mounted) setState(() => gone = false);
        });
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final mq = MediaQuery.of(context);
    final pad = mq.padding;
    final insets = mq.viewInsets.bottom;
    final store = StoreScope.of(context);
    final open = ended == null && !folded && store.prompts.current(widget.sessionId) != null;
    const inputHeight = 52.0;
    final inputBottom = pad.bottom + 8;
    final topBand = pad.top + Floating.top + Floating.control + Floating.gap;
    final e = ended;
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            Positioned.fill(
              child: ListView(
                padding: EdgeInsets.fromLTRB(20, topBand + 4, 20, inputBottom + inputHeight + 70),
                children: [
                  _Mine('给 /orders 加分页，前端要做无限滚动'),
                  const SizedBox(height: 18),
                  _Theirs(
                    '我先看了一下现在的 /orders：一次把全部订单查出来返回，数据量上来以后接口会很慢。'
                    '加分页之前要定一件事：用游标还是偏移量。',
                  ),
                  const SizedBox(height: 10),
                  _Theirs('游标适合无限滚动，翻页时数据有增删也不会重复；偏移量实现简单、能直接跳页。'),
                  if (e != null && e.kind == PromptEndKind.answered && e.answer != null) ...[
                    const SizedBox(height: 18),
                    PromptAnsweredBubble(question: e.question ?? '', answer: e.answer ?? ''),
                  ],
                ],
              ),
            ),
            Positioned(
              top: 0,
              left: 0,
              right: 0,
              height: topBand,
              child: IgnorePointer(
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    gradient: LinearGradient(
                      begin: Alignment.topCenter,
                      end: Alignment.bottomCenter,
                      colors: [t.page, t.page.withValues(alpha: 0)],
                    ),
                  ),
                ),
              ),
            ),
            Positioned(top: pad.top + Floating.top, left: Floating.gap, child: const GlassBackButton()),
            if (!open) ...[
              Positioned(
                left: Floating.gap,
                right: Floating.gap,
                bottom: inputBottom,
                child: Glass(
                  radius: inputHeight / 2,
                  child: SizedBox(
                    height: inputHeight,
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 20),
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: Text(
                          e?.words ?? '给 Claude 发消息',
                          style: t.body.copyWith(color: e?.words == null ? t.color.textSecondary : t.color.text),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
              Positioned(
                left: Floating.gap,
                bottom: inputBottom + inputHeight + 4,
                child: folded && ended == null
                    ? PromptLaterChip(sessionId: widget.sessionId, onTap: () => setState(() => folded = false))
                    : gone
                    ? const PromptGoneChip()
                    : const SizedBox.shrink(),
              ),
            ],
            if (open)
              Positioned(
                left: Floating.gap,
                right: Floating.gap,
                bottom: pad.bottom + 8 + insets,
                child: ConstrainedBox(
                  constraints: BoxConstraints(maxHeight: mq.size.height - topBand - pad.bottom - 8 - insets),
                  child: PromptPanel(
                    sessionId: widget.sessionId,
                    preselect: widget.preselect,
                    onLater: () => setState(() => folded = true),
                    onEnd: _end,
                    switchTarget: widget.switchTarget,
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _Mine extends StatelessWidget {
  const _Mine(this.text);
  final String text;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Align(
      alignment: Alignment.centerRight,
      child: Container(
        margin: const EdgeInsets.only(left: 60),
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        decoration: BoxDecoration(color: t.chip, borderRadius: BorderRadius.circular(20)),
        child: Text(text, style: t.body.copyWith(height: 1.45)),
      ),
    );
  }
}

class _Theirs extends StatelessWidget {
  const _Theirs(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => Text(text, style: Tokens.of(context).body.copyWith(height: 1.6));
}
