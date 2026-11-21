import 'package:flutter/services.dart' show LengthLimitingTextInputFormatter;
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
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
/// steps. The server, with a name of the user's if they like; this phone's
/// key; the host fingerprint, checked by the user before anything connects.
/// The bar's one button is always the next thing to do: "try to connect"
/// reads the fingerprint of the server as typed, and "connect" waits for it
/// to be trusted.
///
/// [editing]: the same form pushed from settings to change or rename the
/// server (§14.3), under a back button and a title. A changed address is
/// checked again before it connects; unchanged, the form just closes.
///
/// [adding]: pushed from settings to add another server (DESIGN-mobile
/// §16.5): the steps of the first run under a back button, the key's step
/// says the line is the same one, and an address the phone has already
/// cannot connect. Once connected it goes back. Left before that, the
/// server goes away unless [keep] (a server set up before, its setup
/// continued).
class FirstRunPage extends StatefulWidget {
  const FirstRunPage({super.key, required this.source, this.editing = false, this.adding = false, this.keep = false});

  /// The server it sets up.
  final ConnectionSource source;
  final bool editing, adding, keep;

  @override
  State<FirstRunPage> createState() => _FirstRunPageState();
}

class _FirstRunPageState extends State<FirstRunPage> with CopyFeedback {
  ConnectionSource get _source => widget.source;
  late ServersSource _servers;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _servers = StoreScope.of(context).servers;
  }

  bool _connected = false;
  late final _host = TextEditingController(text: _source.value.host)..addListener(_typed);
  late final _port = TextEditingController(text: '${_source.value.port}')..addListener(_typed);
  late final _user = TextEditingController(text: _source.value.user)..addListener(_typed);
  late final _name = TextEditingController(text: _source.value.name);
  final _scroll = ScrollController();
  bool _copiedOnce = false, _different = false;

  /// After "try to connect": step 3 is brought into view once the keyboard
  /// is down, and again when what it reads arrives.
  bool _reveal = false;

  /// The server when the form opened, to tell a changed one (editing).
  late final _was = (_source.value.host, _source.value.port, _source.value.user);
  bool _changed(ConnectionView v) => (v.host, v.port, v.user) != _was;

  /// The server as typed; null until it has a host, a user and a port.
  (String, int, String)? get _server {
    final port = int.tryParse(_port.text.trim());
    final host = _host.text.trim(), user = _user.text.trim();
    if (host.isEmpty || user.isEmpty || port == null || port <= 0 || port > 65535) return null;
    return (host, port, user);
  }

  /// What is typed is not the server the steps below are about: it has not
  /// been tried yet.
  bool _dirty(ConnectionView v) => _server != (v.host, v.port, v.user);

  void _typed() => setState(() {});

  /// "Try to connect": the name is kept, and the server as typed is read for
  /// its fingerprint, unless it is the one already read.
  void _try() {
    FocusScope.of(context).unfocus();
    _source.rename(_name.text);
    final typed = _server;
    if (typed == null) return;
    final v = _source.value;
    if (!_dirty(v) && (v.seenHostKey != null || v.hostKeyRead == HostKeyRead.reading)) return;
    setState(() {
      _different = false;
      _reveal = true;
    });
    final (host, port, user) = typed;
    _source.setServer(host: host, port: port, user: user);
  }

  /// Step 3, the last, scrolled up above the bar.
  void _bringStep3() => WidgetsBinding.instance.addPostFrameCallback((_) {
    if (!mounted || !_scroll.hasClients) return;
    final p = _scroll.position;
    if (p.pixels >= p.maxScrollExtent) return;
    if (MediaQuery.disableAnimationsOf(context)) {
      p.jumpTo(p.maxScrollExtent);
    } else {
      _scroll.animateTo(p.maxScrollExtent, duration: const Duration(milliseconds: 320), curve: Curves.easeOutCubic);
    }
  });

  /// Adding: what is typed is a server the phone has already (§16.5).
  bool _taken((String, int, String)? typed) =>
      widget.adding &&
      typed != null &&
      _servers.all.any((s) => (s.connection.value.host, s.connection.value.port, s.connection.value.user) == typed);

  @override
  void dispose() {
    // Left before it connected: not half a server in the list.
    if (widget.adding && !widget.keep && !_connected) {
      final servers = _servers, source = widget.source;
      // Only this page's: not one another page has taken up since.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (identical(servers.adding, source)) servers.cancelAdd();
      });
    }
    _host.dispose();
    _port.dispose();
    _user.dispose();
    _name.dispose();
    _scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final keyboard = MediaQuery.viewInsetsOf(context).bottom;
    final editing = widget.editing;
    // Under a back button and a title, from settings.
    final sub = editing || widget.adding;
    final barBottom = pad.bottom + FirstRunSize.barBottom + keyboard;
    return ValueListenableBuilder(
      valueListenable: _source,
      builder: (context, v, _) {
        final typed = _server;
        final dirty = _dirty(v);
        final trusted = !dirty && v.hostKeyTrusted;
        final reading = !dirty && v.hostKeyRead == HostKeyRead.reading;
        final changed = editing && _changed(v);
        final taken = _taken(typed);
        if (_reveal && keyboard == 0) {
          _bringStep3();
          if (!reading) _reveal = false;
        }
        return Stack(
          children: [
            ListView(
              controller: _scroll,
              padding: EdgeInsets.fromLTRB(
                Space.card,
                pad.top + (sub ? SubPageTop.contentTop : FirstRunSize.top),
                Space.card,
                barBottom + FirstRunSize.button + 2 * FirstRunSize.barPadding + Floating.gap,
              ),
              children: [
                if (!sub) ...[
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
                  done: !dirty && v.host.isNotEmpty && v.user.isNotEmpty,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: _Field(label: l.messagesFirstRunHost, controller: _host, keyboard: TextInputType.url),
                        ),
                        const SizedBox(width: 8),
                        SizedBox(
                          width: FirstRunSize.portWidth,
                          child: _Field(
                            label: l.messagesFirstRunPort,
                            controller: _port,
                            keyboard: TextInputType.number,
                          ),
                        ),
                      ],
                    ),
                    _Field(label: l.messagesFirstRunUser, controller: _user),
                    _Field(
                      label: l.messagesFirstRunName,
                      controller: _name,
                      // What it is called without one.
                      hint: _host.text.trim().isEmpty
                          ? null
                          : l.messagesFirstRunNameHint(TextSafe.line(hostShortName(_host.text), rowTextMost)),
                      mono: false,
                      most: serverNameMost,
                      onDone: _try,
                    ),
                    if (taken)
                      Row(
                        children: [
                          Dot(t.color.danger, size: 6),
                          const SizedBox(width: 8),
                          Text(
                            l.settingsServerTaken,
                            style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary),
                          ),
                        ],
                      ),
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
                              children: spansWith(
                                widget.adding
                                    ? l.settingsAddServerKey(authorizedKeys)
                                    : l.messagesFirstRunKeyWhere(authorizedKeys),
                                {authorizedKeys: t.monoText(12, height: 1.45).copyWith(color: t.color.textSecondary)},
                              ),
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
                  children: _fingerprint(context, v, dirty: dirty),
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
                      ? _BarButton(
                          label: editing && !changed ? l.settingsEditDone : l.messagesConnect,
                          onTap: () {
                            _source.rename(_name.text);
                            if (taken) return;
                            if (!editing || changed) _source.connect();
                            _connected = true;
                            if (sub) Navigator.of(context).maybePop();
                          },
                        )
                      : reading
                      ? _BarButton(label: l.messagesFirstRunTrying)
                      : dirty || v.seenHostKey == null
                      ? _BarButton(label: l.messagesFirstRunTry, onTap: typed == null || taken ? null : _try)
                      : _BarButton(label: l.messagesFirstRunConnectLocked),
                ),
              ),
            ),
            if (sub)
              Positioned(
                top: 0,
                left: 0,
                right: 0,
                child: SubPageTop(title: editing ? l.settingsEditServerTitle : l.settingsAddServer),
              ),
          ],
        );
      },
    );
  }

  List<Widget> _fingerprint(BuildContext context, ConnectionView v, {required bool dirty}) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final note = t.callout.copyWith(fontSize: 13, height: 1.5, color: t.color.textSecondary);
    // Not yet tried, or typed again since: what is below would be another
    // server's.
    if (dirty || v.host.isEmpty || v.user.isEmpty) return [Text(l.messagesFirstRunNeedServer, style: note)];
    if (v.seenHostKey == null && v.hostKeyRead == HostKeyRead.failed) {
      final host = v.host.contains(':') ? '[${v.host}]' : v.host;
      final address = TextSafe.line('$host:${v.port}', pathTextMost);
      return [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(padding: const EdgeInsets.only(top: 6), child: Dot(t.color.danger)),
            const SizedBox(width: 8),
            Expanded(
              child: Text.rich(
                TextSpan(
                  style: note,
                  children: spansWith(l.messagesFirstRunUnreachable(address), {
                    address: t.monoText(12, height: 1.5).copyWith(color: t.color.textSecondary),
                  }),
                ),
              ),
            ),
          ],
        ),
      ];
    }
    if (v.seenHostKey == null && v.hostKeyRead == HostKeyRead.reading) {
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
    // Set before, not read since (the app was closed while it read).
    if (v.seenHostKey == null) return [Text(l.messagesFirstRunNeedServer, style: note)];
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

/// The bar's one button: filled when it acts, the Chip's fill when it says
/// what comes first.
class _BarButton extends StatelessWidget {
  const _BarButton({required this.label, this.onTap});
  final String label;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) => onTap == null
      ? PillButton(label: label, kind: PillKind.disabled, height: FirstRunSize.button, onTap: null)
      : PillButton(
          label: label,
          kind: PillKind.filled,
          height: FirstRunSize.button,
          fontSize: 16,
          weight: FontWeight.w600,
          onTap: onTap,
        );
}

/// A labelled input on a step: the label small above, the value in
/// monospace, or in words for a name ([mono] false). Only the last one acts
/// on the keyboard's "done" ([onDone]); the others go on to the next. Nothing
/// is tried as the focus leaves: that is the bar's button.
class _Field extends StatelessWidget {
  const _Field({
    required this.label,
    required this.controller,
    this.onDone,
    this.keyboard,
    this.hint,
    this.mono = true,
    this.most,
  });
  final String label;
  final TextEditingController controller;
  final VoidCallback? onDone;
  final TextInputType? keyboard;

  /// Shown muted while it is empty.
  final String? hint;
  final bool mono;

  /// The most characters it takes.
  final int? most;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = mono ? t.monoText(14, height: 1.4) : t.body.copyWith(fontSize: 15, height: 1.4);
    return Container(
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
            // Words take the keyboard's suggestions (and a Chinese IME);
            // addresses do not.
            autocorrect: !mono,
            enableSuggestions: !mono,
            textInputAction: onDone == null ? TextInputAction.next : TextInputAction.done,
            onSubmitted: onDone == null ? null : (_) => onDone!(),
            inputFormatters: most == null ? null : [LengthLimitingTextInputFormatter(most)],
            style: style,
            decoration: InputDecoration.collapsed(
              hintText: hint,
              hintStyle: style.copyWith(color: t.color.textMuted),
            ),
          ),
        ],
      ),
    );
  }
}
