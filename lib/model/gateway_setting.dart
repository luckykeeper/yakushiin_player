// yakushiin_player
// @CreateTime    : 2025/03/28 20:28
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'package:hive_ce/hive.dart';

class GatewaySetting extends HiveObject {
  int id;
  String gatewayAddress;
  String gatewayToken;
  String weatherApiToken;
  bool tvMode;

  /// Anime4K 超分模式：off（关闭）/ Fast（低端 GPU）/ HQ（高质量）；
  /// 兼容旧版取值 A_HQ/B_HQ/C_HQ 与 *_Fast（解析时归一化）
  String anime4kMode;

  /// 移动端声音通道：music（音乐，默认）/ navigation（导航）
  String audioChannel;

  /// Android：是否在系统注册 lys:// 深链接（activity-alias 动态启停）
  bool deepLinkEnabled;

  GatewaySetting({
    this.id = 0,
    required this.gatewayAddress,
    required this.gatewayToken,
    required this.weatherApiToken,
    this.tvMode = false,
    this.anime4kMode = "off",
    this.audioChannel = "music",
    this.deepLinkEnabled = false,
  });

  Map<String, dynamic> toJson() {
    final Map<String, dynamic> data = <String, dynamic>{};
    // data['gateway_address'] = this.gatewayAddress;
    data['token'] = gatewayToken;
    return data;
  }
}
