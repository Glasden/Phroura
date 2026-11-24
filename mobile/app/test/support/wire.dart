import 'package:phroura/service/wire.dart';
import 'package:phroura_core/phroura_core.dart';

/// [send] behind the phone's wire rules ([checkWire]): what a test's link
/// isolate tells its interface must survive the trip between isolate groups.
void Function(JsonMap) wired(void Function(JsonMap) send) => (j) {
  checkWire(j);
  send(j);
};
