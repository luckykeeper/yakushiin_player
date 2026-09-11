// yakushiin_player
// @CreateTime    : 2026/09/11
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'package:audio_session/audio_session.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';

/// 声音通道：音乐（默认，标准媒体音频焦点）
const String audioChannelMusic = "music";

/// 声音通道：导航
///
/// Android 侧把音频焦点用途声明为导航（assistanceNavigationGuidance），
/// 让系统/车机在焦点层面把本应用按导航类处理；
/// iOS 侧附加 mixWithOthers，尽量与导航语音共存而不被打断。
const String audioChannelNavigation = "navigation";

/// 读取当前配置的声音通道，未配置或读取失败时按音乐处理
String get currentAudioChannel {
  try {
    return yakushiinRuntimeEnvironment.dataEngineForGatewaySetting
            .getAt(0)
            ?.audioChannel ??
        audioChannelMusic;
  } catch (e) {
    return audioChannelMusic;
  }
}

/// 当前是否处于导航声音通道
bool get isNavigationAudioChannel =>
    currentAudioChannel == audioChannelNavigation;

/// 根据声音通道构建音频会话配置
///
/// 注意：播放内核（libmpv / OpenSL ES）的实际输出流用途硬编码为媒体流，
/// 无法在运行时修改，因此车机按媒体音量组强制 duck 的场景本配置可能无法完全规避。
/// iOS 上仅使用对 playback 类别有效的 mixWithOthers（allowBluetooth 等
/// 仅在 record / playAndRecord 下有效，组合使用可能导致 setCategory 失败）。
AudioSessionConfiguration buildAudioSessionConfiguration(String channel) {
  if (channel == audioChannelNavigation) {
    return AudioSessionConfiguration(
      avAudioSessionCategory: AVAudioSessionCategory.playback,
      avAudioSessionCategoryOptions: AVAudioSessionCategoryOptions.mixWithOthers,
      avAudioSessionMode: AVAudioSessionMode.defaultMode,
      androidAudioAttributes: const AndroidAudioAttributes(
        contentType: AndroidAudioContentType.music,
        usage: AndroidAudioUsage.assistanceNavigationGuidance,
      ),
      androidAudioFocusGainType: AndroidAudioFocusGainType.gain,
      androidWillPauseWhenDucked: false,
    );
  }
  return const AudioSessionConfiguration.music();
}

/// 应用声音通道配置，实时生效
///
/// [AudioSession.configure] 可随时再次调用；新的焦点属性在下次激活会话时使用。
Future<void> applyAudioSessionConfiguration({String? channel}) async {
  final target = channel ?? currentAudioChannel;
  try {
    final session = await AudioSession.instance;
    await session.configure(buildAudioSessionConfiguration(target));
    yakushiinLogger.i("声音通道已切换：$target");
  } catch (e) {
    yakushiinLogger.e("应用声音通道配置失败：$e");
  }
}

/// Android 导航通道下音频焦点是否已申请（仅跟踪本模块的申请状态）
bool _navigationFocusActive = false;

/// Android 导航通道下随播放状态申请/释放音频焦点
///
/// audio_session 的 Android 实现仅在 setActive 时才会把配置的音频用途
/// （导航）提交给系统，因此需要跟随播放状态申请焦点；
/// 音乐通道与 iOS 保持项目原有行为（不主动申请/释放）。
/// [force] 用于通道切换后按新配置重新申请（原生会缓存旧的焦点请求）。
Future<void> syncAudioSessionFocusWithPlayback(
  bool playing, {
  bool force = false,
}) async {
  if (!yakushiinRuntimeEnvironment.isAndroidPlatform) {
    return;
  }
  final shouldActive = isNavigationAudioChannel && playing;
  if (!force && shouldActive == _navigationFocusActive) {
    return;
  }
  try {
    final session = await AudioSession.instance;
    if (_navigationFocusActive) {
      await session.setActive(false);
      _navigationFocusActive = false;
    }
    if (shouldActive) {
      await session.setActive(true);
      _navigationFocusActive = true;
    }
    yakushiinLogger.i(
      shouldActive ? "导航通道：已申请音频焦点（导航用途）" : "导航通道：已释放音频焦点",
    );
  } catch (e) {
    yakushiinLogger.e("导航通道音频焦点同步失败：$e");
  }
}
