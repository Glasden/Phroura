import 'dart:async';
import 'dart:math' as math;
import 'dart:ui' show ImageFilter, lerpDouble;

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../glass/glass.dart';
import '../../theme/glass_style.dart';
import '../../l10n/app_localizations.dart';
import '../../state/chat.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/switch.dart';
import 'cards.dart' show effortWord;
import 'format.dart' show ChatSize, Target;

/// The picker's measures (DESIGN-mobile §5.4, canvas J row).
abstract final class ModelSize {
  /// The effort bar: its inset from the screen's edges, height, and the
  /// track's inner inset; Claude's "auto" capsule; a stop's dot and the
  /// knob.
  static const barSide = 24.0;
  static const bar = 60.0;
  static const barInset = 4.0;
  static const auto = 64.0;
  static const dot = 6.0;
  static const knob = 44.0;

  /// The first and last stops' centers from the track's ends.
  static const stopEnd = 26.0;

  /// The title over the bar: its bottom above the bar's bottom.
  static const titleAbove = 68.0;

  /// The sheet: inset from the screen's edges, corner; its group and rows.
  static const sheetInset = 8.0;
  static const sheetRadius = 34.0;
  static const groupRadius = 22.0;
  static const modelRow = 56.0;
  static const ultracodeRow = 66.0;

  /// Claude's fast mode switch, as Ultracode's; Codex's speeds, a row of pills
  /// under the model (ADR-0103).
  static const fastRow = 66.0;
  static const speedRow = 52.0;
  static const done = 54.0;

  /// agy's Orchestrator roles in the sheet: the room of a role's level bar
  /// under its row, the bar's height in it (ADR-0113); a speed's pill.
  static const levelRow = 52.0;
  static const levelBar = 40.0;
  static const levelPill = 32.0;

  /// The flame in the knob at the top level (ADR-0113).
  static const flame = 18.0;

  /// The knob's lens, risen, against its disc at rest (ADR-0115): a little
  /// taller than the bar, so that it reads as a bead over it.
  static const lensRise = 1.5;

  /// The list over the model row: width, corner, a row's least height, and
  /// its right edge in from the screen's.
  static const listWidth = 236.0;
  static const listRadius = 24.0;
  static const listRow = 48.0;
  static const listRight = 26.0;

  /// A catalog longer than this has a search field over its list (ADR-0081),
  /// this high.
  static const searchMore = 8;
  static const searchField = 40.0;

  static const knobMotion = Duration(milliseconds: 220);
  static const sheetMotion = Duration(milliseconds: 320);
  static const listMotion = Duration(milliseconds: 200);
}

/// A model's name is at most this long (as the desktop's).
const _nameMost = 48;

/// A name for a Claude model's id as the agent writes its names:
/// "claude-opus-5-5" is Opus 5.5, "claude-3-5-sonnet-20241022" Sonnet 3.5.
/// Another provider's id shows without its provider; an id it can't read
/// shows as it is (the desktop's chatModelOfID).
String modelNameOfId(String id) {
  final at = id.indexOf('claude-');
  if (at < 0) {
    // Another provider's id, without its provider: openai/gpt-6.2-sol is gpt-6.2-sol.
    final slash = id.indexOf('/');
    return slash > 0 && slash < id.length - 1 ? id.substring(slash + 1) : id;
  }
  var s = id.substring(at + 'claude-'.length);
  var suffix = '';
  final bracket = s.indexOf('[');
  if (bracket >= 0) {
    suffix = ' ${s.substring(bracket)}';
    s = s.substring(0, bracket);
  }
  final tag = s.indexOf(RegExp('[@:]'));
  if (tag >= 0) s = s.substring(0, tag);
  var family = '';
  final version = <String>[];
  final letters = RegExp(r'^[a-z]+$'), digits = RegExp(r'^[0-9]{1,2}$');
  for (final part in s.split('-')) {
    if (part.isNotEmpty && letters.hasMatch(part) && family.isEmpty) {
      family = part;
    } else if (digits.hasMatch(part)) {
      version.add(part);
    } else if (family.isNotEmpty) {
      // A date, or a provider's revision: the name is complete.
      break;
    }
  }
  if (family.isEmpty) return id;
  var name = family[0].toUpperCase() + family.substring(1);
  if (version.isNotEmpty) name += ' ${version.join('.')}';
  return name + suffix;
}

/// The model and level the agent is on, as its record says (protocol §6.13,
/// model). Every field is untrusted text.
@immutable
class ModelNow {
  const ModelNow({
    this.id,
    this.name,
    this.effort,
    this.ultracode = false,
    this.speed,
    this.planner,
    this.executor,
    this.plannerName,
  });

  factory ModelNow.of(Map<String, Object?>? m) {
    String? str(Object? v) => v is String && v.isNotEmpty ? v : null;
    ModelRole? role(Object? v) {
      final id = v is Map ? str(v['id']) : null;
      return id == null ? null : ModelRole(id, str((v as Map)['effort']));
    }

    final planner = m?['planner'];
    return ModelNow(
      id: str(m?['id']),
      name: str(m?['name']),
      effort: str(m?['effort']),
      ultracode: m?['ultracode'] == true,
      speed: str(m?['speed']),
      planner: role(planner),
      executor: role(m?['executor']),
      plannerName: planner is Map ? str(planner['name']) : null,
    );
  }

  final String? id;

  /// agy's Orchestrator: its two roles, and the planner's own name (§6.16).
  final ModelRole? planner, executor;
  final String? plannerName;

  /// The agent's own name for it.
  final String? name;
  final String? effort;
  final bool ultracode;

  /// Claude's fast mode ("fast", "standard") or Codex's service tier
  /// ("standard", "priority", "ultrafast"), protocol §6.13; null while
  /// nothing said it.
  final String? speed;

  /// What it shows by: the agent's name, else the catalog's for its id
  /// (Codex), else one made of its id; made safe. Null when nothing says.
  String? shown(ModelCatalog catalog) {
    final listed = catalog.models.where((m) => m.id == id).firstOrNull?.name;
    final raw = name ?? (id == null ? null : (listed ?? modelNameOfId(id!)));
    if (raw == null) return null;
    final safe = TextSafe.line(raw, _nameMost);
    return safe.isEmpty ? null : safe;
  }

  /// As [shown], and agy's Orchestrator by its planner too, as the desktop's
  /// button (ADR-0090).
  String? shownWithPlanner(ModelCatalog catalog) {
    final name = shown(catalog);
    final planner = id == chatOrchestratorModel && plannerName != null ? TextSafe.line(plannerName!, _nameMost) : '';
    return name == null || planner.isEmpty ? name : '$name · $planner';
  }

  /// Claude: the alias of the kind it is on, as its name or id says; null
  /// when none is. The default is a choice, not a kind.
  String? kindIn(ModelCatalog catalog) {
    final s = (name ?? id ?? '').toLowerCase();
    if (s.isEmpty) return null;
    for (final m in catalog.models) {
      if (m.id != 'default' && s.contains(m.id)) return m.id;
    }
    return null;
  }
}

/// What the picker has chosen (ADR-0056): the model (Claude's alias or
/// Codex's id), the level ("auto" is Claude's auto), Ultracode.
@immutable
class ModelPick {
  const ModelPick({
    this.model,
    this.effort,
    this.ultracode = false,
    this.fast = false,
    this.speed,
    this.planner,
    this.executor,
  });

  /// Where the picker starts: the agent's settings, as far as the catalog
  /// can name them.
  factory ModelPick.of(ModelNow now, ModelCatalog catalog, {required bool claude}) {
    final e = now.effort;
    if (claude) {
      return ModelPick(
        model: now.kindIn(catalog),
        effort: e != null && (catalog.efforts.contains(e) || (catalog.auto && e == 'auto')) ? e : null,
        ultracode: now.ultracode,
        fast: now.speed == 'fast',
      );
    }
    final listed = now.id != null && catalog.models.any((m) => m.id == now.id);
    final tiers = catalog.models.where((m) => m.id == now.id).firstOrNull?.tiers ?? const <String>[];
    final roles = catalog.roles;
    final orchestrator = listed && now.id == chatOrchestratorModel && roles != null;
    return ModelPick(
      model: listed ? now.id : null,
      effort: listed && e != null && catalog.effortsOf(now.id!).contains(e) ? e : null,
      speed: listed && codexSpeeds(tiers).contains(now.speed) ? now.speed : null,
      planner: orchestrator ? fitRole(now.planner, roles.planners) : null,
      executor: orchestrator ? fitRole(now.executor, roles.executors) : null,
    );
  }

  final String? model;
  final String? effort;
  final bool ultracode;

  /// Claude's fast mode; Codex's speed, one of [codexSpeeds], null while
  /// unknown (ADR-0103).
  final bool fast;
  final String? speed;

  /// agy's Orchestrator: the roles chosen, both sent together (§6.23).
  final ModelRole? planner, executor;

  ModelPick copyWith({
    String? model,
    String? effort,
    bool? ultracode,
    bool? fast,
    String? speed,
    ModelRole? planner,
    ModelRole? executor,
  }) => ModelPick(
    model: model ?? this.model,
    effort: effort ?? this.effort,
    ultracode: ultracode ?? this.ultracode,
    fast: fast ?? this.fast,
    speed: speed ?? this.speed,
    planner: planner ?? this.planner,
    executor: executor ?? this.executor,
  );

  /// The commands from [from] to this (protocol §6.23): Claude's one by one,
  /// model, level, Ultracode, fast mode last, as /fast on may change the model
  /// (ADR-0103); Codex's one, the model with its level, and the speed only
  /// when it changed.
  List<ModelChange> changesFrom(ModelPick from, {required bool claude, String? binding}) {
    if (binding != null) {
      if (model == null || this == from) return const [];
      if (model == chatOrchestratorModel) {
        final p = planner, e = executor;
        return p == null || e == null ? const [] : [ModelChange.orchestrator(p, e, binding)];
      }
      return [ModelChange.live(model!, effort, binding)];
    }
    if (claude) {
      return [
        if (model != null && model != from.model) ModelChange.model(model!),
        if (effort != null && effort != from.effort) ModelChange.effort(effort!),
        if (ultracode != from.ultracode) ModelChange.ultracode(ultracode),
        if (fast != from.fast) ModelChange.fast(fast),
      ];
    }
    final speedChanged = speed != null && speed != from.speed;
    if (model == null || effort == null || (model == from.model && effort == from.effort && !speedChanged)) {
      return const [];
    }
    return [ModelChange.codex(model!, effort!, speedChanged ? speed : null)];
  }

  @override
  bool operator ==(Object other) =>
      other is ModelPick &&
      other.model == model &&
      other.effort == effort &&
      other.ultracode == ultracode &&
      other.fast == fast &&
      other.speed == speed &&
      other.planner == planner &&
      other.executor == executor;

  @override
  int get hashCode => Object.hash(model, effort, ultracode, fast, speed, planner, executor);
}

/// The speeds the picker offers a Codex model of these service tiers
/// (ADR-0103): standard, then priority and ultrafast as far as it has them;
/// none when it has neither. Flex, which subscriptions can't use, is never
/// one.
List<String> codexSpeeds(List<String> tiers) {
  final speeds = [
    'standard',
    for (final t in const ['priority', 'ultrafast'])
      if (tiers.contains(t)) t,
  ];
  return speeds.length > 1 ? speeds : const [];
}

/// A speed in words: Codex's priority tier and Claude's fast mode are both
/// Fast; null for one it does not know.
String? speedWord(L10n l, String? speed) => switch (speed) {
  'standard' => l.modelSpeedStandard,
  'fast' || 'priority' => l.modelSpeedFast,
  'ultrafast' => l.modelSpeedUltrafast,
  _ => null,
};

/// A role kept when its model is a candidate, with its level if the model has
/// it, else the first candidate; a level the model lacks becomes its top one,
/// agy's own choice for the Orchestrator's roles (as the desktop, ADR-0090).
ModelRole? fitRole(ModelRole? role, List<ModelOption> options) {
  if (options.isEmpty) return null;
  final m = options.where((o) => o.id == role?.id).firstOrNull ?? options.first;
  final effort = role?.id == m.id && m.efforts.contains(role?.effort) ? role?.effort : m.efforts.lastOrNull;
  return ModelRole(m.id, effort);
}

/// A level in words: the desktop's names, and Codex's own beyond them.
String levelWord(L10n l, String level) => switch (level) {
  'minimal' => l.chatEffortMinimal,
  'none' || 'off' => l.chatEffortNone,
  'ultra' => l.chatEffortUltra,
  'persistent' => l.chatEffortPersistent,
  openCodeDefault => l.modelDefault,
  _ => effortWord(l, level),
};

/// The levels whose knob has the flame: time and use clearly higher than the
/// rest (ADR-0113).
bool topLevel(String? level) => level == 'max' || level == 'ultra';

/// What the list calls a model: Claude's default by the interface, the rest
/// by the catalog; one the catalog names by its id alone, without its
/// provider.
String optionName(L10n l, ModelOption m, {required bool claude}) => claude && m.id == 'default'
    ? l.modelDefault
    : m.name == m.id
    ? modelNameOfId(m.id)
    : m.name;

/// A provider's models in a catalog, in the catalog's order.
typedef ModelGroup = ({String provider, List<ModelOption> models});

/// The models matching [query] by provider, the part of a live catalog's id
/// before its first "/", in the order the providers first come (ADR-0081).
/// [many] says that the catalog has more than one provider, so that the
/// groups show their names; a catalog that is not live is one group of no
/// provider. Every word of [query] is to be in a model's name or its id,
/// ignoring case.
({List<ModelGroup> groups, bool many}) modelGroups(List<ModelOption> models, {required bool live, String query = ''}) {
  final words = query.toLowerCase().split(RegExp(r'\s+')).where((w) => w.isNotEmpty).toList();
  final providers = <String>{};
  final groups = <String, List<ModelOption>>{};
  for (final m in models) {
    final slash = m.id.indexOf('/');
    final provider = live && slash > 0 ? m.id.substring(0, slash) : '';
    providers.add(provider);
    final hay = '${m.name} ${m.id}'.toLowerCase();
    if (!words.every(hay.contains)) continue;
    (groups[provider] ??= []).add(m);
  }
  return (groups: [for (final g in groups.entries) (provider: g.key, models: g.value)], many: providers.length > 1);
}

/// "Opus 5.5 很高 · Ultracode · 快速": the settings in words; a standard
/// speed goes unsaid.
String modelWords(L10n l, String? name, String? effort, {bool ultracode = false, String? speed}) {
  final s = [?name, if (effort != null) levelWord(l, effort)].join(' ');
  final fast = speed == 'standard' ? null : speedWord(l, speed);
  return [if (s.isNotEmpty) s, if (ultracode) 'Ultracode', ?fast].join(' · ');
}

/// Where the gauge's needle points: [effort]'s place among [levels], 0 to 1;
/// null (straight up) for auto or a level it does not know.
double? gaugeAt(List<String> levels, String? effort) {
  final i = effort == null ? -1 : levels.indexOf(effort);
  if (i < 0) return null;
  return levels.length > 1 ? i / (levels.length - 1) : 1;
}

/// The model button's mark (§5.4): a 270° arc open at the bottom, and a
/// needle on a small ring that turns with the level from left to right, the
/// arc lit up to it; straight up and unlit for auto or unknown.
class EffortGauge extends StatelessWidget {
  const EffortGauge({super.key, required this.size, required this.color, this.at});
  final double size;
  final Color color;
  final double? at;

  @override
  Widget build(BuildContext context) => CustomPaint(size: Size.square(size), painter: _GaugePainter(at, color));
}

class _GaugePainter extends CustomPainter {
  _GaugePainter(this.at, this.color);
  final double? at;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    // Drawn on a 24 grid, the arc's box centered on it.
    canvas.scale(size.width / 24);
    const c = Offset(12, 13.2);
    final rect = Rect.fromCircle(center: c, radius: 9);
    double rad(double d) => d * math.pi / 180;
    final stroke = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.7
      ..strokeCap = StrokeCap.round
      ..color = color.withValues(alpha: color.a * .38);
    // From 135° on the canvas (lower left, clockwise) over the top to 45°.
    canvas.drawArc(rect, rad(135), rad(270), false, stroke);
    stroke.color = color;
    final f = at;
    // The needle from 180° (low) to 0° (high), counterclockwise as on paper;
    // auto straight up.
    final deg = f == null ? 90.0 : 180 - f.clamp(0.0, 1.0) * 180;
    if (f != null) canvas.drawArc(rect, rad(135), rad(225 - deg), false, stroke);
    final a = rad(deg);
    final toward = Offset(math.cos(a), -math.sin(a));
    const hub = 2.1;
    canvas.drawCircle(c, hub, stroke);
    canvas.drawLine(c + toward * hub, c + toward * 6.3, stroke);
  }

  @override
  bool shouldRepaint(_GaugePainter old) => old.at != at || old.color != color;
}

/// The effort bar (§5.4): glass, 60 high; Claude's "auto" capsule at its
/// left end, then a track of stops. The picked stretch fills in Inverse round
/// an OnInverse knob on the picked stop, which rises into a glass lens while
/// it is held or slides. Tap a stop or drag along the track.
class EffortSlider extends StatefulWidget {
  const EffortSlider({
    super.key,
    required this.levels,
    required this.picked,
    required this.onPick,
    this.auto = false,
    this.enabled = true,
    this.glass,
    this.glassRadius,
    this.content = 1,
  });

  /// Low to high.
  final List<String> levels;

  /// One of [levels], "auto", or null for none.
  final String? picked;

  /// Claude: the "auto" capsule.
  final bool auto;
  final bool enabled;
  final ValueChanged<String> onPick;

  /// Where its glass is while it changes from the input's shape to its own
  /// (DESIGN-mobile §5.4), in its box; null: all of the box. Its corners:
  /// [glassRadius], or round.
  final Rect? glass;
  final double? glassRadius;

  /// How much of what is on the glass shows, 0 to 1, while it comes and goes.
  final double content;

  @override
  State<EffortSlider> createState() => _EffortSliderState();
}

class _EffortSliderState extends State<EffortSlider> with TickerProviderStateMixin {
  /// How far the knob's lens has risen out of its disc, 0 to 1 (DESIGN-mobile
  /// §12, ADR-0115): up while a finger is on the track and while the knob
  /// slides to another stop, back down once it is there.
  late final _lift = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 150),
    reverseDuration: const Duration(milliseconds: 260),
  );

  /// The wait for the knob to get to its stop before the lens settles; a
  /// controller, not a timer, so that it ends with the slider.
  late final _dwell = AnimationController(vsync: this, duration: ModelSize.knobMotion);
  int _settling = 0;
  bool _holding = false;

  /// Whether the lens rises at all: there is a shader to make it, and motion.
  bool _rises = false;

  double get _risen => _rises ? Curves.easeOut.transform(_lift.value) : 0;

  void _rise() {
    if (!_rises) return;
    _settling++;
    _dwell.stop();
    _lift.forward();
  }

  void _settle() {
    if (!_rises) return;
    final mine = ++_settling;
    _dwell.forward(from: 0).whenCompleteOrCancel(() {
      if (mounted && mine == _settling && !_holding) _lift.reverse();
    });
  }

  void _hold(bool on) {
    _holding = on;
    on ? _rise() : _settle();
  }

  @override
  void didUpdateWidget(EffortSlider old) {
    super.didUpdateWidget(old);
    // The knob goes to another stop: up while it slides.
    if (old.picked != widget.picked && old.levels.contains(old.picked) && widget.levels.contains(widget.picked)) {
      _rise();
      _settle();
    }
  }

  @override
  void dispose() {
    _lift.dispose();
    _dwell.dispose();
    super.dispose();
  }

  /// Without the shader: an Inverse disc over the quieter fill, the flame
  /// OnInverse on it (canvas J3, solid).
  Widget _solidKnob(
    Tokens t, {
    required bool flame,
    required double dim,
    required double shown,
    required BoxShadow shadow,
  }) => Center(
    child: SizedBox.square(
      dimension: ModelSize.knob,
      child: DecoratedBox(
        decoration: BoxDecoration(
          shape: BoxShape.circle,
          color: t.color.inverse.withValues(alpha: t.color.inverse.a * dim * shown),
          boxShadow: [shadow.copyWith(color: shadow.color.withValues(alpha: shadow.color.a * shown))],
        ),
        child: flame
            ? Center(
                child: Opacity(
                  opacity: dim * shown,
                  child: PhIconView(PhIcon.flame, size: ModelSize.flame, color: t.color.onInverse),
                ),
              )
            : null,
      ),
    ),
  );

  /// With the shader: at rest an OnInverse disc in the fill's round end, as
  /// the sheet's level bar and the desktop's slider; held or sliding, a clear
  /// lens rises out of it, a little larger, and bends the fill's edge, which
  /// draws back to the stop's center under it. The lens is not always there:
  /// at rest it showed the fill's edge as half a dark disc and half a light
  /// one, a drop stuck on the bar.
  Widget _glassKnob(
    Tokens t, {
    required bool flame,
    required double dim,
    required double shown,
    required BoxShadow shadow,
  }) {
    final k = _risen, rest = 1 - k;
    final lens = ModelSize.knob * (1 + (ModelSize.lensRise - 1) * k);
    Widget flameIn(Color color) => PhIconView(PhIcon.flame, size: ModelSize.flame, color: color);
    return Stack(
      alignment: Alignment.center,
      clipBehavior: Clip.none,
      children: [
        if (k < 1)
          SizedBox.square(
            dimension: ModelSize.knob,
            child: DecoratedBox(
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: t.color.onInverse.withValues(alpha: t.color.onInverse.a * dim * shown * rest),
                boxShadow: [shadow.copyWith(color: shadow.color.withValues(alpha: shadow.color.a * shown * rest))],
              ),
            ),
          ),
        // Its own refraction fades with what is on the bar, never under an
        // Opacity; it comes by rising, as the tabs' lens.
        if (k > .01)
          OverflowBox(
            maxWidth: lens,
            maxHeight: lens,
            child: SizedBox.square(
              dimension: lens,
              child: GlassLens(radius: lens / 2, lift: _lift, fade: shown),
            ),
          ),
        // On the disc the flame is in the fill's ink, as the level bar's.
        if (flame && rest > .01) Opacity(opacity: dim * shown * rest, child: flameIn(t.color.inverse)),
        // The lens shows the fill's edge bent across it, dark on one side and
        // light on the other: OnInverse over a soft Inverse halo reads on
        // both, as an icon over a picture.
        if (flame && k > .01)
          Opacity(
            opacity: dim * shown * k,
            child: Stack(
              alignment: Alignment.center,
              children: [
                ImageFiltered(imageFilter: ImageFilter.blur(sigmaX: 1.6, sigmaY: 1.6), child: flameIn(t.color.inverse)),
                flameIn(t.color.onInverse),
              ],
            ),
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final reduce = MediaQuery.disableAnimationsOf(context);
    final motion = reduce ? Duration.zero : ModelSize.knobMotion;
    const curve = Cubic(.2, .8, .2, 1);
    final dim = widget.enabled ? 1.0 : .4;
    final shown = widget.content.clamp(0.0, 1.0);
    Color faded(Color c) => c.withValues(alpha: c.a * dim);
    // Without the shader there is no lens to bend the fill's edge: a quieter
    // fill and an Inverse knob over it (canvas J3, solid).
    final solid = !GlassScope.of(context).shader;
    final shadow = GlassStyle.of(context).lensShadow;
    _rises = !solid && !reduce;
    return SizedBox(
      height: ModelSize.bar,
      child: LayoutBuilder(
        builder: (context, box) {
          const inset = ModelSize.barInset, inner = ModelSize.bar - inset * 2;
          final left = widget.auto ? inset + ModelSize.auto + inset : inset;
          final track = box.maxWidth - left - inset;
          final levels = widget.levels;
          final n = levels.length;
          const first = ModelSize.stopEnd;
          final step = n > 1 ? (track - first * 2) / (n - 1) : 0.0;
          double center(int i) => first + i * step;
          final autoOn = widget.auto && widget.picked == 'auto';
          final sel = autoOn ? -1 : levels.indexOf(widget.picked ?? '');
          int nearest(double dx) => n <= 1 ? 0 : ((dx - first) / step).round().clamp(0, n - 1);
          void pickAt(double dx) {
            if (n == 0) return;
            final level = levels[nearest(dx)];
            if (level != widget.picked) widget.onPick(level);
          }

          final dotOn = faded(solid ? t.color.textSecondary : t.color.onInverse.withValues(alpha: t.dark ? .42 : .6));
          final fill = solid ? t.color.text.withValues(alpha: t.dark ? .2 : .13) : t.color.inverse;
          final fillTo = sel < 0 ? 0.0 : math.min(track, center(sel) + inner / 2);
          final dotOff = faded(t.color.textMuted.withValues(alpha: .55));
          // The glass alone, which may still have the input's shape; what is on
          // it goes over it, at its own place, and fades by itself.
          final glass = Glass(radius: widget.glassRadius ?? ModelSize.bar / 2, child: const SizedBox.expand());
          final rail = IgnorePointer(
            ignoring: !widget.enabled,
            child: Stack(
              children: [
                if (widget.auto)
                  Positioned(
                    left: inset,
                    top: inset,
                    width: ModelSize.auto,
                    height: inner,
                    child: Semantics(
                      button: true,
                      selected: autoOn,
                      label: l.chatEffortAuto,
                      excludeSemantics: true,
                      child: GestureDetector(
                        behavior: HitTestBehavior.opaque,
                        onTap: autoOn ? null : () => widget.onPick('auto'),
                        child: AnimatedContainer(
                          duration: reduce ? Duration.zero : const Duration(milliseconds: 180),
                          decoration: BoxDecoration(
                            color: autoOn ? faded(t.color.inverse) : t.color.inverse.withValues(alpha: 0),
                            borderRadius: BorderRadius.circular(inner / 2),
                          ),
                          alignment: Alignment.center,
                          child: Text(
                            l.chatEffortAuto,
                            style: t.control.copyWith(
                              fontWeight: FontWeight.w600,
                              color: faded(autoOn ? t.color.onInverse : t.color.textSecondary),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                Positioned(
                  left: left,
                  top: inset,
                  width: track,
                  height: inner,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTapDown: (_) => _hold(true),
                    onTapUp: (d) {
                      _hold(false);
                      pickAt(d.localPosition.dx);
                    },
                    onTapCancel: () => _hold(false),
                    onHorizontalDragStart: (d) {
                      _hold(true);
                      pickAt(d.localPosition.dx);
                    },
                    onHorizontalDragUpdate: (d) => pickAt(d.localPosition.dx),
                    onHorizontalDragEnd: (_) => _hold(false),
                    onHorizontalDragCancel: () => _hold(false),
                    child: DecoratedBox(
                      decoration: BoxDecoration(color: t.chip, borderRadius: BorderRadius.circular(inner / 2)),
                      child: Stack(
                        clipBehavior: Clip.none,
                        children: [
                          AnimatedPositioned(
                            duration: motion,
                            curve: curve,
                            left: 0,
                            top: 0,
                            bottom: 0,
                            width: fillTo,
                            // Its round end holds the knob; under the risen lens it draws back
                            // to the stop's center and goes square, an edge the lens shows
                            // straight: bent, the round end looked like a mushroom's cap.
                            child: AnimatedBuilder(
                              animation: _lift,
                              builder: (context, _) => Padding(
                                padding: EdgeInsets.only(right: _risen * inner / 2),
                                child: DecoratedBox(
                                  decoration: BoxDecoration(
                                    color: sel < 0 ? fill.withValues(alpha: 0) : faded(fill),
                                    borderRadius: BorderRadius.horizontal(
                                      left: const Radius.circular(inner / 2),
                                      right: Radius.circular(inner / 2 * (1 - _risen)),
                                    ),
                                  ),
                                ),
                              ),
                            ),
                          ),
                          for (var i = 0; i < n; i++)
                            Positioned(
                              left: center(i) - ModelSize.dot / 2,
                              top: (inner - ModelSize.dot) / 2,
                              width: ModelSize.dot,
                              height: ModelSize.dot,
                              child: AnimatedContainer(
                                duration: motion,
                                decoration: BoxDecoration(
                                  shape: BoxShape.circle,
                                  color: i == sel
                                      ? dotOff.withValues(alpha: 0)
                                      : i < sel
                                      ? dotOn
                                      : dotOff,
                                ),
                              ),
                            ),
                          for (var i = 0; i < n; i++)
                            Positioned(
                              left: center(i) - inner / 2,
                              top: 0,
                              width: inner,
                              height: inner,
                              child: Semantics(
                                button: true,
                                selected: i == sel,
                                label: levelWord(l, levels[i]),
                                onTap: () => widget.onPick(levels[i]),
                                child: const SizedBox.expand(),
                              ),
                            ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            ),
          );
          // The knob over the rest: a lens in the content's Opacity would
          // have nothing to bend, so it fades by itself.
          return Stack(
            clipBehavior: Clip.none,
            children: [
              Positioned.fromRect(rect: widget.glass ?? Offset.zero & Size(box.maxWidth, ModelSize.bar), child: glass),
              Positioned.fill(
                child: Opacity(opacity: shown, child: rail),
              ),
              if (sel >= 0)
                AnimatedPositioned(
                  key: const ValueKey('knob'),
                  duration: motion,
                  curve: curve,
                  left: left + center(sel) - inner / 2,
                  top: inset,
                  width: inner,
                  height: inner,
                  child: IgnorePointer(
                    child: solid
                        ? _solidKnob(t, flame: topLevel(levels[sel]), dim: dim, shown: shown, shadow: shadow)
                        : AnimatedBuilder(
                            animation: _lift,
                            builder: (context, _) =>
                                _glassKnob(t, flame: topLevel(levels[sel]), dim: dim, shown: shown, shadow: shadow),
                          ),
                  ),
                ),
            ],
          );
        },
      ),
    );
  }
}

/// Over the bar (ADR-0113): the level big, the model and what goes with it
/// under it with an arrow, both opening the sheet; and a line of what happens
/// next.
class SliderTitle extends StatelessWidget {
  const SliderTitle({super.key, required this.big, required this.small, required this.hint, required this.onTap});

  /// The level in words; the model's name where there is no level to say.
  final String big;

  /// "Opus 5.5 · Ultracode · 快速"; under the model's name, what is left.
  final String small;
  final String hint;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Semantics(
          button: true,
          label: l.modelOpenSheet,
          child: GestureDetector(
            behavior: HitTestBehavior.opaque,
            onTap: onTap,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 8),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    big,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: t.title.copyWith(fontSize: 21, height: 1.2),
                  ),
                  const SizedBox(height: 2),
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Flexible(
                        child: Text(
                          small,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: t.body.copyWith(fontSize: 15, height: 1.3, color: t.color.textSecondary),
                        ),
                      ),
                      const SizedBox(width: 4),
                      PhIconView(PhIcon.chevronRight, size: 16, color: t.color.textSecondary),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ),
        const SizedBox(height: 6),
        SizedBox(
          height: 18,
          child: Text(
            hint,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: t.caption.copyWith(height: 18 / 12.5, color: t.color.textMuted),
          ),
        ),
      ],
    );
  }
}

/// The sheet (§5.4): strong glass from the bottom, the model row, Claude's
/// Ultracode and fast mode switches or Codex's speeds (ADR-0103), a note, and
/// "done".
class ModelSheet extends StatelessWidget {
  const ModelSheet({
    super.key,
    required this.claude,
    required this.note,
    required this.modelName,
    required this.ultracode,
    required this.listOpen,
    required this.onList,
    required this.onUltracode,
    required this.onDone,
    this.fast = false,
    this.onFast,
    this.speeds = const [],
    this.speed,
    this.onSpeed = _noSpeed,
    this.busy,
    this.roles = const [],
  });

  static void _noSpeed(String _) {}

  final bool claude;
  final String modelName, note;

  /// agy's Orchestrator: its planner and executor, under the model's group.
  final List<SheetRole> roles;
  final bool ultracode;
  final bool listOpen;
  final VoidCallback onList;
  final ValueChanged<bool> onUltracode;
  final VoidCallback onDone;

  /// Claude's fast mode switch.
  final bool fast;
  final ValueChanged<bool>? onFast;

  /// Codex's speeds for the model picked, [codexSpeeds]; none hides the row.
  /// [speed] is the one picked, null while unknown.
  final List<String> speeds;
  final String? speed;
  final ValueChanged<String> onSpeed;

  /// Why nothing can change now; null when it can.
  final String? busy;

  /// The model row's top in the sheet: the list stands over it.
  static double rowTop({required bool busy}) => 10 + 5 + 12 + (busy ? 20 + 12 : 0);

  /// A role's row top, under the model's group: its list stands over it too.
  static double roleTop({required bool busy, required List<SheetRole> roles, required int index}) {
    var top = rowTop(busy: busy) + ModelSize.modelRow + 12;
    for (final r in roles.take(index)) {
      top += ModelSize.modelRow + (r.levels.length > 1 ? ModelSize.levelRow : 0) + 12;
    }
    return top;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final can = busy == null;
    final ink = can ? t.color.text : t.color.textMuted;
    final second = can ? t.color.textSecondary : t.color.textMuted;
    return Semantics(
      container: true,
      label: claude ? l.modelSheetClaude : l.modelSheetModel,
      explicitChildNodes: true,
      child: Glass(
        radius: ModelSize.sheetRadius,
        strong: true,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(18, 10, 18, 18),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Center(
                child: Container(
                  width: 36,
                  height: 5,
                  decoration: BoxDecoration(color: t.color.border, borderRadius: BorderRadius.circular(3)),
                ),
              ),
              if (!can) ...[
                const SizedBox(height: 12),
                SizedBox(
                  height: 20,
                  child: Text(
                    busy!,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: t.callout.copyWith(fontSize: 13, height: 20 / 13, color: t.color.textSecondary),
                  ),
                ),
              ],
              const SizedBox(height: 12),
              DecoratedBox(
                decoration: BoxDecoration(
                  color: t.chip,
                  borderRadius: BorderRadius.circular(ModelSize.groupRadius),
                  border: Border.all(color: t.color.hairline),
                ),
                child: Column(
                  children: [
                    Semantics(
                      button: true,
                      expanded: listOpen,
                      enabled: can,
                      label: '${l.modelSheetModel} $modelName',
                      excludeSemantics: true,
                      child: GestureDetector(
                        behavior: HitTestBehavior.opaque,
                        onTap: can ? onList : null,
                        child: SizedBox(
                          height: ModelSize.modelRow,
                          child: Padding(
                            padding: const EdgeInsets.only(left: 16, right: 14),
                            child: Row(
                              children: [
                                Text(l.modelSheetModel, style: t.body.copyWith(fontSize: 16, color: ink)),
                                const SizedBox(width: 12),
                                Expanded(
                                  child: Text(
                                    modelName,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    textAlign: TextAlign.right,
                                    style: t.body.copyWith(color: second),
                                  ),
                                ),
                                const SizedBox(width: 8),
                                PhIconView(listOpen ? PhIcon.chevronUp : PhIcon.chevronDown, size: 16, color: second),
                              ],
                            ),
                          ),
                        ),
                      ),
                    ),
                    if (claude) ...[
                      const _GroupLine(),
                      _SwitchRow(
                        title: 'Ultracode',
                        note: l.modelUltracodeNote,
                        height: ModelSize.ultracodeRow,
                        value: ultracode,
                        onChanged: can ? onUltracode : null,
                      ),
                      const _GroupLine(),
                      _SwitchRow(
                        title: l.modelFast,
                        note: l.modelFastNote,
                        height: ModelSize.fastRow,
                        value: fast,
                        onChanged: can ? onFast : null,
                      ),
                    ],
                    if (speeds.isNotEmpty) ...[
                      const _GroupLine(),
                      SizedBox(
                        height: ModelSize.speedRow,
                        child: Padding(
                          padding: const EdgeInsets.only(left: 16, right: 10),
                          child: Row(
                            children: [
                              ExcludeSemantics(
                                child: Text(l.modelSpeed, style: t.body.copyWith(fontSize: 16, color: ink)),
                              ),
                              const SizedBox(width: 14),
                              for (final (i, s) in speeds.indexed) ...[
                                if (i > 0) const SizedBox(width: 6),
                                Expanded(
                                  child: _LevelPill(
                                    words: speedWord(l, s) ?? s,
                                    label: '${l.modelSpeed} · ${speedWord(l, s) ?? s}',
                                    picked: s == speed,
                                    onTap: can ? () => onSpeed(s) : null,
                                  ),
                                ),
                              ],
                            ],
                          ),
                        ),
                      ),
                    ],
                  ],
                ),
              ),
              for (final r in roles) ...[const SizedBox(height: 12), _RoleGroup(role: r, can: can)],
              const SizedBox(height: 12),
              Text(
                note,
                style: t.caption.copyWith(height: 18 / 12.5, color: t.color.textMuted),
              ),
              const SizedBox(height: 16),
              Semantics(
                button: true,
                label: l.modelDone,
                excludeSemantics: true,
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onTap: onDone,
                  child: Container(
                    height: ModelSize.done,
                    decoration: BoxDecoration(
                      color: t.color.inverse,
                      borderRadius: BorderRadius.circular(ModelSize.done / 2),
                    ),
                    alignment: Alignment.center,
                    child: Text(
                      l.modelDone,
                      style: t.body.copyWith(fontSize: 16, fontWeight: FontWeight.w600, color: t.color.onInverse),
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// The hairline between a group's rows.
class _GroupLine extends StatelessWidget {
  const _GroupLine();

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: 16),
    child: Container(height: 1, color: Tokens.of(context).color.hairline),
  );
}

/// A row of the model's group with a switch: its title and note, the whole
/// row a target; dim while [onChanged] is null.
class _SwitchRow extends StatelessWidget {
  const _SwitchRow({
    required this.title,
    required this.note,
    required this.height,
    required this.value,
    required this.onChanged,
  });
  final String title, note;
  final double height;
  final bool value;
  final ValueChanged<bool>? onChanged;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final change = onChanged;
    return MergeSemantics(
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: change == null ? null : () => change(!value),
        // At least [height]; a note of two lines makes it taller.
        child: ConstrainedBox(
          constraints: BoxConstraints(minHeight: height),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 10, 14, 10),
            child: Row(
              children: [
                Expanded(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        title,
                        style: t.body.copyWith(fontSize: 16, color: change == null ? t.color.textMuted : t.color.text),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        note,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: t.caption.copyWith(height: 1.35, color: t.color.textMuted),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                PhSwitch(value: value, onChanged: change, semanticLabel: title),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// One of agy's Orchestrator roles in the sheet (§5.4): its model, whose row
/// opens the list over it, and its levels.
@immutable
class SheetRole {
  const SheetRole({
    required this.label,
    required this.name,
    required this.levels,
    required this.level,
    required this.open,
    required this.onList,
    required this.onLevel,
  });
  final String label, name;
  final List<String> levels;
  final String? level;
  final bool open;
  final VoidCallback onList;
  final ValueChanged<String> onLevel;
}

/// A role's group: as the model's, a row with the model's name and its level,
/// and under it the levels as a bar (ADR-0113).
class _RoleGroup extends StatelessWidget {
  const _RoleGroup({required this.role, required this.can});
  final SheetRole role;
  final bool can;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final ink = can ? t.color.text : t.color.textMuted;
    final second = can ? t.color.textSecondary : t.color.textMuted;
    final level = role.level != null && role.levels.contains(role.level) ? levelWord(l, role.level!) : null;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: t.chip,
        borderRadius: BorderRadius.circular(ModelSize.groupRadius),
        border: Border.all(color: t.color.hairline),
      ),
      child: Column(
        children: [
          Semantics(
            button: true,
            expanded: role.open,
            enabled: can,
            label: '${role.label} ${role.name}',
            excludeSemantics: true,
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: can ? role.onList : null,
              child: SizedBox(
                height: ModelSize.modelRow,
                child: Padding(
                  padding: const EdgeInsets.only(left: 16, right: 14),
                  child: Row(
                    children: [
                      Text(role.label, style: t.body.copyWith(fontSize: 16, color: ink)),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Text(
                          role.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          textAlign: TextAlign.right,
                          style: t.body.copyWith(color: second),
                        ),
                      ),
                      if (level != null) Text(' · $level', style: t.body.copyWith(color: second)),
                      const SizedBox(width: 8),
                      PhIconView(role.open ? PhIcon.chevronUp : PhIcon.chevronDown, size: 16, color: second),
                    ],
                  ),
                ),
              ),
            ),
          ),
          if (role.levels.length > 1)
            SizedBox(
              height: ModelSize.levelRow,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(10, 0, 10, ModelSize.levelRow - ModelSize.levelBar),
                child: LevelBar(
                  levels: role.levels,
                  picked: role.level,
                  label: role.label,
                  onPick: can ? role.onLevel : null,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// A role's levels (ADR-0113): solid, as the desktop's slider, the group
/// having glass enough: a Hairline track, Inverse filled to an OnInverse
/// knob; the top level's knob has the flame. A tap or a drag picks the
/// nearest level.
class LevelBar extends StatelessWidget {
  const LevelBar({super.key, required this.levels, required this.picked, required this.label, this.onPick});

  /// Low to high.
  final List<String> levels;
  final String? picked;

  /// The role's name, which each level's label starts with: "规划 · 高".
  final String label;

  /// Null while nothing can change.
  final ValueChanged<String>? onPick;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final reduce = MediaQuery.disableAnimationsOf(context);
    final motion = reduce ? Duration.zero : ModelSize.knobMotion;
    const curve = Cubic(.2, .8, .2, 1);
    final can = onPick != null;
    final shadow = GlassStyle.of(context).lensShadow;
    return LayoutBuilder(
      builder: (context, box) {
        final h = box.maxHeight, w = box.maxWidth;
        const inset = ModelSize.barInset;
        final knob = h - inset * 2;
        final n = levels.length;
        // The end stops' knobs fit the track's round ends.
        final first = h / 2;
        final step = n > 1 ? (w - first * 2) / (n - 1) : 0.0;
        double center(int i) => first + i * step;
        final sel = levels.indexOf(picked ?? '');
        void pickAt(double dx) {
          if (n == 0 || !can) return;
          final level = levels[n <= 1 ? 0 : ((dx - first) / step).round().clamp(0, n - 1)];
          if (level != picked) onPick!(level);
        }

        final fill = can ? t.color.inverse : t.color.textMuted;
        final dotOn = t.color.onInverse.withValues(alpha: .5);
        final dotOff = t.color.textMuted;
        return GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTapUp: can ? (d) => pickAt(d.localPosition.dx) : null,
          onHorizontalDragStart: can ? (d) => pickAt(d.localPosition.dx) : null,
          onHorizontalDragUpdate: can ? (d) => pickAt(d.localPosition.dx) : null,
          child: DecoratedBox(
            decoration: BoxDecoration(color: t.color.hairline, borderRadius: BorderRadius.circular(h / 2)),
            child: Stack(
              clipBehavior: Clip.none,
              children: [
                AnimatedPositioned(
                  duration: motion,
                  curve: curve,
                  left: 0,
                  top: 0,
                  bottom: 0,
                  width: sel < 0 ? 0 : center(sel) + h / 2,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: sel < 0 ? fill.withValues(alpha: 0) : fill,
                      borderRadius: BorderRadius.circular(h / 2),
                    ),
                  ),
                ),
                for (var i = 0; i < n; i++)
                  Positioned(
                    left: center(i) - ModelSize.dot / 2,
                    top: (h - ModelSize.dot) / 2,
                    width: ModelSize.dot,
                    height: ModelSize.dot,
                    child: AnimatedContainer(
                      duration: motion,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        color: i == sel
                            ? dotOff.withValues(alpha: 0)
                            : i < sel
                            ? dotOn
                            : dotOff,
                      ),
                    ),
                  ),
                for (var i = 0; i < n; i++)
                  Positioned(
                    left: center(i) - h / 2,
                    top: 0,
                    width: h,
                    height: h,
                    child: Semantics(
                      button: true,
                      selected: i == sel,
                      enabled: can,
                      label: '$label · ${levelWord(l, levels[i])}',
                      onTap: can ? () => onPick!(levels[i]) : null,
                      child: const SizedBox.expand(),
                    ),
                  ),
                if (sel >= 0)
                  AnimatedPositioned(
                    duration: motion,
                    curve: curve,
                    left: center(sel) - knob / 2,
                    top: inset,
                    width: knob,
                    height: knob,
                    child: IgnorePointer(
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          shape: BoxShape.circle,
                          color: t.color.onInverse,
                          boxShadow: [shadow],
                        ),
                        child: topLevel(levels[sel])
                            ? Center(
                                child: PhIconView(PhIcon.flame, size: ModelSize.flame - 2, color: fill),
                              )
                            : null,
                      ),
                    ),
                  ),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// A speed's pill in Codex's row (ADR-0103): the picked one inverse, never
/// kiln red.
class _LevelPill extends StatelessWidget {
  const _LevelPill({required this.words, required this.label, required this.picked, this.onTap});
  final String words, label;
  final bool picked;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final can = onTap != null;
    final ink = picked ? t.color.onInverse : (can ? t.color.textSecondary : t.color.textMuted);
    return Semantics(
      button: true,
      selected: picked,
      enabled: can,
      label: label,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          height: ModelSize.levelPill,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: picked ? (can ? t.color.inverse : t.color.textMuted) : null,
            borderRadius: BorderRadius.circular(ModelSize.levelPill / 2),
          ),
          child: Text(
            words,
            maxLines: 1,
            overflow: TextOverflow.fade,
            softWrap: false,
            style: t.callout.copyWith(fontSize: 14, fontWeight: picked ? FontWeight.w600 : FontWeight.w400, color: ink),
          ),
        ),
      ),
    );
  }
}

/// The models, over the sheet's model row (§5.4): strong glass, the picked
/// one ticked and bold; it scrolls when there are many. A live catalog of
/// several providers shows them as groups, and a long one has a search field
/// over it (ADR-0081).
class ModelList extends StatelessWidget {
  const ModelList({
    super.key,
    required this.catalog,
    required this.claude,
    required this.picked,
    required this.onPick,
    this.search,
    this.searchFocus,
    this.open = 1,
  });
  final ModelCatalog catalog;
  final bool claude;
  final String? picked;
  final ValueChanged<ModelOption> onPick;

  /// The search field's words and its focus, the page's: it lifts the list
  /// over the field's keyboard. Without them there is no field.
  final TextEditingController? search;
  final FocusNode? searchFocus;

  /// How far it has opened, 0 to 1: its glass grows out of the model row's
  /// end, under its bottom right corner, and the rows come in over the
  /// second half (as the "+" menu, §5.4).
  final double open;

  /// The square it grows from, at its bottom right.
  static const _seed = 44.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = open.clamp(0.0, 1.0);
    if (v == 0) return const SizedBox.shrink();
    final grow = ChatSize.inputCurve.transform(v);
    final search = this.search, searchFocus = this.searchFocus;
    final searchable = search != null && searchFocus != null && catalog.models.length > ModelSize.searchMore;
    Widget rowsFor(String query) {
      final (:groups, :many) = modelGroups(catalog.models, live: catalog.binding != null, query: query);
      return SingleChildScrollView(
        padding: EdgeInsets.fromLTRB(6, searchable ? 0 : 6, 6, 6),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (groups.isEmpty)
              Padding(
                padding: const EdgeInsets.fromLTRB(14, 12, 12, 12),
                child: Text(l.modelNoMatch, style: t.body.copyWith(color: t.color.textSecondary)),
              ),
            for (final (i, g) in groups.indexed) ...[
              if (many)
                Padding(
                  padding: EdgeInsets.fromLTRB(14, i == 0 ? 6 : 14, 12, 2),
                  child: Text(
                    g.provider,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: t.caption.copyWith(height: 1.35, color: t.color.textMuted),
                  ),
                ),
              for (final m in g.models) _row(t, l, m),
            ],
          ],
        ),
      );
    }

    final rows = !searchable
        ? rowsFor('')
        : Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(8, 8, 8, 4),
                child: _ModelSearch(controller: search, focusNode: searchFocus),
              ),
              Flexible(
                child: ValueListenableBuilder(
                  valueListenable: search,
                  builder: (context, value, _) => rowsFor(value.text),
                ),
              ),
            ],
          );
    final radius = lerpDouble(_seed / 2, ModelSize.listRadius, grow)!;
    return Semantics(
      container: true,
      label: l.modelSheetModel,
      explicitChildNodes: true,
      child: Stack(
        children: [
          Positioned.fill(
            child: LayoutBuilder(
              builder: (context, box) => Stack(
                clipBehavior: Clip.none,
                children: [
                  Positioned.fromRect(
                    rect: _grown(box.biggest, grow),
                    child: Glass(radius: radius, strong: true, child: const SizedBox.expand()),
                  ),
                ],
              ),
            ),
          ),
          ClipRRect(
            clipper: _Grown(grow, radius),
            child: Opacity(opacity: const Interval(.45, 1).transform(v), child: rows),
          ),
        ],
      ),
    );
  }

  Widget _row(Tokens t, L10n l, ModelOption m) => Semantics(
    button: true,
    selected: m.id == picked,
    child: GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: () => onPick(m),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: ModelSize.listRow),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(14, 8, 12, 8),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      optionName(l, m, claude: claude),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: t.body.copyWith(
                        fontSize: 16,
                        height: 1.35,
                        fontWeight: m.id == picked ? FontWeight.w600 : FontWeight.w400,
                      ),
                    ),
                    if (claude && m.id == 'default')
                      Text(l.modelDefaultNote, style: t.caption.copyWith(height: 1.35, color: t.color.textMuted)),
                  ],
                ),
              ),
              const SizedBox(width: 10),
              SizedBox.square(
                dimension: 18,
                child: m.id == picked ? PhIconView(PhIcon.check, size: 18, color: t.color.text) : null,
              ),
            ],
          ),
        ),
      ),
    ),
  );

  static Rect _grown(Size size, double grow) =>
      Rect.lerp(Rect.fromLTWH(size.width - _seed, size.height - _seed, _seed, _seed), Offset.zero & size, grow)!;
}

/// The search over a long list (ADR-0081): a `Chip` capsule in the list's
/// glass, a magnifier, the words, and a clear button while there are any.
class _ModelSearch extends StatelessWidget {
  const _ModelSearch({required this.controller, required this.focusNode});
  final TextEditingController controller;
  final FocusNode focusNode;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final style = t.body.copyWith(color: t.color.text);
    return Container(
      height: ModelSize.searchField,
      decoration: BoxDecoration(
        color: t.chip,
        borderRadius: BorderRadius.circular(ModelSize.searchField / 2),
        border: Border.all(color: t.color.hairline),
      ),
      child: Row(
        children: [
          const SizedBox(width: 12),
          PhIconView(PhIcon.search, size: 16, color: t.color.textSecondary),
          const SizedBox(width: 8),
          Expanded(
            child: TextField(
              controller: controller,
              focusNode: focusNode,
              maxLines: 1,
              textInputAction: TextInputAction.search,
              style: style,
              cursorColor: t.color.text,
              decoration: InputDecoration.collapsed(
                hintText: l.modelSearch,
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
                    width: 36,
                    onTap: () {
                      controller.clear();
                      focusNode.requestFocus();
                    },
                    child: PhIconView(PhIcon.circleX, size: 16, color: t.color.textMuted),
                  ),
          ),
        ],
      ),
    );
  }
}

/// The rows' clip while the list grows: its glass's shape.
class _Grown extends CustomClipper<RRect> {
  const _Grown(this.grow, this.radius);
  final double grow, radius;

  @override
  RRect getClip(Size size) => RRect.fromRectAndRadius(ModelList._grown(size, grow), Radius.circular(radius));

  @override
  bool shouldReclip(_Grown old) => old.grow != grow || old.radius != radius;
}

/// What a switch is doing (§5.4).
enum SwitchPhase {
  idle,
  switching,

  /// Nothing came of it in time.
  lost,

  /// chat.model sent nothing ([ModelSwitch.reason]).
  failed,
}

/// Runs a switch (§5.4, ADR-0056): each command through chat.model, then
/// waits until the record shows it took (Claude: a user row of the command;
/// Codex: the model and level it asked for) before the next. Gives up after
/// [wait], which does not run out while [dialogOpen] says a box asks the
/// user (as the desktop, ADR-0024).
class ModelSwitch extends ChangeNotifier {
  ModelSwitch(
    this.handle, {
    required this.dialogOpen,
    this.wait = const Duration(seconds: 10),
    this.shown = const Duration(seconds: 8),
  });

  final ChatHandle handle;
  final bool Function() dialogOpen;

  /// How long a command may take; how long the outcome of one that did not
  /// go shows.
  final Duration wait, shown;

  SwitchPhase _phase = SwitchPhase.idle;
  NotSent? _reason;
  ModelChange? _change;
  Timer? _wait, _shown;
  VoidCallback? _stop;
  int _run = 0;
  bool _disposed = false;

  SwitchPhase get phase => _phase;
  bool get busy => _phase == SwitchPhase.switching;

  /// Why the last switch sent nothing.
  NotSent? get reason => _reason;

  /// The command under way.
  ModelChange? get change => _change;

  Future<void> run(List<ModelChange> changes) async {
    if (busy || changes.isEmpty || _disposed) return;
    final run = ++_run;
    _shown?.cancel();
    _reason = null;
    _set(SwitchPhase.switching);
    for (final c in changes) {
      _change = c;
      _set(SwitchPhase.switching);
      final from = handle.state.rows.lastOrNull;
      final r = await handle.switchModel(c);
      if (_disposed || run != _run) return;
      if (!r.sent.sent) return _end(SwitchPhase.failed, r.sent.reason);
      if (c.binding != null) continue; // Live switches already checked the agent's reply.
      final took = await _took(c, r.command, from == null ? null : (from.offset, from.index));
      if (_disposed || run != _run) return;
      if (!took) return _end(SwitchPhase.lost);
    }
    _change = null;
    _set(SwitchPhase.idle);
  }

  void _end(SwitchPhase phase, [NotSent? reason]) {
    _change = null;
    _reason = reason;
    _set(phase);
    _shown = Timer(shown, () {
      if (!_disposed && _phase == phase) _set(SwitchPhase.idle);
    });
  }

  void _set(SwitchPhase p) {
    _phase = p;
    if (!_disposed) notifyListeners();
  }

  /// Whether the record shows [c] took: for Claude a row after [from].
  Future<bool> _took(ModelChange c, String? command, (int, int)? from) {
    final codex = c.model != null && c.effort != null;
    bool done() {
      final s = handle.state;
      if (codex) {
        return s.model?['id'] == c.model &&
            s.model?['effort'] == c.effort &&
            (c.speed == null || s.model?['speed'] == c.speed);
      }
      if (command == null) return false;
      for (final r in s.rows.reversed) {
        if (from != null && (r.offset < from.$1 || r.offset == from.$1 && r.index <= from.$2)) break;
        if (r.kind == 'user' && r.text == command) return true;
      }
      return false;
    }

    if (done()) return Future.value(true);
    final result = Completer<bool>();
    void check() {
      if (!result.isCompleted && done()) result.complete(true);
    }

    void arm() {
      _wait = Timer(wait, () {
        if (result.isCompleted) return;
        if (dialogOpen()) return arm();
        result.complete(false);
      });
    }

    handle.addListener(check);
    arm();
    _stop = () {
      if (!result.isCompleted) result.complete(false);
    };
    return result.future.whenComplete(() {
      handle.removeListener(check);
      _wait?.cancel();
      _stop = null;
    });
  }

  @override
  void dispose() {
    _disposed = true;
    _stop?.call();
    _wait?.cancel();
    _shown?.cancel();
    super.dispose();
  }
}
