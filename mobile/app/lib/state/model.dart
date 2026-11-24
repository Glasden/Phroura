import 'package:flutter/foundation.dart';

import 'prompt.dart' show Sent;

/// One model the picker offers (ADR-0056, DESIGN-mobile §5.4).
@immutable
class ModelOption {
  const ModelOption({
    required this.id,
    required this.name,
    this.efforts = const [],
    this.defaultEffort,
    this.tiers = const [],
  });

  /// What chat.model takes (protocol §6.23): Claude's alias, Codex's catalog
  /// id.
  final String id;

  /// Shown in the list: the catalog's name, made safe, or the id when it has
  /// none. Claude's `default` is named by the interface, not here.
  final String name;

  /// The levels this model takes, in the catalog's order. Claude's levels
  /// are in [ModelCatalog.efforts]. An agy model can have no level choices.
  final List<String> efforts;

  /// Codex: the level a switch to this model takes (ADR-0030), one of
  /// [efforts]; null when the catalog names none.
  final String? defaultEffort;

  /// Codex: the service tiers this model has besides standard, as the catalog
  /// names them (protocol §6.16, ADR-0103).
  final List<String> tiers;
}

/// The role choices agy's Orchestrator offers.
@immutable
class ModelRoles {
  const ModelRoles({required this.planners, required this.executors});
  final List<ModelOption> planners, executors;
}

/// What an agent's picker can choose from.
@immutable
class ModelCatalog {
  const ModelCatalog({
    required this.models,
    this.efforts = const [],
    this.auto = false,
    this.ultracode = false,
    this.fast = false,
    this.binding,
    this.conflict = false,
    this.roles,
  });
  final String? binding;

  /// Empty because OpenCode's TUI and its session disagree (ADR-0080).
  final bool conflict;

  /// In the order the list shows them.
  final List<ModelOption> models;

  final ModelRoles? roles;

  /// The levels for every model, low to high, when a model has none of its
  /// own (Claude).
  final List<String> efforts;

  /// Claude: "auto" sits apart at the track's left end.
  final bool auto;

  /// Claude: the sheet has the Ultracode switch.
  final bool ultracode;

  /// Claude: the sheet has the fast mode switch (ADR-0103).
  final bool fast;

  /// The levels [model] takes: its own, else the catalog's.
  List<String> effortsOf(String model) {
    final own = models.where((m) => m.id == model).firstOrNull?.efforts ?? const <String>[];
    return own.isNotEmpty ? own : efforts;
  }

  bool get isEmpty => models.isEmpty;

  /// Nothing to choose from: the agent has no picker, or Codex's catalog
  /// could not be read.
  static const empty = ModelCatalog(models: []);

  /// Nothing to choose from while OpenCode's two sides disagree, told by a
  /// helper that does not tell the TUI's selection.
  static const conflicted = ModelCatalog(models: [], conflict: true);
}

/// Claude's fixed table (ADR-0024): aliases follow Claude Code to the newest
/// model of their kind; the agent's default first.
const claudeCatalog = ModelCatalog(
  models: [
    ModelOption(id: 'default', name: 'Default'),
    ModelOption(id: 'opus', name: 'Opus'),
    ModelOption(id: 'fable', name: 'Fable'),
    ModelOption(id: 'sonnet', name: 'Sonnet'),
    ModelOption(id: 'haiku', name: 'Haiku'),
  ],
  efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
  auto: true,
  ultracode: true,
  fast: true,
);

/// One role to apply to agy's Orchestrator.
@immutable
class ModelRole {
  const ModelRole(this.id, [this.effort]);
  final String id;
  final String? effort;

  @override
  bool operator ==(Object other) => other is ModelRole && other.id == id && other.effort == effort;

  @override
  int get hashCode => Object.hash(id, effort);
}

/// One model switch (protocol §6.23). Claude changes one setting, Codex
/// sends a model and level together, and Pi applies a bound live selection.
@immutable
class ModelChange {
  const ModelChange.model(String model) : this._(model: model);
  const ModelChange.effort(String effort) : this._(effort: effort);
  const ModelChange.ultracode(bool ultracode) : this._(ultracode: ultracode);
  const ModelChange.fast(bool fast) : this._(fast: fast);

  /// Codex's model and level, and a speed only when the user changed it
  /// (ADR-0103): without one Codex keeps its own.
  const ModelChange.codex(String model, String effort, [String? speed])
    : this._(model: model, effort: effort, speed: speed);
  const ModelChange.live(String model, String? effort, String binding)
    : this._(model: model, effort: effort, binding: binding);
  const ModelChange.orchestrator(ModelRole planner, ModelRole executor, String binding)
    : this._(model: 'orchestrator', binding: binding, planner: planner, executor: executor);
  const ModelChange._({
    this.model,
    this.effort,
    this.ultracode,
    this.fast,
    this.speed,
    this.binding,
    this.planner,
    this.executor,
  });
  final String? binding;

  final String? model;
  final String? effort;
  final bool? ultracode;

  /// Claude's fast mode (/fast on, /fast off); Codex's service tier.
  final bool? fast;
  final String? speed;
  final ModelRole? planner, executor;

  @override
  bool operator ==(Object other) =>
      other is ModelChange &&
      other.model == model &&
      other.effort == effort &&
      other.ultracode == ultracode &&
      other.fast == fast &&
      other.speed == speed &&
      other.binding == binding &&
      other.planner == planner &&
      other.executor == executor;

  @override
  int get hashCode => Object.hash(model, effort, ultracode, fast, speed, binding, planner, executor);

  @override
  String toString() => 'ModelChange(model: $model, effort: $effort, ultracode: $ultracode, fast: $fast, speed: $speed)';
}

/// OpenCode's default variant as a stop of the picker: the level that sends
/// no variant, so the model's default applies (protocol §6.23).
const openCodeDefault = 'default';

/// An OpenCode session whose TUI holds a selection the session lacks
/// (protocol §6.16 modelConflict): the one choice that can go is that
/// selection, which writes it to the session (ADR-0080).
@immutable
class ModelConflict {
  const ModelConflict({required this.model, this.name, this.effort, required this.binding});
  final String model;
  final String? name, effort;
  final String binding;

  /// The switch that adopts it.
  ModelChange get adopt => ModelChange.live(model, effort, binding);

  @override
  bool operator ==(Object other) =>
      other is ModelConflict &&
      other.model == model &&
      other.name == name &&
      other.effort == effort &&
      other.binding == binding;

  @override
  int get hashCode => Object.hash(model, name, effort, binding);
}

/// chat.model's answer: sent with the command that went, which the
/// transcript then shows as a user row (Claude), or why not.
@immutable
class ModelSent {
  const ModelSent(this.sent, {this.command});
  final Sent sent;

  /// The command pasted, when sent.
  final String? command;
}
