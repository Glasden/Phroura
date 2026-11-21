import 'dart:async';
import 'dart:ui' show lerpDouble;

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatSearchHit, RpcError, TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../chat/format.dart' show Target;
import '../chat/search.dart' show ChatSearch, HitSnippet, SearchField, SearchSize, hitKind;
import '../messages/session_bits.dart';
import '../messages/session_row.dart';
import 'matched.dart';

// The home search (DESIGN-mobile §2.3, ADR-0074): the open sessions and the
// history's titles filtered on the phone, what the conversations say
// searched on the server.

abstract final class HomeSearchSize {
  static const radius = 20.0;
  static const historyRow = 58.0;
  static const historyShown = 5;
  static const moreRow = 46.0;
  static const kind = 34.0;
  static const pill = 32.0;

  /// How long ago the server's first span reaches.
  static const recent = Duration(days: 30);

  /// A round of pages from the server once something is found (§2.3): it
  /// stops when this many more conversations came, or after this many pages
  /// (about two seconds each).
  static const roundFound = 5;
  static const roundPages = 8;
}

class SearchPage extends StatefulWidget {
  const SearchPage({super.key});

  @override
  State<SearchPage> createState() => _SearchPageState();
}

/// The server's search for one text: the last 30 days, then before them
/// once asked, a page at a time.
class _Content {
  _Content(this.text, this.boundary);
  final String text;

  /// Where the last 30 days begin, fixed for the search: a span continues
  /// with the arguments it began with.
  final DateTime boundary;
  final found = <ContentConversation>[];
  bool earlier = false;
  String? next;

  /// While the span goes on: everything newer than this is searched. Null
  /// from older helpers.
  DateTime? reached;

  /// The span is searched.
  bool done = false;
  bool loading = true;
  bool offline = false;

  /// The helper predates sessions.search.
  bool unable = false;
  Object? error;

  /// With several servers, the ones not searched (§16.3).
  List<({String name, bool offline})> skipped = const [];

  bool get settled => !loading && !offline && !unable && error == null;
}

class _SearchPageState extends State<SearchPage> {
  final _text = TextEditingController();
  final _focus = FocusNode();
  Timer? _wait;
  int _generation = 0;

  /// The words, without the blanks at either end.
  String _query = '';
  _Content? _content;
  bool _allHistory = false;

  @override
  void initState() {
    super.initState();
    _text.addListener(_typed);
  }

  @override
  void dispose() {
    _wait?.cancel();
    _generation++;
    _text.dispose();
    _focus.dispose();
    super.dispose();
  }

  /// The lists follow each key; the server is asked once typing pauses, and
  /// what it was asked before no longer counts.
  void _typed() {
    final q = _text.text.trim();
    if (q == _query) return;
    _wait?.cancel();
    final generation = ++_generation;
    final store = StoreScope.of(context);
    setState(() {
      _query = q;
      _allHistory = false;
      _content = q.isEmpty ? null : _Content(q, store.now().subtract(HomeSearchSize.recent));
    });
    if (q.isNotEmpty) _wait = Timer(ChatSearch.wait, () => _fetch(generation));
  }

  Future<void> _fetch(int generation) async {
    final c = _content;
    if (!mounted || c == null || generation != _generation) return;
    final store = StoreScope.of(context);
    if (!store.servers.all.any((s) => s.connection.value.state == LinkState.online)) {
      setState(() {
        c.loading = false;
        c.offline = true;
      });
      return;
    }
    setState(() {
      c.loading = true;
      c.offline = false;
      c.error = null;
    });
    // A round (§2.3): with nothing found, on until something is or the span
    // is done; with something, until a few more came or a few pages went by.
    // Each page shows as it comes.
    final had = c.found.length;
    var shown = 0;
    try {
      while (true) {
        final page = await store.sessions.searchContent(
          c.text,
          since: c.earlier ? null : c.boundary,
          before: c.earlier ? c.boundary : null,
          cursor: c.next,
        );
        if (!mounted || generation != _generation) return;
        // A conversation updated while the span was searched can come twice.
        for (final f in page.conversations) {
          if (!c.found.any((x) => x.entry.same(f.entry))) c.found.add(f);
        }
        // Several servers' pages: one in time order (§16.3).
        if (store.servers.several) c.found.sort((a, b) => b.entry.at.compareTo(a.entry.at));
        c.next = page.next;
        // A server not searched is not asked again in the span: said once.
        c.skipped = [
          ...c.skipped,
          for (final s in page.skipped)
            if (!c.skipped.any((x) => x.name == s.name)) s,
        ];
        c.reached = page.next == null ? null : page.reached;
        c.done = page.next == null;
        if (c.found.isNotEmpty) shown++;
        if (c.done || c.found.length - had >= HomeSearchSize.roundFound || shown >= HomeSearchSize.roundPages) {
          break;
        }
        setState(() {});
      }
    } on RpcError catch (e) {
      if (!mounted || generation != _generation) return;
      if (e.code == -32601) {
        c.unable = true;
      } else {
        c.error = e;
      }
    } catch (e) {
      if (!mounted || generation != _generation) return;
      c.error = e;
    }
    setState(() => c.loading = false);
  }

  /// The span goes on where the last page left it.
  void _continue() => unawaited(_fetch(_generation));

  /// Before the last 30 days.
  void _earlier() {
    final c = _content;
    if (c == null) return;
    c
      ..earlier = true
      ..next = null
      ..reached = null
      ..skipped = const []
      ..done = false;
    unawaited(_fetch(_generation));
  }

  void _openSession(String sessionId, {({String text, ChatSearchHit hit})? search}) {
    StoreScope.of(context).sessions.markSeen(sessionId);
    openChat(context, sessionId, search: search);
  }

  /// A conversation: the session it is in, or read only (§5.8); to [hit].
  void _openEntry(HistoryEntry e, [ChatSearchHit? hit]) {
    final search = hit == null ? null : (text: _query, hit: hit);
    if (e.openIn != null) return _openSession(e.openIn!, search: search);
    openRecord(context, e, search: search);
  }

  void _cancel() {
    _focus.unfocus();
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final store = StoreScope.of(context);
    final pad = MediaQuery.paddingOf(context);
    final top = pad.top + Floating.top;
    final fade = top + SearchSize.field + Floating.gap;
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            Positioned.fill(
              child: ListenableBuilder(
                listenable: Listenable.merge([
                  store.sessions,
                  store.servers,
                  for (final s in store.servers.all) s.connection,
                ]),
                builder: (context, _) => _results(context, fade + 4),
              ),
            ),
            // The field sits in a fade from the page's color, so it reads over
            // the results scrolling under it (§2.2).
            Positioned(
              top: 0,
              left: 0,
              right: 0,
              height: fade + Floating.gap,
              child: IgnorePointer(
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    gradient: LinearGradient(
                      begin: Alignment.topCenter,
                      end: Alignment.bottomCenter,
                      colors: [t.page, t.page, t.page.withValues(alpha: 0)],
                      stops: const [0, .7, 1],
                    ),
                  ),
                ),
              ),
            ),
            Positioned(
              top: top,
              left: Floating.gap,
              right: Floating.gap - 4,
              height: SearchSize.field,
              child: _bar(context),
            ),
          ],
        ),
      ),
    );
  }

  /// The field and "取消". Opening, the field grows leftwards out of the
  /// search button's place and "取消" fades in (§2.3).
  Widget _bar(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final field = SearchField(
      controller: _text,
      focusNode: _focus,
      hint: l.search,
      autofocus: true,
      onSubmitted: (_) => _focus.unfocus(),
    );
    final cancel = Target(
      onTap: _cancel,
      child: Padding(
        padding: const EdgeInsets.only(left: 12, right: 4),
        child: Text(l.searchCancel, style: t.control.copyWith(color: t.color.text)),
      ),
    );
    final route = ModalRoute.of(context)?.animation;
    if (route == null || MediaQuery.disableAnimationsOf(context)) {
      return Row(
        children: [
          Expanded(child: field),
          cancel,
        ],
      );
    }
    return AnimatedBuilder(
      animation: route,
      builder: (context, _) {
        final v = Curves.easeOutCubic.transform(route.value);
        return CustomMultiChildLayout(
          delegate: _BarLayout(v),
          children: [
            LayoutId(id: #field, child: field),
            LayoutId(
              id: #cancel,
              child: Opacity(opacity: v, child: cancel),
            ),
          ],
        );
      },
    );
  }

  Widget _results(BuildContext context, double top) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final pad = MediaQuery.paddingOf(context);
    final keyboard = MediaQuery.viewInsetsOf(context).bottom;
    final q = _query;
    if (q.isEmpty) return _middle(Text(l.searchEmpty, style: t.callout.copyWith(color: t.color.textMuted)));

    final sessions = store.sessions;
    // A path is a project of the server it is on (§16.3).
    List<ProjectView> projectsOn(String server) => store.servers.of(server)?.sessions.projects ?? sessions.projects;
    final several = store.servers.several;
    final open = messagesOrder(
      sessions.sessions.where(
        (s) =>
            searchHolds(s.title, q) ||
            searchHolds(s.project, q) ||
            searchHolds(s.preview, q) ||
            searchHolds(projectOf(s.path, projectsOn(s.server))?.branch, q),
      ),
    );
    final history = [
      for (final e in sessions.history)
        if (e.openIn == null && searchHolds(e.title, q)) e,
    ];
    final c = _content!;
    final now = store.now();
    String project(HistoryEntry e) => TextSafe.line(
      [
        if (several) ?store.servers.of(e.server)?.name,
        projectOf(e.cwd, projectsOn(e.server))?.name ?? _folder(e.cwd),
      ].join(' · '),
      rowTextMost,
    );

    // Nothing anywhere, and the server has finished looking (§2.3).
    if (open.isEmpty && history.isEmpty && c.found.isEmpty && c.settled && c.done) {
      return _middle(
        Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              l.searchNothing(TextSafe.line(q, 40)),
              textAlign: TextAlign.center,
              style: t.body.copyWith(color: t.color.textSecondary),
            ),
            const SizedBox(height: 6),
            Text(
              l.searchNothingNote,
              textAlign: TextAlign.center,
              style: t.callout.copyWith(color: t.color.textMuted),
            ),
            // Nothing here, but a server was not searched (§16.3).
            for (final s in c.skipped) ...[
              const SizedBox(height: 6),
              Text(
                s.offline
                    ? l.searchSkippedOffline(TextSafe.line(s.name, rowTextMost))
                    : l.searchSkippedOther(TextSafe.line(s.name, rowTextMost)),
                textAlign: TextAlign.center,
                style: t.callout.copyWith(color: t.color.textMuted),
              ),
            ],
            if (!c.earlier) ...[const SizedBox(height: 16), _Pill(label: l.searchEarlier, onTap: _earlier)],
          ],
        ),
      );
    }

    final shownHistory = _allHistory ? history : history.take(HomeSearchSize.historyShown).toList();
    return ListView(
      padding: EdgeInsets.fromLTRB(0, top, 0, pad.bottom + keyboard + 24),
      keyboardDismissBehavior: ScrollViewKeyboardDismissBehavior.onDrag,
      children: [
        if (open.isNotEmpty) ...[
          _GroupLabel(label: l.searchGroupSessions, count: open.length),
          _Card(
            children: [
              for (var i = 0; i < open.length; i++)
                SessionRow(
                  session: open[i],
                  live: store.onlineFor(open[i].id),
                  home: store.linkOf(open[i].id)?.value.home,
                  mark: q,
                  rule: i < open.length - 1,
                  onTap: () => _openSession(open[i].id),
                ),
            ],
          ),
        ],
        if (history.isNotEmpty) ...[
          _GroupLabel(label: l.searchGroupHistory, count: history.length),
          _Card(
            children: [
              for (var i = 0; i < shownHistory.length; i++)
                _HistoryRow(
                  entry: shownHistory[i],
                  query: q,
                  project: project(shownHistory[i]),
                  now: now,
                  rule: i > 0,
                  onTap: () => _openEntry(shownHistory[i]),
                ),
              if (shownHistory.length < history.length)
                _MoreRow(
                  label: l.searchHistoryMore(history.length - shownHistory.length),
                  onTap: () => setState(() => _allHistory = true),
                ),
            ],
          ),
        ],
        ..._contentGroup(context, c, now, project),
      ],
    );
  }

  List<Widget> _contentGroup(BuildContext context, _Content c, DateTime now, String Function(HistoryEntry) project) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final muted = t.callout.copyWith(color: t.color.textMuted);
    Widget note(Widget child) =>
        Padding(padding: const EdgeInsets.fromLTRB(Space.titleSide, 2, Space.titleSide, 10), child: child);
    // The end of the group, one pill high whether it holds one or not.
    Widget footer(Widget child) => Padding(
      padding: const EdgeInsets.fromLTRB(Space.titleSide, 6, Space.titleSide - 4, 10),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: HomeSearchSize.pill),
        child: Align(alignment: Alignment.centerLeft, child: child),
      ),
    );
    // How far back the span is searched (ADR-0078), written as the rows write
    // a time.
    final reached = c.reached == null ? null : when(l, c.reached!.toLocal(), now);
    final String? end = c.done
        ? (c.earlier ? l.searchEverything : l.searchRecent)
        : (reached == null ? null : l.searchReached(reached));
    return [
      _GroupLabel(label: l.searchGroupContent, count: c.found.isEmpty ? null : c.found.length),
      if (c.unable)
        _Card(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: PhIconView(PhIcon.info, size: 16, color: t.color.textMuted),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Text(
                      l.searchOldHelper,
                      style: t.callout.copyWith(color: t.color.textSecondary, height: 1.5),
                    ),
                  ),
                ],
              ),
            ),
          ],
        )
      else if (c.offline)
        note(Text(l.searchOffline, style: muted))
      else ...[
        for (final f in c.found)
          _ContentCard(found: f, project: project(f.entry), now: now, onHit: (hit) => _openEntry(f.entry, hit)),
        // Under the cards, where the end of the group comes: a page coming in
        // does not move what is read (§2.3).
        if (c.loading)
          (c.found.isEmpty ? note : footer)(
            Row(
              children: [
                Spinner(size: 12, color: t.color.textSecondary),
                const SizedBox(width: 8),
                Flexible(
                  child: Text(
                    reached == null ? l.searchContentSearching : l.searchContentSearchingTo(reached),
                    style: muted,
                  ),
                ),
              ],
            ),
          )
        else if (c.error != null)
          Semantics(
            button: true,
            child: InkWell(
              onTap: _continue,
              child: note(Text(l.searchFailed, style: t.callout.copyWith(color: t.color.textSecondary))),
            ),
          )
        else ...[
          for (final s in c.skipped)
            note(
              Text(
                s.offline
                    ? l.searchSkippedOffline(TextSafe.line(s.name, rowTextMost))
                    : l.searchSkippedOther(TextSafe.line(s.name, rowTextMost)),
                style: muted,
              ),
            ),
          footer(
            Row(
              children: [
                Expanded(child: end == null ? const SizedBox.shrink() : Text(end, style: muted)),
                if (!c.done)
                  _Pill(label: l.searchContinue, onTap: _continue)
                else if (!c.earlier)
                  _Pill(label: l.searchEarlier, onTap: _earlier),
              ],
            ),
          ),
        ],
      ],
    ];
  }

  /// In the middle of what the keyboard leaves of the page.
  Widget _middle(Widget child) {
    final keyboard = MediaQuery.viewInsetsOf(context).bottom;
    return Padding(
      padding: EdgeInsets.fromLTRB(Space.titleSide + 12, 0, Space.titleSide + 12, keyboard),
      child: Center(child: child),
    );
  }

  static String _folder(String path) => path.split('/').where((s) => s.isNotEmpty).lastOrNull ?? path;
}

/// The field from the search button's place to the whole row, "取消" at the
/// end: the button stood 4 inside the row's end.
class _BarLayout extends MultiChildLayoutDelegate {
  _BarLayout(this.v);
  final double v;

  @override
  void performLayout(Size size) {
    final cancel = layoutChild(#cancel, BoxConstraints.loose(size));
    positionChild(#cancel, Offset(size.width - cancel.width, (size.height - cancel.height) / 2));
    final full = size.width - cancel.width;
    final width = lerpDouble(Floating.control, full, v)!;
    final right = lerpDouble(size.width - 4, full, v)!;
    layoutChild(#field, BoxConstraints.tightFor(width: width, height: size.height));
    positionChild(#field, Offset(right - width, 0));
  }

  @override
  bool shouldRelayout(_BarLayout old) => old.v != v;
}

/// A group's name and how many it holds, over its card.
class _GroupLabel extends StatelessWidget {
  const _GroupLabel({required this.label, this.count});
  final String label;
  final int? count;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = t.caption.copyWith(fontSize: 13, color: t.color.textSecondary);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.titleSide, 14, Space.titleSide, 8),
      child: Text.rich(
        TextSpan(
          children: [
            TextSpan(text: label),
            if (count != null)
              TextSpan(
                text: '  $count',
                style: style.copyWith(color: t.color.textMuted),
              ),
          ],
        ),
        style: style,
      ),
    );
  }
}

/// A solid card, as a project's group is.
class _Card extends StatelessWidget {
  const _Card({required this.children});
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, 8),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(HomeSearchSize.radius)),
      clipBehavior: Clip.antiAlias,
      child: Material(
        type: MaterialType.transparency,
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: children),
      ),
    );
  }
}

BoxDecoration _hairline(Tokens t) => BoxDecoration(
  border: Border(top: BorderSide(color: t.color.hairline)),
);

/// A conversation of the history whose title holds the words: the agent's
/// mark, the title, and under it the project and when.
class _HistoryRow extends StatelessWidget {
  const _HistoryRow({
    required this.entry,
    required this.query,
    required this.project,
    required this.now,
    required this.rule,
    required this.onTap,
  });
  final HistoryEntry entry;
  final String query, project;
  final DateTime now;
  final bool rule;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final row = InkWell(
      onTap: onTap,
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: HomeSearchSize.historyRow),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 9),
          child: Row(
            children: [
              SessionAvatar.timeline(agent: entry.agent),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text.rich(
                      TextSpan(children: searchMatched(TextSafe.line(entry.title, rowTextMost), query, t)),
                      style: t.rowTitle,
                      maxLines: 1,
                      softWrap: false,
                      overflow: TextOverflow.ellipsis,
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '$project · ${when(l, entry.at, now)}',
                      style: t.caption.copyWith(color: t.color.textMuted),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
    return rule ? DecoratedBox(decoration: _hairline(t), child: row) : row;
  }
}

/// "还有 n 个" at a card's end.
class _MoreRow extends StatelessWidget {
  const _MoreRow({required this.label, required this.onTap});
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return DecoratedBox(
      decoration: _hairline(t),
      child: Semantics(
        button: true,
        child: InkWell(
          onTap: onTap,
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: HomeSearchSize.moreRow),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(16 + 32 + 12, 8, 16, 8),
              child: Align(
                alignment: Alignment.centerLeft,
                child: Text(label, style: t.callout.copyWith(color: t.color.textSecondary)),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// One conversation the server found the words in: its mark, title and
/// when; the project; then each hit's words, after what said them.
class _ContentCard extends StatelessWidget {
  const _ContentCard({required this.found, required this.project, required this.now, required this.onHit});
  final ContentConversation found;
  final String project;
  final DateTime now;
  final ValueChanged<ChatSearchHit> onHit;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final e = found.entry;
    final first = found.hits.firstOrNull;
    final head = Padding(
      padding: const EdgeInsets.fromLTRB(16, 13, 16, 6),
      child: Row(
        children: [
          SessionAvatar.timeline(agent: e.agent),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        TextSafe.line(e.title, rowTextMost),
                        style: t.rowTitle,
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    const SizedBox(width: 10),
                    Text(when(l, e.at, now), style: t.caption.copyWith(color: t.color.textMuted)),
                  ],
                ),
                const SizedBox(height: 1),
                Text(
                  project,
                  style: t.caption.copyWith(color: t.color.textMuted),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ],
            ),
          ),
        ],
      ),
    );
    return _Card(
      children: [
        first == null ? head : InkWell(onTap: () => onHit(first), child: head),
        for (final hit in found.hits)
          InkWell(
            onTap: () => onHit(hit),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(16, 6, 16, 6),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.baseline,
                textBaseline: TextBaseline.alphabetic,
                children: [
                  SizedBox(
                    width: 32 + 12,
                    child: Text(hitKind(l, hit), style: t.caption.copyWith(color: t.color.textMuted)),
                  ),
                  Expanded(child: HitSnippet(hit: hit)),
                ],
              ),
            ),
          ),
        if (found.more && first != null)
          InkWell(
            onTap: () => onHit(first),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(16 + 32 + 12, 4, 16, 8),
              child: Text(l.searchMoreHits, style: t.callout.copyWith(color: t.color.textSecondary)),
            ),
          ),
        const SizedBox(height: 8),
      ],
    );
  }
}

/// A small outlined capsule: "搜更早的", "继续搜".
class _Pill extends StatelessWidget {
  const _Pill({required this.label, required this.onTap});
  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: Material(
        type: MaterialType.button,
        color: Colors.transparent,
        shape: StadiumBorder(side: BorderSide(color: t.color.border)),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: SizedBox(
            height: HomeSearchSize.pill,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 14),
              child: Center(
                widthFactor: 1,
                child: Text(label, style: t.callout.copyWith(color: t.color.text)),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
