import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatSpan, TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/prompt.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../chat/markdown.dart';
import 'parts.dart';
import 'term_block.dart';

export 'parts.dart' show PromptAnsweredBubble, PromptGoneChip;

// DESIGN-mobile §6 (canvas D4, H3, I1–I8). The chat page places
// these:
//
// - Follow StoreScope.of(context).prompts.watch(sessionId). While it holds a
//   prompt, the panel stands over the chat's bottom, left and right at
//   Floating.gap, its bottom over the gesture bar (and the keyboard, while
//   another answer is typed); the input and the row over it give way. Cap
//   its height below the top controls: its middle scrolls.
// - Once shown, take the panel away only on onLater or onEnd: it reports
//   how the box went (answered here, elsewhere, or closed for the user's own
//   words), which a plain watch cannot tell.
// - onLater folds it into PromptLaterChip in the row over the input; tapping
//   the chip brings the panel back. PromptEndKind.elsewhere shows
//   PromptGoneChip there for PromptGoneChip.shown. PromptEndKind.wordsUnsent
//   puts the words back into the chat's input.
// - Codex never gets a panel (§6.1): the source has no prompt for it.

/// How the box went, for the chat page.
enum PromptEndKind {
  /// Answered here; the conversation shows the answer from the transcript.
  answered,

  /// It went before it was answered here (§6.5).
  elsewhere,

  /// Closed for the user's own words, which went as a message (§6.3).
  words,

  /// Closed for the user's own words, which did not go: they belong in the
  /// chat's input again, with [PromptEnd.reason].
  wordsUnsent,
}

@immutable
class PromptEnd {
  const PromptEnd(this.kind, {this.question, this.answer, this.words, this.reason, this.pasted = false});
  final PromptEndKind kind;

  /// Answered: the question and the option chosen. Untrusted text. [answer]
  /// is null when the box was closed or its page moved on without a choice
  /// (a dialog's Esc, an unrecognized box's keys, a multiple choice page).
  final String? question, answer;

  /// The user's own words.
  final String? words;

  /// Why the words did not go (protocol §6.20).
  final NotSent? reason;

  /// Something already sits in the agent's input.
  final bool pasted;
}

/// The waiting-for-you panel of [sessionId], risen from the chat's bottom
/// (§6.1): strong glass lit in kiln red, the box's upper part, the question,
/// the choices, "write another answer", and one button that sends. Shows
/// nothing while the session has no prompt.
///
/// For 500 ms after it shows, and after the box changes under it, nothing
/// in it answers the finger and its button shows disabled, then fades in
/// (DESIGN §3.2 rule 8). Not modal: no scrim, no keyboard of its own.
class PromptPanel extends StatefulWidget {
  const PromptPanel({
    super.key,
    required this.sessionId,
    this.preselect,
    required this.onLater,
    this.onEnd,
    this.switchTarget,
  });

  final String sessionId;

  /// The option the user tapped on a Messages card (§3.3).
  final int? preselect;

  /// "Later": the chat page folds the panel into [PromptLaterChip].
  final VoidCallback onLater;

  /// The box went (§6.3, §6.5): the chat page takes the panel away.
  final ValueChanged<PromptEnd>? onEnd;

  /// The phone's own model switch is under way (DESIGN-mobile §5.4,
  /// ADR-0056): a dialog now is the confirmation its command raised, shown
  /// with its choices like any box, in plain glass; the words name what it
  /// switches to. Null otherwise.
  final String? switchTarget;

  /// How long the panel ignores the finger after it shows or changes.
  static const arming = Duration(milliseconds: 500);
  static const fadeIn = Duration(milliseconds: 180);
  static const rise = Duration(milliseconds: 280);

  @override
  State<PromptPanel> createState() => _PromptPanelState();
}

/// The same ticks on two reads of one page ([PromptView.sameForm]).
bool _sameTicks(PromptView a, PromptView b) {
  for (var i = 0; i < a.options.length && i < b.options.length; i++) {
    if (a.options[i].checked != b.options[i].checked) return false;
  }
  return true;
}

/// What is under way.
enum _Doing { nothing, answering, ticking, next, words, moving, closing }

/// Why nothing was pressed (§6.5).
enum _Notice {
  changed,
  redrawn,
  busy,
  offline,
  inMode,
  noAgent,
  unknown,

  /// chat.fill (ADR-0083): the box's own input already holds words.
  draft,

  /// chat.fill: the cursor did not reach the input; nothing was typed.
  focus,

  /// chat.fill: the words went in but did not show; nothing was submitted.
  unconfirmed,
  other;

  static _Notice of(NotSent r) => switch (r) {
    NotSent.changed => changed,
    NotSent.busy => busy,
    NotSent.offline => offline,
    NotSent.inMode => inMode,
    NotSent.noAgent || NotSent.background => noAgent,
    NotSent.unknown => unknown,
    NotSent.draft => draft,
    NotSent.focus => focus,
    NotSent.unconfirmed => unconfirmed,
    _ => other,
  };
}

class _PromptPanelState extends State<PromptPanel> with TickerProviderStateMixin {
  late final _fade = AnimationController(vsync: this, duration: PromptPanel.fadeIn);

  /// Rising from the chat's bottom (§12).
  late final _rise = AnimationController(vsync: this, duration: PromptPanel.rise)..forward();
  final _words = TextEditingController();
  Timer? _armTimer, _clock;
  PromptWatch? _watch;
  ConnectionSource? _link;
  PhoneStore? _store;

  PromptView? _view;
  int? _selected;
  bool _preselected = false;
  _Doing _doing = _Doing.nothing;
  int? _ticking;
  _Notice? _notice;
  bool _armed = false;
  bool _online = true;
  bool _ended = false;
  bool _all = false, _raw = false;

  /// The words this panel put into this page's own input (§6.4).
  String? _filled;

  PromptSource get _source => _store!.prompts;
  String get _id => widget.sessionId;

  /// Another answer is written and takes the button. A multiple choice page
  /// with its own input keeps its "next": the words go in with it (§6.4).
  bool _wordsMode(PromptView v) =>
      v.takesWords && _words.text.trim().isNotEmpty && _selected == null && !(v.multi && v.input != null);

  @override
  void initState() {
    super.initState();
    _words.addListener(_typed);
    _clock = Timer.periodic(const Duration(seconds: 30), (_) {
      if (mounted) setState(() {});
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Reduced motion: in place at once (§12). No fade: a backdrop under an
    // opacity layer would show nothing behind the glass.
    if (MediaQuery.disableAnimationsOf(context)) _rise.value = 1;
    final store = StoreScope.of(context);
    if (identical(store, _store)) return;
    _detach();
    _store = store;
    _watch = store.prompts.watch(_id)..addListener(_onScreen);
    _link = store.linkOf(_id)?..addListener(_onLink);
    _online = _link?.value.state == LinkState.online;
    _show(_watch!.value, arm: true);
  }

  void _detach() {
    _watch?.removeListener(_onScreen);
    _watch?.close();
    _link?.removeListener(_onLink);
  }

  @override
  void dispose() {
    _detach();
    _armTimer?.cancel();
    _clock?.cancel();
    _fade.dispose();
    _rise.dispose();
    _words.dispose();
    super.dispose();
  }

  void _typed() {
    // Writing another answer takes the place of a choice (§6.3).
    if (_words.text.trim().isNotEmpty && _selected != null) _selected = null;
    setState(() {});
  }

  /// Starts the 500 ms in which nothing answers the finger.
  void _arm() {
    _armTimer?.cancel();
    _armed = false;
    _fade.value = 0;
    _armTimer = Timer(PromptPanel.arming, () {
      if (!mounted) return;
      setState(() => _armed = true);
      _fade.forward();
    });
  }

  /// Takes [v] as what the screen shows. The selection stays while the
  /// choices are the same; [expected] changes (a tick, a cursor key) do not
  /// start the 500 ms again, others do.
  void _show(PromptView? v, {bool expected = false, bool arm = false, _Notice? notice}) {
    if (v == null) {
      _view = null;
      return;
    }
    final old = _view;
    final same = old != null && v.sameForm(old);
    if (!same) {
      _selected = null;
      _filled = null;
      _all = _raw = false;
    }
    _view = v;
    if (!_preselected && !v.multi && v.recognized) {
      _preselected = true;
      final p = widget.preselect;
      if (p != null && p >= 0 && p < v.options.length) _selected = p;
    }
    if (notice != null) _notice = notice;
    final moved = old == null || !v.sameScreen(old);
    if (arm || (moved && !expected)) _arm();
  }

  void _onScreen() {
    // An action under way reads the screen itself when it is done.
    if (_doing != _Doing.nothing || _ended) return;
    final v = _watch!.value;
    if (v == null) {
      if (_view != null) _end(const PromptEnd(PromptEndKind.elsewhere));
      return;
    }
    setState(() => _show(v));
  }

  void _onLink() {
    final online = _link!.value.state == LinkState.online;
    if (online == _online) return;
    setState(() => _online = online);
    if (online) _reread();
  }

  /// Back online: read the box again; the user taps again (§6.5).
  Future<void> _reread() async {
    final v = await _watch!.reread();
    if (!mounted || _ended || _doing != _Doing.nothing) return;
    if (v == null) {
      if (_view != null) _end(const PromptEnd(PromptEndKind.elsewhere));
      return;
    }
    setState(() => _show(v, arm: true));
  }

  void _end(PromptEnd e) {
    if (_ended) return;
    setState(() => _ended = true);
    widget.onEnd?.call(e);
  }

  void _start(_Doing d) => setState(() {
    _doing = d;
    _notice = null;
  });

  void _pick(int i) => setState(() {
    _selected = _selected == i ? null : i;
    _notice = null;
  });

  /// Presses [keys]. [answer] says whether the box should go (an answer, a
  /// page's end) or only move (a tick, a cursor key). True when they went.
  Future<bool> _press(List<String> keys, _Doing doing, {bool answer = true, String? answered, int? tick}) async {
    final v = _view!;
    final token = v.token;
    if (token == null) return false;
    _start(doing);
    if (tick != null) setState(() => _ticking = tick);
    final r = await _source.sendKeys(_id, token: token, keys: keys);
    if (!mounted) return false;
    if (!r.sent) {
      await _failed(r.reason!, v);
      return false;
    }
    final now = await _watch!.reread(after: token);
    if (!mounted) return true;
    setState(() {
      _doing = _Doing.nothing;
      _ticking = null;
    });
    if (now == null) {
      _end(
        answer
            ? PromptEnd(PromptEndKind.answered, question: v.question, answer: answered)
            : const PromptEnd(PromptEndKind.elsewhere),
      );
      return true;
    }
    // Another box (the next question, the next request) starts the 500 ms
    // again; a tick or a cursor moving does not.
    setState(() => _show(now, expected: !answer && now.sameForm(v), arm: answer));
    return true;
  }

  /// The box went while nothing was answered here: words written for it go
  /// back to the chat's input (§6.5); otherwise it was answered elsewhere.
  void _gone(NotSent reason) {
    final words = _words.text.trim();
    _end(
      words.isEmpty
          ? const PromptEnd(PromptEndKind.elsewhere)
          : PromptEnd(PromptEndKind.wordsUnsent, words: words, reason: reason),
    );
  }

  Future<void> _failed(NotSent reason, PromptView before) async {
    if (reason == NotSent.draft || reason == NotSent.focus || reason == NotSent.unconfirmed) {
      // The box's input may hold something now, or its cursor moved: show
      // what is there, and say why (§6.5).
      final now = await _watch!.reread();
      if (!mounted) return;
      setState(() => _doing = _Doing.nothing);
      if (now == null) {
        _gone(reason);
        return;
      }
      setState(() => _show(now, arm: true, notice: _Notice.of(reason)));
      return;
    }
    if (reason == NotSent.changed || reason == NotSent.idle || reason == NotSent.running) {
      // The box changed or went: read what is there now.
      final now = await _watch!.reread();
      if (!mounted) return;
      setState(() {
        _doing = _Doing.nothing;
        _ticking = null;
      });
      if (now == null) {
        _gone(reason);
        return;
      }
      final redrawn = now.sameForm(before);
      setState(() => _show(now, arm: true, notice: redrawn ? _Notice.redrawn : _Notice.changed));
      return;
    }
    setState(() {
      _doing = _Doing.nothing;
      _ticking = null;
      _notice = _Notice.of(reason);
    });
  }

  /// "Write another answer" (§6.3): into the box's own input when it has one
  /// (chat.fill, ADR-0083), as this box's answer; otherwise the box is closed
  /// and the words go as a message.
  Future<void> _sendWords() async {
    final v = _view!;
    final token = v.token;
    final text = _words.text.trim();
    if (token == null || text.isEmpty || !v.takesWords) return;
    _start(_Doing.words);
    if (v.input != null) {
      final r = await _source.fill(_id, token: token, text: text);
      if (!mounted) return;
      if (r.sent) {
        final now = await _watch!.reread(after: token);
        if (!mounted) return;
        setState(() => _doing = _Doing.nothing);
        if (now == null) {
          _end(PromptEnd(PromptEndKind.answered, question: v.question, answer: text));
          return;
        }
        _words.clear();
        setState(() => _show(now, arm: true));
        return;
      }
      // An older helper, or a box it does not fill: the old way, if a key
      // closes the box.
      if (r.reason != NotSent.noInput || v.cancel.isEmpty) return _failed(r.reason!, v);
    }
    await _closeAndSend(v, token, text);
  }

  /// The old way (ADR-0050 §3): close the box, then send the words.
  Future<void> _closeAndSend(PromptView v, String token, String text) async {
    final r = await _source.answerInWords(_id, token: token, cancel: v.cancel, text: text);
    if (!mounted) return;
    if (r.closing != null) return _failed(r.closing!, v);
    setState(() => _doing = _Doing.nothing);
    _end(
      r.sending == null
          ? PromptEnd(PromptEndKind.words, words: text)
          : PromptEnd(PromptEndKind.wordsUnsent, words: text, reason: r.sending, pasted: r.pasted),
    );
  }

  /// A multiple choice page's "next" (§6.4). Written words go into the box's
  /// own input first, then [PromptView.next] goes on the screen read after
  /// it. Words this panel already put into this page's input (a "next" that
  /// did not go) are not filled again.
  Future<void> _next(PromptView v) async {
    final text = _words.text.trim();
    final input = v.input;
    final filled = input != null && _filled == text && input.text != null && input.checked != false;
    if (text.isEmpty || input == null || filled) {
      if (await _press(v.next, _Doing.next) && filled) _afterNext(v);
      return;
    }
    final token = v.token;
    if (token == null) return;
    _start(_Doing.next);
    final r = await _source.fill(_id, token: token, text: text);
    if (!mounted) return;
    if (!r.sent) {
      if (r.reason == NotSent.noInput) return _closeAndSend(v, token, text);
      return _failed(r.reason!, v);
    }
    _filled = text;
    final now = await _watch!.reread(after: token);
    if (!mounted) return;
    setState(() => _doing = _Doing.nothing);
    if (input.submit) {
      if (now == null) {
        _end(PromptEnd(PromptEndKind.answered, question: v.question, answer: text));
        return;
      }
      _words.clear();
      setState(() => _show(now, arm: true));
      return;
    }
    if (now == null) {
      _gone(NotSent.changed);
      return;
    }
    // Go on only with the page the user saw, its ticks too, and the words in
    // its ticked input; otherwise show it, and they tap again.
    final same = now.sameForm(v) && _sameTicks(now, v);
    final words = now.input?.text != null && now.input?.checked != false;
    if (!same || !words || now.next.isEmpty) {
      setState(() => _show(now, arm: true, notice: now.sameForm(v) ? _Notice.redrawn : _Notice.changed));
      return;
    }
    setState(() => _show(now, expected: true));
    if (await _press(now.next, _Doing.next)) _afterNext(now);
  }

  /// After a page's "next" went: the words that answered it leave the field
  /// once another page shows.
  void _afterNext(PromptView page) {
    if (mounted && !_ended && _view != null && !_view!.sameForm(page)) _words.clear();
  }

  @override
  Widget build(BuildContext context) {
    final v = _view;
    if (v == null || _ended) return const SizedBox.shrink();
    final l = L10n.of(context);
    final dialog = v.kind == WaitKind.dialog;
    final label = _own(v)
        ? l.answerPanelSwitch
        : dialog
        ? l.answerPanelDialog
        : !v.recognized
        ? l.answerPanelUnknown
        : v.plan != null || v.planCut
        ? l.answerPanelPlan
        : v.kind == WaitKind.question
        ? l.answerPanelQuestion
        : l.answerPanelPermission;
    final panel = Semantics(
      container: true,
      label: label,
      explicitChildNodes: true,
      child: Glass(
        radius: PanelSize.radius,
        strong: true,
        warm: !dialog,
        child: AbsorbPointer(
          absorbing: !_armed,
          child: Padding(
            padding: const EdgeInsets.only(top: PanelSize.top, bottom: PanelSize.bottom),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _header(v),
                Flexible(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.symmetric(horizontal: PanelSize.side),
                    child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: _middle(v)),
                  ),
                ),
                ..._pinned(v),
              ],
            ),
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

  bool get _busy => _doing != _Doing.nothing;

  /// The box is the confirmation the phone's own switch raised.
  bool _own(PromptView v) => v.kind == WaitKind.dialog && widget.switchTarget != null;

  /// A dialog shown as one: the screen and Esc (§6.6).
  bool _plainDialog(PromptView v) => v.kind == WaitKind.dialog && !(_own(v) && v.recognized);

  /// The grip, the status and "later" (§6.1). Dragging it down is "later".
  Widget _header(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final dialog = v.kind == WaitKind.dialog;
    const gripTop = 0.0;
    final statusTop = PanelSize.grip.height + PanelSize.gap - 2;
    final status = t.callout.copyWith(
      fontSize: 13,
      fontWeight: FontWeight.w600,
      height: 1.4,
      color: dialog ? t.color.text : t.color.accentInk,
    );
    final words = _own(v)
        ? TextSpan(text: l.answerSwitchStatus, style: status)
        : dialog
        ? TextSpan(text: l.answerDialogStatus, style: status)
        : _statusSpan(v, status);
    return LayoutBuilder(builder: (context, box) => _headerBody(v, box.maxWidth, words, gripTop, statusTop));
  }

  /// The header laid out at [width]: the status line as tall as its words
  /// need at the user's text size (§11), two lines at most.
  Widget _headerBody(PromptView v, double width, TextSpan words, double gripTop, double statusTop) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final dialog = v.kind == WaitKind.dialog;
    final textWidth = width - PanelSize.side * 2 - Floating.target - 16;
    final tp = TextPainter(
      text: words,
      maxLines: 2,
      textDirection: TextDirection.ltr,
      textScaler: MediaQuery.textScalerOf(context),
    )..layout(maxWidth: textWidth > 0 ? textWidth : 0);
    final line = tp.height > PanelSize.statusLine ? tp.height : PanelSize.statusLine;
    tp.dispose();
    final height = statusTop + line + PanelSize.gap;
    return GestureDetector(
      behavior: HitTestBehavior.translucent,
      onVerticalDragEnd: _busy
          ? null
          : (d) {
              if ((d.primaryVelocity ?? 0) > 300) widget.onLater();
            },
      child: SizedBox(
        height: height,
        child: Stack(
          children: [
            Positioned(
              top: gripTop,
              left: 0,
              right: 0,
              child: Center(
                child: Container(
                  width: PanelSize.grip.width,
                  height: PanelSize.grip.height,
                  decoration: BoxDecoration(color: t.color.border, borderRadius: BorderRadius.circular(3)),
                ),
              ),
            ),
            Positioned(
              top: statusTop,
              left: PanelSize.side,
              right: PanelSize.side + 44,
              height: line,
              child: Row(
                children: [
                  Dot(dialog ? t.color.textSecondary : t.color.accentDot),
                  const SizedBox(width: 8),
                  Expanded(child: Text.rich(words, maxLines: 2, overflow: TextOverflow.ellipsis)),
                ],
              ),
            ),
            if (!_busy)
              Positioned(
                top: statusTop + line / 2 - Floating.target / 2,
                right: PanelSize.side - 8,
                height: Floating.target,
                child: Semantics(
                  button: true,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: widget.onLater,
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 8),
                      child: Center(
                        child: Text(
                          dialog ? l.answerCollapse : l.answerLater,
                          style: t.control.copyWith(fontWeight: FontWeight.w400, color: t.color.textSecondary),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  /// "Waiting for your answer · 2 minutes", the number in monospace.
  TextSpan _statusSpan(PromptView v, TextStyle style) {
    final l = L10n.of(context);
    final store = _store!;
    DateTime? since;
    for (final s in store.sessions.sessions) {
      if (s.id == _id) since = s.waitingSince;
    }
    final word = v.kind == WaitKind.question ? l.answerStatusQuestion : l.answerStatusPermission;
    if (since == null) return TextSpan(text: word, style: style);
    final waited = store.now().difference(since);
    final ago = waited.inMinutes < 1
        ? l.answerWaitedJustNow
        : waited.inMinutes < 60
        ? l.answerWaitedMinutes(waited.inMinutes)
        : l.answerWaitedHours(waited.inHours);
    final figures = Tokens.of(context).monoText(13).copyWith(color: style.color, letterSpacing: 0);
    final m = RegExp(r'\d+').firstMatch(ago);
    return TextSpan(
      style: style,
      children: [
        TextSpan(text: '$word · '),
        if (m == null)
          TextSpan(text: ago)
        else ...[
          TextSpan(text: ago.substring(0, m.start)),
          TextSpan(text: m.group(0), style: figures),
          TextSpan(text: ago.substring(m.end)),
        ],
      ],
    );
  }

  List<Widget> _middle(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final out = <Widget>[];
    void add(Widget w, {double gap = PanelSize.gap}) {
      if (out.isNotEmpty) out.add(SizedBox(height: gap));
      out.add(w);
    }

    final note = t.callout.copyWith(fontSize: 13, height: 1.4, color: t.color.textSecondary);
    final notice = _noticeWidget();
    if (notice != null) add(notice);

    if (_own(v)) add(Text(l.answerSwitchNote(widget.switchTarget!), style: note));
    if (_plainDialog(v)) {
      if (!_own(v)) add(Text(l.answerDialogNote, style: note));
      add(TermBlock(_whole(v), semanticLabel: l.answerRawLabel));
      return out;
    }
    if (!v.recognized) {
      add(Text(l.answerUnknownNote, style: note));
      add(TermBlock(_whole(v), semanticLabel: l.answerRawLabel));
      add(_cursorKeys(v));
      add(Text(l.answerKeysHint, style: note.copyWith(fontSize: 12.5)), gap: 8);
      return out;
    }

    if (v.tabs.isNotEmpty) add(PromptTabsRow(v.tabs));

    final upper = v.upper;
    final hasBlock = v.plan != null || upper.isNotEmpty;
    if (v.plan != null) {
      add(_planBlock(v));
    } else if (upper.isNotEmpty) {
      final count = TermBlock.countRows(upper);
      final long = count > TermBlock.collapseAfter;
      add(
        _raw
            ? TermBlock(_whole(v), semanticLabel: l.answerRawLabel)
            : v.planCut
            ? _screenPlan(upper, collapsed: long && !_all)
            : TermBlock(upper, collapsed: long && !_all, semanticLabel: l.answerFrameLabel),
      );
      out.add(const SizedBox(height: 2));
      out.add(
        Wrap(
          spacing: 16,
          children: [
            if (long && !_raw)
              _toggle(_all ? l.answerCollapse : l.answerExpandAll(count), () => setState(() => _all = !_all)),
            _toggle(_raw ? l.answerCollapseRaw : l.answerExpandRaw, () => setState(() => _raw = !_raw)),
          ],
        ),
      );
    }

    final q = TextSafe.line(v.question, formTextMost);
    final size = !hasBlock
        ? 21.0
        : q.runes.length > 60
        ? 17.0
        : 19.0;
    add(
      Semantics(
        header: true,
        child: Text(
          q,
          style: t.body.copyWith(fontSize: size, fontWeight: FontWeight.w600, height: 1.3),
        ),
      ),
      gap: hasBlock ? 2 : PanelSize.gap,
    );
    if (v.multi) add(Text(l.answerMultiHint, style: note), gap: 6);

    final locked = _busy || !_online;
    final options = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < v.options.length; i++) ...[
          if (i > 0) const SizedBox(height: PanelSize.optionGap),
          OptionRow(
            option: v.options[i],
            multi: v.multi,
            selected: v.multi ? v.options[i].checked == true : _selected == i,
            syncing: _ticking == i,
            onTap: locked
                ? null
                : v.multi
                ? () => _press(v.options[i].keys, _Doing.ticking, answer: false, tick: i)
                : () => _pick(i),
          ),
        ],
      ],
    );
    add(
      Semantics(
        container: true,
        child: Opacity(
          opacity: (_doing == _Doing.answering || _doing == _Doing.words || !_online) ? .5 : 1,
          child: options,
        ),
      ),
    );
    return out;
  }

  /// The whole box, choices and key hints too (§6.2, §6.6).
  List<TermLine> _whole(PromptView v) {
    final lines = v.lines.isNotEmpty
        ? v.lines
        : [
            for (final f in v.frame) [ChatSpan(text: f)],
          ];
    if (lines.isNotEmpty && isTopEdge(lineText(lines.first))) return lines.sublist(1);
    return lines;
  }

  Widget _toggle(String label, VoidCallback onTap) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: Floating.target,
          child: Align(
            alignment: Alignment.centerLeft,
            widthFactor: 1,
            child: Text(label, style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary)),
          ),
        ),
      ),
    );
  }

  /// The plan from the transcript, in Markdown (§6.2).
  Widget _planBlock(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final plan = v.plan!;
    final rows = plan.trimRight().split('\n').length;
    final header = Row(
      children: [
        PhIconView(PhIcon.fileText, size: 14, color: t.color.textMuted),
        const SizedBox(width: 6),
        Text(l.answerPlanHeader(rows), style: t.caption.copyWith(color: t.color.textMuted)),
      ],
    );
    return _PlanBlock(
      header: header,
      expanded: _all,
      body: _raw
          ? TermBlock(_whole(v), semanticLabel: l.answerRawLabel)
          : ChatMarkdown(plan, small: true, readOnly: true),
      raw: _raw,
      onToggle: () => setState(() => _all = !_all),
      onRaw: () => setState(() => _raw = !_raw),
    );
  }

  /// The plan when only the screen has it: the box's rows under a header
  /// that says so (§6.2).
  Widget _screenPlan(List<TermLine> upper, {required bool collapsed}) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.only(left: 2, bottom: 6),
          child: Row(
            children: [
              PhIconView(PhIcon.fileText, size: 14, color: t.color.textMuted),
              const SizedBox(width: 6),
              Expanded(
                child: Text(l.answerPlanScreenOnly, style: t.caption.copyWith(color: t.color.textMuted)),
              ),
            ],
          ),
        ),
        TermBlock(upper, collapsed: collapsed, semanticLabel: l.answerFrameLabel),
      ],
    );
  }

  Widget _cursorKeys(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final can = !_busy && _online && v.token != null;
    Widget key(String name, Widget child, {String? label}) => Expanded(
      child: PlainButton(
        height: PanelSize.keyHeight,
        radius: PanelSize.keyRadius,
        semanticLabel: label,
        onTap: can ? () => _press([name], _Doing.moving, answer: false) : null,
        child: child,
      ),
    );
    return Semantics(
      container: true,
      label: l.answerKeysLabel,
      child: Row(
        children: [
          key('Up', const PhIconView(PhIcon.chevronUp, size: 20), label: l.answerKeyUp),
          const SizedBox(width: 8),
          key('Down', const PhIconView(PhIcon.chevronDown, size: 20), label: l.answerKeyDown),
          const SizedBox(width: 8),
          key('Tab', Text('Tab', style: t.monoText(13).copyWith(letterSpacing: 0))),
        ],
      ),
    );
  }

  Widget? _noticeWidget() {
    final l = L10n.of(context);
    return switch (_notice) {
      null => null,
      _Notice.changed => PanelNotice(icon: PhIcon.rotateCw, title: l.answerChangedTitle, body: l.answerChangedBody),
      _Notice.redrawn => PanelNotice(icon: PhIcon.rotateCw, title: l.answerRedrawnTitle),
      _Notice.busy => PanelNotice(icon: PhIcon.squareTerminal, title: l.answerBusyTitle, body: l.answerBusyBody),
      _Notice.offline => PanelNotice(icon: PhIcon.wifiOff, title: l.answerOfflineTitle, body: l.answerOfflineBody),
      _Notice.inMode => PanelNotice(icon: PhIcon.info, title: l.answerInModeTitle, body: l.answerInModeBody),
      _Notice.noAgent => PanelNotice(icon: PhIcon.info, title: l.answerNoAgentTitle, body: l.answerNoAgentBody),
      _Notice.unknown => PanelNotice(
        icon: PhIcon.info,
        title: l.answerUnknownStateTitle,
        body: l.answerOtherReasonBody,
      ),
      _Notice.draft => PanelNotice(
        icon: PhIcon.squareTerminal,
        title: l.answerDraftTitle,
        body: l.answerInTerminalBody,
      ),
      _Notice.focus => PanelNotice(icon: PhIcon.rotateCw, title: l.answerFocusTitle, body: l.answerFocusBody),
      _Notice.unconfirmed => PanelNotice(
        icon: PhIcon.squareTerminal,
        title: l.answerUnconfirmedTitle,
        body: l.answerInTerminalBody,
      ),
      _Notice.other => PanelNotice(icon: PhIcon.info, title: l.answerOtherReasonTitle, body: l.answerOtherReasonBody),
    };
  }

  /// "Write another answer" and the button, pinned under the middle (§6.1).
  List<Widget> _pinned(PromptView v) {
    final l = L10n.of(context);
    Widget pad(Widget w) =>
        Padding(padding: const EdgeInsets.fromLTRB(PanelSize.side, PanelSize.gap, PanelSize.side, 0), child: w);
    if (_plainDialog(v)) {
      if (!_online) return [pad(_button(l.answerWaitingLink, null, filled: false, busy: true))];
      if (_doing == _Doing.closing) return [pad(_button(l.answerSendingWords, null, busy: true))];
      return [pad(_button(l.answerDialogEsc, v.cancel.isEmpty ? null : () => _press(v.cancel, _Doing.closing)))];
    }
    if (!v.recognized) return [pad(_escEnter(v))];
    // The switch's own box: its choices are all there is to say.
    if (_own(v)) return [pad(_answerButton(v))];
    // No input of its own and no key that closes it (agy's file boxes): its
    // choices are all that can answer it.
    return [if (v.takesWords) pad(_field(v)), pad(_answerButton(v))];
  }

  Widget _field(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final plan = v.plan != null || v.planCut || v.input?.kind == InputKind.revise;
    return Semantics(
      textField: true,
      label: l.answerOther,
      child: Container(
        constraints: const BoxConstraints(minHeight: PanelSize.fieldHeight),
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
        decoration: BoxDecoration(
          color: t.chip,
          borderRadius: BorderRadius.circular(PanelSize.fieldRadius),
          border: Border.all(color: t.color.border),
        ),
        alignment: Alignment.centerLeft,
        child: TextField(
          controller: _words,
          enabled: !_busy && _online,
          minLines: 1,
          maxLines: 4,
          style: t.body.copyWith(height: 1.6),
          cursorColor: t.color.text,
          decoration: InputDecoration.collapsed(
            hintText: plan ? l.answerOtherPlanHint : l.answerOtherHint,
            hintStyle: t.body.copyWith(height: 1.6, color: t.color.textSecondary),
          ),
        ),
      ),
    );
  }

  /// The one button that sends, faded in after the 500 ms.
  Widget _button(String label, VoidCallback? onTap, {PhIcon? icon, bool filled = true, bool busy = false}) =>
      AnimatedBuilder(
        animation: _fade,
        builder: (context, _) => MainButton(
          label: label,
          icon: icon,
          filled: filled,
          busy: busy,
          arming: busy ? 1 : _fade.value,
          onTap: _armed && filled && !busy && !_busy ? onTap : null,
        ),
      );

  Widget _answerButton(PromptView v) {
    final l = L10n.of(context);
    if (!_online) return _button(l.answerWaitingLink, null, filled: false, busy: true);
    if (_wordsMode(v) || _doing == _Doing.words) {
      if (_doing == _Doing.words) {
        return _button(v.input != null ? l.answerSending : l.answerSendingWords, null, busy: true);
      }
      final label = switch (v.input?.kind) {
        InputKind.answer => l.answerWithWords,
        InputKind.deny => l.answerDenyWithWords,
        InputKind.revise => l.answerReviseWithWords,
        null => l.answerSendWords,
      };
      return _button(label, _sendWords, icon: PhIcon.arrowUp);
    }
    if (v.multi) {
      if (_doing == _Doing.ticking || _doing == _Doing.next) {
        return _button(l.answerSyncing, null, filled: false, busy: true);
      }
      // Words for the box's own input are an answer too (§6.4).
      final input = v.input;
      final words =
          input != null &&
          (_words.text.trim().isNotEmpty || ((input.text ?? '').trim().isNotEmpty && input.checked != false));
      final any = words || v.options.any((o) => o.checked == true);
      if (!any) return _button(l.answerCheckFirst, null, filled: false);
      final last = v.tabs.isEmpty ? null : v.tabs.indexWhere((t) => t.state == TabState.current) == v.tabs.length - 2;
      final label = switch (last) {
        null => l.answerNextStep,
        true => l.answerNextReview,
        false => l.answerNext,
      };
      return _button(label, v.next.isEmpty ? null : () => _next(v), icon: PhIcon.arrowRight);
    }
    if (_doing == _Doing.answering) return _button(l.answerSending, null, busy: true);
    final i = _selected;
    if (i == null) return _button(l.answerChooseFirst, null, filled: false);
    final o = v.options[i];
    final name = TextSafe.line(o.label, formTextMost);
    final label = name.runes.length <= 28 ? l.answerChoose(name) : l.answerChooseNth(i + 1);
    return _button(label, () => _press(o.keys, _Doing.answering, answered: o.label), icon: PhIcon.arrowUp);
  }

  /// An unrecognized box's answers: Esc and Enter (§6.6). No digits: one
  /// might answer at once.
  Widget _escEnter(PromptView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    if (!_online) return _button(l.answerWaitingLink, null, filled: false, busy: true);
    final can = _armed && !_busy && v.token != null;
    final esc = AnimatedBuilder(
      animation: _fade,
      builder: (context, _) => PlainButton(
        onTap: can ? () => _press(v.cancel, _Doing.closing) : null,
        child: _doing == _Doing.closing
            ? const Spinner(size: 13)
            : Text(l.answerEsc, style: t.body.copyWith(fontWeight: FontWeight.w500, height: 1.3)),
      ),
    );
    final enter = _doing == _Doing.answering
        ? _button(l.answerSending, null, busy: true)
        : _button(l.answerEnter, () => _press(const ['Enter'], _Doing.answering));
    if (v.cancel.isEmpty) return enter;
    // Side by side while their words fit; one over the other when large
    // text would not (§11).
    final stacked = MediaQuery.textScalerOf(context).scale(16) > 22;
    if (stacked) {
      return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [enter, const SizedBox(height: 8), esc]);
    }
    return Row(
      children: [
        Expanded(child: esc),
        const SizedBox(width: 8),
        Expanded(flex: 2, child: enter),
      ],
    );
  }
}

/// The plan's block: a header, the plan in Markdown, faded at the bottom
/// until expanded, and the two toggles under it (§6.2).
class _PlanBlock extends StatelessWidget {
  const _PlanBlock({
    required this.header,
    required this.body,
    required this.expanded,
    required this.raw,
    required this.onToggle,
    required this.onRaw,
  });

  final Widget header, body;
  final bool expanded, raw;
  final VoidCallback onToggle, onRaw;

  static const collapsedHeight = 196.0;
  static const fade = .4;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    Widget content = body;
    if (!expanded && !raw) {
      content = ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: collapsedHeight),
        child: ClipRect(
          child: Stack(
            children: [
              SingleChildScrollView(physics: const NeverScrollableScrollPhysics(), child: body),
              Positioned(
                left: 0,
                right: 0,
                bottom: 0,
                height: collapsedHeight * fade,
                child: IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [t.color.base.withValues(alpha: 0), t.color.base],
                      ),
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      );
    }
    Widget toggle(String label, VoidCallback onTap) => Semantics(
      button: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: Floating.target,
          child: Align(
            alignment: Alignment.centerLeft,
            widthFactor: 1,
            child: Text(label, style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary)),
          ),
        ),
      ),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        raw
            ? content
            : DecoratedBox(
                decoration: BoxDecoration(
                  color: t.color.base,
                  borderRadius: BorderRadius.circular(PanelSize.blockRadius),
                ),
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [header, const SizedBox(height: 6), content],
                  ),
                ),
              ),
        const SizedBox(height: 2),
        Wrap(
          spacing: 16,
          children: [
            if (!raw) toggle(expanded ? l.answerCollapsePlan : l.answerExpandPlan, onToggle),
            toggle(raw ? l.answerCollapseRaw : l.answerExpandRaw, onRaw),
          ],
        ),
      ],
    );
  }
}

/// The panel folded by "later": a capsule above the input; tapping it opens
/// the panel again (§6.1).
class PromptLaterChip extends StatelessWidget {
  const PromptLaterChip({super.key, required this.sessionId, required this.onTap});

  final String sessionId;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final kind = StoreScope.of(context).prompts.current(sessionId)?.kind;
    if (kind == null) return const SizedBox.shrink();
    return LaterChip(kind: kind, onTap: onTap);
  }
}
