// yakushiin_player
// @CreateTime    : 2026/09/04
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:async';
import 'dart:io';

import 'package:bot_toast/bot_toast.dart';
import 'package:crypto/crypto.dart' as crypto;
import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_msg.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_music.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_playlist.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/version.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';
import 'package:yakushiin_player/services/noa_p2p_bridge.dart';
import 'package:yakushiin_player/theme/font.dart';

/// 下载器状态快照，供同步页 UI 监听
class YakushiinDownloadState {
  final bool running;
  final String nowHandlingName;
  final double? downloadProgress;
  final int doneCount;
  final int totalCount;
  final int skippedCount;
  final String message;
  final bool success;

  const YakushiinDownloadState({
    this.running = false,
    this.nowHandlingName = "N/a",
    this.downloadProgress,
    this.doneCount = 0,
    this.totalCount = 0,
    this.skippedCount = 0,
    this.message = "",
    this.success = false,
  });

  YakushiinDownloadState copyWith({
    bool? running,
    String? nowHandlingName,
    double? downloadProgress,
    bool clearDownloadProgress = false,
    int? doneCount,
    int? totalCount,
    int? skippedCount,
    String? message,
    bool? success,
  }) {
    return YakushiinDownloadState(
      running: running ?? this.running,
      nowHandlingName: nowHandlingName ?? this.nowHandlingName,
      downloadProgress:
          clearDownloadProgress
              ? null
              : (downloadProgress ?? this.downloadProgress),
      doneCount: doneCount ?? this.doneCount,
      totalCount: totalCount ?? this.totalCount,
      skippedCount: skippedCount ?? this.skippedCount,
      message: message ?? this.message,
      success: success ?? this.success,
    );
  }
}

/// 全局后台下载器（单例）
///
/// 下载流程不依赖任何页面 State：
/// - 点击同步后离开同步页 / 播放页听歌 / 应用退到后台，下载都会继续；
/// - Android 端通过 flutter_local_notifications 启动 dataSync 前台服务，
///   下载进度在通知栏实时更新；
/// - 单个文件下载失败后自动重试，直到成功为止。
class YakushiinBackgroundDownloader {
  YakushiinBackgroundDownloader._();

  static final YakushiinBackgroundDownloader instance =
      YakushiinBackgroundDownloader._();

  static const int _notificationIdRunning = 20260904;
  static const String _channelId = "yakushiin_download";
  static const String _channelName = "歌曲下载";
  static const Duration _retryDelay = Duration(seconds: 5);

  /// 连续失败达到该次数后，重新拉取网关歌单确认歌曲是否仍然存在
  /// （网关已删除的歌曲不再无限重试，按游离文件在收尾时清理）
  static const int _gatewayRecheckAfterFailures = 3;

  final ValueNotifier<YakushiinDownloadState> progressNotifier =
      ValueNotifier<YakushiinDownloadState>(const YakushiinDownloadState());

  bool _running = false;
  bool get isRunning => _running;

  FlutterLocalNotificationsPlugin? _notifications;
  int _lastNotifiedProgress = -1;
  DateTime _lastToastTime = DateTime.now();

  /// 最新一次成功拉取的网关歌单数据（复核期间会更新），
  /// 收尾落库与游离文件清理以它为准
  NoaPlayerV2Msg? _latestV2Msg;

  /// 初始化通知（仅 Android），失败不影响下载功能本身
  Future<void> _initNotifications() async {
    if (!yakushiinRuntimeEnvironment.isAndroidPlatform) {
      return;
    }
    if (_notifications != null) {
      return;
    }
    try {
      final plugin = FlutterLocalNotificationsPlugin();
      const androidInit = AndroidInitializationSettings('@mipmap/ic_launcher');
      await plugin.initialize(
        settings: const InitializationSettings(android: androidInit),
      );
      final android =
          plugin
              .resolvePlatformSpecificImplementation<
                AndroidFlutterLocalNotificationsPlugin
              >();
      if (android != null) {
        try {
          await android.requestNotificationsPermission();
        } catch (e) {
          yakushiinLogger.w("请求通知权限失败:$e");
        }
        await android.createNotificationChannel(
          const AndroidNotificationChannel(
            _channelId,
            _channelName,
            description: 'YakushiinPlayer 歌曲与字幕下载进度',
            importance: Importance.low,
          ),
        );
      }
      _notifications = plugin;
      yakushiinLogger.i("下载通知初始化完成");
    } catch (e) {
      yakushiinLogger.e("下载通知初始化失败:$e");
      _notifications = null;
    }
  }

  AndroidNotificationDetails _runningNotificationDetails(int progress) {
    return AndroidNotificationDetails(
      _channelId,
      _channelName,
      channelDescription: 'YakushiinPlayer 歌曲与字幕下载进度',
      importance: Importance.low,
      priority: Priority.low,
      ongoing: true,
      onlyAlertOnce: true,
      showProgress: true,
      maxProgress: 1000,
      progress: progress.clamp(0, 1000),
      indeterminate: false,
      autoCancel: false,
    );
  }

  Future<void> _startForegroundService(String title, String body) async {
    final android =
        _notifications
            ?.resolvePlatformSpecificImplementation<
              AndroidFlutterLocalNotificationsPlugin
            >();
    if (android == null) return;
    try {
      await android.startForegroundService(
        id: _notificationIdRunning,
        title: title,
        body: body,
        notificationDetails: _runningNotificationDetails(0),
        foregroundServiceTypes: {
          AndroidServiceForegroundType.foregroundServiceTypeDataSync,
        },
      );
    } catch (e) {
      yakushiinLogger.e("启动下载前台服务失败:$e");
    }
  }

  /// 节流更新通知栏进度（每 1% 更新一次）
  Future<void> _updateNotificationProgress(String title, String body) async {
    final state = progressNotifier.value;
    if (state.totalCount <= 0) return;
    final overall =
        ((state.doneCount + (state.downloadProgress ?? 0)) /
                state.totalCount *
                1000)
            .floor();
    if (overall == _lastNotifiedProgress) return;
    _lastNotifiedProgress = overall;
    final android =
        _notifications
            ?.resolvePlatformSpecificImplementation<
              AndroidFlutterLocalNotificationsPlugin
            >();
    if (android == null) return;
    try {
      await android.show(
        id: _notificationIdRunning,
        title: title,
        body: body,
        notificationDetails: _runningNotificationDetails(overall),
      );
    } catch (e) {
      // 通知更新失败不影响下载
    }
  }

  Future<void> _finishNotification(String title, String body) async {
    final android =
        _notifications
            ?.resolvePlatformSpecificImplementation<
              AndroidFlutterLocalNotificationsPlugin
            >();
    if (android == null) return;
    try {
      await android.stopForegroundService();
      await android.cancel(id: _notificationIdRunning);
      await android.show(
        id: _notificationIdRunning + 1,
        title: title,
        body: body,
        notificationDetails: const AndroidNotificationDetails(
          _channelId,
          _channelName,
          channelDescription: 'YakushiinPlayer 歌曲与字幕下载进度',
          importance: Importance.defaultImportance,
          priority: Priority.defaultPriority,
        ),
      );
    } catch (e) {
      yakushiinLogger.e("下载完成通知失败:$e");
    }
  }

  void _updateState(YakushiinDownloadState state) {
    progressNotifier.value = state;
  }

  /// 限频弹提示（避免重试风暴刷屏）
  void _throttledToast(String title, {bool error = true}) {
    final now = DateTime.now();
    if (now.difference(_lastToastTime) < const Duration(seconds: 5)) {
      return;
    }
    _lastToastTime = now;
    BotToast.showSimpleNotification(
      duration: const Duration(seconds: 3),
      hideCloseButton: false,
      backgroundColor: error ? Colors.pink[200] : Colors.green[300],
      title: title,
      titleStyle: styleFontSimkai,
    );
  }

  /// 单文件下载（自动重试直到成功；连续失败达到阈值后向网关复核，
  /// 若歌曲已被网关删除则停止重试，返回 false 交由收尾按游离文件清理）
  Future<bool> _downloadWithRetry(
    String url,
    String md5,
    String name,
    Future<bool> Function()? gatewayStillExistsCheck,
  ) async {
    var attempt = 0;
    while (true) {
      attempt++;
      try {
        await _downloadOnce(url, md5, name);
        if (attempt > 1) {
          yakushiinLogger.i("下载重试成功:$name (第 $attempt 次尝试)");
        }
        return true;
      } catch (e) {
        yakushiinLogger.e("下载失败（第 $attempt 次尝试）:$name => $url 失败:$e");
        _updateState(
          progressNotifier.value.copyWith(
            nowHandlingName: "⛔$name 下载失败，自动重试中（第 $attempt 次失败）...",
            downloadProgress: 0,
          ),
        );
        _throttledToast("⛔$name 下载失败，将自动重试（第 $attempt 次）");
        // 连续失败达到阈值：重新拉取网关歌单，确认歌曲是否已被删除
        if (attempt >= _gatewayRecheckAfterFailures &&
            gatewayStillExistsCheck != null) {
          bool stillExists = true;
          try {
            stillExists = await gatewayStillExistsCheck();
          } catch (e) {
            yakushiinLogger.e("复核网关歌单异常，继续重试:$e");
          }
          if (!stillExists) {
            yakushiinLogger.w("$name 已不在网关歌单中（网关已删除），停止重试，本地文件将在收尾时按游离文件清理");
            _updateState(
              progressNotifier.value.copyWith(
                nowHandlingName: "⏭$name 已被网关删除，跳过下载",
              ),
            );
            return false;
          }
          _updateState(
            progressNotifier.value.copyWith(
              nowHandlingName: "⛔$name 已复核仍在网关歌单中，继续重试...",
            ),
          );
        }
        await Future.delayed(_retryDelay);
      }
    }
  }

  /// 重新拉取网关歌单，判断歌曲（音乐条目）是否仍然存在。
  /// 拉取失败时不判定为已删除（返回 true 继续重试），同时更新最新网关数据缓存。
  Future<bool> _isMusicStillInGateway(NoaPlayerV2Music music) async {
    final fresh = await NoaPlayerV2Msg().getNoaHandlerVideoListV2();
    if (!fresh.isSuccess || fresh.playList == null) {
      yakushiinLogger.w("复核网关歌单失败，无法确认删除状态，继续重试");
      return true;
    }
    // 复核成功即视为拿到最新网关数据，后续落库与游离清理以它为准
    _latestV2Msg = fresh;
    yakushiinLogger.i("复核网关歌单成功，当前歌单 ${fresh.playList!.length} 个");
    for (final playList in fresh.playList!) {
      for (final m in playList.musicList ?? const []) {
        final urlMatched =
            m.videoUrl != null &&
            m.videoUrl!.isNotEmpty &&
            m.videoUrl == music.videoUrl;
        final md5Matched =
            m.videoMd5 != null &&
            m.videoMd5!.isNotEmpty &&
            m.videoMd5 == music.videoMd5;
        if (urlMatched || md5Matched) {
          return true;
        }
      }
    }
    return false;
  }

  /// 单次下载尝试（支持断点续传 + md5 校验），失败抛异常交由重试逻辑处理
  ///
  /// 流程：下载到 cacheDir 的 `.part` 临时文件（重试时可按 Range 续传），
  /// 完成后校验 md5，通过后复制到 musicDir；校验失败删除临时文件从零重下。
  Future<void> _downloadOnce(String url, String md5, String name) async {
    final sep = Platform.pathSeparator;
    if (!await yakushiinRuntimeEnvironment.cacheDir.exists()) {
      await yakushiinRuntimeEnvironment.cacheDir.create(recursive: true);
    }
    // 组网同步：开关开启且 Go 核心已连接时，优先按 MD5 从直连/打洞设备取文件
    try {
      final setting = yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
          .getAt(0);
      if (setting?.p2pEnabled != true) {
        yakushiinLogger.w("下载文件:$url<=>>$md5 组网未开启，回落网关");
      } else if (!NoaP2PBridge.instance.started) {
        yakushiinLogger.w("下载文件:$url<=>>$md5 组网核心未启动，回落网关");
      } else {
        // P2P 接收期间轮询 Go 进度，实时更新"当前歌曲下载进度"条。
        Timer? progressTimer;
        progressTimer = Timer.periodic(const Duration(milliseconds: 400), (
          _,
        ) async {
          final prog = await NoaP2PBridge.instance.progress();
          final fraction = prog.fraction;
          if (fraction != null) {
            _updateState(
              progressNotifier.value.copyWith(downloadProgress: fraction),
            );
          }
        });
        final p2pPath = await NoaP2PBridge.instance.requestFile(
          md5,
          yakushiinRuntimeEnvironment.cacheDir.path,
        );
        progressTimer.cancel();
        _updateState(
          progressNotifier.value.copyWith(clearDownloadProgress: true),
        );
        if (p2pPath == null) {
          yakushiinLogger.w(
            "下载文件:$url<=>>$md5 组网获取失败，回落网关：${NoaP2PBridge.instance.lastError}",
          );
        } else {
          final p2pFile = File(p2pPath);
          if (await p2pFile.exists() && await _fileMd5(p2pFile) == md5) {
            await _moveToMusicDir(p2pFile, md5, sep);
            final status = await NoaP2PBridge.instance.status();
            final channel =
                status.lastRequestKind.isNotEmpty
                    ? status.lastRequestKind
                    : 'unknown';
            yakushiinLogger.i("下载文件:$url<=>>$md5 组网命中，已从 peer 获取（通道:$channel）");
            return;
          }
          yakushiinLogger.w("下载文件:$url<=>>$md5 组网文件校验失败，回落网关");
        }
      }
    } catch (e) {
      yakushiinLogger.w("下载文件:$url<=>>$md5 组网获取失败，回落网关：$e");
    }
    // 临时文件带 .part 后缀，避免与正式文件混淆；重试时保留用于续传
    final downloadCacheFile = File(
      "${yakushiinRuntimeEnvironment.cacheDir.path}$sep$md5.part",
    );
    var existingLength = 0;
    if (await downloadCacheFile.exists()) {
      existingLength = await downloadCacheFile.length();
    }
    yakushiinLogger.i("下载文件:$url<=>>$md5 开始（本地已缓存 $existingLength 字节）");

    // 上次已完整下载但尚未搬运（如复制阶段失败）：校验通过直接搬运，避免重复下载
    if (existingLength > 0 && await _fileMd5(downloadCacheFile) == md5) {
      await _moveToMusicDir(downloadCacheFile, md5, sep);
      yakushiinLogger.i("下载文件:$url<=>>$md5 命中完整缓存，已直接搬运");
      return;
    }

    // 超时说明：
    // - connectTimeout 仅约束建连（DNS/TLS 握手），与文件大小、下载耗时无关；
    // - receiveTimeout 是"两次收到数据块之间的最大间隔"（收到数据即重置计时），
    //   不是下载总时长，几百 MB 的视频只要持续有数据就不会触发；
    //   这里放宽到 5 分钟，容忍服务端首字节延迟/CDN 回源/网络短暂停顿，
    //   避免中途超时后从零重试大文件。
    final yakushiinRequestClient = Dio(
      BaseOptions(
        connectTimeout: const Duration(seconds: 30),
        receiveTimeout: const Duration(minutes: 5),
      ),
    );

    final Response<ResponseBody> response;
    try {
      response = await yakushiinRequestClient.get<ResponseBody>(
        url,
        options: Options(
          responseType: ResponseType.stream,
          headers: {
            // UA 必须放请求头，放到 queryParameters 会被拼进 URL 导致签名失效/403
            ...yakushininPlayerUserAgentMap,
            // 有已下载内容时请求断点续传
            if (existingLength > 0) "range": "bytes=$existingLength-",
          },
          validateStatus:
              (status) => status != null && status >= 200 && status < 300,
        ),
      );
    } on DioException catch (e) {
      // 416：本地缓存已达到/超过服务端文件长度，删除缓存后由重试逻辑从零重下
      if (e.response?.statusCode == 416) {
        yakushiinLogger.w("断点续传请求被拒（416），删除本地缓存后重试");
        await downloadCacheFile.delete();
      }
      rethrow;
    }

    final statusCode = response.statusCode ?? 200;
    // 206 = 服务器支持续传，追加写入；200 = 从头覆盖写入
    final append = statusCode == 206 && existingLength > 0;
    if (!append) {
      existingLength = 0;
    }
    final contentLengthHeader = response.headers.value(
      Headers.contentLengthHeader,
    );
    final remoteLength =
        contentLengthHeader == null
            ? -1
            : int.tryParse(contentLengthHeader) ?? -1;
    final totalLength = remoteLength >= 0 ? remoteLength + existingLength : -1;

    var receivedLength = existingLength;
    final sink = downloadCacheFile.openWrite(
      mode: append ? FileMode.append : FileMode.write,
    );
    try {
      await for (final chunk in response.data!.stream) {
        sink.add(chunk);
        receivedLength += chunk.length;
        if (totalLength > 0) {
          _updateState(
            progressNotifier.value.copyWith(
              downloadProgress: receivedLength / totalLength,
            ),
          );
          _updateNotificationProgress(
            "YakushiinPlayer 下载中",
            progressNotifier.value.nowHandlingName,
          );
        }
      }
    } finally {
      await sink.flush();
      await sink.close();
    }

    // md5 校验（文件名即期望 md5），失败删除临时文件由重试逻辑从零重下
    final actualMd5 = await _fileMd5(downloadCacheFile);
    if (actualMd5 != md5) {
      final size = await downloadCacheFile.length();
      await downloadCacheFile.delete();
      throw Exception("MD5 校验失败（期望 $md5，实际 $actualMd5，大小 $size 字节）");
    }
    await _moveToMusicDir(downloadCacheFile, md5, sep);
    yakushiinLogger.i("下载文件:$url<=>>$md5 完成（$receivedLength 字节，md5 校验通过）");
  }

  /// 流式计算文件 md5，避免大文件一次性读入内存
  Future<String> _fileMd5(File file) async {
    final output = _DigestSink();
    final input = crypto.md5.startChunkedConversion(output);
    await for (final chunk in file.openRead()) {
      input.add(chunk);
    }
    input.close();
    final digest = output.digest;
    if (digest == null) {
      throw Exception("计算文件 MD5 失败:${file.path}");
    }
    return digest.toString();
  }

  /// 校验完成后从缓存目录搬运到音乐目录（缓存目录与外部存储可能不同分区，用复制）
  Future<void> _moveToMusicDir(File cacheFile, String md5, String sep) async {
    if (!await yakushiinRuntimeEnvironment.musicDir.exists()) {
      await yakushiinRuntimeEnvironment.musicDir.create(recursive: true);
    }
    await cacheFile.copy(
      "${yakushiinRuntimeEnvironment.musicDir.path}$sep$md5",
    );
    await cacheFile.delete();
  }

  /// 文件存在且非空才视为可用（0 字节文件视为未下载，重新拉取）
  Future<bool> _isUsableFile(File file) async {
    try {
      return await file.exists() && await file.length() > 0;
    } catch (e) {
      return false;
    }
  }

  /// 主流程：拉取歌单 -> 落库 -> 后台逐个下载（自动重试） -> 清理
  ///
  /// 立即返回，流程在后台执行，进度通过 [progressNotifier] 暴露。
  /// 返回 false 表示未启动（已在同步中或网关拉取失败）。
  Future<bool> startSync() async {
    if (_running) {
      yakushiinLogger.w("已有同步任务在运行，忽略本次请求");
      return false;
    }
    _running = true;
    _lastNotifiedProgress = -1;
    _updateState(
      const YakushiinDownloadState(
        running: true,
        nowHandlingName: "正在从网关拉取歌单信息...",
        message: "",
      ),
    );

    // 后台执行完整流程，不阻塞调用方 UI
    unawaited(_runSync());
    return true;
  }

  Future<void> _runSync() async {
    var ok = false;
    String failMessage = "";
    try {
      await _initNotifications();
      await _startForegroundService("YakushiinPlayer 下载中", "正在从网关拉取歌单信息...");

      final v2Msg = await NoaPlayerV2Msg().getNoaHandlerVideoListV2();
      if (!v2Msg.isSuccess) {
        failMessage =
            "从网关拉取歌单信息失败！服务器返回：${v2Msg.statusCode} | ${v2Msg.statusMessage}";
        yakushiinLogger.e("⛔$failMessage");
        _updateState(
          progressNotifier.value.copyWith(
            running: false,
            success: false,
            message: failMessage,
          ),
        );
        await _finishNotification("⛔同步失败", failMessage);
        BotToast.showSimpleNotification(
          duration: const Duration(seconds: 3),
          hideCloseButton: false,
          backgroundColor: Colors.pink[200],
          title: "⛔$failMessage",
          titleStyle: styleFontSimkai,
        );
        return;
      }

      var gatewayMusicTotalInt = 0;
      for (var playList in v2Msg.playList!) {
        gatewayMusicTotalInt += playList.musicList!.length;
      }
      yakushiinLogger.i("网关歌曲清单数量:$gatewayMusicTotalInt");

      // 原子化写入歌单，避免 clear+逐条add 长窗口及中途退出导致丢失
      try {
        final box = yakushiinRuntimeEnvironment.dataEngineForV2PlayList;
        final putMap = <String, NoaPlayerV2PlayList>{
          for (var p in v2Msg.playList!)
            if (p.playListName != null && p.playListName!.isNotEmpty)
              p.playListName!: p,
        };
        await box.clear();
        await box.putAll(putMap);
        yakushiinLogger.i("同步写入歌单 ${putMap.length} 个，当前总数 ${box.length}");
      } catch (e) {
        failMessage = "同步写入歌单失败：$e";
        yakushiinLogger.e("⛔$failMessage");
        _updateState(
          progressNotifier.value.copyWith(
            running: false,
            success: false,
            message: failMessage,
          ),
        );
        await _finishNotification("⛔同步失败", failMessage);
        BotToast.showSimpleNotification(
          duration: const Duration(seconds: 3),
          hideCloseButton: false,
          backgroundColor: Colors.pink[200],
          title: "⛔$failMessage",
          titleStyle: styleFontSimkai,
        );
        return;
      }

      // 统计需要下载的文件总数（音乐 + 字幕）
      var totalCount = 0;
      for (var playList in v2Msg.playList!) {
        for (var music in playList.musicList!) {
          totalCount++;
          if (music.subTitleMd5 != null && music.subTitleMd5!.isNotEmpty) {
            totalCount++;
          }
        }
      }
      var doneCount = 0;
      _updateState(
        progressNotifier.value.copyWith(
          totalCount: totalCount,
          doneCount: 0,
          message: "",
        ),
      );

      // 初始以本次拉取结果为最新网关数据，复核期间会更新
      _latestV2Msg = v2Msg;
      var skippedCount = 0;
      for (var i = 0; i < v2Msg.playList!.length; i++) {
        for (var music in v2Msg.playList![i].musicList!) {
          // 音乐
          var thisMusicVideoFile = File(
            "${yakushiinRuntimeEnvironment.musicDir.path}${Platform.pathSeparator}${music.videoMd5}",
          );
          if (!await _isUsableFile(thisMusicVideoFile)) {
            _updateState(
              progressNotifier.value.copyWith(
                nowHandlingName: "【音乐】：=> ${music.videoName}",
                downloadProgress: 0,
              ),
            );
            final downloadOk = await _downloadWithRetry(
              "${music.videoUrl}",
              "${music.videoMd5}",
              "${music.videoName}",
              () => _isMusicStillInGateway(music),
            );
            if (!downloadOk) {
              // 网关已删除：跳过，不重试，收尾时按游离文件清理
              skippedCount++;
              doneCount++;
              _updateState(
                progressNotifier.value.copyWith(
                  skippedCount: skippedCount,
                  doneCount: doneCount,
                  clearDownloadProgress: true,
                ),
              );
              // 网关已删除该音乐，其字幕也不再处理
              if (music.subTitleMd5 != null && music.subTitleMd5!.isNotEmpty) {
                skippedCount++;
                doneCount++;
                _updateState(
                  progressNotifier.value.copyWith(
                    skippedCount: skippedCount,
                    doneCount: doneCount,
                    clearDownloadProgress: true,
                  ),
                );
              }
              continue;
            }
          }
          doneCount++;
          _updateState(
            progressNotifier.value.copyWith(
              doneCount: doneCount,
              clearDownloadProgress: true,
            ),
          );

          // 字幕
          if (music.subTitleMd5 != null && music.subTitleMd5!.isNotEmpty) {
            var thisMusicSubTitleFile = File(
              "${yakushiinRuntimeEnvironment.musicDir.path}${Platform.pathSeparator}${music.subTitleMd5}",
            );
            if (!await _isUsableFile(thisMusicSubTitleFile)) {
              _updateState(
                progressNotifier.value.copyWith(
                  nowHandlingName:
                      "【字幕】：=> ${music.videoName}-${music.subTitleName}",
                  downloadProgress: 0,
                ),
              );
              final downloadOk = await _downloadWithRetry(
                "${music.subTitleUrl}",
                "${music.subTitleMd5}",
                "${music.videoName}-${music.subTitleName}",
                () => _isMusicStillInGateway(music),
              );
              if (!downloadOk) {
                // 网关已删除：跳过，不重试
                skippedCount++;
                doneCount++;
                _updateState(
                  progressNotifier.value.copyWith(
                    skippedCount: skippedCount,
                    doneCount: doneCount,
                    clearDownloadProgress: true,
                  ),
                );
                continue;
              }
            }
            doneCount++;
            _updateState(
              progressNotifier.value.copyWith(
                doneCount: doneCount,
                clearDownloadProgress: true,
              ),
            );
          }
        }
      }

      // 落库以最新一次成功拉取的网关数据为准（复核期间网关可能有增删）
      try {
        final box = yakushiinRuntimeEnvironment.dataEngineForV2PlayList;
        final fresh = _latestV2Msg ?? v2Msg;
        final putMap = <String, NoaPlayerV2PlayList>{
          for (var p in fresh.playList!)
            if (p.playListName != null && p.playListName!.isNotEmpty)
              p.playListName!: p,
        };
        await box.clear();
        await box.putAll(putMap);
        yakushiinLogger.i("同步收尾落库歌单 ${putMap.length} 个，当前总数 ${box.length}");
      } catch (e) {
        yakushiinLogger.e("同步收尾落库歌单失败：$e");
      }

      // 清空缓存文件夹
      if (await yakushiinRuntimeEnvironment.cacheDir.exists()) {
        await yakushiinRuntimeEnvironment.cacheDir.delete(recursive: true);
      }
      if (!await yakushiinRuntimeEnvironment.cacheDir.exists()) {
        await yakushiinRuntimeEnvironment.cacheDir.create();
      }
      // 清空没有 md5 索引的文件（以最新一次成功拉取的网关歌单为准，
      // 网关已删除歌曲的本地文件在此按游离文件统一删除）
      var matchMusicMd5Count = 0;
      var matchSubTitleMd5Count = 0;
      var matchDeleteCount = 0;
      final freshForCleanup = _latestV2Msg ?? v2Msg;
      // 网关仍然引用的文件名集合（跳过空 md5，字幕字段允许为空）
      final validVideoNames = <String>{};
      final validSubTitleNames = <String>{};
      for (var playList in freshForCleanup.playList ?? []) {
        for (var music in playList.musicList ?? []) {
          final videoMd5 = music.videoMd5;
          if (videoMd5 != null && videoMd5.isNotEmpty) {
            validVideoNames.add(videoMd5);
          }
          final subTitleMd5 = music.subTitleMd5;
          if (subTitleMd5 != null && subTitleMd5.isNotEmpty) {
            validSubTitleNames.add(subTitleMd5);
          }
        }
      }
      var files = yakushiinRuntimeEnvironment.musicDir.listSync();
      for (var file in files) {
        if (file is File && await file.exists()) {
          final fileName = file.path.split(Platform.pathSeparator).last;
          if (validVideoNames.contains(fileName)) {
            matchMusicMd5Count++;
          } else if (validSubTitleNames.contains(fileName)) {
            matchSubTitleMd5Count++;
          } else {
            yakushiinLogger.w("删除游离索引文件:${file.path}");
            matchDeleteCount++;
            await file.delete();
          }
        }
      }
      yakushiinLogger.i("音乐匹配计数:$matchMusicMd5Count");
      yakushiinLogger.i("字幕匹配计数:$matchSubTitleMd5Count");
      yakushiinLogger.i("游离删除计数:$matchDeleteCount");

      ok = true;
      final skippedInState = progressNotifier.value.skippedCount;
      _updateState(
        progressNotifier.value.copyWith(
          running: false,
          success: true,
          nowHandlingName: "全部处理完成!",
          clearDownloadProgress: true,
          message:
              "全部同步完成${skippedInState > 0 ? "（跳过网关已删除文件 $skippedInState 个）" : ""}",
        ),
      );
      await _finishNotification(
        "✅全部同步完成",
        skippedInState > 0
            ? "已跳过网关已删除文件 $skippedInState 个，本地游离文件已清理"
            : "本地歌单已经成功和网关同步啦~",
      );
      BotToast.showSimpleNotification(
        duration: const Duration(seconds: 3),
        hideCloseButton: false,
        backgroundColor: Colors.green[300],
        title:
            "✅全部同步完成！${skippedInState > 0 ? "（跳过网关已删除文件 $skippedInState 个）" : ""}",
        titleStyle: styleFontSimkai,
      );
    } catch (e) {
      failMessage = "同步流程异常：$e";
      yakushiinLogger.e("⛔$failMessage");
      _updateState(
        progressNotifier.value.copyWith(
          running: false,
          success: false,
          message: failMessage,
        ),
      );
      await _finishNotification("⛔同步失败", failMessage);
      BotToast.showSimpleNotification(
        duration: const Duration(seconds: 3),
        hideCloseButton: false,
        backgroundColor: Colors.pink[200],
        title: "⛔$failMessage",
        titleStyle: styleFontSimkai,
      );
    } finally {
      _running = false;
      yakushiinLogger.i("同步任务结束 ok:$ok $failMessage");
    }
  }
}

/// 收集 chunked md5 转换结果的简单 Sink
class _DigestSink implements Sink<crypto.Digest> {
  crypto.Digest? digest;

  @override
  void add(crypto.Digest data) {
    digest = data;
  }

  @override
  void close() {}
}
