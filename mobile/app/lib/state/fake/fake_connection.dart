import 'package:flutter/foundation.dart';

import '../connection.dart';

class FakeConnection extends ValueNotifier<ConnectionView> implements ConnectionSource {
  FakeConnection(super.value);

  int retries = 0;

  @override
  void retryNow() => retries++;
}
