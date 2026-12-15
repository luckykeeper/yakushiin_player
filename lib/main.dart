// yakushiin_player
// @CreateTime    : 2025/03/28 21:57
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:async';
import 'dart:io';

import 'package:adaptive_theme/adaptive_theme.dart';
import 'package:audio_service/audio_service.dart';
import 'package:audio_session/audio_session.dart';
import 'package:bot_toast/bot_toast.dart';
import 'package:disable_battery_optimization/disable_battery_optimization.dart';
import 'package:flutter/material.dart';
import 'package:flutter_localizations/flutter_localizations.dart';
import 'package:flutter_native_splash/flutter_native_splash.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_smart_dialog/flutter_smart_dialog.dart';
import 'package:media_kit/media_kit.dart';
import 'package:window_manager/window_manager.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/yakushiin_audio_session.dart';
import 'package:yakushiin_player/model/yakushiin_background_player.dart';
import 'package:yakushiin_player/model/yakushiin_deeplink.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';
import 'package:yakushiin_player/page/settings_page.dart';
import 'package:yakushiin_player/page/sync_page.dart';
import 'package:yakushiin_player/page/welcome_page.dart';
import 'package:yakushiin_player/page/yakushiin_player.dart';
import 'package:yakushiin_player/services/noa_p2p_bridge.dart';
import 'package:yakushiin_player/theme/font.dart';

void main() async {
  WidgetsBinding widgetsBinding = WidgetsFlutterBinding.ensureInitialized();
  FlutterNativeSplash.preserve(widgetsBinding: widgetsBinding);
  await yakushiinRuntimeEnvironment.init();
  // 应用播放页调试区日志级别设置（默认 INFO；日志文件仍记录全量日志）
  yakushiinLogBuffer.setMinLevel(loadSavedLogLevel());

  // 配置音频会话（必须在 MediaKit 初始化之前），按配置的声音通道应用；
  // 失败时回退音乐通道，避免移动端因音频会话配置异常卡在启动阶段
  final session = await AudioSession.instance;
  try {
    await session.configure(
      buildAudioSessionConfiguration(currentAudioChannel),
    );
  } catch (e) {
    yakushiinLogger.e("应用声音通道配置失败，回退音乐通道：$e");
    try {
      await session.configure(const AudioSessionConfiguration.music());
    } catch (e2) {
      yakushiinLogger.e("配置音乐通道音频会话失败：$e2");
    }
  }
  //  // 配置 AudioSession
  //   final session = await AudioSession.instance;
  //   await session.configure(AudioSessionConfiguration(
  //     // 音频类型为播放
  //     avAudioSessionCategory: AVAudioSessionCategory.playback,
  //     // iOS 选项：允许混响，但不允许其他应用打断
  //     avAudioSessionCategoryOptions: AVAudioSessionCategoryOptions.allowBluetooth,
  //     // Android 音频属性：媒体播放，允许混响
  //     androidAudioAttributes: const AndroidAudioAttributes(
  //       contentType: AndroidAudioContentType.music,
  //       flags: AndroidAudioFlags.none,
  //       usage: AndroidAudioUsage.media,
  //     ),
  //     // Android 音频焦点策略：请求焦点，允许混响，自动暂停/恢复
  //     androidAudioFocusGainType: AndroidAudioFocusGainType.gain,ad
  //     androidWillPauseWhenDucked: true, // 如果希望 ducking 时暂停而不是降低音量，设为 true
  //   ));

  final savedThemeMode = await AdaptiveTheme.getThemeMode();
  if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
    await windowManager.ensureInitialized();
    WindowOptions windowOptions = const WindowOptions(
      size: Size(680, 720),
      minimumSize: Size(680, 720),
      center: true,
      backgroundColor: Colors.transparent,
      skipTaskbar: false,
      titleBarStyle: TitleBarStyle.hidden,
    );
    windowManager.waitUntilReadyToShow(windowOptions, () async {
      await windowManager.show();
      await windowManager.focus();
    });
  }
  await yakushiinLoggerInstance.loggerInit();
  // if (yakushiinRuntimeEnvironment.isAndroidPlatform) {
  //   await FlutterBackground.hasPermissions;
  // final androidConfig = FlutterBackgroundAndroidConfig(
  //   notificationTitle: "YakuShiinPlayer",
  //   notificationText: "播放器正在后台播放音乐",
  //   notificationImportance: AndroidNotificationImportance.high,
  // );
  // bool result = await FlutterBackground.initialize(
  //   androidConfig: androidConfig,
  // );
  // yakushiinLogger.i("后台服务初始化结果：$result");
  // bool hasPermissions = await FlutterBackground.hasPermissions;
  // yakushiinLogger.i("后台服务权限：$hasPermissions");
  // if (result) {
  //   bool result = await FlutterBackground.enableBackgroundExecution();
  //   yakushiinLogger.i("后台服务启动结果：$result");
  //   yakushiinLogger.i(
  //     "后台服务启动验证：${FlutterBackground.isBackgroundExecutionEnabled}",
  //   );
  // }
  // }
  yakushiinBackgroundPlayerHandler = await AudioService.init(
    builder: () => MediaKitAudioHandler(),
    config: const AudioServiceConfig(
      androidNotificationChannelId: 'site.luckykeeper.yakushiin_player',
      androidNotificationChannelName: 'YakushiinPlayer',
      androidNotificationOngoing: true,
      androidStopForegroundOnPause: true,
      // 可以添加更多配置，如通知图标等
      // androidNotificationIcon: 'mipmap/ic_launcher',
    ),
  );

  // 导航声音通道下随播放状态申请/释放音频焦点（音乐通道与 iOS 保持原有行为）
  bool? lastAudioServicePlaying;
  yakushiinBackgroundPlayerHandler.playbackState.listen((state) {
    final playing =
        state.playing &&
        state.processingState != AudioProcessingState.idle &&
        state.processingState != AudioProcessingState.completed;
    if (lastAudioServicePlaying != playing) {
      lastAudioServicePlaying = playing;
      yakushiinLogger.i(
        "AudioService playbackState => playing:$playing processing:${state.processingState} controls:${state.controls.length}",
      );
    }
    unawaited(syncAudioSessionFocusWithPlayback(playing));
  });
  AudioService.asyncError.listen((error) {
    yakushiinLogger.e("AudioService 异步错误: $error");
  });

  MediaKit.ensureInitialized();
  //  yakushiinBackgroundPlayerHandler = await AudioService.init(
  //   builder: () => AudioPlayerHandler(),
  //   config: const AudioServiceConfig(
  //     androidNotificationChannelId: 'com.ryanheise.myapp.channel.audio',
  //     androidNotificationChannelName: 'Audio playback',
  //     androidNotificationOngoing: true,
  //   ),
  // );
  runApp(ProviderScope(child: YakushiinPlayer(savedThemeMode: savedThemeMode)));
  // 首帧完成后再执行不影响启动展示的任务：避免移动端在 runApp 前被网络连接、
  // 系统电池优化设置页跳转等耗时操作阻塞，表现为开屏一直卡在原生 splashscreen
  WidgetsBinding.instance.addPostFrameCallback((_) {
    unawaited(syncDeepLinkRegistration());
    unawaited(_restoreP2PFromSavedSetting());
    unawaited(_checkAndroidBatteryOptimization());
  });
}

/// 启动时恢复组网设置（放到首帧之后执行，避免原生启动图被网络连接阻塞）
Future<void> _restoreP2PFromSavedSetting() async {
  try {
    final savedP2P = yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
        .getAt(0);
    if (savedP2P?.p2pEnabled != true) {
      return;
    }
    final musicFiles =
        yakushiinRuntimeEnvironment.musicDir
            .listSync()
            .whereType<File>()
            .map((f) => f.path.split(Platform.pathSeparator).last)
            .where((name) => RegExp(r'^[0-9a-fA-F]{32}$').hasMatch(name))
            .toList();
    await NoaP2PBridge.instance.apply(
      enabled: true,
      token: savedP2P!.gatewayToken,
      apiUrl: savedP2P.gatewayAddress,
      deviceId: "",
      deviceName:
          savedP2P.p2pDeviceId.isNotEmpty
              ? savedP2P.p2pDeviceId
              : "YakushiinPlayer",
      musicDir: yakushiinRuntimeEnvironment.musicDir.path,
    );
    await NoaP2PBridge.instance.setAllowedMD5s(musicFiles);
  } catch (e) {
    yakushiinLogger.w("启动时恢复组网设置失败：$e");
  }
}

/// Android 电池优化引导（放到首帧之后执行，避免启动阶段跳转系统设置页卡启动图）
Future<void> _checkAndroidBatteryOptimization() async {
  if (!yakushiinRuntimeEnvironment.isAndroidPlatform) {
    return;
  }
  try {
    bool? isBatteryOptimizationDisabled =
        await DisableBatteryOptimization.isBatteryOptimizationDisabled;
    yakushiinLogger.i("Android 系统电池优化状态关闭情况:$isBatteryOptimizationDisabled");
    if (isBatteryOptimizationDisabled != true) {
      await DisableBatteryOptimization.showDisableBatteryOptimizationSettings();
    }
    bool? isManBatteryOptimizationDisabled =
        await DisableBatteryOptimization
            .isManufacturerBatteryOptimizationDisabled;
    if (isManBatteryOptimizationDisabled == true) {
      // 没有开启电池优化
      yakushiinLogger.i(
        "Android 厂商电池优化状态关闭情况:$isManBatteryOptimizationDisabled",
      );
    } else {
      await DisableBatteryOptimization.showDisableManufacturerBatteryOptimizationSettings(
        "温馨提示",
        "设备开启了厂商电池优化功能，为正常运行，请将本软件添加到白名单喵",
      );
    }
  } catch (e) {
    yakushiinLogger.w("Android 电池优化检查失败：$e");
  }
}

class YakushiinPlayer extends ConsumerWidget {
  final AdaptiveThemeMode? savedThemeMode;
  const YakushiinPlayer({super.key, this.savedThemeMode});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
      windowManager.setTitle("YakuShiinPlayer By Luckykeeper");
    }
    final botToastBuilder = BotToastInit();
    final smartDailogBuilder = FlutterSmartDialog.init();
    return AdaptiveTheme(
      light: ThemeData(
        useMaterial3: true,
        brightness: Brightness.light,
        colorScheme: const ColorScheme.light(
          primary: Colors.cyan,
          surfaceContainerLow: Color(0xFFF2FBFC),
        ),
        fontFamily: fontSimkaiFamily,
      ),
      dark: ThemeData(
        useMaterial3: true,
        brightness: Brightness.dark,
        colorScheme: const ColorScheme.dark(
          primary: Colors.cyan,
          surfaceContainerLow: Color(0xFF152324),
        ),
        fontFamily: fontSimkaiFamily,
      ),
      initial: savedThemeMode ?? AdaptiveThemeMode.system,
      builder:
          (theme, darkTheme) => MaterialApp(
            // 新版的颜色问题 - Breaking Change
            // https://docs.flutter.dev/release/breaking-changes/new-color-scheme-roles
            // 过渡方案：手动指定颜色，使版本间效果接近一致
            localizationsDelegates: const [
              GlobalMaterialLocalizations.delegate,
              GlobalWidgetsLocalizations.delegate,
              GlobalCupertinoLocalizations.delegate,
            ],
            supportedLocales: const [Locale('en'), Locale('zh')],
            theme: theme,
            darkTheme: darkTheme,
            navigatorObservers: [
              BotToastNavigatorObserver(),
              FlutterSmartDialog.observer,
            ],
            builder: (context, child) {
              child = botToastBuilder(context, child);
              child = smartDailogBuilder(context, child);
              return child;
            },

            routes: {
              "/": (context) => const WelcomePage(),
              "/syncPlayList": (context) => const SyncPlayListPage(),
              "/settings": (context) => const SettingsPage(),
              "/yakushiinPlayer": (context) => const YakushiinPlayerPage(),
            },
          ),
      debugShowFloatingThemeButton: true,
    );
  }
}
