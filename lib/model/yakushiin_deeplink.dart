// yakushiin_player
// @CreateTime    : 2026/09/11
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:io';

import 'package:flutter/services.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';

/// 与 MainActivity.kt 约定的 MethodChannel
const MethodChannel yakushiinDeepLinkChannel = MethodChannel(
  "site.luckykeeper.yakushiin_player/deeplink",
);

/// 是否支持运行时启停深链接注册
///
/// Android 通过 activity-alias 动态启用/禁用；
/// iOS 的 URL scheme 只能由 Info.plist 静态注册，系统不支持注销。
bool get deepLinkDynamicRegistrationSupported => Platform.isAndroid;

/// 通知 Android 侧启用/停用 lys:// 深链接别名组件
Future<void> setDeepLinkEnabled(bool enabled) async {
  if (!deepLinkDynamicRegistrationSupported) {
    return;
  }
  try {
    await yakushiinDeepLinkChannel.invokeMethod<void>(
      "setDeepLinkEnabled",
      enabled,
    );
    yakushiinLogger.i("lys:// 深链接注册状态：${enabled ? "已开启" : "已关闭"}");
  } catch (e) {
    yakushiinLogger.e("设置 lys:// 深链接注册状态失败：$e");
  }
}

/// 启动时按数据库配置同步一次系统注册状态
Future<void> syncDeepLinkRegistration() async {
  if (!deepLinkDynamicRegistrationSupported) {
    return;
  }
  bool enabled = false;
  try {
    enabled =
        yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
            .getAt(0)
            ?.deepLinkEnabled ??
        false;
  } catch (e) {
    yakushiinLogger.e("读取 lys:// 深链接配置失败：$e");
  }
  await setDeepLinkEnabled(enabled);
}
