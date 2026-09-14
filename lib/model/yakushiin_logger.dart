// yakushiin_player
// @CreateTime    : 2025/03/28 22:22
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:logger/logger.dart';
import 'package:yakushiin_player/model/runtime.dart';

var yakushiinLogger = Logger(
  // 必须显式使用 ProductionFilter：默认的 DevelopmentFilter 在 Release 构建
  // （无 assert）下会吞掉全部日志，导致运行日志区域与本地日志文件均为空
  filter: ProductionFilter(),
  printer: PrettyPrinter(
    methodCount: 2,
    errorMethodCount: 8,
    lineLength: 120,
    colors: true,
    printEmojis: true,
    dateTimeFormat: DateTimeFormat.dateAndTime,
  ),
  output: MultiOutput([
    ConsoleOutput(),
    yakushiinLoggerInstance,
    yakushiinLogBuffer,
  ]),
);

var yakushiinLoggerInstance = YakushiinLogger();

/// 内存日志缓冲（供播放页日志区域展示，最新在最上，限制最大行数防卡顿）
var yakushiinLogBuffer = YakushiinLogBuffer();

class YakushiinLogBuffer extends LogOutput {
  /// 缓冲区最大行数，超出后丢弃最旧的日志
  static const int maxLines = 200;

  /// 合并刷新间隔，避免高频日志频繁触发 UI 重建
  static const Duration flushInterval = Duration(milliseconds: 300);

  /// 当前缓冲的日志文本（最新在最上），UI 通过 ValueListenableBuilder 监听
  final ValueNotifier<String> text = ValueNotifier<String>("");

  final List<String> _lines = [];
  final List<String> _pending = [];
  Timer? _flushTimer;

  @override
  void output(OutputEvent event) {
    final eventTime = event.origin.time;
    final timeText =
        "${eventTime.hour.toString().padLeft(2, '0')}:"
        "${eventTime.minute.toString().padLeft(2, '0')}:"
        "${eventTime.second.toString().padLeft(2, '0')}";
    final levelText = event.origin.level.name.toUpperCase();
    final errorText = event.origin.error == null
        ? ""
        : " | ${event.origin.error}";
    final line = "[$timeText][$levelText] ${event.origin.message}$errorText";
    // 最新日志插到最前面
    _pending.insert(0, line);
    _flushTimer ??= Timer(flushInterval, _flush);
  }

  void _flush() {
    _flushTimer = null;
    if (_pending.isEmpty) {
      return;
    }
    _lines.insertAll(0, _pending);
    _pending.clear();
    if (_lines.length > maxLines) {
      _lines.removeRange(maxLines, _lines.length);
    }
    text.value = _lines.join(Platform.lineTerminator);
  }
}

class YakushiinLogger extends LogOutput {
  File? yakushiinLogFile;
  bool enabledWriteLocal = false;

  /// 日志写入串行队列：并发输出会交错/丢失，这里保证按调用顺序逐条写入
  Future<void> _writeChain = Future.value();

  /// 初始化完成前的启动日志缓存（保证文件包含进程启动以来的全量日志，与调试区域一致）
  final List<String> _pendingBeforeInit = [];
  static const int _maxPendingBeforeInit = 2000;

  /// 与调试区域一致的格式化：`[HH:MM:SS][LEVEL] message`；error 时附加堆栈便于本地排障
  List<String> _formatEvent(OutputEvent event) {
    final origin = event.origin;
    final eventTime = origin.time;
    final timeText =
        "${eventTime.hour.toString().padLeft(2, '0')}:"
        "${eventTime.minute.toString().padLeft(2, '0')}:"
        "${eventTime.second.toString().padLeft(2, '0')}";
    final levelText = origin.level.name.toUpperCase();
    final errorText = origin.error == null ? "" : " | ${origin.error}";
    final lines = <String>["[$timeText][$levelText] ${origin.message}$errorText"];
    final stackTrace = origin.stackTrace;
    if (stackTrace != null) {
      final stackLines = stackTrace.toString().trim().split("\n");
      for (final stackLine in stackLines.take(12)) {
        lines.add("    $stackLine");
      }
    }
    return lines;
  }

  Future<void> loggerInit() async {
    try {
      var thisYakushiinLogFile = File(
        "${yakushiinRuntimeEnvironment.mainDirectory.path}${Platform.pathSeparator}yakushiinLogger.log",
      );
      if (await thisYakushiinLogFile.exists()) {
        await thisYakushiinLogFile.delete();
      }
      yakushiinLogFile = await thisYakushiinLogFile.create(recursive: true);
      enabledWriteLocal = true;
      // 先补写初始化前的启动日志（走同一串行队列，保证顺序在初始化信息之前）
      final backlog = List<String>.from(_pendingBeforeInit);
      _pendingBeforeInit.clear();
      if (backlog.isNotEmpty) {
        _writeChain = _writeChain.then((_) => _writeLines(backlog));
        await _writeChain;
      }
      // 启动信息（此时起全部日志都会实时写入文件）
      yakushiinLogger.i(
        "日志输出初始化完成 | ${Platform.operatingSystemVersion}",
      );
      yakushiinLogger.i(
        "isDesktop:${yakushiinRuntimeEnvironment.isDesktopPlatform}",
      );
      yakushiinLogger.i(
        "running on ${Platform.operatingSystem} | ${Platform.operatingSystemVersion} | ${Platform.version}",
      );
      yakushiinLogger.i(
        "hwInfo: ${Platform.localHostname} | ${Platform.localeName} | ${Platform.numberOfProcessors}",
      );
      yakushiinLogger.i(
        "应用文件夹文档位置：${yakushiinRuntimeEnvironment.appDocumentsDirectory.uri}",
      );
      yakushiinLogger.i(
        "应用文件夹支持目录位置：${yakushiinRuntimeEnvironment.appSupportDirectory.uri}",
      );
      yakushiinLogger.i(
        "应用文件夹缓存目录位置：${yakushiinRuntimeEnvironment.appCacheDirectory.uri}",
      );
      yakushiinLogger.i(
        "运行时主存储目录位置：${yakushiinRuntimeEnvironment.mainDirectory.uri}",
      );
      yakushiinLogger.i("日志文件的存储位置:${thisYakushiinLogFile.path}");
    } catch (e) {
      yakushiinLogger.w("不支持输出日志到文件的平台!");
      yakushiinLogger.e("移除旧日志文件失败:$e");
      enabledWriteLocal = false;
    }
  }

  /// 写入一批日志行（内部捕获所有异常，避免污染串行队列）
  Future<void> _writeLines(List<String> lines) async {
    if (!enabledWriteLocal || yakushiinLogFile == null) {
      return;
    }
    try {
      for (final content in lines) {
        await yakushiinLogFile!.writeAsString(
          content + Platform.lineTerminator,
          mode: FileMode.append,
          flush: true,
        );
      }
    } catch (e) {
      // 禁止在 output 内再次走 logger：磁盘满/权限异常时会无限递归放大
      enabledWriteLocal = false;
      stderr.writeln("写入日志到本地失败，已停止文件日志输出:$e");
    }
  }

  @override
  void output(OutputEvent event) {
    final lines = _formatEvent(event);
    if (!enabledWriteLocal || yakushiinLogFile == null) {
      // 初始化前的启动日志先缓存，loggerInit 后补写，保证文件全量
      if (_pendingBeforeInit.length < _maxPendingBeforeInit) {
        _pendingBeforeInit.addAll(lines);
      }
      return;
    }
    _writeChain = _writeChain
        .then((_) => _writeLines(lines))
        // 兜底：避免异常传播导致整条队列 reject、后续日志全部丢失
        .catchError((_) {});
  }
}
