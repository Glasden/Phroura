import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:markdown/markdown.dart' as md;
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'format.dart';
import 'marks.dart';

/// The agent's words as Markdown (DESIGN-mobile §5.2, §13), and, read only,
/// a plan waiting for approval (§6.2): the one place untrusted text is
/// rendered. Invisible characters and escapes are cleaned out first. No
/// images load; links ask first (ADR-0023); code blocks and tables scroll
/// sideways inside themselves and the text never does.
///
/// Past 64 KB, or when a character reference turns into a character that
/// hides (`&#x202E;`), it is plain text, as on the desktop (DESIGN §9.20).
class ChatMarkdown extends StatelessWidget {
  const ChatMarkdown(this.text, {super.key, this.small = false, this.readOnly = false});
  final String text;

  /// The smaller kind of a result card's body.
  final bool small;

  /// Links show their words only and cannot be followed: a plan waiting for
  /// approval (§6.2).
  final bool readOnly;

  static const maxBytes = 64 * 1024;
  static final _cache = <String, List<md.Node>?>{};

  /// The parsed blocks, or null for plain text.
  static List<md.Node>? parse(String text) {
    if (_cache.containsKey(text)) return _cache[text];
    List<md.Node>? nodes;
    if (text.length <= maxBytes) {
      final doc = md.Document(extensionSet: md.ExtensionSet.gitHubFlavored, encodeHtml: false);
      nodes = doc.parse(_clean(text));
      if (_anyHidden(nodes)) nodes = null;
    }
    if (_cache.length > 200) _cache.remove(_cache.keys.first);
    return _cache[text] = nodes;
  }

  /// Invisible characters and terminal escapes go; the layout stays.
  static String _clean(String text) => TextSafe.reading(text);

  static final _hidden = RegExp(
    '[\u200B-\u200F\u202A-\u202E\u2066-\u2069\uFEFF\u0000-\u0008\u000B\u000C\u000E-\u001F]',
  );

  static bool _anyHidden(List<md.Node> nodes) {
    for (final n in nodes) {
      if (n is md.Text && _hidden.hasMatch(n.text)) return true;
      if (n is md.Element && (n.children != null && _anyHidden(n.children!))) return true;
      if (n is md.Element && n.attributes.values.any(_hidden.hasMatch)) return true;
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final base = small ? t.callout.copyWith(color: t.color.textSecondary, height: 1.5) : t.chat;
    final nodes = parse(text);
    // Too long, or a character reference that reads as an invisible
    // character: plain text, the reference as written.
    if (nodes == null) return MarkedText(_clean(text), style: base);
    final blocks = _Blocks(nodes: nodes, base: base, small: small, readOnly: readOnly);
    // A search's hit in these words: the first piece it is in is marked as
    // the hit (DESIGN-mobile §5.7).
    final mark = TextMark.of(context);
    if (mark == null) return blocks;
    return TextMark(query: mark.query, anchor: mark.anchor, node: mark.firstIn(nodes), child: blocks);
  }
}

class _Blocks extends StatelessWidget {
  const _Blocks({required this.nodes, required this.base, required this.small, required this.readOnly});
  final List<md.Node> nodes;
  final TextStyle base;
  final bool small, readOnly;

  @override
  Widget build(BuildContext context) {
    final children = <Widget>[];
    for (final n in nodes) {
      final w = _block(context, n);
      if (w == null) continue;
      if (children.isNotEmpty) {
        final heading = n is md.Element && RegExp(r'^h[1-6]$').hasMatch(n.tag);
        children.add(SizedBox(height: heading ? 14 : (small ? 6 : 10)));
      }
      children.add(w);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: children);
  }

  Widget? _block(BuildContext context, md.Node n) {
    final t = Tokens.of(context);
    if (n is md.Text) return n.text.trim().isEmpty ? null : _Inline([n], style: base, readOnly: readOnly);
    if (n is! md.Element) return null;
    final kids = n.children ?? const <md.Node>[];
    switch (n.tag) {
      case 'p':
        return _Inline(kids, style: base, readOnly: readOnly);
      case 'h1' || 'h2' || 'h3' || 'h4' || 'h5' || 'h6':
        final size = switch (n.tag) {
          'h1' => small ? 15.0 : 20.0,
          'h2' => small ? 14.5 : 18.0,
          'h3' => small ? 14.0 : 17.0,
          _ => base.fontSize ?? 16,
        };
        return Semantics(
          header: true,
          child: _Inline(
            kids,
            style: base.copyWith(fontSize: size, fontWeight: FontWeight.w600, height: 1.4),
            readOnly: readOnly,
          ),
        );
      case 'ul' || 'ol':
        final ordered = n.tag == 'ol';
        final start = int.tryParse(n.attributes['start'] ?? '') ?? 1;
        final items = kids.whereType<md.Element>().where((e) => e.tag == 'li').toList();
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < items.length; i++)
              Padding(
                padding: EdgeInsets.only(top: i == 0 ? 0 : 6),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: 20,
                      child: Text(ordered ? '${start + i}.' : '•', style: base.copyWith(color: t.color.textSecondary)),
                    ),
                    Expanded(child: _listItem(context, items[i])),
                  ],
                ),
              ),
          ],
        );
      case 'pre':
        final code = kids.whereType<md.Element>().where((e) => e.tag == 'code').firstOrNull;
        final text = (code?.textContent ?? n.textContent).replaceFirst(RegExp(r'\n$'), '');
        var lang = code?.attributes['class']?.replaceFirst('language-', '');
        String? file;
        if (lang != null && lang.contains(':')) {
          final i = lang.indexOf(':');
          file = lang.substring(i + 1);
          lang = lang.substring(0, i);
        }
        file ??= _fileOf(n.attributes['data-metadata']);
        return CodeBlock(code: text, language: lang, file: file, small: small);
      case 'blockquote':
        return DecoratedBox(
          decoration: BoxDecoration(
            border: Border(left: BorderSide(color: t.color.border, width: 2)),
          ),
          child: Padding(
            padding: const EdgeInsets.only(left: 12),
            child: _Blocks(
              nodes: kids,
              base: base.copyWith(color: t.color.textSecondary),
              small: small,
              readOnly: readOnly,
            ),
          ),
        );
      case 'hr':
        return Divider(color: t.color.hairline, height: 1);
      case 'table':
        return _TableBlock(table: n, base: base, readOnly: readOnly);
      default:
        return _Inline(kids.isEmpty ? [md.Text(n.textContent)] : kids, style: base, readOnly: readOnly);
    }
  }

  Widget _listItem(BuildContext context, md.Element li) {
    final kids = li.children ?? const <md.Node>[];
    final blocky = kids.any(
      (k) => k is md.Element && const {'p', 'ul', 'ol', 'pre', 'blockquote', 'table'}.contains(k.tag),
    );
    if (!blocky) return _Inline(kids, style: base, readOnly: readOnly);
    return _Blocks(nodes: kids, base: base, small: small, readOnly: readOnly);
  }

  /// A file name from a fence's info string after the language:
  /// "go internal/x.go", "go title=x.go", "go file=x.go".
  static String? _fileOf(String? meta) {
    if (meta == null || meta.trim().isEmpty) return null;
    final kv = RegExp(r'''(?:title|file|filename|path)=["']?([^"'\s]+)''').firstMatch(meta);
    if (kv != null) return kv.group(1);
    final words = meta.trim().split(RegExp(r'\s+'));
    if (words.length == 1 && (words.first.contains('/') || words.first.contains('.'))) return words.first;
    return null;
  }
}

/// A paragraph of inline Markdown. It owns the tap recognizers of its links.
class _Inline extends StatefulWidget {
  const _Inline(this.nodes, {required this.style, this.readOnly = false});
  final List<md.Node> nodes;
  final TextStyle style;
  final bool readOnly;

  @override
  State<_Inline> createState() => _InlineState();
}

class _InlineState extends State<_Inline> {
  final _recognizers = <TapGestureRecognizer>[];

  /// While the spans are made: the search's words, and how far into the
  /// paragraph's text they have come.
  TextMark? _mark;
  int _at = 0;

  void _drop() {
    for (final r in _recognizers) {
      r.dispose();
    }
    _recognizers.clear();
  }

  @override
  void dispose() {
    _drop();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    _drop();
    final t = Tokens.of(context);
    _mark = TextMark.of(context);
    _at = 0;
    final spans = _spans(context, t, widget.nodes, widget.style);
    return Text.rich(TextSpan(children: spans), style: widget.style);
  }

  List<InlineSpan> _spans(BuildContext context, Tokens t, List<md.Node> nodes, TextStyle style) {
    final out = <InlineSpan>[];
    for (final n in nodes) {
      if (n is md.Text) {
        final mark = _mark;
        if (mark == null) {
          out.add(TextSpan(text: n.text));
        } else {
          out.addAll(markSpans(t, n.text, mark, current: identical(n, mark.node), context: context, at: _at));
        }
        _at += n.text.length;
        continue;
      }
      if (n is! md.Element) continue;
      final kids = n.children ?? const <md.Node>[];
      switch (n.tag) {
        case 'strong' || 'b':
          final s = style.copyWith(fontWeight: FontWeight.w600);
          out.add(TextSpan(style: s, children: _spans(context, t, kids, s)));
        case 'em' || 'i':
          final s = style.copyWith(fontStyle: FontStyle.italic);
          out.add(TextSpan(style: s, children: _spans(context, t, kids, s)));
        case 'del':
          final s = style.copyWith(decoration: TextDecoration.lineThrough);
          out.add(TextSpan(style: s, children: _spans(context, t, kids, s)));
        case 'code':
          out.add(_code(context, t, n, style));
        case 'br':
          out.add(const TextSpan(text: '\n'));
          _at += 1;
        case 'img':
          // Images in replies do not load (DESIGN §9.20): their words stand in.
          final alt = n.attributes['alt'] ?? '';
          if (alt.isNotEmpty) out.add(TextSpan(text: alt));
          _at += alt.length;
        case 'a':
          out.add(_link(context, t, n, style));
        default:
          out.addAll(_spans(context, t, kids.isEmpty ? [md.Text(n.textContent)] : kids, style));
      }
    }
    return out;
  }

  InlineSpan _code(BuildContext context, Tokens t, md.Element n, TextStyle style) {
    final code = n.textContent;
    final size = (style.fontSize ?? 16) - 2.5;
    final mono = t.monoText(size, height: style.height ?? 1.5).copyWith(color: style.color);
    final mark = _mark;
    final current = mark != null && identical(n, mark.node);
    final at = _at;
    // Short code sits in a rounded chip; long code wraps with the text.
    if (code.runes.length <= 40) {
      _at += 1;
      // The hit in a chip: the chip's place in the paragraph is the hit's.
      if (current) {
        mark.anchor
          ..context = context
          ..start = at
          ..end = at + 1;
      }
      final chip = mono.copyWith(height: 1.35);
      return WidgetSpan(
        alignment: PlaceholderAlignment.middle,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
          decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(6)),
          child: mark == null
              ? Text(code, style: chip)
              : Text.rich(
                  TextSpan(children: markSpans(t, code, mark, current: current)),
                  style: chip,
                ),
        ),
      );
    }
    _at += code.length;
    final long = mono.copyWith(background: Paint()..color = t.surface);
    if (mark == null) return TextSpan(text: code, style: long);
    return TextSpan(
      style: long,
      children: markSpans(t, code, mark, current: current, context: context, at: at),
    );
  }

  InlineSpan _link(BuildContext context, Tokens t, md.Element a, TextStyle style) {
    final href = a.attributes['href'] ?? '';
    final uri = Uri.tryParse(href);
    final s = style.copyWith(decoration: TextDecoration.underline, decorationColor: t.color.textMuted);
    final kids = a.children ?? const <md.Node>[];
    // Read only, or an address this phone will not open: the words alone,
    // nothing to follow.
    if (widget.readOnly || uri == null || !openableLink(uri)) {
      return TextSpan(style: style, children: _spans(context, t, kids, style));
    }
    final r = TapGestureRecognizer()..onTap = () => confirmLink(context, uri);
    _recognizers.add(r);
    _at += a.textContent.length;
    // Taps reach only the span with the text: the link is one plain run.
    return TextSpan(text: a.textContent, style: s, recognizer: r);
  }
}

/// Whether a link may be followed at all: http or https, a host in ASCII,
/// no user or password in it. The desktop shows a link's host in punycode
/// and drops its user (internal/textsafe/urltext); until the phone has that,
/// a host it could not show plainly is not a link (ADR-0023: the address the
/// dialog shows has to be the one that opens).
bool openableLink(Uri uri) =>
    (uri.isScheme('http') || uri.isScheme('https')) && _plainHost.hasMatch(uri.host) && uri.userInfo.isEmpty;

/// Letters, digits, dots and dashes, or an IPv6 address. Uri percent-encodes
/// a host outside ASCII, so a lookalike would pass a check for ASCII alone.
final _plainHost = RegExp(r'^[A-Za-z0-9.\-:]+$');

/// Asks before a link opens, showing the whole address (ADR-0023): the
/// words of a Markdown link can say anything. Confirmed, it goes to
/// [ChatHooks.onOpenLink].
Future<void> confirmLink(BuildContext context, Uri uri) async {
  final open = ChatHooks.of(context).onOpenLink;
  final ok = await showDialog<bool>(
    context: context,
    builder: (_) => _LinkDialog(uri: uri),
  );
  if (ok == true && openableLink(uri)) open?.call(uri);
}

class _LinkDialog extends StatelessWidget {
  const _LinkDialog({required this.uri});
  final Uri uri;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Dialog(
      backgroundColor: t.color.overlay,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
      insetPadding: const EdgeInsets.symmetric(horizontal: 24),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(20, 20, 20, 12),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(l.chatLinkTitle, style: t.title),
            const SizedBox(height: 8),
            Text(l.chatLinkBody, style: t.callout.copyWith(color: t.color.textSecondary)),
            const SizedBox(height: 12),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
              decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(12)),
              child: SelectableText(uri.toString(), style: t.monoText(13)),
            ),
            const SizedBox(height: 8),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              children: [
                Target(
                  onTap: () => Navigator.of(context).pop(false),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 14),
                    child: Text(l.chatLinkCancel, style: t.control.copyWith(color: t.color.textSecondary)),
                  ),
                ),
                const SizedBox(width: 4),
                Target(
                  onTap: () => Navigator.of(context).pop(true),
                  child: Container(
                    height: 40,
                    padding: const EdgeInsets.symmetric(horizontal: 18),
                    alignment: Alignment.center,
                    decoration: BoxDecoration(color: t.color.inverse, borderRadius: BorderRadius.circular(20)),
                    child: Text(l.chatLinkOpen, style: t.control.copyWith(color: t.color.onInverse)),
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

/// A copy button that shows a check for a moment after it copied.
class CopyButton extends StatefulWidget {
  const CopyButton({super.key, required this.text, required this.label, this.size = 17, this.color, this.box = 40});
  final String text, label;
  final double size, box;
  final Color? color;

  @override
  State<CopyButton> createState() => _CopyButtonState();
}

class _CopyButtonState extends State<CopyButton> {
  Timer? _done;

  @override
  void dispose() {
    _done?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final copied = _done != null;
    return Target(
      label: copied ? L10n.of(context).chatCopied : widget.label,
      width: widget.box,
      height: widget.box,
      onTap: () {
        Clipboard.setData(ClipboardData(text: widget.text));
        _done?.cancel();
        setState(() => _done = Timer(const Duration(milliseconds: 1500), () => setState(() => _done = null)));
      },
      child: PhIconView(
        copied ? PhIcon.check : PhIcon.copy,
        size: widget.size,
        color: widget.color ?? t.color.textMuted,
      ),
    );
  }
}

/// A fenced code block: a head with the language, the file and copy; the
/// code does not wrap and scrolls inside the block, its right edge fading
/// into the block while there is more (§5.2).
class CodeBlock extends StatelessWidget {
  const CodeBlock({super.key, required this.code, this.language, this.file, this.small = false});
  final String code;
  final String? language, file;
  final bool small;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final label = [?language, ?file].join(' · ');
    return ClipRRect(
      borderRadius: BorderRadius.circular(ChatSize.blockRadius),
      child: ColoredBox(
        color: t.surface,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Container(
              height: ChatSize.codeHead,
              padding: const EdgeInsets.only(left: 14, right: 1),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: t.color.hairline)),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      label,
                      style: t.monoText(12).copyWith(color: t.color.textMuted),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                  CopyButton(
                    text: code,
                    label: L10n.of(context).chatCopyCode,
                    size: 16,
                    box: Floating.target,
                    color: t.color.textSecondary,
                  ),
                ],
              ),
            ),
            SideScroll(
              fade: t.surface,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(14, 10, 14, 12),
                child: Text.rich(
                  highlight(t, code, language),
                  style: t.monoText(small ? 11.5 : 12.5, height: 1.65).copyWith(color: t.color.textSecondary),
                  softWrap: false,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Sideways scrolling with a fade at the right edge while there is more.
class SideScroll extends StatefulWidget {
  const SideScroll({super.key, required this.child, required this.fade});
  final Widget child;

  /// The color it fades into: the block's.
  final Color fade;

  @override
  State<SideScroll> createState() => _SideScrollState();
}

class _SideScrollState extends State<SideScroll> {
  final _c = ScrollController();
  bool _more = false;

  void _check() {
    if (!mounted || !_c.hasClients) return;
    final more = _c.position.extentAfter > 1;
    if (more != _more) setState(() => _more = more);
  }

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => NotificationListener<ScrollMetricsNotification>(
    onNotification: (_) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _check());
      return false;
    },
    child: NotificationListener<ScrollNotification>(
      onNotification: (_) {
        _check();
        return false;
      },
      child: Stack(
        children: [
          SingleChildScrollView(scrollDirection: Axis.horizontal, controller: _c, child: widget.child),
          Positioned(
            top: 0,
            right: 0,
            bottom: 0,
            width: ChatSize.moreFade,
            child: IgnorePointer(
              child: AnimatedOpacity(
                opacity: _more ? 1 : 0,
                duration: const Duration(milliseconds: 150),
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    gradient: LinearGradient(colors: [widget.fade.withValues(alpha: 0), widget.fade]),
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

/// A little color for code: keywords in Text, strings in Success, comments
/// muted, the rest TextSecondary. Language-blind, and only with a language.
TextSpan highlight(Tokens t, String code, String? language) {
  if (language == null || language.isEmpty) return TextSpan(text: code);
  final hashComments = const {
    'sh',
    'bash',
    'zsh',
    'shell',
    'py',
    'python',
    'yaml',
    'yml',
    'toml',
    'rb',
    'ruby',
  }.contains(language.toLowerCase());
  final pattern = RegExp(
    [
      '(/\\*[\\s\\S]*?\\*/|//[^\\n]*${hashComments ? '|#[^\\n]*' : ''})',
      r'''("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|`[^`\n]*`)''',
      r'\b(func|function|fn|def|class|struct|interface|type|enum|const|let|var|final|return|if|else|for|while|range|in|of|switch|case|default|break|continue|import|export|from|package|go|defer|select|chan|map|new|async|await|yield|try|catch|finally|throw|nil|null|true|false|this|self|pub|use|mut|impl|match|static|void|public|private|protected|extends|implements)\b',
    ].join('|'),
  );
  final spans = <InlineSpan>[];
  var at = 0;
  for (final m in pattern.allMatches(code)) {
    if (m.start > at) spans.add(TextSpan(text: code.substring(at, m.start)));
    final color = m.group(1) != null
        ? t.color.textMuted
        : m.group(2) != null
        ? t.color.success
        : t.color.text;
    spans.add(
      TextSpan(
        text: m.group(0),
        style: TextStyle(color: color),
      ),
    );
    at = m.end;
  }
  if (at < code.length) spans.add(TextSpan(text: code.substring(at)));
  return TextSpan(children: spans);
}

/// A table in a box that scrolls sideways; columns as wide as their
/// contents, never squeezed (§5.2).
class _TableBlock extends StatelessWidget {
  const _TableBlock({required this.table, required this.base, required this.readOnly});
  final md.Element table;
  final TextStyle base;
  final bool readOnly;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final rows = <(bool, List<md.Element>)>[];
    void collect(md.Element e, bool head) {
      for (final c in e.children ?? const <md.Node>[]) {
        if (c is! md.Element) continue;
        if (c.tag == 'thead') collect(c, true);
        if (c.tag == 'tbody') collect(c, false);
        if (c.tag == 'tr') {
          rows.add((head, (c.children ?? const []).whereType<md.Element>().toList()));
        }
      }
    }

    collect(table, false);
    if (rows.isEmpty) return const SizedBox.shrink();
    final columns = rows.map((r) => r.$2.length).reduce((a, b) => a > b ? a : b);
    final cell = base.copyWith(fontSize: 13.5, height: 1.4);
    return Container(
      decoration: BoxDecoration(
        border: Border.all(color: t.color.border),
        borderRadius: BorderRadius.circular(ChatSize.blockRadius),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(ChatSize.blockRadius - 1),
        child: SideScroll(
          fade: t.page,
          child: Table(
            defaultColumnWidth: const IntrinsicColumnWidth(),
            border: TableBorder(horizontalInside: BorderSide(color: t.color.hairline)),
            children: [
              for (final (head, cells) in rows)
                TableRow(
                  decoration: head ? BoxDecoration(color: t.surface) : null,
                  children: [
                    for (var i = 0; i < columns; i++)
                      Padding(
                        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
                        child: i < cells.length
                            ? _Inline(
                                cells[i].children ?? const [],
                                style: head ? cell.copyWith(fontWeight: FontWeight.w600) : cell,
                                readOnly: readOnly,
                              )
                            : const SizedBox.shrink(),
                      ),
                  ],
                ),
            ],
          ),
        ),
      ),
    );
  }
}
