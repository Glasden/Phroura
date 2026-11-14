import 'dart:ui' as ui;

import 'package:material_ui/material_ui.dart';

import 'app.dart';
import 'glass/tilt.dart';
import 'state/fake/scenario.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  ui.FragmentProgram? program;
  try {
    program = await ui.FragmentProgram.fromAsset('shaders/bevel.frag');
  } catch (_) {
    // No shader: the floating layer is solid (DESIGN-mobile §9.4).
  }
  // The live store comes with the foreground service (lib/service/); until
  // then the app runs on the fixtures, in the scenario named by
  // --dart-define=PHROURA_DEMO=<scenario>.
  const demo = String.fromEnvironment('PHROURA_DEMO', defaultValue: 'typical');
  final scenario = Scenario.values.firstWhere((s) => s.name == demo, orElse: () => Scenario.typical);
  runApp(_Lifecycle(child: PhrouraApp(store: fakeStore(scenario, now: DateTime.now()), program: program, light: _tilt)));
}

final _tilt = TiltLight();

/// Listens to the phone's tilt only while the app is in front (§12).
class _Lifecycle extends StatefulWidget {
  const _Lifecycle({required this.child});
  final Widget child;

  @override
  State<_Lifecycle> createState() => _LifecycleState();
}

class _LifecycleState extends State<_Lifecycle> with WidgetsBindingObserver {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _tilt.start();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _tilt.stop();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      _tilt.start();
    } else {
      _tilt.stop();
    }
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
