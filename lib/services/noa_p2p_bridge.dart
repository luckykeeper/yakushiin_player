import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';

import 'package:ffi/ffi.dart';
import 'package:flutter/services.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';

class P2PLinkInfo {
  final String peerId;
  final String kind;
  final String role;
  final int bytesSent;
  final int bytesRecv;
  final String lastActive;

  const P2PLinkInfo({
    this.peerId = '',
    this.kind = '',
    this.role = '',
    this.bytesSent = 0,
    this.bytesRecv = 0,
    this.lastActive = '',
  });

  factory P2PLinkInfo.fromJson(Map<String, dynamic> json) {
    return P2PLinkInfo(
      peerId: (json['peerId'] as String?) ?? '',
      kind: (json['kind'] as String?) ?? '',
      role: (json['role'] as String?) ?? '',
      bytesSent:
          json['bytesSent'] is num ? (json['bytesSent'] as num).toInt() : 0,
      bytesRecv:
          json['bytesRecv'] is num ? (json['bytesRecv'] as num).toInt() : 0,
      lastActive: (json['lastActive'] as String?) ?? '',
    );
  }
}

class P2PHolePunchInfo {
  final String protocol;
  final String strategy;
  // Go 侧以十进制字符串输出 uint64 TID，避免 Dart int（有符号 64 位）溢出
  final String tid;
  final String localMapped;
  final String remote;
  final bool success;
  final String detail;

  const P2PHolePunchInfo({
    this.protocol = '',
    this.strategy = '',
    this.tid = '',
    this.localMapped = '',
    this.remote = '',
    this.success = false,
    this.detail = '',
  });

  factory P2PHolePunchInfo.fromJson(Map<String, dynamic> json) {
    return P2PHolePunchInfo(
      protocol:
          (json['Protocol'] as String?) ?? (json['protocol'] as String?) ?? '',
      strategy:
          (json['Strategy'] as String?) ?? (json['strategy'] as String?) ?? '',
      tid: (json['TID'] as String?) ?? (json['TID']?.toString() ?? ''),
      localMapped:
          (json['LocalMapped'] as String?) ??
          (json['localMapped'] as String?) ??
          '',
      remote: (json['Remote'] as String?) ?? (json['remote'] as String?) ?? '',
      success: json['Success'] == true || json['success'] == true,
      detail: (json['Detail'] as String?) ?? (json['detail'] as String?) ?? '',
    );
  }
}

/// 组网状态快照（播放器设置页/同步页展示）
/// 一次 P2P 文件接收的进度快照（Go 核心轮询得到）
class P2PRequestProgress {
  final String md5;
  final int received;
  final int total;

  const P2PRequestProgress({this.md5 = '', this.received = 0, this.total = 0});

  factory P2PRequestProgress.fromJson(Map<String, dynamic> json) {
    return P2PRequestProgress(
      md5: (json['md5'] as String?) ?? '',
      received: json['received'] is num ? (json['received'] as num).toInt() : 0,
      total: json['total'] is num ? (json['total'] as num).toInt() : 0,
    );
  }

  double? get fraction => total > 0 ? (received / total).clamp(0.0, 1.0) : null;
}

class P2PStatus {
  final bool enabled;
  final bool connected;
  final String deviceId;
  final List<String> peers;
  final Map<String, String> peerTypes;
  final Map<String, String> peerNames;
  final Map<String, P2PLinkInfo> links;
  final String connectionType;
  final String lastRequestKind;
  final P2PHolePunchInfo lastHolePunch;
  final List<P2PHolePunchInfo> holePunchEvents;
  final String lastRelayEvent;
  final P2PRequestProgress requestProgress;
  final String lastError;

  const P2PStatus({
    this.enabled = false,
    this.connected = false,
    this.deviceId = '',
    this.peers = const [],
    this.peerTypes = const {},
    this.peerNames = const {},
    this.links = const {},
    this.connectionType = '',
    this.lastRequestKind = '',
    this.lastHolePunch = const P2PHolePunchInfo(),
    this.holePunchEvents = const [],
    this.lastRelayEvent = '',
    this.requestProgress = const P2PRequestProgress(),
    this.lastError = '',
  });

  factory P2PStatus.fromJson(Map<String, dynamic> json) {
    return P2PStatus(
      enabled: json['enabled'] == true,
      connected: json['connected'] == true,
      deviceId: (json['deviceId'] as String?) ?? '',
      peers:
          (json['peers'] as List?)?.map((e) => e.toString()).toList() ??
          const [],
      peerTypes:
          (json['peerTypes'] as Map?)?.map(
            (key, value) => MapEntry(key.toString(), value.toString()),
          ) ??
          const {},
      peerNames:
          (json['peerNames'] as Map?)?.map(
            (key, value) => MapEntry(key.toString(), value.toString()),
          ) ??
          const {},
      links:
          (json['links'] as Map?)?.map(
            (key, value) => MapEntry(
              key.toString(),
              P2PLinkInfo.fromJson((value as Map).cast<String, dynamic>()),
            ),
          ) ??
          const {},
      connectionType: (json['connectionType'] as String?) ?? '',
      lastRequestKind: (json['lastRequestKind'] as String?) ?? '',
      lastHolePunch:
          json['lastHolePunch'] is Map
              ? P2PHolePunchInfo.fromJson(
                (json['lastHolePunch'] as Map).cast<String, dynamic>(),
              )
              : const P2PHolePunchInfo(),
      holePunchEvents:
          (json['holePunchEvents'] as List?)
              ?.whereType<Map>()
              .map((e) => P2PHolePunchInfo.fromJson(e.cast<String, dynamic>()))
              .toList() ??
          const [],
      lastRelayEvent: (json['lastRelayEvent'] as String?) ?? '',
      requestProgress:
          json['requestProgress'] is Map
              ? P2PRequestProgress.fromJson(
                (json['requestProgress'] as Map).cast<String, dynamic>(),
              )
              : const P2PRequestProgress(),
      lastError: (json['lastError'] as String?) ?? '',
    );
  }

  String get displayConnectionType => switch (connectionType) {
    'tcp_lan' => '局域网TCP直连',
    'quic_lan' => '局域网QUIC直连',
    'tcp_wan' => '广域网TCP直连',
    'quic_wan' => '广域网QUIC直连',
    '打洞udp' => 'UDP打洞',
    'wss_relay' => 'WSS中继',
    'http_fallback' => '网关下载',
    '仅信令' => '仅信令',
    _ => connectionType.isEmpty ? '未连接' : connectionType,
  };

  String get shortDeviceId {
    final raw = deviceId.replaceAll('-', '');
    return raw.length <= 12 ? raw : raw.substring(0, 12);
  }

  String displayPeerName(String peerId) {
    final raw = peerNames[peerId] ?? peerId;
    if (raw.length <= 24) return raw;
    return raw.substring(0, 24);
  }
}

class _Result {
  final bool ok;
  final String value;
  final String error;
  const _Result(this.ok, this.value, this.error);

  factory _Result.fromJson(Map<String, dynamic> json) {
    return _Result(
      json['ok'] == true,
      (json['value'] as String?) ?? '',
      (json['error'] as String?) ?? '',
    );
  }
}

/// 播放器组网桥接：移动端走 gomobile MethodChannel，桌面端走 Go c-shared + dart:ffi。
class NoaP2PBridge {
  NoaP2PBridge._();
  static final NoaP2PBridge instance = NoaP2PBridge._();

  static const MethodChannel _channel = MethodChannel('noaHandler/p2p');
  static final Set<String> _loggedHolePunchKeys = <String>{};
  DateTime _lastStatusLogAt = DateTime.fromMillisecondsSinceEpoch(0);
  String _lastStatusConn = '';
  String _lastRelayEvent = '';

  bool _started = false;
  bool _statusBusy = false;
  String _lastError = '';

  bool get started => _started;
  String get lastError => _lastError;

  Future<void> apply({
    required bool enabled,
    required String token,
    required String apiUrl,
    required String deviceId,
    required String deviceName,
    required String musicDir,
  }) async {
    if (!enabled) {
      await stop();
      return;
    }
    final params = <String, String>{
      'token': token,
      'apiUrl': apiUrl,
      'deviceId': deviceId,
      'deviceName': deviceName,
      'musicDir': musicDir,
    };
    try {
      if (Platform.isAndroid || Platform.isIOS) {
        // 原生 start 内会同步拨号 WSS 中继，弱网/不可达时可能长时间不返回；
        // 加超时避免 Dart 侧无限等待（启动恢复已移至首帧之后，不阻塞 splash）
        final ok =
            await _channel
                    .invokeMethod<bool>('start', params)
                    .timeout(const Duration(seconds: 45)) ??
                false;
        if (!ok) throw const FormatException('移动端 Go 核心启动失败');
      } else {
        final result = _Result.fromJson(
          jsonDecode(
                await Isolate.run(
                  () => _desktopStart(params),
                ).timeout(const Duration(seconds: 45)),
              )
              as Map<String, dynamic>,
        );
        if (!result.ok) throw Exception(result.error);
      }
      _started = true;
      _lastError = '';
    } catch (e) {
      _started = false;
      _lastError = e.toString();
    }
  }

  Future<void> setAllowedMD5s(List<String> md5s) async {
    if (!_started) return;
    try {
      if (Platform.isAndroid || Platform.isIOS) {
        await _channel
            .invokeMethod<bool>('setAllowedMD5s', <String, String>{
              'json': jsonEncode(md5s),
            })
            .timeout(const Duration(seconds: 10));
      } else {
        final result = _Result.fromJson(
          jsonDecode(
                await Isolate.run(() => _desktopSetAllowed(jsonEncode(md5s))),
              )
              as Map<String, dynamic>,
        );
        if (!result.ok) throw Exception(result.error);
      }
    } catch (e) {
      _lastError = e.toString();
    }
  }

  Future<String?> requestFile(String md5, String destDir) async {
    if (!_started) return null;
    try {
      if (Platform.isAndroid || Platform.isIOS) {
        return await _channel
            .invokeMethod<String>('requestFile', <String, String>{
              'md5': md5,
              'destDir': destDir,
            })
            .timeout(const Duration(seconds: 120));
      }
      final result = _Result.fromJson(
        jsonDecode(
              await Isolate.run(
                () => _desktopRequestFile(md5, destDir),
              ).timeout(const Duration(seconds: 120)),
            )
            as Map<String, dynamic>,
      );
      if (!result.ok) throw Exception(result.error);
      return result.value;
    } catch (e) {
      _lastError = e.toString();
      return null;
    }
  }

  void _logHolePunchEvents(P2PStatus status) {
    for (final event in status.holePunchEvents) {
      final key = [
        event.tid,
        event.protocol,
        event.strategy,
        event.success,
        event.detail,
        event.localMapped,
        event.remote,
      ].join('|');
      if (!_loggedHolePunchKeys.add(key)) continue;
      final message =
          "[P2P][HolePunch] ${event.protocol}/${event.strategy} ${event.success ? '成功' : '失败'} tid=${event.tid} local=${event.localMapped} remote=${event.remote} ${event.detail}";
      if (event.success) {
        yakushiinLogger.i(message);
      } else if (event.detail == 'start') {
        yakushiinLogger.d(message);
      } else {
        yakushiinLogger.w(message);
      }
    }
    if (_loggedHolePunchKeys.length > 200) {
      _loggedHolePunchKeys.clear();
    }
  }

  /// 把三层核对数据写入日志流：连接方式 / 最近请求链路 / 每条链路的认证与字节活跃。
  /// 连接类型变化立即输出，否则 10 秒节流一次，避免轮询刷屏。
  void _logStatus(P2PStatus status) {
    final now = DateTime.now();
    final relayChanged =
        status.lastRelayEvent.isNotEmpty &&
        status.lastRelayEvent != _lastRelayEvent;
    if (relayChanged) {
      _lastRelayEvent = status.lastRelayEvent;
      yakushiinLogger.d('[P2P][Relay] ${status.lastRelayEvent}');
    }
    final connChanged = status.connectionType != _lastStatusConn;
    if (!connChanged && now.difference(_lastStatusLogAt).inSeconds < 10) return;
    _lastStatusConn = status.connectionType;
    _lastStatusLogAt = now;
    final links = status.links.entries
        .map((entry) {
          final link = entry.value;
          return '${entry.key}:${link.kind}/${link.role} tx=${link.bytesSent} rx=${link.bytesRecv} last=${link.lastActive}';
        })
        .join(' | ');
    yakushiinLogger.d(
      '[P2P][Status] self=${status.deviceId} peers=${status.peers.join(",")} conn=${status.connectionType} error=${status.lastError} links=[$links]',
    );
  }

  Future<P2PStatus> status() async {
    if (!_started) return P2PStatus(lastError: _lastError);
    if (_statusBusy) return P2PStatus(enabled: true, lastError: _lastError);
    _statusBusy = true;
    try {
      final raw =
          Platform.isAndroid || Platform.isIOS
              ? await _channel
                  .invokeMethod<String>('status')
                  .timeout(const Duration(seconds: 5))
              : _desktopStatus();
      if (raw == null || raw.isEmpty) return P2PStatus(lastError: _lastError);
      final status = P2PStatus.fromJson(
        jsonDecode(raw) as Map<String, dynamic>,
      );
      _logHolePunchEvents(status);
      _logStatus(status);
      return status;
    } catch (e) {
      _lastError = e.toString();
      return P2PStatus(lastError: _lastError);
    } finally {
      _statusBusy = false;
    }
  }

  /// 轻量进度查询：只取 requestProgress，不与 status() 的 busy 锁冲突，
  /// 供下载期间高频轮询显示进度条。
  Future<P2PRequestProgress> progress() async {
    if (!_started) return const P2PRequestProgress();
    try {
      final raw =
          Platform.isAndroid || Platform.isIOS
              ? await _channel
                  .invokeMethod<String>('status')
                  .timeout(const Duration(seconds: 3))
              : _desktopStatus();
      if (raw == null || raw.isEmpty) return const P2PRequestProgress();
      final json = jsonDecode(raw) as Map<String, dynamic>;
      if (json['requestProgress'] is Map) {
        return P2PRequestProgress.fromJson(
          (json['requestProgress'] as Map).cast<String, dynamic>(),
        );
      }
      return const P2PRequestProgress();
    } catch (_) {
      return const P2PRequestProgress();
    }
  }

  Future<void> stop() async {
    if (!_started) return;
    try {
      if (Platform.isAndroid || Platform.isIOS) {
        await _channel
            .invokeMethod<bool>('stop')
            .timeout(const Duration(seconds: 10));
      } else {
        await Isolate.run(_desktopStop);
      }
    } catch (e) {
      _lastError = e.toString();
    }
    _started = false;
  }
}

// ---------- 桌面端 FFI（在 Isolate 中调用，避免阻塞 UI） ----------

typedef _StartNative =
    Pointer<Utf8> Function(
      Pointer<Utf8>,
      Pointer<Utf8>,
      Pointer<Utf8>,
      Pointer<Utf8>,
      Pointer<Utf8>,
    );
typedef _SetAllowedNative = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _RequestNative = Pointer<Utf8> Function(Pointer<Utf8>, Pointer<Utf8>);
typedef _StatusNative = Pointer<Utf8> Function();
typedef _FreeNative = Void Function(Pointer<Void>);
typedef _FreeDart = void Function(Pointer<Void>);
typedef _StopNative = Void Function();
typedef _StopDart = void Function();

class _DesktopFFI {
  static DynamicLibrary? _library;
  static _FreeDart? _freeFn;

  static DynamicLibrary get library {
    final existing = _library;
    if (existing != null) return existing;
    final exeDir = File(Platform.resolvedExecutable).parent.path;
    final currentDir = Directory.current.path;
    final candidates = <String>[
      '$exeDir${Platform.pathSeparator}noa_p2p.dll',
      '$exeDir${Platform.pathSeparator}libnoa_p2p.so',
      '$exeDir${Platform.pathSeparator}libnoa_p2p.dylib',
      '$currentDir${Platform.pathSeparator}noa_p2p.dll',
      '$currentDir${Platform.pathSeparator}libnoa_p2p.so',
      '$currentDir${Platform.pathSeparator}libnoa_p2p.dylib',
      if (Platform.isWindows)
        'noa_p2p.dll'
      else if (Platform.isMacOS)
        'libnoa_p2p.dylib'
      else
        'libnoa_p2p.so',
    ];
    for (final candidate in candidates) {
      try {
        final lib = DynamicLibrary.open(candidate);
        _library = lib;
        return lib;
      } on ArgumentError catch (_) {
        continue;
      }
    }
    throw StateError('找不到 Go 组网核心动态库: $candidates');
  }

  static String take(Pointer<Utf8> ptr) {
    try {
      return ptr.toDartString();
    } finally {
      final free =
          _freeFn ??= library.lookupFunction<_FreeNative, _FreeDart>(
            'NoaP2PFree',
          );
      free(ptr.cast<Void>());
    }
  }
}

String _desktopStart(Map<String, String> params) {
  final lib = _DesktopFFI.library;
  final fn = lib.lookupFunction<_StartNative, _StartNative>('NoaP2PStart');
  final args = <Pointer<Utf8>>[
    params['token']!.toNativeUtf8(),
    params['apiUrl']!.toNativeUtf8(),
    params['deviceId']!.toNativeUtf8(),
    params['deviceName']!.toNativeUtf8(),
    params['musicDir']!.toNativeUtf8(),
  ];
  try {
    return _DesktopFFI.take(fn(args[0], args[1], args[2], args[3], args[4]));
  } finally {
    for (final arg in args) {
      malloc.free(arg);
    }
  }
}

String _desktopSetAllowed(String md5Json) {
  final fn = _DesktopFFI.library
      .lookupFunction<_SetAllowedNative, _SetAllowedNative>(
        'NoaP2PSetAllowedMD5sJSON',
      );
  final arg = md5Json.toNativeUtf8();
  try {
    return _DesktopFFI.take(fn(arg));
  } finally {
    malloc.free(arg);
  }
}

String _desktopRequestFile(String md5, String destDir) {
  final fn = _DesktopFFI.library.lookupFunction<_RequestNative, _RequestNative>(
    'NoaP2PRequestFile',
  );
  final a = md5.toNativeUtf8();
  final b = destDir.toNativeUtf8();
  try {
    return _DesktopFFI.take(fn(a, b));
  } finally {
    malloc.free(a);
    malloc.free(b);
  }
}

String _desktopStatus() {
  final fn = _DesktopFFI.library.lookupFunction<_StatusNative, _StatusNative>(
    'NoaP2PStatus',
  );
  return _DesktopFFI.take(fn());
}

bool _desktopStop() {
  final fn = _DesktopFFI.library.lookupFunction<_StopNative, _StopDart>(
    'NoaP2PStop',
  );
  fn();
  return true;
}
