import '../connection.dart';
import '../settings.dart';
import '../store.dart';
import 'fake_chat.dart';
import 'fake_connection.dart';
import 'fake_device.dart';
import 'fake_prompts.dart';
import 'fake_servers.dart';
import 'fake_sessions.dart';
import 'fake_shell.dart';
import 'fake_spawns.dart';

/// The fixed states the tests and the demo show (DESIGN-mobile §3.5, canvas
/// rows D and E). Each fake decides from it what it holds.
enum Scenario {
  /// Canvas D1: one waiting, two running, one error, the rest idle.
  typical,

  /// No one waiting (E1).
  quiet,

  /// No sessions on the server (E3).
  empty,

  /// Before the first snapshot.
  connecting,

  /// Lost, retrying; the lists keep what they had (E4).
  reconnecting,

  /// Failures that are not retried (E5).
  authRejected,
  hostKeyChanged,
  helperMissing,

  /// Nothing set up yet (E6).
  firstRun,

  /// Three sessions wait at once (E2).
  many,

  /// A permission with its command and a plan to approve wait (I9).
  cards,

  /// No prompt waits; an agent asks to spawn two children (DESIGN-mobile
  /// §17), and the phone stands in for the desktop.
  spawning,

  /// The running Codex session can steer and holds both queue timings.
  steer,

  /// The coordinator in ph-docs-1 has a finished delegation review.
  review,

  /// An idle Claude session with a transcript recap and a prompt suggestion.
  claudeRecap,

  /// An idle Codex session with a recap still on its screen.
  codexRecap,

  /// The idle Claude session in atlas-api has run commands from its input
  /// (ADR-0134): one still running, one failed, one fine.
  shell,
}

/// The tests' clock: Saturday 14 November 2026, 14:20.
final fixedNow = DateTime(2026, 11, 14, 14, 20);

PhoneStore fakeStore(Scenario s, {DateTime? now, AppSettings? settings}) {
  final at = now ?? fixedNow;
  final sessions = FakeSessions.scenario(s, at);
  return PhoneStore(
    servers: FakeServers.one(FakeConnection(fakeConnection(s, at)), sessions),
    sessions: sessions,
    chats: FakeChats(at, steerDemo: s == Scenario.steer, reviewDemo: s == Scenario.review),
    prompts: FakePrompts(sessions),
    settings: settings ?? AppSettings(),
    device: FakeDevice(at),
    spawns: s == Scenario.spawning ? fakeSpawning(at) : null,
    shells: FakeShells(
      at,
      dirOf: (id) => sessions.sessions.where((v) => v.id == id).firstOrNull?.path ?? '/home/u',
      seeds: s == Scenario.shell ? fakeShellSeeds(at) : const {},
    ),
    now: () => at,
  );
}

const _key = fakePublicLine;

const _hostKey = 'SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8';

ConnectionView fakeConnection(Scenario s, DateTime now) {
  const server = 'dev-hk', address = 'ubuntu@dev-hk.example:22';
  final down = now.subtract(const Duration(minutes: 1));
  return switch (s) {
    Scenario.firstRun => const ConnectionView(state: LinkState.firstRun, publicKeyLine: _key),
    Scenario.connecting => const ConnectionView(state: LinkState.connecting, server: server, address: address),
    Scenario.reconnecting => ConnectionView(
      state: LinkState.reconnecting,
      server: server,
      address: address,
      attempt: 3,
      nextRetryAt: now.add(const Duration(seconds: 8)),
      downSince: down,
    ),
    Scenario.authRejected => ConnectionView(
      state: LinkState.failed,
      server: server,
      address: address,
      downSince: down,
      problem: LinkProblem.authRejected,
      publicKeyLine: _key,
    ),
    Scenario.hostKeyChanged => ConnectionView(
      state: LinkState.failed,
      server: server,
      address: address,
      downSince: down,
      problem: LinkProblem.hostKeyChanged,
      trustedHostKey: 'SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8',
      seenHostKey: 'SHA256:4mF0RYbOz7D2Wl9H0kq1Xh3Cqs3x8yVvTuX8fNw2pLk',
    ),
    Scenario.helperMissing => ConnectionView(
      state: LinkState.failed,
      server: server,
      address: address,
      downSince: down,
      problem: LinkProblem.helperMissing,
    ),
    _ => ConnectionView(
      state: LinkState.online,
      server: server,
      address: address,
      onlineSince: now.subtract(const Duration(hours: 3, minutes: 12)),
      publicKeyLine: _key,
      trustedHostKey: _hostKey,
      seenHostKey: _hostKey,
    ),
  };
}
