import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatSpan, TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/models.dart';
import '../../state/prompt.dart';
import '../../state/spawns.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../prompt/parts.dart';
import '../prompt/term_block.dart';

// DESIGN-mobile §17.2. The chat page places the panel where the prompt
// panel goes (§6.1) while StoreScope.of(context).spawns has a card on the
// session, and takes it away when the card ends; "later" folds it into
// SpawnLaterChip, and a card that ended elsewhere shows SpawnEndChip for a
// while.

/// How long after a card's end the chat page still shows its chip.
const spawnEndShown = Duration(seconds: 4);

/// The prompt's lines shown before "expand" (§17.2).
const _promptLines = 6;

/// A spawn card risen from the chat's bottom (§17.2): the children, the
/// ticks that apply, the two choices and one button that answers.
///
/// For 500 ms after it shows, and after the card changes under it, nothing
/// in it answers the finger and its button shows disabled, then fades in
/// (DESIGN §3.2 rule 8). Not modal.
class SpawnPanel extends StatefulWidget {
  const SpawnPanel({super.key, required this.card, this.preselect, required this.onLater});

  final SpawnCard card;

  /// The choice tapped on the Messages card: true for allow.
  final bool? preselect;

  final VoidCallback onLater;

  @override
  State<SpawnPanel> createState() => _SpawnPanelState();
}

class _SpawnPanelState extends State<SpawnPanel> with TickerProviderStateMixin {
  late final _rise = AnimationController(vsync: this, duration: const Duration(milliseconds: 320))..forward();
  late final _arming = AnimationController(vsync: this, duration: const Duration(milliseconds: 220));
  Timer? _armTimer;
  bool _armed = false;

  bool? _allow;
  bool _trust = false, _places = false;
  bool _busy = false, _failed = false;
  final _promptOpen = <int>{};
  final _systemOpen = <int>{};
  final _coversOpen = <int>{};

  @override
  void initState() {
    super.initState();
    _allow = widget.preselect;
    _arm();
  }

  @override
  void didUpdateWidget(SpawnPanel old) {
    super.didUpdateWidget(old);
    if (old.card.requestId != widget.card.requestId) {
      _allow = null;
      _trust = _places = _busy = _failed = false;
      _promptOpen.clear();
      _systemOpen.clear();
      _coversOpen.clear();
      _arm();
    }
  }

  @override
  void dispose() {
    _armTimer?.cancel();
    _rise.dispose();
    _arming.dispose();
    super.dispose();
  }

  void _arm() {
    _armTimer?.cancel();
    _armed = false;
    _arming.value = 0;
    _armTimer = Timer(const Duration(milliseconds: 500), () {
      if (!mounted) return;
      setState(() => _armed = true);
      _arming.forward();
    });
  }

  Future<void> _submit() async {
    final allow = _allow;
    if (allow == null || _busy) return;
    setState(() {
      _busy = true;
      _failed = false;
    });
    final r = await StoreScope.of(context).spawns
        .answer(widget.card, allow: allow, trust: allow && _trust, allowPlaces: allow && _places);
    if (!mounted) return;
    // Sent or gone: the card ends and the chat page takes the panel away.
    if (r == SpawnAnswer.failed) {
      setState(() {
        _busy = false;
        _failed = true;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final card = widget.card;
    final panel = Semantics(
      container: true,
      label: l.spawnStatus,
      explicitChildNodes: true,
      child: Glass(
        radius: PanelSize.radius,
        strong: true,
        warm: true,
        child: AbsorbPointer(
          absorbing: !_armed,
          child: Padding(
            padding: const EdgeInsets.only(top: PanelSize.top, bottom: PanelSize.bottom),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _header(card),
                Flexible(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.symmetric(horizontal: PanelSize.side),
                    child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: _middle(card)),
                  ),
                ),
                ..._pinned(card),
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

  /// The grip, the status, "later", and the line that the desktop has the
  /// card too.
  Widget _header(SpawnCard card) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final status = t.callout.copyWith(fontSize: 13, fontWeight: FontWeight.w600, height: 1.4, color: t.color.accentInk);
    final waited = store.now().difference(card.came);
    final ago = waited.inMinutes < 1 ? l.answerWaitedJustNow : l.answerWaitedMinutes(waited.inMinutes);
    return GestureDetector(
      behavior: HitTestBehavior.translucent,
      onVerticalDragEnd: _busy
          ? null
          : (d) {
              if ((d.primaryVelocity ?? 0) > 300) widget.onLater();
            },
      child: Padding(
        padding: const EdgeInsets.fromLTRB(PanelSize.side, 0, PanelSize.side - 8, PanelSize.gap),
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
                  Dot(t.color.accentDot),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text('${l.spawnStatus} · $ago', style: status, maxLines: 2, overflow: TextOverflow.ellipsis),
                  ),
                  if (!_busy)
                    Semantics(
                      button: true,
                      child: GestureDetector(
                        behavior: HitTestBehavior.opaque,
                        onTap: widget.onLater,
                        child: Padding(
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                          child: Center(
                            child: Text(
                              l.answerLater,
                              style: t.control.copyWith(fontWeight: FontWeight.w400, color: t.color.textSecondary),
                            ),
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
            if (card.offered)
              Padding(
                padding: const EdgeInsets.only(right: 8),
                child: Text(l.spawnOffered, style: t.caption.copyWith(color: t.color.textSecondary)),
              ),
          ],
        ),
      ),
    );
  }

  List<Widget> _middle(SpawnCard card) {
    final l = L10n.of(context);
    final trustable = <String>{
      for (final c in card.children)
        if (c.trustable) c.presetId,
    }.toList();
    final places = <String>{
      for (final c in card.children)
        if (c.outside) c.place,
    }.toList();
    final ticksOn = _allow != false && !_busy;
    return [
      for (var i = 0; i < card.children.length; i++) ...[
        if (i > 0) const SizedBox(height: PanelSize.optionGap),
        _child(i, card.children[i]),
      ],
      if (trustable.isNotEmpty || places.isNotEmpty) const SizedBox(height: PanelSize.gap),
      if (trustable.isNotEmpty)
        _tick(
          PromptOption(
            trustable.length == 1 ? l.spawnTrustOne : l.spawnTrustMany,
            description: trustable.map((p) => TextSafe.line(p, 64)).join('、'),
          ),
          _trust && ticksOn,
          ticksOn ? () => setState(() => _trust = !_trust) : null,
        ),
      if (places.isNotEmpty) ...[
        if (trustable.isNotEmpty) const SizedBox(height: PanelSize.optionGap),
        _tick(
          PromptOption(
            places.length == 1 ? l.spawnAllowPlace : l.spawnAllowPlaces,
            description: places.map((p) => TextSafe.middlePath(p, 48)).join('\n'),
          ),
          _places && ticksOn,
          ticksOn ? () => setState(() => _places = !_places) : null,
        ),
      ],
      const SizedBox(height: PanelSize.gap),
      _choice(PromptOption(l.spawnAllow), true),
      const SizedBox(height: PanelSize.optionGap),
      _choice(PromptOption(l.spawnDeny), false),
      const SizedBox(height: PanelSize.gap),
    ];
  }

  Widget _tick(PromptOption option, bool on, VoidCallback? onTap) => Opacity(
    opacity: onTap == null ? .45 : 1,
    child: OptionRow(option: option, selected: on, multi: true, onTap: onTap),
  );

  Widget _choice(PromptOption option, bool allow) => OptionRow(
    option: option,
    selected: _allow == allow,
    multi: false,
    onTap: _busy ? null : () => setState(() => _allow = _allow == allow ? null : allow),
  );

  /// One child's block (§17.2).
  Widget _child(int i, SpawnChild c) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final secondary = t.caption.copyWith(color: t.color.textSecondary);
    final heading = t.label.copyWith(color: t.color.textMuted, letterSpacing: .2);
    final promptLines = c.prompt.split('\n');
    final promptOpen = _promptOpen.contains(i);
    final systemOpen = _systemOpen.contains(i);
    final coversOpen = _coversOpen.contains(i);
    final systemLines = c.system.isEmpty ? 0 : c.system.split('\n').length;
    Widget label(String s) => Padding(
      padding: const EdgeInsets.only(top: 12, bottom: 6),
      child: Text(s, style: heading),
    );
    Widget toggle(String s, VoidCallback onTap) => Semantics(
      button: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: SizedBox(
          height: 36,
          child: Align(
            alignment: Alignment.centerLeft,
            child: Text(
              s,
              style: t.caption.copyWith(color: t.color.text, fontWeight: FontWeight.w500),
            ),
          ),
        ),
      ),
    );
    return DecoratedBox(
      decoration: BoxDecoration(color: t.chip, borderRadius: BorderRadius.circular(PanelSize.optionRadius)),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(14, 12, 14, 8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                AgentMark(AgentKind.of(c.kind), size: 18, color: t.color.text),
                const SizedBox(width: 8),
                Flexible(
                  child: Text(
                    TextSafe.line(c.presetId, 64),
                    style: t.monoText(13.5, weight: FontWeight.w600, height: 1.3).copyWith(color: t.color.text),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                const SizedBox(width: 8),
                Text(c.mode == 'exec' ? l.spawnModeExec : l.spawnModeTui, style: secondary),
              ],
            ),
            const SizedBox(height: 2),
            Text(TextSafe.line(c.name, 64), style: secondary, maxLines: 1, overflow: TextOverflow.ellipsis),
            if (c.changed.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(l.spawnChanged(c.changed.map((f) => _field(l, f)).join('、')), style: secondary),
              ),
            label(l.spawnRun),
            TermBlock(_lines(c.run.isEmpty ? c.command : c.run)),
            // Trust pins every command and the system prompt as passed, not
            // only this run: show them before the user ticks it (§17.2).
            if (c.trustable) ...[
              toggle(
                '${l.spawnCovers}  ${coversOpen ? '−' : '+'}',
                () => setState(() => coversOpen ? _coversOpen.remove(i) : _coversOpen.add(i)),
              ),
              if (coversOpen) ...[
                // Whole values: a cut line could hide where two commands differ.
                for (final (field, value) in [
                  (SpawnField.command, c.command),
                  (SpawnField.resume, c.resume),
                  (SpawnField.delegateCommand, c.delegateCommand),
                  (SpawnField.delegateResume, c.delegateResume),
                ])
                  if (value.isNotEmpty) ...[label(_field(l, field)), TermBlock(_lines(value))],
                if (c.systemPayload.isNotEmpty) ...[
                  label(_field(l, SpawnField.systemPayload)),
                  TermBlock(_lines(c.systemPayload)),
                  if (c.systemCut)
                    Padding(
                      padding: const EdgeInsets.only(top: 4),
                      child: Text(l.spawnSystemCut, style: t.caption.copyWith(color: t.color.textMuted)),
                    ),
                ],
                const SizedBox(height: 4),
              ],
            ],
            label(l.spawnWhere),
            Wrap(
              crossAxisAlignment: WrapCrossAlignment.center,
              spacing: 8,
              runSpacing: 4,
              children: [
                Text(
                  TextSafe.middlePath(c.cwd, 52),
                  style: t.monoText(12.5, height: 1.4).copyWith(color: t.color.text),
                ),
                if (c.worktree.isNotEmpty)
                  DecoratedBox(
                    decoration: BoxDecoration(
                      border: Border.all(color: t.color.border),
                      borderRadius: BorderRadius.circular(8),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                      child: Text(l.spawnWorktree, style: t.label.copyWith(color: t.color.textSecondary)),
                    ),
                  ),
              ],
            ),
            if (c.outside)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(l.spawnOutside, style: secondary),
              ),
            if (c.round > 1 && c.replaces.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(l.spawnRound(c.round, TextSafe.line(c.replaces, 64)), style: secondary),
              ),
            if (c.recentInput && c.replaces.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(l.spawnRecentInput(TextSafe.line(c.replaces, 64)), style: secondary),
              ),
            if (c.prompt.isNotEmpty) ...[
              label(l.spawnTask),
              TermBlock(_lines(c.prompt), collapsed: !promptOpen && promptLines.length > _promptLines),
              if (promptLines.length > _promptLines)
                toggle(promptOpen ? l.spawnCollapse : l.spawnExpand, () {
                  setState(() => promptOpen ? _promptOpen.remove(i) : _promptOpen.add(i));
                }),
              if (c.truncated)
                Padding(
                  padding: const EdgeInsets.only(top: 4),
                  child: Text(
                    l.spawnCut((c.promptBytes / 1024).ceil()),
                    style: t.caption.copyWith(color: t.color.textMuted),
                  ),
                ),
            ],
            if (c.writes.isNotEmpty) _pair(l.spawnWrites, c.writes),
            if (c.checks.isNotEmpty) _pair(l.spawnChecks, c.checks),
            if (systemLines > 0) ...[
              toggle(
                '${l.spawnSystem(systemLines)}  ${systemOpen ? '−' : '+'}',
                () => setState(() => systemOpen ? _systemOpen.remove(i) : _systemOpen.add(i)),
              ),
              if (systemOpen) ...[
                TermBlock(_lines(c.system)),
                if (c.systemCut)
                  Padding(
                    padding: const EdgeInsets.only(top: 4),
                    child: Text(l.spawnSystemCut, style: t.caption.copyWith(color: t.color.textMuted)),
                  ),
                const SizedBox(height: 8),
              ],
            ],
          ],
        ),
      ),
    );
  }

  /// "May write  internal/auth/**", the values in monospace.
  Widget _pair(String name, List<String> values) {
    final t = Tokens.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: 10),
      child: Text.rich(
        TextSpan(
          children: [
            TextSpan(
              text: '$name  ',
              style: t.caption.copyWith(color: t.color.textMuted),
            ),
            TextSpan(
              text: values.map((v) => TextSafe.line(v, 200)).join('  '),
              style: t.monoText(12.5, height: 1.4).copyWith(color: t.color.text),
            ),
          ],
        ),
      ),
    );
  }

  List<Widget> _pinned(SpawnCard card) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final allow = _allow;
    final label = _busy
        ? l.spawnSending
        : allow == null
        ? l.spawnChoose
        : allow
        ? l.spawnAllowButton(card.children.length)
        : l.spawnDeny;
    return [
      if (_failed)
        Padding(
          padding: const EdgeInsets.fromLTRB(PanelSize.side, 0, PanelSize.side, 8),
          child: Text(l.spawnFailed, style: t.caption.copyWith(color: t.color.danger)),
        ),
      Padding(
        padding: const EdgeInsets.symmetric(horizontal: PanelSize.side),
        child: AnimatedBuilder(
          animation: _arming,
          builder: (context, _) => MainButton(
            label: label,
            busy: _busy,
            filled: allow != null,
            arming: _armed ? _arming.value : 0,
            onTap: allow == null || _busy || !_armed ? null : _submit,
          ),
        ),
      ),
    ];
  }

  static String _field(L10n l, SpawnField f) => switch (f) {
    SpawnField.mode => l.spawnFieldMode,
    SpawnField.command => l.spawnFieldCommand,
    SpawnField.resume => l.spawnFieldResume,
    SpawnField.delegateCommand => l.spawnFieldDelegateCommand,
    SpawnField.delegateResume => l.spawnFieldDelegateResume,
    SpawnField.system => l.spawnFieldSystem,
    SpawnField.systemPayload => l.spawnFieldSystemPayload,
    SpawnField.other => l.spawnFieldOther,
  };

  /// [text] as a solid block's rows, cleaned as untrusted text.
  static List<TermLine> _lines(String text) => [
    for (final line in TextSafe.block(text, 20000).split('\n')) [ChatSpan(text: line)],
  ];
}

/// The panel folded by "later" (§17.2): a kiln-lit capsule over the input.
class SpawnLaterChip extends StatelessWidget {
  const SpawnLaterChip({super.key, required this.onTap});
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Semantics(
      button: true,
      label: l.spawnReopen,
      child: PanelCapsule(
        warm: true,
        onTap: onTap,
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(t.color.accentDot),
            const SizedBox(width: 7),
            Text(l.spawnStatus, style: t.callout.copyWith(fontSize: 13, height: 1.3)),
            const SizedBox(width: 6),
            PhIconView(PhIcon.chevronUp, size: 14, color: t.color.textSecondary),
          ],
        ),
      ),
    );
  }
}

/// A card that ended without this phone's answer (§17.2): where, or why.
class SpawnEndChip extends StatelessWidget {
  const SpawnEndChip(this.end, {super.key});
  final SpawnEnd end;

  /// The words for [end]; null for the ends this phone caused.
  static String? words(L10n l, SpawnEnd end) => switch (end) {
    SpawnEnd.desktop => l.spawnEndDesktop,
    SpawnEnd.expired => l.spawnEndExpired,
    SpawnEnd.sessionClosed => l.spawnEndSessionClosed,
    SpawnEnd.cancelled => l.spawnEndCancelled,
    SpawnEnd.gone => l.spawnEndGone,
    SpawnEnd.failed => l.spawnEndFailed,
    SpawnEnd.off => l.spawnEndOff,
    SpawnEnd.lost => l.spawnEndLost,
    SpawnEnd.missing => l.spawnEndMissing,
    SpawnEnd.allowed || SpawnEnd.denied || SpawnEnd.other => null,
  };

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final text = words(L10n.of(context), end);
    if (text == null) return const SizedBox.shrink();
    return Semantics(
      liveRegion: true,
      child: PanelCapsule(
        padding: const EdgeInsets.fromLTRB(12, 0, 15, 0),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            const PhIconView(PhIcon.circleCheck, size: 16),
            const SizedBox(width: 8),
            Text(text, style: t.callout.copyWith(fontSize: 13, height: 1.3)),
          ],
        ),
      ),
    );
  }
}
