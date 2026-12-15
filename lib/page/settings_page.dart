// yakushiin_player
// @CreateTime    : 2025/03/28 23:52
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:async';
import 'dart:io';

import 'package:bot_toast/bot_toast.dart';
import 'package:flutter/material.dart';
import 'package:window_manager/window_manager.dart';
import 'package:yakushiin_player/model/gateway_setting.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/yakushiin_audio_session.dart';
import 'package:yakushiin_player/model/yakushiin_background_player.dart';
import 'package:yakushiin_player/model/yakushiin_deeplink.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';
import 'package:yakushiin_player/services/noa_p2p_bridge.dart';
import 'package:yakushiin_player/services/app_updater.dart';
import 'package:yakushiin_player/subfunction/launch_url.dart';
import 'package:yakushiin_player/theme/font.dart';
import 'package:yakushiin_player/yakushiin_widgets/custom_switch_with_description.dart';
import 'package:yakushiin_player/yakushiin_widgets/p2p_status_table.dart';
import 'package:yakushiin_player/yakushiin_widgets/sys_info_bar.dart';

class SettingsPage extends StatefulWidget {
  const SettingsPage({super.key});

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  TextEditingController gatewayAddressController = TextEditingController();
  TextEditingController gatewayTokenController = TextEditingController();
  TextEditingController weatherApiTokenController = TextEditingController();
  TextEditingController p2pDeviceIdController = TextEditingController();
  TextEditingController updaterProxyPrefixController = TextEditingController();
  bool updaterChecking = false;
  bool tvMode = false;
  String anime4kMode = "off";
  String audioChannel = audioChannelMusic;
  bool deepLinkEnabled = false;
  bool p2pEnabled = false;
  String p2pDeviceId = '';
  String debugLogLevelName = yakushiinDefaultLogLevelName;
  P2PStatus _p2pStatus = const P2PStatus();
  Timer? _p2pTimer;
  final GlobalKey _formKey = GlobalKey<FormState>();

  // Anime4K 设置档位：off / Fast / HQ（A/B/C 模式由播放器根据视频分辨率动态决定）
  static const Map<String, String> _anime4kModeLabels = {
    "off": "关闭",
    "Fast": "快速（性能优先，适合较低端 GPU）",
    "HQ": "高质量（画质优先，需要较强 GPU）",
  };

  // 声音通道档位：导航通道仅在移动端提供
  static const Map<String, String> _audioChannelLabels = {
    audioChannelMusic: "音乐（默认）",
    audioChannelNavigation: "导航",
  };

  /// 兼容旧版取值（A_HQ/B_HQ/C_HQ → HQ，*_Fast → Fast），未知值按关闭处理
  /// （与播放页 _parseAnime4kQuality 的解析保持一致）
  String _coerceAnime4kMode(String raw) {
    if (raw == "off" || raw.isEmpty) {
      return "off";
    }
    if (raw == "Fast" || raw.endsWith("_Fast")) {
      return "Fast";
    }
    if (raw == "HQ" || raw.endsWith("_HQ")) {
      return "HQ";
    }
    return "off";
  }

  @override
  void dispose() {
    gatewayAddressController.dispose();
    gatewayTokenController.dispose();
    weatherApiTokenController.dispose();
    p2pDeviceIdController.dispose();
    updaterProxyPrefixController.dispose();
    _p2pTimer?.cancel();
    super.dispose();
  }

  @override
  void initState() {
    super.initState();

    Timer(Duration(milliseconds: 1), () async {
      try {
        final savedProxyPrefix = await AppUpdater.instance.getProxyPrefix();
        if (!mounted) return;
        setState(() {
          debugLogLevelName = loadSavedLogLevelName();
          gatewayAddressController.text =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.gatewayAddress ??
              "";
          gatewayTokenController.text =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.gatewayToken ??
              "";
          weatherApiTokenController.text =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.weatherApiToken ??
              "";
          tvMode =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.tvMode ??
              false;
          anime4kMode = _coerceAnime4kMode(
            yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                    .getAt(0)
                    ?.anime4kMode ??
                "off",
          );
          audioChannel =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.audioChannel ??
              audioChannelMusic;
          deepLinkEnabled =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.deepLinkEnabled ??
              false;
          p2pEnabled =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.p2pEnabled ??
              false;
          p2pDeviceId =
              yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
                  .getAt(0)
                  ?.p2pDeviceId ??
              "";
          p2pDeviceIdController.text = p2pDeviceId;
          updaterProxyPrefixController.text = savedProxyPrefix;
        });
      } catch (e) {
        yakushiinLogger.e("initState 拉取网关配置失败或尚未配置过网关信息！异常信息：$e");
      }
    });
    _p2pTimer = Timer.periodic(const Duration(seconds: 3), (_) async {
      final status = await NoaP2PBridge.instance.status();
      if (!mounted) return;
      setState(() => _p2pStatus = status);
    });
  }

  Future<void> _checkForUpdate() async {
    if (updaterChecking) return;
    setState(() => updaterChecking = true);
    final prefix = updaterProxyPrefixController.text.trim();
    await AppUpdater.instance.setProxyPrefix(prefix);
    try {
      final info = await AppUpdater.instance.checkLatest(prefix: prefix);
      if (!mounted) return;
      if (!AppUpdater.instance.isNewer(info.version, appVersion)) {
        BotToast.showSimpleNotification(title: "已是最新版本（$appVersion）");
        return;
      }
      final confirmed = await showDialog<bool>(
        context: context,
        builder:
            (ctx) => AlertDialog(
              title: Text("发现新版本 ${info.version}", style: styleFontSimkaiBold),
              content: SingleChildScrollView(
                child: Text(
                  "当前版本：$appVersion\n最新版本：${info.version}\n\n${info.notes}",
                  style: styleFontSimkai,
                ),
              ),
              actions: [
                TextButton(
                  onPressed: () => Navigator.of(ctx).pop(false),
                  child: Text("取消", style: styleFontSimkai),
                ),
                TextButton(
                  onPressed: () => Navigator.of(ctx).pop(true),
                  child: Text("立即更新", style: styleFontSimkai),
                ),
              ],
            ),
      );
      if (confirmed != true || !mounted) return;
      if (!info.hasAsset) {
        await launchUrlWithBrowser(info.pageUrl);
        return;
      }
      final dir = yakushiinRuntimeEnvironment.appCacheDirectory;
      final downloadDir = Directory(
        '${dir.path}${Platform.pathSeparator}updater',
      );
      BotToast.showSimpleNotification(title: "正在下载更新包…");
      final path = await AppUpdater.instance.download(info, downloadDir);
      if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
        final appDir = File(Platform.resolvedExecutable).parent.path;
        await AppUpdater.instance.install(path, targetDir: appDir);
        // 更新脚本已启动，退出主程序让脚本替换文件并重启
        exit(0);
      }
      await AppUpdater.instance.install(path);
    } catch (e) {
      yakushiinLogger.e("检查更新失败: $e");
      if (mounted) {
        BotToast.showSimpleNotification(title: "检查更新失败：$e");
      }
    } finally {
      if (mounted) setState(() => updaterChecking = false);
    }
  }

  Widget _updateSection() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text("版本更新", style: styleFontSimkaiBold),
        const SizedBox(height: 6),
        TextField(
          controller: updaterProxyPrefixController,
          style: styleFontSimkai,
          contextMenuBuilder: _simkaiContextMenu,
          decoration: InputDecoration(
            labelText: "代理前缀",
            border: const OutlineInputBorder(),
            helperText: "点击下方“保存网关数据到数据库”后生效；检查更新与下载更新包时使用",
            helperStyle: styleFontSimkai,
          ),
        ),
        const SizedBox(height: 8),
        ElevatedButton(
          onPressed: updaterChecking ? null : _checkForUpdate,
          child: Text(
            updaterChecking ? "正在检查…" : "检查更新（当前 $appVersion）",
            style: styleFontSimkai,
          ),
        ),
      ],
    );
  }

  /// 输入框长按菜单（剪切/复制/粘贴/全选）统一使用楷体
  Widget _simkaiContextMenu(BuildContext context, EditableTextState state) {
    return DefaultTextStyle(
      style: const TextStyle(fontFamily: fontSimkaiFamily),
      child: AdaptiveTextSelectionToolbar.editableText(
        editableTextState: state,
      ),
    );
  }

  String _p2pStatusText() {
    if (!p2pEnabled) return "组网状态：关闭";
    if (!_p2pStatus.enabled) {
      return _p2pStatus.lastError.isNotEmpty
          ? "组网状态：启动失败（${_p2pStatus.lastError}）"
          : "组网状态：已开启，等待连接";
    }
    final peerSummary =
        _p2pStatus.peerTypes.isEmpty
            ? ''
            : '（${_p2pStatus.peerTypes.values.join('/')}）';
    return "组网状态：${_p2pStatus.connected ? '已连接' : '未连接'} · 本机 ${_p2pStatus.shortDeviceId} · ${_p2pStatus.displayConnectionType} / 对端 ${_p2pStatus.peers.length}$peerSummary${_p2pStatus.lastError.isNotEmpty ? ' · ${_p2pStatus.lastError}' : ''}";
  }

  @override
  Widget build(BuildContext context) {
    // Size scrSize = MediaQuery.of(context).size;
    return Scaffold(
      appBar: AppBar(
        title: GestureDetector(
          child: Row(
            children: [
              Text("设置", style: styleFontSimkaiBold),
              Expanded(child: Text("")),
            ],
          ),
          onPanStart: (details) {
            if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
              windowManager.startDragging();
            }
          },
          onDoubleTap: () async {
            if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
              bool isMaximized = await windowManager.isMaximized();
              if (!isMaximized) {
                windowManager.maximize();
              } else {
                windowManager.unmaximize();
              }
            }
          },
        ),
        backgroundColor: Colors.cyan,
      ),
      body: ListView(
        children: [
          Column(
            children: [
              const Row(
                children: [
                  Text(
                    "设置网关连接参数ヾ(≧▽≦*)o",
                    style: TextStyle(
                      fontSize: 20,
                      fontFamily: fontSimkaiFamily,
                      fontWeight: FontWeight.bold,
                    ),
                  ),
                ],
              ),
              const Divider(),
              systemInfoBar,
              const Divider(),
              Form(
                key: _formKey,
                autovalidateMode: AutovalidateMode.onUserInteraction,
                child: Column(
                  children: [
                    TextFormField(
                      controller: gatewayAddressController,
                      style: styleFontSimkai,
                      contextMenuBuilder: _simkaiContextMenu,
                      decoration: InputDecoration(
                        labelText: "网关地址",
                        labelStyle: styleFontSimkai,
                        hintText: "请输入 noaHandler 或兼容网关的地址",
                        hintStyle: styleFontSimkai,
                        errorStyle: styleFontSimkai,
                        helperStyle: styleFontSimkai,
                        icon: Icon(Icons.api),
                      ),
                      validator: (v) {
                        return v!.trim().isNotEmpty ? null : "网关地址不能为空";
                      },
                    ),
                    TextFormField(
                      controller: gatewayTokenController,
                      style: styleFontSimkai,
                      contextMenuBuilder: _simkaiContextMenu,
                      decoration: InputDecoration(
                        labelText: "Token",
                        labelStyle: styleFontSimkai,
                        hintText: "网关通信 Token",
                        hintStyle: styleFontSimkai,
                        errorStyle: styleFontSimkai,
                        helperStyle: styleFontSimkai,
                        icon: Icon(Icons.lock),
                      ),
                      obscureText: true,
                      validator: (v) {
                        return v!.trim().length > 5 ? null : "token 长度过短";
                      },
                    ),
                    TextFormField(
                      controller: weatherApiTokenController,
                      style: styleFontSimkai,
                      contextMenuBuilder: _simkaiContextMenu,
                      decoration: InputDecoration(
                        labelText: "天气服务 API Key",
                        labelStyle: styleFontSimkai,
                        hintText: "OpenWeatherMap 的 Api Key 可不设置，此时无法使用天气功能",
                        hintStyle: styleFontSimkai,
                        errorStyle: styleFontSimkai,
                        helperStyle: styleFontSimkai,
                        icon: Icon(Icons.api_rounded),
                      ),
                      obscureText: true,
                    ),
                    Row(
                      children: [
                        CustomSwitchWithDescription(
                          value: tvMode,
                          onChanged: (value) {
                            setState(() => tvMode = value);
                          },
                          title: "电视模式",
                          description: '电视模式开关，当开启时，上下键的功能将会从默认的调整音量改变为上下切歌',
                          leading: const Icon(
                            Icons.tv,
                          ), // 与上方 TextFormField 的 icon 对齐
                          crossAxisAlignment: CrossAxisAlignment.start,
                        ),
                      ],
                    ),
                    Row(
                      children: [
                        const Icon(Icons.auto_awesome),
                        const SizedBox(width: 16),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text("Anime4K 超分模式", style: styleFontSimkai),
                              Text(
                                "对低分辨率动画上采样（Anime4K v4）。A/B/C 模式根据视频分辨率自动选择（≥1080p→A、720p→B、480p 及以下→C），仅在显示尺寸超过视频分辨率时启用。仅对动画风格视频有效，实拍等视频可能产生伪影。修改后播放中自动生效。",
                                style: styleFontSimkai,
                              ),
                              DropdownButton<String>(
                                value:
                                    _anime4kModeLabels.containsKey(anime4kMode)
                                        ? anime4kMode
                                        : "off",
                                isExpanded: true,
                                items:
                                    _anime4kModeLabels.entries
                                        .map(
                                          (e) => DropdownMenuItem(
                                            value: e.key,
                                            child: Text(
                                              e.value,
                                              style: styleFontSimkai,
                                            ),
                                          ),
                                        )
                                        .toList(),
                                onChanged: (value) {
                                  setState(() => anime4kMode = value ?? "off");
                                },
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                    Row(
                      children: [
                        const Icon(Icons.bug_report_outlined),
                        const SizedBox(width: 16),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text("播放页调试日志级别", style: styleFontSimkai),
                              Text(
                                "仅影响播放页运行日志区域的显示级别（默认 INFO），选择后立即生效并持久化；日志文件 yakushiinLogger.log 仍记录全量日志。",
                                style: styleFontSimkai,
                              ),
                              DropdownButton<String>(
                                value: yakushiinSelectableLogLevelNames
                                        .contains(debugLogLevelName)
                                    ? debugLogLevelName
                                    : yakushiinDefaultLogLevelName,
                                isExpanded: true,
                                items: yakushiinSelectableLogLevelNames
                                    .map(
                                      (name) => DropdownMenuItem(
                                        value: name,
                                        child: Text(
                                          name,
                                          style: styleFontSimkai,
                                        ),
                                      ),
                                    )
                                    .toList(),
                                onChanged: (value) async {
                                  final next =
                                      value ?? yakushiinDefaultLogLevelName;
                                  setState(() => debugLogLevelName = next);
                                  await saveLogLevelName(next);
                                },
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                    if (!yakushiinRuntimeEnvironment.isDesktopPlatform) ...[
                      const Divider(),
                      Row(
                        children: [
                          const Icon(Icons.volume_up),
                          const SizedBox(width: 16),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text("声音通道", style: styleFontSimkai),
                                Text(
                                  "导航通道下，导航播报时本应用不主动压低音量或暂停，尽量与导航保持同音量输出；受系统/车机限制，效果可能不完整。保存后生效。",
                                  style: styleFontSimkai,
                                ),
                                DropdownButton<String>(
                                  value:
                                      _audioChannelLabels.containsKey(
                                            audioChannel,
                                          )
                                          ? audioChannel
                                          : audioChannelMusic,
                                  isExpanded: true,
                                  items:
                                      _audioChannelLabels.entries
                                          .map(
                                            (e) => DropdownMenuItem(
                                              value: e.key,
                                              child: Text(
                                                e.value,
                                                style: styleFontSimkai,
                                              ),
                                            ),
                                          )
                                          .toList(),
                                  onChanged: (value) {
                                    setState(
                                      () =>
                                          audioChannel =
                                              value ?? audioChannelMusic,
                                    );
                                  },
                                ),
                              ],
                            ),
                          ),
                        ],
                      ),
                      if (yakushiinRuntimeEnvironment.isAndroidPlatform)
                        Row(
                          children: [
                            Expanded(
                              child: CustomSwitchWithDescription(
                                value: deepLinkEnabled,
                                onChanged: (value) {
                                  setState(() => deepLinkEnabled = value);
                                },
                                title: "注册 lys:// 链接",
                                description:
                                    "开启后系统可通过 lys:// 链接打开本应用（保存后生效，链接内容不会被执行）",
                                leading: const Icon(Icons.link),
                                crossAxisAlignment: CrossAxisAlignment.start,
                              ),
                            ),
                          ],
                        ),
                    ],
                    const Divider(),
                    Row(
                      children: [
                        Expanded(
                          child: CustomSwitchWithDescription(
                            value: p2pEnabled,
                            onChanged: (value) {
                              setState(() => p2pEnabled = value);
                            },
                            title: "组网同步",
                            description:
                                "开启后同步时优先从已直连/打洞的设备按 MD5 取文件，失败自动回落网关；默认关闭",
                            leading: const Icon(Icons.hub),
                            crossAxisAlignment: CrossAxisAlignment.start,
                          ),
                        ),
                      ],
                    ),
                    TextField(
                      controller: p2pDeviceIdController,
                      style: styleFontSimkai,
                      contextMenuBuilder: _simkaiContextMenu,
                      decoration: const InputDecoration(
                        labelText: "设备名称（友好名称）",
                        hintText: "如 客厅电脑、手机；留空默认使用设备 ID",
                        helperText:
                            "DeviceID 由本机密钥自动派生，无需填写；此名称会展示给同 Token 的其他设备",
                      ),
                      onChanged: (value) => p2pDeviceId = value.trim(),
                    ),
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            _p2pStatusText(),
                            style: TextStyle(
                              color:
                                  p2pEnabled && _p2pStatus.connected
                                      ? Colors.green
                                      : p2pEnabled
                                      ? Colors.orange
                                      : Colors.grey,
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 8),
                    P2PStatusTable(status: _p2pStatus),
                    Padding(
                      padding: const EdgeInsets.only(top: 28.0),
                      child: Column(
                        children: [
                          Row(
                            children: [
                              Expanded(
                                child: ElevatedButton(
                                  child: Padding(
                                    padding: const EdgeInsets.all(16.0),
                                    child: Text(
                                      "保存网关数据到数据库",
                                      style: styleFontSimkai,
                                    ),
                                  ),
                                  onPressed: () async {
                                    if ((_formKey.currentState as FormState)
                                        .validate()) {
                                      p2pDeviceId =
                                          p2pDeviceIdController.text.trim();
                                      try {
                                        // 代理前缀随设置页保存按钮一起持久化
                                        await AppUpdater.instance.setProxyPrefix(
                                          updaterProxyPrefixController.text
                                              .trim(),
                                        );
                                        // 使用固定 key 的原子 put 覆盖，避免 clear+add
                                        // 窗口期内播放页读到空配置
                                        await yakushiinRuntimeEnvironment
                                            .dataEngineForGatewaySetting
                                            .put(
                                              0,
                                              GatewaySetting(
                                                gatewayAddress:
                                                    gatewayAddressController
                                                        .text,
                                                gatewayToken:
                                                    gatewayTokenController.text,
                                                weatherApiToken:
                                                    weatherApiTokenController
                                                        .text,
                                                tvMode: tvMode,
                                                anime4kMode: anime4kMode,
                                                audioChannel: audioChannel,
                                                deepLinkEnabled:
                                                    deepLinkEnabled,
                                                p2pEnabled: p2pEnabled,
                                                p2pDeviceId: p2pDeviceId,
                                              ),
                                            );
                                        // 保存成功后立即应用（仅移动端生效）
                                        if (!yakushiinRuntimeEnvironment
                                            .isDesktopPlatform) {
                                          await applyAudioSessionConfiguration(
                                            channel: audioChannel,
                                          );
                                          // 正在播放时按新通道重新校准音频焦点
                                          await syncAudioSessionFocusWithPlayback(
                                            yakushiinBackgroundPlayerHandler
                                                .playbackState
                                                .value
                                                .playing,
                                            force: true,
                                          );
                                          await setDeepLinkEnabled(
                                            deepLinkEnabled,
                                          );
                                        }
                                        List<String> musicFiles = [];
                                        try {
                                          musicFiles =
                                              yakushiinRuntimeEnvironment
                                                  .musicDir
                                                  .listSync()
                                                  .whereType<File>()
                                                  .map(
                                                    (f) =>
                                                        f.path
                                                            .split(
                                                              Platform
                                                                  .pathSeparator,
                                                            )
                                                            .last,
                                                  )
                                                  .where(
                                                    (name) => RegExp(
                                                      r'^[0-9a-fA-F]{32}$',
                                                    ).hasMatch(name),
                                                  )
                                                  .toList();
                                        } catch (e) {
                                          yakushiinLogger.w(
                                            "读取本地 MD5 文件列表失败：$e",
                                          );
                                        }
                                        await NoaP2PBridge.instance.apply(
                                          enabled: p2pEnabled,
                                          token: gatewayTokenController.text,
                                          apiUrl: gatewayAddressController.text,
                                          deviceId: "",
                                          deviceName:
                                              p2pDeviceId.isNotEmpty
                                                  ? p2pDeviceId
                                                  : "YakushiinPlayer",
                                          musicDir:
                                              yakushiinRuntimeEnvironment
                                                  .musicDir
                                                  .path,
                                        );
                                        await NoaP2PBridge.instance
                                            .setAllowedMD5s(musicFiles);
                                        BotToast.showSimpleNotification(
                                          duration: const Duration(seconds: 2),
                                          hideCloseButton: false,
                                          backgroundColor: Colors.green[300],
                                          title: "✅更新网关配置信息成功！",
                                          titleStyle: styleFontSimkai,
                                        );
                                      } catch (e) {
                                        yakushiinLogger.e(
                                          "更新数据库网关信息失败！异常信息：$e",
                                        );
                                        BotToast.showSimpleNotification(
                                          duration: const Duration(seconds: 2),
                                          hideCloseButton: false,
                                          backgroundColor: Colors.pink[200],
                                          title: "⛔更新网关配置信息失败！异常信息：$e",
                                          titleStyle: styleFontSimkai,
                                        );
                                      }
                                    }
                                  },
                                ),
                              ),
                            ],
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
              ),
              const Divider(),
              _updateSection(),
            ],
          ),
        ],
      ),
    );
  }
}
