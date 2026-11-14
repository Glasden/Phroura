import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/sub_page.dart';
import '../../ui/widgets.dart';
import 'connection_cards.dart';
import 'session_bits.dart';

/// The first-run page's measures (canvas E6).
abstract final class FirstRunSize {
  /// The title block below the status bar.
  static const top = 36.0;
  static const cardRadius = 22.0;
  static const fieldHeight = 52.0;
  static const fieldRadius = 14.0;
  static const portWidth = 84.0;
  static const badge = 24.0;

  /// The glass bar with the connect button.
  static const barRadius = 32.0;
  static const barPadding = 8.0;
  static const barBottom = 24.0;
  static const button = 52.0;
}

/// The first run (DESIGN-mobile §3.5, ADR-0047 §6): no navigation, three
/// steps. The server; this phone's key; the host fingerprint, checked by the
/// user before anything connects.
///
/// [editing]: the same form pushed from settings to change the server
/// (§14.3), under a back button and a title. A changed address is checked
/// again before it connects; unchanged, the form just closes.
class FirstRunPage extends StatefulWidget {
  const FirstRunPage({super.key, this.editing = false});
  final bool editing;

  @override
  State<FirstRunPage> createState() => _FirstRunPageState();
}

class _FirstRunPageState extends State<FirstRunPage> with CopyFeedback {
  late final ConnectionSource _source = StoreScope.of(context).connection;
  late final _host = TextEditingController(text: _source.value.host);
  late final _port = TextEditingController(text: '${_source.value.port}');
  late final _user = TextEditingController(text: _source.value.user);
  bool _copiedOnce = false, _different = false;

  /// The server when the form opened, to tell a changed one (editing).
  late final _was = (_source.value.host, _source.value.port, _source.value.user);
  bool _changed(ConnectionView v) => (v.host, v.port, v.user) != _was;

  void _submit() {
    final port = int.tryParse(_port.text.trim());
    final host = _host.text.trim(), user = _user.text.trim();
    if (host.isEmpty || user.isEmpty || port == null || port <= 0 || port > 65535) return;
    final v = _source.value;
    if (host == v.host && user == v.user && port == v.port && v.seenHostKey != null) return;
    setState(() => _different = false);
    _source.setServer(host: host, port: port, user: user);
  }

  @override
  void dispose() {
    _host.dispose();
    _port.dispose();
    _user.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final keyboard = MediaQuery.viewInsetsOf(context).bottom;
    final editing = widget.editing;
    final barBottom = pad.bottom + FirstRunSize.barBottom + keyboard;
    return ValueListenableBuilder(
      valueListenable: _source,
      builder: (context, v, _) {
        final trusted = v.hostKeyTrusted;
        final changed = editing && _changed(v);
        return Stack(
          children: [
            ListView(
              padding: EdgeInsets.fromLTRB(
                Space.card,
                pad.top + (editing ? SubPageTop.contentTop : FirstRunSize.top),
                Space.card,
                barBottom + FirstRunSize.button + 2 * FirstRunSize.barPadding + Floating.gap,
              ),
              children: [
                if (!editing) ...[
                  Padding(
                    padding: const EdgeInsets.fromLTRB(8, 0, 8, 6),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Semantics(
                          header: true,
                          child: Text(l.messagesFirstRunTitle, style: t.largeTitle.copyWith(fontSize: 30, height: 1.2)),
                        ),
                        const SizedBox(height: 8),
                        Text(
                          l.messagesFirstRunIntro,
                          style: t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textMuted),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: Floating.gap),
                ],
                _Step(
                  n: 1,
                  name: l.messagesFirstRunServer,
                  done: v.host.isNotEmpty && v.user.isNotEmpty,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: _Field(
                            label: l.messagesFirstRunHost,
                            controller: _host,
                            keyboard: TextInputType.url,
                            onDone: _submit,
                          ),
                        ),
                        const SizedBox(width: 8),
                        SizedBox(
                          width: FirstRunSize.portWidth,
                          child: _Field(
                            label: l.messagesFirstRunPort,
                            controller: _port,
                            keyboard: TextInputType.number,
                            onDone: _submit,
                          ),
                        ),
                      ],
                    ),
                    _Field(label: l.messagesFirstRunUser, controller: _user, onDone: _submit, last: true),
                  ],
                ),
                const SizedBox(height: Floating.gap),
                _Step(
                  n: 2,
                  name: l.messagesFirstRunKey,
                  done: _copiedOnce || editing,
                  note: l.messagesFirstRunKeyStays,
                  children: [
                    WellBlock(
                      padding: const EdgeInsets.fromLTRB(12, 9, 12, 9),
                      child: Text(
                        TextSafe.line(v.publicKeyLine ?? '', pathTextMost),
                        style: t.monoText(12, height: 1.55).copyWith(color: t.color.textSecondary),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    Row(
                      children: [
                        Expanded(
                          child: Text.rich(
                            TextSpan(
                              style: t.callout.copyWith(fontSize: 13, height: 1.45, color: t.color.textSecondary),
                              children: spansWith(l.messagesFirstRunKeyWhere(authorizedKeys), {
                                authorizedKeys: t.monoText(12, height: 1.45).copyWith(color: t.color.textSecondary),
                              }),
                            ),
                          ),
                        ),
                        const SizedBox(width: 10),
                        PillButton(
                          label: copied ? l.messagesCopied : l.messagesCopyKey,
                          icon: copied ? PhIcon.check : PhIcon.copy,
                          height: 40,
                          fontSize: 13.5,
                          side: 14,
                          onTap: v.publicKeyLine == null
                              ? null
                              : () {
                                  copy(v.publicKeyLine!);
                                  setState(() => _copiedOnce = true);
                                },
                        ),
                      ],
                    ),
                  ],
                ),
                const SizedBox(height: Floating.gap),
                _Step(
                  n: 3,
                  name: l.messagesFirstRunFingerprint,
                  done: trusted,
                  // Editing, the trust kept from before is taken back in
                  // settings, after a second confirmation (§14.4).
                  action: trusted && (!editing || changed)
                      ? _TextAction(label: l.messagesFirstRunUndo, onTap: _source.forgetHostKey)
                      : null,
                  children: _fingerprint(context, v),
                ),
              ],
            ),
            Positioned(
              left: Space.card,
              right: Space.card,
              bottom: barBottom,
              child: Glass(
                radius: FirstRunSize.barRadius,
                padding: const EdgeInsets.all(FirstRunSize.barPadding),
                child: SizedBox(
                  width: double.infinity,
                  child: trusted
                      ? PillButton(
                          label: editing && !changed ? l.settingsEditDone : l.messagesConnect,
                          kind: PillKind.filled,
                          height: FirstRunSize.button,
                          fontSize: 16,
                          weight: FontWeight.w600,
                          onTap: !editing
                              ? _source.connect
                              : () {
                                  if (changed) _source.connect();
                                  Navigator.of(context).maybePop();
                                },
                        )
                      : PillButton(
                          label: l.messagesFirstRunConnectLocked,
                          kind: PillKind.disabled,
                          height: FirstRunSize.button,
                          onTap: null,
                        ),
                ),
              ),
            ),
            if (editing) Positioned(top: 0, left: 0, right: 0, child: SubPageTop(title: l.settingsEditServerTitle)),
          ],
        );
      },
    );
  }

  List<Widget> _fingerprint(BuildContext context, ConnectionView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final note = t.callout.copyWith(fontSize: 13, height: 1.5, color: t.color.textSecondary);
    if (v.host.isEmpty || v.user.isEmpty) return [Text(l.messagesFirstRunNeedServer, style: note)];
    if (v.seenHostKey == null) {
      return [
        Row(
          children: [
            const Spinner(size: 13),
            const SizedBox(width: 8),
            Text(l.messagesFirstRunFetching, style: note),
          ],
        ),
      ];
    }
    final mono = t.monoText(12.5, height: 1.5);
    return [
      WellBlock(
        padding: const EdgeInsets.fromLTRB(12, 9, 12, 9),
        child: Text.rich(
          TextSpan(
            style: mono,
            children: [
              if (v.hostKeyType != null)
                TextSpan(
                  text: '${TextSafe.line(v.hostKeyType!, pathTextMost)} ',
                  style: mono.copyWith(color: t.color.textMuted),
                ),
              TextSpan(text: TextSafe.line(v.seenHostKey!, pathTextMost)),
            ],
          ),
        ),
      ),
      if (v.hostKeyTrusted)
        Text(l.messagesFirstRunTrustedNote, style: note)
      else ...[
        Text.rich(
          TextSpan(
            style: note,
            children: spansWith(l.messagesFirstRunCheck(hostKeyCommand), {
              hostKeyCommand: t.monoText(12, height: 1.5).copyWith(color: t.color.textSecondary),
            }),
          ),
        ),
        PillRow(
          children: [
            PillButton(
              label: l.messagesFirstRunSame,
              kind: PillKind.filled,
              height: 44,
              fontSize: 14.5,
              onTap: () => _source.trustHostKey(v.seenHostKey!),
            ),
            PillButton(
              label: l.messagesFirstRunDifferent,
              height: 44,
              fontSize: 14.5,
              onTap: () => setState(() => _different = true),
            ),
          ],
        ),
        if (_different) Text(l.messagesFirstRunDifferentNote, style: note),
      ],
    ];
  }
}

/// One step: its number (a check once done), its name, and what it asks.
class _Step extends StatelessWidget {
  const _Step({
    required this.n,
    required this.name,
    required this.done,
    required this.children,
    this.note,
    this.action,
  });
  final int n;
  final String name;
  final bool done;
  final List<Widget> children;
  final String? note;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Semantics(
      container: true,
      label: l.messagesFirstRunStep('$n', name),
      child: Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(FirstRunSize.cardRadius)),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Container(
                  width: FirstRunSize.badge,
                  height: FirstRunSize.badge,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    shape: BoxShape.circle,
                    color: done ? t.color.inverse : null,
                    border: done ? null : Border.all(color: t.color.text, width: 1.5),
                  ),
                  child: done
                      ? PhIconView(PhIcon.check, size: 14, color: t.color.onInverse)
                      : Text('$n', style: t.monoText(12, weight: FontWeight.w600, height: 1)),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Text(name, style: t.body.copyWith(fontWeight: FontWeight.w600)),
                ),
                if (note != null) Text(note!, style: t.caption.copyWith(fontSize: 12, color: t.color.textMuted)),
                ?action,
              ],
            ),
            for (final c in children) ...[const SizedBox(height: 10), c],
          ],
        ),
      ),
    );
  }
}

/// A quiet word that acts, 44 tall to the finger.
class _TextAction extends StatelessWidget {
  const _TextAction({required this.label, required this.onTap});
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(Floating.target / 2),
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: Floating.target, minWidth: Floating.target),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 8),
            child: Center(
              widthFactor: 1,
              child: Text(label, style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary)),
            ),
          ),
        ),
      ),
    );
  }
}

/// A labelled input on a step: the label small above, the value in
/// monospace.
class _Field extends StatelessWidget {
  const _Field({required this.label, required this.controller, required this.onDone, this.keyboard, this.last = false});
  final String label;
  final TextEditingController controller;
  final VoidCallback onDone;
  final TextInputType? keyboard;
  final bool last;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Focus(
      onFocusChange: (focused) {
        if (!focused) onDone();
      },
      child: Container(
        constraints: const BoxConstraints(minHeight: FirstRunSize.fieldHeight),
        padding: const EdgeInsets.fromLTRB(12, 6, 12, 6),
        decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(FirstRunSize.fieldRadius)),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Text(label, style: t.caption.copyWith(fontSize: 11.5, height: 1.3, color: t.color.textMuted)),
            TextField(
              controller: controller,
              keyboardType: keyboard,
              autocorrect: false,
              enableSuggestions: false,
              textInputAction: last ? TextInputAction.done : TextInputAction.next,
              onSubmitted: (_) => onDone(),
              style: t.monoText(14, height: 1.4),
              decoration: InputDecoration.collapsed(hintText: null),
            ),
          ],
        ),
      ),
    );
  }
}
