// yakushiin_player
// @CreateTime    : 2026/02/15 23:05
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'package:audio_service/audio_service.dart';
import 'package:audio_session/audio_session.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';

late MediaKitAudioHandler yakushiinBackgroundPlayerHandler;

class MediaKitAudioHandler extends BaseAudioHandler {
  // 可被页面设置的回调
  Future<void> Function()? onPlay;
  Future<void> Function()? onPause;
  Future<void> Function()? onNext;
  Future<void> Function()? onPrevious;
  Future<void> Function()? onStop;
  Future<void> Function(Duration position)? onSeek; // 注意参数
  Future<void> Function()? onRewind; // 通知/锁屏快退（自定义 action）
  Future<void> Function()? onFastForward; // 通知/锁屏快进（自定义 action）
  Future<void> Function(AudioServiceRepeatMode mode)? onSetRepeatMode;
  Future<void> Function(double volume)? onSetVolume;
  // 无需创建 Player

  @override
  Future<void> customAction(
    String name, [
    Map<String, dynamic>? extras,
  ]) async {
    // vivo 等 OEM 的锁屏媒体卡片只对带 custom actions 的会话渲染进度条
    // （网易云/B站均如此），快进快退由页面回调执行相对 seek
    yakushiinLogger.i("AudioServcies => customAction:$name");
    switch (name) {
      case 'rewind':
        if (onRewind != null) await onRewind!();
        break;
      case 'forward':
        if (onFastForward != null) await onFastForward!();
        break;
    }
  }

  @override
  Future<void> play() async {
    yakushiinLogger.i("AudioServcies => play!");
    if (onPlay != null) await onPlay!();
  }

  @override
  Future<void> pause() async {
    // 国产安卓暂停后无法在通知栏继续播放，底层 api 的问题，如果想修，需要 fork 源码改
    // https://github.com/ryanheise/audio_service/issues/1115
    yakushiinLogger.i("AudioServcies => pause!");
    if (onPause != null) await onPause!();
  }

  @override
  Future<void> skipToNext() async {
    yakushiinLogger.i("AudioServcies => skipToNext!");
    if (onNext != null) await onNext!();
  }

  @override
  Future<void> skipToPrevious() async {
    yakushiinLogger.i("AudioServcies => skipToPrevious!");
    if (onPrevious != null) await onPrevious!();
  }

  @override
  Future<void> stop() async {
    yakushiinLogger.i("AudioServcies => stop!");
    if (onStop != null) await onStop!();
    // 停止后可能需要更新状态
  }

  @override
  Future<void> seek(Duration position) async {
    yakushiinLogger.i("AudioServcies => seek!");
    if (onSeek != null) await onSeek!(position);
  }

  @override
  Future<void> setRepeatMode(AudioServiceRepeatMode repeatMode) async {
    yakushiinLogger.i("AudioServcies => setRepeatMode!");
    if (onSetRepeatMode != null) await onSetRepeatMode!(repeatMode);
    // 更新 playbackState 中的 repeatMode
    playbackState.add(playbackState.value.copyWith(repeatMode: repeatMode));
  }

  // 可选：自定义方法供页面更新播放状态
  void updatePlaybackState({
    bool? playing,
    Duration? position,
    Duration? bufferedPosition,
    MediaItem? newItem,
    AudioProcessingState? processingState,
  }) {
    if (newItem != null) {
      mediaItem.add(newItem);
    }

    final isPlaying = playing ?? playbackState.value.playing;
    final controls = [
      MediaControl.skipToPrevious,
      MediaControl.custom(
        androidIcon: 'drawable/audio_service_fast_rewind',
        label: 'Rewind',
        name: 'rewind',
      ),
      isPlaying ? MediaControl.pause : MediaControl.play,
      MediaControl.custom(
        androidIcon: 'drawable/audio_service_fast_forward',
        label: 'Forward',
        name: 'forward',
      ),
      MediaControl.skipToNext,
      MediaControl.stop,
    ];

    playbackState.add(
      playbackState.value.copyWith(
        controls: controls,
        // 必须显式声明 seek：audio_service 的 Android 端不会自动启用
        // ACTION_SEEK_TO（唯一影响通知栏外观的 action），vivo 等 OEM
        // 不收到该 action 时不会渲染通知播放进度条
        systemActions: const {MediaAction.seek},
        playing: isPlaying,
        // 播放中必须为 ready：audio_service 对 idle 会按 STATE_NONE 上报，
        // 锁屏/车机状态异常，且导航声音通道的音频焦点同步依赖该状态判断
        processingState:
            processingState ??
            (isPlaying
                ? AudioProcessingState.ready
                : playbackState.value.processingState),
        updatePosition: position ?? playbackState.value.updatePosition,
        bufferedPosition:
            bufferedPosition ?? playbackState.value.bufferedPosition,
        speed: 1.0,
        androidCompactActionIndices: const [0, 1, 2],
      ),
    );
  }

  MediaKitAudioHandler() {
    _setupAudioSessionInterruptions();
  }

  Future<void> _setupAudioSessionInterruptions() async {
    final session = await AudioSession.instance;
    // 记录中断前的播放状态，避免用户主动暂停后被中断结束回调强制续播
    var wasPlayingBeforeInterruption = false;
    session.interruptionEventStream.listen((event) {
      if (event.begin) {
        // 中断开始
        wasPlayingBeforeInterruption = playbackState.value.playing;
        switch (event.type) {
          case AudioInterruptionType.duck:
            // 系统给出的压低音量通知，不主动降低播放音量
            // （导航通道下保持与导航同音量输出；导航焦点申请见
            // yakushiin_audio_session.dart 的 syncAudioSessionFocusWithPlayback）
            break;
          case AudioInterruptionType.pause:
          case AudioInterruptionType.unknown:
            // 需要暂停播放（来电等场景保持暂停行为）
            onPause?.call();
            break;
        }
      } else {
        // 中断结束
        switch (event.type) {
          case AudioInterruptionType.duck:
            // 系统自动恢复音量
            break;
          case AudioInterruptionType.pause:
          case AudioInterruptionType.unknown:
            // 仅当中断前处于播放状态时才恢复播放
            if (wasPlayingBeforeInterruption) {
              onPlay?.call();
            }
            break;
        }
        wasPlayingBeforeInterruption = false;
      }
    });

    // 如果希望拔出耳机时自动暂停，可以取消下面注释
    // session.becomingNoisyEventStream.listen((_) {
    //   // 音频输出设备断开，可选择暂停
    //   onPause?.call();
    // });
    // 根据需求3，我们不处理 noisy 事件，因此保持注释
  }
}
