import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/icons.dart';
import '../messages/session_bits.dart';

// The phone keeps its own projects (ADR-0053 §3, DESIGN-mobile §8): adding
// one from the folders it has seen or from a typed path, and a project's
// actions.

/// Opens "添加项目" (§8).
Future<void> openAddProject(BuildContext context) => pushPage(context, (_) => const AddProjectPage());

/// Why a typed path is not taken.
enum PathProblem { relative, dots, noHome }

/// A typed path as a project's path: absolute, without `.` segments or a
/// trailing slash; `~` is the server's [home]. A record of the path, or of
/// why not.
({String? path, PathProblem? problem}) projectPath(String typed, String? home) {
  var s = typed.trim();
  if (s == '~' || s.startsWith('~/')) {
    if (home == null || !home.startsWith('/')) return (path: null, problem: PathProblem.noHome);
    s = home + s.substring(1);
  }
  if (!s.startsWith('/')) return (path: null, problem: PathProblem.relative);
  final segs = <String>[];
  for (final seg in s.split('/')) {
    if (seg.isEmpty || seg == '.') continue;
    if (seg == '..') return (path: null, problem: PathProblem.dots);
    segs.add(seg);
  }
  return (path: '/${segs.join('/')}', problem: null);
}

/// A path's last segment: a new project's name.
String folderName(String path) => path.split('/').where((s) => s.isNotEmpty).lastOrNull ?? path;

/// A folder that could be a project, as a row: its name, where it is, how
/// much it was used; tapping adds it. [added] rows show a check instead.
class CandidateRow extends StatelessWidget {
  const CandidateRow({super.key, required this.candidate, required this.added, required this.onAdd, this.home});
  final ProjectCandidate candidate;
  final bool added;
  final VoidCallback onAdd;
  final String? home;

  static const height = 58.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final c = candidate;
    final muted = t.color.textMuted;
    final used = [
      if (c.sessions > 0) l.projectsSessionsOpen(c.sessions),
      if (c.conversations > 0) l.projectsConversations(c.conversations),
    ].join(' · ');
    return Semantics(
      button: !added,
      label: added ? l.projectsAdded : l.projectsPathAdd,
      child: InkWell(
        onTap: added ? null : onAdd,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: height),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
            child: Row(
              children: [
                SizedBox(
                  width: 20,
                  child: Center(child: PhIconView(PhIcon.folder, size: 17, color: muted)),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        TextSafe.line(folderName(c.path), rowTextMost),
                        style: t.body.copyWith(height: 1.35),
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.ellipsis,
                      ),
                      const SizedBox(height: 2),
                      Row(
                        children: [
                          Flexible(
                            child: Text(
                              TextSafe.line(homePath(c.path, home), pathTextMost),
                              style: t.monoText(12, height: 1.4).copyWith(color: muted),
                              maxLines: 1,
                              softWrap: false,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                          if (used.isNotEmpty)
                            Text(' · $used', style: t.caption.copyWith(color: muted), maxLines: 1, softWrap: false),
                        ],
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                SizedBox.square(
                  dimension: 28,
                  child: added
                      ? Center(child: PhIconView(PhIcon.check, size: 17, color: muted))
                      : DecoratedBox(
                          decoration: BoxDecoration(color: t.chip, shape: BoxShape.circle),
                          child: Center(child: PhIconView(PhIcon.plus, size: 15, color: t.color.text)),
                        ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// "添加项目" (§8): the folders the phone has seen, then a path to type. Adding
/// stays on the page, so several can be added in a row.
class AddProjectPage extends StatefulWidget {
  const AddProjectPage({super.key});

  @override
  State<AddProjectPage> createState() => _AddProjectPageState();
}

class _AddProjectPageState extends State<AddProjectPage> {
  final _path = TextEditingController();

  /// Candidates added from this page: their rows keep their place, checked.
  final _added = <String>{};

  /// The candidates as the page opened: adding one does not make the list
  /// move under the finger (§1 principle 4).
  List<ProjectCandidate>? _shown;
  PathProblem? _problem;
  String? _exists, _addedName;

  @override
  void initState() {
    super.initState();
    _path.addListener(() {
      if (_problem != null || _exists != null || _addedName != null) {
        setState(() => _problem = _exists = _addedName = null);
      }
    });
  }

  @override
  void dispose() {
    _path.dispose();
    super.dispose();
  }

  void _addCandidate(ProjectCandidate c) {
    StoreScope.of(context).sessions.addProject(c.path);
    setState(() => _added.add(c.path));
  }

  void _addTyped() {
    final store = StoreScope.of(context);
    final got = projectPath(_path.text, store.connection.value.home);
    if (got.path == null) {
      setState(() => _problem = got.problem);
      return;
    }
    final path = got.path!;
    final have = store.sessions.projects.where((p) => p.path == path).firstOrNull;
    if (have != null) {
      setState(() => _exists = have.name);
      return;
    }
    store.sessions.addProject(path);
    _path.clear();
    setState(() {
      _added.add(path);
      _addedName = folderName(path);
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final pad = MediaQuery.paddingOf(context);
    final home = store.connection.value.home;
    final shown = _shown ??= store.sessions.candidates;
    Widget label(String text) => Padding(
      padding: const EdgeInsets.fromLTRB(Space.titleSide, 18, Space.titleSide, 8),
      child: Text(text, style: t.caption.copyWith(color: t.color.textMuted)),
    );
    BoxDecoration card() => BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(20));
    final hairline = BoxDecoration(
      border: Border(top: BorderSide(color: t.color.hairline)),
    );
    final message = switch ((_problem, _exists, _addedName)) {
      (PathProblem.relative, _, _) => (l.projectsPathRelative, t.color.danger),
      (PathProblem.dots, _, _) => (l.projectsPathDots, t.color.danger),
      (PathProblem.noHome, _, _) => (l.projectsPathNoHome, t.color.danger),
      (_, final String name, _) => (l.projectsPathExists(TextSafe.line(name, rowTextMost)), t.color.danger),
      (_, _, final String name) => (l.projectsPathAdded(TextSafe.line(name, rowTextMost)), t.color.textSecondary),
      _ => (l.projectsPathNote, t.color.textMuted),
    };
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            ListView(
              keyboardDismissBehavior: ScrollViewKeyboardDismissBehavior.onDrag,
              padding: EdgeInsets.fromLTRB(
                0,
                pad.top + Floating.top + Floating.control + Floating.gap,
                0,
                pad.bottom + MediaQuery.viewInsetsOf(context).bottom + 24,
              ),
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(Space.titleSide, 4, Space.titleSide, 0),
                  child: Text(l.projectsAddNote, style: t.callout.copyWith(color: t.color.textMuted)),
                ),
                label(l.projectsCandidates),
                Container(
                  margin: const EdgeInsets.symmetric(horizontal: Space.card),
                  decoration: card(),
                  clipBehavior: Clip.antiAlias,
                  child: Material(
                    type: MaterialType.transparency,
                    child: shown.isEmpty
                        ? Padding(
                            padding: const EdgeInsets.all(16),
                            child: Text(l.projectsCandidatesNone, style: t.callout.copyWith(color: t.color.textMuted)),
                          )
                        : Column(
                            children: [
                              for (var i = 0; i < shown.length; i++)
                                DecoratedBox(
                                  decoration: i == 0 ? const BoxDecoration() : hairline,
                                  child: CandidateRow(
                                    candidate: shown[i],
                                    home: home,
                                    added: _added.contains(shown[i].path),
                                    onAdd: () => _addCandidate(shown[i]),
                                  ),
                                ),
                            ],
                          ),
                  ),
                ),
                label(l.projectsPathTitle),
                Container(
                  margin: const EdgeInsets.symmetric(horizontal: Space.card),
                  padding: const EdgeInsets.all(12),
                  decoration: card(),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Container(
                        constraints: const BoxConstraints(minHeight: 56),
                        padding: const EdgeInsets.fromLTRB(12, 6, 12, 6),
                        decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(14)),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          mainAxisAlignment: MainAxisAlignment.center,
                          children: [
                            Text(
                              l.projectsPathLabel,
                              style: t.caption.copyWith(fontSize: 11.5, height: 1.3, color: t.color.textMuted),
                            ),
                            TextField(
                              key: const ValueKey('project-path'),
                              controller: _path,
                              autocorrect: false,
                              enableSuggestions: false,
                              keyboardType: TextInputType.url,
                              inputFormatters: [FilteringTextInputFormatter.singleLineFormatter],
                              textInputAction: TextInputAction.done,
                              onSubmitted: (_) => _addTyped(),
                              style: t.monoText(14, height: 1.4),
                              decoration: InputDecoration.collapsed(
                                hintText: l.projectsPathHint,
                                hintStyle: t.monoText(14, height: 1.4).copyWith(color: t.color.textMuted),
                              ),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(height: 10),
                      Row(
                        crossAxisAlignment: CrossAxisAlignment.center,
                        children: [
                          Expanded(
                            child: Padding(
                              padding: const EdgeInsets.only(left: 4, right: 12),
                              child: Text(message.$1, style: t.caption.copyWith(color: message.$2, height: 1.45)),
                            ),
                          ),
                          ListenableBuilder(
                            listenable: _path,
                            builder: (context, _) => PillButton(
                              label: l.projectsPathAdd,
                              kind: _path.text.trim().isEmpty ? PillKind.disabled : PillKind.filled,
                              height: 44,
                              onTap: _path.text.trim().isEmpty ? null : _addTyped,
                            ),
                          ),
                        ],
                      ),
                    ],
                  ),
                ),
              ],
            ),
            SubPageTitle(title: l.projectsAdd),
          ],
        ),
      ),
    );
  }
}

/// A sub-page's floating top: the glass back button and the title, in a fade
/// from the page's color so it reads over what scrolls under it (§2.2).
class SubPageTitle extends StatelessWidget {
  const SubPageTitle({super.key, required this.title});
  final String title;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final pad = MediaQuery.paddingOf(context);
    return Stack(
      children: [
        Positioned(
          top: 0,
          left: 0,
          right: 0,
          height: pad.top + Floating.top + Floating.control + Floating.gap * 2,
          child: IgnorePointer(
            child: DecoratedBox(
              decoration: BoxDecoration(
                gradient: LinearGradient(
                  begin: Alignment.topCenter,
                  end: Alignment.bottomCenter,
                  colors: [t.page, t.page, t.page.withValues(alpha: 0)],
                  stops: const [0, .6, 1],
                ),
              ),
            ),
          ),
        ),
        Positioned(
          top: pad.top + Floating.top,
          left: Floating.gap,
          right: Floating.gap,
          height: Floating.control,
          child: Stack(
            alignment: Alignment.center,
            children: [
              const Align(alignment: Alignment.centerLeft, child: GlassBackButton()),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: Floating.control + Floating.gap),
                child: Text(title, style: t.title, maxLines: 1, overflow: TextOverflow.ellipsis),
              ),
            ],
          ),
        ),
      ],
    );
  }
}

/// A project's actions (§8): rename, pin or unpin, remove. A solid sheet from
/// the bottom, as the dialogs are: it is the user's own menu, not a floating
/// control.
Future<void> showProjectActions(BuildContext context, ProjectView project) async {
  final l = L10n.of(context);
  final store = StoreScope.of(context);
  final home = store.connection.value.home;
  final picked = await showModalBottomSheet<String>(
    context: context,
    backgroundColor: Colors.transparent,
    barrierColor: Tokens.of(context).color.scrim,
    elevation: 0,
    builder: (context) {
      final t = Tokens.of(context);
      Widget action(String id, PhIcon icon, String text, {bool danger = false}) {
        final color = danger ? t.color.danger : t.color.text;
        return InkWell(
          onTap: () => Navigator.of(context).pop(id),
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: 52),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 18),
              child: Row(
                children: [
                  PhIconView(icon, size: 18, color: danger ? t.color.danger : t.color.textSecondary),
                  const SizedBox(width: 14),
                  Expanded(
                    child: Text(text, style: t.body.copyWith(color: color)),
                  ),
                ],
              ),
            ),
          ),
        );
      }

      return SafeArea(
        child: Container(
          margin: const EdgeInsets.fromLTRB(8, 0, 8, 8),
          decoration: BoxDecoration(color: t.color.overlay, borderRadius: BorderRadius.circular(24)),
          clipBehavior: Clip.antiAlias,
          child: Material(
            type: MaterialType.transparency,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(18, 18, 18, 10),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        TextSafe.line(project.name, rowTextMost),
                        style: t.title,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                      const SizedBox(height: 2),
                      Text(
                        TextSafe.line(homePath(project.path, home), pathTextMost),
                        style: t.monoText(12, height: 1.4).copyWith(color: t.color.textMuted),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
                action('rename', PhIcon.pencil, l.projectsRename),
                project.pinned == null
                    ? action('pin', PhIcon.pin, l.projectsPin)
                    : action('unpin', PhIcon.pinOff, l.projectsUnpin),
                action('remove', PhIcon.trash2, l.projectsRemove, danger: true),
                Padding(
                  padding: const EdgeInsets.fromLTRB(12, 6, 12, 12),
                  child: PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop()),
                ),
              ],
            ),
          ),
        ),
      );
    },
  );
  if (!context.mounted) return;
  switch (picked) {
    case 'rename':
      final name = await _askName(context, project);
      if (name != null) store.sessions.renameProject(project.path, name);
    case 'pin':
      store.sessions.pinProject(project.path, true);
    case 'unpin':
      store.sessions.pinProject(project.path, false);
    case 'remove':
      if (await _confirmRemove(context, project)) store.sessions.removeProject(project.path);
  }
}

Dialog _dialog(BuildContext context, List<Widget> children) {
  final t = Tokens.of(context);
  return Dialog(
    backgroundColor: t.color.overlay,
    surfaceTintColor: Colors.transparent,
    insetPadding: const EdgeInsets.symmetric(horizontal: 24),
    shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
    child: Padding(
      padding: const EdgeInsets.fromLTRB(20, 20, 20, 16),
      child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.stretch, children: children),
    ),
  );
}

/// The new name, or null when the user let it be.
Future<String?> _askName(BuildContext context, ProjectView project) => showDialog<String>(
  context: context,
  barrierColor: Tokens.of(context).color.scrim,
  builder: (_) => _NameDialog(project: project),
);

/// Owns its field, so the field outlives the dialog's exit.
class _NameDialog extends StatefulWidget {
  const _NameDialog({required this.project});
  final ProjectView project;

  @override
  State<_NameDialog> createState() => _NameDialogState();
}

class _NameDialogState extends State<_NameDialog> {
  late final _name = TextEditingController(text: widget.project.name)
    ..selection = TextSelection(baseOffset: 0, extentOffset: widget.project.name.length);

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _done() {
    final v = _name.text.trim();
    if (v.isNotEmpty) Navigator.of(context).pop(v);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return _dialog(context, [
      Text(l.projectsRenameTitle, style: t.title),
      const SizedBox(height: 12),
      Container(
        constraints: const BoxConstraints(minHeight: 52),
        padding: const EdgeInsets.fromLTRB(12, 6, 12, 6),
        decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(14)),
        alignment: Alignment.centerLeft,
        child: TextField(
          key: const ValueKey('project-name'),
          controller: _name,
          autofocus: true,
          inputFormatters: [FilteringTextInputFormatter.singleLineFormatter],
          textInputAction: TextInputAction.done,
          onSubmitted: (_) => _done(),
          style: t.body,
          decoration: InputDecoration.collapsed(
            hintText: folderName(widget.project.path),
            hintStyle: t.body.copyWith(color: t.color.textMuted),
          ),
        ),
      ),
      const SizedBox(height: 16),
      ListenableBuilder(
        listenable: _name,
        builder: (context, _) => PillRow(
          children: [
            PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop()),
            PillButton(
              label: l.projectsRename,
              kind: _name.text.trim().isEmpty ? PillKind.disabled : PillKind.filled,
              height: 44,
              onTap: _name.text.trim().isEmpty ? null : _done,
            ),
          ],
        ),
      ),
    ]);
  }
}

Future<bool> _confirmRemove(BuildContext context, ProjectView project) async {
  final ok = await showDialog<bool>(
    context: context,
    barrierColor: Tokens.of(context).color.scrim,
    builder: (context) {
      final t = Tokens.of(context);
      final l = L10n.of(context);
      return _dialog(context, [
        Text(l.projectsRemoveTitle(TextSafe.line(project.name, rowTextMost)), style: t.title),
        const SizedBox(height: 8),
        Text(l.projectsRemoveBody, style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary)),
        const SizedBox(height: 16),
        PillRow(
          children: [
            PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop(false)),
            PillButton(
              label: l.projectsRemoveConfirm,
              kind: PillKind.danger,
              height: 44,
              onTap: () => Navigator.of(context).pop(true),
            ),
          ],
        ),
      ]);
    },
  );
  return ok == true;
}
