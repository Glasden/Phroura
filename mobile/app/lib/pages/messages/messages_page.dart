import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../shell/insets.dart';
import '../../shell/routes.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/widgets.dart';

// Track A replaces this placeholder with DESIGN-mobile §3 (canvas D1, E row).

class MessagesPage extends StatelessWidget {
  const MessagesPage({super.key});

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final insets = FloatingInsets.of(context);
    final t = Tokens.of(context);
    return ListenableBuilder(
      listenable: store.sessions,
      builder: (context, _) => ListView(
        padding: EdgeInsets.only(top: insets.top, bottom: insets.bottom),
        children: [
          LargeTitle(L10n.of(context).messagesTitle),
          for (final s in store.sessions.sessions)
            InkWell(
              onTap: () => openChat(context, s.id),
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: Space.row, vertical: 12),
                child: Row(
                  children: [
                    AgentMark(s.agent, color: t.color.textSecondary),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(s.title, style: t.rowTitle, maxLines: 1, overflow: TextOverflow.ellipsis),
                          Text(
                            _preview(s),
                            style: t.callout.copyWith(color: t.color.textMuted),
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
        ],
      ),
    );
  }

  static String _preview(SessionView s) => [
    s.project,
    if (s.step != null) '${s.step!.verb} ${s.step!.object ?? ''}' else ?s.preview,
  ].join(' · ');
}
