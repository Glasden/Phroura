import 'dart:async';
import 'dart:math' as math;
import 'dart:ui' show lerpDouble;

import 'package:flutter/foundation.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart'
    show ChatRow, ChatSearchHit, ChatState, SearchScope, TextSafe, chatOrchestratorModel;

import '../../glass/controls.dart';
import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/chat.dart';
import '../../state/models.dart';
import '../../state/prompt.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/settings.dart';
import '../../state/shell.dart';
import '../../state/spawns.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/glass_menu.dart';
import '../../ui/icons.dart';
import '../../ui/toast.dart';
import '../../ui/widgets.dart';
import '../projects/new_session.dart';
import '../prompt/prompt_panel.dart';
import '../spawn/spawn_panel.dart';
import 'agent_page.dart';
import 'attach.dart';
import 'close_session.dart';
import 'composer.dart';
import 'conversation.dart';
import 'follow_list.dart';
import 'format.dart';
import 'marks.dart';
import 'model_picker.dart';
import 'queue_tray.dart';
import 'scope.dart';
import 'search.dart';
import 'shell_complete.dart';
import 'shell_panel.dart';
import 'shell_text.dart';
import 'steps.dart';
import 'turns.dart';

/// A row of a record's "…" menu, after "搜索对话" (DESIGN-mobile §5.8).
class RecordAction {
  const RecordAction({required this.icon, required this.label, required this.onTap});
  final PhIcon icon;
  final String label;
  final VoidCallback onTap;
}

/// The conversation and its steps, the two sides of one switch
/// (DESIGN-mobile §5, canvas D2, D3, F row), over a session's chat or a
/// subagent's record.
class ChatView extends StatefulWidget {
  const ChatView({
    super.key,
    required this.handle,
    required this.subtitle,
    this.session,
    this.agent,
    this.live = false,
    this.record = false,
    this.preselect,
    this.spawnPreselect,
    this.others = const [],
    this.onOpenSession,
    this.onOpenOther,
    this.sessionNames = const {},
    this.search,
    this.recordActions,
  });

  final ChatHandle handle;

  /// Opened from the home search (DESIGN-mobile §2.3): its words, and the
  /// hit to go to, searching this conversation from the start (§5.7).
  final ({String text, ChatSearchHit hit})? search;

  /// A conversation no session has open (§5.8): its "…" menu, after
  /// "搜索对话". Null: no menu on a record.
  final List<RecordAction>? recordActions;

  /// Under the switch: the title and the project.
  final String subtitle;

  /// The session, for a session's chat; null for a record. Who it is and
  /// what state it is in. What it does now is not read from here: the turn
  /// under way says it from its own rows (§5.2).
  final SessionView? session;
  final AgentKind? agent;

  /// Whether the agent can still move: spinners turn, timers run.
  final bool live;

  /// A subagent's record: read-only, nothing to send or answer.
  final bool record;
  final int? preselect;

  /// The choice tapped on a Messages spawn card (§17.1): true for allow.
  final bool? spawnPreselect;

  /// Other sessions that wait for the user.
  final List<SessionView> others;
  final ValueChanged<String>? onOpenSession;

  /// Opens another session by its id: the capsule of others waiting, whose
  /// server may be another (DESIGN-mobile §16.2).
  final ValueChanged<String>? onOpenOther;

  /// The tmux names of the sessions there are.
  final Set<String> sessionNames;

  @override
  State<ChatView> createState() => _ChatViewState();
}

/// What stands in for the input (§5.4): the effort bar, or the sheet.
enum _Picker { none, slider, sheet }

class _ChatViewState extends State<ChatView> with TickerProviderStateMixin, WidgetsBindingObserver {
  late Transcript _tr;
  Transcript? _was;
  SessionState? _seenSessionState;
  Object? _interruptConvKey;
  int _interruptResets = 0;
  bool _hadLiveRows = false;
  String? _pendingAfterTurnId;
  final _interruptedTurns = <String>{};
  final _folds = Folds();
  final _chat = FollowController(), _steps = FollowController();
  final _drive = ValueNotifier(0);
  final _input = TextEditingController();
  late final _focus = FocusNode(onKeyEvent: _inputKey);

  /// How open the input is (§5.4): 0 short, 1 open. It opens with the
  /// keyboard and while something is in it, and folds when neither. While the
  /// keyboard moves under an input with nothing in it, the input is as open as
  /// the keyboard is up, frame by frame (_keyboardMoved); otherwise it moves
  /// on its own (_moveOpen).
  late final _open = AnimationController(vsync: this, duration: ChatSize.inputMotion);
  double? _openTo;

  /// The keyboard is wanted for the input: it gained focus, or was tapped.
  /// The back gesture takes the keyboard down and leaves the focus, so the
  /// keyboard reaching 0 ends it too.
  bool _keyboardWanted = false;

  /// The keyboard's height now, and when it last came to rest up, on any
  /// page: what the input's opening is measured against while it moves.
  double _keyboard = 0;
  static double _keyboardUp = 0;

  /// The keyboard has not moved for a while (_keyboardAtRest); it should have
  /// started to move by now (_keyboardLate).
  Timer? _keyboardRest, _keyboardLate;
  static const _keyboardStill = Duration(milliseconds: 120);
  static const _keyboardWait = Duration(milliseconds: 250);

  /// How far the input has gone for the picker: what is on it fades while
  /// the bar or the sheet comes, and the bar's glass comes out of its own.
  late final _hiding = _Derived(
    () => math.max(_sliderIn.value, _sheetIn.value),
    Listenable.merge([_sliderShown, _sheetShown]),
  );
  late final _barOut = _Derived(() => _sliderShown.value, _sliderShown);

  /// The short input's distance from the sides, for a placeholder and a width.
  (String, double, TextScaler)? _foldedFor;
  double _foldedSide = ChatSize.inputFolded;

  /// The model picker (§5.4, ADR-0056): what shows, what the agent offers,
  /// where the choice started and what it is now.
  _Picker _picker = _Picker.none;
  late final _sliderShown = AnimationController(vsync: this, duration: ChatSize.inputMotion);
  late final _sheetShown = AnimationController(vsync: this, duration: ModelSize.sheetMotion);
  // Quick at the start both ways, as the input's own motion (_moveOpen): back,
  // the curve runs mirrored, or a tap would show only at the end of it.
  late final _sliderIn = CurvedAnimation(
    parent: _sliderShown,
    curve: ChatSize.inputCurve,
    reverseCurve: ChatSize.inputCurve.flipped,
  );
  late final _sheetIn = CurvedAnimation(
    parent: _sheetShown,
    curve: ChatSize.inputCurve,
    reverseCurve: ChatSize.inputCurve.flipped,
  );
  ModelCatalog _catalog = ModelCatalog.empty;
  ModelPick _pickedFrom = const ModelPick(), _picked = const ModelPick();
  bool _listOpen = false;

  /// agy's Orchestrator: the role whose list is open (0 planner, 1 executor),
  /// and the last one opened, which the closing list still shows.
  int? _roleList;
  int _roleListLast = 0;

  /// The search over a long model list (ADR-0081): emptied as the list
  /// opens, its keyboard taken down as the list goes.
  final _modelSearch = TextEditingController();
  final _modelSearchFocus = FocusNode();

  /// The keyboard up is the model search's: the input stays under the sheet
  /// rather than ride on it, till the keyboard is down or the input takes it.
  bool _searchKeyboard = false;
  bool _loadingModels = false;

  /// The keyboard was up when the sheet took it down: it comes back after.
  bool _sheetFromKeyboard = false;
  double _sheet = 0;
  late ModelSwitch _switch;
  final _images = <ImageRef, Future<Uint8List?>>{};

  /// Thumbnails waiting for their turn to ask (see [_image]).
  final _spaced = <(ImageRef, Completer<Uint8List?>)>[];
  Timer? _spacing;
  int _side = 0;

  /// The side painted: [_side] once its list is where it should be. A side
  /// built just now, or about to move to a turn, lays itself out under the
  /// one that showed first, so no frame shows it blank or somewhere else.
  int _painted = 0;

  /// The lists were on the page in the last frame. When they come (the first
  /// rows arrived, or came back after there were none) they are made anew,
  /// and neither is where it should be: nothing is painted until the one
  /// that shows is, or its first frame would show the newest turn from its
  /// top and the next jump to its end.
  bool _listsUp = false;

  /// No side was painted in the last frame: [_painted]'s list was not where
  /// it should be yet.
  bool _blank = false;

  /// The turns as the conversation's items, and their steps as the other
  /// side's, made when that side shows.
  List<FollowItem> _chatItems = const [];
  List<FollowItem>? _stepItems;

  /// The recap Codex's screen shows (ADR-0119) as the conversation's last
  /// item when the lists were made: its words, what comes next, and when.
  (String, String, DateTime?)? _screenRecapShown;

  /// The side that shows again this frame after it was hidden.
  int? _shownAgain;

  /// Each side as last built while it showed: hidden, it stays that.
  final _sides = <int, Widget>{};

  /// The search over the conversation while it is open (§5.7): its field,
  /// where each side draws the hit, the hit's row and the words it was found
  /// with, and which jump is the latest.
  ChatSearch? _search;
  final _searchText = TextEditingController();
  final _searchFocus = FocusNode();
  final _anchors = [MarkAnchor(), MarkAnchor()];
  RowAt? _hit;
  String? _hitWords;
  int _jumps = 0;

  /// "Up" was tapped at the last hit found while older ones were asked for:
  /// they are gone to as they come.
  bool _olderWanted = false;

  /// Once a second while the agent moves: the timers' tick.
  Timer? _tick;
  final _ticks = _Ticks();
  double _composer = ChatSize.input;
  double _panel = 0;

  PhoneStore? _store;
  AppSettings? _settings;

  /// The session's prompt, followed while the page is open (§6.1).
  PromptWatch? _watch;
  String? _watching;
  _Panel _panelState = _Panel.none;

  /// The session's spawn card and its panel, like the prompt's (§17.2).
  SpawnSource? _spawns;
  SpawnCard? _spawn;
  _Panel _spawnState = _Panel.none;
  SpawnEnd? _spawnEnd;
  Timer? _spawnEndTimer;

  /// The panel was on screen in the last frame.
  bool _panelShown = false;

  /// The option tapped on a Messages card goes to the first box only.
  bool _preselectSpent = false;
  Timer? _goneTimer;

  /// The "+" menu is open (§5.4); a send is under way.
  bool _menu = false;
  bool _sending = false;

  /// The session menu (§5.1) is open; it is on the screen, open or
  /// shrinking back into the "…", whose glass it is meanwhile.
  bool _sessionMenu = false, _sessionMenuShown = false;

  /// What a pick that came to nothing says, a while (§5.4).
  String? _notice;
  Timer? _noticeTimer;
  static const _noticeShown = Duration(seconds: 4);

  /// The session's quick shell (ADR-0134, DESIGN-mobile §18), and whether
  /// the input is in its command mode.
  QuickShell? _shell;
  bool _cmd = false;

  /// The input's text as the user's typing or pasting left it: a change to
  /// anything else is the program's, which takes the input out of command
  /// mode. [_selfWrite] while a completion the user chose goes in.
  String? _userText;
  bool _selfWrite = false;

  /// The panel is open, at the run with this key; what the shell looked
  /// like at the last rebuild. The runs whose end the user saw are the
  /// shell's to keep ([ShellRun.seen]).
  bool _shellOpen = false;
  int? _shellShown;
  String _shellWas = '';

  /// The completion list: the last answers, the first word they were for,
  /// the list shut on a command taken whole until the user types on, and
  /// the question waiting (100 ms after the last change) and its number.
  ShellCompletion _shellDone = ShellCompletion.none;
  ShellFiles _shellFiles = ShellFiles.none;
  String _shellTyped = '';
  bool _shellShut = false;
  String? _shellShutOn;
  Timer? _shellAsk;
  int _shellAsks = 0;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _chat.addListener(_placed);
    _steps.addListener(_placed);
    widget.handle.addListener(_changed);
    widget.handle.attachments.addListener(_syncOpen);
    widget.handle.attachments.addListener(_heldChanged);
    // First, so that the input is out of command mode before it is opened
    // or folded for what came.
    _input.addListener(_inputChanged);
    _input.addListener(_syncOpen);
    _input.addListener(_heldChanged);
    _held = (_input.text.trim().isNotEmpty, widget.handle.attachments.value.isNotEmpty);
    _focus.addListener(_focusChanged);
    _modelSearchFocus.addListener(_modelSearchFocused);
    for (final c in [_sliderShown, _sheetShown]) {
      c.addStatusListener(_pickerMoved);
    }
    _switch = _newSwitch();
    _searchText.addListener(_searchTyped);
    _seenSessionState = _knownSessionState;
    _read();
    if (!(_agent?.liveModels ?? false)) _loadModels();
    final from = widget.search;
    if (from != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _startSearch(text: from.text, hit: from.hit);
      });
    }
  }

  ModelSwitch _newSwitch() => ModelSwitch(widget.handle, dialogOpen: _dialogOpen)..addListener(_switchChanged);

  /// A box from the agent's own dialogs is open, as the switch's command may
  /// raise one (ADR-0024).
  bool _dialogOpen() => _watch?.value?.kind == WaitKind.dialog;

  void _switchChanged() => setState(() {});

  void _pickerMoved(AnimationStatus s) {
    if (s == AnimationStatus.dismissed && mounted) setState(() {});
  }

  void _focusChanged() {
    _keyboardWanted = _focus.hasFocus;
    if (_focus.hasFocus) _searchKeyboard = false;
    _syncOpen();
    // The completion list is there only while the input has the focus.
    if (_cmd) setState(() {});
  }

  void _modelSearchFocused() {
    if (_modelSearchFocus.hasFocus && !_searchKeyboard) setState(() => _searchKeyboard = true);
  }

  /// Nothing in the input: it may fold. In command mode it never does: its
  /// mark and its placeholder say what it is.
  bool get _foldable => !_cmd && _input.text.isEmpty && widget.handle.attachments.value.isEmpty;

  /// Whether the input should be open now.
  bool get _wantOpen => (_focus.hasFocus && _keyboardWanted) || !_foldable;

  /// Opens or folds the input to what it should be now. When the keyboard is
  /// coming or going under an input with nothing in it, the keyboard moves it
  /// (_keyboardMoved); should the keyboard not move after all (a hardware
  /// keyboard), it moves on its own a moment later.
  void _syncOpen() {
    if (!mounted) return;
    final open = _wantOpen;
    _keyboardLate?.cancel();
    // Up: wait for the keyboard to start, even before its height is known.
    // Down: the keyboard takes it with it.
    final leads = open
        ? (_keyboardUp > 0 ? _keyboard < _keyboardUp : _keyboard == 0)
        : _keyboardUp > 0 && _keyboard > 0;
    if (_foldable && leads) {
      _keyboardLate = Timer(_keyboardWait, _settleOpen);
      return;
    }
    _moveOpen(open);
  }

  /// Moves the input to what it should be, unless it is there or on its way.
  void _settleOpen() {
    if (mounted) _moveOpen(_wantOpen);
  }

  void _moveOpen(bool open) {
    final to = open ? 1.0 : 0.0;
    if (_open.value == to || (_open.isAnimating && _openTo == to)) return;
    _openTo = to;
    _open.animateTo(to, curve: ChatSize.inputCurve);
  }

  @override
  void didChangeMetrics() {
    if (!mounted) return;
    final view = View.of(context);
    _keyboardMoved(view.viewInsets.bottom / view.devicePixelRatio);
  }

  /// A frame of the keyboard's motion, before the page is built with it.
  void _keyboardMoved(double k) {
    final was = _keyboard;
    if (k == was) return;
    _keyboard = k;
    _keyboardLate?.cancel();
    _keyboardRest?.cancel();
    _keyboardRest = Timer(_keyboardStill, _keyboardAtRest);
    if (k == 0) _searchKeyboard = false;
    if (k == 0 && _keyboardWanted) {
      // Down without the focus going: the back gesture (§5.4). The focus
      // goes too, or a short input would show its caret.
      _keyboardWanted = false;
      _focus.unfocus();
    }
    if (!_foldable) return;
    // Its height not known yet (the first time on this run): the input sets
    // off with the keyboard and takes its own time.
    if (_keyboardUp <= 0) {
      if (k > was && _wantOpen) _moveOpen(true);
      return;
    }
    // Only the way the keyboard goes: it opens the input when the input wants
    // it, and folds it on its way down (the back gesture says nothing until
    // the keyboard is gone).
    final v = (k / _keyboardUp).clamp(0.0, 1.0);
    if (k > was ? _wantOpen && v > _open.value : v < _open.value) {
      _openTo = null;
      _open.value = v;
    }
  }

  /// The keyboard stopped: its height when up is known now (it differs
  /// between keyboards), and the input goes the rest of the way.
  void _keyboardAtRest() {
    if (!mounted) return;
    if (_keyboard > 0) _keyboardUp = _keyboard;
    _settleOpen();
  }

  /// What the agent's picker offers, read once on opening and again each
  /// time the picker opens (Codex's catalog may change).
  Future<ModelCatalog> _loadModels() async {
    final handle = widget.handle;
    final catalog = await handle.models();
    if (mounted && handle == widget.handle && !catalog.isEmpty) setState(() => _catalog = catalog);
    return catalog;
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final store = StoreScope.of(context);
    if (identical(store, _store)) return;
    _store = store;
    _settings?.removeListener(_settingsChanged);
    _settings = store.settings..addListener(_settingsChanged);
    _spawns?.removeListener(_onSpawns);
    _spawns = store.spawns..addListener(_onSpawns);
    _unwatch();
    _follow();
    _followShell();
  }

  @override
  void didUpdateWidget(ChatView old) {
    super.didUpdateWidget(old);
    if (old.handle != widget.handle) {
      old.handle.removeListener(_changed);
      old.handle.attachments.removeListener(_syncOpen);
      old.handle.attachments.removeListener(_heldChanged);
      widget.handle.addListener(_changed);
      widget.handle.attachments.addListener(_syncOpen);
      widget.handle.attachments.addListener(_heldChanged);
      _queueBusy = false;
      _was = null;
      _interruptedTurns.clear();
      _interruptConvKey = null;
      _interruptResets = 0;
      _hadLiveRows = false;
      _pendingAfterTurnId = null;
      _seenSessionState = _knownSessionState;
      _sides.clear();
      _images.clear();
      _dropSpaced();
      _switch.dispose();
      _switch = _newSwitch();
      _catalog = ModelCatalog.empty;
      _loadingModels = false;
      _picker = _Picker.none;
      _sliderShown.value = 0;
      _sheetShown.value = 0;
      _endSearch();
      _read();
      if (!(_agent?.liveModels ?? false)) _loadModels();
    }
    if (_promptId != _watching) _follow();
    if (_noteSessionInterrupt()) _read();
    // The session went: so did its menu, and the "…" has its glass back.
    if (widget.session == null) _sessionMenu = _sessionMenuShown = false;
    _followShell();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _keyboardRest?.cancel();
    _keyboardLate?.cancel();
    _dropSpaced();
    widget.handle.removeListener(_changed);
    widget.handle.attachments.removeListener(_syncOpen);
    widget.handle.attachments.removeListener(_heldChanged);
    _input.removeListener(_heldChanged);
    _input.removeListener(_inputChanged);
    _shell?.removeListener(_shellChanged);
    _shellAsk?.cancel();
    _switch.dispose();
    _focus.dispose();
    _modelSearch.dispose();
    _modelSearchFocus.dispose();
    _open.dispose();
    _sliderIn.dispose();
    _sheetIn.dispose();
    _sliderShown.dispose();
    _sheetShown.dispose();
    _settings?.removeListener(_settingsChanged);
    _spawns?.removeListener(_onSpawns);
    _spawnEndTimer?.cancel();
    _unwatch();
    _goneTimer?.cancel();
    _noticeTimer?.cancel();
    _tick?.cancel();
    _ticks.dispose();
    _folds.dispose();
    _chat.dispose();
    _steps.dispose();
    _drive.dispose();
    _input.dispose();
    _search?.dispose();
    _searchText.dispose();
    _searchFocus.dispose();
    super.dispose();
  }

  void _changed() => setState(_read);

  /// Whether the input holds words, and files: while the agent works, the
  /// row above the input says why they can't go (ADR-0098).
  (bool, bool) _held = (false, false);

  void _heldChanged() {
    final now = (_input.text.trim().isNotEmpty, widget.handle.attachments.value.isNotEmpty);
    if (now != _held && mounted) setState(() => _held = now);
  }

  /// The queue's height above the input, and an action on it under way.
  double _tray = 0;
  bool _queueBusy = false;

  void _settingsChanged() => setState(() {});

  /// A record has no prompt; a session's chat follows its own.
  String? get _promptId => widget.record ? null : widget.session?.id;

  void _follow() {
    _unwatch();
    final id = _watching = _promptId;
    _panelState = _Panel.none;
    _spawn = null;
    _spawnState = _Panel.none;
    _readSpawn();
    if (id == null) return;
    final w = _watch = _store!.prompts.watch(id)..addListener(_onPrompt);
    if (w.value != null) _panelState = _Panel.open;
  }

  void _unwatch() {
    _watch?.removeListener(_onPrompt);
    _watch?.close();
    _watch = null;
    _goneTimer?.cancel();
  }

  /// A prompt opens the panel. Once it shows, only the panel takes it away
  /// (onLater, onEnd): it alone knows how the box went.
  void _onPrompt() {
    final v = _watch!.value;
    setState(() {
      switch (_panelState) {
        case _Panel.none || _Panel.gone:
          if (v != null) {
            _goneTimer?.cancel();
            _panelState = _Panel.open;
          }
        case _Panel.later:
          if (v == null) _panelState = _Panel.none;
        case _Panel.open:
          // Not on screen (the transcript cannot be read): nothing to end it.
          if (v == null && !_panelShown) _panelState = _Panel.none;
      }
    });
  }

  void _onLater() => setState(() => _panelState = _Panel.later);

  void _onSpawns() => setState(_readSpawn);

  /// A card opens its panel; one that ended shows why, unless this phone
  /// answered it (§17.2).
  void _readSpawn() {
    final id = _promptId;
    final before = _spawn;
    final next = _spawn = id == null ? null : _spawns?.cardOf(id);
    if (next != null) {
      final fresh = before?.requestId != next.requestId;
      if (fresh || _spawnState == _Panel.none || _spawnState == _Panel.gone) {
        if (fresh || _spawnState != _Panel.later) _spawnState = _Panel.open;
      }
      return;
    }
    if (before == null) return;
    final end = _spawns?.endOf(before.requestId);
    final mine = end == null || end == SpawnEnd.allowed || end == SpawnEnd.denied || end == SpawnEnd.other;
    if (mine) {
      _spawnState = _Panel.none;
      return;
    }
    _spawnEnd = end;
    _spawnState = _Panel.gone;
    _spawnEndTimer?.cancel();
    _spawnEndTimer = Timer(spawnEndShown, () {
      if (mounted && _spawnState == _Panel.gone) setState(() => _spawnState = _Panel.none);
    });
  }

  void _onEnd(PromptEnd e) {
    _preselectSpent = true;
    _goneTimer?.cancel();
    setState(() {
      _panelState = _Panel.none;
      switch (e.kind) {
        case PromptEndKind.elsewhere:
          _panelState = _Panel.gone;
          _goneTimer = Timer(PromptGoneChip.shown, () {
            if (mounted && _panelState == _Panel.gone) setState(() => _panelState = _Panel.none);
          });
        case PromptEndKind.wordsUnsent:
          // The words did not go: they wait in the input, after a draft.
          final words = e.words?.trim() ?? '';
          if (words.isNotEmpty) {
            // The prompt's words, not the user's typing: never a command.
            _leaveCommand();
            final draft = _input.text.trimRight();
            _input.text = draft.isEmpty ? words : '$draft\n$words';
            _input.selection = TextSelection.collapsed(offset: _input.text.length);
          }
        case PromptEndKind.answered || PromptEndKind.words:
          break;
      }
    });
  }

  SessionState? get _knownSessionState {
    if (widget.record) return null;
    final s = widget.session;
    return s != null && s.stateKnown ? s.state : null;
  }

  static bool _turnHasReply(Turn t) => t.reply.any(
    (r) => (r.kind == 'text' && (r.text ?? '').trim().isNotEmpty) || (r.kind == 'notice' && r.notice == 'apiError'),
  );

  void _syncLiveInterruptScope(ChatState live) {
    final conv = widget.handle.conversationKey;
    if (!identical(_interruptConvKey, conv)) {
      final switched = _interruptConvKey != null;
      _interruptConvKey = conv;
      _interruptResets = live.resets;
      _hadLiveRows = live.rows.isNotEmpty;
      _interruptedTurns.clear();
      _pendingAfterTurnId = null;
      // The state seen was the other conversation's, and so can the session's be
      // still: the snapshot that switched the record may reach the session list a
      // rebuild later. Once that frame is drawn the session's is this one's, even
      // if nothing in its row changed and the page did not rebuild.
      _seenSessionState = switched ? null : _knownSessionState;
      if (switched) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && identical(_interruptConvKey, conv) && _seenSessionState == null) {
            _seenSessionState = _knownSessionState;
          }
        });
      }
      return;
    }
    if (_interruptResets != live.resets) {
      _interruptResets = live.resets;
      _interruptedTurns.clear();
      if (_hadLiveRows || _pendingAfterTurnId != '') {
        _pendingAfterTurnId = null;
      }
    } else if (live.rows.isEmpty) {
      _interruptedTurns.clear();
    }
    if (live.rows.isNotEmpty) {
      _hadLiveRows = true;
    }
  }

  /// The turn the idle transition that came ahead of its rows was of: the
  /// first after the one that was last then (none: the first). Rows of a later
  /// turn can come with its own, before that turn's state does.
  bool _consumePendingLiveInterrupt(ChatState live) {
    final anchor = _pendingAfterTurnId;
    if (anchor == null) return false;
    final liveTurns = Transcript(live.rows, interrupted: _interruptedTurns).turns;
    final at = anchor.isEmpty ? 0 : liveTurns.indexWhere((t) => t.id == anchor) + 1;
    if (at <= 0 && anchor.isNotEmpty || at >= liveTurns.length) {
      // The turn it was after is gone (another conversation), or none came yet.
      if (at <= 0 && anchor.isNotEmpty) _pendingAfterTurnId = null;
      return false;
    }
    _pendingAfterTurnId = null;
    final turn = liveTurns[at];
    final last = at == liveTurns.length - 1;
    final told = turn.rows.any(
      (r) => r.kind == 'notice' && (r.notice == 'turnEnd' || r.notice == 'interrupted' || r.notice == 'apiError'),
    );
    final open = last ? !turn.ended : !told;
    return turn.user != null && open && !_turnHasReply(turn) && _interruptedTurns.add(turn.id);
  }

  bool _noteSessionInterrupt() {
    final live = widget.handle.liveState;
    _syncLiveInterruptScope(live);
    final next = _knownSessionState;
    if (next == null) return false;
    final prev = _seenSessionState;
    _seenSessionState = next;
    if (next == SessionState.running || next == SessionState.waiting) {
      _pendingAfterTurnId = null;
      return false;
    }
    if (!(_agent?.inferInterrupted ?? false) || prev != SessionState.running || next != SessionState.idle) {
      return false;
    }
    final last = Transcript(live.rows, interrupted: _interruptedTurns).turns.lastOrNull;
    if (last != null && !last.ended) {
      _pendingAfterTurnId = null;
      final added = last.user != null && !_turnHasReply(last) && _interruptedTurns.add(last.id);
      return added && !widget.handle.windowed;
    }
    _pendingAfterTurnId = last?.id ?? '';
    return false;
  }

  /// Reads the rows as turns; those that show the same stay the objects
  /// they were, so the lists build only what changed.
  void _read() {
    final live = widget.handle.liveState;
    _syncLiveInterruptScope(live);
    _consumePendingLiveInterrupt(live);
    final s = widget.handle.state;
    final windowed = widget.handle.windowed;
    final was = _was;
    final tr = Transcript(
      s.rows,
      agents: s.agents,
      delegations: s.delegations,
      interrupted: windowed ? const {} : _interruptedTurns,
      previous: was,
    );
    _tr = tr;
    _was = _tr;
    final turns = _tr.turns;
    final had = was?.turns ?? const <Turn>[];
    var same = was != null && had.length == turns.length;
    for (var i = 0; same && i < turns.length; i++) {
      same = identical(turns[i], had[i]);
    }
    // The same lists while every turn is the one it was: the sides look
    // through their items only when the list is another one.
    final recap = _screenRecapNow();
    if (same && recap == _screenRecapShown) return;
    _screenRecapShown = recap;
    _chatItems = [
      for (var i = 0; i < turns.length; i++) turnItem(turns[i], last: i == turns.length - 1),
      if (recap != null && turns.isNotEmpty) screenRecapItem(recap, after: turns.last.last),
    ];
    if (!same) _stepItems = null;
  }

  /// What Codex's screen shows of a recap (ADR-0119), for under the last
  /// turn: not under a stretch of the history, which ends elsewhere.
  (String, String, DateTime?)? _screenRecapNow() {
    final h = widget.handle;
    final r = h.windowed ? null : h.screenRecap;
    return r == null || r.text.isEmpty ? null : (r.text, r.next, h.screenRecapAt);
  }

  /// Puts the prompt the agent suggests in the input (ADR-0119), to change
  /// or send: nothing goes until the user sends it.
  void _fill(String text) {
    if (_input.text.trim().isNotEmpty) return;
    // What the agent suggests: never a command, even with a ! first.
    _leaveCommand();
    _input.value = TextEditingValue(
      text: text,
      selection: TextSelection.collapsed(offset: text.length),
    );
    _keyboardWanted = true;
    _focus.requestFocus();
    _syncOpen();
  }

  /// Timers tick once a second while the agent moves.
  void _ticking(bool on) {
    if (on && _tick == null) {
      _tick = Timer.periodic(const Duration(seconds: 1), (_) => _ticks.tick());
    } else if (!on) {
      _tick?.cancel();
      _tick = null;
    }
  }

  FollowController _listOf(int side) => side == 0 ? _chat : _steps;

  void _placed() {
    if (_listOf(_side).placed && (_painted != _side || _blank)) setState(() => _painted = _side);
  }

  /// Shows [side]. A search follows the side the user turns to, searching
  /// its scope ([rescope]), not one a hit took the page to (§5.7).
  void _show(int side, {bool rescope = true}) {
    if (_side == side) return;
    if (rescope) _search?.scope = side == 0 ? SearchScope.conversation : SearchScope.all;
    setState(() {
      _side = _shownAgain = side;
      if (_listOf(side).placed) _painted = side;
    });
    // What came while it was hidden is there as it is, not growing in.
    WidgetsBinding.instance.addPostFrameCallback((_) => _shownAgain = null);
    _drive.value = side;
  }

  void _showSteps(String turn) {
    final t = _tr.turns.where((t) => t.id == turn).firstOrNull;
    if (t == null) return;
    final id = stepItems(_tr, t).first.id;
    _steps.hold();
    _show(1);
    WidgetsBinding.instance.addPostFrameCallback((_) => _steps.show(id));
  }

  void _showTurn(String turn) {
    _chat.hold();
    _show(0);
    WidgetsBinding.instance.addPostFrameCallback((_) => _chat.show(turn));
  }

  /// A subagent's record, read-only, pushed over this page (ADR-0044).
  void _openAgent(String id, String title) {
    final sub = _tr.subagents.where((s) => s.id == id).firstOrNull;
    final member = _tr.workflows.expand((w) => w.agents).where((a) => a.id == id).firstOrNull;
    final state = sub?.state ?? member?.state;
    openAgentRecord(
      context,
      parent: widget.handle,
      agentId: id,
      subtitle: [title, L10n.of(context).chatStepSubagent, ?sub?.type].join(' · '),
      live: widget.live && state == 'running',
    );
  }

  /// A picture's bytes, asked for once. [spaced] is how thumbnails ask:
  /// one after another, [ChatSize.shotSpacing] apart. A picture comes whole,
  /// and a turn's five or six arriving together stall the page for as long
  /// as all of them take to read; apart, frames are drawn between them.
  Future<Uint8List?> _image(ImageRef ref, {bool spaced = false}) => _images[ref] ??= spaced ? _later(ref) : _fetch(ref);

  Future<Uint8List?> _fetch(ImageRef ref) =>
      widget.handle.image(offset: ref.offset, toolId: ref.toolId, index: ref.index);

  Future<Uint8List?> _later(ImageRef ref) {
    if (_spacing == null) {
      _spacing = Timer(ChatSize.shotSpacing, _nextSpaced);
      return _fetch(ref);
    }
    final got = Completer<Uint8List?>();
    _spaced.add((ref, got));
    return got.future;
  }

  void _nextSpaced() {
    _spacing = null;
    if (_spaced.isEmpty) return;
    final (ref, got) = _spaced.removeAt(0);
    _spacing = Timer(ChatSize.shotSpacing, _nextSpaced);
    got.complete(_fetch(ref));
  }

  /// Nothing waits for the pictures of a transcript that is gone.
  void _dropSpaced() {
    _spacing?.cancel();
    _spacing = null;
    for (final (_, got) in _spaced) {
      got.complete(null);
    }
    _spaced.clear();
  }

  /// The list of [side] came near its oldest line. Only the side that shows
  /// asks; after a failed page, only the row's tap does.
  void _nearTop(int side) {
    final h = widget.handle;
    if (side == _side && h.hasOlder && !h.loadingOlder && h.olderError == null) h.loadOlder();
  }

  /// The same at the newest line of a stretch around a hit (§5.7).
  void _nearBottom(int side) {
    final h = widget.handle;
    if (side == _side && h.windowed && !h.loadingNewer && h.newerError == null) h.loadNewer();
  }

  /// Back to the newest line: from a stretch, the latest rows again (§5.7).
  void _toLatest() {
    final h = widget.handle;
    if (!h.windowed) return _listOf(_side).toLatest();
    _jumps++;
    _chat.following = true;
    _steps.following = true;
    h.toLatest();
  }

  void _searchTyped() => _search?.type(_searchText.text);

  /// Opens the search (§5.7): the field over the conversation, the capsule
  /// in the input's place. From the home search, with its words, straight
  /// to its [hit].
  void _startSearch({String text = '', ChatSearchHit? hit}) {
    if (_search != null) return;
    final s = ChatSearch(widget.handle)..scope = _side == 0 ? SearchScope.conversation : SearchScope.all;
    s.addListener(_searchChanged);
    _focus.unfocus();
    setState(() {
      _search = s;
      _hit = null;
      _menu = false;
    });
    _searchText.text = text;
    if (hit == null) {
      _searchFocus.requestFocus();
      return;
    }
    unawaited(_goTo(hit));
    unawaited(
      s.ready().then((_) {
        if (!mounted || _search != s || s.current != null) return;
        final i = s.hits.indexWhere((h) => h.offset == hit.offset && h.index == hit.index);
        if (i >= 0) s.pick(i);
      }),
    );
  }

  void _searchChanged() {
    final s = _search;
    if (s == null) return;
    // Other words: the hit shown was not found with them.
    if (_hit != null && s.text != _hitWords) {
      setState(() {
        _hit = null;
        for (final a in _anchors) {
          a.clear();
        }
      });
    }
    if (_olderWanted && !s.loadingMore) {
      _olderWanted = false;
      final next = (s.current ?? -1) + 1;
      if (next < s.hits.length) _jumpTo(next);
    }
  }

  /// Leaves the search: the input comes back, the conversation stays where
  /// it is, in a stretch around a hit too (§5.7).
  void _endSearch() {
    final s = _search;
    if (s == null) return;
    _jumps++;
    _olderWanted = false;
    s.removeListener(_searchChanged);
    s.dispose();
    _searchFocus.unfocus();
    setState(() {
      _search = null;
      _hit = null;
      for (final a in _anchors) {
        a.clear();
      }
    });
    _searchText.clear();
  }

  Future<void> _submitSearch(String _) async {
    final s = _search;
    if (s == null) return;
    _searchFocus.unfocus();
    await s.ready();
    if (mounted && _search == s && s.hits.isNotEmpty) _jumpTo(0);
  }

  void _older() {
    final s = _search;
    if (s == null) return;
    final next = (s.current ?? -1) + 1;
    if (next < s.hits.length) return _jumpTo(next);
    if (!s.complete) {
      _olderWanted = true;
      s.more();
    }
  }

  void _newer() {
    final c = _search?.current;
    if (c != null && c > 0) _jumpTo(c - 1);
  }

  Future<void> _openSearchList() async {
    final s = _search;
    if (s == null) return;
    _searchFocus.unfocus();
    final i = await showSearchList(context, s, now: _store!.now);
    if (i != null && mounted && _search == s) _jumpTo(i);
  }

  void _jumpTo(int i) {
    final s = _search;
    if (s == null || i < 0 || i >= s.hits.length) return;
    s.pick(i);
    // At the last one found: the older ones are asked for ahead.
    if (i == s.hits.length - 1) s.more();
    unawaited(_goTo(s.hits[i]));
  }

  /// Goes to [hit] (§5.7): the stretch around it when its row is not held,
  /// the side that shows it, its step unfolded, its item under the top bar,
  /// and the hit itself in the upper part of the screen.
  Future<void> _goTo(ChatSearchHit hit) async {
    final s = _search;
    if (s == null) return;
    _searchFocus.unfocus();
    final jump = ++_jumps;
    final row = (hit.offset, hit.index);
    for (final a in _anchors) {
      a.clear();
    }
    setState(() {
      _hit = row;
      _hitWords = s.text;
    });
    if (_rowAt(row) == null) {
      _chat.following = false;
      _steps.following = false;
      final ok = await widget.handle.reveal(hit.offset, hit.index);
      if (!mounted || jump != _jumps) return;
      if (!ok) {
        showToast(context, L10n.of(context).chatSearchGone);
        return;
      }
    }
    final place = _placeOf(row);
    if (place == null) return;
    if (place.fold != null) _folds.open(place.fold!);
    final list = _listOf(place.side);
    if (_side != place.side) {
      // The other side shows once its list is at the hit (§5.3). Not on this
      // side: a list not placed is not painted, and each jump would blink.
      list.hold();
      _show(place.side, rescope: false);
    } else {
      setState(() {});
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || jump != _jumps) return;
      list.show(
        place.item,
        then: () => WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted || jump != _jumps) return;
          final box = _anchors[place.side].box;
          if (box != null) list.bringUp(box.$1, box.$2);
        }),
      );
    });
  }

  ChatRow? _rowAt(RowAt at) {
    for (final r in _tr.rows) {
      if (r.offset == at.$1 && r.index == at.$2) return r;
    }
    return null;
  }

  static int _rowOrder(RowAt a, RowAt b) => a.$1 != b.$1 ? a.$1.compareTo(b.$1) : a.$2.compareTo(b.$2);

  /// Where a hit's row shows: on the conversation side, the user's words,
  /// the reply and what is said while the turn works, when that side shows;
  /// otherwise the step it is in on the other, a result in its call's, with
  /// what folds it away to unfold (§5.7).
  ({int side, String item, String? fold})? _placeOf(RowAt at) {
    final row = _rowAt(at);
    if (row == null) return null;
    final turn = _tr.turnOf(row);
    if (turn == null) return null;
    final onChat =
        identical(turn.user, row) ||
        row.kind == 'text' && (turn.reply.any((r) => identical(r, row)) || turn.interim.any((r) => identical(r, row)));
    if (onChat && _side == 0) return (side: 0, item: turn.id, fold: null);
    final use = row.kind == 'toolResult' ? _tr.uses[row.toolId] : null;
    final target = use ?? row;
    final items = _stepItems ??= [for (final t in _tr.turns) ...stepItems(_tr, t)];
    FollowItem? item;
    for (final it in items) {
      if (_rowOrder(it.from, (target.offset, target.index)) > 0) break;
      item = it;
    }
    if (item == null) return null;
    final fold = switch (item.id.split(':').last) {
      'tool' when use != null => 'step:${use.offset}:${use.index}',
      'note' => 'note:${row.offset}:${row.index}',
      'handoff' => 'handoff:${row.offset}:${row.index}',
      'thinking' => 'thinking:${row.offset}:${row.index}',
      _ => null,
    };
    return (side: 1, item: item.id, fold: fold);
  }

  /// While the agent works and takes the chords, the words steer it at its
  /// next step (ADR-0098).
  Future<void> _send() => _sendWith(_running && widget.handle.steer == Steer.ready ? SendWhen.step : null);

  /// Codex: the words go after the running turn, withdrawable until then.
  Future<void> _sendAfterTurn() async {
    if (_running && widget.handle.steer == Steer.ready) await _sendWith(SendWhen.turn);
  }

  Future<void> _sendWith(SendWhen? when) async {
    if (_cmd || _sending || _switch.busy || _messageBlocked || (_running && when == null)) return;
    final text = _input.text.trim();
    final attachments = widget.handle.attachments;
    final paths = attachments.ready;
    if (paths == null || (text.isEmpty && paths.isEmpty)) return;
    if (text.isEmpty && (_agent?.attachmentsNeedText ?? false)) return;
    // While it works only words go (ADR-0098 §9).
    if (when != null && (text.isEmpty || paths.isNotEmpty)) return;
    if (_pickerCommand(text)) {
      _input.clear();
      unawaited(_openPicker());
      return;
    }
    setState(() => _sending = true);
    final Sent result;
    try {
      result = await widget.handle.send(text, attachments: paths, when: when);
    } finally {
      if (mounted) setState(() => _sending = false);
    }
    if (!mounted) return;
    if (result.sent) {
      if (_input.text.trim() == text) _input.clear();
      attachments.sent(paths);
    } else if (when != null || result.pasted) {
      // The words stay here; what serve pasted stays in the TUI's input.
      final l = L10n.of(context);
      _say(
        result.pasted
            ? l.chatSendLeft
            : switch (result.reason) {
                NotSent.keys => l.chatSteerSetup,
                NotSent.restart => l.chatSteerRestart,
                _ => l.chatSendFailed,
              },
      );
    } else if (_agent?.liveModels ?? false) {
      final l = L10n.of(context);
      _say(switch (result.reason) {
        NotSent.modelConflict => l.modelConflict,
        NotSent.unknown || NotSent.other || NotSent.offline => l.chatSendUnconfirmed,
        _ => l.chatSendFailed,
      });
    }
    _chat.toLatest();
  }

  /// The TUI's own send-now (ADR-0098): the queue goes at once.
  Future<void> _sendNow() async {
    if (_queueBusy) return;
    final handle = widget.handle;
    setState(() => _queueBusy = true);
    final Sent result;
    try {
      result = await handle.sendNow();
    } finally {
      if (mounted) setState(() => _queueBusy = false);
    }
    if (!mounted || widget.handle != handle || result.sent) return;
    final l = L10n.of(context);
    _say(switch (result.reason) {
      NotSent.empty => l.chatQueueDelivered,
      NotSent.keys => l.chatQueueKeys,
      _ => l.chatSendFailed,
    });
  }

  /// Pulls what can be withdrawn back into the input, after what is in it
  /// (ADR-0098), and opens it.
  Future<void> _withdraw() async {
    if (_queueBusy) return;
    final handle = widget.handle;
    setState(() => _queueBusy = true);
    final Withdrawal result;
    try {
      result = await handle.withdraw();
    } finally {
      if (mounted) setState(() => _queueBusy = false);
    }
    // Words the TUI gave back have only this copy: they go into the input
    // even if the page has moved on to another conversation of the session.
    if (!mounted) return;
    if (result.texts.isNotEmpty) {
      final back = result.texts.join('\n');
      final had = _input.text.trimRight();
      final text = had.isEmpty ? back : '$had\n$back';
      // Words the TUI gave back: never a command.
      _leaveCommand();
      _input.value = TextEditingValue(
        text: text,
        selection: TextSelection.collapsed(offset: text.length),
      );
      _keyboardWanted = true;
      _focus.requestFocus();
      _syncOpen();
    }
    final l = L10n.of(context);
    final words = switch (result.reason) {
      NotSent.unknown => l.chatQueueUnknown,
      _ when result.left => l.chatQueueLeft,
      null => null,
      NotSent.empty => result.texts.isEmpty ? l.chatQueueDelivered : null,
      NotSent.keys => l.chatQueueKeys,
      _ => result.texts.isEmpty ? l.chatQueueFailed : null,
    };
    if (words != null) _say(words);
  }

  AgentKind? get _agent => widget.agent ?? widget.session?.agent;

  /// The input's placeholder: agy's plan mode says so (ADR-0100 §7).
  String _placeholderFor(L10n l, String agentName) => _agent == AgentKind.agy && widget.handle.mode == 'plan'
      ? l.chatPlaceholderPlan(agentName)
      : l.chatPlaceholder(agentName);

  /// agy's mode when it is one to tell; its default and the others are not.
  String? _modeWords(L10n l) => _agent != AgentKind.agy || widget.record
      ? null
      : switch (widget.handle.mode) {
          'plan' => l.chatModePlan,
          'accept-edits' => l.chatModeAcceptEdits,
          _ => null,
        };
  bool get _claude => _agent == AgentKind.claude;

  /// This agent has a model picker (ADR-0024, ADR-0030).
  bool get _hasPicker =>
      !widget.record &&
      (_agent == AgentKind.claude ||
          _agent == AgentKind.codex ||
          _agent == AgentKind.pi ||
          _agent == AgentKind.opencode ||
          _agent == AgentKind.agy);

  /// What the agent is doing. An OpenCode session tells it on its
  /// subscription; at its home screen, its process does (ADR-0080 §1).
  SessionState? get _agentState {
    final told = _agent == AgentKind.opencode ? widget.handle.state.state : null;
    return switch (told) {
      'idle' => SessionState.idle,
      'running' => SessionState.running,
      'waiting' => SessionState.waiting,
      _ => widget.session?.state,
    };
  }

  bool get _running => !widget.record && _agentState == SessionState.running;

  /// Pi and OpenCode take no words while they work (protocol §6.20).
  bool get _messageBlocked =>
      (_agent == AgentKind.pi || _agent == AgentKind.opencode) &&
      (_running || _agentState == SessionState.waiting || _stateUntold);

  /// An OpenCode session's state comes with its first rows: until then,
  /// nothing is told and nothing goes (ADR-0080 §1).
  bool get _stateUntold => _agent == AgentKind.opencode && widget.handle.opening;

  /// The settings now, as the record says.
  ModelNow get _now => ModelNow.of(widget.handle.state.model);

  /// /model, and Claude's and agy's /effort: in the terminal they raise the
  /// agent's own picker, which the phone cannot read; the phone's opens (§5.4).
  bool _pickerCommand(String text) {
    final m = RegExp(r'^/(model|effort)(?:\s|$)').firstMatch(text);
    if (m == null || !_hasPicker) return false;
    return m[1] == 'model' || (_agent?.levelCommand ?? false);
  }

  /// The effort bar in the input's place; the keyboard stays (§5.4).
  Future<void> _openPicker() async {
    if (!_hasPicker || _switch.busy || _picker != _Picker.none || _loadingModels) return;
    final handle = widget.handle;
    final l = L10n.of(context);
    setState(() {
      _menu = false;
      _loadingModels = true;
    });
    final catalog = await _loadModels();
    if (!mounted || widget.handle != handle) return;
    setState(() => _loadingModels = false);
    if (catalog.isEmpty) {
      return _say(handle.modelConflict != null || catalog.conflict ? l.modelConflict : l.modelUnavailable);
    }
    var from = ModelPick.of(_now, catalog, claude: _claude);
    // OpenCode's model default is a stop of its own: the one with no variant.
    if (_agent == AgentKind.opencode && from.model != null && from.effort == null) {
      from = from.copyWith(effort: openCodeDefault);
    }
    // agy's Orchestrator has no one level: its roles are in the sheet (§5.4).
    final roles = _agent == AgentKind.agy && from.model == chatOrchestratorModel;
    if (roles) {
      _sheetFromKeyboard = _focus.hasFocus && _keyboardWanted;
      _focus.unfocus();
    }
    setState(() {
      _pickedFrom = from;
      _picked = from;
      _listOpen = false;
      _roleList = null;
      _picker = roles ? _Picker.sheet : _Picker.slider;
    });
    (roles ? _sheetShown : _sliderShown).forward();
  }

  /// The picker went: what changed goes now, unless the agent works.
  void _commit() {
    final changes = _picked.changesFrom(_pickedFrom, claude: _claude, binding: _catalog.binding);
    if (changes.isNotEmpty && !_running) unawaited(_switch.run(changes));
  }

  void _closeSlider() {
    if (_picker != _Picker.slider) return;
    _commit();
    setState(() => _picker = _Picker.none);
    _sliderShown.reverse();
  }

  /// The sheet takes the keyboard down, and gives it back when it goes.
  void _openSheet() {
    if (_picker != _Picker.slider) return;
    _sheetFromKeyboard = _focus.hasFocus && _keyboardWanted;
    _focus.unfocus();
    setState(() {
      _picker = _Picker.sheet;
      _listOpen = false;
    });
    _sliderShown.reverse();
    _sheetShown.forward();
  }

  /// "Done", or a tap beside the sheet: the open list goes first.
  void _closeSheet({bool done = false}) {
    if (_picker != _Picker.sheet) return;
    _modelSearchFocus.unfocus();
    if (!done && (_listOpen || _roleList != null)) {
      return setState(() {
        _listOpen = false;
        _roleList = null;
      });
    }
    _commit();
    setState(() {
      _picker = _Picker.none;
      _listOpen = false;
      _roleList = null;
    });
    _sheetShown.reverse();
    if (_sheetFromKeyboard) _focus.requestFocus();
  }

  /// The model row opens the list, its search empty, or closes it.
  void _toggleList() {
    if (_listOpen) {
      _modelSearchFocus.unfocus();
    } else {
      _modelSearch.clear();
    }
    setState(() {
      _listOpen = !_listOpen;
      _roleList = null;
    });
  }

  /// A role's row opens its list, or closes it.
  void _toggleRole(int i) {
    setState(() {
      _listOpen = false;
      _roleList = _roleList == i ? null : i;
      _roleListLast = i;
    });
  }

  /// Another model for a role keeps the level if it has it, else takes its top.
  void _pickRole(int i, ModelOption m) {
    setState(() {
      final role = fitRole(ModelRole(m.id, (i == 0 ? _picked.planner : _picked.executor)?.effort), [m]);
      _picked = i == 0 ? _picked.copyWith(planner: role) : _picked.copyWith(executor: role);
      _roleList = null;
    });
  }

  void _pickRoleLevel(int i, String effort) {
    final role = i == 0 ? _picked.planner : _picked.executor;
    if (role == null) return;
    setState(() {
      final next = ModelRole(role.id, effort);
      _picked = i == 0 ? _picked.copyWith(planner: next) : _picked.copyWith(executor: next);
    });
  }

  /// Codex's level goes to the model's default with it (ADR-0030).
  void _pickModel(ModelOption m) {
    _modelSearchFocus.unfocus();
    setState(() {
      if (_claude) {
        _picked = _picked.copyWith(model: m.id);
      } else if (_agent?.liveModels ?? false) {
        final roles = _catalog.roles;
        if (_picked.model != m.id && m.id == chatOrchestratorModel && roles != null) {
          // agy's Orchestrator starts at its own roles when it runs them, else
          // at the first candidates (as the desktop).
          _picked = ModelPick(
            model: m.id,
            planner: fitRole(_pickedFrom.planner, roles.planners),
            executor: fitRole(_pickedFrom.executor, roles.executors),
          );
        } else if (_picked.model != m.id) {
          // Another model starts at what it decides: Pi's and agy's own level,
          // OpenCode's default variant.
          final start = _agent == AgentKind.opencode ? openCodeDefault : null;
          _picked = ModelPick(model: m.id, effort: m.id == _pickedFrom.model ? _pickedFrom.effort : start);
        }
      } else {
        final keep = _picked.effort != null && m.efforts.contains(_picked.effort)
            ? _picked.effort
            : m.efforts.firstOrNull;
        // A speed the user picked stays when the model has it (ADR-0103).
        final speed = codexSpeeds(m.tiers).contains(_picked.speed) ? _picked.speed : null;
        _picked = ModelPick(model: m.id, effort: m.defaultEffort ?? keep, speed: speed);
      }
      _listOpen = false;
    });
  }

  /// The model the picker has, by name.
  String? _pickName(L10n l) {
    final m = _catalog.models.where((m) => m.id == _picked.model).firstOrNull;
    if (_claude && (m == null || _picked.model == _pickedFrom.model)) return _now.shown(_catalog);
    return m == null ? _now.shown(_catalog) : optionName(l, m, claude: _claude);
  }

  /// The bar's title (§5.4, ADR-0113): the level big and the model under it;
  /// with no level to say (not known yet, a model of one level, the agent's
  /// own, the Orchestrator), the model big and what is left under it.
  ({String big, String small}) _sliderTitle(L10n l, List<String> levels) {
    final name = _pickName(l) ?? '';
    final speed = _claude
        ? (_picked.fast ? speedWord(l, 'fast') : null)
        : (_picked.speed == 'standard' ? null : speedWord(l, _picked.speed));
    final extras = [if (_claude && _picked.ultracode) 'Ultracode', ?speed];
    final effort = _picked.effort;
    final orchestrator = _picked.model == chatOrchestratorModel;
    if (!orchestrator && effort != null && effort.isNotEmpty && (levels.length > 1 || effort == 'auto')) {
      final small = [if (name.isNotEmpty) name, ...extras].join(' · ');
      return (big: levelWord(l, effort), small: small.isEmpty ? l.modelMoreSettings : small);
    }
    final planner = orchestrator
        ? (_catalog.roles?.planners.where((m) => m.id == _picked.planner?.id).firstOrNull?.name ?? _picked.planner?.id)
        : null;
    return (big: name, small: planner ?? (extras.isEmpty ? l.modelMoreSettings : extras.join(' · ')));
  }

  /// Under the bar's title (§5.4).
  String _hint(L10n l, String agent) {
    if (_running) return l.modelHintBusy(agent);
    if (_claude && _picked.effort == 'max') return l.modelHintMax;
    if (_picked.effort != _pickedFrom.effort) return l.modelHintChanged;
    // agy's single-level model: nothing on the bar to pick (§5.4).
    final model = _picked.model ?? _now.id;
    return _agent == AgentKind.agy && model != null && _catalog.effortsOf(model).isEmpty ? l.modelHintOneLevel : '';
  }

  /// What the command under way switches to, for the box it raised.
  String? _switchTarget(L10n l) {
    final c = _switch.change;
    if (c == null) return null;
    if (c.ultracode != null) return 'Ultracode';
    if (c.fast != null) return l.modelFast;
    if (c.model == null) return c.effort == null ? null : levelWord(l, c.effort!);
    final m = _catalog.models.where((m) => m.id == c.model).firstOrNull;
    return m == null ? c.model : optionName(l, m, claude: _claude);
  }

  String? _switchWords(L10n l, String agent) => switch (_switch.phase) {
    SwitchPhase.idle => null,
    SwitchPhase.switching => l.modelSwitching,
    SwitchPhase.lost => l.modelSwitchLost,
    SwitchPhase.failed => switch (_switch.reason) {
      NotSent.offline => l.modelSwitchOffline,
      NotSent.running || NotSent.waiting || NotSent.busy => l.modelSwitchBusy(agent),
      _ => l.modelSwitchFailed,
    },
  };

  void _openMenu() {
    FocusManager.instance.primaryFocus?.unfocus();
    setState(() => _menu = !_menu);
  }

  void _closeMenu() {
    if (_menu) setState(() => _menu = false);
  }

  /// The "…" (§5.1): the menu grows out of it, and the keyboard goes, as
  /// for the "+".
  void _openSessionMenu() {
    if (widget.session == null && widget.recordActions == null) return;
    FocusManager.instance.primaryFocus?.unfocus();
    setState(() {
      _menu = false;
      _sessionMenu = _sessionMenuShown = true;
    });
  }

  void _closeSessionMenu() {
    if (_sessionMenu) setState(() => _sessionMenu = false);
  }

  void _sessionMenuGone() {
    if (mounted && !_sessionMenu) setState(() => _sessionMenuShown = false);
  }

  /// Where "New session…" starts one (ADR-0068 §3): the session's project,
  /// when the server starts sessions for the phone. None for a session in no
  /// project, as the Projects page has no "+" for "other sessions".
  ProjectView? _newSessionProject(SessionView session) {
    // The session's own server's projects (§16.4).
    final sessions = _store?.servers.ofSession(session.id)?.sessions;
    if (sessions == null || sessions.launching != Launching.ready) return null;
    return projectOf(session.path, sessions.projects);
  }

  /// A row picked: the menu shrinks away as what it opens comes.
  void _fromSessionMenu(Future<void> Function() then) {
    _closeSessionMenu();
    unawaited(then());
  }

  /// "搜索对话", nearest the "…" (§5.1).
  MenuRow? _searchRow() => !widget.handle.searchable
      ? null
      : MenuRow(
          icon: PhIcon.search,
          label: L10n.of(context).chatSearch,
          onTap: () => _fromSessionMenu(() async => _startSearch()),
        );

  /// A record's menu (§5.8): the search, then what the record page offers.
  Widget _recordMenuPane(List<RecordAction> actions) {
    final search = _searchRow();
    return GrowingMenu(
      open: _sessionMenu,
      height: MenuSize.height((search == null ? 0 : 1) + actions.length),
      origin: (box) => Rect.fromLTWH(box.width - Floating.control, 0, Floating.control, Floating.control),
      glyph: const PhIconView(PhIcon.ellipsis, size: 20),
      onGone: _sessionMenuGone,
      child: MenuRows(
        children: [
          ?search,
          for (final a in actions)
            MenuRow(icon: a.icon, label: a.label, onTap: () => _fromSessionMenu(() async => a.onTap())),
        ],
      ),
    );
  }

  Widget _sessionMenuPane(SessionView session) {
    final l = L10n.of(context);
    final project = _newSessionProject(session);
    final search = _searchRow();
    return GrowingMenu(
      open: _sessionMenu,
      height: MenuSize.height((project == null ? 1 : 2) + (search == null ? 0 : 1)),
      origin: (box) => Rect.fromLTWH(box.width - Floating.control, 0, Floating.control, Floating.control),
      glyph: const PhIconView(PhIcon.ellipsis, size: 20),
      onGone: _sessionMenuGone,
      child: MenuRows(
        children: [
          ?search,
          if (project != null)
            MenuRow(
              icon: PhIcon.plus,
              label: l.chatNewSession,
              onTap: () => _fromSessionMenu(() => showNewSession(context, project, replace: true)),
            ),
          MenuRow(
            icon: PhIcon.circleX,
            label: l.chatCloseSession,
            danger: true,
            onTap: () => _fromSessionMenu(() => closeSession(context, session.id)),
          ),
        ],
      ),
    );
  }

  /// One of the menu's ways in (ADR-0055 §2): the system's screen, then
  /// the cards.
  Future<void> _pick(AttachSource source) async {
    final l = L10n.of(context);
    final attachments = widget.handle.attachments;
    setState(() => _menu = false);
    final room = Attachments.max - attachments.value.length;
    if (room <= 0) return;
    final List<LocalFile> files;
    try {
      files = await _store!.picker.pick(source, limit: room);
    } on PickFailure {
      if (mounted) _say(l.chatAttachFailed);
      return;
    }
    if (files.isEmpty) return;
    final took = attachments.add(files);
    if (mounted && took < files.length) _say(l.chatAttachPartial(took));
  }

  void _say(String words) {
    _noticeTimer?.cancel();
    setState(() => _notice = words);
    _noticeTimer = Timer(_noticeShown, () {
      if (mounted) setState(() => _notice = null);
    });
  }

  /// Whether a ! the user types now takes the input into command mode
  /// (ADR-0134 §1): a quick shell here, nothing attached, nothing being
  /// sent. The agent's state does not matter.
  bool get _canCommand =>
      !widget.record && (_shell?.available ?? false) && widget.handle.attachments.value.isEmpty && !_sending;

  /// Only a single bang typed into the empty field, or an explicit paste
  /// beginning with one, can enter command mode.
  TextEditingValue _userEdit(TextEditingValue old, TextEditingValue now, ComposerEdit edit) {
    var value = now;
    if (edit == ComposerEdit.history) _leaveCommand();
    final bang = switch (edit) {
      ComposerEdit.typing => now.text == '!' && now.composing.isCollapsed,
      ComposerEdit.paste => now.text.startsWith('!'),
      _ => false,
    };
    if (bang && !_cmd && old.text.isEmpty && _canCommand) {
      final rest = now.text.substring(1);
      final caret = (now.selection.isValid ? now.selection.extentOffset - 1 : rest.length).clamp(0, rest.length);
      value = TextEditingValue(
        text: rest,
        selection: TextSelection.collapsed(offset: caret),
      );
      _enterCommand();
    }
    _userText = value.text;
    return value;
  }

  /// The input changed. What the user did not type or paste (nor choose
  /// from the completion list) is the program's: a suggestion filled in,
  /// the queue withdrawn, words put back, a result forwarded. It takes the
  /// input out of command mode: such text may come from the agent, and in
  /// command mode it would run on the server.
  void _inputChanged() {
    final text = _input.text;
    if (_selfWrite || text == _userText) {
      if (!_cmd) return;
      if (_shellShut && text != _shellShutOn) setState(() => _shellShut = false);
      _askShell();
      return;
    }
    _userText = text;
    _leaveCommand();
  }

  void _enterCommand() {
    setState(() {
      _cmd = true;
      _shellShut = false;
    });
    _syncOpen();
    // The commands run before show as soon as it opens (ADR-0134 §5).
    _askShell(now: true);
  }

  /// Back to a message; what is in the input stays.
  void _leaveCommand() {
    if (!_cmd) return;
    _shellAsk?.cancel();
    _shellAsks++;
    setState(() {
      _cmd = false;
      _shellDone = ShellCompletion.none;
      _shellFiles = ShellFiles.none;
      _shellShut = false;
    });
    _syncOpen();
  }

  /// Backspace in the empty input in command mode goes back to a message
  /// (a hardware keyboard, and soft ones that send the key when there is
  /// nothing to delete).
  KeyEventResult _inputKey(FocusNode node, KeyEvent e) {
    if (_cmd && e is KeyDownEvent && e.logicalKey == LogicalKeyboardKey.backspace && _input.text.isEmpty) {
      _leaveCommand();
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  /// Follows the session's quick shell: another session has its own runs,
  /// and starts out of command mode with its panel closed.
  void _followShell() {
    final store = _store;
    final id = widget.record ? null : widget.session?.id;
    final next = store == null || id == null ? null : store.shells.of(id);
    if (identical(next, _shell)) return;
    _shell?.removeListener(_shellChanged);
    _shell = next?..addListener(_shellChanged);
    _shellAsk?.cancel();
    _shellAsks++;
    _cmd = _shellOpen = _shellShut = false;
    _shellShown = null;
    _shellDone = ShellCompletion.none;
    _shellFiles = ShellFiles.none;
    _shellWas = _shellLook();
  }

  /// What this page shows of the shell: where commands run, and each run's
  /// state. Its output is the panel's own to follow.
  String _shellLook() {
    final s = _shell;
    if (s == null) return '';
    return '${s.dir}|${s.runs.map((r) => '${r.key}:${r.state.index}:${r.forward.index}:${r.seen ? 1 : 0}').join(',')}';
  }

  void _shellChanged() {
    if (!mounted) return;
    // A run that ends while the panel shows it is seen ended.
    final s = _shell;
    final shown = _shellOpen && s != null ? ShellPanel.runOf(s.runs, _shellShown) : null;
    if (s != null && shown != null && shown.ended && !shown.seen) return s.see([shown.key]);
    final look = _shellLook();
    if (look == _shellWas) return;
    setState(() => _shellWas = look);
  }

  /// Runs what is in the input (ADR-0134 §2): the input empties and is a
  /// message's again, the keyboard goes down, and the panel shows the run.
  void _runCommand() {
    final shell = _shell, agent = _agent;
    final command = _input.text;
    if (!_cmd || !_canCommand || shell == null || agent == null || command.trim().isEmpty) return;
    final key = shell.run(command, agent: agent);
    _leaveCommand();
    _input.clear();
    _focus.unfocus();
    setState(() {
      _shellOpen = true;
      _shellShown = key;
    });
  }

  void _rerun(ShellRun run) {
    final shell = _shell, agent = _agent;
    if (shell == null || agent == null) return;
    final key = shell.run(run.command, agent: agent);
    setState(() => _shellShown = key);
  }

  /// Opens the panel, at [key] or the latest: what ended so far counts as
  /// seen.
  void _openShell([int? key]) {
    final runs = _shell?.runs ?? const <ShellRun>[];
    if (runs.isEmpty) return;
    _shell?.see([
      for (final r in runs)
        if (r.ended) r.key,
    ]);
    setState(() {
      _shellOpen = true;
      _shellShown = key ?? runs.last.key;
    });
  }

  void _closeShell() => setState(() => _shellOpen = false);

  /// What serve makes of the run for the agent goes in the input after what
  /// is there, unsent (ADR-0134 §4); the panel closes for the user to read
  /// and send it.
  Future<void> _forwardShell(int key) async {
    final shell = _shell;
    if (shell == null) return;
    final text = await shell.forward(key);
    if (!mounted || text == null || !identical(shell, _shell)) return;
    final draft = _input.text.trimRight();
    final value = draft.isEmpty ? text : '$draft\n\n$text';
    _leaveCommand();
    _input.value = TextEditingValue(
      text: value,
      selection: TextSelection.collapsed(offset: value.length),
    );
    setState(() => _shellOpen = false);
    _keyboardWanted = true;
    _focus.requestFocus();
    _syncOpen();
  }

  /// Asks what completes the word at the caret, 100 ms after the last
  /// change, or [now]: in the first word the commands run before and the
  /// names on PATH, past it the files it names.
  void _askShell({bool now = false}) {
    _shellAsk?.cancel();
    if (!_cmd) return;
    final ask = ++_shellAsks;
    if (_shellDone != ShellCompletion.none || _shellFiles != ShellFiles.none) {
      setState(() {
        _shellDone = ShellCompletion.none;
        _shellFiles = ShellFiles.none;
      });
    }
    _shellAsk = Timer(now ? Duration.zero : const Duration(milliseconds: 100), () => _askShellNow(ask));
  }

  Future<void> _askShellNow(int ask) async {
    final shell = _shell, agent = _agent;
    if (!mounted || !_cmd || shell == null || agent == null) return;
    final value = _input.value;
    final text = value.text;
    final caret = value.selection.isValid ? value.selection.extentOffset.clamp(0, text.length) : text.length;
    final word = shellWordAt(text, caret);
    if (word.index == 0) {
      final done = await shell.complete(text.substring(0, caret), agent: agent);
      if (!mounted || ask != _shellAsks) return;
      setState(() {
        _shellDone = done;
        _shellFiles = ShellFiles.none;
        _shellTyped = word.value;
      });
    } else if (agent.chatFiles && shellFilesFor(word)) {
      final files = await shell.files(word.value, agent: agent);
      if (!mounted || ask != _shellAsks) return;
      setState(() {
        _shellFiles = files;
        _shellDone = ShellCompletion.none;
      });
    }
  }

  /// Puts what the user chose in the input; it stays in command mode, and
  /// nothing runs. A command taken whole shuts the list until they type on.
  void _pickShell(ShellPick pick) {
    final value = _input.value;
    final text = value.text;
    final caret = value.selection.isValid ? value.selection.extentOffset.clamp(0, text.length) : text.length;
    final put = shellInsert(text, shellWordAt(text, caret), pick);
    _selfWrite = true;
    try {
      _input.value = TextEditingValue(
        text: put.text,
        selection: TextSelection.collapsed(offset: put.caret),
      );
    } finally {
      _selfWrite = false;
    }
    _userText = put.text;
    if (put.shut) {
      setState(() {
        _shellShut = true;
        _shellShutOn = put.text;
      });
    }
  }

  /// The capsule over the input (§18.3): the newest run still going, with
  /// how many others go; else the newest that ended unseen.
  (ShellRun?, int) _shellChipOf(List<ShellRun> runs) {
    final going = runs.where((r) => !r.ended).toList();
    if (going.isNotEmpty) return (going.last, going.length - 1);
    for (final r in runs.reversed) {
      if (!r.seen) return (r, 0);
    }
    return (null, 0);
  }

  Future<void> _interrupt() async {
    // Interrupted before the agent wrote anything: the words go back into
    // the input, as the terminal does.
    final turn = _tr.turns.lastOrNull;
    final back = turn != null && !turn.ended && turn.process.isEmpty && turn.reply.isEmpty ? turn.user?.text : null;
    final result = await widget.handle.interrupt();
    if (!mounted) return;
    if (result.sent && back != null && _input.text.isEmpty) {
      // The words sent before: never a command, though command mode may
      // have begun meanwhile.
      _leaveCommand();
      _input.text = back;
      _input.selection = TextSelection.collapsed(offset: back.length);
    }
  }

  Future<void> _composerInterrupt() async {
    if (_cmd ||
        _sending ||
        _switch.busy ||
        !_running ||
        _input.text.trim().isNotEmpty ||
        widget.handle.attachments.value.isNotEmpty) {
      return;
    }
    await _interrupt();
  }

  /// One side of the switch: 0 the conversation, 1 its steps. The one that
  /// shows is built from what there is now. The other stays as it was when
  /// it last showed and costs nothing until it shows again; the steps are
  /// not built at all before they are first asked for.
  Widget _sideView(
    int side, {
    required double top,
    required double bottom,
    required Widget? header,
    required Widget? footer,
    required bool live,
    required bool waiting,
  }) {
    final key = ValueKey('side $side');
    final shown = _side == side;
    var child = _sides[side];
    if (!shown && child == null) return SizedBox.shrink(key: key);
    if (shown) {
      final handle = widget.handle;
      child = _sides[side] = ChatScope(
        handle: handle,
        transcript: _tr,
        folds: _folds,
        image: _image,
        heldImage: (ref) => _images[ref],
        cwd: widget.session?.path,
        live: live,
        waiting: waiting,
        fullCards: _settings!.fullCards,
        showImages: _settings!.showImages,
        onShowSteps: _showSteps,
        onShowTurn: _showTurn,
        onOpenAgent: _openAgent,
        onOpenSession: widget.onOpenSession,
        sessions: widget.sessionNames,
        child: SearchMarks(
          query: _search == null || _hit == null ? null : _hitWords,
          current: _hit,
          anchor: _anchors[side],
          child: FollowList(
            controller: side == 0 ? _chat : _steps,
            items: side == 0 ? _chatItems : _stepItems ??= [for (final t in _tr.turns) ...stepItems(_tr, t)],
            epoch: handle.epoch,
            start: handle.windowed ? _hit : null,
            top: top,
            bottom: bottom,
            side: side == 0 ? ChatSize.side : ChatSize.stepsSide,
            header: header,
            footer: footer,
            onNearTop: () => _nearTop(side),
            onNearBottom: () => _nearBottom(side),
            arrive: _shownAgain != side,
          ),
        ),
      );
    }
    return _Side(key: key, shown: shown, ticks: _ticks, now: _store!.now, child: child!);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final keyboard = _searchKeyboard ? 0.0 : MediaQuery.viewInsetsOf(context).bottom;
    final reduce = MediaQuery.disableAnimationsOf(context);
    _open.duration = _sliderShown.duration = reduce ? Duration.zero : ChatSize.inputMotion;
    _sheetShown.duration = reduce ? Duration.zero : ModelSize.sheetMotion;
    final session = widget.session;
    final handle = widget.handle;
    final searching = _search != null;
    final actions = widget.recordActions;
    final recordMenu = widget.record && actions != null && (handle.searchable || actions.isNotEmpty);

    // A session launched from the phone waits for its agent (ADR-0068 §3).
    // For a Pi session without a readable conversation, show its status.
    final launching = !widget.record && session?.launching != null;
    final pi = _agent == AgentKind.pi;
    final stateOnly = !widget.record && !launching && session?.agent == AgentKind.pi && handle.error != null;
    final gone = handle.error != null && !launching && !stateOnly;
    final noAgent = !widget.record && session != null && session.agent == null && _tr.isEmpty && !launching;
    final spawnOpen = _spawnState == _Panel.open && _spawn != null && session != null && !gone;
    final promptOpen = _panelState == _Panel.open && session != null && !gone;
    final panelOpen = spawnOpen || promptOpen;
    _panelShown = promptOpen && !spawnOpen;
    final agentState = _agentState;
    final running = !widget.record && agentState == SessionState.running;
    final waiting = agentState == SessionState.waiting;
    final composing = !widget.record && !gone && !noAgent && !launching && !stateOnly && !panelOpen && !searching;
    final menuOpen = _menu && composing;
    // Claude's suggested prompt (ADR-0119): the placeholder while it is idle
    // and nothing is being sent, switched or attached.
    final suggestion = composing && !running && !waiting && !_sending && !_switch.busy ? handle.suggestion : '';
    final live = widget.live && !handle.state.ended;
    _ticking(live);

    // The input rests above the gesture bar until the keyboard comes up under
    // it, then rides on the keyboard: no step at either end of its motion.
    // The bar's height is viewPadding's, which the keyboard does not eat.
    final bar = math.max(MediaQuery.viewPaddingOf(context).bottom, pad.bottom);
    final base = math.max(keyboard + ChatSize.panelInset, bar + ChatSize.inputBottom);
    final laterChip = _panelState == _Panel.later && session != null;
    final goneChip = _panelState == _Panel.gone;
    final spawnLater = _spawnState == _Panel.later && _spawn != null && session != null;
    final spawnGone = _spawnState == _Panel.gone && _spawnEnd != null;
    final others = widget.record ? const <SessionView>[] : widget.others;
    final notice = composing ? _notice : null;
    final switchWords = composing ? _switchWords(l, _agentName(l, widget.agent ?? session?.agent)) : null;
    // OpenCode's TUI holds a selection its session lacks; it can be adopted
    // here, as in the terminal (ADR-0080).
    final conflict = composing && switchWords == null && !running ? handle.modelConflict : null;
    final foldedSide = _foldedSideFor(
      context,
      suggestion.isNotEmpty ? suggestion : _placeholderFor(l, _agentName(l, widget.agent ?? session?.agent)),
    );
    final picking = _picker != _Picker.none;
    // While the agent works, words steer it when its process takes the
    // chords; the TUI's own queue shows above the input (ADR-0098).
    final steer = handle.steer;
    final canSteer = running && steer == Steer.ready;
    final queue = composing && !picking ? handle.queue : const ChatQueue();
    final tray = queue.items.isNotEmpty;
    final (hasWords, hasFiles) = _held;
    // The quick shell (ADR-0134, §18): its panel over the input, the capsule
    // while it is closed, the completion list while a command is typed.
    final shell = composing ? _shell : null;
    final shellRuns = shell?.runs ?? const <ShellRun>[];
    final shellPanel = _shellOpen && shellRuns.isNotEmpty;
    final (shellChip, shellMore) = shellPanel || picking ? (null, 0) : _shellChipOf(shellRuns);
    final shellOffer = _cmd && shell != null && !picking && !_shellShut && _focus.hasFocus
        ? ShellOffer(
            history: _shellDone.history,
            commands: _shellDone.commands,
            files: _shellFiles.files,
            typed: _shellTyped,
            envServe: _shellDone.env == 'serve',
          )
        : null;
    final shellPop = shellOffer != null && !shellOffer.isEmpty;
    final shellOfferRequest = _shellAsks;
    final shellDir = shell?.dir ?? '';
    // In command mode nothing is being sent: the row says nothing of it.
    final String? steerWords = _cmd || !composing || !running || !(hasWords || hasFiles)
        ? null
        : canSteer
        ? (hasFiles ? l.chatSteerNoAttachments : null)
        : switch (steer) {
            Steer.setup => l.chatSteerSetup,
            Steer.restart => l.chatSteerRestart,
            _ => l.chatSteerLater,
          };
    // The open menu stands over the row above the input: the row steps aside
    // but keeps its room, so the conversation stays where it was.
    final capsuleRow =
        composing &&
        (laterChip ||
            goneChip ||
            spawnLater ||
            spawnGone ||
            notice != null ||
            steerWords != null ||
            switchWords != null ||
            conflict != null ||
            shellChip != null ||
            others.isNotEmpty);
    final capsules = capsuleRow && !menuOpen && !picking && !shellPanel && !shellPop;
    final aboveComposer = base + _composer + (tray ? TraySize.gap + _tray : 0) + ChatSize.capsuleGap;
    // The panel stands over the gesture bar, or the keyboard while another
    // answer is typed; its top stays under the top controls (§6.1).
    final panelBottom = math.max(keyboard, bar) + ChatSize.panelInset;
    final panelTop = pad.top + Floating.top + Floating.control + Floating.gap;
    final double floor;
    if (panelOpen) {
      floor = panelBottom + _panel;
    } else if (searching) {
      floor = base + SearchSize.capsule;
    } else if (composing) {
      floor = aboveComposer - ChatSize.capsuleGap + (capsuleRow ? ChatSize.capsuleGap + ChatSize.capsule : 0);
    } else {
      floor = pad.bottom;
    }
    // The search's field stands where the title was, a little lower: the
    // first line clears it (§5.7).
    final contentTop = pad.top + ChatSize.contentTop + (searching ? 6 : 0);
    final contentBottom = floor + ChatSize.restBelow;

    final follow = _side == 0 ? _chat : _steps;
    final agentName = _agentName(l, widget.agent ?? session?.agent);
    final agentModel = _now;
    final levels = _claude
        ? claudeCatalog.efforts
        : (agentModel.id == null ? const <String>[] : _catalog.effortsOf(agentModel.id!));
    final shownName = agentModel.shownWithPlanner(_catalog);
    final modelWordsNow = shownName == null && agentModel.effort == null
        ? null
        : modelWords(l, shownName, agentModel.effort, ultracode: agentModel.ultracode, speed: agentModel.speed);

    final listsWere = _listsUp;
    _listsUp = false;
    Widget content;
    if (launching) {
      final who = _agentName(l, session!.launching);
      final mark = AgentMark(session.launching, size: 28, color: t.color.textSecondary);
      content = _StateNotice(
        icon: session.stalled ? mark : _ringed(mark, t.color.textMuted),
        title: session.stalled ? l.chatStalledTitle(who) : l.chatStarting(who),
        body: session.stalled ? l.chatStalledDesc : l.chatStartingDesc(who),
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (stateOnly) {
      final who = _agentName(l, session!.agent);
      final mark = AgentMark(session.agent, size: 28, color: t.color.textSecondary);
      content = _StateNotice(
        icon: running ? _ringed(mark, t.color.text) : mark,
        title: switch (session.state) {
          _ when !session.stateKnown => l.chatStateUnknown(who),
          SessionState.running => l.chatStateRunning(who),
          SessionState.waiting => l.chatStateWaiting(who),
          SessionState.idle => l.chatStateIdle(who),
          SessionState.error => l.chatStateError(who),
          _ => l.chatStateUnknown(who),
        },
        body: l.chatStateOnlyDesc(who),
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (gone) {
      content = _StateNotice(
        icon: Transform.rotate(
          angle: math.pi,
          child: PhIconView(PhIcon.info, size: 28, color: t.color.textSecondary),
        ),
        title: l.chatGoneTitle,
        body: l.chatGoneDesc,
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (noAgent) {
      content = _StateNotice(
        icon: PhIconView(PhIcon.squareTerminal, size: 28, color: t.color.textSecondary),
        title: l.chatNoAgentTitle,
        body: l.chatNoAgentDesc,
        top: contentTop,
        bottom: contentBottom,
      );
    } else if (_tr.isEmpty && !handle.hasOlder && handle.opening) {
      // The first rows are on their way: not the empty conversation's mark,
      // which would show for a moment and give way to them (§5.6).
      content = const SizedBox.expand();
    } else if (_tr.isEmpty && !handle.hasOlder) {
      content = Padding(
        padding: EdgeInsets.only(top: contentTop, bottom: contentBottom),
        child: Center(
          child: Semantics(
            label: l.chatEmptyMark(agentName),
            child: AgentMark(widget.agent ?? session?.agent ?? AgentKind.other, size: 48, color: t.color.textMuted),
          ),
        ),
      );
    } else {
      // Its room stays while there is more above: what is laid out above
      // the screen does not move the content under the finger (§5.2).
      final loading = handle.hasOlder || handle.loadingOlder
          ? _OlderRow(
              loading: handle.loadingOlder,
              failed: handle.olderError != null && !handle.loadingOlder,
              onRetry: handle.loadOlder,
            )
          : null;
      if (!listsWere) {
        _chat.hold();
        _steps.hold();
      }
      _listsUp = true;
      _blank = !_listOf(_painted).placed;
      // Under a stretch around a hit, the rows after it still to come (§5.7).
      final newer = handle.windowed
          ? _OlderRow(
              newer: true,
              loading: handle.loadingNewer,
              failed: handle.newerError != null && !handle.loadingNewer,
              onRetry: handle.loadNewer,
            )
          : null;
      content = IndexedStack(
        index: _blank ? null : _painted,
        sizing: StackFit.expand,
        children: [
          for (final side in const [0, 1])
            _sideView(
              side,
              top: contentTop,
              bottom: contentBottom,
              header: loading,
              footer: newer,
              live: live,
              waiting: waiting,
            ),
        ],
      );
    }

    // While the bar is out of it, the input stands over the picker's layer:
    // what comes back on the pane is on it, not blurred under it (§5.4).
    final composerOver =
        _picker == _Picker.slider || (_picker == _Picker.none && !_sliderShown.isDismissed && _sheetShown.isDismissed);
    final composer = !composing
        ? null
        : AnimatedBuilder(
            key: const ValueKey('composer'),
            animation: _open,
            builder: (context, child) {
              // Wider as it opens (§5.4), with its height.
              final side = lerpDouble(foldedSide, Floating.gap, _open.value)!;
              return Positioned(left: side, right: side, bottom: base, child: child!);
            },
            // The picker stands in its place: it fades and stays,
            // with its focus and the keyboard.
            child: IgnorePointer(
              ignoring: picking,
              child: _Measure(
                onSize: (s) {
                  if ((s.height - _composer).abs() > .5) setState(() => _composer = s.height);
                },
                child: ValueListenableBuilder(
                  valueListenable: handle.attachments,
                  builder: (context, attachments, _) => Composer(
                    controller: _input,
                    focusNode: _focus,
                    open: _open,
                    hidden: _hiding,
                    under: _barOut,
                    placeholder: _cmd
                        ? (shellDir.isEmpty
                              ? l.chatShellPlaceholderAgent
                              : l.chatShellPlaceholder(TextSafe.middlePath(homePath(shellDir), 32)))
                        : attachments.isNotEmpty && (_agent?.attachmentsNeedText ?? false)
                        ? l.chatAttachNeedText(agentName)
                        : (suggestion.isNotEmpty && attachments.isEmpty ? suggestion : _placeholderFor(l, agentName)),
                    command: _cmd,
                    onRun: _runCommand,
                    onCommandLeave: _leaveCommand,
                    commandHint: l.chatShellHint(agentName),
                    onEdit: _userEdit,
                    canPasteCommand: () => _canCommand,
                    onResults: shellRuns.isNotEmpty && !shellPanel ? _openShell : null,
                    resultsCount: shellRuns.length,
                    onFill: suggestion.isEmpty || attachments.isNotEmpty || picking ? null : () => _fill(suggestion),
                    fillLabel: l.chatFillLabel(agentName),
                    running: running,
                    model: modelWordsNow,
                    gauge: gaugeAt(levels, agentModel.effort),
                    onModel: _hasPicker ? _openPicker : null,
                    switching: _switch.busy,
                    onSend: _send,
                    messageBlocked: _messageBlocked,
                    steer: canSteer,
                    steerNow: _agent?.steerNow ?? false,
                    mode: _modeWords(l),
                    onAfterTurn: canSteer && (_agent?.chatSteerTurn ?? false) ? _sendAfterTurn : null,
                    onInterrupt: pi ? null : _composerInterrupt,
                    attachments: attachments,
                    sending: _sending,
                    onAttach: (_agent?.chatAttachments ?? false) ? _openMenu : null,
                    attachNeedsText: _agent?.attachmentsNeedText ?? false,
                    onRemove: handle.attachments.remove,
                    onRetry: handle.attachments.retry,
                    onFieldTap: () {
                      _keyboardWanted = true;
                      _syncOpen();
                    },
                  ),
                ),
              ),
            ),
          );

    // Searching, the page is solid under the field and fades just below it:
    // no words show between the field and "取消".
    final fieldBottom = pad.top + Floating.top + Floating.control + 6 + SearchSize.field;
    final fadeHeight = searching ? fieldBottom + 14 : pad.top + ChatSize.fade;
    final solid = (searching ? fieldBottom + 2 : pad.top + ChatSize.fade * .42) / fadeHeight;

    return PopScope(
      canPop: !menuOpen && !picking && !_sessionMenu && !searching && !shellPanel,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop) return;
        if (_sessionMenu) return _closeSessionMenu();
        // The keyboard goes first, then the search (§5.7).
        if (searching) return _searchFocus.hasFocus ? _searchFocus.unfocus() : _endSearch();
        switch (_picker) {
          case _Picker.slider:
            _closeSlider();
          case _Picker.sheet:
            // The model search's keyboard goes first (ADR-0081).
            if (_modelSearchFocus.hasFocus) return _modelSearchFocus.unfocus();
            _closeSheet();
          case _Picker.none:
            // The menu goes first, then the quick shell's panel (§18.2).
            if (!menuOpen && shellPanel) return _closeShell();
            _closeMenu();
        }
      },
      child: GlassPage(
        child: BackdropGroup(
          child: Stack(
            children: [
              Positioned.fill(child: content),
              Positioned(
                top: 0,
                left: 0,
                right: 0,
                height: fadeHeight,
                child: IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [
                          t.page.withValues(alpha: .97),
                          t.page.withValues(alpha: .97),
                          t.page.withValues(alpha: 0),
                        ],
                        stops: [0, solid, 1],
                      ),
                    ),
                  ),
                ),
              ),
              if (!searching)
                Positioned(
                  top: pad.top + ChatSize.subtitleTop,
                  left: ChatSize.subtitleSide,
                  right: ChatSize.subtitleSide,
                  child: Text(
                    widget.subtitle,
                    textAlign: TextAlign.center,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: t.caption.copyWith(color: t.color.textSecondary),
                  ),
                )
              else
                // The search's field in the title's place (§5.7).
                Positioned(
                  key: const ValueKey('search field'),
                  top: pad.top + Floating.top + Floating.control + 6,
                  left: Floating.gap,
                  right: Floating.gap - 4,
                  child: SearchRow(
                    controller: _searchText,
                    focusNode: _searchFocus,
                    hint: l.chatSearchHint,
                    onCancel: _endSearch,
                    onSubmitted: _submitSearch,
                  ),
                ),
              Positioned(top: pad.top + Floating.top, left: Floating.gap, child: const GlassBackButton()),
              if (!gone && !noAgent && !launching && !stateOnly)
                Positioned(
                  top: pad.top + Floating.top,
                  left: 0,
                  right: 0,
                  child: Center(
                    child: SizedBox(
                      width: ChatSize.toggleWidth,
                      child: GlassTabs(
                        count: 2,
                        height: Floating.control,
                        drive: _drive,
                        initial: _side,
                        onChanged: _show,
                        semanticLabels: [l.chatToggleChat, l.chatToggleSteps],
                        itemBuilder: (context, i, on) => Center(
                          child: Text(
                            i == 0 ? l.chatToggleChat : l.chatToggleSteps,
                            style: t.body.copyWith(
                              fontSize: 14.5,
                              fontWeight: on ? FontWeight.w600 : FontWeight.w400,
                              color: on ? t.color.text : t.color.textSecondary,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              if (!widget.record || recordMenu)
                Positioned(
                  top: pad.top + Floating.top,
                  right: Floating.gap,
                  // While the menu is out, it is this glass, grown.
                  child: ExcludeSemantics(
                    excluding: _sessionMenuShown,
                    child: Semantics(
                      button: true,
                      label: l.chatMenu,
                      child: Pressable(
                        onTap: _openSessionMenu,
                        builder: (context, lift) => _sessionMenuShown
                            ? const SizedBox.square(dimension: Floating.control)
                            : Glass(
                                radius: Floating.control / 2,
                                lift: lift,
                                child: const SizedBox.square(
                                  dimension: Floating.control,
                                  child: Center(child: PhIconView(PhIcon.ellipsis, size: 20)),
                                ),
                              ),
                      ),
                    ),
                  ),
                ),
              if (gone || noAgent)
                Positioned(
                  left: 0,
                  right: 0,
                  bottom: pad.bottom + ChatSize.inputBottom,
                  child: Center(child: _OutlineButton(l.chatGoneBack, onTap: () => Navigator.of(context).maybePop())),
                ),
              if (launching && session!.stalled)
                Positioned(
                  left: 0,
                  right: 0,
                  bottom: pad.bottom + ChatSize.inputBottom,
                  child: Center(
                    child: _OutlineButton(
                      l.chatCloseSession,
                      danger: true,
                      onTap: () => closeSession(context, session.id),
                    ),
                  ),
                ),
              ListenableBuilder(
                listenable: follow,
                builder: (context, _) {
                  // A stretch around a hit is never the newest line: the
                  // button stays while it shows (§5.7).
                  if ((follow.following && !handle.windowed) ||
                      gone ||
                      noAgent ||
                      _tr.isEmpty ||
                      menuOpen ||
                      shellPanel ||
                      shellPop) {
                    return const SizedBox.shrink();
                  }
                  final bottom = panelOpen
                      ? floor + ChatSize.gap
                      : searching
                      ? base + SearchSize.capsule + ChatSize.capsuleGap
                      : composing
                      ? aboveComposer + (capsules ? ChatSize.capsule + ChatSize.capsuleGap : 0) + 2
                      : pad.bottom + ChatSize.inputBottom;
                  // What lies below still grows: the line it stands in for turns.
                  final turn = _tr.turns.lastOrNull;
                  final working = live && turn != null && !turn.ended && !waiting;
                  return Positioned(
                    left: 0,
                    right: 0,
                    // The glass, not its wider touch target, stands where a capsule would.
                    bottom: bottom - (ToLatestButton.box - ChatSize.capsule) / 2,
                    child: Center(
                      child: ToLatestButton(onTap: _toLatest, working: working),
                    ),
                  );
                },
              ),
              if (capsules)
                Positioned(
                  key: const ValueKey('capsules'),
                  left: Floating.gap,
                  right: Floating.gap,
                  bottom: aboveComposer,
                  child: Row(
                    children: [
                      Expanded(
                        child: Align(
                          alignment: Alignment.centerLeft,
                          // The prompt's capsules center themselves in what
                          // they are given: give them their own width.
                          child: spawnGone
                              ? IntrinsicWidth(child: SpawnEndChip(_spawnEnd!))
                              : spawnLater
                              ? IntrinsicWidth(
                                  child: SpawnLaterChip(onTap: () => setState(() => _spawnState = _Panel.open)),
                                )
                              : goneChip
                              ? const IntrinsicWidth(child: PromptGoneChip())
                              : notice != null
                              ? Capsule(
                                  label: notice,
                                  child: Text(
                                    notice,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: t.callout.copyWith(fontSize: 13, color: t.color.text),
                                  ),
                                )
                              : steerWords != null
                              ? Capsule(
                                  label: steerWords,
                                  child: Text(
                                    steerWords,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: t.callout.copyWith(fontSize: 13, color: t.color.text),
                                  ),
                                )
                              : switchWords != null
                              ? Capsule(
                                  label: switchWords,
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      if (_switch.busy) ...[
                                        Spinner(size: 12, color: t.color.textSecondary),
                                        const SizedBox(width: 8),
                                      ],
                                      Flexible(
                                        child: Text(
                                          switchWords,
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                          style: t.callout.copyWith(
                                            fontSize: 13,
                                            color: _switch.busy ? t.color.textSecondary : t.color.text,
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                )
                              : conflict != null
                              ? _ConflictCapsule(
                                  conflict: conflict,
                                  onTap: () => unawaited(_switch.run([conflict.adopt])),
                                )
                              : laterChip
                              ? IntrinsicWidth(
                                  child: PromptLaterChip(
                                    sessionId: session.id,
                                    onTap: () => setState(() => _panelState = _Panel.open),
                                  ),
                                )
                              : shellChip != null
                              ? ShellChip(
                                  run: shellChip,
                                  more: shellMore,
                                  onTap: () => _openShell(shellChip.key),
                                  onDismiss: shellChip.ended
                                      ? () => shell?.see([
                                          for (final r in shellRuns)
                                            if (r.ended) r.key,
                                        ])
                                      : null,
                                )
                              : const SizedBox.shrink(),
                        ),
                      ),
                      if (others.isNotEmpty) ...[
                        const SizedBox(width: 8),
                        OthersWaitingCapsule(
                          count: others.length,
                          onTap: () => widget.onOpenOther?.call(others.first.id),
                        ),
                      ],
                    ],
                  ),
                ),
              if (tray)
                AnimatedBuilder(
                  key: const ValueKey('queue'),
                  animation: _open,
                  builder: (context, child) {
                    // As wide as the input, with it (DESIGN-mobile §5.4).
                    final side = lerpDouble(foldedSide, Floating.gap, _open.value)!;
                    return Positioned(left: side, right: side, bottom: base + _composer + TraySize.gap, child: child!);
                  },
                  child: _Measure(
                    onSize: (s) {
                      if ((s.height - _tray).abs() > .5) setState(() => _tray = s.height);
                    },
                    child: QueueTray(
                      queue: queue,
                      labels: _agent?.chatSteerTurn ?? false,
                      busy: _queueBusy,
                      onSendNow: _sendNow,
                      onWithdraw: _withdraw,
                    ),
                  ),
                ),
              if (composer != null && !composerOver) composer,
              // Over the input, as wide; taps beside it reach the
              // conversation (§18.2).
              if (shellPanel)
                Positioned(
                  key: const ValueKey('shell panel'),
                  left: Floating.gap,
                  right: Floating.gap,
                  top: panelTop,
                  bottom: aboveComposer,
                  child: Align(
                    alignment: Alignment.bottomCenter,
                    child: ShellPanel(
                      shell: shell!,
                      shown: _shellShown,
                      agentName: agentName,
                      outputMost: MediaQuery.sizeOf(context).height * ShellSize.outputShare,
                      onShow: (key) {
                        _shell?.see([key]);
                        setState(() => _shellShown = key);
                      },
                      onClose: _closeShell,
                      onRerun: _rerun,
                      onForward: _forwardShell,
                    ),
                  ),
                ),
              if (shellPop)
                Positioned(
                  key: const ValueKey('shell completions'),
                  left: Floating.gap,
                  right: Floating.gap,
                  bottom: aboveComposer,
                  child: ShellCompletions(
                    offer: shellOffer,
                    onPick: (pick) {
                      if (shellOfferRequest == _shellAsks && !_shellShut) _pickShell(pick);
                    },
                  ),
                ),
              // The capsule that steps through the hits, in the input's place;
              // it gives way to the panel as the input does (§5.7).
              if (searching && !panelOpen)
                Positioned(
                  key: const ValueKey('search capsule'),
                  left: Floating.gap,
                  right: Floating.gap,
                  bottom: base,
                  child: SearchCapsule(search: _search!, onOlder: _older, onNewer: _newer, onList: _openSearchList),
                ),
              if (menuOpen)
                Positioned.fill(
                  key: const ValueKey('menu barrier'),
                  child: Semantics(
                    button: true,
                    label: l.chatAttachClose,
                    child: GestureDetector(behavior: HitTestBehavior.opaque, onTap: _closeMenu),
                  ),
                ),
              if (composing)
                AnimatedBuilder(
                  key: const ValueKey('attach menu'),
                  animation: _open,
                  builder: (context, child) {
                    final side = lerpDouble(foldedSide, Floating.gap, _open.value)!;
                    return Positioned(
                      left: side,
                      bottom: base,
                      width: (MediaQuery.sizeOf(context).width - side * 2) * AttachSize.menuShare,
                      child: child!,
                    );
                  },
                  child: ValueListenableBuilder(
                    valueListenable: handle.attachments,
                    builder: (context, attachments, _) => AttachMenu(
                      open: menuOpen,
                      full: attachments.length >= Attachments.max,
                      origin: (
                        left: ChatSize.inputPadding,
                        bottom: (ChatSize.input - ChatSize.inputButton) / 2,
                        size: ChatSize.inputButton,
                      ),
                      onPick: _pick,
                    ),
                  ),
                ),
              if (panelOpen)
                Positioned(
                  key: const ValueKey('panel'),
                  left: Floating.gap,
                  right: Floating.gap,
                  top: panelTop,
                  bottom: panelBottom,
                  // Taps beside the panel reach the conversation under it.
                  child: Align(
                    alignment: Alignment.bottomCenter,
                    child: _Measure(
                      onSize: (s) {
                        if ((s.height - _panel).abs() > .5) setState(() => _panel = s.height);
                      },
                      child: spawnOpen
                          ? SpawnPanel(
                              card: _spawn!,
                              preselect: _preselectSpent ? null : widget.spawnPreselect,
                              onLater: () => setState(() => _spawnState = _Panel.later),
                            )
                          : PromptPanel(
                              sessionId: session.id,
                              switchTarget: _switch.busy ? (_switchTarget(l) ?? '') : null,
                              preselect: _preselectSpent ? null : widget.preselect,
                              onLater: _onLater,
                              onEnd: _onEnd,
                            ),
                    ),
                  ),
                ),
              if (picking || !_sliderShown.isDismissed || !_sheetShown.isDismissed)
                Positioned.fill(
                  key: const ValueKey('picker'),
                  child: BackdropGroup(
                    child: AnimatedBuilder(
                      animation: Listenable.merge([_sliderShown, _sheetShown, _open]),
                      builder: (context, _) =>
                          _pickerLayer(context, base: base, agent: agentName, foldedSide: foldedSide),
                    ),
                  ),
                ),
              if (composer != null && composerOver) composer,
              // Over everything, the panel too: it grows out of the "…".
              if (_sessionMenu)
                Positioned.fill(
                  key: const ValueKey('session menu barrier'),
                  child: Semantics(
                    button: true,
                    label: l.chatMenuClose,
                    child: GestureDetector(behavior: HitTestBehavior.opaque, onTap: _closeSessionMenu),
                  ),
                ),
              if (recordMenu)
                Positioned(
                  key: const ValueKey('record menu'),
                  top: pad.top + Floating.top,
                  left: Floating.gap + Floating.control + Floating.gap,
                  right: Floating.gap,
                  child: _recordMenuPane(actions),
                ),
              if (!widget.record && session != null)
                Positioned(
                  key: const ValueKey('session menu'),
                  // It covers the switch whole, none of it peeking out at
                  // its edge, and leaves the back button.
                  top: pad.top + Floating.top,
                  left: Floating.gap + Floating.control + Floating.gap,
                  right: Floating.gap,
                  child: _sessionMenuPane(session),
                ),
            ],
          ),
        ),
      ),
    );
  }

  /// The effort bar over a veil of the page, with its title; the sheet over
  /// the scrim, and its list (§5.4, canvas J3, J4).
  Widget _pickerLayer(BuildContext context, {required double base, required String agent, required double foldedSide}) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final size = MediaQuery.sizeOf(context);
    final s = _sliderIn.value, h = _sheetIn.value;
    final slider = _picker == _Picker.slider, sheet = _picker == _Picker.sheet;
    final busy = _running ? l.modelHintBusy(agent) : null;
    final levels = _catalog.effortsOf(_picked.model ?? _now.id ?? '');
    final title = _sliderTitle(l, levels);
    // Up and in. Not by an Opacity over the glass, which would take its
    // material away until the end (Glass.fade): what fades is given v.
    Widget rising(double v, Widget child, {double scale = 1}) => Transform.translate(
      offset: Offset(0, 10 * (1 - v)),
      child: scale == 1 ? child : Transform.scale(scale: scale + (1 - scale) * v, child: child),
    );
    // The input's glass, in the bar's box: where the bar's glass sets out.
    final inputSide = lerpDouble(foldedSide, Floating.gap, _open.value)!;
    final input = Rect.fromLTWH(
      inputSide - ModelSize.barSide,
      ModelSize.bar - _composer,
      size.width - inputSide * 2,
      _composer,
    );
    final inputRadius = lerpDouble(ChatSize.input / 2, ChatSize.inputOpenRadius, _open.value)!;
    // Over the model row; the search's keyboard lifts it over the keyboard
    // (ADR-0081).
    final keyboard = sheet && _listOpen ? MediaQuery.viewInsetsOf(context).bottom : 0.0;
    final listBottom = math.max(
      ModelSize.sheetInset + _sheet - ModelSheet.rowTop(busy: busy != null) + 8,
      keyboard + 8,
    );
    final listMost = size.height - MediaQuery.paddingOf(context).top - Floating.top - listBottom;
    // agy's Orchestrator: its two roles in the sheet, each with a list over its row.
    final roleOptions = _catalog.roles;
    final roleSources = _picked.model == chatOrchestratorModel && roleOptions != null
        ? [
            (l.modelPlanner, roleOptions.planners, _picked.planner),
            (l.modelExecutor, roleOptions.executors, _picked.executor),
          ]
        : const <(String, List<ModelOption>, ModelRole?)>[];
    // Codex: the speeds of the model picked (ADR-0103); live catalogs have none.
    final speeds = _claude || (_agent?.liveModels ?? false)
        ? const <String>[]
        : codexSpeeds(_catalog.models.where((m) => m.id == (_picked.model ?? _now.id)).firstOrNull?.tiers ?? const []);
    final sheetRoles = [
      for (final (i, (label, options, role)) in roleSources.indexed)
        SheetRole(
          label: label,
          name: options.where((m) => m.id == role?.id).firstOrNull?.name ?? role?.id ?? '',
          levels: options.where((m) => m.id == role?.id).firstOrNull?.efforts ?? const [],
          level: role?.effort,
          open: _roleList == i,
          onList: () => _toggleRole(i),
          onLevel: (e) => _pickRoleLevel(i, e),
        ),
    ];
    final roleShown = sheetRoles.isEmpty ? null : math.min(_roleListLast, sheetRoles.length - 1);
    final roleListBottom = roleShown == null
        ? 0.0
        : ModelSize.sheetInset +
              _sheet -
              ModelSheet.roleTop(busy: busy != null, roles: sheetRoles, index: roleShown) +
              8;
    return Stack(
      children: [
        if (s > 0) ...[
          Positioned.fill(
            child: Semantics(
              button: true,
              label: l.modelCollapse,
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTap: _closeSlider,
                child: ColoredBox(color: t.page.withValues(alpha: .8 * s)),
              ),
            ),
          ),
          Positioned(
            left: ModelSize.barSide,
            right: ModelSize.barSide,
            bottom: base + ModelSize.titleAbove,
            child: IgnorePointer(
              ignoring: !slider,
              child: rising(
                s,
                Center(
                  child: Opacity(
                    opacity: s,
                    child: SliderTitle(big: title.big, small: title.small, hint: _hint(l, agent), onTap: _openSheet),
                  ),
                ),
              ),
            ),
          ),
          Positioned(
            left: ModelSize.barSide,
            right: ModelSize.barSide,
            bottom: base,
            child: IgnorePointer(
              ignoring: !slider,
              // Out of the input's own glass (§5.4): one pane changes place,
              // size and corners, and what is on it comes in after; back, it
              // goes first and the pane turns into the input again.
              child: EffortSlider(
                levels: levels,
                picked: _picked.effort,
                auto: _catalog.auto,
                enabled: busy == null,
                glass: Rect.lerp(input, Offset.zero & Size(size.width - ModelSize.barSide * 2, ModelSize.bar), s),
                glassRadius: lerpDouble(inputRadius, ModelSize.bar / 2, s),
                content: const Interval(.3, 1).transform(s),
                onPick: (e) => setState(() => _picked = _picked.copyWith(effort: e)),
              ),
            ),
          ),
        ],
        if (h > 0) ...[
          Positioned.fill(
            child: Semantics(
              button: true,
              label: l.modelCollapse,
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTap: _closeSheet,
                child: ColoredBox(color: t.color.scrim.withValues(alpha: t.color.scrim.a * h)),
              ),
            ),
          ),
          Positioned(
            left: ModelSize.sheetInset,
            right: ModelSize.sheetInset,
            bottom: ModelSize.sheetInset,
            child: IgnorePointer(
              ignoring: !sheet,
              child: FractionalTranslation(
                translation: Offset(0, 1.1 * (1 - h)),
                child: _Measure(
                  onSize: (s) {
                    if ((s.height - _sheet).abs() > .5) setState(() => _sheet = s.height);
                  },
                  child: ModelSheet(
                    claude: _claude,
                    note: _claude
                        ? l.modelNoteClaude
                        : sheetRoles.isNotEmpty
                        ? l.modelRolesNote
                        : speeds.isNotEmpty
                        ? l.modelNoteSpeed(agent)
                        : l.modelNoteSession(agent),
                    roles: sheetRoles,
                    modelName: _pickName(l) ?? '',
                    ultracode: _picked.ultracode,
                    listOpen: _listOpen,
                    busy: busy,
                    onList: _toggleList,
                    onUltracode: (v) => setState(() => _picked = _picked.copyWith(ultracode: v)),
                    fast: _picked.fast,
                    onFast: (v) => setState(() => _picked = _picked.copyWith(fast: v)),
                    speeds: speeds,
                    speed: _picked.speed,
                    onSpeed: (v) => setState(() => _picked = _picked.copyWith(speed: v)),
                    onDone: () => _closeSheet(done: true),
                  ),
                ),
              ),
            ),
          ),
          Positioned(
            right: ModelSize.listRight,
            bottom: listBottom,
            width: ModelSize.listWidth,
            child: IgnorePointer(
              ignoring: !(sheet && _listOpen),
              // It grows out of the row (ModelList.open); its glass is never
              // faded.
              child: TweenAnimationBuilder<double>(
                tween: Tween(end: sheet && _listOpen ? 1 : 0),
                duration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : ModelSize.listMotion,
                builder: (context, v, child) => ConstrainedBox(
                  constraints: BoxConstraints(maxHeight: math.max(ModelSize.listRow * 2, listMost)),
                  child: ModelList(
                    catalog: _catalog,
                    claude: _claude,
                    picked: _picked.model,
                    onPick: _pickModel,
                    search: _modelSearch,
                    searchFocus: _modelSearchFocus,
                    open: v,
                  ),
                ),
              ),
            ),
          ),
          if (roleShown != null)
            Positioned(
              right: ModelSize.listRight,
              bottom: roleListBottom,
              width: ModelSize.listWidth,
              child: IgnorePointer(
                ignoring: !(sheet && _roleList != null),
                child: TweenAnimationBuilder<double>(
                  tween: Tween(end: sheet && _roleList != null ? 1 : 0),
                  duration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : ModelSize.listMotion,
                  builder: (context, v, child) => ConstrainedBox(
                    constraints: BoxConstraints(
                      maxHeight: math.max(
                        ModelSize.listRow * 2,
                        size.height - MediaQuery.paddingOf(context).top - Floating.top - roleListBottom,
                      ),
                    ),
                    child: ModelList(
                      catalog: ModelCatalog(models: roleSources[roleShown].$2),
                      claude: false,
                      picked: roleSources[roleShown].$3?.id,
                      onPick: (m) => _pickRole(roleShown, m),
                      open: v,
                    ),
                  ),
                ),
              ),
            ),
        ],
      ],
    );
  }

  /// How far the short input stands from the sides (Composer.foldedSide),
  /// measured again only when what it measures changes: while the keyboard
  /// moves the page builds every frame.
  double _foldedSideFor(BuildContext context, String placeholder) {
    final key = (placeholder, MediaQuery.sizeOf(context).width, MediaQuery.textScalerOf(context));
    if (key != _foldedFor) {
      _foldedFor = key;
      _foldedSide = Composer.foldedSide(context, placeholder: placeholder, width: key.$2);
    }
    return _foldedSide;
  }

  static String _agentName(L10n l, AgentKind? k) => agentName(l, k);
}

/// A value worked out from others, told when they change.
class _Derived implements ValueListenable<double> {
  _Derived(this._of, this._from);
  final double Function() _of;
  final Listenable _from;

  @override
  double get value => _of();

  @override
  void addListener(VoidCallback listener) => _from.addListener(listener);

  @override
  void removeListener(VoidCallback listener) => _from.removeListener(listener);
}

/// Whole seconds: the timers show no finer.
DateTime _second(DateTime at) => at.subtract(Duration(milliseconds: at.millisecond, microseconds: at.microsecond));

/// Tells the timers that a second went by.
class _Ticks extends ChangeNotifier {
  void tick() => notifyListeners();
}

/// A side of the switch, under the time its timers count to. Apart from the
/// page, which is built every frame while the keyboard moves: the time is
/// read again when the side is built or a second went by, and stands still
/// while the side is hidden.
/// The row above the oldest line while there is more above it: the same
/// height whether or not earlier rows are on their way. Turning while they
/// are; empty while they are not, so nothing says it loads when it does not;
/// a tap to try again when the last page did not come.
class _OlderRow extends StatelessWidget {
  const _OlderRow({required this.loading, required this.failed, required this.onRetry, this.newer = false});
  final bool loading, failed;
  final VoidCallback onRetry;

  /// Under a stretch around a hit: the newer rows (§5.7).
  final bool newer;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final style = t.callout.copyWith(fontSize: 13, color: t.color.textMuted);
    if (failed) {
      return Semantics(
        button: true,
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: onRetry,
          child: SizedBox(
            height: ChatSize.olderRow,
            child: Center(
              child: Text(
                newer ? l.chatNewerFailed : l.chatOlderFailed,
                style: style.copyWith(color: t.color.textSecondary),
              ),
            ),
          ),
        ),
      );
    }
    // Between two pages that follow each other it is off for a frame: a
    // short fade keeps it from blinking.
    return SizedBox(
      height: ChatSize.olderRow,
      child: AnimatedOpacity(
        opacity: loading ? 1 : 0,
        duration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : ChatSize.olderFade,
        child: TickerMode(
          enabled: loading,
          child: Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Spinner(size: 13, color: t.color.textMuted),
              const SizedBox(width: 8),
              Text(newer ? l.chatNewerLoading : l.chatLoadingOlder, style: style),
            ],
          ),
        ),
      ),
    );
  }
}

class _Side extends StatefulWidget {
  const _Side({super.key, required this.shown, required this.ticks, required this.now, required this.child});
  final bool shown;
  final Listenable ticks;
  final DateTime Function() now;
  final Widget child;

  @override
  State<_Side> createState() => _SideState();
}

class _SideState extends State<_Side> {
  DateTime? _now;
  Listenable? _heard;

  void _hear() {
    final ticks = widget.shown ? widget.ticks : null;
    if (ticks == _heard) return;
    _heard?.removeListener(_tick);
    (_heard = ticks)?.addListener(_tick);
  }

  void _tick() => setState(() {});

  @override
  void initState() {
    super.initState();
    _hear();
  }

  @override
  void didUpdateWidget(_Side old) {
    super.didUpdateWidget(old);
    _hear();
  }

  @override
  void dispose() {
    _heard?.removeListener(_tick);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final now = widget.shown || _now == null ? _now = _second(widget.now()) : _now!;
    return ChatClock(now: now, child: widget.child);
  }
}

/// Where the waiting-for-you panel is (§6.1): not there, open, folded into
/// the capsule over the input, or gone elsewhere (its capsule shows a while).
enum _Panel { none, open, later, gone }

/// Why there is no conversation to show (canvas F4): an icon in a Surface
/// circle, a title, a line under it.
class _StateNotice extends StatelessWidget {
  const _StateNotice({
    required this.icon,
    required this.title,
    required this.body,
    required this.top,
    required this.bottom,
  });
  final Widget icon;
  final String title, body;
  final double top, bottom;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: EdgeInsets.fromLTRB(32, top, 32, bottom + Floating.target),
      child: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 64,
              height: 64,
              decoration: BoxDecoration(color: t.surface, shape: BoxShape.circle),
              alignment: Alignment.center,
              child: icon,
            ),
            const SizedBox(height: 16),
            Text(
              title,
              textAlign: TextAlign.center,
              style: t.body.copyWith(fontSize: 18, fontWeight: FontWeight.w500),
            ),
            const SizedBox(height: 8),
            Text(
              body,
              textAlign: TextAlign.center,
              style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textMuted),
            ),
          ],
        ),
      ),
    );
  }
}

/// [mark] with the working ring round it, inside the notice's circle (§12).
Widget _ringed(Widget mark, Color ring) => SizedBox.square(
  dimension: 64,
  child: Stack(
    children: [
      Positioned.fill(
        child: Padding(
          padding: const EdgeInsets.all(3),
          child: WorkingRing(color: ring),
        ),
      ),
      Center(child: mark),
    ],
  ),
);

class _OutlineButton extends StatelessWidget {
  const _OutlineButton(this.label, {required this.onTap, this.danger = false});
  final String label;
  final VoidCallback onTap;

  /// Its words in Danger: it ends something (§14.2).
  final bool danger;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          height: Floating.target,
          padding: const EdgeInsets.symmetric(horizontal: 22),
          decoration: BoxDecoration(
            border: Border.all(color: t.color.border),
            borderRadius: BorderRadius.circular(Floating.target / 2),
          ),
          child: Center(
            widthFactor: 1,
            child: Text(label, style: t.body.copyWith(fontSize: 14.5, color: danger ? t.color.danger : null)),
          ),
        ),
      ),
    );
  }
}

/// Tells its child's size after layout, when it changed.
class _Measure extends SingleChildRenderObjectWidget {
  const _Measure({required this.onSize, required super.child});
  final ValueChanged<Size> onSize;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderMeasure(onSize);

  @override
  void updateRenderObject(BuildContext context, _RenderMeasure renderObject) => renderObject.onSize = onSize;
}

class _RenderMeasure extends RenderProxyBox {
  _RenderMeasure(this.onSize);
  ValueChanged<Size> onSize;
  Size? _last;

  @override
  void performLayout() {
    super.performLayout();
    if (size != _last) {
      _last = size;
      final s = size;
      WidgetsBinding.instance.addPostFrameCallback((_) => onSize(s));
    }
  }
}

/// OpenCode's TUI holds a model its session lacks (ADR-0080): which one, and
/// the tap that adopts it.
class _ConflictCapsule extends StatelessWidget {
  const _ConflictCapsule({required this.conflict, required this.onTap});
  final ModelConflict conflict;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final name = conflict.name ?? '';
    final words = l.modelConflictCapsule(modelWords(l, name.isEmpty ? conflict.model : name, conflict.effort));
    final style = t.callout.copyWith(fontSize: 13);
    return Capsule(
      label: '$words · ${l.modelAdopt}',
      onTap: onTap,
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Flexible(
            child: Text(
              words,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: style.copyWith(color: t.color.textSecondary),
            ),
          ),
          const SizedBox(width: 8),
          Text(
            l.modelAdopt,
            style: style.copyWith(color: t.color.text, fontWeight: FontWeight.w600),
          ),
        ],
      ),
    );
  }
}
