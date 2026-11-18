import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/chat.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart' show when;
import '../search/matched.dart';
import 'format.dart';
import 'turns.dart';

// Searching one conversation (DESIGN-mobile §5.7, ADR-0074): what was found,
// the field over the conversation, the capsule that steps through the hits,
// and the list of them all. Where a hit is and how the page goes there is
// the page's (chat_view.dart).

/// Where a search sends a conversation's page (§2.3): its words, and the
/// hit to go to.
typedef SearchTarget = ({String text, ChatSearchHit hit});

/// The search of one conversation: its words, the side's scope, and the hits
/// found so far, newest first. Each search covers the record as it was when
/// it began; older hits come a page at a time.
class ChatSearch extends ChangeNotifier {
  ChatSearch(this.handle);
  ChatHandle handle;

  /// Typing waits this long before it asks the server.
  static const wait = Duration(milliseconds: 300);

  SearchScope _scope = SearchScope.conversation;
  SearchScope get scope => _scope;
  String _text = '';
  String get text => _text;

  List<ChatSearchHit> hits = const [];

  /// Where the next older page ends; null once the record's start was
  /// reached, or before the first page came.
  int? _before;

  /// A first page came for these words.
  bool searched = false;

  /// The first page, or an older one, is under way.
  bool loading = false, loadingMore = false;
  Object? error;

  /// The helper cannot search: asked no more (§5.7).
  bool unable = false;

  /// The hit shown, by its place in [hits]: 0 is the newest.
  int? current;

  /// Every hit there is was found: the search reached the record's start.
  bool get complete => searched && _before == null;

  int _generation = 0;
  Timer? _waiting;
  Completer<void>? _first;
  bool _disposed = false;

  /// New words: the hits so far go, and the search starts once typing stops.
  void type(String value) {
    final text = value.trim();
    if (text == _text) return;
    _text = text;
    _restart(delay: true);
  }

  /// The other side: the same words in its scope, searched at once.
  set scope(SearchScope scope) {
    if (scope == _scope) return;
    _scope = scope;
    _restart(delay: false);
  }

  /// Searches again what failed.
  void retry() {
    if (error != null) _restart(delay: false);
  }

  void _restart({required bool delay}) {
    _waiting?.cancel();
    _generation++;
    hits = const [];
    current = null;
    _before = null;
    searched = false;
    error = null;
    loadingMore = false;
    loading = _text.isNotEmpty && !unable;
    final waiting = _first;
    _first = loading ? Completer<void>() : null;
    if (waiting != null && !waiting.isCompleted) waiting.complete();
    notifyListeners();
    if (!loading) return;
    if (delay) {
      _waiting = Timer(wait, () => _page(_generation));
    } else {
      _page(_generation);
    }
  }

  /// Once the first page for these words came (or at once when none is
  /// coming): asked now, without waiting for typing to stop.
  Future<void> ready() {
    if (_waiting?.isActive ?? false) {
      _waiting!.cancel();
      _page(_generation);
    }
    return _first?.future ?? Future.value();
  }

  /// The hit shown, by its place in [hits].
  void pick(int? i) {
    if (i == current) return;
    current = i;
    notifyListeners();
  }

  /// Asks for older hits, when there are any.
  void more() {
    if (!searched || complete || loading || loadingMore || error != null) return;
    loadingMore = true;
    notifyListeners();
    _page(_generation);
  }

  Future<void> _page(int generation) async {
    final text = _text, scope = _scope, before = searched ? _before : null;
    try {
      final r = await handle.search(text, scope: scope, before: before, maxHits: searched ? 100 : 50);
      if (_disposed || generation != _generation) return;
      hits = [...hits, ...r.hits];
      _before = r.start > 0 ? r.start : null;
      searched = true;
      // Nothing in what one page looked through: on to the next, a page at
      // a time, until something is found or the start is reached.
      if (hits.isEmpty && _before != null) {
        notifyListeners();
        await _page(generation);
        return;
      }
    } on RpcError catch (e) {
      if (_disposed || generation != _generation) return;
      // Asked again with other words: those answer instead.
      if (e.reason == 'cancelled') return;
      if (e.code == -32601 || e.reason == 'unsupported') {
        unable = true;
      } else {
        error = e;
      }
    } catch (e) {
      if (_disposed || generation != _generation) return;
      error = e;
    }
    loading = loadingMore = false;
    final first = _first;
    if (first != null && !first.isCompleted) first.complete();
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _waiting?.cancel();
    final first = _first;
    if (first != null && !first.isCompleted) first.complete();
    super.dispose();
  }
}

/// The search's measures (§5.7).
abstract final class SearchSize {
  static const field = 44.0;
  static const capsule = 56.0;
  static const button = 40.0;
  static const sheetShare = .7;

  /// Narrower than this, the field shows its magnifier alone.
  static const roomy = 96.0;
}

/// A glass search field (§2.3, §5.7): a magnifier, the words, and a clear
/// button while there are any.
class SearchField extends StatelessWidget {
  const SearchField({
    super.key,
    required this.controller,
    required this.focusNode,
    required this.hint,
    this.onSubmitted,
    this.autofocus = false,
  });
  final TextEditingController controller;
  final FocusNode focusNode;
  final String hint;
  final ValueChanged<String>? onSubmitted;
  final bool autofocus;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final style = t.body.copyWith(color: t.color.text);
    return Glass(
      radius: SearchSize.field / 2,
      child: SizedBox(
        height: SearchSize.field,
        // Growing out of the search button (§2.3): until there is room for
        // the words, the magnifier alone, as on the button.
        child: LayoutBuilder(
          builder: (context, box) => box.maxWidth < SearchSize.roomy
              ? Center(child: PhIconView(PhIcon.search, size: 20, color: t.color.text))
              : _row(context, t, l, style),
        ),
      ),
    );
  }

  Widget _row(BuildContext context, Tokens t, L10n l, TextStyle style) => Row(
    children: [
      const SizedBox(width: 14),
      PhIconView(PhIcon.search, size: 17, color: t.color.textSecondary),
      const SizedBox(width: 8),
      Expanded(
        child: TextField(
          controller: controller,
          focusNode: focusNode,
          autofocus: autofocus,
          maxLines: 1,
          textInputAction: TextInputAction.search,
          onSubmitted: onSubmitted,
          style: style,
          cursorColor: t.color.text,
          decoration: InputDecoration.collapsed(
            hintText: hint,
            hintStyle: style.copyWith(color: t.color.textMuted),
          ),
        ),
      ),
      ValueListenableBuilder(
        valueListenable: controller,
        builder: (context, value, _) => value.text.isEmpty
            ? const SizedBox(width: 12)
            : Target(
                label: l.searchClear,
                width: 40,
                onTap: () {
                  controller.clear();
                  focusNode.requestFocus();
                },
                child: PhIconView(PhIcon.circleX, size: 17, color: t.color.textMuted),
              ),
      ),
    ],
  );
}

/// The field and "取消" in a row (§2.3, §5.7).
class SearchRow extends StatelessWidget {
  const SearchRow({
    super.key,
    required this.controller,
    required this.focusNode,
    required this.hint,
    required this.onCancel,
    this.onSubmitted,
    this.autofocus = false,
  });
  final TextEditingController controller;
  final FocusNode focusNode;
  final String hint;
  final VoidCallback onCancel;
  final ValueChanged<String>? onSubmitted;
  final bool autofocus;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Row(
      children: [
        Expanded(
          child: SearchField(
            controller: controller,
            focusNode: focusNode,
            hint: hint,
            onSubmitted: onSubmitted,
            autofocus: autofocus,
          ),
        ),
        Target(
          onTap: onCancel,
          child: Padding(
            padding: const EdgeInsets.only(left: 12, right: 4),
            child: Text(l.searchCancel, style: t.control.copyWith(color: t.color.text)),
          ),
        ),
      ],
    );
  }
}

/// The glass capsule in the input's place while searching (§5.7): where the
/// search is, and the buttons that step through its hits and list them.
class SearchCapsule extends StatelessWidget {
  const SearchCapsule({
    super.key,
    required this.search,
    required this.onOlder,
    required this.onNewer,
    required this.onList,
  });
  final ChatSearch search;
  final VoidCallback onOlder, onNewer, onList;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return ListenableBuilder(
      listenable: search,
      builder: (context, _) {
        final s = search;
        final n = s.hits.length;
        final more = !s.complete;
        Widget words(String text, Color color) => Text(
          text,
          style: t.callout.copyWith(color: color),
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        );
        VoidCallback? tap;
        Widget status;
        if (s.text.isEmpty) {
          status = words(l.chatSearchType, t.color.textMuted);
        } else if (s.unable) {
          status = words(l.chatSearchOldHelper, t.color.textMuted);
        } else if (s.error != null) {
          status = words(l.chatSearchFailed, t.color.danger);
          tap = s.retry;
        } else if (s.loading && n == 0) {
          status = Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Spinner(size: 13, color: t.color.textSecondary),
              const SizedBox(width: 8),
              Flexible(child: words(l.chatSearchSearching, t.color.textSecondary)),
            ],
          );
        } else if (n == 0) {
          status = words(l.chatSearchNone, t.color.textMuted);
        } else {
          final at = s.current;
          final String said;
          if (at == null) {
            said = more ? l.chatSearchMany(n) : l.chatSearchAll(n);
          } else {
            said = more ? l.chatSearchAtMany(at + 1, n) : l.chatSearchAtAll(at + 1, n);
          }
          status = words(said, t.color.text);
        }
        final at = s.current;
        final canOlder = n > 0 && (at == null || at < n - 1 || more);
        final canNewer = n > 0 && at != null && at > 0;
        Widget button(PhIcon icon, String label, VoidCallback? onTap) => Target(
          label: label,
          width: SearchSize.button,
          height: SearchSize.button,
          onTap: onTap,
          child: PhIconView(icon, size: 19, color: onTap == null ? t.color.textMuted : t.color.text),
        );
        return Glass(
          radius: SearchSize.capsule / 2,
          child: SizedBox(
            height: SearchSize.capsule,
            child: Row(
              children: [
                Expanded(
                  child: Semantics(
                    liveRegion: true,
                    button: tap != null,
                    child: GestureDetector(
                      behavior: HitTestBehavior.opaque,
                      onTap: tap,
                      child: Padding(
                        padding: const EdgeInsets.only(left: 20, right: 8),
                        child: Align(alignment: Alignment.centerLeft, child: status),
                      ),
                    ),
                  ),
                ),
                button(PhIcon.chevronUp, l.chatSearchOlder, canOlder ? onOlder : null),
                button(PhIcon.chevronDown, l.chatSearchNewer, canNewer ? onNewer : null),
                button(PhIcon.rows2, l.chatSearchList, n > 0 ? onList : null),
                const SizedBox(width: 8),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// What a hit is, in a word (§5.7): the user, a reply, a thought, or the
/// tool's verb.
String hitKind(L10n l, ChatSearchHit hit) => switch (hit.kind) {
  'user' => l.chatStepYou,
  'text' => l.chatStepReplyShort,
  'thinking' => l.chatStepThinking,
  'toolUse' => _verbOr(l, hit.tool),
  'toolResult' => l.chatSearchOutput,
  _ => '',
};

String _verbOr(L10n l, String? tool) {
  final verb = toolVerb(l, toolKind(tool), tool);
  return verb.isEmpty ? TextSafe.line(tool ?? '', 24) : verb;
}

/// A hit's words (§2.3): what is around the match in TextSecondary, the
/// match in Text, 600, underlined. Untrusted text, cleaned.
class HitSnippet extends StatelessWidget {
  const HitSnippet({super.key, required this.hit, this.maxLines = 2, this.style});
  final ChatSearchHit hit;
  final int maxLines;
  final TextStyle? style;

  /// Markdown's marks go: the words read as they show in the conversation.
  static String _plain(String s) => TextSafe.line(
    s,
    0,
  ).replaceAll(RegExp(r'\*\*|__|\x60'), '').replaceAllMapped(RegExp(r'(^|\s)(?:[-*+]|\d+\.) (?=\S)'), (m) => m[1]!);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final base = style ?? t.callout.copyWith(height: 1.45);
    return Text.rich(
      TextSpan(
        children: [
          TextSpan(text: _plain(hit.before)),
          TextSpan(text: _plain(hit.match), style: searchMatchStyle(t)),
          TextSpan(text: _plain(hit.after)),
        ],
      ),
      style: base.copyWith(color: t.color.textSecondary),
      maxLines: maxLines,
      overflow: TextOverflow.ellipsis,
    );
  }
}

/// Lists every hit found so far (§5.7): a solid sheet from the bottom, up to
/// 70% of the screen; older hits come as it scrolls to its end. The hit
/// tapped, by its place, or null.
Future<int?> showSearchList(BuildContext context, ChatSearch search, {required DateTime Function() now}) {
  return showModalBottomSheet<int>(
    context: context,
    backgroundColor: Colors.transparent,
    barrierColor: Tokens.of(context).color.scrim,
    elevation: 0,
    isScrollControlled: true,
    builder: (context) => _SearchList(search: search, now: now),
  );
}

class _SearchList extends StatefulWidget {
  const _SearchList({required this.search, required this.now});
  final ChatSearch search;
  final DateTime Function() now;

  @override
  State<_SearchList> createState() => _SearchListState();
}

class _SearchListState extends State<_SearchList> {
  final _scroll = ScrollController();

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_near);
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void _near() {
    final p = _scroll.position;
    if (p.extentAfter < 400) widget.search.more();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final height = MediaQuery.sizeOf(context).height * SearchSize.sheetShare;
    return SafeArea(
      child: Container(
        margin: const EdgeInsets.fromLTRB(8, 0, 8, 8),
        constraints: BoxConstraints(maxHeight: height),
        decoration: BoxDecoration(color: t.color.overlay, borderRadius: BorderRadius.circular(24)),
        clipBehavior: Clip.antiAlias,
        child: ListenableBuilder(
          listenable: widget.search,
          builder: (context, _) {
            final s = widget.search;
            final n = s.hits.length;
            final now = widget.now();
            return Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 18, 20, 10),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.baseline,
                    textBaseline: TextBaseline.alphabetic,
                    children: [
                      Text(s.complete ? l.chatSearchResults(n) : l.chatSearchResultsMore(n), style: t.title),
                      const SizedBox(width: 10),
                      Expanded(
                        child: Text(
                          s.scope == SearchScope.all ? l.chatSearchScopeAll : l.chatSearchScopeChat,
                          style: t.caption.copyWith(color: t.color.textMuted),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                    ],
                  ),
                ),
                Flexible(
                  child: ListView.builder(
                    controller: _scroll,
                    shrinkWrap: true,
                    padding: const EdgeInsets.only(bottom: 12),
                    itemCount: n + (s.loadingMore ? 1 : 0),
                    itemBuilder: (context, i) {
                      if (i >= n) {
                        return SizedBox(
                          height: 48,
                          child: Center(child: Spinner(size: 14, color: t.color.textMuted)),
                        );
                      }
                      final hit = s.hits[i];
                      final at = hit.at?.toLocal();
                      return Semantics(
                        button: true,
                        selected: s.current == i,
                        child: GestureDetector(
                          behavior: HitTestBehavior.opaque,
                          onTap: () => Navigator.of(context).pop(i),
                          child: Container(
                            color: s.current == i ? t.chip : null,
                            padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 10),
                            child: Row(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                SizedBox(
                                  width: 52,
                                  child: Text(
                                    at == null ? '' : when(l, at, now),
                                    style: t.figures.copyWith(color: t.color.textMuted, height: 1.5),
                                  ),
                                ),
                                const SizedBox(width: 8),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Text(hitKind(l, hit), style: t.tiny.copyWith(color: t.color.textMuted)),
                                      const SizedBox(height: 2),
                                      HitSnippet(hit: hit),
                                    ],
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ),
                      );
                    },
                  ),
                ),
              ],
            );
          },
        ),
      ),
    );
  }
}
