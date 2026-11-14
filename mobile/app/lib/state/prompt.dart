import 'package:flutter/foundation.dart';

// Track C (waiting for you, DESIGN-mobile §6) owns this file and may reshape
// it. The Messages page's card (§3.3) reads PromptView too.

/// What the agent waits for (protocol §6.5 `agent.waiting`).
enum WaitKind { permission, question, dialog }

@immutable
class PromptOption {
  const PromptOption(this.label, {this.description});

  /// As the terminal shows it, untranslated (§6.1). Untrusted text.
  final String label;
  final String? description;
}

/// A prompt open in a session, as read off its pane (protocol §6.14's
/// `form`) and, for a plan, from the transcript (§6.2).
@immutable
class PromptView {
  const PromptView({
    required this.kind,
    required this.question,
    this.options = const [],
    this.multi = false,
    this.frame = const [],
    this.plan,
  });

  final WaitKind kind;
  final String question;
  final List<PromptOption> options;
  final bool multi;

  /// The box's upper part: what is to be approved (a command, a diff), as
  /// plain lines. Untrusted text.
  final List<String> frame;

  /// Leaving plan mode: the plan in full, Markdown, from the transcript
  /// (§6.2). The Messages card shows its start in place of [frame].
  /// Untrusted text.
  final String? plan;
}

/// Reading and answering prompts (ADR-0050).
abstract class PromptSource {
  /// The prompt open in the session now, or null.
  PromptView? current(String sessionId);
}
