import 'package:flutter_test/flutter_test.dart';
import 'package:yakushiin_player/services/noa_p2p_bridge.dart';

void main() {
  test('P2PStatus.fromJson 解析组网状态', () {
    final status = P2PStatus.fromJson(<String, dynamic>{
      'enabled': true,
      'connected': true,
      'deviceId': 'dev-1',
      'peers': ['dev-2', 'dev-3'],
      'lastError': '',
    });
    expect(status.enabled, true);
    expect(status.connected, true);
    expect(status.peers, ['dev-2', 'dev-3']);
  });

  test('P2PStatus 默认值安全', () {
    final status = P2PStatus.fromJson(<String, dynamic>{});
    expect(status.enabled, false);
    expect(status.peers, isEmpty);
    expect(status.lastError, '');
  });
}
