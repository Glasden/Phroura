import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/shell.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/toast.dart';
import '../../ui/widgets.dart';
import '../prompt/parts.dart' show PanelNotice, PanelSize;
import 'attach.dart' show fileSize;
import 'composer.dart' show Capsule;
import 'format.dart';
import 'shell_text.dart';

// The quick shell's panel and its capsule (ADR-0134 §3, DESIGN-mobile §18):
// what a command the user ran from the input did, rising over the input as
// the prompt's panel does, and the capsule over the input while it is
// closed.

/// The quick shell's measures (DESIGN-mobile §18).
abstract final class ShellSize {
  /// The output's monospace: as the terminal blocks of the panels (§6.2).
  static const outputFont = 12.0;
  static const outputLine = 1.55;
  static const outputPad = EdgeInsets.fromLTRB(12, 10, 12, 10);

  /// The output takes at most this share of the screen's height.
  static const outputShare = .45;

  /// The command under the status, at most these lines.
  static const commandLines = 3;

  /// The input's mark in command mode: as tall as its first line.
  static const mark = 22.0;
  static const markRadius = 6.0;

  /// The command's monospace in the input: as tall a line as the words'.
  static const inputFont = 14.5;
  static const inputLine = 1.5;

  /// The completion list: its rows, its headings, how many rows it shows
  /// before it scrolls.
  static const popRow = 44.0;
  static const popRadius = 22.0;
  static const popMost = 5.5;

  /// The panel's actions.
  static const actionHeight = 38.0;
  static const actionGap = 8.0;

  /// How long the panel takes to rise.
  static const rise = Duration(milliseconds: 320);
}

/// A run's time: tenths under ten seconds (3.4 秒), whole seconds under a
/// minute, then minutes and seconds (1 分 04 秒).
String shellSpan(L10n l, Duration d, {bool tenths = true}) {
  final ms = d.inMilliseconds < 0 ? 0 : d.inMilliseconds;
  if (tenths && ms < 10000) return l.chatShellSeconds((ms / 1000).toStringAsFixed(1));
  final s = ms ~/ 1000;
  if (s < 60) return l.chatShellSeconds('$s');
  return l.chatShellMinutes(s ~/ 60, (s % 60).toString().padLeft(2, '0'));
}

/// A signal's name as the panel writes it (SIGKILL), from the server.
String _signal(String s) => 'SIG${TextSafe.line(s, 16)}';

/// The panel's status line for [r], [now] by the phone's clock.
String shellStatus(L10n l, ShellRun r, DateTime now) {
  final took = shellSpan(l, r.took ?? Duration.zero);
  return switch (r.state) {
    ShellRunState.starting => l.chatShellStarting,
    ShellRunState.running => l.chatShellRunningFor(shellSpan(l, now.difference(r.started), tenths: false)),
    ShellRunState.done when r.signal != null => l.chatShellSignal(_signal(r.signal!), took),
    ShellRunState.done => l.chatShellExit(r.exit ?? 0, took),
    ShellRunState.timeout => l.chatShellTimeout(took),
    ShellRunState.canceled => l.chatShellCanceled(took),
    ShellRunState.startFailed => l.chatShellStartFailed,
    ShellRunState.refused => l.chatShellRefused,
    ShellRunState.lost => l.chatShellLost,
  };
}

/// How an ended run ended, in a word, for its capsule.
String shellShort(L10n l, ShellRun r) => switch (r.state) {
  ShellRunState.done when r.signal != null => _signal(r.signal!),
  ShellRunState.done => l.chatShellChipExit(r.exit ?? 0),
  ShellRunState.timeout => l.chatShellChipTimeout,
  ShellRunState.canceled => l.chatShellChipCanceled,
  ShellRunState.startFailed => l.chatShellStartFailed,
  ShellRunState.refused => l.chatShellRefused,
  ShellRunState.lost => l.chatShellLost,
  _ => l.chatShellChipRunning,
};

/// Why nothing ran.
String shellRefusal(L10n l, ShellRefusal? why) => switch (why) {
  ShellRefusal.offline => l.chatShellRefusedOffline,
  ShellRefusal.busy => l.chatShellRefusedBusy,
  ShellRefusal.noAgent => l.chatShellRefusedNoAgent,
  ShellRefusal.noDir => l.chatShellRefusedNoDir,
  ShellRefusal.unsupported => l.chatShellRefusedUnsupported,
  ShellRefusal.failed || null => l.chatShellRefusedFailed,
};

/// The quick shell's panel (§18.2): the status and the pages of the runs
/// kept, the command as a shell's prompt shows it, its output, and what can
/// be done with it. It rises over the input; closing it stops nothing.
class ShellPanel extends StatefulWidget {
  const ShellPanel({
    super.key,
    required this.shell,
    required this.shown,
    required this.agentName,
    required this.outputMost,
    required this.onShow,
    required this.onClose,
    required this.onRerun,
    required this.onForward,
  });

  final QuickShell shell;

  /// The run shown, by its key: the latest when it is no longer kept.
  final int? shown;
  final String agentName;

  /// The most the output may be tall.
  final double outputMost;
  final ValueChanged<int> onShow;
  final VoidCallback onClose;
  final ValueChanged<ShellRun> onRerun;
  final ValueChanged<int> onForward;

  /// The run [shown] names in [runs], or the latest.
  static ShellRun? runOf(List<ShellRun> runs, int? shown) {
    if (runs.isEmpty) return null;
    for (final r in runs) {
      if (r.key == shown) return r;
    }
    return runs.last;
  }

  @override
  State<ShellPanel> createState() => _ShellPanelState();
}

class _ShellPanelState extends State<ShellPanel> with SingleTickerProviderStateMixin {
  // The clipboard is shared by shell panels, even across page changes.
  static var _copyRequest = 0;

  late final _rise = AnimationController(vsync: this, duration: ShellSize.rise)..forward();
  Timer? _tick;

  /// Copy was tapped: it asks what to copy.
  bool _copying = false;

  @override
  void initState() {
    super.initState();
    widget.shell.addListener(_changed);
  }

  @override
  void didUpdateWidget(ShellPanel old) {
    super.didUpdateWidget(old);
    if (old.shell != widget.shell) {
      old.shell.removeListener(_changed);
      widget.shell.addListener(_changed);
    }
    if (old.shown != widget.shown) _copying = false;
  }

  @override
  void dispose() {
    widget.shell.removeListener(_changed);
    _tick?.cancel();
    _rise.dispose();
    super.dispose();
  }

  void _changed() => setState(() {});

  /// Once a second while the run shown runs: its timer.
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

  Future<void> _copy(ShellRun run, {required bool command}) async {
    if (!_copying) return;
    final request = ++_copyRequest;
    setState(() => _copying = false);
    try {
      final text = await shellCopyText(run, command: command);
      if (request != _copyRequest) return;
      await Clipboard.setData(ClipboardData(text: text));
    } catch (_) {
      return;
    }
    if (mounted && request == _copyRequest) showToast(context, L10n.of(context).chatShellCopied);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final runs = widget.shell.runs;
    final run = ShellPanel.runOf(runs, widget.shown);
    _ticking(run != null && run.state == ShellRunState.running);
    if (run == null) return const SizedBox.shrink();
    final at = runs.indexOf(run);
    final dir = run.dir ?? widget.shell.dir;
    final notes = <String>[
      if (run.state == ShellRunState.lost) l.chatShellLostWhy,
      if (run.env == 'serve') l.chatShellEnvServe,
      if (run.forward == ShellForward.gone) l.chatShellForwardGone,
      if (run.forward == ShellForward.failed) l.chatShellForwardFailed,
    ];
    final mono = t.monoText(13, height: 1.45);
    final panel = Semantics(
      container: true,
      label: l.chatShellPanel,
      explicitChildNodes: true,
      child: Glass(
        radius: PanelSize.radius,
        strong: true,
        child: Padding(
          padding: const EdgeInsets.only(top: PanelSize.top, bottom: PanelSize.bottom),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _header(run, at, runs.length),
              // The command as a shell's prompt shows it: where, $, what.
              Padding(
                padding: const EdgeInsets.fromLTRB(PanelSize.side, 0, PanelSize.side, 10),
                child: Text.rich(
                  TextSpan(
                    children: [
                      if (dir.isNotEmpty)
                        TextSpan(
                          text: '${TextSafe.middlePath(homePath(dir), 40)} ',
                          style: TextStyle(color: t.color.textSecondary),
                        ),
                      TextSpan(
                        text: '\$ ',
                        style: TextStyle(color: t.color.textSecondary),
                      ),
                      TextSpan(text: TextSafe.block(run.command, 4000)),
                    ],
                  ),
                  maxLines: ShellSize.commandLines,
                  overflow: TextOverflow.ellipsis,
                  style: mono.copyWith(color: t.color.text),
                ),
              ),
              // A notice is as tall as its words; the output is the one part
              // that gives way when the panel is short.
              if (run.state == ShellRunState.refused || run.state == ShellRunState.startFailed)
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: PanelSize.side - 6),
                  child: run.state == ShellRunState.refused
                      ? PanelNotice(icon: PhIcon.info, title: l.chatShellRefused, body: shellRefusal(l, run.refusal))
                      : PanelNotice(icon: PhIcon.info, title: l.chatShellStartFailed, body: l.chatShellStartFailedWhy),
                )
              else
                Flexible(
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: PanelSize.side - 6),
                    child: ShellOutput(run: run, most: widget.outputMost),
                  ),
                ),
              for (final n in notes)
                Padding(
                  padding: const EdgeInsets.fromLTRB(PanelSize.side, 8, PanelSize.side, 0),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Padding(
                        padding: const EdgeInsets.only(top: 1),
                        child: PhIconView(PhIcon.info, size: 14, color: t.color.textSecondary),
                      ),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(n, style: t.small.copyWith(color: t.color.textSecondary)),
                      ),
                    ],
                  ),
                ),
              Padding(
                padding: const EdgeInsets.fromLTRB(PanelSize.side - 6, PanelSize.gap - 4, PanelSize.side - 6, 0),
                child: _copying
                    ? Wrap(spacing: ShellSize.actionGap, children: _copyChoices(run))
                    : Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(
                            child: Wrap(spacing: ShellSize.actionGap, children: _actions(run)),
                          ),
                          // Copy at the end, an icon: what the run asks of
                          // the user comes first and keeps to one line.
                          if (run.state != ShellRunState.refused && run.state != ShellRunState.startFailed)
                            ShellAction(
                              icon: PhIcon.copy,
                              label: l.chatShellCopy,
                              compact: true,
                              onTap: run.hasOutput ? () => setState(() => _copying = true) : null,
                            ),
                        ],
                      ),
              ),
            ],
          ),
        ),
      ),
    );
    return AnimatedBuilder(
      animation: _rise,
      builder: (context, child) => FractionalTranslation(
        translation: Offset(0, 1.1 * (1 - Curves.easeOutCubic.transform(_rise.value))),
        child: child,
      ),
      child: panel,
    );
  }

  /// The grip, the status, the pages and close; a fling down closes too.
  Widget _header(ShellRun run, int at, int count) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final ink = t.color.textSecondary;
    final mark = switch (run.state) {
      ShellRunState.starting || ShellRunState.running => Spinner(size: 14, stroke: 1.6, color: ink),
      ShellRunState.done when run.exit == 0 && run.signal == null => PhIconView(
        PhIcon.circleCheck,
        size: 16,
        color: ink,
      ),
      ShellRunState.canceled => PhIconView(PhIcon.square, size: 14, color: ink),
      ShellRunState.refused || ShellRunState.lost => PhIconView(PhIcon.info, size: 16, color: ink),
      // Not kiln red: an exit code is the command's answer, not a call for
      // the user (DESIGN-mobile §10.2).
      _ => PhIconView(PhIcon.circleX, size: 16, color: ink),
    };
    return GestureDetector(
      behavior: HitTestBehavior.translucent,
      onVerticalDragEnd: (d) {
        if ((d.primaryVelocity ?? 0) > 300) widget.onClose();
      },
      child: Padding(
        padding: const EdgeInsets.fromLTRB(PanelSize.side, 0, PanelSize.side - 12, 0),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Center(
              child: Container(
                width: PanelSize.grip.width,
                height: PanelSize.grip.height,
                decoration: BoxDecoration(color: t.color.border, borderRadius: BorderRadius.circular(3)),
              ),
            ),
            SizedBox(
              height: Floating.target,
              child: Row(
                children: [
                  SizedBox(width: 18, child: Center(child: mark)),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      shellStatus(l, run, now),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: t.callout.copyWith(fontSize: 13.5, fontWeight: FontWeight.w600, color: t.color.text),
                    ),
                  ),
                  if (count > 1) ...[
                    Semantics(
                      container: true,
                      child: Target(
                        label: l.chatShellEarlier,
                        width: 36,
                        onTap: at > 0 ? () => widget.onShow(widget.shell.runs[at - 1].key) : null,
                        child: PhIconView(PhIcon.chevronLeft, size: 18, color: at > 0 ? t.color.text : _faint(ink)),
                      ),
                    ),
                    Text(l.chatShellPage(at + 1, count), style: t.figures.copyWith(color: ink)),
                    Semantics(
                      container: true,
                      child: Target(
                        label: l.chatShellLater,
                        width: 36,
                        onTap: at < count - 1 ? () => widget.onShow(widget.shell.runs[at + 1].key) : null,
                        child: PhIconView(
                          PhIcon.chevronRight,
                          size: 18,
                          color: at < count - 1 ? t.color.text : _faint(ink),
                        ),
                      ),
                    ),
                  ],
                  Semantics(
                    container: true,
                    child: Target(
                      label: l.chatShellClose,
                      onTap: widget.onClose,
                      child: PhIconView(PhIcon.x, size: 18, color: ink),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  static Color _faint(Color c) => c.withValues(alpha: c.a * .4);

  List<Widget> _actions(ShellRun run) {
    final l = L10n.of(context);
    final running = !run.ended;
    if (running) {
      return [
        ShellAction(
          icon: PhIcon.square,
          label: l.chatShellStop,
          onTap: run.state == ShellRunState.running ? () => widget.shell.cancel(run.key) : null,
        ),
      ];
    }
    final ran = run.state != ShellRunState.refused && run.state != ShellRunState.startFailed;
    return [
      if (ran)
        ShellAction(
          icon: PhIcon.messageSquareText,
          label: l.chatShellForward(widget.agentName),
          semanticLabel: l.chatShellForwardLabel(widget.agentName),
          filled: true,
          busy: run.forward == ShellForward.busy,
          onTap: run.forwardable && run.forward != ShellForward.busy ? () => widget.onForward(run.key) : null,
        ),
      ShellAction(icon: PhIcon.rotateCw, label: l.chatShellRerun, onTap: () => widget.onRerun(run)),
    ];
  }

  List<Widget> _copyChoices(ShellRun run) {
    final l = L10n.of(context);
    return [
      ShellAction(icon: PhIcon.copy, label: l.chatShellCopyOutput, onTap: () => _copy(run, command: false)),
      ShellAction(icon: PhIcon.squareTerminal, label: l.chatShellCopyAll, onTap: () => _copy(run, command: true)),
      ShellAction(icon: PhIcon.x, label: l.chatShellCopyCancel, onTap: () => setState(() => _copying = false)),
    ];
  }
}

/// One of the panel's actions: a chip, 38 tall and 44 to the finger; the
/// one that hands the result to the agent filled in Inverse; [compact], a
/// round one with only its icon (its label is for assistive technology).
class ShellAction extends StatelessWidget {
  const ShellAction({
    super.key,
    required this.icon,
    required this.label,
    this.semanticLabel,
    this.onTap,
    this.filled = false,
    this.busy = false,
    this.compact = false,
  });
  final PhIcon icon;
  final String label;
  final String? semanticLabel;
  final VoidCallback? onTap;
  final bool filled, busy, compact;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final on = onTap != null;
    final lit = filled && (on || busy);
    final bg = lit ? t.color.inverse : t.chip;
    var ink = lit ? t.color.onInverse : t.color.text;
    if (!on && !busy) ink = t.color.textSecondary.withValues(alpha: t.color.textSecondary.a * .6);
    return Semantics(
      container: true,
      button: true,
      enabled: on,
      label: semanticLabel ?? label,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: Floating.target,
          width: compact ? Floating.target : null,
          child: Center(
            widthFactor: 1,
            child: Container(
              height: ShellSize.actionHeight,
              width: compact ? ShellSize.actionHeight : null,
              padding: compact ? null : const EdgeInsets.only(left: 12, right: 14),
              decoration: BoxDecoration(
                color: bg,
                borderRadius: BorderRadius.circular(ShellSize.actionHeight / 2),
                border: lit ? null : Border.all(color: t.color.hairline),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  if (busy) Spinner(size: 14, stroke: 1.6, color: ink) else PhIconView(icon, size: 16, color: ink),
                  if (!compact) ...[
                    const SizedBox(width: 7),
                    Flexible(
                      child: Text(
                        label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: t.callout.copyWith(fontWeight: FontWeight.w500, color: ink),
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// A run's output (§18.2): monospace in a solid block as the panels'
/// terminal blocks, with output prepared in batches and rows laid out only
/// near the viewport.
/// Lines do not wrap: the block scrolls sideways. Between a long output's
/// head and its tail a line says what was left out. While at its end, it
/// follows what comes.
class ShellOutput extends StatefulWidget {
  const ShellOutput({super.key, required this.run, required this.most});
  final ShellRun run;

  /// The most the block may be tall.
  final double most;

  @override
  State<ShellOutput> createState() => _ShellOutputState();
}

class _ShellOutputState extends State<ShellOutput> {
  static const _slice = 8 * 1024;
  final _lines = ShellLines();
  final _down = ScrollController(), _across = ScrollController();

  /// Showing its last row: it follows what comes.
  bool _atEnd = true;
  int _rows = 0;
  int? _readFrame;
  (double, double)? _advanceFor;
  double _advance = 7;

  @override
  void initState() {
    super.initState();
    _down.addListener(_scrolled);
    _readOutput();
  }

  @override
  void didUpdateWidget(ShellOutput old) {
    super.didUpdateWidget(old);
    if (identical(old.run, widget.run)) return;
    final other = old.run.key != widget.run.key;
    if (other) {
      _atEnd = true;
      if (_across.hasClients) _across.jumpTo(0);
      _toEndSoon();
    }
    if (other || _readFrame == null) _readOutput();
  }

  void _readOutput() {
    final more = _lines.update(widget.run, budget: _slice);
    if (_atEnd && _lines.length != _rows) _toEndSoon();
    _rows = _lines.length;
    if (more && _readFrame == null) {
      _readFrame = WidgetsBinding.instance.scheduleFrameCallback((_) {
        _readFrame = null;
        if (mounted) setState(_readOutput);
      });
    }
  }

  @override
  void dispose() {
    if (_readFrame case final frame?) WidgetsBinding.instance.cancelFrameCallbackWithId(frame);
    _down.dispose();
    _across.dispose();
    super.dispose();
  }

  void _scrolled() {
    final p = _down.position;
    _atEnd = p.pixels >= p.maxScrollExtent - 4;
  }

  void _toEndSoon() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _down.hasClients) _down.jumpTo(_down.position.maxScrollExtent);
    });
  }

  /// A column's width in [style]: what the widest row scrolls sideways by.
  double _advanceOf(TextStyle style, TextScaler scaler) {
    final key = (style.fontSize ?? 12, scaler.scale(1));
    if (_advanceFor == key) return _advance;
    final painter = TextPainter(
      text: TextSpan(text: 'M' * 20, style: style),
      textDirection: TextDirection.ltr,
      textScaler: scaler,
      maxLines: 1,
    )..layout();
    _advance = painter.width / 20;
    painter.dispose();
    _advanceFor = key;
    return _advance;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scaler = MediaQuery.textScalerOf(context);
    final style = t.monoText(ShellSize.outputFont, height: ShellSize.outputLine).copyWith(color: t.color.text);
    final extent = scaler.scale(ShellSize.outputFont) * ShellSize.outputLine;
    const pad = ShellSize.outputPad;
    Widget block(Widget child, double height) => Container(
      height: height,
      clipBehavior: Clip.antiAlias,
      decoration: BoxDecoration(color: t.color.base, borderRadius: BorderRadius.circular(PanelSize.blockRadius)),
      child: child,
    );
    if (_lines.length == 0) {
      return block(
        Padding(
          padding: pad,
          child: Text(
            widget.run.ended ? l.chatShellNoOutput : l.chatShellNoOutputYet,
            maxLines: 1,
            style: style.copyWith(color: t.color.textMuted),
          ),
        ),
        extent + pad.vertical,
      );
    }
    final advance = _advanceOf(style, scaler);
    return LayoutBuilder(
      builder: (context, box) {
        final height = math.min(_lines.length * extent + pad.vertical, math.min(widget.most, box.maxHeight));
        return block(
          LayoutBuilder(
            builder: (context, inner) {
              final shown = inner.maxWidth;
              final width = math.max(shown, _lines.widest * advance + pad.horizontal + 2);
              return SingleChildScrollView(
                controller: _across,
                scrollDirection: Axis.horizontal,
                physics: const ClampingScrollPhysics(),
                child: SizedBox(
                  width: width,
                  height: height,
                  child: ListView.builder(
                    controller: _down,
                    padding: pad,
                    itemExtent: extent,
                    itemCount: _lines.length,
                    itemBuilder: (context, i) {
                      final row = _lines.row(i);
                      if (row == null) return _gap(t, l, shown - pad.horizontal);
                      return Text(row, maxLines: 1, softWrap: false, overflow: TextOverflow.clip, style: style);
                    },
                  ),
                ),
              );
            },
          ),
          height,
        );
      },
    );
  }

  /// What was left out, hairlines on both sides, as wide as the block shows.
  Widget _gap(Tokens t, L10n l, double width) {
    final line = Expanded(child: Container(height: 1, color: t.color.hairline));
    return Align(
      alignment: Alignment.centerLeft,
      child: SizedBox(
        width: width,
        child: Row(
          children: [
            line,
            if (_lines.omitted > 0)
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 8),
                child: Text(
                  l.chatShellOmitted(fileSize(_lines.omitted)),
                  maxLines: 1,
                  style: t.tiny.copyWith(color: t.color.textMuted, height: 1.2),
                ),
              ),
            line,
          ],
        ),
      ),
    );
  }
}

/// Over the input while the panel is closed (§18.3): a command running, or
/// one that ended unseen, its × to put it away. Tapping it opens the panel.
class ShellChip extends StatelessWidget {
  const ShellChip({super.key, required this.run, this.more = 0, required this.onTap, this.onDismiss});
  final ShellRun run;

  /// Others running besides it.
  final int more;
  final VoidCallback onTap;
  final VoidCallback? onDismiss;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final ended = run.ended;
    final command = TextSafe.line(run.command, 80);
    final ink = t.color.textSecondary;
    final words = Text.rich(
      TextSpan(
        children: [
          // Ended, how it ended comes first: the capsule is narrow beside
          // others, and the command is the part that may be cut.
          TextSpan(text: '${ended ? shellShort(l, run) : l.chatShellChipRunning} · '),
          TextSpan(text: command, style: t.monoText(12.5, height: 1.3)),
          if (more > 0) TextSpan(text: ' · ${l.chatShellChipMore(more)}'),
        ],
      ),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: t.callout.copyWith(fontSize: 13, height: 1.3, color: t.color.text),
    );
    return Capsule(
      onTap: onTap,
      // Ended, its × is a button of its own for assistive technology.
      label: ended ? null : l.chatShellChipLabel(command),
      padding: EdgeInsets.only(left: 12, right: ended && onDismiss != null ? 0 : 14),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (ended) PhIconView(PhIcon.squareTerminal, size: 15, color: ink) else Spinner(size: 12, color: ink),
          const SizedBox(width: 8),
          Flexible(child: words),
          if (ended && onDismiss != null)
            Semantics(
              container: true,
              child: Target(
                label: l.chatShellChipDismiss,
                width: 38,
                height: ChatSize.capsule,
                onTap: onDismiss,
                child: PhIconView(PhIcon.x, size: 14, color: ink),
              ),
            ),
        ],
      ),
    );
  }
}
