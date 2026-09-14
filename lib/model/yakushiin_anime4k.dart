// yakushiin_player
// @CreateTime    : 2026/09/11
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player
//
// Anime4K 超分配置：着色器链与 mpv 高质量缩放参数
// 参考 open-ani/animeko PR #3291 的实现思路：
// - 「低端 GPU」档采用官方轻量方案（单个 Restore CNN S），放大交给 mpv 缩放器
// - 「高质量」档桌面端用官方 High-end Mode A/B/C（VL 链），移动端用 M 链
//   （Animeko 实测手机跑 VL/S 级卷积容易卡顿，故移动端不追加末尾 S 与 VL）
// - 启用增强时同步切换 mpv 高质量缩放器（EWA Lanczos + 抗振铃 + deband）

/// Anime4K v4.0.1 官方着色器文件名（与 assets/shaders/ 一致）
const List<String> yakushiinAnime4kShaderFiles = [
  "Anime4K_Clamp_Highlights.glsl",
  "Anime4K_Restore_CNN_S.glsl",
  "Anime4K_Restore_CNN_M.glsl",
  "Anime4K_Restore_CNN_VL.glsl",
  "Anime4K_Restore_CNN_Soft_S.glsl",
  "Anime4K_Restore_CNN_Soft_M.glsl",
  "Anime4K_Restore_CNN_Soft_VL.glsl",
  "Anime4K_Upscale_CNN_x2_S.glsl",
  "Anime4K_Upscale_CNN_x2_M.glsl",
  "Anime4K_Upscale_CNN_x2_VL.glsl",
  "Anime4K_Upscale_Denoise_CNN_x2_M.glsl",
  "Anime4K_Upscale_Denoise_CNN_x2_VL.glsl",
  "Anime4K_AutoDownscalePre_x2.glsl",
  "Anime4K_AutoDownscalePre_x4.glsl",
];

/// 「低端 GPU」档（Fast）：仅做 CNN 还原，最轻量；放大交给 mpv 高质量缩放器
const List<String> yakushiinAnime4kFastChain = [
  "Anime4K_Restore_CNN_S.glsl",
];

/// 「高质量」档桌面端：Anime4K 官方 High-end Mode A/B/C（VL 链）
const Map<String, List<String>> yakushiinAnime4kDesktopHqPresets = {
  // 模式A：Restore -> Upscale -> Upscale，适合 1080p 动画
  "A": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Restore_CNN_VL.glsl",
    "Anime4K_Upscale_CNN_x2_VL.glsl",
    "Anime4K_AutoDownscalePre_x2.glsl",
    "Anime4K_AutoDownscalePre_x4.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
  // 模式B：Restore_Soft -> Upscale -> Upscale，适合 720p 动画
  "B": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Restore_CNN_Soft_VL.glsl",
    "Anime4K_Upscale_CNN_x2_VL.glsl",
    "Anime4K_AutoDownscalePre_x2.glsl",
    "Anime4K_AutoDownscalePre_x4.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
  // 模式C：Upscale_Denoise -> Upscale，适合无劣化片源
  "C": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Upscale_Denoise_CNN_x2_VL.glsl",
    "Anime4K_AutoDownscalePre_x2.glsl",
    "Anime4K_AutoDownscalePre_x4.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
};

/// 「高质量」档移动端：中等链（M），不追加末尾 S/AutoDownscale，
/// 避免在放大后的高分辨率图像上继续跑卷积导致 GPU 卡顿（Animeko 实测结论）
const Map<String, List<String>> yakushiinAnime4kMobileHqPresets = {
  "A": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Restore_CNN_M.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
  "B": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Restore_CNN_Soft_M.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
  "C": [
    "Anime4K_Clamp_Highlights.glsl",
    "Anime4K_Upscale_Denoise_CNN_x2_M.glsl",
    "Anime4K_Upscale_CNN_x2_M.glsl",
  ],
};

/// 按视频高度选择 A/B/C 模式：≥1000(1080p)→A，≥640(720p)→B，其余(480p 等)→C
String yakushiinAnime4kModeByHeight(int height) {
  if (height >= 1000) {
    return "A";
  }
  if (height >= 640) {
    return "B";
  }
  return "C";
}

/// 启用增强时应用的 mpv 属性（需要保存原值，关闭时恢复）
///
/// 键集以 [yakushiinAnime4kScalingProps] 的返回值为唯一来源，
/// 读取原值与写入使用同一份数据，避免两份清单漂移；
/// 两档返回相同的键集（仅取值不同），保证档位切换不会残留上一档的设置。
/// [highQuality] 为 true 时使用完整高质量缩放（EWA Lanczos）、否则使用轻量缩放（spline36），
/// 与「高质量 / 低端 GPU」档位定位对应；移动端高质量档也不启用 deband。
///
/// 注意：此处不设置 `cscale`（本仓库锁定的 mpv 构建中其默认值跟随 `scale`，
/// 读取为空串无法可靠恢复），antiring 对 EWA（polar）scaler 无效故也不设置。
Map<String, String> yakushiinAnime4kScalingProps({
  required bool isDesktop,
  required bool highQuality,
}) {
  return {
    "correct-downscaling": "yes",
    "linear-downscaling": "yes",
    "sigmoid-upscaling": highQuality ? "yes" : "no",
    // 低端 GPU 档使用轻量缩放器，避免 EWA Lanczos 的重负载
    "scale": highQuality ? "ewa_lanczossharp" : "spline36",
    "dscale": highQuality ? "ewa_lanczossharp" : "spline36",
    // 移动端 GPU 较弱，高质量档也省去 deband（参考 Animeko Windows 轻量档做法）
    "deband": (highQuality && isDesktop) ? "yes" : "no",
    "deband-iterations": "1",
    "deband-threshold": "32",
    "deband-range": "16",
    "deband-grain": "0",
  };
}

/// 属性读取失败时使用的回退默认值（与 locked 的 mpv 构建默认值对齐），
/// 保证每个被写入的属性都有可恢复的原值
const Map<String, String> yakushiinAnime4kScalingFallbackProps = {
  "correct-downscaling": "no",
  "linear-downscaling": "no",
  "sigmoid-upscaling": "no",
  "scale": "bilinear",
  "dscale": "bilinear",
  "deband": "no",
  "deband-iterations": "1",
  "deband-threshold": "48",
  "deband-range": "16",
  "deband-grain": "32",
};
