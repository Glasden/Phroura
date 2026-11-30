import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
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
import 'model_picker.dart' show EffortGauge;
import 'shell_panel.dart' show ShellSize;

enum ComposerEdit { typing, paste, history, other }

/// The input at the bottom (DESIGN-mobile §5.4): a glass capsule, short
/// while the keyboard is down and nothing is in it, open and a few lines
/// tall over the keyboard; the attachment button, the gauge that opens the
/// model picker (ADR-0056), and send, or interrupt while the agent works and
/// nothing is typed or attached. Attachments sit in it above the words
/// (ADR-0055). In command mode (ADR-0134, §18.1) it is a terminal's line:
/// solid, its mark at the left, the command in monospace, run in send's
/// place.
class Composer extends StatefulWidget {
  const Composer({
    super.key,
    required this.controller,
    required this.placeholder,
    required this.running,
    required this.onSend,
    required this.onInterrupt,
    this.focusNode,
    this.open = kAlwaysCompleteAnimation,
    this.hidden = kAlwaysDismissedAnimation,
    this.under = kAlwaysDismissedAnimation,
    this.model,
    this.gauge,
    this.onModel,
    this.switching = false,
    this.messageBlocked = false,
    this.attachments = const [],
    this.sending = false,
    this.onAttach,
    this.attachNeedsText = false,
    this.onRemove,
    this.onRetry,
    this.onFieldTap,
    this.steer = false,
    this.steerNow = false,
    this.onAfterTurn,
    this.mode,
    this.onFill,
    this.fillLabel = '',
    this.command = false,
    this.onRun,
    this.onCommandLeave,
    this.commandHint = '',
    this.onEdit,
    this.canPasteCommand,
    this.onResults,
    this.resultsCount = 0,
  });

  final TextEditingController controller;
  final FocusNode? focusNode;
  final String placeholder;

  /// How open it is (§5.4, ADR-0056): 0 the short capsule with the
  /// keyboard down and nothing in it, 1 open, the words over a row of
  /// buttons. The page moves it between the two, with the keyboard.
  final ValueListenable<double> open;

  /// How far it has gone for the model picker, 0 to 1: what is on it fades;
  /// it keeps its field, its focus and the keyboard.
  final ValueListenable<double> hidden;

  /// How far the effort bar has come out of it, 0 to 1. Above 0 the bar's
  /// glass is this one's, changing shape (§5.4), and this one has none.
  final ValueListenable<double> under;

  /// The words' box when short: after the "+", before the gauge and send.
  static const _foldedLeft = ChatSize.inputPadding + ChatSize.inputButton + 4;
  static const _foldedRight = ChatSize.inputPadding + ChatSize.inputButton + 4 + ChatSize.inputButton + 8;

  static TextStyle _textStyle(Tokens t) => t.body.copyWith(fontSize: 15.5, height: 1.4);

  /// How far the short capsule stands from each side (§5.4): as far as
  /// [ChatSize.inputFolded], nearer on a narrow phone or with large text, so
  /// that [placeholder] keeps to one line; never nearer than the open input.
  static double foldedSide(BuildContext context, {required String placeholder, required double width}) {
    final painter = TextPainter(
      text: TextSpan(text: placeholder, style: _textStyle(Tokens.of(context))),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    final need = _foldedLeft + painter.width + _foldedRight + 2;
    painter.dispose();
    return ((width - need) / 2).clamp(Floating.gap, ChatSize.inputFolded);
  }

  /// The agent works: an empty input offers to interrupt it.
  final bool running;

  /// The model and level in words ("Opus 5.5 很高"), in the gauge's place
  /// when open; null when the record has not said, and the gauge stays.
  final String? model;

  /// Where the gauge's needle points (gaugeAt); null: straight up.
  final double? gauge;

  /// The gauge or the words: open the effort bar. Null: this agent has no
  /// picker, and no gauge shows.
  final VoidCallback? onModel;

  /// A switch is under way: the gauge dims, nothing can be sent or picked.
  final bool switching;
  final bool messageBlocked;
  final VoidCallback? onSend;
  final VoidCallback? onInterrupt;

  /// The files in the input, in order.
  final List<Attachment> attachments;

  /// A send is under way: the button turns, nothing can be taken out.
  final bool sending;

  /// The "+": opens the menu. Null for an agent that takes no files: no "+".
  final VoidCallback? onAttach;

  /// Files alone don't go: the agent needs words with them (ADR-0063).
  final bool attachNeedsText;
  final ValueChanged<String>? onRemove;
  final ValueChanged<String>? onRetry;

  /// The words' area was tapped: the keyboard is wanted.
  final VoidCallback? onFieldTap;

  /// While the agent works, its process takes Phroura's submit chords
  /// (ADR-0098): words still go, steering the turn at its next step. Without
  /// it, or with files in the input, the send is dim while it works.
  final bool steer;

  /// agy: what goes while it works is delivered at once and can't be withdrawn
  /// (ADR-0100); the send says so to a screen reader.
  final bool steerNow;

  /// agy's mode in words when it is one to tell (plan, accept edits), in the
  /// open input's bottom row after the "+" (ADR-0100 §7); null: none.
  final String? mode;

  /// Codex, while it works and takes the chords: queue the words for after
  /// this turn. With words in the input, a capsule saying so takes the
  /// model's place, which can't change while it works anyway.
  final VoidCallback? onAfterTurn;

  /// The placeholder is the prompt the agent suggests (ADR-0119): while
  /// nothing is typed or attached, "填入" in the open input's bottom row puts
  /// it in the input, unsent. [fillLabel] says so to a screen reader.
  final VoidCallback? onFill;
  final String fillLabel;

  /// Command mode (ADR-0134 §1): what is typed runs on the server. The
  /// attachments, the model, the fill and the interrupt are not there; run
  /// is in send's place and the keyboard's action key runs too. The mark at
  /// the left goes back to a message ([onCommandLeave]).
  final bool command;
  final VoidCallback? onRun;
  final VoidCallback? onCommandLeave;

  /// In command mode's bottom row while there are no [onResults]: where the
  /// command runs.
  final String commandHint;

  /// The field's edits, with explicit paste and history actions identified.
  final TextEditingValue Function(TextEditingValue old, TextEditingValue value, ComposerEdit edit)? onEdit;
  final bool Function()? canPasteCommand;

  /// Command mode with runs kept and their panel closed: "结果" in the
  /// bottom row opens it; [resultsCount] says how many to a screen reader.
  final VoidCallback? onResults;
  final int resultsCount;

  @override
  State<Composer> createState() => _ComposerState();
}

class _ComposerState extends State<Composer> {
  var _edit = ComposerEdit.typing;
  late final _formatter = TextInputFormatter.withFunction(
    (old, value) => widget.onEdit?.call(old, value, _edit) ?? value,
  );

  void _editAs(ComposerEdit edit, VoidCallback action) {
    final before = _edit;
    _edit = edit;
    try {
      action();
    } finally {
      _edit = before;
    }
  }

  Future<void> _paste(EditableTextState field, SelectionChangedCause cause) async {
    final controller = widget.controller;
    final canStart = controller.text.isEmpty && widget.canPasteCommand?.call() == true;
    final data = await Clipboard.getData(Clipboard.kTextPlain);
    if (!mounted || !field.mounted || widget.controller != controller || !field.widget.focusNode.hasFocus) return;
    final value = controller.value;
    final selection = value.selection;
    final text = data?.text;
    if (text == null || !selection.isValid || field.widget.readOnly) return;
    final collapsed = value.copyWith(selection: TextSelection.collapsed(offset: selection.end));
    final edit = canStart && value.text.isEmpty ? ComposerEdit.paste : ComposerEdit.other;
    _editAs(edit, () => field.userUpdateTextEditingValue(collapsed.replaced(selection, text), cause));
    if (cause == SelectionChangedCause.toolbar) {
      field.hideToolbar();
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (field.mounted) field.bringIntoView(controller.selection.extent);
      });
    }
  }

  Widget _editMenu(BuildContext context, EditableTextState field) => AdaptiveTextSelectionToolbar.buttonItems(
    anchors: field.contextMenuAnchors,
    buttonItems: [
      for (final item in field.contextMenuButtonItems)
        if (item.kind == ContextMenuButtonKind.paste)
          item.copyWith(onPressed: () => _paste(field, SelectionChangedCause.toolbar))
        else
          item,
    ],
  );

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

  void _tapField() {
    widget.onFieldTap?.call();
    widget.focusNode?.requestFocus();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final words = widget.controller.text.trim().isNotEmpty;
    final attached = widget.attachments.isNotEmpty;
    final ready = readyPaths(widget.attachments) != null;
    final busy = widget.sending || widget.switching;
    final interrupt = widget.onInterrupt != null && !words && !attached && widget.running && !busy;
    // While it works only words go, and only when they can steer.
    final held = widget.running && (!widget.steer || attached);
    final canSend =
        widget.onSend != null &&
        !widget.messageBlocked &&
        (words || attached && !widget.attachNeedsText) &&
        ready &&
        !busy &&
        !held;
    final command = widget.command;
    final afterTurn = !command && widget.onAfterTurn != null && widget.running && widget.steer && words && !attached;
    final fill = !command && widget.onFill != null && !words && !attached && !busy;
    final textStyle = Composer._textStyle(t);
    final input = TextField(
      controller: widget.controller,
      focusNode: widget.focusNode,
      minLines: 1,
      maxLines: ChatSize.inputLines,
      // A command: the action key runs it, and nothing is corrected, guessed
      // or made typographic in it. The keyboard's type changes with the
      // mode, which is what makes the field hand the rest to the keyboard.
      keyboardType: command ? TextInputType.text : TextInputType.multiline,
      textInputAction: command ? TextInputAction.go : TextInputAction.newline,
      onSubmitted: command ? (_) => widget.onRun?.call() : null,
      onEditingComplete: command ? () {} : null,
      autocorrect: !command,
      enableSuggestions: !command,
      smartQuotesType: command ? SmartQuotesType.disabled : null,
      smartDashesType: command ? SmartDashesType.disabled : null,
      inputFormatters: [_formatter],
      contextMenuBuilder: _editMenu,
      style: command
          ? t.monoText(ShellSize.inputFont, height: ShellSize.inputLine).copyWith(color: t.color.text)
          : textStyle,
      cursorColor: t.color.text,
      onTap: widget.onFieldTap,
      // One line, short or open: the page makes room for it (foldedSide), and
      // past that it ends in an ellipsis rather than growing a line.
      decoration: InputDecoration.collapsed(
        hintText: widget.placeholder,
        hintMaxLines: 1,
        hintStyle: textStyle.copyWith(color: t.color.textSecondary, overflow: TextOverflow.ellipsis),
      ),
    );
    final field = Actions(
      actions: {
        PasteTextIntent: CallbackAction<PasteTextIntent>(
          onInvoke: (intent) {
            final field = FocusManager.instance.primaryFocus?.context?.findAncestorStateOfType<EditableTextState>();
            return field == null ? null : _paste(field, intent.cause);
          },
        ),
        UndoTextIntent: _RestoreEdit<UndoTextIntent>(_editAs),
        RedoTextIntent: _RestoreEdit<RedoTextIntent>(_editAs),
      },
      child: input,
    );
    final cards = attached
        ? Padding(
            key: const ValueKey('cards'),
            padding: const EdgeInsets.only(top: 12, left: 12, right: 12),
            child: AttachmentStrip(
              attachments: widget.attachments,
              locked: widget.sending,
              onRemove: widget.onRemove ?? (_) {},
              onRetry: widget.onRetry ?? (_) {},
            ),
          )
        : null;
    final plus = Target(
      label: l.chatAttach,
      width: ChatSize.inputButton,
      height: ChatSize.inputButton,
      onTap: widget.onAttach,
      child: const AttachPlus(),
    );
    final canRun = command && words && widget.onRun != null;
    final send = command
        ? _SendButton(interrupt: false, sending: false, run: true, enabled: canRun, onTap: widget.onRun)
        : _SendButton(
            interrupt: interrupt,
            steering: widget.running && widget.steer && !interrupt,
            steerNow: widget.steerNow,
            sending: widget.sending,
            enabled: canSend || interrupt,
            onTap: interrupt ? widget.onInterrupt : widget.onSend,
          );
    final plusShown = widget.onAttach != null && !command;
    final modeShown = widget.mode != null && !command;
    return AnimatedBuilder(
      animation: Listenable.merge([widget.open, widget.hidden, widget.under]),
      builder: (context, _) {
        final o = widget.open.value;
        // What is on it goes first, in the first part of the picker's motion.
        final shown = 1 - (widget.hidden.value * 1.6).clamp(0.0, 1.0);
        double at(double folded, double open) => folded + (open - folded) * o;
        const edge = ChatSize.inputPadding, button = ChatSize.inputButton;
        // The words: centered in the short capsule between its buttons; open,
        // across the top over the buttons' row.
        // With no "+", the words start where they do open.
        final left = !plusShown ? ChatSize.inputTextSide : Composer._foldedLeft;
        // In command mode the words start after the mark.
        final markRoom = command ? ShellSize.mark + 8 - 4 : 0.0;
        final textPad = EdgeInsets.fromLTRB(
          at(left, ChatSize.inputTextSide + markRoom),
          at(ChatSize.inputFoldedTop, ChatSize.inputOpenTop),
          at(Composer._foldedRight, ChatSize.inputTextSide),
          at(ChatSize.inputFoldedTop, edge + button + ChatSize.inputRowGap),
        );
        return Glass(
          radius: at(ChatSize.input / 2, ChatSize.inputOpenRadius),
          fade: widget.under.value > 0 ? 0 : 1,
          content: shown,
          child: ConstrainedBox(
            constraints: BoxConstraints(minHeight: at(ChatSize.input, ChatSize.inputOpen)),
            child: LayoutBuilder(
              builder: (context, box) => Stack(
                children: [
                  Positioned.fill(
                    child: GestureDetector(behavior: HitTestBehavior.opaque, onTap: _tapField),
                  ),
                  // Command mode's ground: the terminal's, solid, as the
                  // output's block in the panel (§18.1). It comes and goes by
                  // its color, not an Opacity, being in the glass.
                  Positioned.fill(
                    child: IgnorePointer(
                      child: TweenAnimationBuilder<double>(
                        tween: Tween(end: command ? 1 : 0),
                        duration: ChatSize.inputMotion,
                        curve: ChatSize.inputCurve,
                        builder: (context, k, _) => k == 0
                            ? const SizedBox.shrink()
                            : DecoratedBox(
                                decoration: BoxDecoration(
                                  color: t.color.base.withValues(alpha: t.color.base.a * k),
                                  borderRadius: BorderRadius.circular(at(ChatSize.input / 2, ChatSize.inputOpenRadius)),
                                  border: Border.all(color: t.color.border.withValues(alpha: t.color.border.a * k)),
                                ),
                              ),
                      ),
                    ),
                  ),
                  // One shape with or without attachments, open or not: the
                  // field keeps its element, and so the keyboard and what is
                  // being typed.
                  Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      ?cards,
                      KeyedSubtree(
                        key: const ValueKey('input'),
                        child: Padding(padding: textPad, child: field),
                      ),
                    ],
                  ),
                  if (command)
                    Positioned(
                      left: ChatSize.inputTextSide - 4 - (Floating.target - ShellSize.mark) / 2,
                      top: at(ChatSize.inputFoldedTop, ChatSize.inputOpenTop) - (Floating.target - ShellSize.mark) / 2,
                      child: _CommandMark(onTap: widget.onCommandLeave),
                    ),
                  if (command && o > 0)
                    Positioned(
                      left: edge + 2,
                      right: edge + button + 8,
                      bottom: edge,
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: widget.onResults != null
                            ? _ResultsChip(open: o, count: widget.resultsCount, onTap: widget.onResults)
                            : SizedBox(
                                height: button,
                                child: Padding(
                                  padding: const EdgeInsets.only(left: 8),
                                  child: Align(
                                    alignment: Alignment.centerLeft,
                                    child: Text(
                                      widget.commandHint,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: t.caption.copyWith(
                                        color: t.color.textSecondary.withValues(alpha: t.color.textSecondary.a * o),
                                      ),
                                    ),
                                  ),
                                ),
                              ),
                      ),
                    ),
                  if (plusShown) Positioned(left: edge, bottom: edge, child: plus),
                  if (modeShown && o > 0)
                    Positioned(
                      left: !plusShown ? edge : edge + button + 6,
                      bottom: edge + (button - ModeChip.height) / 2,
                      child: ModeChip(words: widget.mode!, shown: o),
                    ),
                  if (fill && o > 0)
                    Positioned(
                      left:
                          (!plusShown ? edge : edge + button + 6) +
                          (!modeShown ? 0 : ModeChip.widthOf(context, widget.mode!) + 6),
                      bottom: edge,
                      child: FillChip(open: o, label: widget.fillLabel, onTap: widget.onFill),
                    ),
                  if (afterTurn)
                    Positioned(
                      right: edge + button + 4,
                      bottom: edge,
                      child: AfterTurnChip(open: o, onTap: busy || !canSend ? null : widget.onAfterTurn),
                    )
                  else if (widget.onModel != null && !command)
                    Positioned(
                      right: edge + button + 4,
                      bottom: edge,
                      child: ConstrainedBox(
                        constraints: BoxConstraints(
                          maxWidth: math.max(
                            button,
                            box.maxWidth -
                                edge * 2 -
                                button * 2 -
                                8 -
                                (!modeShown ? 0 : ModeChip.widthOf(context, widget.mode!) + 6) -
                                (fill ? FillChip.widthOf(context) + 6 : 0),
                          ),
                        ),
                        child: ModelButton(
                          open: o,
                          words: widget.model,
                          gauge: widget.gauge,
                          dim: widget.switching,
                          onTap: busy ? null : widget.onModel,
                        ),
                      ),
                    ),
                  Positioned(right: edge, bottom: edge, child: send),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}

/// Let Flutter restore its own undo history while identifying the edit as a
/// restoration. EditableText sends it through the same formatter as typing.
class _RestoreEdit<T extends Intent> extends Action<T> {
  _RestoreEdit(this.editAs);
  final void Function(ComposerEdit, VoidCallback) editAs;

  @override
  void invoke(T intent) => editAs(ComposerEdit.history, () => callingAction?.invoke(intent));
}

/// The gauge, and when open the model and level in its place (§5.4).
class ModelButton extends StatelessWidget {
  const ModelButton({
    super.key,
    required this.open,
    required this.words,
    required this.gauge,
    required this.dim,
    this.onTap,
  });
  final double open;
  final String? words;
  final double? gauge;
  final bool dim;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final o = open;
    // Faded by its color, not an Opacity: an Opacity inside the glass is a
    // layer of its own (glass.dart, Lens).
    final ink = t.color.textSecondary.withValues(alpha: t.color.textSecondary.a * (dim ? .45 : 1));
    final w = words;
    // Open, the words take the gauge's place: they come in where they will
    // stand, at its right, as it fades and shrinks a little where it stands.
    // Neither moves: what moves with the words' width only follows the input
    // a little behind, and shows (the keyboard's tail of motion became a
    // crawl). With no words yet the gauge stays, to be tapped.
    final gone = w == null ? 0.0 : o;
    final gaugeInk = ink.withValues(alpha: ink.a * (1 - gone * 1.6).clamp(0.0, 1.0));
    final wordsInk = ink.withValues(alpha: ink.a * ((o - .35) / .65).clamp(0.0, 1.0));
    return Semantics(
      button: true,
      enabled: onTap != null,
      label: l.chatModel(w ?? ''),
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: ChatSize.inputButton,
          // As wide as the gauge's square, or as the words as far as the input
          // has opened: the words draw past it while it grows, only taps keep
          // to it.
          child: Stack(
            alignment: Alignment.centerRight,
            clipBehavior: Clip.none,
            children: [
              if (w != null && o > 0)
                Align(
                  alignment: Alignment.centerRight,
                  widthFactor: o,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 8),
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 220),
                      child: Text(
                        w,
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.fade,
                        style: t.callout.copyWith(height: 1.3, color: wordsInk),
                      ),
                    ),
                  ),
                ),
              if (gone < 1)
                SizedBox.square(
                  dimension: ChatSize.inputButton,
                  child: Center(
                    child: EffortGauge(size: ChatSize.inputGauge * (1 - gone * .3), at: gauge, color: gaugeInk),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// agy's mode, told and not switched (ADR-0100 §7): a quiet chip, never
/// kiln red. Faded by its colors, not an Opacity, being on the glass.
class ModeChip extends StatelessWidget {
  const ModeChip({super.key, required this.words, this.shown = 1});
  final String words;
  final double shown;

  static const height = 26.0;
  static const _side = 10.0;
  static TextStyle _style(Tokens t) => t.caption.copyWith(fontSize: 12.5, height: 1.2);

  static double widthOf(BuildContext context, String words) {
    final painter = TextPainter(
      text: TextSpan(text: words, style: _style(Tokens.of(context))),
      textDirection: TextDirection.ltr,
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    final w = painter.width;
    painter.dispose();
    return w + _side * 2 + 2;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    Color fade(Color c) => c.withValues(alpha: c.a * shown.clamp(0.0, 1.0));
    return Semantics(
      label: l.chatModeNote(words),
      excludeSemantics: true,
      child: Container(
        height: height,
        padding: const EdgeInsets.symmetric(horizontal: _side),
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: fade(t.chip),
          borderRadius: BorderRadius.circular(height / 2),
          border: Border.all(color: fade(t.color.hairline)),
        ),
        child: Text(words, maxLines: 1, style: _style(t).copyWith(color: fade(t.color.textSecondary))),
      ),
    );
  }
}

class _SendButton extends StatelessWidget {
  const _SendButton({
    required this.interrupt,
    required this.sending,
    required this.enabled,
    this.steering = false,
    this.steerNow = false,
    this.run = false,
    this.onTap,
  });
  final bool interrupt, sending, enabled;

  /// Command mode's run (ADR-0134): a chevron, a shell's prompt.
  final bool run;

  /// The agent works and the words steer it (ADR-0098): said so to a screen
  /// reader; it looks like any send.
  final bool steering;

  /// agy's steering is delivered at once (ADR-0100).
  final bool steerNow;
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
      onTap: enabled ? onTap : null,
      label: run
          ? l.chatShellRun
          : sending
          ? l.chatSending
          : (interrupt ? l.chatInterrupt : (steering ? (steerNow ? l.chatSteerNow : l.chatSteer) : l.chatSend)),
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        excludeFromSemantics: true,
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
              : PhIconView(run ? PhIcon.chevronRight : PhIcon.arrowUp, size: 18, color: ink),
        ),
      ),
    );
  }
}

/// Command mode's mark at the input's left end (§18.1): the ! the user
/// typed, become a small Inverse square with a terminal in it, as tall as
/// the first line. Tapping it goes back to a message.
class _CommandMark extends StatelessWidget {
  const _CommandMark({this.onTap});
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      label: L10n.of(context).chatShellMark,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox.square(
          dimension: Floating.target,
          child: Center(
            child: Container(
              width: ShellSize.mark,
              height: ShellSize.mark,
              decoration: BoxDecoration(
                color: t.color.inverse,
                borderRadius: BorderRadius.circular(ShellSize.markRadius),
              ),
              alignment: Alignment.center,
              child: PhIconView(PhIcon.squareTerminal, size: 14, color: t.color.onInverse),
            ),
          ),
        ),
      ),
    );
  }
}

/// "结果" in command mode's bottom row while runs are kept and their panel
/// is closed: a chip like "填入", coming in as the input opens.
class _ResultsChip extends StatelessWidget {
  const _ResultsChip({required this.open, required this.count, this.onTap});
  final double open;
  final int count;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final shown = ((open - .35) / .65).clamp(0.0, 1.0);
    final ink = t.color.text.withValues(alpha: t.color.text.a * shown);
    final quiet = t.color.textSecondary.withValues(alpha: t.color.textSecondary.a * shown);
    return Semantics(
      container: true,
      button: true,
      label: l.chatShellResultsLabel(count),
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: shown > .5 ? onTap : null,
        child: SizedBox(
          height: ChatSize.inputButton,
          child: Center(
            widthFactor: 1,
            child: Container(
              height: ChatSize.afterTurn,
              padding: const EdgeInsets.only(left: 10, right: 12),
              decoration: BoxDecoration(
                color: t.chip.withValues(alpha: t.chip.a * shown),
                borderRadius: BorderRadius.circular(ChatSize.afterTurn / 2),
                border: Border.all(color: t.color.hairline.withValues(alpha: t.color.hairline.a * shown)),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  PhIconView(PhIcon.history, size: 14, color: quiet),
                  const SizedBox(width: 6),
                  Text(l.chatShellResults, maxLines: 1, style: t.callout.copyWith(height: 1.3, color: ink)),
                  const SizedBox(width: 6),
                  Text('$count', style: t.figures.copyWith(color: quiet)),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// "这一轮之后" in the model's place (ADR-0098, DESIGN-mobile §5.4): Codex
/// queues the words for after the running turn, withdrawable until then. A
/// chip, not glass: glass inside the input's content would lose its
/// material. It comes in as the input opens, like the model's words.
class AfterTurnChip extends StatelessWidget {
  const AfterTurnChip({super.key, required this.open, this.onTap});
  final double open;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final ink = onTap == null ? t.color.textSecondary : t.color.text;
    final shown = ((open - .35) / .65).clamp(0.0, 1.0);
    return Semantics(
      button: true,
      enabled: onTap != null,
      label: l.chatAfterTurnLabel,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: ChatSize.inputButton,
          child: Center(
            widthFactor: 1,
            child: Container(
              height: ChatSize.afterTurn,
              padding: const EdgeInsets.symmetric(horizontal: 12),
              decoration: BoxDecoration(
                color: t.chip.withValues(alpha: t.chip.a * shown),
                borderRadius: BorderRadius.circular(ChatSize.afterTurn / 2),
              ),
              alignment: Alignment.center,
              child: Text(
                l.chatAfterTurn,
                maxLines: 1,
                style: t.callout.copyWith(height: 1.3, color: ink.withValues(alpha: ink.a * shown)),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// "填入" in the open input's bottom row while its placeholder is the prompt
/// the agent suggests (ADR-0119, DESIGN-mobile §5.4): puts it in the input,
/// to change or send. A chip like "这一轮之后", not glass, coming in as the
/// input opens; it can be tapped once it has mostly come.
class FillChip extends StatelessWidget {
  const FillChip({super.key, required this.open, required this.label, this.onTap});
  final double open;
  final String label;
  final VoidCallback? onTap;

  static const _side = 12.0;
  static TextStyle _style(Tokens t) => t.callout.copyWith(height: 1.3);

  static double widthOf(BuildContext context) {
    final painter = TextPainter(
      text: TextSpan(text: L10n.of(context).chatFill, style: _style(Tokens.of(context))),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    final w = painter.width;
    painter.dispose();
    return w + _side * 2 + 2;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final shown = ((open - .35) / .65).clamp(0.0, 1.0);
    final tap = shown > .5 ? onTap : null;
    final ink = t.color.text;
    return Semantics(
      button: true,
      enabled: tap != null,
      label: label,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: tap,
        child: SizedBox(
          height: ChatSize.inputButton,
          child: Center(
            widthFactor: 1,
            child: Container(
              height: ChatSize.afterTurn,
              padding: const EdgeInsets.symmetric(horizontal: _side),
              decoration: BoxDecoration(
                color: t.chip.withValues(alpha: t.chip.a * shown),
                borderRadius: BorderRadius.circular(ChatSize.afterTurn / 2),
              ),
              alignment: Alignment.center,
              child: Text(
                l.chatFill,
                maxLines: 1,
                style: _style(t).copyWith(color: ink.withValues(alpha: ink.a * shown)),
              ),
            ),
          ),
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

/// Back to the newest line, while the user reads further up (§5.2): a round
/// glass button with an arrow, as tall as the capsules, its name only for
/// assistive technology. While the agent works at what lies below, the ring
/// of a working session turns inside its edge. It takes touches over
/// [ToLatestButton.box], wider than it looks.
class ToLatestButton extends StatelessWidget {
  const ToLatestButton({super.key, required this.onTap, this.working = false});
  final VoidCallback onTap;
  final bool working;

  /// The touch target (§1 rule 5); the glass is a capsule's height across.
  static const box = 44.0;
  static const _side = ChatSize.capsule;

  /// Between the ring and the glass's edge, clear of its rim.
  static const _ringInset = 2.5;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      label: L10n.of(context).chatToLatest,
      child: Pressable(
        onTap: onTap,
        builder: (context, lift) => SizedBox.square(
          dimension: box,
          child: Center(
            child: Glass(
              radius: _side / 2,
              lift: lift,
              child: SizedBox.square(
                dimension: _side,
                child: Stack(
                  alignment: Alignment.center,
                  children: [
                    PhIconView(PhIcon.arrowDown, size: 18, color: t.color.text),
                    if (working)
                      Positioned.fill(
                        child: Padding(
                          padding: const EdgeInsets.all(_ringInset),
                          child: WorkingRing(color: t.color.textSecondary),
                        ),
                      ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
