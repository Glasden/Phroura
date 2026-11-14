import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';

/// Opens [project]'s history (DESIGN-mobile §8).
Future<void> openHistory(BuildContext context, ProjectView project) =>
    pushPage(context, (_) => HistoryPage(project: project));

/// A project's resumable agent conversations of the last 30 days (§8,
/// DESIGN §9.13). The phone does not open sessions (ADR-0047), so it lists
/// them and says where to resume one.
class HistoryPage extends StatelessWidget {
  const HistoryPage({super.key, required this.project});
  final ProjectView project;

  static const _rowHeight = 58.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final pad = MediaQuery.paddingOf(context);
    final entries = [...project.history]..sort((a, b) => b.at.compareTo(a.at));
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            ListView(
              padding: EdgeInsets.fromLTRB(
                0,
                pad.top + Floating.top + Floating.control + Floating.gap,
                0,
                pad.bottom + 24,
              ),
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(Space.titleSide, 4, Space.titleSide, 14),
                  child: Text(l.projectsHistoryNote, style: t.callout.copyWith(color: t.color.textMuted)),
                ),
                Container(
                  margin: const EdgeInsets.symmetric(horizontal: Space.card),
                  decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(20)),
                  clipBehavior: Clip.antiAlias,
                  child: Column(
                    children: [
                      for (var i = 0; i < entries.length; i++)
                        Container(
                          constraints: const BoxConstraints(minHeight: _rowHeight),
                          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
                          decoration: i == 0
                              ? null
                              : BoxDecoration(
                                  border: Border(top: BorderSide(color: t.color.hairline)),
                                ),
                          child: Row(
                            children: [
                              SizedBox(
                                width: 20,
                                child: Center(
                                  child: AgentMark(entries[i].agent, size: 18, color: t.color.textSecondary),
                                ),
                              ),
                              const SizedBox(width: 12),
                              Expanded(
                                child: Text(
                                  TextSafe.line(entries[i].title, rowTextMost),
                                  style: t.body.copyWith(height: 1.35),
                                  maxLines: 1,
                                  softWrap: false,
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                              const SizedBox(width: 12),
                              Text(when(l, entries[i].at, now), style: t.figures.copyWith(color: t.color.textMuted)),
                            ],
                          ),
                        ),
                    ],
                  ),
                ),
              ],
            ),
            // A sub-page's title sits in a fade from the page's color, so it
            // reads over the rows scrolling under it (§2.2).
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
                    child: Text(
                      l.projectsHistoryTitle(TextSafe.line(project.name, rowTextMost)),
                      style: t.title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
