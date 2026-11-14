import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../messages/connection_cards.dart';
import '../messages/session_bits.dart';
import 'parts.dart';

/// Opens "key and fingerprint" (§14.4).
Future<void> openKeys(BuildContext context) => pushPage(context, (_) => const KeysPage());

/// This phone's key and the server's fingerprint (DESIGN-mobile §14.4,
/// canvas G2): the line for authorized_keys with `restrict` at its start,
/// what to do when the phone is lost, a new key; the fingerprint trusted and
/// forgetting it. Both give away access or trust and ask once more.
class KeysPage extends StatefulWidget {
  const KeysPage({super.key});

  @override
  State<KeysPage> createState() => _KeysPageState();
}

class _KeysPageState extends State<KeysPage> with CopyFeedback {
  late final ConnectionSource _source = StoreScope.of(context).connection;

  Future<void> _newKey(ConnectionView v) async {
    final l = L10n.of(context);
    final ok = await confirmDanger(
      context,
      title: l.settingsNewKeyTitle,
      body: l.settingsNewKeyBody(TextSafe.line(v.server, rowTextMost)),
      confirm: l.settingsNewKeyConfirm,
    );
    if (ok) await _source.newKey();
  }

  Future<void> _forget(ConnectionView v) async {
    final l = L10n.of(context);
    final t = Tokens.of(context);
    final ok = await confirmDanger(
      context,
      title: l.settingsForgetTitle(TextSafe.line(v.server, rowTextMost)),
      body: l.settingsForgetBody,
      confirm: l.settingsForgetConfirm,
      detail: SettingsWell(
        child: Text(
          TextSafe.line(v.trustedHostKey ?? '', pathTextMost),
          style: t.monoText(12, height: 1.55).copyWith(color: t.color.textSecondary),
        ),
      ),
    );
    if (ok) _source.forgetHostKey();
  }

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    return ValueListenableBuilder(
      valueListenable: _source,
      builder: (context, v, _) => SettingsScaffold(
        title: l.settingsKeysTitle,
        children: [
          GroupLabel(l.settingsKey, top: 0),
          _keyCard(context, v),
          if (v.publicKeyLine != null) ...[
            _lostCard(context, v),
            DangerAction(label: l.settingsNewKey, note: l.settingsNewKeyNote, onTap: () => _newKey(v)),
          ],
          GroupLabel(l.settingsHostKey, top: v.publicKeyLine == null ? SettingsSize.labelTop : 26),
          _hostKeyCard(context, v),
          if (v.trustedHostKey != null)
            DangerAction(label: l.settingsForget, note: l.settingsForgetNote, onTap: () => _forget(v)),
        ],
      ),
    );
  }

  Widget _keyCard(BuildContext context, ConnectionView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final para = t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textSecondary);
    final paraMono = t.monoText(12.5, height: 1.5).copyWith(color: t.color.textSecondary);
    final note = t.callout.copyWith(fontSize: 13, height: 1.5, color: t.color.textMuted);
    final line = v.publicKeyLine;
    if (line == null) {
      return SettingsCard(children: [Text(l.settingsKeyNone, style: para)]);
    }
    const restrict = 'restrict';
    final fp = v.keyFingerprint;
    return SettingsCard(
      children: [
        Text.rich(
          TextSpan(
            style: para,
            children: spansWith(l.settingsKeysHow(authorizedKeys, restrict), {
              authorizedKeys: paraMono,
              restrict: paraMono,
            }),
          ),
        ),
        SettingsWell(child: _KeyLine(line: line)),
        Row(
          children: [
            SettingsButton(
              label: copied ? l.messagesCopied : l.settingsKeysCopy,
              icon: copied ? PhIcon.check : PhIcon.copy,
              onTap: () => copy(line),
            ),
            const SizedBox(width: 10),
            if (fp != null)
              Expanded(
                child: Text(
                  shortFingerprint(TextSafe.line(fp, pathTextMost), head: 10, tail: 9),
                  style: t.monoText(11.5, height: 1.4).copyWith(color: t.color.textMuted),
                  maxLines: 1,
                  softWrap: false,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
          ],
        ),
        Text(l.settingsKeysStays, style: note),
      ],
    );
  }

  Widget _lostCard(BuildContext context, ConnectionView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final para = t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textSecondary);
    final paraMono = t.monoText(12.5, height: 1.5).copyWith(color: t.color.textSecondary);
    final comment = TextSafe.line(v.keyComment ?? '', rowTextMost);
    const file = 'authorized_keys';
    return SettingsCard(
      top: Space.card,
      gap: 8,
      children: [
        Text(l.settingsLostTitle, style: t.body.copyWith(fontWeight: FontWeight.w600)),
        Text.rich(
          TextSpan(
            style: para,
            children: spansWith(l.settingsLostBody(file, comment), {file: paraMono, comment: paraMono}),
          ),
        ),
      ],
    );
  }

  Widget _hostKeyCard(BuildContext context, ConnectionView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final note = t.callout.copyWith(fontSize: 13, height: 1.5, color: t.color.textMuted);
    final trusted = v.trustedHostKey;
    if (trusted == null) {
      return SettingsCard(children: [Text(l.settingsHostKeyNoneNote, style: note)]);
    }
    final at = v.hostKeyTrustedAt;
    final mono = t.monoText(12.5, height: 1.5);
    return SettingsCard(
      children: [
        Row(
          children: [
            PhIconView(PhIcon.shieldCheck, size: 18, color: t.color.success),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    TextSafe.line(v.server, rowTextMost),
                    style: t.body,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  if (at != null) ...[
                    const SizedBox(height: 1),
                    Text(
                      l.settingsHostKeyTrustedAt('${at.month}', '${at.day}', hhmm(at)),
                      style: t.caption.copyWith(color: t.color.textMuted),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
        SettingsWell(
          child: Text.rich(
            TextSpan(
              style: mono,
              children: [
                if (v.hostKeyType != null)
                  TextSpan(
                    text: '${TextSafe.line(v.hostKeyType!, rowTextMost)} ',
                    style: mono.copyWith(color: t.color.textMuted),
                  ),
                TextSpan(text: breakAnywhere(TextSafe.line(trusted, pathTextMost))),
              ],
            ),
          ),
        ),
        Text(l.settingsHostKeyLater, style: note),
      ],
    );
  }
}

/// The line for authorized_keys in its well: its options (`restrict`) in
/// Text, the rest in TextSecondary, wrapping anywhere in the key's blob.
class _KeyLine extends StatelessWidget {
  const _KeyLine({required this.line});
  final String line;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = t.monoText(12, height: 1.6).copyWith(color: t.color.textSecondary);
    final words = TextSafe.line(line, pathTextMost).split(' ');
    // A line starts with its options unless it starts with the key's kind.
    final options = words.isNotEmpty && !_isKind(words.first) ? words.first : null;
    final rest = options == null ? words : words.sublist(1);
    return Text.rich(
      TextSpan(
        style: style,
        children: [
          if (options != null)
            TextSpan(
              text: options,
              style: style.copyWith(color: t.color.text),
            ),
          for (var i = 0; i < rest.length; i++)
            TextSpan(
              text: '${options != null || i > 0 ? ' ' : ''}${rest[i].length > 24 ? breakAnywhere(rest[i]) : rest[i]}',
            ),
        ],
      ),
    );
  }

  static bool _isKind(String w) => w.startsWith('ssh-') || w.startsWith('ecdsa-') || w.startsWith('sk-');
}
