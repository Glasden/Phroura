import '../prompt.dart';
import '../sessions.dart';

// Track C owns this file: the prompts' fixtures.

class FakePrompts implements PromptSource {
  FakePrompts(this.sessions);
  final SessionsSource sessions;

  @override
  PromptView? current(String sessionId) {
    for (final s in sessions.sessions) {
      if (s.id == sessionId) return s.prompt;
    }
    return null;
  }
}
