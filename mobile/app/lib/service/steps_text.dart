import 'package:phroura_core/phroura_core.dart';

import '../l10n/app_localizations.dart';
import '../pages/chat/format.dart' show relPath;
import '../pages/chat/turns.dart' show ToolKind, toolKind;
import '../state/sessions.dart';

/// The existing chat verbs have no progressive prefix in either locale.
/// [cwd] is optional because TurnStep itself does not carry a directory.
StepView stepView(TurnStep step, L10n l, {String? cwd}) {
  final kind = toolKind(step.tool);
  final verb = switch (kind) {
    ToolKind.read => l.chatVerbRead,
    ToolKind.search => l.chatVerbSearch,
    ToolKind.edit => l.chatVerbEdit,
    ToolKind.write => l.chatVerbWrite,
    ToolKind.run => l.chatVerbRun,
    ToolKind.web => l.chatVerbWeb,
    ToolKind.agent => l.chatVerbAgent,
    ToolKind.workflow => l.chatVerbWorkflow,
    ToolKind.todo => l.chatVerbTodo,
    ToolKind.image => l.chatVerbImage,
    ToolKind.skill => l.chatVerbSkill,
    ToolKind.other => '',
  };
  var object = step.summary;
  if (object != null && {ToolKind.read, ToolKind.edit, ToolKind.write, ToolKind.image}.contains(kind)) {
    object = relPath(object, cwd);
  }
  return StepView(verb, object == null ? null : TextSafe.line(object, 0), verb);
}
